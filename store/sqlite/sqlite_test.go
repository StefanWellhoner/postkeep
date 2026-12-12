package sqlite_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

// clock is a settable test clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func openTest(t *testing.T, opts sqlite.Options) (*sqlite.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "postkeep.db")
	db, err := sqlite.OpenDB(context.Background(), path, opts)
	if err != nil {
		t.Fatalf("OpenDB: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return db, path
}

func newTestDB(t *testing.T) (*sqlite.DB, *clock) {
	t.Helper()
	c := newClock()
	db, _ := openTest(t, sqlite.Options{Now: c.Now})
	return db, c
}

// result carries a (value, error) pair so tests can write must(f()).get(t).
type result[T any] struct {
	v   T
	err error
}

func must[T any](v T, err error) result[T] { return result[T]{v, err} }

func (r result[T]) get(t *testing.T) T {
	t.Helper()
	if r.err != nil {
		t.Fatal(r.err)
	}
	return r.v
}

func TestOpenMigratesAndSetsPragmas(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pk.db")

	s, err := sqlite.Open(ctx, path, sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	db := s.(*sqlite.DB)
	if _, err := db.EnsureQueue(ctx, "default"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen: migrations are idempotent and data survives.
	db2, err := sqlite.OpenDB(ctx, path, sqlite.Options{})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db2.Close()
	qs := must(db2.ListQueues(ctx, store.ListQueuesOpts{})).get(t)
	if len(qs) != 1 || qs[0].Name != "default" {
		t.Fatalf("queues after reopen = %+v", qs)
	}

	raw := db2.RawForTest()
	var versions []int64
	rows, err := raw.QueryContext(ctx, "SELECT version FROM schema_migrations ORDER BY version")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		versions = append(versions, v)
	}
	rows.Close()
	if !slices.Equal(versions, []int64{1, 2, 3, 4, 5, 6, 7}) {
		t.Fatalf("schema versions = %v", versions)
	}
	for _, tbl := range []string{"events", "jobs", "job_attempts", "queues"} {
		var n int
		if err := raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?", tbl).Scan(&n); err != nil || n != 1 {
			t.Errorf("table %s missing (n=%d err=%v)", tbl, n, err)
		}
	}

	pragmas := []struct {
		name string
		want string
	}{
		{"journal_mode", "wal"},
		{"foreign_keys", "1"},
		{"auto_vacuum", "2"}, // INCREMENTAL
		{"busy_timeout", "5000"},
	}
	for _, p := range pragmas {
		var got string
		if err := raw.QueryRowContext(ctx, "PRAGMA "+p.name).Scan(&got); err != nil {
			t.Fatalf("PRAGMA %s: %v", p.name, err)
		}
		if got != p.want {
			t.Errorf("PRAGMA %s = %q, want %q", p.name, got, p.want)
		}
	}
}

func TestOpenRejectsMemory(t *testing.T) {
	for _, p := range []string{"", ":memory:", "file::memory:?cache=shared"} {
		if _, err := sqlite.Open(context.Background(), p, sqlite.Options{}); err == nil {
			t.Errorf("Open(%q) succeeded", p)
		}
	}
}

func TestEventsCRUD(t *testing.T) {
	ctx := context.Background()
	db, c := newTestDB(t)

	var ids []int64
	for i := range 5 {
		e := must(db.InsertEvent(ctx, store.NewEvent{
			Source:      "webhook",
			Endpoint:    "github",
			ContentType: "application/json",
			Headers:     map[string]string{"X-Seq": fmt.Sprint(i)},
			Body:        []byte(fmt.Sprintf(`{"n":%d}`, i)),
			DedupeKey:   fmt.Sprintf("d-%d", i),
		})).get(t)
		ids = append(ids, e.ID)
		if i%2 == 0 {
			c.Advance(time.Millisecond) // mix equal and distinct timestamps
		}
	}

	got := must(db.GetEvent(ctx, ids[2])).get(t)
	if got.Headers["X-Seq"] != "2" || !bytes.Equal(got.Body, []byte(`{"n":2}`)) || got.DedupeKey != "d-2" {
		t.Fatalf("GetEvent = %+v", got)
	}
	if _, err := db.GetEvent(ctx, 9999); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing event err = %v", err)
	}

	// Page through newest-first, 2 at a time.
	var seen []int64
	var cur *store.EventCursor
	for {
		page := must(db.ListEvents(ctx, store.ListEventsOpts{Before: cur, Limit: 2})).get(t)
		if len(page) == 0 {
			break
		}
		for _, e := range page {
			seen = append(seen, e.ID)
		}
		last := page[len(page)-1]
		cur = &store.EventCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	want := slices.Clone(ids)
	slices.Reverse(want)
	if !slices.Equal(seen, want) {
		t.Fatalf("paged ids = %v, want %v", seen, want)
	}

	// Explicit CreatedAt and empty headers/body round-trip.
	at := time.Date(2020, 1, 1, 0, 0, 0, 123, time.UTC)
	old := must(db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "x", CreatedAt: at})).get(t)
	if !old.CreatedAt.Equal(at) || old.Headers != nil || old.Body != nil {
		t.Fatalf("old event = %+v", old)
	}
}

