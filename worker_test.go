package postkeep

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

func TestHandlerTimeoutJustUnderLease(t *testing.T) {
	tests := []struct {
		name  string
		lease time.Duration
		want  time.Duration
	}{
		{"default lease subtracts a second", 5 * time.Minute, 5*time.Minute - time.Second},
		{"short lease uses 90 percent", 2 * time.Second, 1800 * time.Millisecond},
		{"millisecond lease stays positive", time.Millisecond, time.Millisecond * 9 / 10},
		{"zero lease is unchanged", 0, 0},
		{"negative lease is unchanged", -time.Second, -time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := handlerTimeout(tt.lease)
			if got != tt.want {
				t.Fatalf("handlerTimeout(%v) = %v, want %v", tt.lease, got, tt.want)
			}
			if tt.lease > 0 && got >= tt.lease {
				t.Fatalf("handlerTimeout(%v) = %v, want strictly under the lease", tt.lease, got)
			}
		})
	}
}

type finalizeErrStore struct {
	store.Store
	err error
}

func (s finalizeErrStore) CompleteJob(context.Context, store.CompleteOpts) (store.Job, error) {
	return store.Job{}, s.err
}

func (s finalizeErrStore) FailJob(context.Context, store.FailOpts) (store.Job, error) {
	return store.Job{}, s.err
}

func TestRunJobLogsStaleFinalizeAtWarn(t *testing.T) {
	tests := []struct {
		name      string
		handler   worker
		storeErr  error
		wantLevel string
		wantMsg   string
	}{
		{
			name:      "complete conflict",
			handler:   func(context.Context, []byte) error { return nil },
			storeErr:  store.ErrConflict,
			wantLevel: "warn",
			wantMsg:   "stale job finalization ignored",
		},
		{
			name:      "fail conflict",
			handler:   func(context.Context, []byte) error { return errors.New("boom") },
			storeErr:  store.ErrConflict,
			wantLevel: "warn",
			wantMsg:   "stale job finalization ignored",
		},
		{
			name:      "complete store error",
			handler:   func(context.Context, []byte) error { return nil },
			storeErr:  errors.New("disk full"),
			wantLevel: "error",
			wantMsg:   "record job completion failed",
		},
		{
			name:      "fail store error",
			handler:   func(context.Context, []byte) error { return errors.New("boom") },
			storeErr:  errors.New("disk full"),
			wantLevel: "error",
			wantMsg:   "record job failure failed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := sqlite.OpenDB(context.Background(), filepath.Join(t.TempDir(), "pk.db"), sqlite.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })

			var logs bytes.Buffer
			reader := sdkmetric.NewManualReader()
			mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
			attempts, err := mp.Meter(instrumentationName).Int64Counter(MetricJobAttempts)
			if err != nil {
				t.Fatal(err)
			}
			c := &Client{
				store:    finalizeErrStore{Store: db, err: tt.storeErr},
				log:      zerolog.New(&logs),
				attempts: attempts,
				opts: Options{
					WorkerID:     "w1",
					Lease:        time.Minute,
					Now:          time.Now,
					RetryBackoff: DefaultRetryBackoff,
				},
				workers: map[string]worker{"k": tt.handler},
			}
			c.runJob(context.Background(), store.Job{ID: 1, Kind: "k", Queue: "q", Attempt: 1, MaxAttempts: 3})

			got := logs.String()
			if !strings.Contains(got, `"level":"`+tt.wantLevel+`"`) {
				t.Fatalf("log level missing %q in %s", tt.wantLevel, got)
			}
			if !strings.Contains(got, `"message":"`+tt.wantMsg+`"`) {
				t.Fatalf("log message missing %q in %s", tt.wantMsg, got)
			}
			if tt.wantLevel == "warn" && strings.Contains(got, `"level":"error"`) {
				t.Fatalf("stale finalize logged at error: %s", got)
			}
			if tt.wantLevel == "error" && strings.Contains(got, `"level":"warn"`) {
				t.Fatalf("store error logged at warn: %s", got)
			}

			var rm metricdata.ResourceMetrics
			if err := reader.Collect(context.Background(), &rm); err != nil {
				t.Fatal(err)
			}
			var total int64
			for _, sm := range rm.ScopeMetrics {
				for _, m := range sm.Metrics {
					if m.Name == MetricJobAttempts {
						for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
							total += dp.Value
						}
					}
				}
			}
			if total != 0 {
				t.Fatalf("%s = %d, want 0 (finalize error must not count an attempt)", MetricJobAttempts, total)
			}
		})
	}
}
