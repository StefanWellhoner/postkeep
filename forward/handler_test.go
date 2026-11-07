package forward_test

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/forward"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

func newClient(t *testing.T) (*postkeep.Client, *sqlite.DB) {
	t.Helper()
	db, err := sqlite.OpenDB(context.Background(), filepath.Join(t.TempDir(), "pk.db"), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	c, err := postkeep.New(db, postkeep.Options{
		PollInterval: 10 * time.Millisecond,
		RetryBackoff: func(int) time.Duration { return 0 },
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, db
}

func startClient(t *testing.T, c *postkeep.Client) {
	t.Helper()
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Stop(context.Background()) })
}

func waitJob(t *testing.T, db store.Store, id int64, want store.JobState) store.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		j, err := db.GetJob(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if j.State == want {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %d state = %s, want %s (last error %q)", id, j.State, want, j.LastError)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// ingest routes one webhook-like event to f's kind and returns its job.
func ingest(t *testing.T, c *postkeep.Client, f *forward.Forwarder, e store.NewEvent, maxAttempts int) store.Job {
	t.Helper()
	if err := c.AddRule(postkeep.Rule{Source: "webhook", Kind: f.Kind(), MaxAttempts: maxAttempts}); err != nil {
		t.Fatal(err)
	}
	_, jobs, err := c.Ingest(context.Background(), e)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("ingest: jobs %v err %v", jobs, err)
	}
	return jobs[0]
}

// Acceptance (Parker, PK-34): inbound Authorization, Cookie,
// Proxy-Authorization and hop-by-hop headers never reach the target; the
// original body bytes do.
func TestHandlerNeverForwardsInboundHeaders(t *testing.T) {
	srv := newRecorder(t, nil)
	c, db := newClient(t)
	tg := localTarget("leak", srv.URL)
	tg.Headers = map[string]string{"X-Configured": "yes"}
	f := mustNew(t, tg)
	var results atomic.Int32
	if err := forward.Register(c, f, func(_ context.Context, res forward.Result, err error) {
		if err == nil && res.StatusCode == 204 {
			results.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	startClient(t, c)

	inbound := map[string]string{
		"Authorization":       "Bearer inbound-secret",
		"Cookie":              "session=inbound-secret",
		"Proxy-Authorization": "Basic inbound-secret",
		"Connection":          "keep-alive, X-Hop",
		"Keep-Alive":          "timeout=5",
		"Te":                  "trailers",
		"Transfer-Encoding":   "chunked",
		"Upgrade":             "h2c",
		"X-Hop":               "inbound-secret",
		"X-Forwarded-For":     "203.0.113.9",
		"Host":                "inbound.example",
		"Content-Type":        "application/x-inbound",
		":method":             "POST",
		":path":               "/in/gh",
	}
	body := []byte(`{"raw":"bytes","n":1}` + "\n")
	j := ingest(t, c, f, store.NewEvent{Source: "webhook", Endpoint: "gh", Headers: inbound, Body: body}, 3)
	waitJob(t, db, j.ID, store.JobStateCompleted)

	got := srv.last(t)
	if string(got.Body) != string(body) {
		t.Fatalf("body = %q", got.Body)
	}
	if got.Header.Get("X-Configured") != "yes" {
		t.Fatalf("configured header missing: %v", got.Header)
	}
	for k, vs := range got.Header {
		for _, v := range vs {
			if strings.Contains(v, "inbound") {
				t.Errorf("inbound value leaked in %s: %q", k, v)
			}
		}
	}
	for _, k := range []string{"Authorization", "Cookie", "Proxy-Authorization", "X-Hop", "X-Forwarded-For", "Upgrade", "Te", "Keep-Alive"} {
		if v := got.Header.Get(k); v != "" {
			t.Errorf("inbound header %s reached target: %q", k, v)
		}
	}
	if results.Load() != 1 {
		t.Fatalf("result hook calls = %d", results.Load())
	}
}

// A redirect is a failed (retryable) attempt: the job retries, then fails
// at MaxAttempts.
func TestHandlerRedirectFailsAttempt(t *testing.T) {
	srv := newRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example/", http.StatusFound)
	})
	c, db := newClient(t)
	f := mustNew(t, localTarget("redir", srv.URL))
	if err := forward.Register(c, f, nil); err != nil {
		t.Fatal(err)
	}
	startClient(t, c)
	j := ingest(t, c, f, store.NewEvent{Source: "webhook", Body: []byte("x")}, 2)
	j = waitJob(t, db, j.ID, store.JobStateFailed)
	if j.Attempt != 2 || !strings.Contains(j.LastError, "redirect refused") || srv.hits.Load() != 2 {
		t.Fatalf("job = %+v hits = %d", j, srv.hits.Load())
	}
}

// Non-2xx is retried; a later 2xx completes the job.
func TestHandlerRetriesThenSucceeds(t *testing.T) {
	var n atomic.Int32
	srv := newRecorder(t, func(w http.ResponseWriter, _ *http.Request) {
		if n.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	c, db := newClient(t)
	f := mustNew(t, localTarget("flaky", srv.URL))
	if err := forward.Register(c, f, nil); err != nil {
		t.Fatal(err)
	}
	startClient(t, c)
	j := ingest(t, c, f, store.NewEvent{Source: "webhook", Body: []byte("x")}, 3)
	if j = waitJob(t, db, j.ID, store.JobStateCompleted); j.Attempt != 2 {
		t.Fatalf("job = %+v", j)
	}
}