func TestBodyTooLarge(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		max     int64
		size    int
		wantErr bool
	}{
		{"default cap ok", 0, sqlite.DefaultMaxBodyBytes, false},
		{"default cap exceeded", 0, sqlite.DefaultMaxBodyBytes + 1, true},
		{"custom cap exceeded", 10, 11, true},
		{"custom cap ok", 10, 10, false},
		{"cap disabled", -1, sqlite.DefaultMaxBodyBytes + 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, _ := openTest(t, sqlite.Options{MaxBodyBytes: tt.max})
			_, err := db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e", Body: make([]byte, tt.size)})
			if tt.wantErr != errors.Is(err, store.ErrBodyTooLarge) {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && err != nil {
				t.Fatal(err)
			}
		})
	}
}

func headersOfEncodedSize(t *testing.T, n int) map[string]string {
	t.Helper()
	if n == 2 {
		got, err := sqlite.EncodeHeadersForTest(map[string]string{})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 {
			t.Fatalf("empty headers encoded to %q", got)
		}
		return map[string]string{}
	}
	const overhead = 8 // {"H":""}
	if n < overhead {
		t.Fatalf("encoded size %d is below the minimum non-empty encoding (%d)", n, overhead)
	}
	h := map[string]string{"H": strings.Repeat("a", n-overhead)}
	got, err := sqlite.EncodeHeadersForTest(h)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != n {
		t.Fatalf("encoded len = %d, want %d (%s)", len(got), n, got)
	}
	return h
}

func TestHeadersTooLarge(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		max     int64
		size    int
		wantErr bool
	}{
		{"default cap ok", 0, sqlite.DefaultMaxHeaderBytes, false},
		{"default cap exceeded", 0, sqlite.DefaultMaxHeaderBytes + 1, true},
		{"custom cap ok", 32, 32, false},
		{"custom cap exceeded", 32, 33, true},
		{"cap disabled", -1, sqlite.DefaultMaxHeaderBytes + 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, _ := openTest(t, sqlite.Options{MaxHeaderBytes: tt.max})
			_, err := db.InsertEvent(ctx, store.NewEvent{
				Source: "webhook", Endpoint: "e", Headers: headersOfEncodedSize(t, tt.size),
			})
			if tt.wantErr != errors.Is(err, store.ErrHeadersTooLarge) {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && err != nil {
				t.Fatal(err)
			}
			n, err := db.CountEvents(ctx, time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantErr && n != 0 {
				t.Fatalf("wrote %d events, want 0", n)
			}
			if !tt.wantErr && n != 1 {
				t.Fatalf("wrote %d events, want 1", n)
			}
		})
	}

	t.Run("pseudo-headers count toward the cap", func(t *testing.T) {
		// {"H":"x",":method":"POST",":path":"/in/e"} is measured as stored.
		h := map[string]string{":method": "POST", ":path": "/in/e", "H": "x"}
		enc, err := sqlite.EncodeHeadersForTest(h)
		if err != nil {
			t.Fatal(err)
		}
		db, _ := openTest(t, sqlite.Options{MaxHeaderBytes: int64(len(enc))})
		if _, err := db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e", Headers: h}); err != nil {
			t.Fatalf("exact cap: %v", err)
		}
		db2, _ := openTest(t, sqlite.Options{MaxHeaderBytes: int64(len(enc))})
		h2 := map[string]string{":method": "POST", ":path": "/in/e", "H": "xy"}
		_, err = db2.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e", Headers: h2})
		if !errors.Is(err, store.ErrHeadersTooLarge) {
			t.Fatalf("cap+1 err = %v", err)
		}
	})

	t.Run("rejected insert does not roll back earlier rows", func(t *testing.T) {
		db, _ := openTest(t, sqlite.Options{MaxHeaderBytes: 32})
		ok := must(db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e", Headers: headersOfEncodedSize(t, 32)})).get(t)
		_, err := db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e", Headers: headersOfEncodedSize(t, 33)})
		if !errors.Is(err, store.ErrHeadersTooLarge) {
			t.Fatalf("err = %v", err)
		}
		got := must(db.GetEvent(ctx, ok.ID)).get(t)
		if got.ID != ok.ID {
			t.Fatalf("prior event lost: %+v", got)
		}
		n := must(db.CountEvents(ctx, time.Time{})).get(t)
		if n != 1 {
			t.Fatalf("count = %d, want 1", n)
		}
	})
}

