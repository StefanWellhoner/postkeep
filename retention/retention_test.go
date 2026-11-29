package retention_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/retention"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// fakeStore embeds store.Store so only PurgeOlderThan needs implementing.
type fakeStore struct {
	store.Store
	mu      sync.Mutex
	cutoffs []time.Time
	n       int64
	err     error
}

func (f *fakeStore) PurgeOlderThan(_ context.Context, cutoff time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cutoffs = append(f.cutoffs, cutoff)
	return f.n, f.err
}

func (f *fakeStore) calls() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.cutoffs) }

type vacuumStore struct {
	*fakeStore
	pages []int
	err   error
}

func (v *vacuumStore) IncrementalVacuum(_ context.Context, pages int) error {
	v.pages = append(v.pages, pages)
	return v.err
}

var now = time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)

func newRunner(t *testing.T, s store.Store, buf *bytes.Buffer, r sdkmetric.Reader) *retention.Runner {
	t.Helper()
	opts := retention.Options{
		Logger: zerolog.New(buf),
		Now:    func() time.Time { return now },
	}
	if r != nil {
		opts.Meter = sdkmetric.NewMeterProvider(sdkmetric.WithReader(r)).Meter("test")
	}
	rn, err := retention.New(s, opts)
	if err != nil {
		t.Fatal(err)
	}
	return rn
}

func counter(t *testing.T, r *sdkmetric.ManualReader) int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name == retention.MetricEventsPurged {
				var sum int64
				for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
					sum += dp.Value
				}
				return sum
			}
		}
	}
	return 0
}

func TestRunOnceCutoffMetricAndLog(t *testing.T) {
	fs := &fakeStore{n: 3}
	var buf bytes.Buffer
	reader := sdkmetric.NewManualReader()
	n, err := newRunner(t, fs, &buf, reader).RunOnce(context.Background())
	if err != nil || n != 3 {
		t.Fatalf("RunOnce = %d, %v", n, err)
	}
	if want := now.Add(-7 * 24 * time.Hour); !fs.cutoffs[0].Equal(want) {
		t.Fatalf("cutoff = %v, want %v", fs.cutoffs[0], want)
	}
	if got := counter(t, reader); got != 3 {
		t.Fatalf("counter = %d, want 3", got)
	}
	if lines := strings.Count(buf.String(), "\n"); lines != 1 {
		t.Fatalf("want 1 log line, got %d: %s", lines, buf.String())
	}
	if !strings.Contains(buf.String(), `"events_purged":3`) || !strings.Contains(buf.String(), `"vacuumed":false`) {
		t.Fatalf("log = %s", buf.String())
	}
}

func TestRunOnceVacuumsWhenSupported(t *testing.T) {
	vs := &vacuumStore{fakeStore: &fakeStore{n: 1}}
	var buf bytes.Buffer
	if _, err := newRunner(t, vs, &buf, nil).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(vs.pages) != 1 || vs.pages[0] != retention.DefaultVacuumPages {
		t.Fatalf("vacuum calls = %v, want [%d]", vs.pages, retention.DefaultVacuumPages)
	}
	if !strings.Contains(buf.String(), `"vacuumed":true`) {
		t.Fatalf("log = %s", buf.String())
	}
}

func TestRunOncePurgeErrorSkipsVacuum(t *testing.T) {
	boom := errors.New("boom")
	vs := &vacuumStore{fakeStore: &fakeStore{err: boom}}
	var buf bytes.Buffer
	if _, err := newRunner(t, vs, &buf, nil).RunOnce(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if len(vs.pages) != 0 {
		t.Fatal("vacuum ran after failed purge")
	}
	if !strings.Contains(buf.String(), `"level":"error"`) || strings.Count(buf.String(), "\n") != 1 {
		t.Fatalf("log = %s", buf.String())
	}
}

func TestRunOnceVacuumErrorStillCounts(t *testing.T) {
	boom := errors.New("vac")
	vs := &vacuumStore{fakeStore: &fakeStore{n: 2}, err: boom}
	var buf bytes.Buffer
	reader := sdkmetric.NewManualReader()
	n, err := newRunner(t, vs, &buf, reader).RunOnce(context.Background())
	if !errors.Is(err, boom) || n != 2 {
		t.Fatalf("RunOnce = %d, %v", n, err)
	}
	if got := counter(t, reader); got != 2 {
		t.Fatalf("counter = %d", got)
	}
}

func TestRunFirstTickImmediateAndStops(t *testing.T) {
	fs := &fakeStore{}
	rn, err := retention.New(fs, retention.Options{
		Interval: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- rn.Run(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for fs.calls() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if fs.calls() != 1 {
		t.Fatalf("calls = %d, want 1 immediate run", fs.calls())
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v", err)
	}
}

func TestRunRepeatsOnInterval(t *testing.T) {
	fs := &fakeStore{}
	rn, _ := retention.New(fs, retention.Options{Interval: 5 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- rn.Run(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for fs.calls() < 3 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if fs.calls() < 3 {
		t.Fatalf("calls = %d, want >= 3", fs.calls())
	}
}

func TestRunOnceCancelledLogsDebugNotError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fs := &fakeStore{err: context.Canceled}
	var buf bytes.Buffer
	if _, err := newRunner(t, fs, &buf, nil).RunOnce(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(buf.String(), `"level":"debug"`) || strings.Contains(buf.String(), `"level":"error"`) {
		t.Fatalf("log = %s", buf.String())
	}
}
