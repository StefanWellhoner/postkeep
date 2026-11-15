package forward_test

import (
	"context"
	"net/http"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/forward"
)

func TestDoRecordsAttemptDuration(t *testing.T) {
	sink := newRecorder(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	f, err := forward.New(forward.Target{Name: "sink", URL: sink.URL, AllowPrivateNetworks: true}, nopLog)
	if err != nil {
		t.Fatal(err)
	}
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	if err := f.UseMeter(mp.Meter("test")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Do(context.Background(), []byte("x")); err != nil {
		t.Fatal(err)
	}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	var count uint64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != forward.MetricHTTPTargetAttemptDuration {
				continue
			}
			for _, dp := range m.Data.(metricdata.Histogram[float64]).DataPoints {
				if v, ok := dp.Attributes.Value(attribute.Key("target")); ok && v.AsString() == "sink" {
					count += dp.Count
				}
			}
		}
	}
	if count != 1 {
		t.Fatalf("duration count = %d, want 1", count)
	}
}
