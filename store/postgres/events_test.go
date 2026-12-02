package postgres_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/postgres"
)

// t0 has a nanosecond part on purpose: the driver must truncate it to the
// microseconds timestamptz stores.
var t0 = time.Date(2026, 11, 1, 12, 0, 0, 123456789, time.UTC)

func newEvent(endpoint string, at time.Time) store.NewEvent {
	return store.NewEvent{
		Source: "webhook", Endpoint: endpoint, ContentType: "application/json",
		Body: []byte(`{"ok":true}`), CreatedAt: at,
	}
}

func insert(t *testing.T, db *postgres.DB, e store.NewEvent) store.Event {
	t.Helper()
	got, err := db.InsertEvent(t.Context(), e)
	if err != nil {
		t.Fatalf("InsertEvent: %v", err)
	}
	return got
}

// seedJob inserts a job row for eventID in state directly, because JobStore
// lands in a later slice. It returns the job ID.
func seedJob(t *testing.T, db *postgres.DB, eventID int64, state store.JobState) int64 {
	t.Helper()
	ctx := t.Context()
	if _, err := db.Pool().Exec(ctx, `INSERT INTO postkeep.queues (name, created_at, updated_at)
		VALUES ('q', now(), now()) ON CONFLICT (name) DO NOTHING`); err != nil {
		t.Fatalf("seed queue: %v", err)
	}
	var id int64
	if err := db.Pool().QueryRow(ctx, `INSERT INTO postkeep.jobs
		(queue, kind, args, state, event_id, max_attempts, original_max_attempts, scheduled_at, created_at, updated_at)
		VALUES ('q', 'k', '\x', $1, $2, 1, 1, now(), now(), now()) RETURNING id`, string(state), eventID).Scan(&id); err != nil {
		t.Fatalf("seed job: %v", err)
	}
	return id
}

func seedAttempt(t *testing.T, db *postgres.DB, jobID int64) {
	t.Helper()
	if _, err := db.Pool().Exec(t.Context(), `INSERT INTO postkeep.job_attempts
		(job_id, number, started_at, finished_at) VALUES ($1, 1, now(), now())`, jobID); err != nil {
		t.Fatalf("seed attempt: %v", err)
	}
}

