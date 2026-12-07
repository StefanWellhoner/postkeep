package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

func apiMux(s apiStore, now func() time.Time, log zerolog.Logger, extras apiExtras) http.Handler {
	mux := http.NewServeMux()
	apiHandler{store: s, jobs: testJobActions(s, log), log: log, now: now, extras: extras}.register(mux)
	return requireAPICSRF(mux)
}

// testJobActions backs the retry/cancel routes the way postkeepd does: a
// real *postkeep.Client over the test store. Stubs that implement
// jobActions themselves are used as-is.
func testJobActions(s apiStore, log zerolog.Logger) jobActions {
	if j, ok := s.(jobActions); ok {
		return j
	}
	st, ok := s.(store.Store)
	if !ok {
		return nil
	}
	c, err := postkeep.New(st, postkeep.Options{Logger: log, DisableRetention: true})
	if err != nil {
		panic(err)
	}
	return c
}

func doAPI(h http.Handler, method, path string) *httptest.ResponseRecorder {
	return doAPIHeader(h, method, path, nil)
}

func doAPICSRF(h http.Handler, method, path string) *httptest.ResponseRecorder {
	return doAPIHeader(h, method, path, http.Header{csrfRequestHeader: []string{"1"}})
}

func doAPIHeader(h http.Handler, method, path string, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for k, vs := range header {
		req.Header[k] = append([]string(nil), vs...)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func doAPIAuth(h http.Handler, method, path, user, pass string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if user != "" || pass != "" {
		req.SetBasicAuth(user, pass)
	}
	if isMutatingMethod(method) {
		req.Header.Set(csrfRequestHeader, "1")
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestAPIRequiresAuth(t *testing.T) {
	s := openTestDB(t)
	inner := apiMux(s, nil, zerolog.Nop(), apiExtras{})
	wrap, err := AuthConfig{Username: "admin", Password: "s3cret"}.middleware(zerolog.Nop())
	if err != nil || wrap == nil {
		t.Fatalf("middleware: %v %v", wrap == nil, err)
	}
	h := wrap(inner)
	paths := []struct {
		method, path string
	}{
		{http.MethodGet, "/api/events"},
		{http.MethodGet, "/api/jobs"},
		{http.MethodGet, "/api/queues"},
		{http.MethodGet, "/api/counts"},
		{http.MethodPost, "/api/queues/default/pause"},
		{http.MethodPost, "/api/queues/default/resume"},
		{http.MethodPost, "/api/jobs/1/retry"},
		{http.MethodPost, "/api/jobs/1/cancel"},
		{http.MethodGet, "/api/dead-letters"},
		{http.MethodPost, "/api/dead-letters/requeue"},
	}
	for _, p := range paths {
		t.Run(p.method+" "+p.path+" unauthenticated", func(t *testing.T) {
			rr := doAPI(h, p.method, p.path)
			if rr.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401: %s", rr.Code, rr.Body.Bytes())
			}
			if got := decodeError(t, rr); got != "unauthorized" {
				t.Fatalf("error = %q", got)
			}
		})
		t.Run(p.method+" "+p.path+" authenticated", func(t *testing.T) {
			rr := doAPIAuth(h, p.method, p.path, "admin", "s3cret")
			if rr.Code == http.StatusUnauthorized {
				t.Fatalf("got 401 with valid creds: %s", rr.Body.Bytes())
			}
		})
	}
}

func TestAPIEventsShapeLimitAndRedaction(t *testing.T) {
	ctx := context.Background()
	s := openTestDB(t)
	now := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	var ids []int64
	for i := 0; i < 5; i++ {
		ev, err := s.InsertEvent(ctx, store.NewEvent{
			Source: "webhook", Endpoint: "github", ContentType: "application/json",
			Headers: map[string]string{
				":method": "POST", ":path": "/in/github",
				"Authorization": "Bearer secret-token", "X-Request-Id": "r1",
				"X-Hub-Signature-256": "sha256=list-hub-secret",
			},
			Body:      []byte(`{"n":1}`),
			CreatedAt: now.Add(time.Duration(i) * time.Second),
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, ev.ID)
	}
	// Newest event has a failed job and a pending job → some_failed.
	eid := ids[len(ids)-1]
	if _, err := s.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", EventID: &eid, MaxAttempts: 3}); err != nil {
		t.Fatal(err)
	}
	fail, err := s.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", EventID: &eid, MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "w", Lease: time.Minute, Limit: 1})
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim: %v %+v", err, claimed)
	}
	// Fail the older job (first enqueued, claimed first) so the event has one failed + one pending.
	_ = fail
	if _, err := s.FailJob(ctx, store.FailOpts{JobID: claimed[0].ID, WorkerID: claimed[0].LeaseOwner, Attempt: claimed[0].Attempt, Error: "boom", MaxAttempt: true}); err != nil {
		t.Fatal(err)
	}

	h := apiMux(s, func() time.Time { return now }, zerolog.Nop(), apiExtras{})
	rr := doAPI(h, http.MethodGet, "/api/events?limit=2")
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.Bytes())
	}
	var got eventsListJSON
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Events) != 2 {
		t.Fatalf("len = %d, want 2: %+v", len(got.Events), got.Events)
	}
	first := got.Events[0]
	if first.ID != ids[4] || first.Endpoint != "github" || first.JobCount != 2 || first.Outcome != store.EventOutcomeSomeFailed {
		t.Fatalf("first = %+v", first)
	}
	if first.Method != "POST" || first.Path != "/in/github" {
		t.Fatalf("method/path = %q %q, want POST /in/github", first.Method, first.Path)
	}
	// PK-87: list items carry method and path, never headers (absent, not {}).
	if _, hasHeaders := jsonRawField(t, rr.Body.Bytes(), "headers"); hasHeaders {
		t.Fatalf("list payload included a headers field: %s", rr.Body.String())
	}
	for _, leak := range []string{"list-hub-secret", "secret-token", "X-Request-Id", "Authorization"} {
		if strings.Contains(rr.Body.String(), leak) {
			t.Fatalf("%q leaked in list JSON: %s", leak, rr.Body.String())
		}
	}
	if _, hasBody := jsonRawField(t, rr.Body.Bytes(), "body"); hasBody {
		t.Fatal("list payload included a body field")
	}

	rr = doAPI(h, http.MethodGet, "/api/events?limit=2&before="+itoa(first.ID))
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if rr.Code != http.StatusOK || len(got.Events) != 2 || got.Events[0].ID != ids[3] || got.Events[1].ID != ids[2] {
		t.Fatalf("page 2 = %d %+v", rr.Code, got.Events)
	}

	rr = doAPI(h, http.MethodGet, "/api/events?limit=-1")
	if rr.Code != http.StatusBadRequest || decodeError(t, rr) != "invalid limit" {
		t.Fatalf("bad limit: %d %s", rr.Code, rr.Body.Bytes())
	}
	rr = doAPI(h, http.MethodGet, "/api/events?before=0")
	if rr.Code != http.StatusBadRequest || decodeError(t, rr) != "invalid before" {
		t.Fatalf("bad before: %d %s", rr.Code, rr.Body.Bytes())
	}
}

