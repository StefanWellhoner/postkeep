package postkeep_test

import (
	"context"
	"errors"
	"testing"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

func TestRecordAttemptNoOpOutsideEngine(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// Must not panic with a cancelled, non-engine context.
	postkeep.RecordAttempt(ctx, store.AttemptMeta{Output: []byte("x"), HTTPStatus: ptrInt(200)})
}

func TestRecordAttemptPersistsOnSuccessAndFailure(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})
	_ = postkeep.Register(c, "ok", func(ctx context.Context, _ args) error {
		// ResultFunc can see a cancelled context; the collector must still work.
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		postkeep.RecordAttempt(cctx, store.AttemptMeta{Output: []byte("yes"), HTTPStatus: ptrInt(201)})
		return nil
	})
	_ = postkeep.Register(c, "bad", func(ctx context.Context, _ args) error {
		postkeep.RecordAttempt(ctx, store.AttemptMeta{Output: []byte("no"), HTTPStatus: ptrInt(500)})
		return errors.New("boom")
	})
	start(t, c)

	okJob, _ := c.Enqueue(context.Background(), "ok", args{}, postkeep.EnqueueOpts{})
	waitState(t, db, okJob.ID, store.JobStateCompleted)
	as, err := db.ListAttempts(context.Background(), okJob.ID, 0)
	if err != nil || len(as) != 1 || string(as[0].Output) != "yes" ||
		as[0].HTTPStatus == nil || *as[0].HTTPStatus != 201 || as[0].Error != "" {
		t.Fatalf("success attempts = %+v err=%v", as, err)
	}

	badJob, _ := c.Enqueue(context.Background(), "bad", args{}, postkeep.EnqueueOpts{MaxAttempts: 1})
	waitState(t, db, badJob.ID, store.JobStateFailed)
	as, err = db.ListAttempts(context.Background(), badJob.ID, 0)
	if err != nil || len(as) != 1 || string(as[0].Output) != "no" ||
		as[0].HTTPStatus == nil || *as[0].HTTPStatus != 500 || as[0].Error != "boom" {
		t.Fatalf("failure attempts = %+v err=%v", as, err)
	}
}

func TestGenericWorkerLeavesHTTPStatusNull(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})
	_ = postkeep.Register(c, "plain", func(context.Context, args) error { return nil })
	start(t, c)
	j, _ := c.Enqueue(context.Background(), "plain", args{}, postkeep.EnqueueOpts{})
	waitState(t, db, j.ID, store.JobStateCompleted)
	as, err := db.ListAttempts(context.Background(), j.ID, 0)
	if err != nil || len(as) != 1 || as[0].HTTPStatus != nil || as[0].Output != nil || as[0].OutputTruncated {
		t.Fatalf("generic attempts = %+v err=%v", as, err)
	}
}

func ptrInt(v int) *int { return &v }
