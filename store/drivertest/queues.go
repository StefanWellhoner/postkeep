package drivertest

import (
	"errors"
	"slices"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

var queueCases = []testCase{
	{"EnsureIsIdempotent", testQueueEnsure},
	{"GetMissingIsNotFound", testQueueGetMissing},
	{"ListKeysetCursor", testQueueListCursor},
	{"PauseBlocksClaimResumeUnblocks", testQueuePauseResume},
	{"PauseUnknownIsNotFound", testQueuePauseUnknown},
	{"EnqueueCreatesQueue", testQueueCreatedByEnqueue},
}

func testQueueEnsure(t *testing.T, s store.Store) {
	a := must(s.EnsureQueue(ctx(t), "default")).get(t)
	if a.ID == 0 || a.Name != "default" || a.Paused {
		t.Fatalf("EnsureQueue = %+v, want new unpaused queue named default", a)
	}
	b := must(s.EnsureQueue(ctx(t), "default")).get(t)
	if b.ID != a.ID {
		t.Fatalf("second EnsureQueue ID = %d, want %d", b.ID, a.ID)
	}
	got := must(s.GetQueue(ctx(t), a.ID)).get(t)
	if got.Name != "default" || got.Paused {
		t.Fatalf("GetQueue = %+v", got)
	}
	// EnsureQueue must not clear a pause.
	must(s.PauseQueue(ctx(t), "default")).get(t)
	if c := must(s.EnsureQueue(ctx(t), "default")).get(t); !c.Paused || c.ID != a.ID {
		t.Fatalf("EnsureQueue on paused queue = %+v, want same ID still paused", c)
	}
}

func testQueueGetMissing(t *testing.T, s store.Store) {
	_, err := s.GetQueue(ctx(t), 424242)
	wantErr(t, err, store.ErrNotFound)
}

func testQueueListCursor(t *testing.T, s store.Store) {
	names := []string{"email", "alpha", "zeta", "beta", "delta"}
	for _, n := range names {
		must(s.EnsureQueue(ctx(t), n)).get(t)
	}
	want := slices.Clone(names)
	slices.Sort(want)
	for _, limit := range []int{1, 2, 100} {
		var got []string
		var cur *store.QueueCursor
		for page := 0; ; page++ {
			if page > len(want)+1 {
				t.Fatalf("limit %d: pagination did not terminate; got %v", limit, got)
			}
			qs := must(s.ListQueues(ctx(t), store.ListQueuesOpts{After: cur, Limit: limit})).get(t)
			if len(qs) > limit {
				t.Fatalf("limit %d: page has %d queues", limit, len(qs))
			}
			if len(qs) == 0 {
				break
			}
			got = append(got, queueNames(qs)...)
			last := qs[len(qs)-1]
			cur = &store.QueueCursor{Name: last.Name, ID: last.ID}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("limit %d: paged names = %v, want %v", limit, got, want)
		}
	}
}

func testQueuePauseResume(t *testing.T, s store.Store) {
	j := enqueue(t, s, "pausable")
	enqueue(t, s, "other")

	q := must(s.PauseQueue(ctx(t), "pausable")).get(t)
	if !q.Paused {
		t.Fatalf("PauseQueue returned %+v, want Paused", q)
	}
	_, err := s.ClaimJobs(ctx(t), store.ClaimOpts{Queue: "pausable", WorkerID: "w1", Lease: time.Minute})
	wantErr(t, err, store.ErrQueuePaused)
	// Pausing one queue leaves the others claimable.
	claimOne(t, s, "other", "w1", time.Minute)
	wantState(t, must(s.GetJob(ctx(t), j.ID)).get(t), store.JobStatePending)
	// Pausing twice is harmless.
	if q := must(s.PauseQueue(ctx(t), "pausable")).get(t); !q.Paused {
		t.Fatalf("second PauseQueue returned %+v", q)
	}

	q = must(s.ResumeQueue(ctx(t), "pausable")).get(t)
	if q.Paused {
		t.Fatalf("ResumeQueue returned %+v, want not paused", q)
	}
	if got := claimOne(t, s, "pausable", "w1", time.Minute); got.ID != j.ID {
		t.Fatalf("claimed job %d after resume, want %d", got.ID, j.ID)
	}
}

func testQueuePauseUnknown(t *testing.T, s store.Store) {
	for name, fn := range map[string]func() (store.Queue, error){
		"pause":  func() (store.Queue, error) { return s.PauseQueue(ctx(t), "nope") },
		"resume": func() (store.Queue, error) { return s.ResumeQueue(ctx(t), "nope") },
	} {
		if _, err := fn(); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s unknown queue: error = %v, want ErrNotFound", name, err)
		}
	}
}

func testQueueCreatedByEnqueue(t *testing.T, s store.Store) {
	enqueue(t, s, "implicit")
	qs := must(s.ListQueues(ctx(t), store.ListQueuesOpts{})).get(t)
	if !slices.Equal(queueNames(qs), []string{"implicit"}) {
		t.Fatalf("queues after enqueue = %v, want [implicit]", queueNames(qs))
	}
}
