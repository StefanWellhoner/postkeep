package drivertest

import (
	"slices"
	"sync"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

var jobCases = []testCase{
	{"EnqueueGetRoundTrip", testJobEnqueue},
	{"EnqueueUnknownEventIsNotFound", testJobEnqueueUnknownEvent},
	{"GetMissingIsNotFound", testJobGetMissing},
	{"ClaimOrderLimitAndSchedule", testJobClaimOrder},
	{"ClaimUnknownQueueIsEmpty", testJobClaimUnknownQueue},
	{"Complete", testJobComplete},
	{"FailRetryThenFail", testJobFailRetry},
	{"FailTerminal", testJobFailTerminal},
	{"Cancel", testJobCancel},
	{"ManualRetry", testJobManualRetry},
	{"ManualRetryAndCancelRace", testJobManualRetryAndCancelRace},
	{"StaleCompleteAfterManualRetryOrCancel", testJobStaleCompleteAfterManualRetryOrCancel},
	{"FinishRequiresRunning", testJobFinishRequiresRunning},
	{"ListFiltersAndCursor", testJobListCursor},
	{"ListByEventOldestFirst", testJobListByEvent},
	{"ListByEventAndAttemptsBounded", testJobListLimits},
	{"AttemptMetadata", testJobAttemptMetadata},
	{"AttemptOutputCap", testJobAttemptOutputCap},
	{"AttemptFinalizeRollback", testJobAttemptFinalizeRollback},
	{"DisplayStateAgreesWithSQL", testJobDisplayStateAgreesWithSQL},
	{"JobCountsByEvent", testJobCountsByEvent},
}

func testJobEnqueue(t *testing.T, s store.Store) {
	e := must(s.InsertEvent(ctx(t), newEvent("jobs"))).get(t)
	sched := base.Add(time.Hour)
	tests := []struct {
		name string
		in   store.NewJob
	}{
		{"immediate", store.NewJob{Queue: "q", Kind: "deliver", Args: []byte(`{"to":"a"}`), MaxAttempts: 5}},
		{"with event", store.NewJob{Queue: "q", Kind: "deliver", EventID: &e.ID, MaxAttempts: 2}},
		{"scheduled", store.NewJob{Queue: "q", Kind: "later", MaxAttempts: 1, ScheduledAt: sched}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := time.Now().Add(-time.Minute)
			j := must(s.EnqueueJob(ctx(t), tt.in)).get(t)
			for _, got := range []store.Job{j, must(s.GetJob(ctx(t), j.ID)).get(t)} {
				if got.ID == 0 || got.Queue != tt.in.Queue || got.Kind != tt.in.Kind || got.MaxAttempts != tt.in.MaxAttempts || got.OriginalMaxAttempts != tt.in.MaxAttempts {
					t.Fatalf("job = %+v, want fields of %+v", got, tt.in)
				}
				wantState(t, got, store.JobStatePending)
				if !sameBytes(got.Args, tt.in.Args) {
					t.Fatalf("Args = %q, want %q", got.Args, tt.in.Args)
				}
				if (got.EventID == nil) != (tt.in.EventID == nil) || (got.EventID != nil && *got.EventID != *tt.in.EventID) {
					t.Fatalf("EventID = %v, want %v", got.EventID, tt.in.EventID)
				}
				if got.Attempt != 0 || got.LeaseOwner != "" || got.LeaseExpiresAt != nil {
					t.Fatalf("fresh job has attempt/lease state: %+v", got)
				}
				if !tt.in.ScheduledAt.IsZero() {
					if !got.ScheduledAt.Equal(tt.in.ScheduledAt) {
						t.Fatalf("ScheduledAt = %v, want %v", got.ScheduledAt, tt.in.ScheduledAt)
					}
				} else if got.ScheduledAt.Before(before) || got.ScheduledAt.After(time.Now().Add(time.Minute)) {
					t.Fatalf("ScheduledAt = %v, want ~now", got.ScheduledAt)
				}
			}
		})
	}
}

func testJobEnqueueUnknownEvent(t *testing.T, s store.Store) {
	_, err := s.EnqueueJob(ctx(t), store.NewJob{Queue: "q", Kind: "deliver", EventID: ptr(int64(424242)), MaxAttempts: 1})
	wantErr(t, err, store.ErrNotFound)
}

func testJobGetMissing(t *testing.T, s store.Store) {
	_, err := s.GetJob(ctx(t), 424242)
	wantErr(t, err, store.ErrNotFound)
}

