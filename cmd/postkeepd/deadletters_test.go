package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

func doAPIBody(h http.Handler, method, path, contentType, body string, csrf bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if csrf {
		req.Header.Set(csrfRequestHeader, "1")
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

// deadLetter drives a fresh job on queue straight to the dead letter queue.
func deadLetter(t *testing.T, s store.Store, queue string) store.Job {
	t.Helper()
	ctx := context.Background()
	if _, err := s.EnqueueJob(ctx, store.NewJob{Queue: queue, Kind: "send", Args: []byte(`{}`), MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimJobs(ctx, store.ClaimOpts{Queue: queue, WorkerID: "w", Lease: time.Minute, Limit: 1})
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim: %v %+v", err, claimed)
	}
	f, err := s.FailJob(ctx, store.FailOpts{JobID: claimed[0].ID, WorkerID: "w", Attempt: claimed[0].Attempt, Error: "boom"})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func listIDs(t *testing.T, rr *httptest.ResponseRecorder) []int64 {
	t.Helper()
	var got jobsListJSON
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", rr.Body.Bytes(), err)
	}
	ids := make([]int64, len(got.Jobs))
	for i, j := range got.Jobs {
		ids[i] = j.ID
	}
	return ids
}

func TestAPIDeadLetterList(t *testing.T) {
	s := openTestDB(t)
	h := apiMux(s, nil, zerolog.Nop(), apiExtras{})
	a := deadLetter(t, s, "mail")
	b := deadLetter(t, s, "hooks")
	c := deadLetter(t, s, "mail")
	if _, err := s.EnqueueJob(context.Background(), store.NewJob{Queue: "mail", Kind: "send", MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		query    string
		wantCode int
		want     []int64
	}{
		{"all newest first", "", http.StatusOK, []int64{c.ID, b.ID, a.ID}},
		{"queue", "?queue=mail", http.StatusOK, []int64{c.ID, a.ID}},
		{"kind miss", "?kind=other", http.StatusOK, []int64{}},
		{"limit", "?limit=1", http.StatusOK, []int64{c.ID}},
		{"before", "?before=" + itoa(c.ID), http.StatusOK, []int64{b.ID, a.ID}},
		{"bad limit", "?limit=x", http.StatusBadRequest, nil},
		{"bad before", "?before=abc", http.StatusBadRequest, nil},
		{"unknown before", "?before=424242", http.StatusBadRequest, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rr := doAPI(h, http.MethodGet, "/api/dead-letters"+tt.query)
			if rr.Code != tt.wantCode {
				t.Fatalf("status = %d %s, want %d", rr.Code, rr.Body.Bytes(), tt.wantCode)
			}
			if tt.want != nil {
				if got := listIDs(t, rr); !slices.Equal(got, tt.want) {
					t.Fatalf("ids = %v, want %v", got, tt.want)
				}
			}
			if rr.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatal("unexpected CORS header")
			}
		})
	}

	t.Run("items expose last_error and failure_reason", func(t *testing.T) {
		rr := doAPI(h, http.MethodGet, "/api/dead-letters")
		var got deadLetterListJSON
		if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Jobs) != 3 {
			t.Fatalf("len = %d, want 3", len(got.Jobs))
		}
		for _, j := range got.Jobs {
			if j.LastError != "boom" || j.FailureReason != store.DeadLetterReasonExhausted {
				t.Fatalf("item %+v, want last_error boom and reason exhausted", j)
			}
		}
	})
}

func TestAPIDeadLettersMatchFailedJobs(t *testing.T) {
	s := openTestDB(t)
	h := apiMux(s, nil, zerolog.Nop(), apiExtras{})
	a := deadLetter(t, s, "mail")
	b := deadLetter(t, s, "hooks")
	if _, err := s.EnqueueJob(context.Background(), store.NewJob{Queue: "mail", Kind: "send", MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	cancelled, err := s.EnqueueJob(context.Background(), store.NewJob{Queue: "mail", Kind: "send", MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CancelJob(context.Background(), cancelled.ID); err != nil {
		t.Fatal(err)
	}
	_ = a
	_ = b
	tests := []struct {
		name string
		dlq  string
		jobs string
	}{
		{"all", "/api/dead-letters", "/api/jobs?state=failed"},
		{"queue", "/api/dead-letters?queue=mail", "/api/jobs?state=failed&queue=mail"},
		{"kind miss", "/api/dead-letters?kind=other", "/api/jobs?state=failed&kind=other"},
		{"limit", "/api/dead-letters?limit=1", "/api/jobs?state=failed&limit=1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := listIDs(t, doAPI(h, http.MethodGet, tt.dlq))
			want := listIDs(t, doAPI(h, http.MethodGet, tt.jobs))
			if !slices.Equal(got, want) {
				t.Fatalf("dead-letters %v, jobs?state=failed %v", got, want)
			}
		})
	}
}

func TestAPIDeadLetterRequeue(t *testing.T) {
	s := openTestDB(t)
	h := apiMux(s, nil, zerolog.Nop(), apiExtras{})
	a := deadLetter(t, s, "mail")
	b := deadLetter(t, s, "mail")

	t.Run("requeue then repeat", func(t *testing.T) {
		body := `{"ids":[` + itoa(b.ID) + `,` + itoa(a.ID) + `,424242]}`
		rr := doAPIBody(h, http.MethodPost, "/api/dead-letters/requeue", "application/json", body, true)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d %s", rr.Code, rr.Body.Bytes())
		}
		var got requeueResponseJSON
		if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Requeued) != 2 || got.Requeued[0].ID != a.ID || got.Requeued[1].ID != b.ID || got.Requeued[0].State != store.JobStatePending {
			t.Fatalf("requeued = %+v, want [%d %d] pending", got.Requeued, a.ID, b.ID)
		}
		if len(got.Skipped) != 1 || got.Skipped[0] != (requeueSkipJSON{ID: 424242, Reason: store.RequeueSkipNotFound}) {
			t.Fatalf("skipped = %+v, want [{424242 not_found}]", got.Skipped)
		}
		if ids := listIDs(t, doAPI(h, http.MethodGet, "/api/dead-letters")); len(ids) != 0 {
			t.Fatalf("dead letters after requeue = %v, want none", ids)
		}

		rr = doAPIBody(h, http.MethodPost, "/api/dead-letters/requeue", "application/json", `{"ids":[`+itoa(a.ID)+`]}`, true)
		if rr.Code != http.StatusOK {
			t.Fatalf("repeat: %d %s, want 200", rr.Code, rr.Body.Bytes())
		}
		var again requeueResponseJSON
		if err := json.Unmarshal(rr.Body.Bytes(), &again); err != nil {
			t.Fatal(err)
		}
		if len(again.Requeued) != 0 || len(again.Skipped) != 1 || again.Skipped[0] != (requeueSkipJSON{ID: a.ID, Reason: store.RequeueSkipNotDead}) {
			t.Fatalf("repeat = %+v, want 200 with %d skipped as no_longer_failed", again, a.ID)
		}
	})

	tooMany := make([]string, store.MaxRequeueDeadLetters+1)
	for i := range tooMany {
		tooMany[i] = itoa(int64(i + 1))
	}
	tests := []struct {
		name        string
		method      string
		contentType string
		body        string
		csrf        bool
		wantCode    int
		wantMsg     string
	}{
		{"no csrf header", http.MethodPost, "application/json", `{"ids":[1]}`, false, http.StatusForbidden, "forbidden"},
		{"get not allowed", http.MethodGet, "", "", false, http.StatusMethodNotAllowed, "method not allowed"},
		{"wrong content type", http.MethodPost, "text/plain", `{"ids":[1]}`, true, http.StatusUnsupportedMediaType, "content type must be application/json"},
		{"charset ok but malformed", http.MethodPost, "application/json; charset=utf-8", `{"ids":`, true, http.StatusBadRequest, "invalid request body"},
		{"unknown field", http.MethodPost, "application/json", `{"ids":[1],"all":true}`, true, http.StatusBadRequest, "invalid request body"},
		{"trailing data", http.MethodPost, "application/json", `{"ids":[1]} {}`, true, http.StatusBadRequest, "invalid request body"},
		{"empty ids", http.MethodPost, "application/json", `{"ids":[]}`, true, http.StatusBadRequest, "invalid ids"},
		{"zero id", http.MethodPost, "application/json", `{"ids":[0]}`, true, http.StatusBadRequest, "invalid ids"},
		{"too many ids", http.MethodPost, "application/json", `{"ids":[` + strings.Join(tooMany, ",") + `]}`, true, http.StatusBadRequest, "invalid ids"},
		{"body too large", http.MethodPost, "application/json", `{"ids":[1` + strings.Repeat(" ", maxRequeueBody) + `]}`, true, http.StatusRequestEntityTooLarge, "request body too large"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rr := doAPIBody(h, tt.method, "/api/dead-letters/requeue", tt.contentType, tt.body, tt.csrf)
			if rr.Code != tt.wantCode || decodeError(t, rr) != tt.wantMsg {
				t.Fatalf("status = %d %s, want %d %q", rr.Code, rr.Body.Bytes(), tt.wantCode, tt.wantMsg)
			}
		})
	}

	t.Run("no client wired", func(t *testing.T) {
		mux := http.NewServeMux()
		apiHandler{store: s, jobs: &recordingJobs{}, log: zerolog.Nop()}.register(mux)
		rr := doAPIBody(requireAPICSRF(mux), http.MethodPost, "/api/dead-letters/requeue", "application/json", `{"ids":[1]}`, true)
		if rr.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d %s, want 500", rr.Code, rr.Body.Bytes())
		}
	})
}
