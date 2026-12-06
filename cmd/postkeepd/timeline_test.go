package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/redact"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

type stubTimeline struct {
	tl  postkeep.Timeline
	err error
}

func (s stubTimeline) Timeline(context.Context, int64, postkeep.TimelineOpts) (postkeep.Timeline, error) {
	return s.tl, s.err
}

func doTimeline(h http.Handler, method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func muxTimeline(h http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(timelinePattern, h)
	return mux
}

func decodeTimeline(t *testing.T, rr *httptest.ResponseRecorder) timelineResponseJSON {
	t.Helper()
	if ct := rr.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var got timelineResponseJSON
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v\n%s", err, rr.Body.Bytes())
	}
	return got
}

func decodeError(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	if ct := rr.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json: %s", ct, rr.Body.Bytes())
	}
	var got timelineErrorJSON
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode error: %v\n%s", err, rr.Body.Bytes())
	}
	return got.Error
}

func entryKinds(tl timelineResponseJSON) []postkeep.TimelineKind {
	out := make([]postkeep.TimelineKind, len(tl.Entries))
	for i, e := range tl.Entries {
		out[i] = e.Kind
	}
	return out
}

func TestTimelineHandlerValidation(t *testing.T) {
	h := muxTimeline(timelineHandler{load: stubTimeline{err: store.ErrNotFound}})
	tests := []struct {
		name   string
		method string
		path   string
		want   int
		err    string
	}{
		{name: "unknown event", method: http.MethodGet, path: "/api/events/99/timeline", want: http.StatusNotFound, err: "event not found"},
		{name: "zero id", method: http.MethodGet, path: "/api/events/0/timeline", want: http.StatusBadRequest, err: "invalid event id"},
		{name: "negative id", method: http.MethodGet, path: "/api/events/-1/timeline", want: http.StatusBadRequest, err: "invalid event id"},
		{name: "plus sign", method: http.MethodGet, path: "/api/events/+1/timeline", want: http.StatusBadRequest, err: "invalid event id"},
		{name: "leading zero", method: http.MethodGet, path: "/api/events/01/timeline", want: http.StatusBadRequest, err: "invalid event id"},
		{name: "not a number", method: http.MethodGet, path: "/api/events/abc/timeline", want: http.StatusBadRequest, err: "invalid event id"},
		{name: "overflow", method: http.MethodGet, path: "/api/events/9223372036854775808/timeline", want: http.StatusBadRequest, err: "invalid event id"},
		{name: "post", method: http.MethodPost, path: "/api/events/1/timeline", want: http.StatusMethodNotAllowed},
		{name: "missing suffix", method: http.MethodGet, path: "/api/events/1", want: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rr := doTimeline(h, tt.method, tt.path)
			if rr.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tt.want, rr.Body.Bytes())
			}
			if tt.err == "" {
				return
			}
			if got := decodeError(t, rr); got != tt.err {
				t.Fatalf("error = %q, want %q", got, tt.err)
			}
		})
	}
}

