package drivertest

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

var deadLetterCases = []testCase{
	{"TerminalPathsLand", testDeadLetterTerminalPaths},
	{"ListFiltersAndCursor", testDeadLetterList},
	{"RequeueSelection", testDeadLetterRequeue},
	{"RequeueIsIdempotent", testDeadLetterRequeueIdempotent},
	{"RequeueRollsBackOnError", testDeadLetterRequeueRollback},
	{"ConcurrentRequeueOnce", testDeadLetterConcurrentRequeue},
	{"RequeueRejectsBadInput", testDeadLetterRequeueBadInput},
}

// deadJob enqueues a job on queue with maxAttempts and drives it to the
// dead letter queue by failing every attempt.
func deadJob(t *testing.T, s store.Store, queue string, maxAttempts int) store.Job {
	t.Helper()
	must(s.EnqueueJob(ctx(t), store.NewJob{Queue: queue, Kind: "deliver", Args: []byte(`{}`), MaxAttempts: maxAttempts})).get(t)
	var last store.Job
	for n := 1; n <= maxAttempts; n++ {
		j := claimOne(t, s, queue, "w", time.Minute)
		opts := heldFail(j, "boom", store.AttemptMeta{})
		if n < maxAttempts {
			due := time.Now().Add(-time.Second)
			opts.RetryAt = &due
		}
		last = must(s.FailJob(ctx(t), opts)).get(t)
	}
	wantState(t, last, store.JobStateFailed)
	return last
}

func deadIDs(t *testing.T, s store.Store, opts store.DeadLetterOpts) []int64 {
	t.Helper()
	return jobIDs(must(store.ListDeadLetters(ctx(t), s, opts)).get(t))
}

func testDeadLetterTerminalPaths(t *testing.T, s store.Store) {
	tests := []struct {
		name string
		kill func(t *testing.T, queue string) int64
	}{
		{"retries exhausted", func(t *testing.T, queue string) int64 {
			return deadJob(t, s, queue, 2).ID
		}},
		{"max attempt forced", func(t *testing.T, queue string) int64 {
			j := enqueue(t, s, queue)
			c := claimOne(t, s, queue, "w", time.Minute)
			must(s.FailJob(ctx(t), failMax(c, "permanent", time.Now()))).get(t)
			return j.ID
		}},
		{"lease expired on last attempt", func(t *testing.T, queue string) int64 {
			j := must(s.EnqueueJob(ctx(t), store.NewJob{Queue: queue, Kind: "deliver", MaxAttempts: 1})).get(t)
			claimOne(t, s, queue, "w", time.Second)
			if n := must(s.RescueExpired(ctx(t), time.Now().Add(time.Hour))).get(t); n != 1 {
				t.Fatalf("RescueExpired = %d, want 1", n)
			}
			return j.ID
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queue := "dl-" + tt.name
			id := tt.kill(t, queue)
			live := enqueue(t, s, queue) // still pending: must not be listed
			got := deadIDs(t, s, store.DeadLetterOpts{Queue: queue})
			if !slices.Equal(got, []int64{id}) {
				t.Fatalf("dead letters = %v, want [%d] (pending job %d excluded)", got, id, live.ID)
			}
		})
	}
}

func testDeadLetterList(t *testing.T, s store.Store) {
	a := deadJob(t, s, "dl-a", 1)
	b := deadJob(t, s, "dl-b", 1)
	c := deadJob(t, s, "dl-a", 1)
	done := enqueue(t, s, "dl-a")
	cj := claimOne(t, s, "dl-a", "w", time.Minute)
	must(s.CompleteJob(ctx(t), store.CompleteOpts{JobID: cj.ID, WorkerID: cj.LeaseOwner, Attempt: cj.Attempt})).get(t)
	cancelled := enqueue(t, s, "dl-a")
	must(s.CancelJob(ctx(t), cancelled.ID)).get(t)

	tests := []struct {
		name string
		opts store.DeadLetterOpts
		want []int64
	}{
		{"all newest first", store.DeadLetterOpts{}, []int64{c.ID, b.ID, a.ID}},
		{"queue", store.DeadLetterOpts{Queue: "dl-a"}, []int64{c.ID, a.ID}},
		{"kind miss", store.DeadLetterOpts{Kind: "other"}, nil},
		{"limit", store.DeadLetterOpts{Limit: 1}, []int64{c.ID}},
		{"cursor", store.DeadLetterOpts{Before: &store.JobCursor{CreatedAt: c.CreatedAt, ID: c.ID}}, []int64{b.ID, a.ID}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := deadIDs(t, s, tt.opts)
			if !slices.Equal(got, tt.want) { // nil and empty compare equal
				t.Fatalf("dead letters = %v, want %v (completed %d, cancelled %d excluded)", got, tt.want, done.ID, cancelled.ID)
			}
		})
	}
}