func testJobClaimOrder(t *testing.T, s store.Store) {
	past := time.Now().Add(-time.Hour)
	mk := func(at time.Time) store.Job {
		return must(s.EnqueueJob(ctx(t), store.NewJob{Queue: "q", Kind: "k", MaxAttempts: 1, ScheduledAt: at})).get(t)
	}
	// Enqueue order differs from schedule order; claim follows ScheduledAt.
	j3 := mk(past.Add(3 * time.Minute))
	j1 := mk(past.Add(1 * time.Minute))
	j2 := mk(past.Add(2 * time.Minute))
	future := mk(time.Now().Add(time.Hour))

	got := must(s.ClaimJobs(ctx(t), store.ClaimOpts{Queue: "q", WorkerID: "w1", Lease: time.Minute, Limit: 2})).get(t)
	if !slices.Equal(jobIDs(got), []int64{j1.ID, j2.ID}) {
		t.Fatalf("first claim = %v, want %v", jobIDs(got), []int64{j1.ID, j2.ID})
	}
	for _, j := range got {
		wantState(t, j, store.JobStateRunning)
		if j.LeaseOwner != "w1" || j.LeaseExpiresAt == nil || j.Attempt != 1 {
			t.Fatalf("claimed job = %+v, want owner w1, lease set, attempt 1", j)
		}
		if !j.LeaseExpiresAt.After(time.Now()) {
			t.Fatalf("LeaseExpiresAt %v not in the future", j.LeaseExpiresAt)
		}
	}
	// Limit <= 0 claims one.
	got = must(s.ClaimJobs(ctx(t), store.ClaimOpts{Queue: "q", WorkerID: "w2", Lease: time.Minute})).get(t)
	if !slices.Equal(jobIDs(got), []int64{j3.ID}) {
		t.Fatalf("second claim = %v, want [%d]", jobIDs(got), j3.ID)
	}
	// Running jobs and future-scheduled jobs are not claimable.
	claimNone(t, s, "q")
	wantState(t, must(s.GetJob(ctx(t), future.ID)).get(t), store.JobStatePending)
}

func testJobClaimUnknownQueue(t *testing.T, s store.Store) {
	claimNone(t, s, "never-created")
}

func testJobComplete(t *testing.T, s store.Store) {
	enqueue(t, s, "q")
	j := claimOne(t, s, "q", "w1", time.Minute)
	done := must(s.CompleteJob(ctx(t), heldComplete(j, store.AttemptMeta{Output: []byte("ok")}))).get(t)
	wantState(t, done, store.JobStateCompleted)
	if done.LeaseOwner != "" || done.LeaseExpiresAt != nil {
		t.Fatalf("completed job still leased: %+v", done)
	}
	wantState(t, must(s.GetJob(ctx(t), j.ID)).get(t), store.JobStateCompleted)
	as := must(s.ListAttempts(ctx(t), j.ID, 0)).get(t)
	if len(as) != 1 || as[0].Number != 1 || as[0].JobID != j.ID || as[0].Error != "" || string(as[0].Output) != "ok" {
		t.Fatalf("attempts = %+v, want one successful attempt with output", as)
	}
	if as[0].FinishedAt.Before(as[0].StartedAt) {
		t.Fatalf("attempt FinishedAt %v before StartedAt %v", as[0].FinishedAt, as[0].StartedAt)
	}
	claimNone(t, s, "q")
}

func testJobFailRetry(t *testing.T, s store.Store) {
	enqueue(t, s, "q")
	j := claimOne(t, s, "q", "w1", time.Minute)

	// Retry in the future: back to pending but not yet claimable.
	later := time.Now().Add(time.Hour).Truncate(time.Second)
	r := must(s.FailJob(ctx(t), failRetry(j, "try later", later))).get(t)
	wantState(t, r, store.JobStatePending)
	if !r.ScheduledAt.Equal(later) || r.LastError != "try later" || r.LeaseOwner != "" || r.LeaseExpiresAt != nil {
		t.Fatalf("retried job = %+v, want ScheduledAt %v, LastError set, no lease", r, later)
	}
	claimNone(t, s, "q")

	// Retry due now: claimable again with the next attempt number.
	enqueue(t, s, "q2")
	j = claimOne(t, s, "q2", "w1", time.Minute)
	due := time.Now().Add(-time.Second)
	must(s.FailJob(ctx(t), failRetry(j, "e1", due))).get(t)
	j2 := claimOne(t, s, "q2", "w2", time.Minute)
	if j2.ID != j.ID || j2.Attempt != 2 || j2.LeaseOwner != "w2" {
		t.Fatalf("reclaimed job = %+v, want job %d attempt 2 owned by w2", j2, j.ID)
	}
	// MaxAttempt forces failed even with RetryAt.
	f := must(s.FailJob(ctx(t), failMax(j2, "e2", due))).get(t)
	wantState(t, f, store.JobStateFailed)
	if f.LastError != "e2" {
		t.Fatalf("LastError = %q, want e2", f.LastError)
	}
	as := must(s.ListAttempts(ctx(t), j.ID, 0)).get(t)
	if len(as) != 2 || as[0].Number != 1 || as[0].Error != "e1" || as[1].Number != 2 || as[1].Error != "e2" {
		t.Fatalf("attempts = %+v, want [1:e1, 2:e2]", as)
	}
	claimNone(t, s, "q2")
}

func testJobFailTerminal(t *testing.T, s store.Store) {
	enqueue(t, s, "q")
	j := claimOne(t, s, "q", "w1", time.Minute)
	f := must(s.FailJob(ctx(t), heldFail(j, "fatal", store.AttemptMeta{}))).get(t)
	wantState(t, f, store.JobStateFailed)
	if f.LastError != "fatal" || f.LeaseOwner != "" || f.LeaseExpiresAt != nil {
		t.Fatalf("failed job = %+v", f)
	}
	if as := must(s.ListAttempts(ctx(t), j.ID, 0)).get(t); len(as) != 1 || as[0].Error != "fatal" {
		t.Fatalf("attempts = %+v, want one with error fatal", as)
	}
	claimNone(t, s, "q")
}

