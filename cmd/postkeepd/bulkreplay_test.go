package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// bulkReplayMux mirrors the production wiring: CSRF in front, the per-event
// replay and timeline routes beside the bulk route (so the patterns must not
// conflict), and a catch-all that 404s like the UI does for /api paths.
func bulkReplayMux(r bulkReplayer, limit int) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(timelinePattern, timelineHandler{log: zerolog.Nop()})
	mux.Handle(replayPattern, replayHandler{log: zerolog.Nop()})
	mux.Handle(bulkReplayPattern, newBulkReplayHandler(r, limit, zerolog.Nop()))
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) })
	return requireAPICSRF(mux)
}

// recordingBulk records the opts it was called with.
type recordingBulk struct {
	got postkeep.ReplayMatchingOpts
	res postkeep.ReplayMatchingResult
	err error
	// block, when set, holds a real run until it is closed; entered
	// receives once the run has started.
	block   chan struct{}
	entered chan struct{}
}

func (b *recordingBulk) ReplayMatching(_ context.Context, opts postkeep.ReplayMatchingOpts) (postkeep.ReplayMatchingResult, error) {
	b.got = opts
	if b.block != nil && !opts.DryRun {
		b.entered <- struct{}{}
		<-b.block
	}
	return b.res, b.err
}

