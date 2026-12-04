package postkeep

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/retention"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// DefaultQueue is used when a rule or EnqueueOpts leaves Queue empty.
const DefaultQueue = "default"

// Defaults applied by New when the matching Options field is zero.
const (
	DefaultWorkers        = 4
	DefaultLease          = 5 * time.Minute
	DefaultPollInterval   = time.Second
	DefaultRescueInterval = time.Minute
)

// instrumentationName scopes the meters this package creates.
const instrumentationName = "gitea.wellhoner.com/stefan.wellhoner/postkeep"

// Errors returned by the Client.
var (
	// ErrStarted is returned by Start when the Client is already running or
	// has been stopped (a Client is not restartable).
	ErrStarted = errors.New("postkeep: client already started")

	// ErrNotStarted is returned by Stop when Start was never called.
	ErrNotStarted = errors.New("postkeep: client not started")

	// ErrDuplicateKind is returned by Register when a kind is already registered.
	ErrDuplicateKind = errors.New("postkeep: worker kind already registered")

	// ErrTxUnsupported is returned by EnqueueTx when the Client's store
	// cannot join a caller's transaction. Only Postgres stores can.
	ErrTxUnsupported = errors.New("postkeep: store does not support transactional enqueue")
)

// Options configures a Client. The zero value is valid.
type Options struct {
	// Logger receives the Client's (and retention's) structured logs. The zero
	// value logs nothing.
	Logger zerolog.Logger

	// MeterProvider supplies OTel meters. Nil means a no-op provider; the
	// library never starts an exporter.
	MeterProvider metric.MeterProvider

	// DisableRetention stops Start from running the 7-day retention purge
	// (retention.Runner). Retention is on by default.
	DisableRetention bool

	// Queues are claimed by Start in addition to DefaultQueue, every rule's
	// queue, and any queue passed to Enqueue on this Client.
	Queues []string

	// Workers caps how many jobs run at once. Zero means DefaultWorkers.
	Workers int

	// Lease is how long a claimed job is held before RescueExpired may hand
	// it to another worker. Handlers run with a context deadline just under
	// Lease so finalization can land before the lease expires.
	// Zero means DefaultLease.
	Lease time.Duration

	// PollInterval bounds how long the claim loop sleeps between claims when
	// idle (it also wakes on store.Notifier). Zero means DefaultPollInterval.
	PollInterval time.Duration

	// RescueInterval is how often Start calls store.RescueExpired. Zero
	// means DefaultRescueInterval.
	RescueInterval time.Duration

	// WorkerID identifies this process in job leases. Empty means
	// "<hostname>-<pid>".
	WorkerID string

	// RetryBackoff returns how long to wait before retrying after the given
	// failed attempt (1-based). Nil means DefaultRetryBackoff.
	RetryBackoff func(attempt int) time.Duration

	// Now overrides the clock used for retry scheduling and rescue (tests).
	Now func() time.Time
}

// Client is the embeddable Postkeep API. Create one with New, register
// workers and rules, then call Start. All methods are safe for concurrent use.
type Client struct {
	store   store.Store
	log     zerolog.Logger
	metrics clientMetrics
	opts    Options

	mu      sync.RWMutex
	workers map[string]worker
	rules   []Rule
	queues  map[string]struct{}
	sources []source.Source

	runMu   sync.Mutex
	state   int                // 0 new, 1 running, 2 stopped
	cancel  context.CancelFunc // stops claiming, rescue and retention
	hard    context.CancelFunc // cancels running handlers
	loops   sync.WaitGroup     // dispatcher, rescue, retention
	running sync.WaitGroup     // in-flight handlers
	kick    chan struct{}
}