func TestTimelineHandlerLogs500s(t *testing.T) {
	const secret = "Bearer pk72-must-not-appear"
	tests := []struct {
		name    string
		h       timelineHandler
		path    string
		want    int
		err     string
		logged  bool
		wantSub []string
	}{
		{
			name:    "store error",
			h:       timelineHandler{load: stubTimeline{err: errors.New("db down")}},
			path:    "/api/events/1/timeline",
			want:    http.StatusInternalServerError,
			err:     "timeline failed",
			logged:  true,
			wantSub: []string{"db down", "GET /api/events/1/timeline", `"status":500`},
		},
		{
			name:    "nil loader",
			h:       timelineHandler{},
			path:    "/api/events/2/timeline",
			want:    http.StatusInternalServerError,
			err:     "timeline failed",
			logged:  true,
			wantSub: []string{"timeline loader is nil", "GET /api/events/2/timeline", `"status":500`},
		},
		{
			name:   "not found is not logged",
			h:      timelineHandler{load: stubTimeline{err: store.ErrNotFound}},
			path:   "/api/events/99/timeline",
			want:   http.StatusNotFound,
			err:    "event not found",
			logged: false,
		},
		{
			name:   "bad id is not logged",
			h:      timelineHandler{load: stubTimeline{err: errors.New("db down")}},
			path:   "/api/events/0/timeline",
			want:   http.StatusBadRequest,
			err:    "invalid event id",
			logged: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			tt.h.log = zerolog.New(&buf)
			req := httptest.NewRequest(http.MethodGet, tt.path, strings.NewReader(`{"body":"should-not-be-logged"}`))
			req.Header.Set("Authorization", secret)
			req.Header.Set("Cookie", "pk72-cookie-secret")
			rr := httptest.NewRecorder()
			muxTimeline(tt.h).ServeHTTP(rr, req)
			if rr.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", rr.Code, tt.want, rr.Body.Bytes())
			}
			if got := decodeError(t, rr); got != tt.err {
				t.Fatalf("error = %q, want %q", got, tt.err)
			}
			logs := buf.String()
			if !tt.logged {
				if logs != "" {
					t.Fatalf("unexpected log: %s", logs)
				}
				return
			}
			// Exactly one structured line (zerolog terminates with a newline).
			if strings.Count(logs, "\n") != 1 || !strings.HasSuffix(logs, "\n") {
				t.Fatalf("want one log line, got %q", logs)
			}
			for _, sub := range tt.wantSub {
				if !strings.Contains(logs, sub) {
					t.Fatalf("log %q missing %q", logs, sub)
				}
			}
			for _, leak := range []string{secret, "pk72-cookie-secret", "should-not-be-logged", "Authorization", "Cookie"} {
				if strings.Contains(logs, leak) {
					t.Fatalf("log leaked %q: %s", leak, logs)
				}
			}
		})
	}
}

func TestTimelineHandlerJSONShape(t *testing.T) {
	t0 := time.Date(2026, 11, 10, 8, 0, 0, 0, time.UTC)
	eid := int64(7)
	status500, status200 := 500, 200
	orig := int64(4)
	ev := store.Event{
		ID: eid, CreatedAt: t0, Source: "webhook", Endpoint: "open",
		ContentType:    "application/json",
		Headers:        map[string]string{":method": "POST", ":path": "/in/open"},
		Body:           []byte(`{"hello":"world"}`),
		DuplicateCount: 2,
	}
	job := store.Job{
		ID: 11, Queue: postkeep.DefaultQueue, Kind: "forward.sink",
		State: store.JobStateCompleted, EventID: &eid, Attempt: 2, MaxAttempts: 3,
		ScheduledAt: t0, CreatedAt: t0, UpdatedAt: t0.Add(4 * time.Second),
	}
	atts := []store.Attempt{
		{ID: 1, JobID: 11, Number: 1, StartedAt: t0.Add(time.Second), FinishedAt: t0.Add(2 * time.Second),
			Error: "forward: unexpected status 500", Output: []byte("down"), HTTPStatus: &status500, OutputOriginalSize: &orig},
		{ID: 2, JobID: 11, Number: 2, StartedAt: t0.Add(3 * time.Second), FinishedAt: t0.Add(4 * time.Second),
			Output: []byte("ok"), HTTPStatus: &status200},
	}
	tl, err := postkeep.LoadTimeline(context.Background(), fakeStore{
		ev: ev, jobs: []store.Job{job}, attempts: map[int64][]store.Attempt{11: atts},
	}, eid, []postkeep.Rule{{
		Name: "to-sink", Source: "webhook", Endpoint: "open", Kind: "forward.sink", Queue: postkeep.DefaultQueue,
	}}, postkeep.TimelineOpts{})
	if err != nil {
		t.Fatal(err)
	}
	h := muxTimeline(timelineHandler{load: stubTimeline{tl: tl}})
	rr := doTimeline(h, http.MethodGet, "/api/events/7/timeline")
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.Bytes())
	}
	got := decodeTimeline(t, rr)
	if got.Event.ID != 7 || string(got.Event.Body) != `{"hello":"world"}` || got.Event.Endpoint != "open" || got.Event.DuplicateCount != 2 {
		t.Fatalf("event = %+v", got.Event)
	}
	if got.Truncated || len(got.Matches) != 1 || got.Matches[0].Name != "to-sink" {
		t.Fatalf("matches/truncated = %+v %v", got.Matches, got.Truncated)
	}
	wantKinds := []postkeep.TimelineKind{
		postkeep.TimelineKindArrival, postkeep.TimelineKindMatch,
		postkeep.TimelineKindJob, postkeep.TimelineKindAttempt, postkeep.TimelineKindAttempt,
	}
	if gotKinds := entryKinds(got); fmt.Sprint(gotKinds) != fmt.Sprint(wantKinds) {
		t.Fatalf("kinds = %v, want %v", gotKinds, wantKinds)
	}
	if len(got.Jobs) != 1 || got.Jobs[0].State != store.JobStateCompleted || len(got.Jobs[0].Attempts) != 2 {
		t.Fatalf("jobs = %+v", got.Jobs)
	}
	a1, a2 := got.Jobs[0].Attempts[0], got.Jobs[0].Attempts[1]
	if a1.HTTPStatus == nil || *a1.HTTPStatus != 500 || string(a1.Output) != "down" || a1.OutputOmitted {
		t.Fatalf("attempt 1 = %+v", a1)
	}
	if a2.HTTPStatus == nil || *a2.HTTPStatus != 200 || string(a2.Output) != "ok" || a2.Error != "" {
		t.Fatalf("attempt 2 = %+v", a2)
	}
	// Job entries must not nest attempts; the two HTTP attempts follow as entries.
	if got.Entries[2].Job == nil || got.Entries[2].Job.ID != 11 {
		t.Fatalf("job entry = %+v", got.Entries[2])
	}
	if got.Entries[3].Attempt == nil || got.Entries[3].Attempt.Number != 1 || got.Entries[4].Attempt.Number != 2 {
		t.Fatalf("attempt entries = %+v", got.Entries[3:])
	}
}

