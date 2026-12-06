package drivertest

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// OpenFunc opens a fresh, empty store with all migrations applied and returns
// it with a cleanup func that releases it (closing connections, removing
// temporary files or schemas). cleanup may be nil. OpenFunc should fail t
// itself if the store cannot be opened.
type OpenFunc func(t *testing.T) (s store.Store, cleanup func())

// Run executes the full driver conformance suite against stores produced by
// open. Call it from a Test function in the driver's package.
func Run(t *testing.T, open OpenFunc) {
	t.Helper()
	if open == nil {
		t.Fatal("drivertest: open is nil")
	}
	groups := []struct {
		name  string
		cases []testCase
	}{
		{"Events", eventCases},
		{"Duplicates", duplicateCases},
		{"Purge", purgeCases},
		{"Queues", queueCases},
		{"Jobs", jobCases},
		{"Lease", leaseCases},
		{"Notifier", notifierCases},
		{"WithTx", txCases},
		{"DeadLetter", deadLetterCases},
		{"InvalidInput", invalidInputCases},
	}
	for _, g := range groups {
		t.Run(g.name, func(t *testing.T) {
			for _, tc := range g.cases {
				t.Run(tc.name, func(t *testing.T) {
					tc.fn(t, fresh(t, open))
				})
			}
		})
	}
}

// testCase is one leaf of the suite; fn gets its own empty store.
type testCase struct {
	name string
	fn   func(t *testing.T, s store.Store)
}

func fresh(t *testing.T, open OpenFunc) store.Store {
	t.Helper()
	s, cleanup := open(t)
	if s == nil {
		t.Fatal("drivertest: OpenFunc returned a nil store")
	}
	if cleanup != nil {
		t.Cleanup(cleanup)
	}
	return s
}

// base is a second-aligned reference time used for explicit timestamps, so
// drivers with microsecond (Postgres) or nanosecond (SQLite) precision agree.
var base = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func ctx(t *testing.T) context.Context { return t.Context() }

// result lets helpers be written must(s.GetJob(ctx, id)).get(t).
type result[T any] struct {
	v   T
	err error
}

func must[T any](v T, err error) result[T] { return result[T]{v, err} }

func (r result[T]) get(t *testing.T) T {
	t.Helper()
	if r.err != nil {
		t.Fatalf("unexpected error: %v", r.err)
	}
	return r.v
}

func wantErr(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("error = %v, want errors.Is(_, %v)", err, target)
	}
}

func ptr[T any](v T) *T { return &v }

// sameBytes treats nil and empty as equal: drivers may round-trip either.
func sameBytes(a, b []byte) bool { return bytes.Equal(a, b) }

// sameHeaders treats nil and empty maps as equal.
func sameHeaders(a, b map[string]string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return maps.Equal(a, b)
}

func wantState(t *testing.T, j store.Job, want store.JobState) {
	t.Helper()
	if j.State != want {
		t.Fatalf("job %d state = %q, want %q", j.ID, j.State, want)
	}
}

func eventIDs(es []store.Event) []int64 {
	out := make([]int64, len(es))
	for i, e := range es {
		out[i] = e.ID
	}
	return out
}

func jobIDs(js []store.Job) []int64 {
	out := make([]int64, len(js))
	for i, j := range js {
		out[i] = j.ID
	}
	return out
}

func queueNames(qs []store.Queue) []string {
	out := make([]string, len(qs))
	for i, q := range qs {
		out[i] = q.Name
	}
	return out
}

func newEvent(endpoint string) store.NewEvent {
	return store.NewEvent{
		Source:      "webhook",
		Endpoint:    endpoint,
		ContentType: "application/json",
		Body:        []byte(`{"ok":true}`),
	}
}

func enqueue(t *testing.T, s store.Store, queue string) store.Job {
	t.Helper()
	return must(s.EnqueueJob(ctx(t), store.NewJob{Queue: queue, Kind: "deliver", Args: []byte(`{}`), MaxAttempts: 3})).get(t)
}

// claimOne claims exactly one job from queue or fails the test.
func claimOne(t *testing.T, s store.Store, queue, worker string, lease time.Duration) store.Job {
	t.Helper()
	js := must(s.ClaimJobs(ctx(t), store.ClaimOpts{Queue: queue, WorkerID: worker, Lease: lease, Limit: 1})).get(t)
	if len(js) != 1 {
		t.Fatalf("ClaimJobs(%q) returned %d jobs, want 1", queue, len(js))
	}
	return js[0]
}

func claimNone(t *testing.T, s store.Store, queue string) {
	t.Helper()
	js := must(s.ClaimJobs(ctx(t), store.ClaimOpts{Queue: queue, WorkerID: "w-none", Lease: time.Minute, Limit: 10})).get(t)
	if len(js) != 0 {
		t.Fatalf("ClaimJobs(%q) returned jobs %v, want none", queue, jobIDs(js))
	}
}

func heldComplete(j store.Job, meta store.AttemptMeta) store.CompleteOpts {
	return store.CompleteOpts{JobID: j.ID, WorkerID: j.LeaseOwner, Attempt: j.Attempt, AttemptMeta: meta}
}

func heldFail(j store.Job, errMsg string, meta store.AttemptMeta) store.FailOpts {
	return store.FailOpts{JobID: j.ID, WorkerID: j.LeaseOwner, Attempt: j.Attempt, Error: errMsg, AttemptMeta: meta}
}

func failRetry(j store.Job, errMsg string, retryAt time.Time) store.FailOpts {
	opts := heldFail(j, errMsg, store.AttemptMeta{})
	opts.RetryAt = &retryAt
	return opts
}

func failMax(j store.Job, errMsg string, retryAt time.Time) store.FailOpts {
	opts := failRetry(j, errMsg, retryAt)
	opts.MaxAttempt = true
	return opts
}