func testJobCancel(t *testing.T, s store.Store) {
	t.Run("pending", func(t *testing.T) {
		j := enqueue(t, s, "cancel-pending")
		c := must(s.CancelJob(ctx(t), j.ID)).get(t)
		wantState(t, c, store.JobStateCancelled)
		claimNone(t, s, "cancel-pending")
	})
	t.Run("running", func(t *testing.T) {
		enqueue(t, s, "cancel-running")
		j := claimOne(t, s, "cancel-running", "w1", time.Minute)
		c := must(s.CancelJob(ctx(t), j.ID)).get(t)
		wantState(t, c, store.JobStateCancelled)
		if c.LeaseOwner != "" || c.LeaseExpiresAt != nil {
			t.Fatalf("cancelled job still leased: %+v", c)
		}
		// The worker's late completion is rejected.
		_, err := s.CompleteJob(ctx(t), heldComplete(j, store.AttemptMeta{}))
		wantErr(t, err, store.ErrConflict)
	})
	t.Run("missing", func(t *testing.T) {
		_, err := s.CancelJob(ctx(t), 424242)
		wantErr(t, err, store.ErrNotFound)
	})
	t.Run("failed", func(t *testing.T) {
		enqueue(t, s, "cancel-failed")
		j := claimOne(t, s, "cancel-failed", "w1", time.Minute)
		must(s.FailJob(ctx(t), heldFail(j, "fatal", store.AttemptMeta{}))).get(t)
		_, err := s.CancelJob(ctx(t), j.ID)
		wantErr(t, err, store.ErrConflict)
	})
	t.Run("cancelled", func(t *testing.T) {
		j := enqueue(t, s, "cancel-again")
		must(s.CancelJob(ctx(t), j.ID)).get(t)
		_, err := s.CancelJob(ctx(t), j.ID)
		wantErr(t, err, store.ErrConflict)
	})
}

func testJobManualRetry(t *testing.T, s store.Store) {
	t.Run("failed early keeps attempts and raises max", func(t *testing.T) {
		// enqueue uses MaxAttempts 3; a terminal fail on attempt 1 is early.
		enqueue(t, s, "retry-early")
		j := claimOne(t, s, "retry-early", "w1", time.Minute)
		failed := must(s.FailJob(ctx(t), heldFail(j, "fatal", store.AttemptMeta{}))).get(t)
		wantState(t, failed, store.JobStateFailed)
		beforeAttempts := must(s.ListAttempts(ctx(t), j.ID, 0)).get(t)
		if len(beforeAttempts) != 1 || beforeAttempts[0].Number != 1 {
			t.Fatalf("attempts before retry = %+v, want one numbered 1", beforeAttempts)
		}

		got := must(s.ManualRetryJob(ctx(t), j.ID)).get(t)
		wantState(t, got, store.JobStatePending)
		if got.Attempt != 1 {
			t.Fatalf("attempt = %d, want 1 (counter must keep increasing)", got.Attempt)
		}
		if got.MaxAttempts != 1+3 {
			t.Fatalf("max_attempts = %d, want attempt+original max = 4", got.MaxAttempts)
		}
		if got.LastError != "" || got.LeaseOwner != "" || got.LeaseExpiresAt != nil {
			t.Fatalf("retried job still has error or lease: %+v", got)
		}
		if got.ScheduledAt.After(time.Now().Add(time.Second)) {
			t.Fatalf("ScheduledAt = %v, want ~now", got.ScheduledAt)
		}
		afterAttempts := must(s.ListAttempts(ctx(t), j.ID, 0)).get(t)
		if len(afterAttempts) != 1 || afterAttempts[0].Number != 1 || afterAttempts[0].Error != "fatal" {
			t.Fatalf("attempts after retry = %+v, want the original row kept", afterAttempts)
		}

		j2 := claimOne(t, s, "retry-early", "w2", time.Minute)
		if j2.ID != j.ID || j2.Attempt != 2 {
			t.Fatalf("reclaimed job = %+v, want id %d attempt 2", j2, j.ID)
		}
		must(s.CompleteJob(ctx(t), heldComplete(j2, store.AttemptMeta{}))).get(t)
		as := must(s.ListAttempts(ctx(t), j.ID, 0)).get(t)
		if len(as) != 2 || as[0].Number != 1 || as[1].Number != 2 {
			t.Fatalf("attempts after reclaim = %+v, want numbers 1 then 2", as)
		}
	})

	t.Run("two retries each grant the original N", func(t *testing.T) {
		// N=2: max goes 2, then 4, then 6. original_max_attempts stays 2.
		j := must(s.EnqueueJob(ctx(t), store.NewJob{Queue: "retry-exhaust", Kind: "deliver", Args: []byte(`{}`), MaxAttempts: 2})).get(t)
		if j.OriginalMaxAttempts != 2 {
			t.Fatalf("enqueued OriginalMaxAttempts = %d, want 2", j.OriginalMaxAttempts)
		}
		c1 := claimOne(t, s, "retry-exhaust", "w1", time.Minute)
		due := time.Now().Add(-time.Second)
		must(s.FailJob(ctx(t), failRetry(c1, "e1", due))).get(t)
		c2 := claimOne(t, s, "retry-exhaust", "w2", time.Minute)
		failed := must(s.FailJob(ctx(t), failMax(c2, "e2", due))).get(t)
		if failed.Attempt != 2 || failed.MaxAttempts != 2 || failed.OriginalMaxAttempts != 2 {
			t.Fatalf("exhausted job = %+v, want attempt 2 max 2 original 2", failed)
		}

		got := must(s.ManualRetryJob(ctx(t), j.ID)).get(t)
		if got.Attempt != 2 || got.MaxAttempts != 4 || got.OriginalMaxAttempts != 2 {
			t.Fatalf("first manual retry = %+v, want attempt 2 max 4 original 2", got)
		}

		// Burn the new budget so a second manual retry sees attempt == max.
		for wantAttempt := 3; wantAttempt <= 4; wantAttempt++ {
			c := claimOne(t, s, "retry-exhaust", "w-ex", time.Minute)
			if c.Attempt != wantAttempt {
				t.Fatalf("claim attempt = %d, want %d", c.Attempt, wantAttempt)
			}
			if wantAttempt < 4 {
				must(s.FailJob(ctx(t), failRetry(c, "again", due))).get(t)
			} else {
				must(s.FailJob(ctx(t), failMax(c, "again", due))).get(t)
			}
		}
		again := must(s.ManualRetryJob(ctx(t), j.ID)).get(t)
		if again.Attempt != 4 || again.MaxAttempts != 6 || again.OriginalMaxAttempts != 2 {
			t.Fatalf("second manual retry = %+v, want attempt 4 max 6 original 2", again)
		}
		as := must(s.ListAttempts(ctx(t), j.ID, 0)).get(t)
		if len(as) != 4 || as[0].Number != 1 || as[3].Number != 4 {
			t.Fatalf("attempts = %+v, want four rows numbered 1..4", as)
		}
	})

	t.Run("missing", func(t *testing.T) {
		_, err := s.ManualRetryJob(ctx(t), 424242)
		wantErr(t, err, store.ErrNotFound)
	})

	states := []struct {
		name  string
		setup func() int64
	}{
		{"pending", func() int64 { return enqueue(t, s, "retry-pending").ID }},
		{"running", func() int64 {
			enqueue(t, s, "retry-running")
			return claimOne(t, s, "retry-running", "w1", time.Minute).ID
		}},
		{"completed", func() int64 {
			enqueue(t, s, "retry-completed")
			j := claimOne(t, s, "retry-completed", "w1", time.Minute)
			return must(s.CompleteJob(ctx(t), heldComplete(j, store.AttemptMeta{}))).get(t).ID
		}},
		{"cancelled", func() int64 {
			j := enqueue(t, s, "retry-cancelled")
			return must(s.CancelJob(ctx(t), j.ID)).get(t).ID
		}},
	}
	for _, tt := range states {
		t.Run(tt.name, func(t *testing.T) {
			id := tt.setup()
			_, err := s.ManualRetryJob(ctx(t), id)
			wantErr(t, err, store.ErrConflict)
		})
	}
}

