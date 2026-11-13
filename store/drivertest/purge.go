package drivertest

import (
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

var purgeCases = []testCase{
	{"KeepsEventsWithLiveJobs", testPurgeKeepsLiveWork},
	{"CutoffIsExclusive", testPurgeCutoffExclusive},
}

func testPurgeKeepsLiveWork(t *testing.T, s store.Store) {
	old := base.Add(-48 * time.Hour)
	cutoff := base.Add(-24 * time.Hour)
	insert := func(endpoint string, at time.Time) store.Event {
		in := newEvent(endpoint)
		in.CreatedAt = at
		return must(s.InsertEvent(ctx(t), in)).get(t)
	}
	withJob := func(e store.Event, queue string) store.Job {
		return must(s.EnqueueJob(ctx(t), store.NewJob{Queue: queue, Kind: "deliver", EventID: &e.ID, MaxAttempts: 1})).get(t)
	}

	// Purged: old with no jobs, old with only finished jobs.
	oldBare := insert("old-bare", old)
	oldCompleted := insert("old-completed", old)
	withJob(oldCompleted, "q-complete")
	j := claimOne(t, s, "q-complete", "w1", time.Minute)
	must(s.CompleteJob(ctx(t), heldComplete(j, store.AttemptMeta{}))).get(t)
	oldFailed := insert("old-failed", old)
	withJob(oldFailed, "q-fail")
	j = claimOne(t, s, "q-fail", "w1", time.Minute)
	must(s.FailJob(ctx(t), heldFail(j, "boom", store.AttemptMeta{}))).get(t)
	oldCancelled := insert("old-cancelled", old)
	must(s.CancelJob(ctx(t), withJob(oldCancelled, "q-cancel").ID)).get(t)

	// Kept: old with pending or running jobs, and anything newer than cutoff.
	oldPending := insert("old-pending", old)
	pendingJob := withJob(oldPending, "q-pending")
	oldRunning := insert("old-running", old)
	withJob(oldRunning, "q-running")
	runningJob := claimOne(t, s, "q-running", "w1", time.Hour)
	oldMixed := insert("old-mixed", old) // one finished + one live job
	withJob(oldMixed, "q-mixed")
	mj := claimOne(t, s, "q-mixed", "w1", time.Minute)
	must(s.CompleteJob(ctx(t), heldComplete(mj, store.AttemptMeta{}))).get(t)
	withJob(oldMixed, "q-mixed")
	recent := insert("recent", base)

	n := must(s.PurgeOlderThan(ctx(t), cutoff)).get(t)
	if n != 4 {
		t.Fatalf("PurgeOlderThan removed %d events, want 4", n)
	}
	for _, e := range []store.Event{oldBare, oldCompleted, oldFailed, oldCancelled} {
		_, err := s.GetEvent(ctx(t), e.ID)
		wantErr(t, err, store.ErrNotFound)
		if js := must(s.ListJobsByEvent(ctx(t), e.ID, 0)).get(t); len(js) != 0 {
			t.Fatalf("purged event %d (%s) still has jobs %v", e.ID, e.Endpoint, jobIDs(js))
		}
	}
	for _, e := range []store.Event{oldPending, oldRunning, oldMixed, recent} {
		if _, err := s.GetEvent(ctx(t), e.ID); err != nil {
			t.Fatalf("event %d (%s) should be kept: %v", e.ID, e.Endpoint, err)
		}
	}
	wantState(t, must(s.GetJob(ctx(t), pendingJob.ID)).get(t), store.JobStatePending)
	wantState(t, must(s.GetJob(ctx(t), runningJob.ID)).get(t), store.JobStateRunning)
	if js := must(s.ListJobsByEvent(ctx(t), oldMixed.ID, 0)).get(t); len(js) != 2 {
		t.Fatalf("kept event %d has %d jobs, want 2", oldMixed.ID, len(js))
	}

	// Once the live work finishes, the next purge takes the event.
	must(s.CompleteJob(ctx(t), heldComplete(runningJob, store.AttemptMeta{}))).get(t)
	if n := must(s.PurgeOlderThan(ctx(t), cutoff)).get(t); n != 1 {
		t.Fatalf("second PurgeOlderThan removed %d events, want 1", n)
	}
	_, err := s.GetEvent(ctx(t), oldRunning.ID)
	wantErr(t, err, store.ErrNotFound)
}

func testPurgeCutoffExclusive(t *testing.T, s store.Store) {
	in := newEvent("edge")
	in.CreatedAt = base
	e := must(s.InsertEvent(ctx(t), in)).get(t)
	if n := must(s.PurgeOlderThan(ctx(t), base)).get(t); n != 0 {
		t.Fatalf("PurgeOlderThan(CreatedAt) removed %d, want 0 (strictly before)", n)
	}
	if n := must(s.PurgeOlderThan(ctx(t), base.Add(time.Second))).get(t); n != 1 {
		t.Fatalf("PurgeOlderThan(CreatedAt+1s) removed %d, want 1", n)
	}
	_, err := s.GetEvent(ctx(t), e.ID)
	wantErr(t, err, store.ErrNotFound)
}
