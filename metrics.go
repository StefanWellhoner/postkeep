package postkeep

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// Metric names recorded by the library and, in postkeepd, exported at
// GET /metrics via the OTel Prometheus exporter. All series are prefixed
// postkeep_.
const (
	// MetricEventsIngested counts successfully ingested events, by source.
	MetricEventsIngested = "postkeep_events_ingested_total"

	// MetricEventsDuplicates counts redeliveries folded into a live event
	// by non-empty dedupe key, by source (ADR-0007).
	MetricEventsDuplicates = "postkeep_events_duplicates_total"

	// MetricQueueDepth is the current number of jobs in a queue, by
	// queue and stored state (pending, running, failed).
	MetricQueueDepth = "postkeep_queue_depth"

	// MetricJobsCompleted counts finished job attempts, by queue, kind
	// and outcome (completed, retry, failed).
	MetricJobsCompleted = "postkeep_jobs_completed_total"

	// MetricJobDuration is the wall time of a finished job attempt, in
	// seconds, with the same attributes as MetricJobsCompleted.
	MetricJobDuration = "postkeep_job_duration_seconds"

	// MetricJobAttempts is the previous name of MetricJobsCompleted.
	//
	// Deprecated: use MetricJobsCompleted.
	MetricJobAttempts = MetricJobsCompleted
)

// queueDepthPage is how many queues we load per callback query. It is under
// the SQLite list cap (1000) and we page until a short result.
const queueDepthPage = 200

type clientMetrics struct {
	ingested   metric.Int64Counter
	duplicates metric.Int64Counter
	completed  metric.Int64Counter
	duration   metric.Float64Histogram
	depth      metric.Int64ObservableGauge
}

func newClientMetrics(meter metric.Meter) (clientMetrics, error) {
	var (
		m   clientMetrics
		err error
	)
	m.ingested, err = meter.Int64Counter(MetricEventsIngested,
		metric.WithDescription("Ingested events by source."),
		metric.WithUnit("{event}"))
	if err != nil {
		return clientMetrics{}, fmt.Errorf("postkeep: create %s: %w", MetricEventsIngested, err)
	}
	m.duplicates, err = meter.Int64Counter(MetricEventsDuplicates,
		metric.WithDescription("Suppressed redeliveries by source."),
		metric.WithUnit("{event}"))
	if err != nil {
		return clientMetrics{}, fmt.Errorf("postkeep: create %s: %w", MetricEventsDuplicates, err)
	}
	m.completed, err = meter.Int64Counter(MetricJobsCompleted,
		metric.WithDescription("Finished job attempts by queue, kind and outcome."),
		metric.WithUnit("{attempt}"))
	if err != nil {
		return clientMetrics{}, fmt.Errorf("postkeep: create %s: %w", MetricJobsCompleted, err)
	}
	m.duration, err = meter.Float64Histogram(MetricJobDuration,
		metric.WithDescription("Job attempt duration by queue, kind and outcome."),
		metric.WithUnit("s"))
	if err != nil {
		return clientMetrics{}, fmt.Errorf("postkeep: create %s: %w", MetricJobDuration, err)
	}
	m.depth, err = meter.Int64ObservableGauge(MetricQueueDepth,
		metric.WithDescription("Jobs currently in a queue, by queue and state."),
		metric.WithUnit("{job}"))
	if err != nil {
		return clientMetrics{}, fmt.Errorf("postkeep: create %s: %w", MetricQueueDepth, err)
	}
	return m, nil
}

// Meter returns the OTel meter the Client records on. Embedders can use
// it to add related instruments (for example HTTP target attempt latency
// in the forward package) under the same MeterProvider.
func (c *Client) Meter() metric.Meter {
	return c.opts.MeterProvider.Meter(instrumentationName)
}

func (c *Client) registerQueueDepth(meter metric.Meter) error {
	_, err := meter.RegisterCallback(c.observeQueueDepth, c.metrics.depth)
	if err != nil {
		return fmt.Errorf("postkeep: register %s: %w", MetricQueueDepth, err)
	}
	return nil
}

func (c *Client) observeQueueDepth(ctx context.Context, o metric.Observer) error {
	var after *store.QueueCursor
	for {
		stats, err := c.store.ListQueueStats(ctx, store.ListQueuesOpts{After: after, Limit: queueDepthPage})
		if err != nil {
			return err
		}
		if len(stats) == 0 {
			return nil
		}
		for _, s := range stats {
			q := attribute.String("queue", s.Name)
			o.ObserveInt64(c.metrics.depth, s.Depth, metric.WithAttributes(q, attribute.String("state", "pending")))
			o.ObserveInt64(c.metrics.depth, s.Running, metric.WithAttributes(q, attribute.String("state", "running")))
			o.ObserveInt64(c.metrics.depth, s.Failed, metric.WithAttributes(q, attribute.String("state", "failed")))
		}
		if len(stats) < queueDepthPage {
			return nil
		}
		after = &store.QueueCursor{Name: stats[len(stats)-1].Name}
	}
}