// testJobManualRetryAndCancelRace covers a concurrent state change so the
// conditional UPDATE matches no row and returns ErrConflict (the 409 path).
func testJobManualRetryAndCancelRace(t *testing.T, s store.Store) {
	t.Run("two manual retries", func(t *testing.T) {
		enqueue(t, s, "retry-race")
		j := claimOne(t, s, "retry-race", "w1", time.Minute)
		must(s.FailJob(ctx(t), heldFail(j, "fatal", store.AttemptMeta{}))).get(t)

		errc := make(chan error, 2)
		var ok []store.Job
		var mu sync.Mutex
		var wg sync.WaitGroup
		wg.Add(2)
		for range 2 {
			go func() {
				defer wg.Done()
				got, err := s.ManualRetryJob(ctx(t), j.ID)
				if err != nil {
					errc <- err
					return
				}
				mu.Lock()
				ok = append(ok, got)
				mu.Unlock()
			}()
		}
		wg.Wait()
		close(errc)
		if len(ok) != 1 {
			t.Fatalf("successes = %d, want 1 (jobs=%+v)", len(ok), ok)
		}
		var conflicts int
		for err := range errc {
			wantErr(t, err, store.ErrConflict)
			conflicts++
		}
		if conflicts != 1 {
			t.Fatalf("conflicts = %d, want 1", conflicts)
		}
		wantState(t, must(s.GetJob(ctx(t), j.ID)).get(t), store.JobStatePending)
	})

	t.Run("cancel versus complete", func(t *testing.T) {
		enqueue(t, s, "cancel-race")
		j := claimOne(t, s, "cancel-race", "w1", time.Minute)

		type result struct {
			name string
			job  store.Job
			err  error
		}
		out := make(chan result, 2)
		go func() {
			got, err := s.CancelJob(ctx(t), j.ID)
			out <- result{name: "cancel", job: got, err: err}
		}()
		go func() {
			got, err := s.CompleteJob(ctx(t), heldComplete(j, store.AttemptMeta{}))
			out <- result{name: "complete", job: got, err: err}
		}()
		a, b := <-out, <-out
		wins, loses := a, b
		if a.err != nil {
			wins, loses = b, a
		}
		if wins.err != nil || loses.err == nil {
			t.Fatalf("want exactly one winner, got %+v and %+v", a, b)
		}
		wantErr(t, loses.err, store.ErrConflict)
		got := must(s.GetJob(ctx(t), j.ID)).get(t)
		switch wins.name {
		case "cancel":
			wantState(t, got, store.JobStateCancelled)
		case "complete":
			wantState(t, got, store.JobStateCompleted)
		default:
			t.Fatalf("unexpected winner %q", wins.name)
		}
	})
}