func TestQueuesCRUD(t *testing.T) {
	ctx := context.Background()
	db, _ := newTestDB(t)

	a := must(db.EnsureQueue(ctx, "alpha")).get(t)
	again := must(db.EnsureQueue(ctx, "alpha")).get(t)
	if a.ID != again.ID || a.Paused {
		t.Fatalf("EnsureQueue not idempotent: %+v vs %+v", a, again)
	}
	for _, n := range []string{"charlie", "bravo", "delta"} {
		must(db.EnsureQueue(ctx, n)).get(t)
	}
	if _, err := db.EnsureQueue(ctx, ""); err == nil {
		t.Fatal("empty queue name accepted")
	}

	got := must(db.GetQueue(ctx, a.ID)).get(t)
	if got.Name != "alpha" {
		t.Fatalf("GetQueue = %+v", got)
	}
	if _, err := db.GetQueue(ctx, 999); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing queue err = %v", err)
	}

	p1 := must(db.ListQueues(ctx, store.ListQueuesOpts{Limit: 2})).get(t)
	last := p1[len(p1)-1]
	p2 := must(db.ListQueues(ctx, store.ListQueuesOpts{After: &store.QueueCursor{Name: last.Name, ID: last.ID}, Limit: 10})).get(t)
	var names []string
	for _, q := range append(p1, p2...) {
		names = append(names, q.Name)
	}
	if !slices.Equal(names, []string{"alpha", "bravo", "charlie", "delta"}) {
		t.Fatalf("queue order = %v", names)
	}

	if q := must(db.PauseQueue(ctx, "alpha")).get(t); !q.Paused {
		t.Fatal("PauseQueue did not pause")
	}
	if q := must(db.ResumeQueue(ctx, "alpha")).get(t); q.Paused {
		t.Fatal("ResumeQueue did not resume")
	}
	if _, err := db.PauseQueue(ctx, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("pause unknown queue err = %v", err)
	}
}

func TestJobLifecycle(t *testing.T) {
	ctx := context.Background()
	db, c := newTestDB(t)

	ev := must(db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e", Body: []byte("x")})).get(t)
	j := must(db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "deliver", Args: []byte(`{}`), EventID: &ev.ID, MaxAttempts: 3})).get(t)
	if j.State != store.JobStatePending || j.Attempt != 0 || j.EventID == nil || *j.EventID != ev.ID {
		t.Fatalf("enqueued = %+v", j)
	}
	if _, err := db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", EventID: ptr(int64(424242))}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("enqueue with missing event err = %v", err)
	}

	// Attempt 1 fails with retry in 1 minute.
	claimed := must(db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "w1", Lease: time.Minute})).get(t)
	if len(claimed) != 1 || claimed[0].ID != j.ID || claimed[0].State != store.JobStateRunning ||
		claimed[0].Attempt != 1 || claimed[0].LeaseOwner != "w1" || claimed[0].LeaseExpiresAt == nil {
		t.Fatalf("claimed = %+v", claimed)
	}

	// Lease extension: only by the owner.
	c.Advance(10 * time.Second)
	ext := must(db.ExtendLease(ctx, store.ExtendLeaseOpts{JobID: j.ID, WorkerID: "w1", Lease: time.Minute})).get(t)
	if !ext.LeaseExpiresAt.Equal(c.Now().Add(time.Minute)) {
		t.Fatalf("extended lease = %v", ext.LeaseExpiresAt)
	}
	if _, err := db.ExtendLease(ctx, store.ExtendLeaseOpts{JobID: j.ID, WorkerID: "w2", Lease: time.Minute}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("foreign extend err = %v", err)
	}
	if _, err := db.ExtendLease(ctx, store.ExtendLeaseOpts{JobID: 999, WorkerID: "w1", Lease: time.Minute}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing extend err = %v", err)
	}

	retryAt := c.Now().Add(time.Minute)
	f := must(db.FailJob(ctx, store.FailOpts{JobID: j.ID, WorkerID: "w1", Attempt: 1, Error: "boom", RetryAt: &retryAt})).get(t)
	if f.State != store.JobStatePending || !f.ScheduledAt.Equal(retryAt) || f.LastError != "boom" || f.LeaseExpiresAt != nil {
		t.Fatalf("after retryable fail = %+v", f)
	}
	if got := must(db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "w1", Lease: time.Minute})).get(t); len(got) != 0 {
		t.Fatalf("claimed before RetryAt: %+v", got)
	}
	c.Advance(time.Minute)

	// Attempt 2 completes.
	claimed = must(db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "w2", Lease: time.Minute})).get(t)
	if len(claimed) != 1 || claimed[0].Attempt != 2 {
		t.Fatalf("second claim = %+v", claimed)
	}
	done := must(db.CompleteJob(ctx, store.CompleteOpts{JobID: j.ID, WorkerID: "w2", Attempt: 2, Output: []byte("ok")})).get(t)
	if done.State != store.JobStateCompleted || done.LeaseOwner != "" {
		t.Fatalf("completed = %+v", done)
	}
	if _, err := db.CompleteJob(ctx, store.CompleteOpts{JobID: j.ID}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("double complete err = %v", err)
	}
	if _, err := db.CancelJob(ctx, j.ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("cancel completed err = %v", err)
	}

	atts := must(db.ListAttempts(ctx, j.ID, 0)).get(t)
	if len(atts) != 2 || atts[0].Number != 1 || atts[0].Error != "boom" ||
		atts[1].Number != 2 || string(atts[1].Output) != "ok" || atts[1].Error != "" {
		t.Fatalf("attempts = %+v", atts)
	}
	byEvent := must(db.ListJobsByEvent(ctx, ev.ID, 0)).get(t)
	if len(byEvent) != 1 || byEvent[0].ID != j.ID {
		t.Fatalf("jobs by event = %+v", byEvent)
	}
	if got := must(db.GetJob(ctx, j.ID)).get(t); got.State != store.JobStateCompleted {
		t.Fatalf("GetJob = %+v", got)
	}
	if _, err := db.GetJob(ctx, 999); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing job err = %v", err)
	}
}

