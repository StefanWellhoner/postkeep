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
	{"RescueSkipsLiveLeases", testLeaseRescueSkipsLive},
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

	must(s.CompleteJob(ctx(t), store.CompleteOpts{JobID: j.ID})).get(t)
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
	// The dead worker can no longer extend or finish it.
	_, err := s.ExtendLease(ctx(t), store.ExtendLeaseOpts{JobID: j.ID, WorkerID: "w1", Lease: time.Minute})
	wantErr(t, err, store.ErrConflict)
	_, err = s.CompleteJob(ctx(t), store.CompleteOpts{JobID: j.ID})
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