func count(t *testing.T, db *postgres.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Pool().QueryRow(t.Context(), "SELECT count(*) FROM postkeep."+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestInsertEventRoundTrip(t *testing.T) {
	clock := time.Date(2026, 11, 2, 8, 30, 0, 999999999, time.FixedZone("SAST", 2*3600))
	db := openFresh(t, postgres.Options{Now: func() time.Time { return clock }})
	tests := []struct {
		name string
		in   store.NewEvent
		want store.Event // ID is not compared
	}{
		{
			name: "all fields, nanoseconds truncated",
			in: store.NewEvent{
				Source: "webhook", Endpoint: "github", ContentType: "application/json",
				Headers: map[string]string{"X-Hub": "sha256=abc", ":method": "POST", "Ünïcode": "✓"},
				Body:    []byte(`{"a": 1,  "b":[2]}`), DedupeKey: "delivery-1", CreatedAt: t0,
			},
			want: store.Event{
				Source: "webhook", Endpoint: "github", ContentType: "application/json",
				Headers: map[string]string{"X-Hub": "sha256=abc", ":method": "POST", "Ünïcode": "✓"},
				Body:    []byte(`{"a": 1,  "b":[2]}`), DedupeKey: "delivery-1",
				CreatedAt: time.Date(2026, 11, 1, 12, 0, 0, 123456000, time.UTC),
			},
		},
		{
			name: "zero CreatedAt uses the driver clock in UTC",
			in:   store.NewEvent{Source: "webhook", Endpoint: "stripe", Body: []byte("x")},
			want: store.Event{
				Source: "webhook", Endpoint: "stripe", Body: []byte("x"),
				CreatedAt: time.Date(2026, 11, 2, 6, 30, 0, 999999000, time.UTC),
			},
		},
		{
			name: "empty headers and body read back as nil",
			in:   store.NewEvent{Source: "webhook", Endpoint: "empty", Headers: map[string]string{}, CreatedAt: t0},
			want: store.Event{Source: "webhook", Endpoint: "empty", CreatedAt: t0.Truncate(time.Microsecond)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inserted := insert(t, db, tt.in)
			loaded, err := db.GetEvent(t.Context(), inserted.ID)
			if err != nil {
				t.Fatalf("GetEvent: %v", err)
			}
			for label, got := range map[string]store.Event{"InsertEvent": inserted, "GetEvent": loaded} {
				if got.ID == 0 {
					t.Errorf("%s: ID = 0", label)
				}
				got.ID = 0
				if !got.CreatedAt.Equal(tt.want.CreatedAt) || got.CreatedAt.Location() != time.UTC {
					t.Errorf("%s: CreatedAt = %v, want %v in UTC", label, got.CreatedAt, tt.want.CreatedAt)
				}
				if got.Source != tt.want.Source || got.Endpoint != tt.want.Endpoint ||
					got.ContentType != tt.want.ContentType || got.DedupeKey != tt.want.DedupeKey {
					t.Errorf("%s: got %+v, want %+v", label, got, tt.want)
				}
				if !maps.Equal(got.Headers, tt.want.Headers) || (got.Headers == nil) != (tt.want.Headers == nil) {
					t.Errorf("%s: Headers = %#v, want %#v", label, got.Headers, tt.want.Headers)
				}
				if !slices.Equal(got.Body, tt.want.Body) || (got.Body == nil) != (tt.want.Body == nil) {
					t.Errorf("%s: Body = %q, want %q (bytes kept verbatim)", label, got.Body, tt.want.Body)
				}
			}
		})
	}
}

func TestInsertEventCaps(t *testing.T) {
	big := map[string]string{"X-Big": strings.Repeat("h", 100)}
	tests := []struct {
		name    string
		opts    postgres.Options
		in      store.NewEvent
		wantErr error
	}{
		{"body over cap", postgres.Options{MaxBodyBytes: 4}, store.NewEvent{Endpoint: "e", Body: []byte("12345")}, store.ErrBodyTooLarge},
		{"body at cap", postgres.Options{MaxBodyBytes: 5}, store.NewEvent{Endpoint: "e", Body: []byte("12345")}, nil},
		{"body cap disabled", postgres.Options{MaxBodyBytes: -1}, store.NewEvent{Endpoint: "e", Body: make([]byte, postgres.DefaultMaxBodyBytes+1)}, nil},
		{"default body cap", postgres.Options{}, store.NewEvent{Endpoint: "e", Body: make([]byte, postgres.DefaultMaxBodyBytes+1)}, store.ErrBodyTooLarge},
		{"headers over cap", postgres.Options{MaxHeaderBytes: 64}, store.NewEvent{Endpoint: "e", Headers: big}, store.ErrHeadersTooLarge},
		{"headers cap disabled", postgres.Options{MaxHeaderBytes: -1}, store.NewEvent{Endpoint: "e", Headers: big}, nil},
	}
	db := openFresh(t, postgres.Options{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			capped, err := postgres.OpenDB(t.Context(), "", postgres.Options{
				Pool: db.Pool(), MaxBodyBytes: tt.opts.MaxBodyBytes, MaxHeaderBytes: tt.opts.MaxHeaderBytes,
			})
			if err != nil {
				t.Fatalf("OpenDB: %v", err)
			}
			before := count(t, db, "events")
			_, err = capped.InsertEvent(t.Context(), tt.in)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("InsertEvent: %v", err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("InsertEvent error = %v, want %v", err, tt.wantErr)
			}
			if after := count(t, db, "events"); after != before {
				t.Fatalf("rejected insert wrote a row (%d -> %d)", before, after)
			}
		})
	}
}

func TestGetEventMissing(t *testing.T) {
	db := openFresh(t, postgres.Options{})
	if _, err := db.GetEvent(t.Context(), 42); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetEvent(42) error = %v, want ErrNotFound", err)
	}
}

func ids(es []store.Event) []int64 {
	out := make([]int64, len(es))
	for i, e := range es {
		out[i] = e.ID
	}
	return out
}