// testJobStaleCompleteAfterManualRetryOrCancel pins the lease guard for the
// PK-89 paths: a worker that still believes it holds attempt N must not
// finalize after a manual retry and reclaim at attempt N+1, or after a
// cancel (PK-90).
func testJobStaleCompleteAfterManualRetryOrCancel(t *testing.T, s store.Store) {
	t.Run("after manual retry and reclaim", func(t *testing.T) {
		enqueue(t, s, "stale-retry")
		stale := claimOne(t, s, "stale-retry", "w-old", time.Minute)
		must(s.FailJob(ctx(t), heldFail(stale, "fatal", store.AttemptMeta{}))).get(t)
		must(s.ManualRetryJob(ctx(t), stale.ID)).get(t)
		owner := claimOne(t, s, "stale-retry", "w-new", time.Minute)
		if owner.ID != stale.ID || owner.Attempt != stale.Attempt+1 {
			t.Fatalf("reclaimed = %+v, want job %d at attempt %d", owner, stale.ID, stale.Attempt+1)
		}

		_, err := s.CompleteJob(ctx(t), heldComplete(stale, store.AttemptMeta{Output: []byte("stale")}))
		wantErr(t, err, store.ErrConflict)
		got := must(s.GetJob(ctx(t), stale.ID)).get(t)
		wantState(t, got, store.JobStateRunning)
		if got.LeaseOwner != "w-new" || got.Attempt != owner.Attempt {
			t.Fatalf("job after stale complete = %+v, want still leased to w-new at attempt %d", got, owner.Attempt)
		}

		must(s.CompleteJob(ctx(t), heldComplete(owner, store.AttemptMeta{}))).get(t)
		as := must(s.ListAttempts(ctx(t), stale.ID, 0)).get(t)
		if len(as) != 2 || as[0].Number != stale.Attempt || as[1].Number != owner.Attempt {
			t.Fatalf("attempts = %+v, want the original failure and the new owner's success only", as)
		}
		for _, a := range as {
			if string(a.Output) == "stale" {
				t.Fatalf("stale output persisted: %+v", as)
			}
		}
	})

	t.Run("after cancel", func(t *testing.T) {
		enqueue(t, s, "stale-cancel")
		stale := claimOne(t, s, "stale-cancel", "w-old", time.Minute)
		must(s.CancelJob(ctx(t), stale.ID)).get(t)

		_, err := s.CompleteJob(ctx(t), heldComplete(stale, store.AttemptMeta{}))
		wantErr(t, err, store.ErrConflict)
		wantState(t, must(s.GetJob(ctx(t), stale.ID)).get(t), store.JobStateCancelled)
		if as := must(s.ListAttempts(ctx(t), stale.ID, 0)).get(t); len(as) != 0 {
			t.Fatalf("attempts = %+v, want none after a cancelled lease", as)
		}
	})
}

