package forward

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// MetricHTTPTargetAttemptDuration is the wall time of one HTTP target
// attempt, in seconds, with attributes target and outcome (success, error).
const MetricHTTPTargetAttemptDuration = "postkeep_http_target_attempt_duration_seconds"

// UseMeter records MetricHTTPTargetAttemptDuration on later Do calls.
// A nil meter is ignored. postkeepd and Register call this with the
// Client's meter so embedders get the same series when they pass a
// MeterProvider.
func (f *Forwarder) UseMeter(meter metric.Meter) error {
	if f == nil || meter == nil {
		return nil
	}
	h, err := meter.Float64Histogram(MetricHTTPTargetAttemptDuration,
		metric.WithDescription("HTTP target attempt duration by target and outcome."),
		metric.WithUnit("s"))
	if err != nil {
		return err
	}
	f.latency = h
	f.hasLatency = true
	return nil
}

func (f *Forwarder) observeAttempt(ctx context.Context, res Result, err error) {
	if f == nil || !f.hasLatency {
		return
	}
	outcome := "success"
	if err != nil {
		outcome = "error"
	}
	f.latency.Record(ctx, res.Duration.Seconds(), metric.WithAttributes(
		attribute.String("target", res.Target),
		attribute.String("outcome", outcome),
	))
}
