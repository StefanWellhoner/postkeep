package drivertest

import (
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// Lease tests mostly drive expiry through RescueExpired's explicit now
// argument; the suite cannot control a driver's clock through store.Store.
var leaseCases = []testCase{
	{"ExtendByOwner", testLeaseExtend},
	{"ExtendByOtherWorkerConflicts", testLeaseExtendConflict},
	{"RescueExpired", testLeaseRescue},
	{"RescueExpiredAtMaxAttempts", testLeaseRescueAtMaxAttempts},
	{"RescueSkipsLiveLeases", testLeaseRescueSkipsLive},
	{"FinalizeRequiresLease", testJobFinalizeRequiresLease},
	{"StaleFinalizeAfterReclaim", testJobStaleFinalizeAfterReclaim},
}

func testLeaseExtend(t *testing.T, s store.Store) {
	enqueue(t, s, "q")
	j := claimOne(t, s, "q", "w1", time.Second)
	ext := must(s.ExtendLease(ctx(t), store.ExtendLeaseOpts{JobID: j.ID, WorkerID: "w1", Lease: time.Hour})).get(t)
	wantState(t, ext, store.JobStateRunning)
	if ext.LeaseOwner != "w1" || ext.LeaseExpiresAt == nil || !ext.LeaseExpiresAt.After(*j.LeaseExpiresAt) {
		t.Fatalf("extended job = %+v, want owner w1 and lease after %v", ext, j.LeaseExpiresAt)
	}
	if !ext.LeaseExpiresAt.After(time.Now().Add(30 * time.Minute)) {
		t.Fatalf("LeaseExpiresAt = %v, want ~1h from now", ext.LeaseExpiresAt)
	}
	if ext.Attempt != j.Attempt {
		t.Fatalf("ExtendLease changed Attempt %d -> %d", j.Attempt, ext.Attempt)
	}
	got := must(s.GetJob(ctx(t), j.ID)).get(t)
	if got.LeaseExpiresAt == nil || !got.LeaseExpiresAt.Equal(*ext.LeaseExpiresAt) {
		t.Fatalf("GetJob LeaseExpiresAt = %v, want %v", got.LeaseExpiresAt, ext.LeaseExpiresAt)
	}
}

func testLeaseExtendConflict(t *testing.T, s store.Store) {
	pending := enqueue(t, s, "pending")
	enqueue(t, s, "q")
	j := claimOne(t, s, "q", "w1", time.Minute)

	_, err := s.ExtendLease(ctx(t), store.ExtendLeaseOpts{JobID: j.ID, WorkerID: "intruder", Lease: time.Hour})
	wantErr(t, err, store.ErrConflict)
	if got := must(s.GetJob(ctx(t), j.ID)).get(t); got.LeaseOwner != "w1" || !got.LeaseExpiresAt.Equal(*j.LeaseExpiresAt) {
		t.Fatalf("rejected extend changed the lease: %+v", got)
	}
	_, err = s.ExtendLease(ctx(t), store.ExtendLeaseOpts{JobID: pending.ID, WorkerID: "w1", Lease: time.Hour})
	wantErr(t, err, store.ErrConflict)
	_, err = s.ExtendLease(ctx(t), store.ExtendLeaseOpts{JobID: 424242, WorkerID: "w1", Lease: time.Hour})
	wantErr(t, err, store.ErrNotFound)

	must(s.CompleteJob(ctx(t), heldComplete(j, store.AttemptMeta{}))).get(t)
	_, err = s.ExtendLease(ctx(t), store.ExtendLeaseOpts{JobID: j.ID, WorkerID: "w1", Lease: time.Hour})
	wantErr(t, err, store.ErrConflict)
}

func testLeaseRescue(t *testing.T, s store.Store) {
	enqueue(t, s, "q")
	// A real (short) expiry: rescued jobs are rescheduled at the rescue time,
	// so passing a future now would make them claimable only later.
	j := claimOne(t, s, "q", "w1", 20*time.Millisecond)
	time.Sleep(time.Until(*j.LeaseExpiresAt) + 10*time.Millisecond)

	n := must(s.RescueExpired(ctx(t), time.Now())).get(t)
	if n != 1 {
		t.Fatalf("RescueExpired = %d, want 1", n)
	}
	r := must(s.GetJob(ctx(t), j.ID)).get(t)
	wantState(t, r, store.JobStatePending)
	if r.LeaseOwner != "" || r.LeaseExpiresAt != nil {
		t.Fatalf("rescued job still leased: %+v", r)
	}
	if r.LastError != "lease expired" {
		t.Fatalf("LastError = %q, want %q", r.LastError, "lease expired")
	}
	as := must(s.ListAttempts(ctx(t), j.ID, 0)).get(t)
	if len(as) != 1 || as[0].Error != "lease expired" || as[0].Number != j.Attempt || as[0].HTTPStatus != nil || as[0].OutputTruncated || as[0].OutputOriginalSize != nil {
		t.Fatalf("attempts = %+v, want one lease expired at number %d with no HTTP metadata", as, j.Attempt)
	}
	// The dead worker can no longer extend or finish it.
	_, err := s.ExtendLease(ctx(t), store.ExtendLeaseOpts{JobID: j.ID, WorkerID: "w1", Lease: time.Minute})
	wantErr(t, err, store.ErrConflict)
	_, err = s.CompleteJob(ctx(t), heldComplete(j, store.AttemptMeta{}))
	wantErr(t, err, store.ErrConflict)

	// Rescued work is claimable again right away, as the next attempt.
	again := claimOne(t, s, "q", "w2", time.Minute)
	if again.ID != j.ID || again.Attempt != j.Attempt+1 || again.LeaseOwner != "w2" {
		t.Fatalf("reclaimed = %+v, want job %d attempt %d owned by w2", again, j.ID, j.Attempt+1)
	}
	// Nothing left to rescue at the same instant once re-leased.
	if n := must(s.RescueExpired(ctx(t), time.Now())).get(t); n != 0 {
		t.Fatalf("RescueExpired after reclaim = %d, want 0", n)
	}
}

func testLeaseRescueAtMaxAttempts(t *testing.T, s store.Store) {
	// MaxAttempts 1: the claim bumps Attempt to 1, so rescue must fail the job
	// (not reclaim). RescueExpired's count still includes failed jobs.
	j := must(s.EnqueueJob(ctx(t), store.NewJob{Queue: "q", Kind: "deliver", Args: []byte(`{}`), MaxAttempts: 1})).get(t)
	claimed := claimOne(t, s, "q", "w1", 20*time.Millisecond)
	if claimed.ID != j.ID || claimed.Attempt != 1 {
		t.Fatalf("claimed = %+v, want job %d attempt 1", claimed, j.ID)
	}
	time.Sleep(time.Until(*claimed.LeaseExpiresAt) + 10*time.Millisecond)

	n := must(s.RescueExpired(ctx(t), time.Now())).get(t)
	if n != 1 {
		t.Fatalf("RescueExpired = %d, want 1 (failed-at-max counts)", n)
	}
	r := must(s.GetJob(ctx(t), j.ID)).get(t)
	wantState(t, r, store.JobStateFailed)
	if r.LeaseOwner != "" || r.LeaseExpiresAt != nil {
		t.Fatalf("failed rescue still leased: %+v", r)
	}
	if r.LastError != "lease expired" {
		t.Fatalf("LastError = %q, want %q", r.LastError, "lease expired")
	}
	as := must(s.ListAttempts(ctx(t), j.ID, 0)).get(t)
	if len(as) != 1 || as[0].Error != "lease expired" || as[0].Number != 1 || as[0].HTTPStatus != nil {
		t.Fatalf("attempts = %+v, want one lease expired at number 1 with no HTTP metadata", as)
	}
	// Not reclaimable: nothing pending on the queue.
	claimNone(t, s, "q")
	if n := must(s.RescueExpired(ctx(t), time.Now())).get(t); n != 0 {
		t.Fatalf("RescueExpired after fail = %d, want 0", n)
	}
}

func testLeaseRescueSkipsLive(t *testing.T, s store.Store) {
	for range 3 {
		enqueue(t, s, "q")
	}
	short := claimOne(t, s, "q", "w1", time.Minute)
	long := claimOne(t, s, "q", "w2", time.Hour)
	pending := must(s.ListJobs(ctx(t), store.ListJobsOpts{State: store.JobStatePending})).get(t)
	if len(pending) != 1 {
		t.Fatalf("pending jobs = %v, want 1", jobIDs(pending))
	}

	if n := must(s.RescueExpired(ctx(t), time.Now())).get(t); n != 0 {
		t.Fatalf("RescueExpired(now) = %d, want 0 (leases still live)", n)
	}
	at := short.LeaseExpiresAt.Add(time.Second)
	if n := must(s.RescueExpired(ctx(t), at)).get(t); n != 1 {
		t.Fatalf("RescueExpired(after short lease) = %d, want 1", n)
	}
	wantState(t, must(s.GetJob(ctx(t), short.ID)).get(t), store.JobStatePending)
	wantState(t, must(s.GetJob(ctx(t), long.ID)).get(t), store.JobStateRunning)
	wantState(t, must(s.GetJob(ctx(t), pending[0].ID)).get(t), store.JobStatePending)
}

func testJobFinalizeRequiresLease(t *testing.T, s store.Store) {
	enqueue(t, s, "q")
	j := claimOne(t, s, "q", "w1", time.Minute)

	tests := []struct {
		name string
		call func() error
	}{
		{"complete other worker", func() error {
			_, err := s.CompleteJob(ctx(t), store.CompleteOpts{JobID: j.ID, WorkerID: "w2", Attempt: j.Attempt, Output: []byte("intruder")})
			return err
		}},
		{"complete wrong attempt", func() error {
			_, err := s.CompleteJob(ctx(t), store.CompleteOpts{JobID: j.ID, WorkerID: "w1", Attempt: j.Attempt + 1, Output: []byte("stale-attempt")})
			return err
		}},
		{"fail other worker", func() error {
			_, err := s.FailJob(ctx(t), store.FailOpts{JobID: j.ID, WorkerID: "w2", Attempt: j.Attempt, Error: "intruder", MaxAttempt: true})
			return err
		}},
		{"retry wrong attempt", func() error {
			due := time.Now()
			_, err := s.FailJob(ctx(t), store.FailOpts{JobID: j.ID, WorkerID: "w1", Attempt: j.Attempt + 1, Error: "stale-retry", RetryAt: &due})
			return err
		}},
		{"complete zero opts", func() error {
			_, err := s.CompleteJob(ctx(t), store.CompleteOpts{JobID: j.ID})
			return err
		}},
		{"fail zero opts", func() error {
			_, err := s.FailJob(ctx(t), store.FailOpts{JobID: j.ID, Error: "zero"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantErr(t, tt.call(), store.ErrConflict)
			got := must(s.GetJob(ctx(t), j.ID)).get(t)
			wantState(t, got, store.JobStateRunning)
			if got.LeaseOwner != "w1" || got.Attempt != j.Attempt {
				t.Fatalf("rejected finish changed the lease: %+v", got)
			}
			if as := must(s.ListAttempts(ctx(t), j.ID, 0)).get(t); len(as) != 0 {
				t.Fatalf("rejected finish recorded attempts: %+v", as)
			}
		})
	}

	done := must(s.CompleteJob(ctx(t), heldComplete(j, store.AttemptMeta{Output: []byte("ok")}))).get(t)
	wantState(t, done, store.JobStateCompleted)
	as := must(s.ListAttempts(ctx(t), j.ID, 0)).get(t)
	if len(as) != 1 || string(as[0].Output) != "ok" {
		t.Fatalf("attempts = %+v, want the owner's result", as)
	}
}

func testJobStaleFinalizeAfterReclaim(t *testing.T, s store.Store) {
	enqueue(t, s, "q")
	// Short real expiry: RescueExpired reschedules at the now we pass, so a
	// future now would leave the job unclaimable (see testLeaseRescue).
	stale := claimOne(t, s, "q", "w1", 20*time.Millisecond)
	time.Sleep(time.Until(*stale.LeaseExpiresAt) + 10*time.Millisecond)

	n := must(s.RescueExpired(ctx(t), time.Now())).get(t)
	if n != 1 {
		t.Fatalf("RescueExpired = %d, want 1", n)
	}
	owner := claimOne(t, s, "q", "w2", time.Minute)
	if owner.ID != stale.ID || owner.Attempt != stale.Attempt+1 || owner.LeaseOwner != "w2" {
		t.Fatalf("reclaimed = %+v, want job %d attempt %d owned by w2", owner, stale.ID, stale.Attempt+1)
	}

	_, err := s.CompleteJob(ctx(t), heldComplete(stale, store.AttemptMeta{Output: []byte("stale")}))
	wantErr(t, err, store.ErrConflict)
	due := time.Now()
	_, err = s.FailJob(ctx(t), failRetry(stale, "stale-retry", due))
	wantErr(t, err, store.ErrConflict)

	got := must(s.GetJob(ctx(t), owner.ID)).get(t)
	wantState(t, got, store.JobStateRunning)
	if got.LeaseOwner != "w2" || got.Attempt != owner.Attempt {
		t.Fatalf("stale finalize changed the new owner's lease: %+v", got)
	}
	as := must(s.ListAttempts(ctx(t), owner.ID, 0)).get(t)
	if len(as) != 1 || as[0].Error != "lease expired" || as[0].Number != stale.Attempt {
		t.Fatalf("attempts after stale finalize = %+v, want only the rescue row", as)
	}

	done := must(s.CompleteJob(ctx(t), heldComplete(owner, store.AttemptMeta{Output: []byte("owner")}))).get(t)
	wantState(t, done, store.JobStateCompleted)
	as = must(s.ListAttempts(ctx(t), owner.ID, 0)).get(t)
	if len(as) != 2 || as[0].Error != "lease expired" || string(as[1].Output) != "owner" || as[1].Error != "" {
		t.Fatalf("attempts = %+v, want rescue then the new owner's result", as)
	}
}
