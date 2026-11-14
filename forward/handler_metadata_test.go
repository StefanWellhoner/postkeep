package forward_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/forward"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

func attemptsOf(t *testing.T, db store.Store, jobID int64) []store.Attempt {
	t.Helper()
	as, err := db.ListAttempts(context.Background(), jobID, 0)
	if err != nil {
		t.Fatal(err)
	}
	return as
}

func TestHandlerPersistsRetryThenSuccess(t *testing.T) {
	var n atomic.Int32
	srv := newRecorder(t, func(w http.ResponseWriter, _ *http.Request) {
		if n.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, "unavailable")
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	})
	c, db := newClient(t)
	var hooks atomic.Int32
	f := mustNew(t, localTarget("flaky-meta", srv.URL))
	if err := forward.Register(c, f, func(context.Context, forward.Result, error) { hooks.Add(1) }); err != nil {
		t.Fatal(err)
	}
	startClient(t, c)
	j := ingest(t, c, f, store.NewEvent{Source: "webhook", Body: []byte("x")}, 3)
	if j = waitJob(t, db, j.ID, store.JobStateCompleted); j.Attempt != 2 {
		t.Fatalf("job = %+v", j)
	}
	as := attemptsOf(t, db, j.ID)
	if len(as) != 2 || hooks.Load() != 2 {
		t.Fatalf("attempts=%d hooks=%d, want 2 and 2: %+v", len(as), hooks.Load(), as)
	}
	if as[0].Number != 1 || as[0].HTTPStatus == nil || *as[0].HTTPStatus != 503 ||
		string(as[0].Output) != "unavailable" || as[0].Error == "" || as[0].OutputTruncated {
		t.Fatalf("first attempt = %+v", as[0])
	}
	if as[1].Number != 2 || as[1].HTTPStatus == nil || *as[1].HTTPStatus != 200 ||
		string(as[1].Output) != "ok" || as[1].Error != "" || as[1].OutputTruncated {
		t.Fatalf("second attempt = %+v", as[1])
	}
}

func TestHandlerPersistsExhaustedFailures(t *testing.T) {
	srv := newRecorder(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "nope")
	})
	c, db := newClient(t)
	f := mustNew(t, localTarget("dead", srv.URL))
	if err := forward.Register(c, f, nil); err != nil {
		t.Fatal(err)
	}
	startClient(t, c)
	j := ingest(t, c, f, store.NewEvent{Source: "webhook", Body: []byte("x")}, 2)
	j = waitJob(t, db, j.ID, store.JobStateFailed)
	as := attemptsOf(t, db, j.ID)
	if len(as) != 2 || j.Attempt != 2 {
		t.Fatalf("job=%+v attempts=%+v", j, as)
	}
	for i, a := range as {
		if a.Number != i+1 || a.HTTPStatus == nil || *a.HTTPStatus != 502 ||
			string(a.Output) != "nope" || a.Error == "" || !strings.Contains(a.Error, "unexpected status") {
			t.Fatalf("attempt %d = %+v", i, a)
		}
	}
}

func TestHandlerPersistsCaptureAndStorageCaps(t *testing.T) {
	const maxOut = store.MaxAttemptOutputBytes // 64 KiB
	tests := []struct {
		name       string
		capture    int64
		body       int
		wantStored int
		wantOrig   int64
		wantTrunc  bool
		status     int
	}{
		{"exact storage cap", 0, maxOut, maxOut, int64(maxOut), false, http.StatusOK},
		{"storage cap+1", maxOut + 10, maxOut + 1, maxOut, int64(maxOut + 1), true, http.StatusOK},
		{"capture below storage cap", 100, 1000, 100, 100, true, http.StatusOK},
		{"capture above storage cap", maxOut + 50, maxOut + 50 + 1, maxOut, int64(maxOut + 50), true, http.StatusOK},
		{"failed over cap", maxOut + 10, maxOut + 1, maxOut, int64(maxOut + 1), true, http.StatusInternalServerError},
		{"binary over cap", maxOut + 10, maxOut + 3, maxOut, int64(maxOut + 3), true, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := make([]byte, tt.body)
			for i := range body {
				body[i] = byte(i)
			}
			srv := newRecorder(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write(body)
			})
			c, db := newClient(t)
			tg := localTarget("cap", srv.URL)
			tg.MaxResponseBytes = tt.capture
			f := mustNew(t, tg)
			if err := forward.Register(c, f, nil); err != nil {
				t.Fatal(err)
			}
			startClient(t, c)
			j := ingest(t, c, f, store.NewEvent{Source: "webhook", Body: []byte("x")}, 1)
			wantState := store.JobStateCompleted
			if tt.status >= 300 {
				wantState = store.JobStateFailed
			}
			waitJob(t, db, j.ID, wantState)
			as := attemptsOf(t, db, j.ID)
			if len(as) != 1 {
				t.Fatalf("attempts = %+v", as)
			}
			a := as[0]
			if a.HTTPStatus == nil || *a.HTTPStatus != tt.status {
				t.Fatalf("status = %v, want %d", a.HTTPStatus, tt.status)
			}
			if len(a.Output) != tt.wantStored || a.OutputTruncated != tt.wantTrunc ||
				a.OutputOriginalSize == nil || *a.OutputOriginalSize != tt.wantOrig {
				t.Fatalf("len=%d trunc=%v orig=%v, want len=%d trunc=%v orig=%d",
					len(a.Output), a.OutputTruncated, a.OutputOriginalSize, tt.wantStored, tt.wantTrunc, tt.wantOrig)
			}
			if !bytes.Equal(a.Output, body[:tt.wantStored]) {
				t.Fatal("stored output is not a byte-prefix of the response")
			}
		})
	}
}

