package drivertest

import (
	"errors"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

var txCases = []testCase{
	{"Commit", testTxCommit},
	{"RollbackOnError", testTxRollback},
	{"ReadYourWrites", testTxReadYourWrites},
}

var errRollback = errors.New("drivertest: rollback")

func testTxCommit(t *testing.T, s store.Store) {
	var e store.Event
	var j store.Job
	err := s.WithTx(ctx(t), func(tx store.Store) error {
		var err error
		if e, err = tx.InsertEvent(ctx(t), newEvent("tx")); err != nil {
			return err
		}
		j, err = tx.EnqueueJob(ctx(t), store.NewJob{Queue: "tx", Kind: "k", EventID: &e.ID, MaxAttempts: 1})
		return err
	})
	if err != nil {
		t.Fatalf("WithTx: %v", err)
	}
	must(s.GetEvent(ctx(t), e.ID)).get(t)
	if got := must(s.GetJob(ctx(t), j.ID)).get(t); got.EventID == nil || *got.EventID != e.ID {
		t.Fatalf("committed job = %+v, want EventID %d", got, e.ID)
	}
	claimOne(t, s, "tx", "w1", time.Minute)
}

func testTxRollback(t *testing.T, s store.Store) {
	before := enqueue(t, s, "tx")
	var e store.Event
	var j store.Job
	err := s.WithTx(ctx(t), func(tx store.Store) error {
		var err error
		if e, err = tx.InsertEvent(ctx(t), newEvent("tx")); err != nil {
			return err
		}
		if j, err = tx.EnqueueJob(ctx(t), store.NewJob{Queue: "tx-new", Kind: "k", MaxAttempts: 1}); err != nil {
			return err
		}
		if _, err = tx.CancelJob(ctx(t), before.ID); err != nil {
			return err
		}
		if _, err = tx.PauseQueue(ctx(t), "tx"); err != nil {
			return err
		}
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		t.Fatalf("WithTx error = %v, want the callback's error", err)
	}
	_, err = s.GetEvent(ctx(t), e.ID)
	wantErr(t, err, store.ErrNotFound)
	_, err = s.GetJob(ctx(t), j.ID)
	wantErr(t, err, store.ErrNotFound)
	if es := must(s.ListEvents(ctx(t), store.ListEventsOpts{})).get(t); len(es) != 0 {
		t.Fatalf("rolled-back events visible: %v", eventIDs(es))
	}
	// Changes to pre-existing rows are undone too.
	wantState(t, must(s.GetJob(ctx(t), before.ID)).get(t), store.JobStatePending)
	if got := claimOne(t, s, "tx", "w1", time.Minute); got.ID != before.ID {
		t.Fatalf("claimed %d, want %d (queue must not stay paused)", got.ID, before.ID)
	}
}

func testTxReadYourWrites(t *testing.T, s store.Store) {
	err := s.WithTx(ctx(t), func(tx store.Store) error {
		e, err := tx.InsertEvent(ctx(t), newEvent("ryw"))
		if err != nil {
			return err
		}
		got, err := tx.GetEvent(ctx(t), e.ID)
		if err != nil {
			return err
		}
		if got.ID != e.ID {
			t.Errorf("GetEvent in tx = %d, want %d", got.ID, e.ID)
		}
		if _, err := tx.EnqueueJob(ctx(t), store.NewJob{Queue: "ryw", Kind: "k", EventID: &e.ID, MaxAttempts: 1}); err != nil {
			return err
		}
		js, err := tx.ListJobsByEvent(ctx(t), e.ID, 0)
		if err != nil {
			return err
		}
		if len(js) != 1 {
			t.Errorf("ListJobsByEvent in tx = %v, want 1 job", jobIDs(js))
		}
		claimed, err := tx.ClaimJobs(ctx(t), store.ClaimOpts{Queue: "ryw", WorkerID: "w1", Lease: time.Minute})
		if err != nil {
			return err
		}
		if len(claimed) != 1 {
			t.Errorf("ClaimJobs in tx = %v, want 1 job", jobIDs(claimed))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WithTx: %v", err)
	}
	if js := must(s.ListJobs(ctx(t), store.ListJobsOpts{State: store.JobStateRunning})).get(t); len(js) != 1 {
		t.Fatalf("running jobs after commit = %v, want 1", jobIDs(js))
	}
}
