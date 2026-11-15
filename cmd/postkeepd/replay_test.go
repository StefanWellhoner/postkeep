package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// replayMux mirrors the production wiring: CSRF in front of the shared
// mux, with a catch-all that 404s like the UI does for reserved /api paths.
func replayMux(r eventReplayer) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(replayPattern, replayHandler{replay: r, log: zerolog.Nop()})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) })
	return requireAPICSRF(mux)
}

func TestReplayHandler(t *testing.T) {
	ctx := context.Background()
	s := openTestDB(t)
	client, err := postkeep.New(s, postkeep.Options{DisableRetention: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.AddRule(postkeep.Rule{Name: "open", Source: "webhook", Endpoint: "open", Kind: "audit"}); err != nil {
		t.Fatal(err)
	}
	h := replayMux(client)

	matched := insertEvent(t, s, []byte(`{"n":1}`))
	original := enqueueJob(t, s, matched.ID, "audit")
	unmatched, err := s.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "other", ContentType: "text/plain", Body: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	purged, err := s.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "open", ContentType: "text/plain",
		Body: []byte("old"), CreatedAt: time.Now().Add(-30 * 24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.PurgeOlderThan(ctx, time.Now().Add(-7*24*time.Hour)); err != nil || n == 0 {
		t.Fatalf("purge: n=%d err=%v", n, err)
	}

	tests := []struct {
		name     string
		method   string
		path     string
		csrf     bool
		want     int
		wantErr  string
		wantJobs int // -1 skips the jobs check
	}{
		{name: "creates jobs", method: http.MethodPost, path: "/api/events/" + itoa(matched.ID) + "/replay", csrf: true, want: http.StatusOK, wantJobs: 1},
		{name: "no rules match", method: http.MethodPost, path: "/api/events/" + itoa(unmatched.ID) + "/replay", csrf: true, want: http.StatusOK, wantJobs: 0},
		{name: "unknown event", method: http.MethodPost, path: "/api/events/424242/replay", csrf: true, want: http.StatusNotFound, wantErr: "event not found", wantJobs: -1},
		{name: "purged event", method: http.MethodPost, path: "/api/events/" + itoa(purged.ID) + "/replay", csrf: true, want: http.StatusNotFound, wantErr: "event not found", wantJobs: -1},
		{name: "non-numeric id", method: http.MethodPost, path: "/api/events/abc/replay", csrf: true, want: http.StatusBadRequest, wantErr: "invalid event id", wantJobs: -1},
		{name: "zero id", method: http.MethodPost, path: "/api/events/0/replay", csrf: true, want: http.StatusBadRequest, wantErr: "invalid event id", wantJobs: -1},
		{name: "leading zero id", method: http.MethodPost, path: "/api/events/01/replay", csrf: true, want: http.StatusBadRequest, wantErr: "invalid event id", wantJobs: -1},
		{name: "GET not allowed", method: http.MethodGet, path: "/api/events/" + itoa(matched.ID) + "/replay", want: http.StatusMethodNotAllowed, wantErr: "method not allowed", wantJobs: -1},
		{name: "PUT not allowed", method: http.MethodPut, path: "/api/events/" + itoa(matched.ID) + "/replay", csrf: true, want: http.StatusMethodNotAllowed, wantErr: "method not allowed", wantJobs: -1},
		{name: "missing CSRF header", method: http.MethodPost, path: "/api/events/" + itoa(matched.ID) + "/replay", want: http.StatusForbidden, wantErr: "forbidden", wantJobs: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hdr http.Header
			if tt.csrf {
				hdr = http.Header{csrfRequestHeader: []string{"1"}}
			}
			rr := doAPIHeader(h, tt.method, tt.path, hdr)
			if rr.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tt.want, rr.Body.Bytes())
			}
			if rr.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatal("CORS header set")
			}
			if tt.want == http.StatusMethodNotAllowed && rr.Header().Get("Allow") != http.MethodPost {
				t.Fatalf("Allow = %q, want POST", rr.Header().Get("Allow"))
			}
			if tt.wantErr != "" {
				if got := decodeError(t, rr); got != tt.wantErr {
					t.Fatalf("error = %q, want %q", got, tt.wantErr)
				}
			}
			if tt.wantJobs < 0 {
				return
			}
			var raw struct {
				Jobs json.RawMessage `json:"jobs"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &raw); err != nil {
				t.Fatal(err)
			}
			if tt.wantJobs == 0 && string(raw.Jobs) != "[]" {
				t.Fatalf("jobs = %s, want []", raw.Jobs)
			}
			var got jobsListJSON
			if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Jobs) != tt.wantJobs {
				t.Fatalf("jobs = %+v, want %d", got.Jobs, tt.wantJobs)
			}
			for _, j := range got.Jobs {
				if j.ID == original.ID || j.EventID != matched.ID || j.Kind != "audit" || j.State != store.JobStatePending {
					t.Fatalf("replayed job = %+v", j)
				}
			}
		})
	}

	// The original job is untouched and the replayed one sits beside it.
	all, err := s.ListJobsByEvent(ctx, matched.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].ID != original.ID || all[0].State != store.JobStatePending {
		t.Fatalf("event jobs = %+v", all)
	}
}