// TestBulkReplayHandlerPartialFailure checks the 500 body of a run that
// failed partway carries the counts that committed (review B1a).
func TestBulkReplayHandlerPartialFailure(t *testing.T) {
	rec := &recordingBulk{
		res: postkeep.ReplayMatchingResult{Matched: 10, Max: 10000, Events: 4, Jobs: 6, Skipped: 1},
		err: errors.New("disk on fire"),
	}
	rr := doAPIBody(bulkReplayMux(rec, 0), http.MethodPost, "/api/events/replay", "application/json", "{}", true)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.Bytes())
	}
	var got struct {
		Error    string `json:"error"`
		Replayed int    `json:"replayed"`
		Jobs     int    `json:"jobs"`
		Skipped  int    `json:"skipped"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Error != "bulk replay failed after replaying 4 events" || got.Replayed != 4 || got.Jobs != 6 || got.Skipped != 1 {
		t.Fatalf("body = %+v", got)
	}
	if strings.Contains(rr.Body.String(), "disk on fire") {
		t.Fatal("internal error leaked to the client")
	}
}

// TestBulkReplayHandlerConcurrent checks a second real run gets 409 while
// one is running, dry runs still work, and the guard clears afterwards.
func TestBulkReplayHandlerConcurrent(t *testing.T) {
	rec := &recordingBulk{
		res:     postkeep.ReplayMatchingResult{Max: 10000},
		block:   make(chan struct{}),
		entered: make(chan struct{}, 1),
	}
	h := bulkReplayMux(rec, 0)
	first := make(chan int, 1)
	go func() {
		first <- doAPIBody(h, http.MethodPost, "/api/events/replay", "application/json", "{}", true).Code
	}()
	<-rec.entered

	rr := doAPIBody(h, http.MethodPost, "/api/events/replay", "application/json", "{}", true)
	if rr.Code != http.StatusConflict || decodeError(t, rr) != "a bulk replay is already running" {
		t.Fatalf("concurrent run: %d %s", rr.Code, rr.Body.Bytes())
	}
	rr = doAPIBody(h, http.MethodPost, "/api/events/replay", "application/json", `{"dry_run":true}`, true)
	if rr.Code != http.StatusOK {
		t.Fatalf("dry run during a run: %d %s", rr.Code, rr.Body.Bytes())
	}
	close(rec.block)
	if code := <-first; code != http.StatusOK {
		t.Fatalf("first run: %d", code)
	}
	rr = doAPIBody(h, http.MethodPost, "/api/events/replay", "application/json", "{}", true)
	if rr.Code != http.StatusOK {
		t.Fatalf("run after the first finished: %d %s", rr.Code, rr.Body.Bytes())
	}
}

func TestBulkReplayHandlerRequest(t *testing.T) {
	after := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name       string
		method     string
		ctype      string
		body       string
		csrf       bool
		want       int
		wantErr    string
		wantFilter postkeep.ReplayFilter
		wantDry    bool
	}{
		{name: "all filters dry run", method: http.MethodPost, ctype: "application/json", csrf: true,
			body: `{"source":"webhook","input":"github","received_after":"2026-12-01T00:00:00Z","received_before":"2026-12-02T00:00:00Z","has_failed_jobs":true,"dry_run":true}`,
			want: http.StatusOK, wantDry: true,
			wantFilter: postkeep.ReplayFilter{Source: "webhook", Input: "github", ReceivedAfter: after, ReceivedBefore: after.Add(24 * time.Hour), HasFailedJobs: true}},
		{name: "empty filter", method: http.MethodPost, ctype: "application/json", csrf: true, body: `{}`, want: http.StatusOK},
		{name: "bad time", method: http.MethodPost, ctype: "application/json", csrf: true, body: `{"received_after":"yesterday"}`, want: http.StatusBadRequest, wantErr: "invalid received_after"},
		{name: "bad range", method: http.MethodPost, ctype: "application/json", csrf: true,
			body: `{"received_after":"2026-12-02T00:00:00Z","received_before":"2026-12-01T00:00:00Z"}`, want: http.StatusBadRequest, wantErr: "invalid received range"},
		{name: "bad source text", method: http.MethodPost, ctype: "application/json", csrf: true, body: `{"source":"a\u0000b"}`, want: http.StatusBadRequest, wantErr: "invalid source"},
		{name: "unknown field", method: http.MethodPost, ctype: "application/json", csrf: true, body: `{"limit":5}`, want: http.StatusBadRequest, wantErr: "invalid request body"},
		{name: "not json", method: http.MethodPost, ctype: "text/plain", csrf: true, body: `{}`, want: http.StatusUnsupportedMediaType, wantErr: "content type must be application/json"},
		{name: "too large", method: http.MethodPost, ctype: "application/json", csrf: true, body: `{"input":"` + strings.Repeat("a", maxBulkReplayBody) + `"}`, want: http.StatusRequestEntityTooLarge, wantErr: "request body too large"},
		{name: "missing CSRF header", method: http.MethodPost, ctype: "application/json", body: `{}`, want: http.StatusForbidden, wantErr: "forbidden"},
		{name: "PUT not allowed", method: http.MethodPut, ctype: "application/json", csrf: true, body: `{}`, want: http.StatusMethodNotAllowed, wantErr: "method not allowed"},
		{name: "GET not allowed", method: http.MethodGet, want: http.StatusMethodNotAllowed, wantErr: "method not allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &recordingBulk{res: postkeep.ReplayMatchingResult{Max: 10}}
			rr := doAPIBody(bulkReplayMux(rec, 10), tt.method, "/api/events/replay", tt.ctype, tt.body, tt.csrf)
			if rr.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tt.want, rr.Body.Bytes())
			}
			if rr.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatal("CORS header set")
			}
			if tt.wantErr != "" {
				if got := decodeError(t, rr); got != tt.wantErr {
					t.Fatalf("error = %q, want %q", got, tt.wantErr)
				}
				return
			}
			if tt.want != http.StatusOK {
				return
			}
			if rec.got.Filter != tt.wantFilter || rec.got.DryRun != tt.wantDry || rec.got.Max != 10 {
				t.Fatalf("opts = %+v, want filter %+v dry %v max 10", rec.got, tt.wantFilter, tt.wantDry)
			}
		})
	}
}

func TestBulkReplayHandlerErrors(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		want    int
		wantMsg string
	}{
		{"over cap", &postkeep.ReplayLimitError{Matched: 12345, Max: 10000}, http.StatusUnprocessableEntity,
			"replay matches 12345 events, more than the limit of 10000; narrow the filters"},
		{"store failure", errors.New("disk on fire"), http.StatusInternalServerError, "bulk replay failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rr := doAPIBody(bulkReplayMux(&recordingBulk{err: tt.err}, 0), http.MethodPost, "/api/events/replay", "application/json", `{}`, true)
			if rr.Code != tt.want || decodeError(t, rr) != tt.wantMsg {
				t.Fatalf("status %d body %s, want %d %q", rr.Code, rr.Body.Bytes(), tt.want, tt.wantMsg)
			}
			if strings.Contains(rr.Body.String(), "disk on fire") {
				t.Fatal("internal error leaked to the client")
			}
		})
	}
	rr := doAPIBody(bulkReplayMux(nil, 0), http.MethodPost, "/api/events/replay", "application/json", `{}`, true)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("nil replayer: %d", rr.Code)
	}
}

// TestBulkReplayHandlerEndToEnd runs the handler on a real Client: the dry
// run changes nothing, a run over the cap is refused with the counts, and a
// run within the cap creates one fresh job per matching event.
func TestBulkReplayHandlerEndToEnd(t *testing.T) {
	ctx := context.Background()
	s := openTestDB(t)
	client, err := postkeep.New(s, postkeep.Options{DisableRetention: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.AddRule(postkeep.Rule{Name: "audit", Source: "webhook", Kind: "audit"}); err != nil {
		t.Fatal(err)
	}
	for _, ep := range []string{"github", "github", "github", "stripe"} {
		if _, err := s.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: ep, ContentType: "text/plain", Body: []byte("x")}); err != nil {
			t.Fatal(err)
		}
	}
	jobs := func() int {
		t.Helper()
		js, err := s.ListJobs(ctx, store.ListJobsOpts{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		return len(js)
	}
	post := func(h http.Handler, body string) (int, map[string]any) {
		t.Helper()
		rr := doAPIBody(h, http.MethodPost, "/api/events/replay", "application/json", body, true)
		var out map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", rr.Body.Bytes(), err)
		}
		return rr.Code, out
	}
	capped := bulkReplayMux(client, 2)

	code, out := post(capped, `{"input":"github","dry_run":true}`)
	if code != http.StatusOK || out["matched"] != 3.0 || out["max"] != 2.0 || out["over_limit"] != true || out["dry_run"] != true || out["replayed"] != 0.0 {
		t.Fatalf("dry run: %d %v", code, out)
	}
	if n := jobs(); n != 0 {
		t.Fatalf("dry run created %d jobs", n)
	}

	code, out = post(capped, `{"input":"github"}`)
	if code != http.StatusUnprocessableEntity || out["matched"] != 3.0 || out["max"] != 2.0 {
		t.Fatalf("over cap: %d %v", code, out)
	}
	if n := jobs(); n != 0 {
		t.Fatalf("refused run created %d jobs", n)
	}

	code, out = post(bulkReplayMux(client, 0), `{"input":"github"}`)
	if code != http.StatusOK || out["matched"] != 3.0 || out["max"] != float64(postkeep.DefaultMaxReplayEvents) ||
		out["replayed"] != 3.0 || out["jobs"] != 3.0 || out["over_limit"] != false || out["dry_run"] != false {
		t.Fatalf("run: %d %v", code, out)
	}
	if n := jobs(); n != 3 {
		t.Fatalf("jobs = %d, want 3", n)
	}
}

func TestAPIEventsSourceFilter(t *testing.T) {
	ctx := context.Background()
	s := openTestDB(t)
	for _, src := range []string{"webhook", "cron", "cron"} {
		if _, err := s.InsertEvent(ctx, store.NewEvent{Source: src, Endpoint: "e", ContentType: "text/plain", Body: []byte("x")}); err != nil {
			t.Fatal(err)
		}
	}
	h := apiMux(s, nil, zerolog.Nop(), apiExtras{})
	rr := doAPI(h, http.MethodGet, "/api/events?source=cron")
	var got eventsListJSON
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil || rr.Code != http.StatusOK {
		t.Fatalf("status %d err %v: %s", rr.Code, err, rr.Body.Bytes())
	}
	if len(got.Events) != 2 || got.Total != 2 {
		t.Fatalf("source=cron: %d events total %d, want 2", len(got.Events), got.Total)
	}
	rr = doAPI(h, http.MethodGet, "/api/events?source=cr%00on")
	if rr.Code != http.StatusBadRequest || decodeError(t, rr) != "invalid source" {
		t.Fatalf("bad source: %d %s", rr.Code, rr.Body.Bytes())
	}
}