// Complete, Fail, and Cancel only act on live jobs; anything else is a state
// conflict.
func testJobFinishRequiresRunning(t *testing.T, s store.Store) {
	pending := enqueue(t, s, "q")
	enqueue(t, s, "done")
	completed := claimOne(t, s, "done", "w1", time.Minute)
	must(s.CompleteJob(ctx(t), heldComplete(completed, store.AttemptMeta{}))).get(t)

	tests := []struct {
		name string
		call func() error
	}{
		{"complete pending", func() error {
			_, err := s.CompleteJob(ctx(t), store.CompleteOpts{JobID: pending.ID})
			return err
		}},
		{"fail pending", func() error {
			_, err := s.FailJob(ctx(t), store.FailOpts{JobID: pending.ID, Error: "x"})
			return err
		}},
		{"complete completed", func() error {
			_, err := s.CompleteJob(ctx(t), store.CompleteOpts{JobID: completed.ID})
			return err
		}},
		{"fail completed", func() error {
			_, err := s.FailJob(ctx(t), store.FailOpts{JobID: completed.ID, Error: "x"})
			return err
		}},
		{"cancel completed", func() error {
			_, err := s.CancelJob(ctx(t), completed.ID)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { wantErr(t, tt.call(), store.ErrConflict) })
	}
	t.Run("complete missing", func(t *testing.T) {
		_, err := s.CompleteJob(ctx(t), store.CompleteOpts{JobID: 424242})
		wantErr(t, err, store.ErrNotFound)
	})
	t.Run("fail missing", func(t *testing.T) {
		_, err := s.FailJob(ctx(t), store.FailOpts{JobID: 424242, Error: "x"})
		wantErr(t, err, store.ErrNotFound)
	})
	wantState(t, must(s.GetJob(ctx(t), pending.ID)).get(t), store.JobStatePending)
	wantState(t, must(s.GetJob(ctx(t), completed.ID)).get(t), store.JobStateCompleted)
	if as := must(s.ListAttempts(ctx(t), pending.ID, 0)).get(t); len(as) != 0 {
		t.Fatalf("rejected finish recorded attempts: %+v", as)
	}
}

func testJobListCursor(t *testing.T, s store.Store) {
	var a, b []store.Job
	for range 4 {
		a = append(a, enqueue(t, s, "a"))
		b = append(b, enqueue(t, s, "b"))
	}
	must(s.CancelJob(ctx(t), a[1].ID)).get(t)
	must(s.CancelJob(ctx(t), b[2].ID)).get(t)

	newestFirst := func(js []store.Job) []int64 {
		ids := jobIDs(js)
		slices.Reverse(ids)
		return ids
	}
	var all []store.Job
	for i := range a {
		all = append(all, a[i], b[i])
	}
	tests := []struct {
		name string
		opts store.ListJobsOpts
		want []int64
	}{
		{"all", store.ListJobsOpts{}, newestFirst(all)},
		{"queue a", store.ListJobsOpts{Queue: "a"}, newestFirst(a)},
		{"cancelled", store.ListJobsOpts{State: store.JobStateCancelled}, []int64{b[2].ID, a[1].ID}},
		{"queue b pending", store.ListJobsOpts{Queue: "b", State: store.JobStatePending}, []int64{b[3].ID, b[1].ID, b[0].ID}},
		{"no match", store.ListJobsOpts{Queue: "zzz"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, limit := range []int{1, 3, 100} {
				var got []int64
				opts := tt.opts
				opts.Limit = limit
				for page := 0; ; page++ {
					if page > len(all)+1 {
						t.Fatalf("limit %d: pagination did not terminate; got %v", limit, got)
					}
					js := must(s.ListJobs(ctx(t), opts)).get(t)
					if len(js) > limit {
						t.Fatalf("limit %d: page has %d jobs", limit, len(js))
					}
					if len(js) == 0 {
						break
					}
					got = append(got, jobIDs(js)...)
					last := js[len(js)-1]
					opts.Before = &store.JobCursor{CreatedAt: last.CreatedAt, ID: last.ID}
				}
				if !slices.Equal(got, tt.want) {
					t.Fatalf("limit %d: IDs = %v, want %v", limit, got, tt.want)
				}
			}
		})
	}
}

func testJobListByEvent(t *testing.T, s store.Store) {
	e := must(s.InsertEvent(ctx(t), newEvent("fanout"))).get(t)
	other := must(s.InsertEvent(ctx(t), newEvent("other"))).get(t)
	var want []int64
	for _, q := range []string{"q1", "q2", "q3"} {
		j := must(s.EnqueueJob(ctx(t), store.NewJob{Queue: q, Kind: "k", EventID: &e.ID, MaxAttempts: 1})).get(t)
		want = append(want, j.ID)
	}
	must(s.EnqueueJob(ctx(t), store.NewJob{Queue: "q1", Kind: "k", EventID: &other.ID, MaxAttempts: 1})).get(t)
	enqueue(t, s, "q1") // no event

	if got := jobIDs(must(s.ListJobsByEvent(ctx(t), e.ID, 0)).get(t)); !slices.Equal(got, want) {
		t.Fatalf("ListJobsByEvent = %v, want %v", got, want)
	}
	if got := must(s.ListJobsByEvent(ctx(t), 424242, 0)).get(t); len(got) != 0 {
		t.Fatalf("ListJobsByEvent(unknown) = %v, want none", jobIDs(got))
	}
}

func testJobListLimits(t *testing.T, s store.Store) {
	e := must(s.InsertEvent(ctx(t), newEvent("bounded"))).get(t)
	var jobs []store.Job
	for i := 0; i < 5; i++ {
		j := must(s.EnqueueJob(ctx(t), store.NewJob{Queue: "q", Kind: "k", EventID: &e.ID, MaxAttempts: 10})).get(t)
		jobs = append(jobs, j)
	}
	// A job on another event must not count toward this event's cap.
	other := must(s.InsertEvent(ctx(t), newEvent("other"))).get(t)
	must(s.EnqueueJob(ctx(t), store.NewJob{Queue: "q", Kind: "k", EventID: &other.ID, MaxAttempts: 1})).get(t)

	wantIDs := jobIDs(jobs)
	tests := []struct {
		name  string
		limit int
		want  []int64
	}{
		{"explicit 3", 3, wantIDs[:3]},
		{"exact 5", 5, wantIDs},
		{"plus one 6", 6, wantIDs},
		{"default 0", 0, wantIDs},
		{"negative uses default", -1, wantIDs},
	}
	for _, tt := range tests {
		t.Run("jobs/"+tt.name, func(t *testing.T) {
			got := jobIDs(must(s.ListJobsByEvent(ctx(t), e.ID, tt.limit)).get(t))
			if !slices.Equal(got, tt.want) {
				t.Fatalf("ListJobsByEvent(limit=%d) = %v, want %v", tt.limit, got, tt.want)
			}
		})
	}

	// Five attempts on a dedicated job, oldest first.
	ae := must(s.InsertEvent(ctx(t), newEvent("attempts"))).get(t)
	j := must(s.EnqueueJob(ctx(t), store.NewJob{Queue: "attempts", Kind: "k", EventID: &ae.ID, MaxAttempts: 10})).get(t)
	due := base // in the past, so a retry is immediately claimable
	for i := 0; i < 4; i++ {
		claimed := claimOne(t, s, "attempts", "w-limit", time.Minute)
		if claimed.ID != j.ID {
			t.Fatalf("claimed job %d, want %d", claimed.ID, j.ID)
		}
		must(s.FailJob(ctx(t), failRetry(claimed, "retry", due))).get(t)
	}
	claimed := claimOne(t, s, "attempts", "w-limit", time.Minute)
	if claimed.ID != j.ID {
		t.Fatalf("claimed job %d, want %d", claimed.ID, j.ID)
	}
	must(s.CompleteJob(ctx(t), heldComplete(claimed, store.AttemptMeta{Output: []byte("ok")}))).get(t)
	atts := must(s.ListAttempts(ctx(t), j.ID, 0)).get(t)
	if len(atts) != 5 {
		t.Fatalf("setup attempts = %d, want 5", len(atts))
	}
	attTests := []struct {
		name  string
		limit int
		want  int
	}{
		{"explicit 2", 2, 2},
		{"exact 5", 5, 5},
		{"plus one 6", 6, 5},
		{"default 0", 0, 5},
		{"negative uses default", -1, 5},
	}
	for _, tt := range attTests {
		t.Run("attempts/"+tt.name, func(t *testing.T) {
			got := must(s.ListAttempts(ctx(t), j.ID, tt.limit)).get(t)
			if len(got) != tt.want {
				t.Fatalf("ListAttempts(limit=%d) = %d, want %d", tt.limit, len(got), tt.want)
			}
			if len(got) > 0 && got[0].Number != 1 {
				t.Fatalf("first attempt number = %d, want 1 (oldest first)", got[0].Number)
			}
			if len(got) > 1 && got[len(got)-1].Number != got[0].Number+len(got)-1 {
				t.Fatalf("attempts not consecutive oldest-first: %+v", got)
			}
		})
	}
}

func testJobDisplayStateAgreesWithSQL(t *testing.T, s store.Store) {
	// Parker's derivation, including the scheduled_at = now edge. now is
	// passed into both the Go function and the store queries (never the
	// driver's wall clock).
	now := base.Add(24 * time.Hour)
	type seed struct {
		name string
		job  store.Job
	}
	var seeds []seed

	enqueueAt := func(name, queue string, scheduledAt time.Time) store.Job {
		t.Helper()
		j := must(s.EnqueueJob(ctx(t), store.NewJob{
			Queue: queue, Kind: "deliver", Args: []byte(`{}`), MaxAttempts: 3, ScheduledAt: scheduledAt,
		})).get(t)
		seeds = append(seeds, seed{name: name, job: j})
		return j
	}

	enqueueAt("available equal now", "disp", now)
	enqueueAt("available overdue", "disp", now.Add(-time.Minute))
	enqueueAt("scheduled future", "disp", now.Add(time.Minute))

	// Retries: claim a due job, then fail it back to pending at a chosen RetryAt.
	retry := func(name string, retryAt time.Time) {
		t.Helper()
		j := enqueueAt(name+" source", "disp-retry", now.Add(-time.Hour))
		claimed := claimOne(t, s, j.Queue, "w-disp", time.Minute)
		retried := must(s.FailJob(ctx(t), failRetry(claimed, "boom", retryAt))).get(t)
		// Replace the source seed (now running/failed mid-flight) with the retried job.
		seeds[len(seeds)-1] = seed{name: name, job: retried}
	}
	retry("retry available equal now", now)
	retry("retry available overdue", now.Add(-time.Second))
	retry("retrying backoff", now.Add(time.Minute))

	running := claimOne(t, s, enqueueAt("running source", "disp-run", now.Add(-time.Hour)).Queue, "w-run", time.Minute)
	seeds[len(seeds)-1] = seed{name: "running", job: running}

	done := enqueueAt("completed source", "disp-done", now.Add(-time.Hour))
	completed := must(s.CompleteJob(ctx(t), heldComplete(claimOne(t, s, done.Queue, "w-done", time.Minute), store.AttemptMeta{}))).get(t)
	seeds[len(seeds)-1] = seed{name: "completed", job: completed}

	failSrc := enqueueAt("failed source", "disp-fail", now.Add(-time.Hour))
	failedClaim := claimOne(t, s, failSrc.Queue, "w-fail", time.Minute)
	failedOpts := heldFail(failedClaim, "nope", store.AttemptMeta{})
	failedOpts.MaxAttempt = true
	failed := must(s.FailJob(ctx(t), failedOpts)).get(t)
	seeds[len(seeds)-1] = seed{name: "failed", job: failed}

	cancelled := must(s.CancelJob(ctx(t), enqueueAt("cancelled source", "disp-cancel", now).ID)).get(t)
	seeds[len(seeds)-1] = seed{name: "cancelled", job: cancelled}

	want := map[store.DisplayState][]int64{}
	var wantCounts store.JobCounts
	for _, sd := range seeds {
		got := must(s.GetJob(ctx(t), sd.job.ID)).get(t)
		ds := store.JobDisplayState(got, now)
		want[ds] = append(want[ds], got.ID)
		wantCounts.Total++
		switch ds {
		case store.DisplayStateAvailable:
			wantCounts.Available++
		case store.DisplayStateScheduled:
			wantCounts.Scheduled++
		case store.DisplayStateRetrying:
			wantCounts.Retrying++
		case store.DisplayStateRunning:
			wantCounts.Running++
		case store.DisplayStateCompleted:
			wantCounts.Completed++
		case store.DisplayStateFailed:
			wantCounts.Failed++
		case store.DisplayStateCancelled:
			wantCounts.Cancelled++
		default:
			t.Fatalf("%s: unexpected display state %q for %+v", sd.name, ds, got)
		}
	}

	// Sanity: the = now edges landed in available, and a future retry is retrying.
	if wantCounts.Available < 4 { // two first-run + two due retries
		t.Fatalf("available count = %d, want at least 4 (including scheduled_at = now)", wantCounts.Available)
	}
	if wantCounts.Scheduled != 1 || wantCounts.Retrying != 1 {
		t.Fatalf("scheduled=%d retrying=%d, want 1 and 1", wantCounts.Scheduled, wantCounts.Retrying)
	}

	gotCounts := must(s.CountJobs(ctx(t), now)).get(t)
	if gotCounts != wantCounts {
		t.Fatalf("CountJobs = %+v, want %+v (from JobDisplayState)", gotCounts, wantCounts)
	}

	for _, ds := range []store.DisplayState{
		store.DisplayStateAvailable, store.DisplayStateScheduled, store.DisplayStateRetrying,
		store.DisplayStateRunning, store.DisplayStateCompleted, store.DisplayStateFailed,
		store.DisplayStateCancelled,
	} {
		js := must(s.ListJobs(ctx(t), store.ListJobsOpts{DisplayState: ds, Now: now, Limit: 100})).get(t)
		gotIDs := jobIDs(js)
		slices.Sort(gotIDs)
		wantIDs := append([]int64(nil), want[ds]...)
		slices.Sort(wantIDs)
		if !slices.Equal(gotIDs, wantIDs) {
			t.Fatalf("ListJobs(display_state=%s) = %v, want %v", ds, gotIDs, wantIDs)
		}
		for _, j := range js {
			if store.JobDisplayState(j, now) != ds {
				t.Fatalf("ListJobs(%s) returned job %d with Go display state %q", ds, j.ID, store.JobDisplayState(j, now))
			}
		}
	}
}

func testJobCountsByEvent(t *testing.T, s store.Store) {
	e1 := must(s.InsertEvent(ctx(t), newEvent("stats-a"))).get(t)
	e2 := must(s.InsertEvent(ctx(t), newEvent("stats-b"))).get(t)
	e3 := must(s.InsertEvent(ctx(t), newEvent("stats-c"))).get(t)
	must(s.EnqueueJob(ctx(t), store.NewJob{Queue: "q", Kind: "k", EventID: &e1.ID, MaxAttempts: 3})).get(t)
	jFail := must(s.EnqueueJob(ctx(t), store.NewJob{Queue: "q", Kind: "k", EventID: &e1.ID, MaxAttempts: 1})).get(t)
	failClaim := claimOne(t, s, "q", "w", time.Minute)
	failOpts := heldFail(failClaim, "x", store.AttemptMeta{})
	failOpts.MaxAttempt = true
	must(s.FailJob(ctx(t), failOpts)).get(t)
	// e1 now has one pending and one failed (the claimed job was jFail if claim order is FIFO by scheduled_at, id).
	_ = jFail
	must(s.EnqueueJob(ctx(t), store.NewJob{Queue: "q2", Kind: "k", EventID: &e2.ID, MaxAttempts: 1})).get(t)
	e4 := must(s.InsertEvent(ctx(t), newEvent("stats-d"))).get(t)
	cj := must(s.EnqueueJob(ctx(t), store.NewJob{Queue: "q3", Kind: "k", EventID: &e4.ID, MaxAttempts: 1})).get(t)
	must(s.CancelJob(ctx(t), cj.ID)).get(t)

	got := must(s.JobCountsByEvent(ctx(t), []int64{e1.ID, e2.ID, e3.ID, e4.ID})).get(t)
	byID := map[int64]store.EventJobCounts{}
	for _, c := range got {
		byID[c.EventID] = c
	}
	if _, ok := byID[e3.ID]; ok {
		t.Fatalf("event %d with no jobs was returned: %+v", e3.ID, byID[e3.ID])
	}
	c1 := byID[e1.ID]
	if c1.Total != 2 || c1.Unfinished != 1 || c1.Failed != 1 || c1.Cancelled != 0 {
		t.Fatalf("event %d counts = %+v, want total=2 unfinished=1 failed=1 cancelled=0", e1.ID, c1)
	}
	c2 := byID[e2.ID]
	if c2.Total != 1 || c2.Unfinished != 1 || c2.Failed != 0 || c2.Cancelled != 0 {
		t.Fatalf("event %d counts = %+v, want total=1 unfinished=1 failed=0 cancelled=0", e2.ID, c2)
	}
	c4 := byID[e4.ID]
	if c4.Total != 1 || c4.Unfinished != 0 || c4.Failed != 0 || c4.Cancelled != 1 {
		t.Fatalf("event %d counts = %+v, want total=1 cancelled=1", e4.ID, c4)
	}
	if got := must(s.JobCountsByEvent(ctx(t), nil)).get(t); len(got) != 0 {
		t.Fatalf("JobCountsByEvent(nil) = %+v, want empty", got)
	}
}