func TestFailTerminalAndCancel(t *testing.T) {
	ctx := context.Background()
	db, c := newTestDB(t)
	retryAt := c.Now().Add(time.Hour)

	tests := []struct {
		name string
		opts store.FailOpts
	}{
		{"no retry", store.FailOpts{Error: "fatal"}},
		{"max attempt overrides retry", store.FailOpts{Error: "fatal", RetryAt: &retryAt, MaxAttempt: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			j := must(db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k"})).get(t)
			must(db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "w", Lease: time.Minute})).get(t)
			tt.opts.JobID = j.ID
			tt.opts.WorkerID = "w"
			tt.opts.Attempt = 1
			f := must(db.FailJob(ctx, tt.opts)).get(t)
			if f.State != store.JobStateFailed || f.LastError != "fatal" {
				t.Fatalf("failed job = %+v", f)
			}
		})
	}

	pending := must(db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k"})).get(t)
	if got := must(db.CancelJob(ctx, pending.ID)).get(t); got.State != store.JobStateCancelled {
		t.Fatalf("cancel pending = %+v", got)
	}
	running := must(db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k"})).get(t)
	must(db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "w", Lease: time.Minute})).get(t)
	if got := must(db.CancelJob(ctx, running.ID)).get(t); got.State != store.JobStateCancelled || got.LeaseExpiresAt != nil {
		t.Fatalf("cancel running = %+v", got)
	}
	if _, err := db.CancelJob(ctx, 999); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("cancel missing err = %v", err)
	}
	if _, err := db.FailJob(ctx, store.FailOpts{JobID: pending.ID, Error: "x"}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("fail cancelled err = %v", err)
	}
}

func TestListJobsFiltersAndCursor(t *testing.T) {
	ctx := context.Background()
	db, c := newTestDB(t)
	for i := range 6 {
		q := "a"
		if i%2 == 1 {
			q = "b"
		}
		must(db.EnqueueJob(ctx, store.NewJob{Queue: q, Kind: "k"})).get(t)
		c.Advance(time.Second)
	}
	must(db.ClaimJobs(ctx, store.ClaimOpts{Queue: "a", WorkerID: "w", Lease: time.Minute})).get(t)

	tests := []struct {
		name  string
		queue string
		state store.JobState
		want  int
	}{
		{"all", "", "", 6},
		{"queue a", "a", "", 3},
		{"pending", "", store.JobStatePending, 5},
		{"queue a running", "a", store.JobStateRunning, 1},
		{"queue b running", "b", store.JobStateRunning, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var all []store.Job
			var cur *store.JobCursor
			for {
				page := must(db.ListJobs(ctx, store.ListJobsOpts{Queue: tt.queue, State: tt.state, Before: cur, Limit: 2})).get(t)
				if len(page) == 0 {
					break
				}
				all = append(all, page...)
				last := page[len(page)-1]
				cur = &store.JobCursor{CreatedAt: last.CreatedAt, ID: last.ID}
			}
			if len(all) != tt.want {
				t.Fatalf("got %d jobs, want %d", len(all), tt.want)
			}
			for i := 1; i < len(all); i++ {
				if all[i].ID >= all[i-1].ID {
					t.Fatalf("not newest-first: %d then %d", all[i-1].ID, all[i].ID)
				}
			}
		})
	}
}

