package drivertest

import (
	"slices"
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
	{"FinishRequiresRunning", testJobFinishRequiresRunning},
	{"ListFiltersAndCursor", testJobListCursor},
	{"ListByEventOldestFirst", testJobListByEvent},
	{"ListByEventAndAttemptsBounded", testJobListLimits},
	{"AttemptMetadata", testJobAttemptMetadata},
	{"AttemptOutputCap", testJobAttemptOutputCap},
	{"AttemptFinalizeRollback", testJobAttemptFinalizeRollback},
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
				if got.ID == 0 || got.Queue != tt.in.Queue || got.Kind != tt.in.Kind || got.MaxAttempts != tt.in.MaxAttempts {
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
	done := must(s.CompleteJob(ctx(t), store.CompleteOpts{JobID: j.ID, Output: []byte("ok")})).get(t)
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
	r := must(s.FailJob(ctx(t), store.FailOpts{JobID: j.ID, Error: "try later", RetryAt: &later})).get(t)
	wantState(t, r, store.JobStatePending)
	if !r.ScheduledAt.Equal(later) || r.LastError != "try later" || r.LeaseOwner != "" || r.LeaseExpiresAt != nil {
		t.Fatalf("retried job = %+v, want ScheduledAt %v, LastError set, no lease", r, later)
	}
	claimNone(t, s, "q")

	// Retry due now: claimable again with the next attempt number.
	j = enqueue(t, s, "q2")
	j = claimOne(t, s, "q2", "w1", time.Minute)
	due := time.Now().Add(-time.Second)
	must(s.FailJob(ctx(t), store.FailOpts{JobID: j.ID, Error: "e1", RetryAt: &due})).get(t)
	j2 := claimOne(t, s, "q2", "w2", time.Minute)
	if j2.ID != j.ID || j2.Attempt != 2 || j2.LeaseOwner != "w2" {
		t.Fatalf("reclaimed job = %+v, want job %d attempt 2 owned by w2", j2, j.ID)
	}
	// MaxAttempt forces failed even with RetryAt.
	f := must(s.FailJob(ctx(t), store.FailOpts{JobID: j.ID, Error: "e2", RetryAt: &due, MaxAttempt: true})).get(t)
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
	f := must(s.FailJob(ctx(t), store.FailOpts{JobID: j.ID, Error: "fatal"})).get(t)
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
		_, err := s.CompleteJob(ctx(t), store.CompleteOpts{JobID: j.ID})
		wantErr(t, err, store.ErrConflict)
	})
	t.Run("missing", func(t *testing.T) {
		_, err := s.CancelJob(ctx(t), 424242)
		wantErr(t, err, store.ErrNotFound)
	})
}

// Complete, Fail, and Cancel only act on live jobs; anything else is a state
// conflict.
func testJobFinishRequiresRunning(t *testing.T, s store.Store) {
	pending := enqueue(t, s, "q")
	enqueue(t, s, "done")
	completed := claimOne(t, s, "done", "w1", time.Minute)
	must(s.CompleteJob(ctx(t), store.CompleteOpts{JobID: completed.ID})).get(t)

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
		must(s.FailJob(ctx(t), store.FailOpts{JobID: j.ID, Error: "retry", RetryAt: &due})).get(t)
	}
	claimed := claimOne(t, s, "attempts", "w-limit", time.Minute)
	if claimed.ID != j.ID {
		t.Fatalf("claimed job %d, want %d", claimed.ID, j.ID)
	}
	must(s.CompleteJob(ctx(t), store.CompleteOpts{JobID: j.ID, Output: []byte("ok")})).get(t)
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