// New builds a Client over s. It does not touch the store or start any
// goroutines; call Start for that.
func New(s store.Store, opts Options) (*Client, error) {
	if s == nil {
		return nil, errors.New("postkeep: nil store")
	}
	if opts.MeterProvider == nil {
		opts.MeterProvider = noop.NewMeterProvider()
	}
	if opts.Workers <= 0 {
		opts.Workers = DefaultWorkers
	}
	if opts.Lease <= 0 {
		opts.Lease = DefaultLease
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = DefaultPollInterval
	}
	if opts.RescueInterval <= 0 {
		opts.RescueInterval = DefaultRescueInterval
	}
	if opts.WorkerID == "" {
		host, _ := os.Hostname()
		if host == "" {
			host = "postkeep"
		}
		opts.WorkerID = host + "-" + strconv.Itoa(os.Getpid())
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.RetryBackoff == nil {
		opts.RetryBackoff = DefaultRetryBackoff
	}
	meter := opts.MeterProvider.Meter(instrumentationName)
	metrics, err := newClientMetrics(meter)
	if err != nil {
		return nil, err
	}
	c := &Client{
		store:   s,
		log:     opts.Logger,
		metrics: metrics,
		opts:    opts,
		workers: map[string]worker{},
		queues:  map[string]struct{}{DefaultQueue: {}},
		kick:    make(chan struct{}, 1),
	}
	for _, q := range opts.Queues {
		if q != "" {
			c.queues[q] = struct{}{}
		}
	}
	if err := c.registerQueueDepth(meter); err != nil {
		return nil, err
	}
	return c, nil
}

// Store returns the store the Client was built with, e.g. to load the event
// behind an EventArgs job.
func (c *Client) Store() store.Store { return c.store }

// EnqueueOpts controls Enqueue. The zero value enqueues on DefaultQueue,
// claimable now, with the store's default MaxAttempts.
type EnqueueOpts struct {
	Queue       string
	MaxAttempts int
	ScheduledAt time.Time
}

// Enqueue JSON-encodes args and inserts a job of kind. The queue is added to
// the set this Client claims from.
func (c *Client) Enqueue(ctx context.Context, kind string, args any, opts EnqueueOpts) (store.Job, error) {
	return c.enqueue(ctx, c.store, kind, args, opts)
}

// txBinder is implemented by *postgres.DB; privateTxBinder by the *Postgres
// handle. Matching on interfaces (not on the *Postgres type) keeps the
// Postgres driver out of programs that never call NewPostgres, such as
// postkeepd (ADR-0006 caps its growth at 0.5 MB).
type (
	txBinder        interface{ BindTx(tx pgx.Tx) store.Store }
	privateTxBinder interface{ bindTx(tx pgx.Tx) store.Store }
)

// EnqueueTx enqueues inside the caller's transaction. The job, and its
// wake-up, become visible only if tx commits; a rollback discards both.
// EnqueueTx never commits or rolls back tx. It uses the same encoding,
// default queue and queue registration as Enqueue. It returns
// ErrTxUnsupported when the Client's store is not Postgres (pass a
// *Postgres from NewPostgres, or a *postgres.DB).
//
// Workers in other processes wake on commit through LISTEN. With
// WithPostgresListen(false), workers find the job on their next poll.
func (c *Client) EnqueueTx(ctx context.Context, tx pgx.Tx, kind string, args any, opts EnqueueOpts) (store.Job, error) {
	var bind func(pgx.Tx) store.Store
	switch s := c.store.(type) {
	case privateTxBinder:
		bind = s.bindTx
	case txBinder:
		bind = s.BindTx
	default:
		return store.Job{}, fmt.Errorf("postkeep: enqueue %s: %w", kind, ErrTxUnsupported)
	}
	if tx == nil {
		return store.Job{}, fmt.Errorf("postkeep: enqueue %s: nil transaction", kind)
	}
	return c.enqueue(ctx, bind(tx), kind, args, opts)
}

func (c *Client) enqueue(ctx context.Context, s store.Store, kind string, args any, opts EnqueueOpts) (store.Job, error) {
	if kind == "" {
		return store.Job{}, errors.New("postkeep: enqueue: kind is required")
	}
	b, err := json.Marshal(args)
	if err != nil {
		return store.Job{}, fmt.Errorf("postkeep: enqueue %s: encode args: %w", kind, err)
	}
	q := opts.Queue
	if q == "" {
		q = DefaultQueue
	}
	c.addQueue(q)
	j, err := s.EnqueueJob(ctx, store.NewJob{
		Queue:       q,
		Kind:        kind,
		Args:        b,
		MaxAttempts: opts.MaxAttempts,
		ScheduledAt: opts.ScheduledAt,
	})
	if err != nil {
		return store.Job{}, fmt.Errorf("postkeep: enqueue %s: %w", kind, err)
	}
	c.log.Debug().Ctx(ctx).Int64("job_id", j.ID).Str("kind", kind).Str("queue", q).Msg("job enqueued")
	return j, nil
}

// Retry re-queues a failed job for immediate pickup, with a fresh full
// attempt budget of the enqueue-time N. It keeps existing attempt rows and
// the attempt counter (numbers never repeat) and raises MaxAttempts to
// Attempt + OriginalMaxAttempts.
// Jobs that are not failed return the store's ErrConflict (wrapped); an
// unknown id returns ErrNotFound (wrapped). Wakes the claim loop so a
// worker can pick the job up promptly.
func (c *Client) Retry(ctx context.Context, id int64) (store.Job, error) {
	j, err := c.store.ManualRetryJob(ctx, id)
	if err != nil {
		return store.Job{}, fmt.Errorf("postkeep: retry job %d: %w", id, err)
	}
	c.log.Info().Ctx(ctx).Int64("job_id", id).Msg("job retried")
	c.wake()
	return j, nil
}

// ListDeadLetters returns jobs in the dead letter queue (retries exhausted,
// a permanent failure, or a lease that expired on the last attempt),
// newest first with a keyset cursor. Each item includes a derived
// failure reason; see store.DeadLetterReasonOf. See store.ListDeadLetters.
func (c *Client) ListDeadLetters(ctx context.Context, opts store.DeadLetterOpts) ([]store.DeadLetter, error) {
	js, err := store.ListDeadLetters(ctx, c.store, opts)
	if err != nil {
		return nil, fmt.Errorf("postkeep: %w", err)
	}
	return js, nil
}

// RequeueDeadLetters moves the selected dead letter jobs back to pending in
// one transaction, each with a fresh attempt budget as Retry gives. Ids not
// in the dead letter queue (including ones already requeued) or unknown are
// reported in Skipped with a reason, so repeating it is a no-op. An empty
// or oversized selection returns store.ErrInvalidRequeue (wrapped). Wakes
// the claim loop when anything was requeued.
func (c *Client) RequeueDeadLetters(ctx context.Context, ids []int64) (store.RequeueResult, error) {
	res, err := store.RequeueDeadLetters(ctx, c.store, ids)
	if err != nil {
		return store.RequeueResult{}, fmt.Errorf("postkeep: %w", err)
	}
	if len(res.Requeued) > 0 {
		requeued := make([]int64, len(res.Requeued))
		for i, j := range res.Requeued {
			requeued[i] = j.ID
		}
		c.log.Info().Ctx(ctx).Ints64("job_ids", requeued).Int("skipped", len(res.Skipped)).Msg("dead letters requeued")
		c.wake()
	}
	return res, nil
}

// Cancel moves a pending or running job to JobStateCancelled. Finished jobs
// return the store's ErrConflict (wrapped). Wakes the claim loop so a freed
// worker slot can be reused promptly after a running job is cancelled.
func (c *Client) Cancel(ctx context.Context, id int64) (store.Job, error) {
	j, err := c.store.CancelJob(ctx, id)
	if err != nil {
		return store.Job{}, fmt.Errorf("postkeep: cancel job %d: %w", id, err)
	}
	c.log.Info().Ctx(ctx).Int64("job_id", id).Msg("job cancelled")
	c.wake()
	return j, nil
}

// PauseQueue marks the named queue paused so ClaimJobs returns ErrQueuePaused
// and this Client's claim loop skips it until ResumeQueue. The queue must
// already exist (Enqueue / EnsureQueue create it).
func (c *Client) PauseQueue(ctx context.Context, name string) (store.Queue, error) {
	q, err := c.store.PauseQueue(ctx, name)
	if err != nil {
		return store.Queue{}, fmt.Errorf("postkeep: pause queue %q: %w", name, err)
	}
	c.log.Info().Ctx(ctx).Str("queue", name).Msg("queue paused")
	return q, nil
}

// ResumeQueue clears the paused flag on the named queue. The store notifies
// waiters; wake also nudges the local claim loop.
func (c *Client) ResumeQueue(ctx context.Context, name string) (store.Queue, error) {
	q, err := c.store.ResumeQueue(ctx, name)
	if err != nil {
		return store.Queue{}, fmt.Errorf("postkeep: resume queue %q: %w", name, err)
	}
	c.log.Info().Ctx(ctx).Str("queue", name).Msg("queue resumed")
	c.wake()
	return q, nil
}

func (c *Client) addQueue(q string) {
	c.mu.RLock()
	_, ok := c.queues[q]
	c.mu.RUnlock()
	if ok {
		return
	}
	c.mu.Lock()
	c.queues[q] = struct{}{}
	c.mu.Unlock()
	c.wake()
}

func (c *Client) queueNames() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, 0, len(c.queues))
	for q := range c.queues {
		out = append(out, q)
	}
	return out
}