func TestAPIEventsFilters(t *testing.T) {
	ctx := context.Background()
	s := openTestDB(t)
	now := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	insert := func(endpoint string, at time.Time) store.Event {
		t.Helper()
		ev, err := s.InsertEvent(ctx, store.NewEvent{
			Source: "webhook", Endpoint: endpoint, ContentType: "application/json",
			Body: []byte(`{}`), CreatedAt: at,
		})
		if err != nil {
			t.Fatal(err)
		}
		return ev
	}
	failFor := func(id int64) {
		t.Helper()
		j, err := s.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", EventID: &id, MaxAttempts: 1})
		if err != nil {
			t.Fatal(err)
		}
		claimed, err := s.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "w", Lease: time.Minute, Limit: 1})
		if err != nil || len(claimed) != 1 || claimed[0].ID != j.ID {
			t.Fatalf("claim: %v %+v", err, claimed)
		}
		if _, err := s.FailJob(ctx, store.FailOpts{
			JobID: claimed[0].ID, WorkerID: claimed[0].LeaseOwner,
			Attempt: claimed[0].Attempt, Error: "boom", MaxAttempt: true,
		}); err != nil {
			t.Fatal(err)
		}
	}

	githubOld := insert("github", now.Add(-3*time.Hour))
	stripe := insert("stripe", now.Add(-2*time.Hour))
	githubFailed := insert("github", now.Add(-30*time.Minute))
	shop := insert("shop-orders", now.Add(-10*time.Minute))
	failFor(githubFailed.ID)
	failFor(shop.ID)

	h := apiMux(s, func() time.Time { return now }, zerolog.Nop(), apiExtras{})
	get := func(path string) eventsListJSON {
		t.Helper()
		rr := doAPI(h, http.MethodGet, path)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: status = %d: %s", path, rr.Code, rr.Body.Bytes())
		}
		var got eventsListJSON
		if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	idsOf := func(got eventsListJSON) []int64 {
		out := make([]int64, len(got.Events))
		for i, ev := range got.Events {
			out[i] = ev.ID
		}
		return out
	}

	got := get("/api/events?input=github")
	if want := []int64{githubFailed.ID, githubOld.ID}; !slices.Equal(idsOf(got), want) || got.Total != 2 {
		t.Fatalf("input=github: ids=%v total=%d, want %v / 2", idsOf(got), got.Total, want)
	}
	if want := []string{"github", "shop-orders", "stripe"}; !slices.Equal(got.Inputs, want) {
		t.Fatalf("inputs = %v, want %v", got.Inputs, want)
	}

	after := now.Add(-90 * time.Minute).Format(time.RFC3339)
	got = get("/api/events?received_after=" + after)
	if want := []int64{shop.ID, githubFailed.ID}; !slices.Equal(idsOf(got), want) || got.Total != 2 {
		t.Fatalf("received_after: ids=%v total=%d, want %v / 2", idsOf(got), got.Total, want)
	}

	before := now.Add(-90 * time.Minute).Format(time.RFC3339)
	got = get("/api/events?received_before=" + before)
	if want := []int64{stripe.ID, githubOld.ID}; !slices.Equal(idsOf(got), want) || got.Total != 2 {
		t.Fatalf("received_before: ids=%v total=%d, want %v / 2", idsOf(got), got.Total, want)
	}

	got = get("/api/events?has_failed_jobs=true")
	if want := []int64{shop.ID, githubFailed.ID}; !slices.Equal(idsOf(got), want) || got.Total != 2 {
		t.Fatalf("has_failed_jobs: ids=%v total=%d, want %v / 2", idsOf(got), got.Total, want)
	}

	got = get("/api/events?input=github&has_failed_jobs=1&received_after=" + after + "&limit=1")
	if want := []int64{githubFailed.ID}; !slices.Equal(idsOf(got), want) || got.Total != 1 {
		t.Fatalf("combined page 1: ids=%v total=%d, want %v / 1", idsOf(got), got.Total, want)
	}
	got = get("/api/events?input=github&has_failed_jobs=1&received_after=" + after + "&limit=1&before=" + itoa(githubFailed.ID))
	if len(got.Events) != 0 || got.Total != 1 {
		t.Fatalf("combined page 2 should be empty, got ids=%v total=%d", idsOf(got), got.Total)
	}

	rr := doAPI(h, http.MethodGet, "/api/events?received_after=yesterday")
	if rr.Code != http.StatusBadRequest || decodeError(t, rr) != "invalid received_after" {
		t.Fatalf("bad received_after: %d %s", rr.Code, rr.Body.Bytes())
	}
	rr = doAPI(h, http.MethodGet, "/api/events?received_before=nope")
	if rr.Code != http.StatusBadRequest || decodeError(t, rr) != "invalid received_before" {
		t.Fatalf("bad received_before: %d %s", rr.Code, rr.Body.Bytes())
	}
	rr = doAPI(h, http.MethodGet, "/api/events?has_failed_jobs=maybe")
	if rr.Code != http.StatusBadRequest || decodeError(t, rr) != "invalid has_failed_jobs" {
		t.Fatalf("bad has_failed_jobs: %d %s", rr.Code, rr.Body.Bytes())
	}
	start := now.Add(-time.Hour).Format(time.RFC3339)
	end := now.Add(-2 * time.Hour).Format(time.RFC3339)
	rr = doAPI(h, http.MethodGet, "/api/events?received_after="+start+"&received_before="+end)
	if rr.Code != http.StatusBadRequest || decodeError(t, rr) != "invalid received range" {
		t.Fatalf("bad range: %d %s", rr.Code, rr.Body.Bytes())
	}
}