func TestTimelineAPI(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name  string
		seed  func(t *testing.T, s store.Store) int64
		opts  postkeep.TimelineOpts
		check func(t *testing.T, got timelineResponseJSON)
	}{
		{
			name: "arrival only",
			seed: func(t *testing.T, s store.Store) int64 {
				return insertEvent(t, s, []byte(`{"ping":true}`)).ID
			},
			check: func(t *testing.T, got timelineResponseJSON) {
				if got.Truncated || len(got.Jobs) != 0 || len(got.Entries) != 1 || got.Entries[0].Kind != postkeep.TimelineKindArrival {
					t.Fatalf("got %+v", got)
				}
				if string(got.Event.Body) != `{"ping":true}` || len(got.Matches) != 1 || got.Matches[0].Kind != "forward.sink" {
					t.Fatalf("event/matches = %+v %+v", got.Event, got.Matches)
				}
			},
		},
		{
			name: "retried HTTP job",
			seed: seedRetriedHTTPJob,
			check: func(t *testing.T, got timelineResponseJSON) {
				want := []postkeep.TimelineKind{
					postkeep.TimelineKindArrival, postkeep.TimelineKindMatch,
					postkeep.TimelineKindJob, postkeep.TimelineKindAttempt, postkeep.TimelineKindAttempt,
				}
				if gotKinds := entryKinds(got); fmt.Sprint(gotKinds) != fmt.Sprint(want) {
					t.Fatalf("kinds = %v, want %v", gotKinds, want)
				}
				if got.Truncated || len(got.Jobs) != 1 || got.Jobs[0].State != store.JobStateCompleted {
					t.Fatalf("jobs = %+v truncated=%v", got.Jobs, got.Truncated)
				}
				atts := got.Jobs[0].Attempts
				if len(atts) != 2 {
					t.Fatalf("attempts = %+v", atts)
				}
				if atts[0].HTTPStatus == nil || *atts[0].HTTPStatus != 500 || string(atts[0].Output) != "down" || atts[0].Error == "" {
					t.Fatalf("first attempt = %+v", atts[0])
				}
				if atts[1].HTTPStatus == nil || *atts[1].HTTPStatus != 200 || string(atts[1].Output) != "ok" || atts[1].OutputOmitted {
					t.Fatalf("second attempt = %+v", atts[1])
				}
			},
		},
		{
			name: "job cap sets truncated",
			seed: func(t *testing.T, s store.Store) int64 {
				ev := insertEvent(t, s, []byte("x"))
				enqueueJob(t, s, ev.ID, "forward.sink")
				enqueueJob(t, s, ev.ID, "audit")
				return ev.ID
			},
			opts: postkeep.TimelineOpts{MaxJobs: 1},
			check: func(t *testing.T, got timelineResponseJSON) {
				if !got.Truncated || len(got.Jobs) != 1 {
					t.Fatalf("truncated=%v jobs=%d", got.Truncated, len(got.Jobs))
				}
			},
		},
		{
			name: "output cap sets output_omitted",
			seed: func(t *testing.T, s store.Store) int64 {
				return seedRetriedHTTPJob(t, s)
			},
			opts: postkeep.TimelineOpts{MaxOutputBytes: 4}, // "down" (4) fits; "ok" (2) is omitted
			check: func(t *testing.T, got timelineResponseJSON) {
				if !got.Truncated || len(got.Jobs) != 1 || len(got.Jobs[0].Attempts) != 2 {
					t.Fatalf("got %+v", got.Jobs)
				}
				a1, a2 := got.Jobs[0].Attempts[0], got.Jobs[0].Attempts[1]
				if a1.OutputOmitted || string(a1.Output) != "down" {
					t.Fatalf("first attempt = %+v", a1)
				}
				if !a2.OutputOmitted || len(a2.Output) != 0 {
					t.Fatalf("second attempt = %+v", a2)
				}
				// Status, error and HTTP status stay when output is omitted.
				if a2.HTTPStatus == nil || *a2.HTTPStatus != 200 {
					t.Fatalf("omitted attempt dropped http_status: %+v", a2)
				}
				if got.Entries[4].Attempt == nil || !got.Entries[4].Attempt.OutputOmitted {
					t.Fatalf("entry flag missing: %+v", got.Entries[4])
				}
			},
		},
		{
			name: "stored output_truncated is surfaced",
			seed: func(t *testing.T, s store.Store) int64 {
				ev := insertEvent(t, s, []byte("x"))
				j := enqueueJob(t, s, ev.ID, "forward.sink")
				claimed := claimOne(t, s, j.Queue)
				big := bytesOf(store.MaxAttemptOutputBytes + 8)
				status := 200
				if _, err := s.CompleteJob(ctx, store.CompleteOpts{JobID: claimed.ID, WorkerID: claimed.LeaseOwner, Attempt: claimed.Attempt, AttemptMeta: store.AttemptMeta{
					Output: big, HTTPStatus: &status, OutputTruncated: true,
				}}); err != nil {
					t.Fatal(err)
				}
				return ev.ID
			},
			check: func(t *testing.T, got timelineResponseJSON) {
				if len(got.Jobs) != 1 || len(got.Jobs[0].Attempts) != 1 {
					t.Fatalf("jobs = %+v", got.Jobs)
				}
				a := got.Jobs[0].Attempts[0]
				if !a.OutputTruncated || a.OutputOmitted || len(a.Output) != store.MaxAttemptOutputBytes {
					t.Fatalf("attempt = %+v len=%d", a, len(a.Output))
				}
				if a.OutputOriginalSize == nil || *a.OutputOriginalSize != int64(store.MaxAttemptOutputBytes+8) {
					t.Fatalf("original size = %v", a.OutputOriginalSize)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openTestDB(t)
			client, err := postkeep.New(db, postkeep.Options{DisableRetention: true})
			if err != nil {
				t.Fatal(err)
			}
			rule := postkeep.Rule{Name: "to-sink", Source: "webhook", Endpoint: "open", Kind: "forward.sink", MaxAttempts: 3}
			if err := client.AddRule(rule); err != nil {
				t.Fatal(err)
			}
			id := tt.seed(t, db)
			h := muxTimeline(timelineHandler{load: client, opts: tt.opts})
			rr := doTimeline(h, http.MethodGet, fmt.Sprintf("/api/events/%d/timeline", id))
			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rr.Code, rr.Body.Bytes())
			}
			tt.check(t, decodeTimeline(t, rr))
		})
	}
}

