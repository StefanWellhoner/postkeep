package postkeep

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// worker runs one job's raw args.
type worker func(ctx context.Context, args []byte) error

// Register adds a typed handler for jobs of kind. Job args are JSON-decoded
// into a T before fn runs; a decode failure fails the job without retrying.
// A nil error completes the job; any other error fails the attempt and the
// job is retried (after Options.RetryBackoff) until it reaches MaxAttempts.
//
// Register may be called before or after Start. Registering the same kind
// twice returns ErrDuplicateKind.
func Register[T any](c *Client, kind string, fn func(ctx context.Context, args T) error) error {
	if kind == "" {
		return errors.New("postkeep: register: kind is required")
	}
	if fn == nil {
		return fmt.Errorf("postkeep: register %s: nil handler", kind)
	}
	w := func(ctx context.Context, raw []byte) error {
		var args T
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &args); err != nil {
				return permanent{fmt.Errorf("decode args: %w", err)}
			}
		}
		return fn(ctx, args)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.workers[kind]; ok {
		return fmt.Errorf("%w: %s", ErrDuplicateKind, kind)
	}
	c.workers[kind] = w
	return nil
}

// Permanent wraps err so the job attempt fails without retrying, even when
// attempts remain. errors.Is and errors.As still see err. Permanent(nil)
// returns nil.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanent{err}
}

// permanent marks an error that must not be retried.
type permanent struct{ err error }

func (p permanent) Error() string { return p.err.Error() }
func (p permanent) Unwrap() error { return p.err }

type jobKey struct{}

// JobFromContext returns the job a handler is running, so handlers can read
// its ID, attempt number, or EventID.
func JobFromContext(ctx context.Context) (store.Job, bool) {
	j, ok := ctx.Value(jobKey{}).(store.Job)
	return j, ok
}

// DefaultRetryBackoff waits 1s after the first failed attempt and doubles
// each time, capped at 5 minutes.
func DefaultRetryBackoff(attempt int) time.Duration {
	const maxDelay = 5 * time.Minute
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 10 {
		return maxDelay
	}
	return min(time.Second<<(attempt-1), maxDelay)
}

// dispatch claims jobs from every known queue while worker slots are free,
// and sleeps on the store notifier (bounded by PollInterval) when idle.
func (c *Client) dispatch(ctx, workCtx context.Context) {
	sem := make(chan struct{}, c.opts.Workers)
	for ctx.Err() == nil {
		claimed := 0
		for _, q := range c.queueNames() {
			free := cap(sem) - len(sem)
			if free == 0 {
				break
			}
			jobs, err := c.store.ClaimJobs(ctx, store.ClaimOpts{
				Queue:    q,
				WorkerID: c.opts.WorkerID,
				Lease:    c.opts.Lease,
				Limit:    free,
			})
			if err != nil {
				if ctx.Err() == nil && !errors.Is(err, store.ErrQueuePaused) {
					c.log.Warn().Ctx(ctx).Err(err).Str("queue", q).Msg("claim jobs failed")
				}
				continue
			}
			for _, j := range jobs {
				sem <- struct{}{}
				claimed++
				c.running.Add(1)
				go func() {
					defer func() {
						<-sem
						c.running.Done()
						c.wake()
					}()
					c.runJob(workCtx, j)
				}()
			}
		}
		if claimed > 0 && len(sem) < cap(sem) {
			continue // there may be more work waiting
		}
		c.idle(ctx)
	}
}

// idle blocks until the store notifies, the Client is kicked (local enqueue,
// new queue, freed worker slot), PollInterval passes, or ctx is done.
func (c *Client) idle(ctx context.Context) {
	wctx, cancel := context.WithTimeout(ctx, c.opts.PollInterval)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := c.store.Wait(wctx); err != nil && wctx.Err() == nil {
			<-wctx.Done() // driver can't wait; fall back to polling
		}
	}()
	select {
	case <-done:
	case <-c.kick:
	}
}

// rescueLoop periodically returns expired leases to pending.
func (c *Client) rescueLoop(ctx context.Context) {
	t := time.NewTicker(c.opts.RescueInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		n, err := c.store.RescueExpired(ctx, c.opts.Now())
		switch {
		case err != nil && ctx.Err() == nil:
			c.log.Warn().Ctx(ctx).Err(err).Msg("rescue expired leases failed")
		case n > 0:
			c.log.Info().Ctx(ctx).Int64("jobs_rescued", n).Msg("rescued expired leases")
		}
	}
}

