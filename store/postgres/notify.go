package postgres

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// The LISTEN/NOTIFY channel is "<schema>_jobs" ("postkeep_jobs" by default,
// see notifyChannelForSchema). The payload is always empty: Postgres folds
// identical notifications sent in one transaction into one, so a batch
// enqueue sends a single wake-up.

// Listener reconnect backoff bounds, and the rollback timeout used after a
// cancelled context.
const (
	listenBackoffMin = 100 * time.Millisecond
	listenBackoffMax = 30 * time.Second
	rollbackTimeout  = 5 * time.Second
)

// notifier is an in-process broadcast built on sync.Cond. Each broadcast
// bumps a generation; wait returns once the generation it started on has
// passed. Context cancellation is bridged into the Cond with
// context.AfterFunc.
type notifier struct {
	mu   sync.Mutex
	cond *sync.Cond
	gen  uint64
}

func (n *notifier) init() { n.cond = sync.NewCond(&n.mu) }

func (n *notifier) broadcast() {
	n.mu.Lock()
	n.gen++
	n.mu.Unlock()
	n.cond.Broadcast()
}

func (n *notifier) wait(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	start := n.gen
	stop := context.AfterFunc(ctx, func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		n.cond.Broadcast()
	})
	defer stop()
	for n.gen == start {
		if err := ctx.Err(); err != nil {
			return err
		}
		n.cond.Wait()
	}
	return nil
}

// listener owns one dedicated connection (outside the pool, so it never
// takes a pool slot) that runs LISTEN and turns each notification into a
// local broadcast. It starts on the first Wait. If the connection drops it
// reconnects with capped exponential backoff; meanwhile waiters still wake
// on local Notify and the caller's poll interval covers other processes.
// Every reconnect also broadcasts, so work notified during an outage is
// picked up. The first connect does not: nothing was missed yet.
type listener struct {
	cfg     *pgx.ConnConfig
	notify  *notifier
	onError func(error)
	channel string

	once   sync.Once
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	closed bool
}

func newListener(cfg *pgx.ConnConfig, n *notifier, onError func(error), channel string) *listener {
	return &listener{cfg: cfg.Copy(), notify: n, onError: onError, channel: channel}
}

// afterListen, if set, runs each time a LISTEN connection is ready. Tests
// use it instead of sleeping until the listener is up.
var afterListen func()

// start launches the listen loop once. It is a no-op after stop.
func (l *listener) start() {
	l.once.Do(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.closed {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		l.cancel, l.done = cancel, make(chan struct{})
		go l.run(ctx)
	})
}

// stop ends the listen loop and waits for its connection to close.
func (l *listener) stop() {
	l.mu.Lock()
	l.closed = true
	cancel, done := l.cancel, l.done
	l.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (l *listener) run(ctx context.Context) {
	defer close(l.done)
	backoff := listenBackoffMin
	for attempt := 0; ; attempt++ {
		listened, err := l.listenOnce(ctx, attempt > 0)
		if ctx.Err() != nil {
			return
		}
		if cb := l.onError; cb != nil && err != nil {
			go cb(err)
		}
		if listened {
			// The connection worked before it dropped: retry quickly.
			backoff = listenBackoffMin
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, listenBackoffMax)
	}
}

// listenOnce connects, LISTENs and relays notifications until the
// connection fails or ctx ends. listened reports whether LISTEN succeeded.
// On a reconnect it broadcasts once LISTEN is in place.
// The error goes to Options.OnListenError; meanwhile the caller's poll
// interval keeps work moving.
func (l *listener) listenOnce(ctx context.Context, reconnect bool) (listened bool, err error) {
	conn, err := pgx.ConnectConfig(ctx, l.cfg.Copy())
	if err != nil {
		return false, fmt.Errorf("postgres: listen: connect: %w", err)
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), rollbackTimeout)
		defer cancel()
		_ = conn.Close(cctx)
	}()
	if _, err := conn.Exec(ctx, "LISTEN "+quoteIdent(l.channel)); err != nil {
		return false, fmt.Errorf("postgres: listen: %w", err)
	}
	if hook := afterListen; hook != nil {
		hook()
	}
	if reconnect {
		l.notify.broadcast()
	}
	for {
		if _, err := conn.WaitForNotification(ctx); err != nil {
			return true, fmt.Errorf("postgres: listen: wait: %w", err)
		}
		l.notify.broadcast()
	}
}

// Notify wakes claim loops. Inside WithTx it is deferred to the commit:
// pg_notify is sent in the transaction, so it reaches other processes only
// if the transaction commits. Outside a transaction it sends pg_notify at
// once and wakes local waiters. EnqueueJob (for due work), ResumeQueue,
// RescueExpired, FailJob with a retry, and ManualRetryJob notify
// automatically.
func (s *session) Notify(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.external {
		return s.sendNotify(ctx)
	}
	if s.tx != nil {
		*s.wake = true
		return nil
	}
	if err := s.q.Notify(ctx, s.c.channel); err != nil {
		return fmt.Errorf("postgres: notify: %w", err)
	}
	s.c.notify.broadcast()
	return nil
}

// Wait blocks until a notification from any Postkeep process on this
// database (or a local Notify), or until ctx is done, in which case it
// returns ctx.Err(). With Options.DisableListen only local wake-ups count.
// Callers must bound Wait with a deadline (the Client uses PollInterval):
// a notification can be missed while the LISTEN connection is down, and
// future-scheduled work sends none. Do not call it inside WithTx.
func (s *session) Wait(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.c.listen != nil {
		s.c.listen.start()
	}
	return s.c.notify.wait(ctx)
}