func TestPauseBlocksClaim(t *testing.T) {
	ctx := context.Background()
	db, _ := newTestDB(t)
	j := must(db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k"})).get(t)
	must(db.PauseQueue(ctx, "q")).get(t)

	got, err := db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "w", Lease: time.Minute})
	if !errors.Is(err, store.ErrQueuePaused) || got != nil {
		t.Fatalf("claim on paused queue = %v, %v", got, err)
	}
	if s := must(db.GetJob(ctx, j.ID)).get(t); s.State != store.JobStatePending {
		t.Fatalf("job state changed while paused: %s", s.State)
	}

	must(db.ResumeQueue(ctx, "q")).get(t)
	got = must(db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "w", Lease: time.Minute})).get(t)
	if len(got) != 1 || got[0].ID != j.ID {
		t.Fatalf("claim after resume = %+v", got)
	}

	// Unknown queue: nothing claimable, not an error.
	if got := must(db.ClaimJobs(ctx, store.ClaimOpts{Queue: "nope", WorkerID: "w", Lease: time.Minute})).get(t); len(got) != 0 {
		t.Fatalf("claim unknown queue = %+v", got)
	}
}

func TestClaimRaceNoDoubleClaim(t *testing.T) {
	ctx := context.Background()
	db, _ := openTest(t, sqlite.Options{})
	const jobs = 200
	for range jobs {
		must(db.EnqueueJob(ctx, store.NewJob{Queue: "race", Kind: "k"})).get(t)
	}

	const workers = 16
	var (
		mu       sync.Mutex
		owner    = map[int64]string{}
		dupes    atomic.Int64
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("w%d", w)
			for {
				got, err := db.ClaimJobs(ctx, store.ClaimOpts{Queue: "race", WorkerID: id, Lease: time.Minute, Limit: 1 + w%3})
				if err != nil {
					errOnce.Do(func() { firstErr = err })
					return
				}
				if len(got) == 0 {
					return
				}
				mu.Lock()
				for _, j := range got {
					if _, ok := owner[j.ID]; ok {
						dupes.Add(1)
					}
					owner[j.ID] = id
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		t.Fatal(firstErr)
	}
	if dupes.Load() != 0 {
		t.Fatalf("%d jobs claimed twice", dupes.Load())
	}
	if len(owner) != jobs {
		t.Fatalf("claimed %d jobs, want %d", len(owner), jobs)
	}
	for id, w := range owner {
		j := must(db.GetJob(ctx, id)).get(t)
		if j.State != store.JobStateRunning || j.LeaseOwner != w || j.Attempt != 1 {
			t.Fatalf("job %d = %+v, want running by %s attempt 1", id, j, w)
		}
	}
}

// TestClaimNeverExceedsLimit is the SQLite twin of the Postgres over-claim
// regression test (PK-106): racing claimers that each ask for a few jobs must
// get at most that many, with no job handed to two of them. SQLite evaluates
// the claim's uncorrelated IN subquery once, before the UPDATE changes any
// row, and runs writers one at a time, so this is expected to hold.
func TestClaimNeverExceedsLimit(t *testing.T) {
	ctx := context.Background()
	const (
		claimers = 6
		rounds   = 8
	)
	for _, limit := range []int{1, 2} {
		t.Run(fmt.Sprintf("limit %d", limit), func(t *testing.T) {
			db, _ := openTest(t, sqlite.Options{})
			for round := range rounds {
				// A fresh queue per round, so earlier rounds' running jobs do not matter.
				queue := fmt.Sprintf("cap-%d", round)
				for range claimers * limit {
					must(db.EnqueueJob(ctx, store.NewJob{Queue: queue, Kind: "k", MaxAttempts: 1})).get(t)
				}
				var (
					mu    sync.Mutex
					owner = map[int64]int{}
					wg    sync.WaitGroup
					start = make(chan struct{})
				)
				for c := range claimers {
					wg.Go(func() {
						<-start
						got, err := db.ClaimJobs(ctx, store.ClaimOpts{Queue: queue, WorkerID: fmt.Sprintf("w%d", c), Lease: time.Minute, Limit: limit})
						if err != nil {
							t.Errorf("round %d: claimer %d: %v", round, c, err)
							return
						}
						if len(got) > limit {
							t.Errorf("round %d: claimer %d got %d jobs, limit is %d", round, c, len(got), limit)
						}
						mu.Lock()
						defer mu.Unlock()
						for _, j := range got {
							if prev, dup := owner[j.ID]; dup {
								t.Errorf("round %d: job %d claimed by claimers %d and %d", round, j.ID, prev, c)
							}
							owner[j.ID] = c
						}
					})
				}
				close(start)
				wg.Wait()
				if t.Failed() {
					return
				}
			}
		})
	}
}

func TestRescueExpired(t *testing.T) {
	ctx := context.Background()
	db, c := newTestDB(t)
	j := must(db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", MaxAttempts: 5})).get(t)
	must(db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "dead", Lease: 30 * time.Second})).get(t)

	if n := must(db.RescueExpired(ctx, c.Now())).get(t); n != 0 {
		t.Fatalf("rescued %d before expiry", n)
	}
	c.Advance(31 * time.Second)
	if n := must(db.RescueExpired(ctx, c.Now())).get(t); n != 1 {
		t.Fatalf("rescued %d, want 1", n)
	}
	got := must(db.GetJob(ctx, j.ID)).get(t)
	if got.State != store.JobStatePending || got.LeaseOwner != "" || got.LastError != "lease expired" {
		t.Fatalf("rescued job = %+v", got)
	}
	atts := must(db.ListAttempts(ctx, j.ID, 0)).get(t)
	if len(atts) != 1 || atts[0].Error != "lease expired" || atts[0].HTTPStatus != nil || atts[0].OutputTruncated || atts[0].OutputOriginalSize != nil {
		t.Fatalf("attempts = %+v, want one lease-expired attempt with no HTTP metadata", atts)
	}
	re := must(db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "alive", Lease: time.Minute})).get(t)
	if len(re) != 1 || re[0].Attempt != 2 {
		t.Fatalf("reclaim = %+v", re)
	}
	// The dead worker can no longer act on its old lease.
	if _, err := db.ExtendLease(ctx, store.ExtendLeaseOpts{JobID: j.ID, WorkerID: "dead", Lease: time.Minute}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale extend err = %v", err)
	}
}