func TestPostkeepdServesTimeline(t *testing.T) {
	base, _, _ := startServer(t, "    - name: open\n")

	resp, err := http.Get(base + "/api/events/1/timeline")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown event: %d %s", resp.StatusCode, b)
	}

	post, err := http.Post(base+"/in/open", "application/json", strings.NewReader(`{"hello":"timeline"}`))
	if err != nil {
		t.Fatal(err)
	}
	var ack struct {
		EventID int64 `json:"event_id"`
	}
	if post.StatusCode != http.StatusAccepted {
		b, _ := io.ReadAll(post.Body)
		_ = post.Body.Close()
		t.Fatalf("POST: %d %s", post.StatusCode, b)
	}
	if err := json.NewDecoder(post.Body).Decode(&ack); err != nil || ack.EventID == 0 {
		t.Fatalf("decode event id: %v %+v", err, ack)
	}
	_ = post.Body.Close()

	resp, err = http.Get(fmt.Sprintf("%s/api/events/%d/timeline", base, ack.EventID))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("timeline: %d %s", resp.StatusCode, b)
	}
	var got timelineResponseJSON
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.Event.ID != ack.EventID || string(got.Event.Body) != `{"hello":"timeline"}` {
		t.Fatalf("event = %+v", got.Event)
	}
	if len(got.Entries) != 1 || got.Entries[0].Kind != postkeep.TimelineKindArrival || got.Truncated {
		t.Fatalf("entries = %+v truncated=%v", got.Entries, got.Truncated)
	}
}