// handlerLeaseMargin is how much sooner the handler context expires than
// the job lease, leaving time to persist the result before RescueExpired
// can reclaim the job.
const handlerLeaseMargin = time.Second

// handlerTimeout returns a deadline just under lease. Short test leases
// (≤ 2s) use 90% of the lease so the timeout stays positive.
func handlerTimeout(lease time.Duration) time.Duration {
	if lease <= 0 {
		return lease
	}
	if lease <= 2*handlerLeaseMargin {
		d := lease * 9 / 10
		if d <= 0 {
			return lease
		}
		return d
	}
	return lease - handlerLeaseMargin
}

// logFinalizeError logs a store error from CompleteJob or FailJob.
// A stale finalize (ErrConflict) is expected after a reclaim and is
// logged at warn; any other store error is logged at error.
func logFinalizeError(log zerolog.Logger, serr, jobErr error, msg string) {
	ev := log.Error()
	if errors.Is(serr, store.ErrConflict) {
		ev = log.Warn()
		msg = "stale job finalization ignored"
	}
	if jobErr != nil {
		ev = ev.AnErr("job_err", jobErr)
	}
	ev.Err(serr).Msg(msg)
}

// runJob executes one claimed job and records the outcome in the store.
func (c *Client) runJob(ctx context.Context, j store.Job) {
	log := c.log.With().Int64("job_id", j.ID).Str("kind", j.Kind).Str("queue", j.Queue).
		Int("attempt", j.Attempt).Logger()

	c.mu.RLock()
	w, ok := c.workers[j.Kind]
	c.mu.RUnlock()

	start := time.Now()
	var (
		err     error
		scratch *attemptScratch
	)
	if !ok {
		err = permanent{fmt.Errorf("no worker registered for kind %q", j.Kind)}
	} else {
		hctx, cancel := context.WithTimeout(context.WithValue(ctx, jobKey{}, j), handlerTimeout(c.opts.Lease))
		hctx, scratch = withAttemptScratch(hctx)
		err = call(hctx, w, j.Args)
		cancel()
	}
	took := time.Since(start)
	meta := scratch.snapshot()

	// Record the outcome even if the handler context was cancelled.
	// Persistence uses this bounded context, not the (possibly cancelled)
	// handler context, so ResultFunc metadata is written once with the
	// job transition in a single engine-owned transaction.
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()

	outcome := "completed"
	if err == nil {
		if _, serr := c.store.CompleteJob(sctx, store.CompleteOpts{JobID: j.ID, WorkerID: c.opts.WorkerID, Attempt: j.Attempt, AttemptMeta: meta}); serr != nil {
			logFinalizeError(log, serr, nil, "record job completion failed")
			return
		}
		log.Debug().Dur("took", took).Msg("job completed")
	} else {
		var p permanent
		retry := !errors.As(err, &p) && j.Attempt < j.MaxAttempts
		opts := store.FailOpts{JobID: j.ID, WorkerID: c.opts.WorkerID, Attempt: j.Attempt, Error: err.Error(), MaxAttempt: !retry, AttemptMeta: meta}
		outcome = "failed"
		if retry {
			at := c.opts.Now().Add(c.opts.RetryBackoff(j.Attempt))
			opts.RetryAt = &at
			outcome = "retry"
		}
		if _, serr := c.store.FailJob(sctx, opts); serr != nil {
			logFinalizeError(log, serr, err, "record job failure failed")
			return
		}
		ev := log.Warn()
		if !retry {
			ev = log.Error()
		}
		ev.Err(err).Dur("took", took).Bool("retry", retry).Msg("job attempt failed")
	}
	attrs := metric.WithAttributes(
		attribute.String("kind", j.Kind),
		attribute.String("queue", j.Queue),
		attribute.String("outcome", outcome),
	)
	c.metrics.completed.Add(sctx, 1, attrs)
	c.metrics.duration.Record(sctx, took.Seconds(), attrs)
}

// call runs w and turns a panic into an error.
func call(ctx context.Context, w worker, args []byte) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v\n%s", r, debug.Stack())
		}
	}()
	return w(ctx, args)
}