func testDeadLetterRequeue(t *testing.T, s store.Store) {
	a := deadJob(t, s, "dl-rq", 2)
	b := deadJob(t, s, "dl-rq", 2)
	keep := deadJob(t, s, "dl-rq", 2)
	pending := enqueue(t, s, "dl-other")

	// Unsorted with a duplicate: the result is per distinct id, ascending.
	res := must(store.RequeueDeadLetters(ctx(t), s, []int64{b.ID, 424242, pending.ID, a.ID, b.ID})).get(t)
	if got := jobIDs(res.Requeued); !slices.Equal(got, []int64{a.ID, b.ID}) {
		t.Fatalf("Requeued = %v, want [%d %d]", got, a.ID, b.ID)
	}
	if !slices.Equal(res.NotDead, []int64{pending.ID}) || !slices.Equal(res.NotFound, []int64{424242}) {
		t.Fatalf("NotDead = %v, NotFound = %v, want [%d], [424242]", res.NotDead, res.NotFound, pending.ID)
	}
	for _, j := range res.Requeued {
		wantState(t, j, store.JobStatePending)
		// ADR-0002 budget: attempt kept, fresh enqueue-time N on top.
		if j.Attempt != 2 || j.MaxAttempts != 4 || j.LastError != "" {
			t.Fatalf("requeued job = %+v, want attempt 2, max 4, no error", j)
		}
	}
	if got := deadIDs(t, s, store.DeadLetterOpts{Queue: "dl-rq"}); !slices.Equal(got, []int64{keep.ID}) {
		t.Fatalf("dead letters after requeue = %v, want [%d]", got, keep.ID)
	}
	claimed := must(s.ClaimJobs(ctx(t), store.ClaimOpts{Queue: "dl-rq", WorkerID: "w2", Lease: time.Minute, Limit: 10})).get(t)
	if got := jobIDs(claimed); !slices.Equal(got, []int64{a.ID, b.ID}) {
		t.Fatalf("claimed after requeue = %v, want [%d %d]", got, a.ID, b.ID)
	}
	for _, j := range claimed {
		if j.Attempt != 3 {
			t.Fatalf("claimed attempt = %d, want 3 (numbers never repeat)", j.Attempt)
		}
	}
}

func testDeadLetterRequeueIdempotent(t *testing.T, s store.Store) {
	a := deadJob(t, s, "dl-idem", 1)
	first := must(store.RequeueDeadLetters(ctx(t), s, []int64{a.ID})).get(t)
	if len(first.Requeued) != 1 {
		t.Fatalf("first requeue = %+v, want one requeued", first)
	}
	second := must(store.RequeueDeadLetters(ctx(t), s, []int64{a.ID})).get(t)
	if len(second.Requeued) != 0 || !slices.Equal(second.NotDead, []int64{a.ID}) {
		t.Fatalf("second requeue = %+v, want nothing requeued and [%d] not dead", second, a.ID)
	}
	got := must(s.GetJob(ctx(t), a.ID)).get(t)
	if got.MaxAttempts != first.Requeued[0].MaxAttempts || !got.UpdatedAt.Equal(first.Requeued[0].UpdatedAt) {
		t.Fatalf("job changed by repeat requeue: %+v, want %+v", got, first.Requeued[0])
	}
}

func testDeadLetterRequeueRollback(t *testing.T, s store.Store) {
	a := deadJob(t, s, "dl-rb", 1)
	b := deadJob(t, s, "dl-rb", 1)
	boom := errors.New("boom")
	err := s.WithTx(ctx(t), func(tx store.Store) error {
		if _, err := store.RequeueDeadLetters(ctx(t), tx, []int64{a.ID, b.ID}); err != nil {
			return err
		}
		return boom
	})
	wantErr(t, err, boom)
	if got := deadIDs(t, s, store.DeadLetterOpts{Queue: "dl-rb"}); !slices.Equal(got, []int64{b.ID, a.ID}) {
		t.Fatalf("dead letters after rollback = %v, want both still dead", got)
	}
	claimNone(t, s, "dl-rb")
}

func testDeadLetterRequeueBadInput(t *testing.T, s store.Store) {
	tests := []struct {
		name string
		ids  []int64
	}{
		{"empty", nil},
		{"non-positive", []int64{1, 0}},
		{"too many", make([]int64, store.MaxRequeueDeadLetters+1)},
	}
	for i := range tests[2].ids {
		tests[2].ids[i] = int64(i + 1)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := store.RequeueDeadLetters(ctx(t), s, tt.ids)
			wantErr(t, err, store.ErrInvalidRequeue)
		})
	}
}

// testDeadLetterConcurrentRequeue races overlapping selections: every job
// must be requeued by exactly one call.
func testDeadLetterConcurrentRequeue(t *testing.T, s store.Store) {
	var ids []int64
	for range 6 {
		ids = append(ids, deadJob(t, s, "dl-race", 1).ID)
	}
	const callers = 4
	results := make([]store.RequeueResult, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sel := slices.Clone(ids)
			if i%2 == 1 {
				slices.Reverse(sel)
			}
			results[i], errs[i] = store.RequeueDeadLetters(ctx(t), s, sel)
		}()
	}
	wg.Wait()
	seen := map[int64]int{}
	for i := range callers {
		if errs[i] != nil {
			t.Fatalf("caller %d: %v", i, errs[i])
		}
		for _, j := range results[i].Requeued {
			seen[j.ID]++
		}
	}
	for _, id := range ids {
		if seen[id] != 1 {
			t.Fatalf("job %d requeued %d times, want exactly once (seen %v)", id, seen[id], seen)
		}
	}
}