type fakeStore struct {
	ev       store.Event
	jobs     []store.Job
	attempts map[int64][]store.Attempt
}

func (f fakeStore) GetEvent(_ context.Context, id int64) (store.Event, error) {
	if f.ev.ID != id {
		return store.Event{}, store.ErrNotFound
	}
	return f.ev, nil
}

func (f fakeStore) ListJobsByEvent(context.Context, int64, int) ([]store.Job, error) {
	return append([]store.Job(nil), f.jobs...), nil
}

func (f fakeStore) ListAttempts(_ context.Context, jobID int64, _ int) ([]store.Attempt, error) {
	return append([]store.Attempt(nil), f.attempts[jobID]...), nil
}

func openTestDB(t *testing.T) store.Store {
	t.Helper()
	db, err := sqlite.OpenDB(context.Background(), filepath.Join(t.TempDir(), "pk.db"), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func insertEvent(t *testing.T, s store.Store, body []byte) store.Event {
	t.Helper()
	ev, err := s.InsertEvent(context.Background(), store.NewEvent{
		Source: "webhook", Endpoint: "open", ContentType: "application/json",
		Headers: map[string]string{":method": "POST", ":path": "/in/open"},
		Body:    body,
	})
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

func enqueueJob(t *testing.T, s store.Store, eventID int64, kind string) store.Job {
	t.Helper()
	eid := eventID
	args, err := json.Marshal(postkeep.EventArgs{EventID: eventID})
	if err != nil {
		t.Fatal(err)
	}
	j, err := s.EnqueueJob(context.Background(), store.NewJob{
		Queue: postkeep.DefaultQueue, Kind: kind, Args: args, EventID: &eid, MaxAttempts: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func claimOne(t *testing.T, s store.Store, queue string) store.Job {
	t.Helper()
	got, err := s.ClaimJobs(context.Background(), store.ClaimOpts{
		Queue: queue, WorkerID: "timeline-test", Lease: time.Minute, Limit: 1,
	})
	if err != nil || len(got) != 1 {
		t.Fatalf("claim: %v %+v", err, got)
	}
	return got[0]
}

func seedRetriedHTTPJob(t *testing.T, s store.Store) int64 {
	t.Helper()
	ctx := context.Background()
	ev := insertEvent(t, s, []byte(`{"hello":"world"}`))
	j := enqueueJob(t, s, ev.ID, "forward.sink")
	first := claimOne(t, s, j.Queue)
	due := time.Now().Add(-time.Second)
	status500 := 500
	if _, err := s.FailJob(ctx, store.FailOpts{
		JobID: first.ID, WorkerID: first.LeaseOwner, Attempt: first.Attempt,
		Error: "forward: unexpected status 500", RetryAt: &due,
		AttemptMeta: store.AttemptMeta{Output: []byte("down"), HTTPStatus: &status500},
	}); err != nil {
		t.Fatal(err)
	}
	second := claimOne(t, s, j.Queue)
	status200 := 200
	if _, err := s.CompleteJob(ctx, store.CompleteOpts{
		JobID: second.ID, WorkerID: second.LeaseOwner, Attempt: second.Attempt,
		AttemptMeta: store.AttemptMeta{Output: []byte("ok"), HTTPStatus: &status200},
	}); err != nil {
		t.Fatal(err)
	}
	return ev.ID
}

func bytesOf(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	return b
}

func TestTimelineAPIRedactsSecretHeaders(t *testing.T) {
	// Unique values so a leak is obvious in the raw JSON, including mixed-case
	// names and a multi-value Cookie already joined the way the webhook source
	// flattens headers.
	const (
		authVal   = "Bearer pk71-auth-secret-value"
		proxyVal  = "Basic pk71-proxy-secret-value"
		cookieVal = "a=1, b=pk71-cookie-secret-value"
		sigVal    = "pk71-signature-secret-value"
		hubVal    = "sha256=pk88-hub-signature-secret"
		hub256    = "sha256=pk88-hub256-signature-secret"
		safeVal   = "push"
	)
	headers := map[string]string{
		"AUTHORIZATION":       authVal,
		"proxy-authorization": proxyVal,
		"cookie":              cookieVal,
		"Postkeep-Signature":  sigVal,
		"X-Hub-Signature":     hubVal,
		"x-hub-signature-256": hub256,
		"X-GitHub-Event":      safeVal,
		":method":             "POST",
		":path":               "/in/open",
	}
	ctx := context.Background()
	db := openTestDB(t)
	ev, err := db.InsertEvent(ctx, store.NewEvent{
		Source: "webhook", Endpoint: "open", ContentType: "application/json",
		Headers: headers, Body: []byte(`{"ok":true}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := db.GetEvent(ctx, ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Headers["AUTHORIZATION"] != authVal || stored.Headers["proxy-authorization"] != proxyVal || stored.Headers["cookie"] != cookieVal || stored.Headers["Postkeep-Signature"] != sigVal || stored.Headers["X-Hub-Signature"] != hubVal || stored.Headers["x-hub-signature-256"] != hub256 {
		t.Fatalf("store lost original headers: %#v", stored.Headers)
	}

	client, err := postkeep.New(db, postkeep.Options{DisableRetention: true})
	if err != nil {
		t.Fatal(err)
	}
	tl, err := client.Timeline(ctx, ev.ID, postkeep.TimelineOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if tl.Event.Headers["AUTHORIZATION"] != authVal || tl.Event.Headers["proxy-authorization"] != proxyVal || tl.Event.Headers["cookie"] != cookieVal || tl.Event.Headers["X-Hub-Signature"] != hubVal || tl.Event.Headers["x-hub-signature-256"] != hub256 {
		t.Fatalf("Client.Timeline redacted stored headers: %#v", tl.Event.Headers)
	}

	h := muxTimeline(timelineHandler{load: client})
	rr := doTimeline(h, http.MethodGet, fmt.Sprintf("/api/events/%d/timeline", ev.ID))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.Bytes())
	}
	raw := rr.Body.String()
	for _, secret := range []string{authVal, proxyVal, cookieVal, sigVal, hubVal, hub256, "pk88-hub-signature-secret", "pk88-hub256-signature-secret"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("secret %q leaked in timeline JSON:\n%s", secret, raw)
		}
	}
	got := decodeTimeline(t, rr)
	// The event object and the arrival entry are the only API surfaces that
	// return inbound headers today; both must redact.
	check := []map[string]string{got.Event.Headers}
	if len(got.Entries) == 0 || got.Entries[0].Event == nil {
		t.Fatalf("missing arrival entry: %+v", got.Entries)
	}
	check = append(check, got.Entries[0].Event.Headers)
	for i, hdrs := range check {
		if hdrs["AUTHORIZATION"] != redact.HeaderValue || hdrs["proxy-authorization"] != redact.HeaderValue || hdrs["cookie"] != redact.HeaderValue || hdrs["Postkeep-Signature"] != redact.HeaderValue {
			t.Fatalf("headers %d = %#v, want secret values redacted", i, hdrs)
		}
		if hdrs["X-Hub-Signature"] != "sha256=****" || hdrs["x-hub-signature-256"] != "sha256=****" {
			t.Fatalf("headers %d = %#v, want hub signatures prefix-redacted", i, hdrs)
		}
		if _, ok := hdrs["AUTHORIZATION"]; !ok {
			t.Fatalf("headers %d dropped the Authorization name: %#v", i, hdrs)
		}
		if hdrs["X-GitHub-Event"] != safeVal || hdrs[":method"] != "POST" {
			t.Fatalf("headers %d changed a non-secret value: %#v", i, hdrs)
		}
	}
	// Storage is unchanged after serving the response.
	after, err := db.GetEvent(ctx, ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Headers["AUTHORIZATION"] != authVal || after.Headers["proxy-authorization"] != proxyVal || after.Headers["cookie"] != cookieVal || after.Headers["Postkeep-Signature"] != sigVal || after.Headers["X-Hub-Signature"] != hubVal || after.Headers["x-hub-signature-256"] != hub256 {
		t.Fatalf("serving the API mutated stored headers: %#v", after.Headers)
	}
}