func TestListEventsKeyset(t *testing.T) {
	db := openFresh(t, postgres.Options{})
	// Two events share a timestamp so the ID tie-break is exercised, and the
	// cursor is taken from listed events (sub-microsecond input discarded).
	a := insert(t, db, newEvent("e", t0))
	b := insert(t, db, newEvent("e", t0.Add(time.Second)))
	c := insert(t, db, newEvent("e", t0.Add(time.Second)))
	d := insert(t, db, newEvent("e", t0.Add(2*time.Second)))
	e := insert(t, db, newEvent("e", t0.Add(3*time.Second)))

	var pages [][]int64
	opts := store.ListEventsOpts{Limit: 2}
	for {
		page, err := db.ListEvents(t.Context(), opts)
		if err != nil {
			t.Fatalf("ListEvents: %v", err)
		}
		for _, ev := range page {
			if ev.Body != nil {
				t.Fatalf("listed event %d has a body", ev.ID)
			}
		}
		if len(page) == 0 {
			break
		}
		pages = append(pages, ids(page))
		last := page[len(page)-1]
		opts.Before = &store.EventCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	want := [][]int64{{e.ID, d.ID}, {c.ID, b.ID}, {a.ID}}
	if !slices.EqualFunc(pages, want, slices.Equal) {
		t.Fatalf("pages = %v, want %v", pages, want)
	}
}

func TestListEventsLimit(t *testing.T) {
	db := openFresh(t, postgres.Options{})
	for i := range 55 {
		insert(t, db, newEvent("e", t0.Add(time.Duration(i)*time.Second)))
	}
	tests := []struct {
		limit, want int
	}{{0, 50}, {-1, 50}, {3, 3}, {5000, 55}}
	for _, tt := range tests {
		got, err := db.ListEvents(t.Context(), store.ListEventsOpts{Limit: tt.limit})
		if err != nil {
			t.Fatalf("ListEvents(limit %d): %v", tt.limit, err)
		}
		if len(got) != tt.want {
			t.Errorf("ListEvents(limit %d) returned %d, want %d", tt.limit, len(got), tt.want)
		}
	}
}

func TestListAndCountEventFilters(t *testing.T) {
	db := openFresh(t, postgres.Options{})
	githubOld := insert(t, db, newEvent("github", t0))
	stripe := insert(t, db, newEvent("stripe", t0.Add(time.Hour)))
	githubFailed := insert(t, db, newEvent("github", t0.Add(2*time.Hour)))
	shop := insert(t, db, newEvent("shop", t0.Add(3*time.Hour)))
	seedJob(t, db, stripe.ID, store.JobStateCompleted)
	seedJob(t, db, githubFailed.ID, store.JobStateFailed)
	seedJob(t, db, shop.ID, store.JobStateFailed)
	seedJob(t, db, shop.ID, store.JobStateCompleted)

	at := githubFailed.CreatedAt // whole microseconds, as stored
	tests := []struct {
		name string
		opts store.ListEventsOpts
		want []int64
	}{
		{"no filter", store.ListEventsOpts{}, []int64{shop.ID, githubFailed.ID, stripe.ID, githubOld.ID}},
		{"input", store.ListEventsOpts{Input: "github"}, []int64{githubFailed.ID, githubOld.ID}},
		{"unknown input", store.ListEventsOpts{Input: "nope"}, []int64{}},
		{"received after is inclusive", store.ListEventsOpts{ReceivedAfter: at}, []int64{shop.ID, githubFailed.ID}},
		{"received after a nanosecond later", store.ListEventsOpts{ReceivedAfter: at.Add(time.Nanosecond)}, []int64{shop.ID}},
		{"received before is exclusive", store.ListEventsOpts{ReceivedBefore: at}, []int64{stripe.ID, githubOld.ID}},
		{"received before a nanosecond later", store.ListEventsOpts{ReceivedBefore: at.Add(time.Nanosecond)}, []int64{githubFailed.ID, stripe.ID, githubOld.ID}},
		{"has failed jobs", store.ListEventsOpts{HasFailedJobs: true}, []int64{shop.ID, githubFailed.ID}},
		{"combined", store.ListEventsOpts{Input: "github", HasFailedJobs: true, ReceivedBefore: shop.CreatedAt}, []int64{githubFailed.ID}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := db.ListEvents(t.Context(), tt.opts)
			if err != nil {
				t.Fatalf("ListEvents: %v", err)
			}
			if !slices.Equal(ids(got), tt.want) {
				t.Errorf("ListEvents = %v, want %v", ids(got), tt.want)
			}
			// Count ignores Limit and Before, so pass both to prove it.
			copts := tt.opts
			copts.Limit = 1
			copts.Before = &store.EventCursor{CreatedAt: t0, ID: 1}
			n, err := db.CountEventsMatching(t.Context(), copts)
			if err != nil {
				t.Fatalf("CountEventsMatching: %v", err)
			}
			if n != int64(len(tt.want)) {
				t.Errorf("CountEventsMatching = %d, want %d", n, len(tt.want))
			}
		})
	}
}