// wake nudges the claim loop without blocking.
func (c *Client) wake() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// Start launches the claim loop, lease rescue and (unless disabled) the
// retention purge, then returns. Cancelling ctx is a hard stop: claiming
// stops and running handlers are cancelled. Use Stop for a graceful
// shutdown. A Client can be started once.
func (c *Client) Start(ctx context.Context) error {
	c.runMu.Lock()
	defer c.runMu.Unlock()
	if c.state != 0 {
		return ErrStarted
	}
	var rn *retention.Runner
	if !c.opts.DisableRetention {
		var err error
		rn, err = retention.New(c.store, retention.Options{
			Logger: c.log.With().Str("component", "retention").Logger(),
			Meter:  c.opts.MeterProvider.Meter(instrumentationName + "/retention"),
		})
		if err != nil {
			return fmt.Errorf("postkeep: start retention: %w", err)
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	workCtx, hard := context.WithCancel(context.WithoutCancel(ctx))
	stopHard := context.AfterFunc(ctx, hard) // parent cancel = hard stop
	c.cancel, c.hard = cancel, func() { stopHard(); hard() }
	c.state = 1

	c.loops.Add(2)
	go func() { defer c.loops.Done(); c.dispatch(runCtx, workCtx) }()
	go func() { defer c.loops.Done(); c.rescueLoop(runCtx) }()
	if rn != nil {
		c.loops.Add(1)
		go func() { defer c.loops.Done(); _ = rn.Run(runCtx) }()
	}
	srcs := c.registeredSources()
	c.loops.Add(len(srcs))
	for _, s := range srcs {
		go func() { defer c.loops.Done(); c.runSource(runCtx, s) }()
	}
	c.log.Info().Ctx(ctx).Str("worker_id", c.opts.WorkerID).Int("workers", c.opts.Workers).
		Bool("retention", rn != nil).Int("sources", len(srcs)).Msg("postkeep client started")
	return nil
}

// Stop stops claiming new jobs and waits for running handlers to return.
// If ctx is done first, running handlers are cancelled and Stop returns
// ctx.Err() once they have returned. Jobs whose handlers were cancelled
// follow the normal failure/retry policy.
func (c *Client) Stop(ctx context.Context) error {
	c.runMu.Lock()
	if c.state != 1 {
		st := c.state
		c.runMu.Unlock()
		if st == 2 {
			return nil
		}
		return ErrNotStarted
	}
	c.state = 2
	c.runMu.Unlock()

	c.cancel()
	c.loops.Wait()
	done := make(chan struct{})
	go func() { c.running.Wait(); close(done) }()
	var err error
	select {
	case <-done:
	case <-ctx.Done():
		err = ctx.Err()
		c.hard()
		<-done
	}
	c.hard()
	c.log.Info().Ctx(ctx).Msg("postkeep client stopped")
	return err
}
