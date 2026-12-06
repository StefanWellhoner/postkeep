package postkeep_test

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

func meterClient(t *testing.T, db store.Store) (*postkeep.Client, *sdkmetric.ManualReader) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	c := newClient(t, db, postkeep.Options{
		MeterProvider:    sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)),
		DisableRetention: true,
	})
	return c, reader
}

func collect(t *testing.T, reader *sdkmetric.ManualReader) metricdata.ResourceMetrics {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	return rm
}

func sumByAttr(t *testing.T, rm metricdata.ResourceMetrics, name, key, value string) int64 {
	t.Helper()
	var total int64
	found := false
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			found = true
			for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
				if v, ok := dp.Attributes.Value(attribute.Key(key)); ok && v.AsString() == value {
					total += dp.Value
				}
			}
		}
	}
	if !found {
		t.Fatalf("metric %s not found", name)
	}
	return total
}

func gaugeByAttrs(t *testing.T, rm metricdata.ResourceMetrics, name string, want map[string]string) int64 {
	t.Helper()
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			for _, dp := range m.Data.(metricdata.Gauge[int64]).DataPoints {
				ok := true
				for k, v := range want {
					got, has := dp.Attributes.Value(attribute.Key(k))
					if !has || got.AsString() != v {
						ok = false
						break
					}
				}
				if ok {
					return dp.Value
				}
			}
			t.Fatalf("%s: no point matching %v", name, want)
		}
	}
	t.Fatalf("metric %s not found", name)
	return 0
}

func histogramCount(t *testing.T, rm metricdata.ResourceMetrics, name string) uint64 {
	t.Helper()
	var n uint64
	found := false
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			found = true
			for _, dp := range m.Data.(metricdata.Histogram[float64]).DataPoints {
				n += dp.Count
			}
		}
	}
	if !found {
		t.Fatalf("metric %s not found", name)
	}
	return n
}

func TestIngestIncrementsEventsBySource(t *testing.T) {
	c, reader := meterClient(t, openDB(t))
	if _, _, err := c.Ingest(context.Background(), store.NewEvent{Source: "webhook", Body: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Ingest(context.Background(), store.NewEvent{Source: "webhook", Body: []byte("y")}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Ingest(context.Background(), store.NewEvent{Source: "cli", Body: []byte("z")}); err != nil {
		t.Fatal(err)
	}
	rm := collect(t, reader)
	if got := sumByAttr(t, rm, postkeep.MetricEventsIngested, "source", "webhook"); got != 2 {
		t.Fatalf("webhook ingested = %d, want 2", got)
	}
	if got := sumByAttr(t, rm, postkeep.MetricEventsIngested, "source", "cli"); got != 1 {
		t.Fatalf("cli ingested = %d, want 1", got)
	}
}

func TestIngestIncrementsDuplicatesBySource(t *testing.T) {
	c, reader := meterClient(t, openDB(t))
	in := store.NewEvent{Source: "webhook", Endpoint: "orders", Body: []byte("x"), DedupeKey: "d-1"}
	if _, _, err := c.Ingest(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Ingest(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Ingest(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	rm := collect(t, reader)
	if got := sumByAttr(t, rm, postkeep.MetricEventsIngested, "source", "webhook"); got != 1 {
		t.Fatalf("ingested = %d, want 1", got)
	}
	if got := sumByAttr(t, rm, postkeep.MetricEventsDuplicates, "source", "webhook"); got != 2 {
		t.Fatalf("duplicates = %d, want 2", got)
	}
}

func TestQueueDepthByQueueAndState(t *testing.T) {
	db := openDB(t)
	c, reader := meterClient(t, db)
	if _, err := db.EnqueueJob(context.Background(), store.NewJob{Queue: "mail", Kind: "k", Args: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	rm := collect(t, reader)
	if got := gaugeByAttrs(t, rm, postkeep.MetricQueueDepth, map[string]string{"queue": "mail", "state": "pending"}); got != 1 {
		t.Fatalf("pending depth = %d, want 1", got)
	}
	if got := gaugeByAttrs(t, rm, postkeep.MetricQueueDepth, map[string]string{"queue": "mail", "state": "running"}); got != 0 {
		t.Fatalf("running depth = %d, want 0", got)
	}
	_ = c
}

func TestJobCompletionRecordsCountAndDuration(t *testing.T) {
	db := openDB(t)
	c, reader := meterClient(t, db)
	if err := postkeep.Register(c, "k", func(context.Context, args) error {
		time.Sleep(5 * time.Millisecond)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	start(t, c)
	j, err := c.Enqueue(context.Background(), "k", args{}, postkeep.EnqueueOpts{Queue: "q"})
	if err != nil {
		t.Fatal(err)
	}
	waitState(t, db, j.ID, store.JobStateCompleted)
	rm := collect(t, reader)
	if got := sumByAttr(t, rm, postkeep.MetricJobsCompleted, "outcome", "completed"); got != 1 {
		t.Fatalf("completed = %d, want 1", got)
	}
	if got := sumByAttr(t, rm, postkeep.MetricJobsCompleted, "queue", "q"); got != 1 {
		t.Fatalf("queue q = %d, want 1", got)
	}
	if n := histogramCount(t, rm, postkeep.MetricJobDuration); n != 1 {
		t.Fatalf("duration count = %d, want 1", n)
	}
}
