package postkeep_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/forward"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

type fakeTimelineStore struct {
	ev       store.Event
	getErr   error
	jobs     []store.Job
	attempts map[int64][]store.Attempt
	listErr  error
}

func (f fakeTimelineStore) GetEvent(_ context.Context, id int64) (store.Event, error) {
	if f.getErr != nil {
		return store.Event{}, f.getErr
	}
	if f.ev.ID != id {
		return store.Event{}, store.ErrNotFound
	}
	return f.ev, nil
}

func (f fakeTimelineStore) ListJobsByEvent(context.Context, int64, int) ([]store.Job, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]store.Job(nil), f.jobs...), nil
}

func (f fakeTimelineStore) ListAttempts(_ context.Context, jobID int64, _ int) ([]store.Attempt, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]store.Attempt(nil), f.attempts[jobID]...), nil
}

func evAt(id int64, at time.Time) store.Event {
	return store.Event{
		ID:        id,
		CreatedAt: at,
		Source:    "webhook",
		Endpoint:  "gh",
		Headers:   map[string]string{"X-GitHub-Event": "push"},
		Body:      []byte(`{"ref":"refs/heads/main"}`),
	}
}

func jobAt(id, eventID int64, kind, queue string, at time.Time, state store.JobState) store.Job {
	eid := eventID
	return store.Job{
		ID: id, Queue: queue, Kind: kind, State: state,
		EventID: &eid, CreatedAt: at, UpdatedAt: at,
	}
}

func attAt(id, jobID int64, n int, at time.Time, err string, status *int, out []byte) store.Attempt {
	return store.Attempt{
		ID: id, JobID: jobID, Number: n,
		StartedAt: at.Add(-time.Millisecond), FinishedAt: at,
		Error: err, HTTPStatus: status, Output: out,
	}
}

func status(n int) *int { return &n }

func kinds(tl postkeep.Timeline) []postkeep.TimelineKind {
	out := make([]postkeep.TimelineKind, len(tl.Entries))
	for i, e := range tl.Entries {
		out[i] = e.Kind
	}
	return out
}