func TestAPIJobsDisplayStateAndLimit(t *testing.T) {
	ctx := context.Background()
	s := openTestDB(t)
	// now must not be in the future of the driver's clock, or ClaimJobs will
	// ignore jobs whose ScheduledAt we set relative to it.
	now := time.Now().UTC()
	mustEnqueue := func(queue, kind string, at time.Time) store.Job {
		t.Helper()
		j, err := s.EnqueueJob(ctx, store.NewJob{Queue: queue, Kind: kind, Args: []byte(`{}`), MaxAttempts: 3, ScheduledAt: at})
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	avail := mustEnqueue("default", "send", now)
	sched := mustEnqueue("default", "send", now.Add(time.Hour))
	other := mustEnqueue("mail", "later", now)
	_ = other

	// Delayed retry on default/send.
	src, err := s.EnqueueJob(ctx, store.NewJob{Queue: "default", Kind: "send", Args: []byte(`{}`), MaxAttempts: 3, ScheduledAt: now.Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimJobs(ctx, store.ClaimOpts{Queue: "default", WorkerID: "w", Lease: time.Minute, Limit: 1})
	if err != nil || len(claimed) != 1 || claimed[0].ID != src.ID {
		t.Fatalf("claim: %v %+v", err, claimed)
	}
	retryAt := now.Add(time.Minute)
	retried, err := s.FailJob(ctx, store.FailOpts{JobID: claimed[0].ID, WorkerID: claimed[0].LeaseOwner, Attempt: claimed[0].Attempt, Error: "later", RetryAt: &retryAt})
	if err != nil {
		t.Fatal(err)
	}

	h := apiMux(s, func() time.Time { return now }, zerolog.Nop(), apiExtras{})
	rr := doAPI(h, http.MethodGet, "/api/jobs?display_state=scheduled")
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.Bytes())
	}
	var got jobsListJSON
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Jobs) != 1 || got.Jobs[0].ID != sched.ID || got.Jobs[0].State != store.JobStatePending || got.Jobs[0].DisplayState != store.DisplayStateScheduled {
		t.Fatalf("scheduled = %+v", got.Jobs)
	}

	rr = doAPI(h, http.MethodGet, "/api/jobs?display_state=retrying")
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Jobs) != 1 || got.Jobs[0].ID != retried.ID || got.Jobs[0].DisplayState != store.DisplayStateRetrying {
		t.Fatalf("retrying = %+v", got.Jobs)
	}

	rr = doAPI(h, http.MethodGet, "/api/jobs?display_state=available&queue=default")
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Jobs) != 1 || got.Jobs[0].ID != avail.ID || got.Jobs[0].DisplayState != store.DisplayStateAvailable {
		t.Fatalf("available default = %+v", got.Jobs)
	}

	rr = doAPI(h, http.MethodGet, "/api/jobs?limit=1")
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Jobs) != 1 {
		t.Fatalf("limit 1 = %+v", got.Jobs)
	}
	rr = doAPI(h, http.MethodGet, "/api/jobs?limit=1&before="+itoa(got.Jobs[0].ID))
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if rr.Code != http.StatusOK || len(got.Jobs) != 1 {
		t.Fatalf("before page: %d %+v", rr.Code, got.Jobs)
	}

	rr = doAPI(h, http.MethodGet, "/api/jobs?display_state=pending")
	if rr.Code != http.StatusBadRequest || decodeError(t, rr) != "invalid display_state" {
		t.Fatalf("pending as display_state: %d %s", rr.Code, rr.Body.Bytes())
	}
	rr = doAPI(h, http.MethodGet, "/api/jobs?state=available")
	if rr.Code != http.StatusBadRequest || decodeError(t, rr) != "invalid state" {
		t.Fatalf("available as stored state: %d %s", rr.Code, rr.Body.Bytes())
	}
}

