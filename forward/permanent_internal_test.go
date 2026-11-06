package forward

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

// Failures a retry cannot fix (blocked destination, missing event) fail the
// job on the first attempt even with attempts left, and nothing is sent.
func TestHandlerPermanentFailures(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	db, err := sqlite.OpenDB(context.Background(), filepath.Join(t.TempDir(), "pk.db"), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	c, err := postkeep.New(db, postkeep.Options{PollInterval: 10 * time.Millisecond, RetryBackoff: func(int) time.Duration { return 0 }})
	if err != nil {
		t.Fatal(err)
	}
	f, err := New(Target{Name: "rebind", URL: "http://hooks.example.com/"}, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	loopback := srv.Listener.Addr().String()
	f.rewriteAddr = func(string) string { return loopback } // "DNS" answers loopback
	if err := Register(c, f, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Stop(context.Background()) }()

	ctx := context.Background()
	if err := c.AddRule(postkeep.Rule{Source: "webhook", Kind: f.Kind(), MaxAttempts: 5}); err != nil {
		t.Fatal(err)
	}
	_, jobs, err := c.Ingest(ctx, store.NewEvent{Source: "webhook", Body: []byte("x")})
	if err != nil || len(jobs) != 1 {
		t.Fatalf("ingest: %v %v", jobs, err)
	}
	missing, err := c.Enqueue(ctx, f.Kind(), postkeep.EventArgs{EventID: 424242}, postkeep.EnqueueOpts{MaxAttempts: 5})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		id      int64
		wantErr string
	}{
		{"blocked destination", jobs[0].ID, "not public"},
		{"missing event", missing.ID, "not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deadline := time.Now().Add(5 * time.Second)
			for {
				j, err := db.GetJob(ctx, tt.id)
				if err != nil {
					t.Fatal(err)
				}
				if j.State == store.JobStateFailed {
					if j.Attempt != 1 || !strings.Contains(j.LastError, tt.wantErr) {
						t.Fatalf("job = %+v", j)
					}
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("job state %s, last error %q", j.State, j.LastError)
				}
				time.Sleep(2 * time.Millisecond)
			}
		})
	}
	if hits.Load() != 0 {
		t.Fatalf("blocked target received %d requests", hits.Load())
	}
}