func TestLoadTimeline(t *testing.T) {
	t0 := time.Date(2026, 11, 10, 6, 0, 0, 0, time.UTC)
	event := evAt(7, t0)
	rules := []postkeep.Rule{
		{Name: "deploy", Source: "webhook", Endpoint: "gh", Kind: "forward.hooks", Queue: "default"},
		{Name: "audit", Source: "webhook", Endpoint: "gh", Kind: "audit", Queue: "audit"},
		{Name: "other endpoint", Source: "webhook", Endpoint: "stripe", Kind: "bill"},
	}

	tests := []struct {
		name string
		s    fakeTimelineStore
		opts postkeep.TimelineOpts
		// wantErr, if set, must be found with errors.Is.
		wantErr error
		check   func(t *testing.T, tl postkeep.Timeline)
	}{
		{
			name:    "unknown event",
			s:       fakeTimelineStore{ev: evAt(1, t0)},
			wantErr: store.ErrNotFound,
		},
		{
			name: "arrival only",
			s:    fakeTimelineStore{ev: event},
			check: func(t *testing.T, tl postkeep.Timeline) {
				if tl.Event.ID != 7 || string(tl.Event.Body) != `{"ref":"refs/heads/main"}` {
					t.Fatalf("event = %+v", tl.Event)
				}
				if len(tl.Matches) != 2 || tl.Matches[0].Name != "deploy" || tl.Matches[1].Name != "audit" {
					t.Fatalf("matches = %+v", tl.Matches)
				}
				if got := kinds(tl); len(got) != 1 || got[0] != postkeep.TimelineKindArrival {
					t.Fatalf("kinds = %v", got)
				}
				if tl.Entries[0].Event == nil || !tl.Entries[0].At.Equal(t0) {
					t.Fatalf("arrival = %+v", tl.Entries[0])
				}
				if tl.Truncated || len(tl.Jobs) != 0 {
					t.Fatalf("jobs/truncated = %+v %v", tl.Jobs, tl.Truncated)
				}
			},
		},
		{
			name: "retried HTTP job is chronological with final state",
			s: fakeTimelineStore{
				ev: event,
				jobs: []store.Job{
					jobAt(11, 7, "forward.hooks", "default", t0, store.JobStateCompleted),
				},
				attempts: map[int64][]store.Attempt{
					11: {
						attAt(1, 11, 1, t0.Add(2*time.Second), "forward: unexpected status", status(500), []byte("down")),
						attAt(2, 11, 2, t0.Add(4*time.Second), "", status(200), []byte("ok")),
					},
				},
			},
			check: func(t *testing.T, tl postkeep.Timeline) {
				want := []postkeep.TimelineKind{
					postkeep.TimelineKindArrival,
					postkeep.TimelineKindMatch,
					postkeep.TimelineKindJob,
					postkeep.TimelineKindAttempt,
					postkeep.TimelineKindAttempt,
				}
				if got := kinds(tl); !equalKinds(got, want) {
					t.Fatalf("kinds = %v, want %v", got, want)
				}
				if tl.Entries[1].Match == nil || tl.Entries[1].Match.Rule.Name != "deploy" || tl.Entries[1].Match.JobID != 11 {
					t.Fatalf("match = %+v", tl.Entries[1].Match)
				}
				if j := tl.Entries[2].Job; j == nil || j.State != store.JobStateCompleted || j.ID != 11 {
					t.Fatalf("job = %+v", tl.Entries[2].Job)
				}
				a1, a2 := tl.Entries[3].Attempt, tl.Entries[4].Attempt
				if a1 == nil || a1.Number != 1 || a1.Error == "" || a1.HTTPStatus == nil || *a1.HTTPStatus != 500 || string(a1.Output) != "down" {
					t.Fatalf("attempt 1 = %+v", a1)
				}
				if a2 == nil || a2.Number != 2 || a2.Error != "" || a2.HTTPStatus == nil || *a2.HTTPStatus != 200 || string(a2.Output) != "ok" {
					t.Fatalf("attempt 2 = %+v", a2)
				}
				if len(tl.Jobs) != 1 || tl.Jobs[0].Job.State != store.JobStateCompleted || len(tl.Jobs[0].Attempts) != 2 {
					t.Fatalf("jobs = %+v", tl.Jobs)
				}
			},
		},
		{
			name: "replay-created job is later than the original",
			s: fakeTimelineStore{
				ev: event,
				jobs: []store.Job{
					jobAt(11, 7, "forward.hooks", "default", t0, store.JobStateCompleted),
					jobAt(12, 7, "forward.hooks", "default", t0.Add(time.Minute), store.JobStatePending),
				},
				attempts: map[int64][]store.Attempt{
					11: {attAt(1, 11, 1, t0.Add(2*time.Second), "", status(200), []byte("ok"))},
				},
			},
			check: func(t *testing.T, tl postkeep.Timeline) {
				want := []postkeep.TimelineKind{
					postkeep.TimelineKindArrival,
					postkeep.TimelineKindMatch, postkeep.TimelineKindJob, postkeep.TimelineKindAttempt,
					postkeep.TimelineKindMatch, postkeep.TimelineKindJob,
				}
				if got := kinds(tl); !equalKinds(got, want) {
					t.Fatalf("kinds = %v, want %v", got, want)
				}
				if tl.Entries[1].Match.JobID != 11 || tl.Entries[4].Match.JobID != 12 {
					t.Fatalf("attributed jobs = %d, %d", tl.Entries[1].Match.JobID, tl.Entries[4].Match.JobID)
				}
				if tl.Entries[4].At.Before(tl.Entries[3].At) {
					t.Fatalf("replay job at %v is not after first attempt %v", tl.Entries[4].At, tl.Entries[3].At)
				}
				if tl.Entries[5].Job == nil || tl.Entries[5].Job.ID != 12 || tl.Entries[5].Job.State != store.JobStatePending {
					t.Fatalf("replay job = %+v", tl.Entries[5].Job)
				}
			},
		},
		{
			name: "same-time entries order arrival, match, job, attempt",
			s: fakeTimelineStore{
				ev: event,
				jobs: []store.Job{
					jobAt(11, 7, "forward.hooks", "default", t0, store.JobStateFailed),
				},
				attempts: map[int64][]store.Attempt{
					11: {attAt(1, 11, 1, t0, "boom", nil, nil)},
				},
			},
			check: func(t *testing.T, tl postkeep.Timeline) {
				want := []postkeep.TimelineKind{
					postkeep.TimelineKindArrival, postkeep.TimelineKindMatch, postkeep.TimelineKindJob, postkeep.TimelineKindAttempt,
				}
				if got := kinds(tl); !equalKinds(got, want) {
					t.Fatalf("kinds = %v, want %v", got, want)
				}
			},
		},
		{
			name: "two rules attribute jobs in rule order, including replay",
			s: fakeTimelineStore{
				ev: event,
				jobs: []store.Job{
					jobAt(11, 7, "forward.hooks", "default", t0, store.JobStatePending),
					jobAt(12, 7, "audit", "audit", t0, store.JobStatePending),
					jobAt(13, 7, "forward.hooks", "default", t0.Add(time.Minute), store.JobStatePending),
					jobAt(14, 7, "audit", "audit", t0.Add(time.Minute), store.JobStatePending),
				},
			},
			check: func(t *testing.T, tl postkeep.Timeline) {
				var names []string
				for _, e := range tl.Entries {
					if e.Kind == postkeep.TimelineKindMatch {
						names = append(names, e.Match.Rule.Name)
					}
				}
				want := []string{"deploy", "audit", "deploy", "audit"}
				if len(names) != 4 || names[0] != want[0] || names[1] != want[1] || names[2] != want[2] || names[3] != want[3] {
					t.Fatalf("match names = %v, want %v", names, want)
				}
			},
		},
		{
			name: "job with no current rule still appears",
			s: fakeTimelineStore{
				ev:   event,
				jobs: []store.Job{jobAt(11, 7, "retired.kind", "default", t0, store.JobStateFailed)},
			},
			check: func(t *testing.T, tl postkeep.Timeline) {
				want := []postkeep.TimelineKind{postkeep.TimelineKindArrival, postkeep.TimelineKindJob}
				if got := kinds(tl); !equalKinds(got, want) {
					t.Fatalf("kinds = %v, want %v", got, want)
				}
			},
		},
		{
			name: "caps truncate oldest-first jobs and attempts",
			s: fakeTimelineStore{
				ev: event,
				jobs: []store.Job{
					jobAt(11, 7, "forward.hooks", "default", t0, store.JobStateCompleted),
					jobAt(12, 7, "forward.hooks", "default", t0.Add(time.Minute), store.JobStatePending),
					jobAt(13, 7, "forward.hooks", "default", t0.Add(2*time.Minute), store.JobStatePending),
				},
				attempts: map[int64][]store.Attempt{
					11: {
						attAt(1, 11, 1, t0.Add(time.Second), "fail", status(500), []byte("a")),
						attAt(2, 11, 2, t0.Add(2*time.Second), "", status(200), []byte("b")),
					},
				},
			},
			opts: postkeep.TimelineOpts{MaxJobs: 2, MaxAttemptsPerJob: 1, MaxOutputBytes: 1024},
			check: func(t *testing.T, tl postkeep.Timeline) {
				if !tl.Truncated {
					t.Fatal("expected Truncated")
				}
				if len(tl.Jobs) != 2 || tl.Jobs[0].Job.ID != 11 || tl.Jobs[1].Job.ID != 12 {
					t.Fatalf("jobs = %+v", tl.Jobs)
				}
				if len(tl.Jobs[0].Attempts) != 1 || tl.Jobs[0].Attempts[0].Number != 1 {
					t.Fatalf("attempts = %+v", tl.Jobs[0].Attempts)
				}
			},
		},
		{
			name: "output budget omits later attempt bodies but keeps status",
			s: fakeTimelineStore{
				ev: event,
				jobs: []store.Job{
					jobAt(11, 7, "forward.hooks", "default", t0, store.JobStateCompleted),
				},
				attempts: map[int64][]store.Attempt{
					11: {
						attAt(1, 11, 1, t0.Add(time.Second), "fail", status(500), []byte("1234")),
						attAt(2, 11, 2, t0.Add(2*time.Second), "", status(200), []byte("5678")),
					},
				},
			},
			opts: postkeep.TimelineOpts{MaxOutputBytes: 4},
			check: func(t *testing.T, tl postkeep.Timeline) {
				if !tl.Truncated {
					t.Fatal("expected Truncated when output is omitted")
				}
				var atts []postkeep.TimelineEntry
				for _, e := range tl.Entries {
					if e.Kind == postkeep.TimelineKindAttempt {
						atts = append(atts, e)
					}
				}
				if len(atts) != 2 {
					t.Fatalf("attempts = %d", len(atts))
				}
				if atts[0].OutputOmitted || string(atts[0].Attempt.Output) != "1234" {
					t.Fatalf("first output = omitted=%v %q", atts[0].OutputOmitted, atts[0].Attempt.Output)
				}
				if !atts[1].OutputOmitted || atts[1].Attempt.Output != nil {
					t.Fatalf("second output = omitted=%v %q", atts[1].OutputOmitted, atts[1].Attempt.Output)
				}
				if atts[1].Attempt.HTTPStatus == nil || *atts[1].Attempt.HTTPStatus != 200 || atts[1].Attempt.Error != "" {
					t.Fatalf("second status lost: %+v", atts[1].Attempt)
				}
				if len(tl.Jobs) != 1 || len(tl.Jobs[0].Attempts) != 2 {
					t.Fatalf("jobs = %+v", tl.Jobs)
				}
				j1, j2 := tl.Jobs[0].Attempts[0], tl.Jobs[0].Attempts[1]
				if string(j1.Output) != "1234" || j2.Output != nil {
					t.Fatalf("Jobs attempts output = %q, %q", j1.Output, j2.Output)
				}
				if j2.HTTPStatus == nil || *j2.HTTPStatus != 200 || j2.Error != "" {
					t.Fatalf("Jobs[0].Attempts[1] status lost: %+v", j2)
				}
				if atts[0].Attempt != &tl.Jobs[0].Attempts[0] || atts[1].Attempt != &tl.Jobs[0].Attempts[1] {
					t.Fatal("Jobs and Entries attempts must share the same backing data")
				}
			},
		},
		{
			name: "exact job and attempt caps are not truncated",
			s: fakeTimelineStore{
				ev: event,
				jobs: []store.Job{
					jobAt(11, 7, "forward.hooks", "default", t0, store.JobStateCompleted),
					jobAt(12, 7, "audit", "audit", t0.Add(time.Minute), store.JobStatePending),
				},
				attempts: map[int64][]store.Attempt{
					11: {
						attAt(1, 11, 1, t0.Add(time.Second), "fail", status(500), []byte("a")),
						attAt(2, 11, 2, t0.Add(2*time.Second), "", status(200), []byte("b")),
					},
				},
			},
			opts: postkeep.TimelineOpts{MaxJobs: 2, MaxAttemptsPerJob: 2, MaxOutputBytes: 1024},
			check: func(t *testing.T, tl postkeep.Timeline) {
				if tl.Truncated {
					t.Fatal("exact caps should not set Truncated")
				}
				if len(tl.Jobs) != 2 || len(tl.Jobs[0].Attempts) != 2 {
					t.Fatalf("jobs = %+v", tl.Jobs)
				}
			},
		},
		{
			name: "nil HTTP status and truncation metadata carry through",
			s: fakeTimelineStore{
				ev:   event,
				jobs: []store.Job{jobAt(11, 7, "forward.hooks", "default", t0, store.JobStateFailed)},
				attempts: map[int64][]store.Attempt{
					11: {func() store.Attempt {
						orig := int64(99)
						a := attAt(1, 11, 1, t0.Add(time.Second), "lease expired", nil, []byte("part"))
						a.OutputTruncated = true
						a.OutputOriginalSize = &orig
						return a
					}()},
				},
			},
			opts: postkeep.TimelineOpts{MaxOutputBytes: 1024},
			check: func(t *testing.T, tl postkeep.Timeline) {
				if tl.Truncated || len(tl.Jobs) != 1 || len(tl.Jobs[0].Attempts) != 1 {
					t.Fatalf("tl = %+v", tl.Jobs)
				}
				a := tl.Jobs[0].Attempts[0]
				if a.HTTPStatus != nil || !a.OutputTruncated || a.OutputOriginalSize == nil || *a.OutputOriginalSize != 99 || string(a.Output) != "part" || a.Error != "lease expired" {
					t.Fatalf("job attempt = %+v", a)
				}
				var entry *store.Attempt
				for _, e := range tl.Entries {
					if e.Kind == postkeep.TimelineKindAttempt {
						entry = e.Attempt
					}
				}
				if entry != &tl.Jobs[0].Attempts[0] {
					t.Fatal("Jobs and Entries must share the attempt")
				}
			},
		},
	}

	ctx := context.Background()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tl, err := postkeep.LoadTimeline(ctx, tt.s, 7, rules, tt.opts)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			tt.check(t, tl)
		})
	}
}

