package postkeep_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

func TestDeadLetters(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	c := newClient(t, db, postkeep.Options{Workers: 2, DisableRetention: true})
	var healthy atomic.Bool
	_ = postkeep.Register(c, "work", func(context.Context, args) error {
		if healthy.Load() {
			return nil
		}
		return errors.New("downstream down")
	})
	var ids []int64
	for range 2 {
		j, err := c.Enqueue(ctx, "work", args{}, postkeep.EnqueueOpts{MaxAttempts: 2})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, j.ID)
	}
	start(t, c)
	for _, id := range ids {
		waitState(t, db, id, store.JobStateFailed)
	}

	dead, err := c.ListDeadLetters(ctx, store.DeadLetterOpts{Queue: postkeep.DefaultQueue})
	if err != nil {
		t.Fatal(err)
	}
	gotIDs := make([]int64, len(dead))
	for i, d := range dead {
		gotIDs[i] = d.ID
		if d.Reason != store.DeadLetterReasonExhausted {
			t.Fatalf("job %d reason = %q, want exhausted", d.ID, d.Reason)
		}
		if d.LastError == "" {
			t.Fatalf("job %d missing last_error", d.ID)
		}
	}
	if !slices.Equal(gotIDs, []int64{ids[1], ids[0]}) {
		t.Fatalf("ListDeadLetters = %v, want %v newest first", gotIDs, []int64{ids[1], ids[0]})
	}

	healthy.Store(true)
	res, err := c.RequeueDeadLetters(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	if got := jobIDsOf(res.Requeued); !slices.Equal(got, ids) || len(res.Skipped) != 0 {
		t.Fatalf("RequeueDeadLetters = %+v, want %v requeued", res, ids)
	}
	for _, id := range ids {
		waitState(t, db, id, store.JobStateCompleted)
	}

	again, err := c.RequeueDeadLetters(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Requeued) != 0 || len(again.Skipped) != len(ids) {
		t.Fatalf("repeat RequeueDeadLetters = %+v, want all skipped", again)
	}
	for i, sk := range again.Skipped {
		if sk.ID != ids[i] || sk.Reason != store.RequeueSkipNotDead {
			t.Fatalf("skipped[%d] = %+v, want id %d no_longer_failed", i, sk, ids[i])
		}
	}
}

func TestRequeueDeadLettersInvalid(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{DisableRetention: true})
	tests := []struct {
		name string
		ids  []int64
	}{
		{"empty", nil},
		{"negative", []int64{-1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := c.RequeueDeadLetters(context.Background(), tt.ids)
			if !errors.Is(err, store.ErrInvalidRequeue) || !strings.HasPrefix(err.Error(), "postkeep: ") {
				t.Fatalf("err = %v, want postkeep: ... ErrInvalidRequeue", err)
			}
		})
	}
}

func jobIDsOf(js []store.Job) []int64 {
	out := make([]int64, len(js))
	for i, j := range js {
		out[i] = j.ID
	}
	return out
}