func TestAPIListFiltersRejectInvalidText(t *testing.T) {
	s := openTestDB(t)
	h := apiMux(s, nil, zerolog.Nop(), apiExtras{})
	cases := []struct{ path, want string }{
		{"/api/events?input=git%00hub", "invalid input"},
		{"/api/events?input=git%FFhub", "invalid input"},
		{"/api/jobs?queue=ord%00ers", "invalid queue"},
		{"/api/jobs?queue=ord%FFers", "invalid queue"},
		{"/api/jobs?kind=del%00iver", "invalid kind"},
		{"/api/jobs?kind=del%FFiver", "invalid kind"},
	}
	for _, tt := range cases {
		t.Run(tt.path, func(t *testing.T) {
			rr := doAPI(h, http.MethodGet, tt.path)
			if rr.Code != http.StatusBadRequest || decodeError(t, rr) != tt.want {
				t.Fatalf("status %d body %s, want 400 %q", rr.Code, rr.Body.Bytes(), tt.want)
			}
		})
	}
	// Clean filters still succeed, so the cases above did not break the handlers.
	rr := doAPI(h, http.MethodGet, "/api/events?input=github")
	if rr.Code != http.StatusOK {
		t.Fatalf("clean events: %d %s", rr.Code, rr.Body.Bytes())
	}
	rr = doAPI(h, http.MethodGet, "/api/jobs?queue=orders&kind=deliver")
	if rr.Code != http.StatusOK {
		t.Fatalf("clean jobs: %d %s", rr.Code, rr.Body.Bytes())
	}
}

func TestAPIQueuesAndPauseResume(t *testing.T) {
	ctx := context.Background()
	s := openTestDB(t)
	if _, err := s.EnqueueJob(ctx, store.NewJob{Queue: "mail", Kind: "send", Args: []byte(`{}`), MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnqueueJob(ctx, store.NewJob{Queue: "default", Kind: "send", Args: []byte(`{}`), MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}

	h := apiMux(s, nil, zerolog.Nop(), apiExtras{})
	rr := doAPI(h, http.MethodGet, "/api/queues")
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.Bytes())
	}
	var got queuesListJSON
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Queues) != 2 || got.Queues[0].Name != "default" || got.Queues[1].Name != "mail" {
		t.Fatalf("queues = %+v", got.Queues)
	}
	if got.Queues[1].Depth != 1 || got.Queues[1].Paused {
		t.Fatalf("mail = %+v", got.Queues[1])
	}

	rr = doAPICSRF(h, http.MethodPost, "/api/queues/mail/pause")
	if rr.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", rr.Code, rr.Body.Bytes())
	}
	var q queueJSON
	if err := json.Unmarshal(rr.Body.Bytes(), &q); err != nil {
		t.Fatal(err)
	}
	if q.Name != "mail" || !q.Paused {
		t.Fatalf("pause body = %+v", q)
	}
	_, err := s.ClaimJobs(ctx, store.ClaimOpts{Queue: "mail", WorkerID: "w", Lease: time.Minute, Limit: 1})
	if !errors.Is(err, store.ErrQueuePaused) {
		t.Fatalf("claim after pause: %v, want ErrQueuePaused", err)
	}
	// The other queue stays claimable.
	claimed, err := s.ClaimJobs(ctx, store.ClaimOpts{Queue: "default", WorkerID: "w", Lease: time.Minute, Limit: 1})
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim default after mail pause: %v %+v", err, claimed)
	}

	rr = doAPICSRF(h, http.MethodPost, "/api/queues/mail/resume")
	if rr.Code != http.StatusOK {
		t.Fatalf("resume: %d %s", rr.Code, rr.Body.Bytes())
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &q); err != nil {
		t.Fatal(err)
	}
	if q.Paused {
		t.Fatalf("resume body = %+v", q)
	}
	claimed, err = s.ClaimJobs(ctx, store.ClaimOpts{Queue: "mail", WorkerID: "w", Lease: time.Minute, Limit: 1})
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim after resume: %v %+v", err, claimed)
	}

	rr = doAPICSRF(h, http.MethodPost, "/api/queues/missing/pause")
	if rr.Code != http.StatusNotFound || decodeError(t, rr) != "queue not found" {
		t.Fatalf("missing pause: %d %s", rr.Code, rr.Body.Bytes())
	}
}

func TestAPIQueuesAfterCursor(t *testing.T) {
	ctx := context.Background()
	s := openTestDB(t)
	for _, name := range []string{"alpha", "beta", "gamma"} {
		if _, err := s.EnsureQueue(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	h := apiMux(s, nil, zerolog.Nop(), apiExtras{})
	var seen []string
	after := ""
	for page := 0; ; page++ {
		if page > 5 {
			t.Fatal("pagination did not terminate")
		}
		path := "/api/queues?limit=1"
		if after != "" {
			path += "&after=" + after
		}
		rr := doAPI(h, http.MethodGet, path)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: status = %d: %s", path, rr.Code, rr.Body.Bytes())
		}
		var got queuesListJSON
		if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Queues) == 0 {
			break
		}
		if len(got.Queues) != 1 {
			t.Fatalf("%s: page size = %d, want 1: %+v", path, len(got.Queues), got.Queues)
		}
		name := got.Queues[0].Name
		for _, prev := range seen {
			if prev == name {
				t.Fatalf("repeated queue %q in %v", name, seen)
			}
		}
		seen = append(seen, name)
		after = name
	}
	if want := []string{"alpha", "beta", "gamma"}; !slices.Equal(seen, want) {
		t.Fatalf("paged names = %v, want %v", seen, want)
	}
}