func TestLoadTimelineNilStore(t *testing.T) {
	_, err := postkeep.LoadTimeline(context.Background(), nil, 1, nil, postkeep.TimelineOpts{})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestClientTimelineHTTPRetryAndReplay(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "down")
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(srv.Close)

	f, err := forward.New(forward.Target{
		Name:                 "hooks",
		URL:                  srv.URL,
		AllowPrivateNetworks: true,
	}, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	if err := forward.Register(c, f, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.AddRule(postkeep.Rule{
		Name:        "to hooks",
		Source:      "webhook",
		Endpoint:    "gh",
		Kind:        f.Kind(),
		MaxAttempts: 3,
	}); err != nil {
		t.Fatal(err)
	}

	ev, jobs, err := c.Ingest(ctx, store.NewEvent{
		Source:      "webhook",
		Endpoint:    "gh",
		ContentType: "application/json",
		Headers:     map[string]string{"X-GitHub-Event": "push"},
		Body:        []byte(`{"ok":true}`),
	})
	if err != nil || len(jobs) != 1 {
		t.Fatalf("ingest: jobs %v err %v", jobs, err)
	}
	start(t, c)
	waitState(t, db, jobs[0].ID, store.JobStateCompleted)

	// Done-when: retried HTTP target job shows each attempt and final state.
	tl, err := c.Timeline(ctx, ev.ID, postkeep.TimelineOpts{})
	if err != nil {
		t.Fatal(err)
	}
	assertRetriedHTTPTimeline(t, tl, ev, jobs[0].ID)

	// A replay-created job appears after the original attempts, still linked
	// to the same event. The test server now returns 200 on the first try.
	replayed, err := c.Replay(ctx, ev.ID)
	if err != nil || len(replayed) != 1 || replayed[0].ID == jobs[0].ID {
		t.Fatalf("replay: %+v err %v", replayed, err)
	}
	waitState(t, db, replayed[0].ID, store.JobStateCompleted)

	tl, err = c.Timeline(ctx, ev.ID, postkeep.TimelineOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tl.Jobs) != 2 || tl.Jobs[0].Job.ID != jobs[0].ID || tl.Jobs[1].Job.ID != replayed[0].ID {
		t.Fatalf("jobs after replay = %+v", tl.Jobs)
	}
	if got := kinds(tl); !equalKinds(got, []postkeep.TimelineKind{
		postkeep.TimelineKindArrival,
		postkeep.TimelineKindMatch, postkeep.TimelineKindJob,
		postkeep.TimelineKindAttempt, postkeep.TimelineKindAttempt,
		postkeep.TimelineKindMatch, postkeep.TimelineKindJob,
		postkeep.TimelineKindAttempt,
	}) {
		t.Fatalf("kinds after replay = %v", got)
	}
	if tl.Entries[5].Match == nil || tl.Entries[5].Match.JobID != replayed[0].ID {
		t.Fatalf("replay match = %+v", tl.Entries[5].Match)
	}
	last := tl.Entries[len(tl.Entries)-1]
	if last.Kind != postkeep.TimelineKindAttempt || last.Attempt == nil || last.Attempt.JobID != replayed[0].ID {
		t.Fatalf("last entry = %+v", last)
	}
	if last.Attempt.HTTPStatus == nil || *last.Attempt.HTTPStatus != 200 || last.Attempt.Error != "" {
		t.Fatalf("replay attempt = %+v", last.Attempt)
	}
	if tl.Jobs[1].Job.State != store.JobStateCompleted {
		t.Fatalf("replay job state = %s", tl.Jobs[1].Job.State)
	}
}

func assertRetriedHTTPTimeline(t *testing.T, tl postkeep.Timeline, ev store.Event, jobID int64) {
	t.Helper()
	if tl.Event.ID != ev.ID || string(tl.Event.Body) != string(ev.Body) {
		t.Fatalf("event = %+v", tl.Event)
	}
	if len(tl.Matches) != 1 || tl.Matches[0].Name != "to hooks" {
		t.Fatalf("matches = %+v", tl.Matches)
	}
	want := []postkeep.TimelineKind{
		postkeep.TimelineKindArrival,
		postkeep.TimelineKindMatch,
		postkeep.TimelineKindJob,
		postkeep.TimelineKindAttempt,
		postkeep.TimelineKindAttempt,
	}
	if got := kinds(tl); !equalKinds(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	if j := tl.Entries[2].Job; j == nil || j.ID != jobID || j.State != store.JobStateCompleted {
		t.Fatalf("job final state = %+v", tl.Entries[2].Job)
	}
	a1, a2 := tl.Entries[3].Attempt, tl.Entries[4].Attempt
	if a1 == nil || a1.Number != 1 || a1.Error == "" || a1.HTTPStatus == nil || *a1.HTTPStatus != 500 || string(a1.Output) != "down" {
		t.Fatalf("attempt 1 = %+v", a1)
	}
	if a2 == nil || a2.Number != 2 || a2.Error != "" || a2.HTTPStatus == nil || *a2.HTTPStatus != 200 || string(a2.Output) != "ok" {
		t.Fatalf("attempt 2 = %+v", a2)
	}
}

func TestClientTimelineUnknownEvent(t *testing.T) {
	c := newClient(t, openDB(t), postkeep.Options{})
	_, err := c.Timeline(context.Background(), 424242, postkeep.TimelineOpts{})
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func equalKinds(got, want []postkeep.TimelineKind) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

type recordingTimelineStore struct {
	fakeTimelineStore
	jobLimit int
	attLimit int
}

func (r *recordingTimelineStore) ListJobsByEvent(ctx context.Context, eventID int64, limit int) ([]store.Job, error) {
	r.jobLimit = limit
	return r.fakeTimelineStore.ListJobsByEvent(ctx, eventID, limit)
}

func (r *recordingTimelineStore) ListAttempts(ctx context.Context, jobID int64, limit int) ([]store.Attempt, error) {
	r.attLimit = limit
	return r.fakeTimelineStore.ListAttempts(ctx, jobID, limit)
}

func TestLoadTimelineRequestsLimitPlusOne(t *testing.T) {
	t0 := time.Date(2026, 11, 10, 8, 0, 0, 0, time.UTC)
	ev := evAt(1, t0)
	job := jobAt(11, 1, "k", "default", t0, store.JobStateCompleted)
	tests := []struct {
		name         string
		opts         postkeep.TimelineOpts
		wantJobLimit int
		wantAttLimit int
	}{
		{"defaults", postkeep.TimelineOpts{}, postkeep.DefaultTimelineMaxJobs + 1, postkeep.DefaultTimelineMaxAttemptsPerJob + 1},
		{"custom caps", postkeep.TimelineOpts{MaxJobs: 2, MaxAttemptsPerJob: 4}, 3, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &recordingTimelineStore{fakeTimelineStore: fakeTimelineStore{
				ev: ev, jobs: []store.Job{job}, attempts: map[int64][]store.Attempt{11: {attAt(1, 11, 1, t0, "", nil, nil)}},
			}}
			if _, err := postkeep.LoadTimeline(context.Background(), rec, ev.ID, nil, tt.opts); err != nil {
				t.Fatal(err)
			}
			if rec.jobLimit != tt.wantJobLimit || rec.attLimit != tt.wantAttLimit {
				t.Fatalf("limits = jobs %d attempts %d, want jobs %d attempts %d", rec.jobLimit, rec.attLimit, tt.wantJobLimit, tt.wantAttLimit)
			}
		})
	}
}