func TestPurgeOlderThan(t *testing.T) {
	ctx := context.Background()
	db, c := newTestDB(t)

	oldDone := must(db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e"})).get(t)
	oldLive := must(db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e"})).get(t)
	doneJob := must(db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", EventID: &oldDone.ID})).get(t)
	must(db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "w", Lease: time.Minute})).get(t)
	must(db.CompleteJob(ctx, store.CompleteOpts{JobID: doneJob.ID, WorkerID: "w", Attempt: 1, AttemptMeta: store.AttemptMeta{Output: []byte(`ok`), HTTPStatus: ptr(200)}})).get(t)
	liveJob := must(db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", EventID: &oldLive.ID})).get(t)

	c.Advance(time.Hour)
	fresh := must(db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e"})).get(t)

	n := must(db.PurgeOlderThan(ctx, c.Now().Add(-time.Minute))).get(t)
	if n != 1 {
		t.Fatalf("purged %d, want 1", n)
	}
	if _, err := db.GetEvent(ctx, oldDone.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("old finished event still present: %v", err)
	}
	if _, err := db.GetJob(ctx, doneJob.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("finished job not cascaded: %v", err)
	}
	if atts := must(db.ListAttempts(ctx, doneJob.ID, 0)).get(t); len(atts) != 0 {
		t.Fatalf("attempts not cascaded: %+v", atts)
	}
	must(db.GetEvent(ctx, oldLive.ID)).get(t) // kept: has a pending job
	must(db.GetJob(ctx, liveJob.ID)).get(t)
	must(db.GetEvent(ctx, fresh.ID)).get(t)

	if err := db.IncrementalVacuum(ctx, 0); err != nil {
		t.Fatalf("IncrementalVacuum: %v", err)
	}
	if err := db.IncrementalVacuum(ctx, 10); err != nil {
		t.Fatalf("IncrementalVacuum(10): %v", err)
	}
}

func TestPurgeOlderThanRunsInBatchesAndSkipsPending(t *testing.T) {
	ctx := context.Background()
	db, c := newTestDB(t)
	t.Cleanup(sqlite.SetPurgeBatchSizeForTest(3))

	var batches []int64
	t.Cleanup(sqlite.SetAfterPurgeBatchForTest(func(n int64) {
		batches = append(batches, n)
	}))

	insert := func() store.Event {
		return must(db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e"})).get(t)
	}
	const nOld = 8
	old := make([]store.Event, nOld)
	for i := range old {
		old[i] = insert()
	}
	pending := insert()
	must(db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", EventID: &pending.ID})).get(t)

	c.Advance(time.Hour)
	fresh := insert()

	n := must(db.PurgeOlderThan(ctx, c.Now().Add(-time.Minute))).get(t)
	if n != nOld {
		t.Fatalf("purged %d, want %d", n, nOld)
	}
	if want := []int64{3, 3, 2}; !slices.Equal(batches, want) {
		t.Fatalf("batches = %v, want %v (purge should run in several short transactions)", batches, want)
	}
	for _, e := range old {
		if _, err := db.GetEvent(ctx, e.ID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("old event %d still present: %v", e.ID, err)
		}
	}
	must(db.GetEvent(ctx, pending.ID)).get(t) // skipped: still has a pending job
	must(db.GetEvent(ctx, fresh.ID)).get(t)
}

func TestWithTx(t *testing.T) {
	ctx := context.Background()
	db, _ := newTestDB(t)
	boom := errors.New("boom")

	// Rollback discards writes.
	err := db.WithTx(ctx, func(tx store.Store) error {
		if _, err := tx.EnsureQueue(ctx, "rolled-back"); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if qs := must(db.ListQueues(ctx, store.ListQueuesOpts{})).get(t); len(qs) != 0 {
		t.Fatalf("rolled-back queue persisted: %+v", qs)
	}

	// Commit, read-your-writes, and nested reuse.
	var evID int64
	err = db.WithTx(ctx, func(tx store.Store) error {
		e, err := tx.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e"})
		if err != nil {
			return err
		}
		evID = e.ID
		return tx.WithTx(ctx, func(inner store.Store) error {
			if _, err := inner.GetEvent(ctx, evID); err != nil {
				return fmt.Errorf("nested read-your-writes: %w", err)
			}
			_, err := inner.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", EventID: &evID})
			return err
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if jobs := must(db.ListJobsByEvent(ctx, evID, 0)).get(t); len(jobs) != 1 {
		t.Fatalf("jobs after commit = %+v", jobs)
	}
}

func TestWithReadTx(t *testing.T) {
	ctx := context.Background()
	db, _ := newTestDB(t)
	ev := must(db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e"})).get(t)

	// A snapshot does not see writes committed after it started, and a
	// writer can proceed while the snapshot is held (no BEGIN IMMEDIATE).
	started := make(chan struct{})
	hold := make(chan struct{})
	errc := make(chan error, 1)
	go func() {
		errc <- db.WithReadTx(ctx, func(tx store.Store) error {
			if _, err := tx.GetEvent(ctx, ev.ID); err != nil {
				return err
			}
			close(started)
			<-hold
			js, err := tx.ListJobsByEvent(ctx, ev.ID, 0)
			if err != nil {
				return err
			}
			if len(js) != 0 {
				return fmt.Errorf("snapshot saw %d jobs committed after it started", len(js))
			}
			return nil
		})
	}()
	select {
	case <-started:
	case err := <-errc:
		t.Fatalf("read tx: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("read tx did not start")
	}
	writeCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if _, err := db.EnqueueJob(writeCtx, store.NewJob{Queue: "q", Kind: "k", EventID: &ev.ID}); err != nil {
		t.Fatalf("writer blocked by read snapshot: %v", err)
	}
	close(hold)
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	if js := must(db.ListJobsByEvent(ctx, ev.ID, 0)).get(t); len(js) != 1 {
		t.Fatalf("jobs after write = %+v", js)
	}
}

func TestNotifyWait(t *testing.T) {
	ctx := context.Background()
	db, _ := newTestDB(t)

	// Wait honours ctx.
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := db.Wait(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait timeout err = %v", err)
	}

	wakeOn := func(name string, trigger func() error) {
		t.Run(name, func(t *testing.T) {
			const waiters = 3
			woke := make(chan error, waiters)
			var ready sync.WaitGroup
			for range waiters {
				ready.Add(1)
				go func() {
					wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
					defer cancel()
					ready.Done()
					woke <- db.Wait(wctx)
				}()
			}
			ready.Wait()
			// Keep triggering until every waiter has observed a wake; a waiter
			// that registered after the first trigger is caught by a later one.
			deadline := time.After(5 * time.Second)
			got := 0
			for got < waiters {
				if err := trigger(); err != nil {
					t.Fatal(err)
				}
				select {
				case err := <-woke:
					if err != nil {
						t.Fatalf("waiter: %v", err)
					}
					got++
				case <-time.After(10 * time.Millisecond):
				case <-deadline:
					t.Fatalf("only %d/%d waiters woke", got, waiters)
				}
			}
		})
	}
	wakeOn("Notify", func() error { return db.Notify(ctx) })
	wakeOn("EnqueueJob", func() error {
		_, err := db.EnqueueJob(ctx, store.NewJob{Queue: "n", Kind: "k"})
		return err
	})
	wakeOn("ResumeQueue", func() error {
		_, err := db.ResumeQueue(ctx, "n")
		return err
	})
	var retryWakeN atomic.Int64
	wakeOn("ManualRetryJob", func() error {
		q := fmt.Sprintf("n-retry-%d", retryWakeN.Add(1))
		j, err := db.EnqueueJob(ctx, store.NewJob{Queue: q, Kind: "k"})
		if err != nil {
			return err
		}
		claimed, err := db.ClaimJobs(ctx, store.ClaimOpts{Queue: q, WorkerID: "n-retry", Lease: time.Minute, Limit: 1})
		if err != nil {
			return err
		}
		if len(claimed) != 1 || claimed[0].ID != j.ID {
			return fmt.Errorf("claim for ManualRetryJob wake: got %+v, want job %d", claimed, j.ID)
		}
		if _, err := db.FailJob(ctx, store.FailOpts{
			JobID: claimed[0].ID, WorkerID: claimed[0].LeaseOwner,
			Attempt: claimed[0].Attempt, Error: "boom", MaxAttempt: true,
		}); err != nil {
			return err
		}
		_, err = db.ManualRetryJob(ctx, j.ID)
		return err
	})
	wakeOn("WithTx Notify after commit", func() error {
		return db.WithTx(ctx, func(tx store.Store) error { return tx.Notify(ctx) })
	})
}

func TestNotifyInRolledBackTxDoesNotWake(t *testing.T) {
	ctx := context.Background()
	db, _ := newTestDB(t)
	woke := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		wctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		close(started)
		woke <- db.Wait(wctx)
	}()
	<-started
	time.Sleep(20 * time.Millisecond)
	_ = db.WithTx(ctx, func(tx store.Store) error {
		_ = tx.Notify(ctx)
		return errors.New("rollback")
	})
	if err := <-woke; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiter woke on rolled-back notify: %v", err)
	}
}

func ptr[T any](v T) *T { return &v }

func TestStaleLeaseFinalizationRace(t *testing.T) {
	// Reproduces the stale-lease finalization race: after RescueExpired
	// reclaims a job and another worker claims it, the original holder and
	// the new owner finalize concurrently. The stale CompleteJob must be a
	// no-op (ErrConflict) and the new owner's result must stand. Before the
	// lease_owner+attempt guard, the stale worker often won.
	ctx := context.Background()
	db, c := newTestDB(t)
	const rounds = 64
	for i := range rounds {
		j := must(db.EnqueueJob(ctx, store.NewJob{Queue: "race-finalize", Kind: "k", MaxAttempts: 5})).get(t)
		stale := must(db.ClaimJobs(ctx, store.ClaimOpts{Queue: "race-finalize", WorkerID: "w-stale", Lease: time.Minute, Limit: 1})).get(t)
		if len(stale) != 1 || stale[0].ID != j.ID {
			t.Fatalf("round %d: claim stale = %+v", i, stale)
		}
		c.Advance(time.Minute + time.Second)
		if n := must(db.RescueExpired(ctx, c.Now())).get(t); n != 1 {
			t.Fatalf("round %d: RescueExpired = %d, want 1", i, n)
		}
		owner := must(db.ClaimJobs(ctx, store.ClaimOpts{Queue: "race-finalize", WorkerID: "w-owner", Lease: time.Minute, Limit: 1})).get(t)
		if len(owner) != 1 || owner[0].ID != j.ID || owner[0].LeaseOwner != "w-owner" {
			t.Fatalf("round %d: claim owner = %+v", i, owner)
		}

		start := make(chan struct{})
		var wg sync.WaitGroup
		var staleErr, ownerErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, staleErr = db.CompleteJob(ctx, store.CompleteOpts{
				JobID: j.ID, WorkerID: stale[0].LeaseOwner, Attempt: stale[0].Attempt,
				Output: []byte("stale"),
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, ownerErr = db.CompleteJob(ctx, store.CompleteOpts{
				JobID: j.ID, WorkerID: owner[0].LeaseOwner, Attempt: owner[0].Attempt,
				Output: []byte("owner"),
			})
		}()
		close(start)
		wg.Wait()

		if !errors.Is(staleErr, store.ErrConflict) {
			t.Fatalf("round %d: stale CompleteJob = %v, want ErrConflict", i, staleErr)
		}
		if ownerErr != nil {
			t.Fatalf("round %d: owner CompleteJob = %v, want nil", i, ownerErr)
		}
		got := must(db.GetJob(ctx, j.ID)).get(t)
		if got.State != store.JobStateCompleted {
			t.Fatalf("round %d: job = %+v, want completed", i, got)
		}
		as := must(db.ListAttempts(ctx, j.ID, 0)).get(t)
		var sawOwner, sawStale bool
		for _, a := range as {
			if string(a.Output) == "owner" {
				sawOwner = true
			}
			if string(a.Output) == "stale" {
				sawStale = true
			}
		}
		if !sawOwner || sawStale {
			t.Fatalf("round %d: attempts = %+v, want the new owner's result and no stale output", i, as)
		}
	}
}