func TestAPICounts(t *testing.T) {
	ctx := context.Background()
	s := openTestDB(t)
	now := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	if _, err := s.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "gh", Body: []byte(`{}`), CreatedAt: now.Add(-48 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "gh", Body: []byte(`{}`), CreatedAt: now.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnqueueJob(ctx, store.NewJob{Queue: "default", Kind: "k", Args: []byte(`{}`), MaxAttempts: 1, ScheduledAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnqueueJob(ctx, store.NewJob{Queue: "mail", Kind: "k", Args: []byte(`{}`), MaxAttempts: 1, ScheduledAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PauseQueue(ctx, "mail"); err != nil {
		t.Fatal(err)
	}

	h := apiMux(s, func() time.Time { return now }, zerolog.Nop(), apiExtras{WebhookEndpoints: 4, RoutingRules: 6, HTTPTargets: 2})
	rr := doAPI(h, http.MethodGet, "/api/counts")
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.Bytes())
	}
	var got countsJSON
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Events != 2 || got.Events24h != 1 {
		t.Fatalf("events = %d events_24h = %d", got.Events, got.Events24h)
	}
	if got.Jobs.Available != 1 || got.Jobs.Scheduled != 1 || got.Jobs.Total != 2 {
		t.Fatalf("jobs = %+v", got.Jobs)
	}
	if got.Queues != 2 || got.QueuesPaused != 1 {
		t.Fatalf("queues = %d paused = %d", got.Queues, got.QueuesPaused)
	}
	if got.WebhookEndpoints != 4 || got.RoutingRules != 6 || got.HTTPTargets != 2 {
		t.Fatalf("extras = %+v", got)
	}
}

func TestAPILogs500WithoutHeadersOrBodies(t *testing.T) {
	var buf bytes.Buffer
	log := zerolog.New(&buf)
	h := apiMux(stubAPIError{err: errors.New("db down")}, nil, log, apiExtras{})
	const (
		auth   = "Bearer secret-token"
		cookie = "session=secret-cookie"
		body   = `{"secret":"do-not-log"}`
	)
	for _, path := range []string{"/api/events", "/api/jobs", "/api/queues", "/api/counts"} {
		buf.Reset()
		req := httptest.NewRequest(http.MethodGet, path, strings.NewReader(body))
		req.Header.Set("Authorization", auth)
		req.Header.Set("Cookie", cookie)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != http.StatusInternalServerError {
			t.Fatalf("%s: status = %d: %s", path, rr.Code, rr.Body.Bytes())
		}
		out := buf.String()
		if !strings.Contains(out, "db down") || !strings.Contains(out, path) {
			t.Fatalf("%s: log = %s", path, out)
		}
		for _, leak := range []string{
			"Authorization", "Cookie", "Bearer", "secret-token",
			"secret-cookie", "do-not-log", body,
		} {
			if strings.Contains(out, leak) {
				t.Fatalf("%s: log leaked %q: %s", path, leak, out)
			}
		}
	}
}

type stubAPIError struct{ err error }

func (s stubAPIError) ListEvents(context.Context, store.ListEventsOpts) ([]store.Event, error) {
	return nil, s.err
}
func (s stubAPIError) GetEvent(context.Context, int64) (store.Event, error) {
	return store.Event{}, s.err
}
func (s stubAPIError) CountEvents(context.Context, time.Time) (int64, error) { return 0, s.err }
func (s stubAPIError) CountEventsMatching(context.Context, store.ListEventsOpts) (int64, error) {
	return 0, s.err
}
func (s stubAPIError) ListEventEndpoints(context.Context) ([]string, error) {
	return nil, s.err
}
func (s stubAPIError) ListJobs(context.Context, store.ListJobsOpts) ([]store.Job, error) {
	return nil, s.err
}
func (s stubAPIError) GetJob(context.Context, int64) (store.Job, error) { return store.Job{}, s.err }
func (s stubAPIError) CountJobs(context.Context, time.Time) (store.JobCounts, error) {
	return store.JobCounts{}, s.err
}
func (s stubAPIError) JobCountsByEvent(context.Context, []int64) ([]store.EventJobCounts, error) {
	return nil, s.err
}
func (s stubAPIError) ListQueueStats(context.Context, store.ListQueuesOpts) ([]store.QueueStats, error) {
	return nil, s.err
}
func (s stubAPIError) CountQueues(context.Context) (store.QueueCounts, error) {
	return store.QueueCounts{}, s.err
}
func (s stubAPIError) PauseQueue(context.Context, string) (store.Queue, error) {
	return store.Queue{}, s.err
}
func (s stubAPIError) ResumeQueue(context.Context, string) (store.Queue, error) {
	return store.Queue{}, s.err
}
func (s stubAPIError) Retry(context.Context, int64) (store.Job, error) {
	return store.Job{}, s.err
}
func (s stubAPIError) Cancel(context.Context, int64) (store.Job, error) {
	return store.Job{}, s.err
}

func jsonRawField(t *testing.T, raw []byte, field string) (json.RawMessage, bool) {
	t.Helper()
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	events, ok := top["events"]
	if !ok {
		return nil, false
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(events, &items); err != nil {
		t.Fatal(err)
	}
	if len(items) == 0 {
		return nil, false
	}
	v, ok := items[0][field]
	return v, ok
}

func itoa(id int64) string {
	return strconv.FormatInt(id, 10)
}

func TestAPIJobRetryAndCancel(t *testing.T) {
	ctx := context.Background()
	s := openTestDB(t)
	h := apiMux(s, nil, zerolog.Nop(), apiExtras{})

	enqueue := func(queue string, maxAttempts int) store.Job {
		t.Helper()
		j, err := s.EnqueueJob(ctx, store.NewJob{Queue: queue, Kind: "send", Args: []byte(`{}`), MaxAttempts: maxAttempts})
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	fail := func(queue string, maxAttempts int) store.Job {
		t.Helper()
		_ = enqueue(queue, maxAttempts)
		claimed, err := s.ClaimJobs(ctx, store.ClaimOpts{Queue: queue, WorkerID: "w", Lease: time.Minute, Limit: 1})
		if err != nil || len(claimed) != 1 {
			t.Fatalf("claim: %v %+v", err, claimed)
		}
		f, err := s.FailJob(ctx, store.FailOpts{
			JobID: claimed[0].ID, WorkerID: claimed[0].LeaseOwner,
			Attempt: claimed[0].Attempt, Error: "boom", MaxAttempt: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}

	t.Run("csrf required", func(t *testing.T) {
		j := fail("csrf-retry", 1)
		for _, path := range []string{
			"/api/jobs/" + itoa(j.ID) + "/retry",
			"/api/jobs/" + itoa(j.ID) + "/cancel",
		} {
			rr := doAPI(h, http.MethodPost, path)
			if rr.Code != http.StatusForbidden || decodeError(t, rr) != "forbidden" {
				t.Fatalf("%s without CSRF: %d %s", path, rr.Code, rr.Body.Bytes())
			}
		}
	})

	t.Run("retry failed", func(t *testing.T) {
		j := fail("retry-ok", 3)
		rr := doAPICSRF(h, http.MethodPost, "/api/jobs/"+itoa(j.ID)+"/retry")
		if rr.Code != http.StatusOK {
			t.Fatalf("retry: %d %s", rr.Code, rr.Body.Bytes())
		}
		var got jobListItemJSON
		if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.ID != j.ID || got.State != store.JobStatePending || got.DisplayState != store.DisplayStateAvailable {
			t.Fatalf("retry body = %+v, want pending/available job %d", got, j.ID)
		}
		if got.Attempt != 1 || got.MaxAttempts != 4 || got.OriginalMaxAttempts != 3 {
			t.Fatalf("budget = attempt %d max %d original %d, want 1, 4 and 3", got.Attempt, got.MaxAttempts, got.OriginalMaxAttempts)
		}
		var top map[string]json.RawMessage
		if err := json.Unmarshal(rr.Body.Bytes(), &top); err != nil {
			t.Fatal(err)
		}
		raw, ok := top["original_max_attempts"]
		if !ok || string(raw) != "3" {
			t.Fatalf("original_max_attempts in payload = %s (present %v), want 3", raw, ok)
		}
		if got.LastError != "" {
			t.Fatalf("last_error = %q, want empty", got.LastError)
		}
	})

	t.Run("retry ineligible and unknown", func(t *testing.T) {
		pending := enqueue("retry-pending", 1)
		rr := doAPICSRF(h, http.MethodPost, "/api/jobs/"+itoa(pending.ID)+"/retry")
		if rr.Code != http.StatusConflict || decodeError(t, rr) != "job cannot be retried" {
			t.Fatalf("retry pending: %d %s", rr.Code, rr.Body.Bytes())
		}

		failed := fail("retry-twice", 1)
		rr = doAPICSRF(h, http.MethodPost, "/api/jobs/"+itoa(failed.ID)+"/retry")
		if rr.Code != http.StatusOK {
			t.Fatalf("first retry: %d %s", rr.Code, rr.Body.Bytes())
		}
		rr = doAPICSRF(h, http.MethodPost, "/api/jobs/"+itoa(failed.ID)+"/retry")
		if rr.Code != http.StatusConflict || decodeError(t, rr) != "job cannot be retried" {
			t.Fatalf("second retry: %d %s", rr.Code, rr.Body.Bytes())
		}

		rr = doAPICSRF(h, http.MethodPost, "/api/jobs/424242/retry")
		if rr.Code != http.StatusNotFound || decodeError(t, rr) != "job not found" {
			t.Fatalf("retry missing: %d %s", rr.Code, rr.Body.Bytes())
		}
	})

	t.Run("cancel pending and running", func(t *testing.T) {
		pending := enqueue("cancel-pending", 1)
		rr := doAPICSRF(h, http.MethodPost, "/api/jobs/"+itoa(pending.ID)+"/cancel")
		if rr.Code != http.StatusOK {
			t.Fatalf("cancel pending: %d %s", rr.Code, rr.Body.Bytes())
		}
		var got jobListItemJSON
		if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.State != store.JobStateCancelled || got.DisplayState != store.DisplayStateCancelled {
			t.Fatalf("cancel body = %+v", got)
		}

		running := enqueue("cancel-running", 1)
		claimed, err := s.ClaimJobs(ctx, store.ClaimOpts{Queue: "cancel-running", WorkerID: "w", Lease: time.Minute, Limit: 1})
		if err != nil || len(claimed) != 1 {
			t.Fatalf("claim: %v %+v", err, claimed)
		}
		rr = doAPICSRF(h, http.MethodPost, "/api/jobs/"+itoa(running.ID)+"/cancel")
		if rr.Code != http.StatusOK {
			t.Fatalf("cancel running: %d %s", rr.Code, rr.Body.Bytes())
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.State != store.JobStateCancelled {
			t.Fatalf("cancel running body = %+v", got)
		}
	})

	t.Run("cancel ineligible and unknown", func(t *testing.T) {
		failed := fail("cancel-failed", 1)
		rr := doAPICSRF(h, http.MethodPost, "/api/jobs/"+itoa(failed.ID)+"/cancel")
		if rr.Code != http.StatusConflict || decodeError(t, rr) != "job cannot be cancelled" {
			t.Fatalf("cancel failed: %d %s", rr.Code, rr.Body.Bytes())
		}

		pending := enqueue("cancel-twice", 1)
		rr = doAPICSRF(h, http.MethodPost, "/api/jobs/"+itoa(pending.ID)+"/cancel")
		if rr.Code != http.StatusOK {
			t.Fatalf("first cancel: %d %s", rr.Code, rr.Body.Bytes())
		}
		rr = doAPICSRF(h, http.MethodPost, "/api/jobs/"+itoa(pending.ID)+"/cancel")
		if rr.Code != http.StatusConflict || decodeError(t, rr) != "job cannot be cancelled" {
			t.Fatalf("second cancel: %d %s", rr.Code, rr.Body.Bytes())
		}

		rr = doAPICSRF(h, http.MethodPost, "/api/jobs/424242/cancel")
		if rr.Code != http.StatusNotFound || decodeError(t, rr) != "job not found" {
			t.Fatalf("cancel missing: %d %s", rr.Code, rr.Body.Bytes())
		}
	})

	t.Run("invalid id", func(t *testing.T) {
		for _, path := range []string{
			"/api/jobs/0/retry", "/api/jobs/-1/retry", "/api/jobs/abc/retry",
			"/api/jobs/01/retry", "/api/jobs/+1/retry",
			"/api/jobs/0/cancel", "/api/jobs/abc/cancel",
		} {
			rr := doAPICSRF(h, http.MethodPost, path)
			if rr.Code != http.StatusBadRequest || decodeError(t, rr) != "invalid job id" {
				t.Fatalf("%s: %d %s", path, rr.Code, rr.Body.Bytes())
			}
		}
	})

	t.Run("concurrent retries one 409", func(t *testing.T) {
		j := fail("retry-race", 1)
		type outcome struct {
			code int
			body string
		}
		out := make(chan outcome, 2)
		for range 2 {
			go func() {
				rr := doAPICSRF(h, http.MethodPost, "/api/jobs/"+itoa(j.ID)+"/retry")
				out <- outcome{code: rr.Code, body: rr.Body.String()}
			}()
		}
		a, b := <-out, <-out
		codes := []int{a.code, b.code}
		slices.Sort(codes)
		if codes[0] != http.StatusOK || codes[1] != http.StatusConflict {
			t.Fatalf("concurrent retry statuses = %v (%q, %q), want 200 and 409", codes, a.body, b.body)
		}
	})
}

// The job action routes are registered without a method so a GET (or any
// non-POST) reaches the handler and returns 405 with Allow: POST, instead
// of falling through to a UI catch-all that 404s reserved /api paths
// (same as PK-38 replay).
func TestAPIJobActionsMethodNotAllowed(t *testing.T) {
	mux := http.NewServeMux()
	apiHandler{store: openTestDB(t), jobs: &recordingJobs{job: store.Job{ID: 1}}, log: zerolog.Nop()}.register(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) })
	h := requireAPICSRF(mux)
	for _, action := range []string{"retry", "cancel"} {
		t.Run("GET "+action, func(t *testing.T) {
			rr := doAPI(h, http.MethodGet, "/api/jobs/1/"+action)
			if rr.Code != http.StatusMethodNotAllowed || decodeError(t, rr) != "method not allowed" {
				t.Fatalf("GET /api/jobs/1/%s: %d %s, want 405 method not allowed", action, rr.Code, rr.Body.Bytes())
			}
			if allow := rr.Header().Get("Allow"); allow != http.MethodPost {
				t.Fatalf("Allow = %q, want POST", allow)
			}
		})
	}
}

// recordingJobs records which Client method a route called.
type recordingJobs struct {
	calls []string
	job   store.Job
}

func (r *recordingJobs) Retry(_ context.Context, id int64) (store.Job, error) {
	r.calls = append(r.calls, "retry "+itoa(id))
	return r.job, nil
}

func (r *recordingJobs) Cancel(_ context.Context, id int64) (store.Job, error) {
	r.calls = append(r.calls, "cancel "+itoa(id))
	return r.job, nil
}

// The retry and cancel routes go through the Client (jobActions), not the
// store, so the Client can wake its claim loop and log the action (PK-90).
func TestAPIJobActionsUseClient(t *testing.T) {
	t.Run("routes call jobActions", func(t *testing.T) {
		rec := &recordingJobs{job: store.Job{ID: 7, Queue: "q", Kind: "k", State: store.JobStateCancelled, MaxAttempts: 3, OriginalMaxAttempts: 3}}
		mux := http.NewServeMux()
		apiHandler{store: openTestDB(t), jobs: rec, log: zerolog.Nop()}.register(mux)
		h := requireAPICSRF(mux)
		for _, path := range []string{"/api/jobs/7/retry", "/api/jobs/7/cancel"} {
			if rr := doAPICSRF(h, http.MethodPost, path); rr.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", path, rr.Code, rr.Body.Bytes())
			}
		}
		if !slices.Equal(rec.calls, []string{"retry 7", "cancel 7"}) {
			t.Fatalf("calls = %v, want retry then cancel through jobActions", rec.calls)
		}
	})

	t.Run("nil job actions is a 500", func(t *testing.T) {
		mux := http.NewServeMux()
		apiHandler{store: openTestDB(t), log: zerolog.Nop()}.register(mux)
		rr := doAPICSRF(requireAPICSRF(mux), http.MethodPost, "/api/jobs/1/retry")
		if rr.Code != http.StatusInternalServerError || decodeError(t, rr) != "retry job failed" {
			t.Fatalf("nil jobs: %d %s", rr.Code, rr.Body.Bytes())
		}
	})

	t.Run("client logs the audit line", func(t *testing.T) {
		ctx := context.Background()
		s := openTestDB(t)
		var buf bytes.Buffer
		h := apiMux(s, nil, zerolog.New(&buf), apiExtras{})

		running, err := s.EnqueueJob(ctx, store.NewJob{Queue: "audit", Kind: "send", Args: []byte(`{}`), MaxAttempts: 1})
		if err != nil {
			t.Fatal(err)
		}
		claimed, err := s.ClaimJobs(ctx, store.ClaimOpts{Queue: "audit", WorkerID: "w", Lease: time.Minute, Limit: 1})
		if err != nil || len(claimed) != 1 {
			t.Fatalf("claim: %v %+v", err, claimed)
		}
		if rr := doAPICSRF(h, http.MethodPost, "/api/jobs/"+itoa(running.ID)+"/cancel"); rr.Code != http.StatusOK {
			t.Fatalf("cancel running: %d %s", rr.Code, rr.Body.Bytes())
		}
		if !strings.Contains(buf.String(), `"message":"job cancelled"`) || !strings.Contains(buf.String(), `"job_id":`+itoa(running.ID)) {
			t.Fatalf("log = %s, want a job cancelled line with job_id %d", buf.String(), running.ID)
		}

		buf.Reset()
		failed, err := s.EnqueueJob(ctx, store.NewJob{Queue: "audit-retry", Kind: "send", Args: []byte(`{}`), MaxAttempts: 1})
		if err != nil {
			t.Fatal(err)
		}
		c2, err := s.ClaimJobs(ctx, store.ClaimOpts{Queue: "audit-retry", WorkerID: "w", Lease: time.Minute, Limit: 1})
		if err != nil || len(c2) != 1 {
			t.Fatalf("claim: %v %+v", err, c2)
		}
		if _, err := s.FailJob(ctx, store.FailOpts{JobID: failed.ID, WorkerID: "w", Attempt: c2[0].Attempt, Error: "boom", MaxAttempt: true}); err != nil {
			t.Fatal(err)
		}
		if rr := doAPICSRF(h, http.MethodPost, "/api/jobs/"+itoa(failed.ID)+"/retry"); rr.Code != http.StatusOK {
			t.Fatalf("retry: %d %s", rr.Code, rr.Body.Bytes())
		}
		if !strings.Contains(buf.String(), `"message":"job retried"`) || !strings.Contains(buf.String(), `"job_id":`+itoa(failed.ID)) {
			t.Fatalf("log = %s, want a job retried line with job_id %d", buf.String(), failed.ID)
		}
	})
}

// The list API reports duplicate_count for every event: 0 for a single
// delivery, N-1 after N deliveries with the same dedupe key (ADR-0007).
func TestAPIEventsDuplicateCount(t *testing.T) {
	ctx := context.Background()
	s := openTestDB(t)
	now := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	in := store.NewEvent{Source: "webhook", Endpoint: "github", Body: []byte(`{}`), DedupeKey: "d-1", CreatedAt: now}
	var dupID int64
	for range 3 {
		ev, err := s.InsertEvent(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		dupID = ev.ID
	}
	single, err := s.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "github", Body: []byte(`{}`), CreatedAt: now.Add(time.Second)})
	if err != nil {
		t.Fatal(err)
	}

	h := apiMux(s, func() time.Time { return now }, zerolog.Nop(), apiExtras{})
	rr := doAPI(h, http.MethodGet, "/api/events")
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.Bytes())
	}
	var got eventsListJSON
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	counts := map[int64]int{}
	for _, e := range got.Events {
		counts[e.ID] = e.DuplicateCount
	}
	if len(got.Events) != 2 || counts[dupID] != 2 || counts[single.ID] != 0 {
		t.Fatalf("duplicate counts = %v, want %d:2 %d:0", counts, dupID, single.ID)
	}
	if !strings.Contains(rr.Body.String(), `"duplicate_count":0`) {
		t.Fatalf("duplicate_count must be present even when 0: %s", rr.Body.String())
	}
}

func TestEncodeEventListItemMethodPath(t *testing.T) {
	tests := []struct {
		name       string
		headers    map[string]string
		wantMethod string
		wantPath   string
	}{
		{
			name:       "webhook request line",
			headers:    map[string]string{":method": "POST", ":path": "/in/github", "Authorization": "Bearer x"},
			wantMethod: "POST", wantPath: "/in/github",
		},
		{name: "no headers", headers: nil},
		{name: "only method", headers: map[string]string{":method": "PUT"}, wantMethod: "PUT"},
		{name: "only path", headers: map[string]string{":path": "/in/e?x=1"}, wantPath: "/in/e?x=1"},
		{name: "case-sensitive pseudo keys", headers: map[string]string{":METHOD": "POST", "Method": "GET", "Path": "/p"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev := store.Event{ID: 1, Source: "webhook", Endpoint: "e", Headers: tt.headers}
			got := encodeEventListItem(ev, store.EventJobCounts{})
			if got.Method != tt.wantMethod || got.Path != tt.wantPath {
				t.Fatalf("method/path = %q %q, want %q %q", got.Method, got.Path, tt.wantMethod, tt.wantPath)
			}
			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			if _, ok := fields["headers"]; ok {
				t.Fatalf("encoded list item has headers: %s", raw)
			}
			if _, ok := fields["method"]; !ok {
				t.Fatalf("encoded list item missing method: %s", raw)
			}
			if _, ok := fields["path"]; !ok {
				t.Fatalf("encoded list item missing path: %s", raw)
			}
		})
	}
}
