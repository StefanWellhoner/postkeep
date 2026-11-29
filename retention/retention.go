// Package retention runs the fixed 7-day event retention purge against any
// store.Store driver.
//
// The root postkeep.Client starts a Runner by default; embedders that do not
// use the Client can start one themselves with Run.
package retention

import (
	"context"
	"errors"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// Retention is how long events are kept. It is fixed for now; a config knob
// is tracked separately (PK-11).
const Retention = 7 * 24 * time.Hour

// DefaultInterval is how often Run purges when Options.Interval is zero.
const DefaultInterval = time.Hour

// DefaultVacuumPages is the page cap passed to IncrementalVacuum after each
// purge. 1000 is the bound from the PK-80 security-review fix, so a large
// freelist cannot stall the writer for one unbounded vacuum. Leftover free
// pages are picked up on later runs. IncrementalVacuum itself still accepts
// pages <= 0 to free the whole freelist when called directly.
const DefaultVacuumPages = 1000

// MetricEventsPurged is the OTel counter incremented by events removed.
const MetricEventsPurged = "postkeep_events_purged"

// Vacuumer is implemented by stores that can return freed pages to the
// filesystem (e.g. *sqlite.DB). It is deliberately not part of store.Store.
type Vacuumer interface {
	IncrementalVacuum(ctx context.Context, pages int) error
}

// Options configures a Runner. Zero values select defaults.
type Options struct {
	Interval time.Duration    // default DefaultInterval
	Logger   zerolog.Logger   // zero value logs nothing
	Meter    metric.Meter     // default noop meter
	Now      func() time.Time // default time.Now
}

// Runner purges events older than Retention from a store.
type Runner struct {
	store    store.Store
	interval time.Duration
	log      zerolog.Logger
	now      func() time.Time
	purged   metric.Int64Counter
}

// New builds a Runner. It only fails if the counter cannot be created.
func New(s store.Store, opts Options) (*Runner, error) {
	if opts.Interval <= 0 {
		opts.Interval = DefaultInterval
	}
	if opts.Meter == nil {
		opts.Meter = noop.NewMeterProvider().Meter("postkeep/retention")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	c, err := opts.Meter.Int64Counter(MetricEventsPurged,
		metric.WithDescription("Events removed by the retention purge."),
		metric.WithUnit("{event}"))
	if err != nil {
		return nil, err
	}
	return &Runner{store: s, interval: opts.Interval, log: opts.Logger, now: opts.Now, purged: c}, nil
}

// RunOnce purges events created before now-Retention, vacuums if the store
// supports it, records the metric and logs one line. It returns the number
// of events purged. The SQLite driver purges in batches; the vacuum, when
// supported, is capped at DefaultVacuumPages.
func (r *Runner) RunOnce(ctx context.Context) (int64, error) {
	start := r.now()
	cutoff := start.Add(-Retention)
	n, err := r.store.PurgeOlderThan(ctx, cutoff)
	vacuumed := false
	if err == nil {
		if v, ok := r.store.(Vacuumer); ok {
			err = v.IncrementalVacuum(ctx, DefaultVacuumPages)
			vacuumed = err == nil
		}
	}
	if n > 0 {
		r.purged.Add(ctx, n)
	}
	took := r.now().Sub(start)
	if err != nil && ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		// Shutdown mid-run is not a failure worth an error line.
		r.log.Debug().Ctx(ctx).Err(err).Int64("events_purged", n).Msg("retention purge cancelled")
		return n, err
	}
	if err != nil {
		r.log.Error().Ctx(ctx).Err(err).
			Int64("events_purged", n).Time("cutoff", cutoff).Bool("vacuumed", vacuumed).Dur("took", took).
			Msg("retention purge failed")
		return n, err
	}
	r.log.Info().Ctx(ctx).
		Int64("events_purged", n).Time("cutoff", cutoff).Bool("vacuumed", vacuumed).Dur("took", took).
		Msg("retention purge")
	return n, nil
}

// Run calls RunOnce immediately and then every interval until ctx is done.
// Per-run errors are logged, not returned; Run returns ctx.Err().
func (r *Runner) Run(ctx context.Context) error {
	t := time.NewTicker(r.interval)
	defer t.Stop()
	for {
		_, _ = r.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}