func TestCountEvents(t *testing.T) {
	db := openFresh(t, postgres.Options{})
	for i := range 3 {
		insert(t, db, newEvent("e", t0.Add(time.Duration(i)*time.Hour)))
	}
	tests := []struct {
		name  string
		since time.Time
		want  int64
	}{
		{"zero counts all", time.Time{}, 3},
		{"since is inclusive", t0.Add(time.Hour).Truncate(time.Microsecond), 2},
		{"since after last", t0.Add(3 * time.Hour), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, err := db.CountEvents(t.Context(), tt.since)
			if err != nil {
				t.Fatalf("CountEvents: %v", err)
			}
			if n != tt.want {
				t.Fatalf("CountEvents = %d, want %d", n, tt.want)
			}
		})
	}
}

func TestListEventEndpoints(t *testing.T) {
	db := openFresh(t, postgres.Options{})
	got, err := db.ListEventEndpoints(t.Context())
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty store: ListEventEndpoints = %#v, %v; want empty non-nil slice", got, err)
	}
	for _, ep := range []string{"stripe", "", "github", "stripe", "a-first"} {
		insert(t, db, newEvent(ep, t0))
	}
	got, err = db.ListEventEndpoints(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a-first", "github", "stripe"}; !slices.Equal(got, want) {
		t.Fatalf("ListEventEndpoints = %v, want %v", got, want)
	}
}

func TestPurgeOlderThan(t *testing.T) {
	db := openFresh(t, postgres.Options{})
	cutoff := t0.Add(24 * time.Hour)
	old := func() store.Event { return insert(t, db, newEvent("e", t0)) }

	bare := old()
	completed := old()
	completedJob := seedJob(t, db, completed.ID, store.JobStateCompleted)
	seedAttempt(t, db, completedJob)
	failed := old()
	seedJob(t, db, failed.ID, store.JobStateFailed)
	cancelled := old()
	seedJob(t, db, cancelled.ID, store.JobStateCancelled)
	pending := old()
	seedJob(t, db, pending.ID, store.JobStatePending)
	running := old()
	seedJob(t, db, running.ID, store.JobStateRunning)
	mixed := old() // one finished and one live job: kept whole
	seedJob(t, db, mixed.ID, store.JobStateCompleted)
	seedJob(t, db, mixed.ID, store.JobStatePending)
	atCutoff := insert(t, db, newEvent("e", cutoff.Truncate(time.Microsecond)))
	recent := insert(t, db, newEvent("e", cutoff.Add(time.Hour)))

	n, err := db.PurgeOlderThan(t.Context(), cutoff.Truncate(time.Microsecond))
	if err != nil {
		t.Fatalf("PurgeOlderThan: %v", err)
	}
	if n != 4 {
		t.Fatalf("PurgeOlderThan removed %d, want 4", n)
	}
	for _, gone := range []store.Event{bare, completed, failed, cancelled} {
		if _, err := db.GetEvent(t.Context(), gone.ID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("event %d still present (err %v)", gone.ID, err)
		}
	}
	for _, kept := range []store.Event{pending, running, mixed, atCutoff, recent} {
		if _, err := db.GetEvent(t.Context(), kept.ID); err != nil {
			t.Errorf("event %d purged: %v", kept.ID, err)
		}
	}
	if got := count(t, db, "jobs"); got != 4 {
		t.Errorf("jobs left = %d, want 4 (pending, running, mixed x2)", got)
	}
	if got := count(t, db, "job_attempts"); got != 0 {
		t.Errorf("attempts left = %d, want 0 (cascaded with their job)", got)
	}
}

func TestPurgeOlderThanBatches(t *testing.T) {
	defer postgres.SetPurgeBatchSize(2)()
	var batches []int64
	defer postgres.SetAfterPurgeBatch(func(n int64) { batches = append(batches, n) })()

	db := openFresh(t, postgres.Options{})
	for i := range 5 {
		insert(t, db, newEvent("e", t0.Add(time.Duration(i)*time.Second)))
	}
	n, err := db.PurgeOlderThan(t.Context(), t0.Add(time.Hour))
	if err != nil {
		t.Fatalf("PurgeOlderThan: %v", err)
	}
	if n != 5 || !slices.Equal(batches, []int64{2, 2, 1}) {
		t.Fatalf("PurgeOlderThan = %d in batches %v, want 5 in [2 2 1]", n, batches)
	}
}

func TestPurgeOlderThanCancelled(t *testing.T) {
	db := openFresh(t, postgres.Options{})
	insert(t, db, newEvent("e", t0))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := db.PurgeOlderThan(ctx, t0.Add(time.Hour)); err == nil {
		t.Fatal("PurgeOlderThan with a cancelled context succeeded")
	}
	if got := count(t, db, "events"); got != 1 {
		t.Fatalf("events = %d after cancelled purge, want 1", got)
	}
}