func TestHandlerPersistsPartial2xxBody(t *testing.T) {
	srv := newRecorder(t, rawStatus(http.StatusOK, "partial"))
	c, db := newClient(t)
	f := mustNew(t, localTarget("eof-meta", srv.URL))
	if err := forward.Register(c, f, nil); err != nil {
		t.Fatal(err)
	}
	startClient(t, c)
	j := ingest(t, c, f, store.NewEvent{Source: "webhook", Body: []byte("x")}, 1)
	waitJob(t, db, j.ID, store.JobStateCompleted)
	as := attemptsOf(t, db, j.ID)
	if len(as) != 1 || as[0].HTTPStatus == nil || *as[0].HTTPStatus != 200 ||
		string(as[0].Output) != "partial" || as[0].Error != "" {
		t.Fatalf("attempt = %+v", as)
	}
}

func TestHandlerMissingEventHasNullHTTPStatus(t *testing.T) {
	c, db := newClient(t)
	// No server needed: the event id does not exist.
	f := mustNew(t, localTarget("missing", "http://127.0.0.1:1/"))
	if err := forward.Register(c, f, nil); err != nil {
		t.Fatal(err)
	}
	startClient(t, c)
	j, err := c.Enqueue(context.Background(), f.Kind(), postkeep.EventArgs{EventID: 424242}, postkeep.EnqueueOpts{MaxAttempts: 3})
	if err != nil {
		t.Fatal(err)
	}
	j = waitJob(t, db, j.ID, store.JobStateFailed)
	if j.Attempt != 1 || !strings.Contains(j.LastError, "not found") {
		t.Fatalf("job = %+v", j)
	}
	as := attemptsOf(t, db, j.ID)
	if len(as) != 1 || as[0].HTTPStatus != nil || as[0].Output != nil || as[0].OutputTruncated {
		t.Fatalf("missing-event attempt = %+v", as)
	}
}

func TestHandlerNoResponseHasNullHTTPStatus(t *testing.T) {
	c, db := newClient(t)
	// Closed port: dial fails, no HTTP status.
	f := mustNew(t, localTarget("down", "http://127.0.0.1:1/"))
	if err := forward.Register(c, f, nil); err != nil {
		t.Fatal(err)
	}
	startClient(t, c)
	j := ingest(t, c, f, store.NewEvent{Source: "webhook", Body: []byte("x")}, 1)
	j = waitJob(t, db, j.ID, store.JobStateFailed)
	as := attemptsOf(t, db, j.ID)
	if len(as) != 1 || as[0].HTTPStatus != nil || as[0].Error == "" {
		t.Fatalf("job=%+v attempt=%+v", j, as)
	}
}

// PK-41: a job that has exhausted automatic retries can be manually retried
// and then succeeds against the same fixed HTTP target.
func TestHandlerManualRetryAfterExhaustion(t *testing.T) {
	var n atomic.Int32
	srv := newRecorder(t, func(w http.ResponseWriter, _ *http.Request) {
		if n.Add(1) <= 2 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, "nope")
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	})
	c, db := newClient(t)
	f := mustNew(t, localTarget("fixed", srv.URL))
	if err := forward.Register(c, f, nil); err != nil {
		t.Fatal(err)
	}
	startClient(t, c)
	j := ingest(t, c, f, store.NewEvent{Source: "webhook", Body: []byte("x")}, 2)
	j = waitJob(t, db, j.ID, store.JobStateFailed)
	if j.Attempt != 2 {
		t.Fatalf("exhausted job = %+v, want attempt 2", j)
	}

	got, err := c.Retry(context.Background(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != store.JobStatePending {
		t.Fatalf("Retry = %+v, want pending", got)
	}

	j = waitJob(t, db, j.ID, store.JobStateCompleted)
	if n.Load() != 3 || j.Attempt != 3 {
		t.Fatalf("after manual retry job=%+v hits=%d, want attempt 3 and 3 hits", j, n.Load())
	}
	as := attemptsOf(t, db, j.ID)
	if len(as) != 3 {
		t.Fatalf("attempts = %+v, want 3", as)
	}
	last := as[2]
	if last.Number != 3 || last.HTTPStatus == nil || *last.HTTPStatus != 200 ||
		string(last.Output) != "ok" || last.Error != "" {
		t.Fatalf("successful attempt = %+v", last)
	}
}
