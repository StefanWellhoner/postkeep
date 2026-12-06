package drivertest

import (
	"bytes"
	"fmt"
	"sync"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// duplicateCases cover redelivery suppression (ADR-0007): a non-empty
// (Source, Endpoint, DedupeKey) that matches a live event folds into it.
var duplicateCases = []testCase{
	{"SequentialRedelivery", testDuplicateSequential},
	{"ConcurrentSameKey", testDuplicateConcurrent},
	{"EmptyKeyNeverCoalesced", testDuplicateEmptyKey},
	{"KeyScopedToSourceAndEndpoint", testDuplicateScope},
	{"RedeliveryAfterPurgeIsNew", testDuplicateAfterPurge},
}

// ingestLike mirrors postkeep.Client.Ingest: insert the event and, only when
// it is new, enqueue one job for it, all in one transaction.
func ingestLike(t *testing.T, s store.Store, in store.NewEvent) (store.Event, bool, error) {
	t.Helper()
	var (
		ev      store.Event
		created bool
	)
	err := s.WithTx(ctx(t), func(tx store.Store) error {
		var err error
		if ev, err = tx.InsertEvent(ctx(t), in); err != nil {
			return err
		}
		if ev.DuplicateCount > 0 {
			return nil
		}
		id := ev.ID
		if _, err = tx.EnqueueJob(ctx(t), store.NewJob{Queue: "dup", Kind: "deliver", EventID: &id, MaxAttempts: 1}); err != nil {
			return err
		}
		created = true
		return nil
	})
	return ev, created, err
}

func countJobs(t *testing.T, s store.Store) int {
	t.Helper()
	return len(must(s.ListJobs(ctx(t), store.ListJobsOpts{Limit: 500})).get(t))
}

func countEvents(t *testing.T, s store.Store) int64 {
	t.Helper()
	return must(s.CountEvents(ctx(t), time.Time{})).get(t)
}

func testDuplicateSequential(t *testing.T, s store.Store) {
	in := newEvent("orders")
	in.DedupeKey = "delivery-1"
	in.Headers = map[string]string{"X-Try": "1"}
	first, created, err := ingestLike(t, s, in)
	if err != nil || !created || first.DuplicateCount != 0 {
		t.Fatalf("first delivery: created=%v count=%d err=%v", created, first.DuplicateCount, err)
	}

	redelivery := in
	redelivery.Body = []byte(`{"ok":"second"}`)
	redelivery.Headers = map[string]string{"X-Try": "2"}
	for want := 1; want <= 2; want++ {
		got, created, err := ingestLike(t, s, redelivery)
		if err != nil {
			t.Fatalf("redelivery %d: %v", want, err)
		}
		if created || got.ID != first.ID || got.DuplicateCount != want {
			t.Fatalf("redelivery %d: created=%v id=%d count=%d, want id=%d count=%d",
				want, created, got.ID, got.DuplicateCount, first.ID, want)
		}
		if !bytes.Equal(got.Body, in.Body) || got.Headers["X-Try"] != "1" {
			t.Fatalf("redelivery %d returned body %q headers %v, want the original", want, got.Body, got.Headers)
		}
	}

	stored := must(s.GetEvent(ctx(t), first.ID)).get(t)
	if stored.DuplicateCount != 2 || !bytes.Equal(stored.Body, in.Body) || stored.Headers["X-Try"] != "1" {
		t.Fatalf("stored event = count %d body %q headers %v, want count 2 and the original payload",
			stored.DuplicateCount, stored.Body, stored.Headers)
	}
	listed := must(s.ListEvents(ctx(t), store.ListEventsOpts{Limit: 10})).get(t)
	if len(listed) != 1 || listed[0].DuplicateCount != 2 {
		t.Fatalf("ListEvents = %+v, want one event with DuplicateCount 2", listed)
	}
	if n := countEvents(t, s); n != 1 {
		t.Fatalf("events = %d, want 1", n)
	}
	if n := countJobs(t, s); n != 1 {
		t.Fatalf("jobs = %d, want 1", n)
	}
}

func testDuplicateConcurrent(t *testing.T, s store.Store) {
	const n = 8
	in := newEvent("orders")
	in.DedupeKey = "race"
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		ids     = map[int64]int{}
		created int
		errs    []error
	)
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			ev, c, err := ingestLike(t, s, in)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Errorf("delivery %d: %w", i, err))
				return
			}
			ids[ev.ID]++
			if c {
				created++
			}
		}()
	}
	close(start)
	wg.Wait()
	for _, err := range errs {
		t.Error(err)
	}
	if t.Failed() {
		return
	}
	if len(ids) != 1 || created != 1 {
		t.Fatalf("event ids = %v, created = %d; want one id and one creator", ids, created)
	}
	for id := range ids {
		if got := must(s.GetEvent(ctx(t), id)).get(t); got.DuplicateCount != n-1 {
			t.Fatalf("DuplicateCount = %d, want %d", got.DuplicateCount, n-1)
		}
	}
	if c := countEvents(t, s); c != 1 {
		t.Fatalf("events = %d, want 1", c)
	}
	if c := countJobs(t, s); c != 1 {
		t.Fatalf("jobs = %d, want 1", c)
	}
}

func testDuplicateEmptyKey(t *testing.T, s store.Store) {
	in := newEvent("orders")
	seen := map[int64]bool{}
	for i := range 3 {
		ev, created, err := ingestLike(t, s, in)
		if err != nil || !created || ev.DuplicateCount != 0 || seen[ev.ID] {
			t.Fatalf("delivery %d: id=%d created=%v count=%d err=%v", i, ev.ID, created, ev.DuplicateCount, err)
		}
		seen[ev.ID] = true
	}
	if n := countJobs(t, s); n != 3 {
		t.Fatalf("jobs = %d, want 3", n)
	}
}

func testDuplicateScope(t *testing.T, s store.Store) {
	a := newEvent("orders")
	a.DedupeKey = "shared"
	b := newEvent("refunds")
	b.DedupeKey = "shared"
	c := newEvent("orders")
	c.Source = "cli"
	c.DedupeKey = "shared"
	ids := map[int64]bool{}
	for _, in := range []store.NewEvent{a, b, c} {
		ev, created, err := ingestLike(t, s, in)
		if err != nil || !created || ev.DuplicateCount != 0 {
			t.Fatalf("%s/%s: created=%v count=%d err=%v", in.Source, in.Endpoint, created, ev.DuplicateCount, err)
		}
		ids[ev.ID] = true
	}
	if len(ids) != 3 {
		t.Fatalf("got %d distinct events, want 3", len(ids))
	}
}

func testDuplicateAfterPurge(t *testing.T, s store.Store) {
	in := newEvent("orders")
	in.DedupeKey = "purged"
	in.CreatedAt = base.Add(-48 * time.Hour)
	old := must(s.InsertEvent(ctx(t), in)).get(t)
	if n := must(s.PurgeOlderThan(ctx(t), base.Add(-24*time.Hour))).get(t); n != 1 {
		t.Fatalf("purged %d events, want 1", n)
	}
	in.CreatedAt = base
	ev, created, err := ingestLike(t, s, in)
	// SQLite may reuse the purged rowid, so compare timestamps, not IDs.
	if err != nil || !created || ev.DuplicateCount != 0 || !ev.CreatedAt.Equal(base) {
		t.Fatalf("after purge: id=%d (old %d) created=%v count=%d at=%v err=%v",
			ev.ID, old.ID, created, ev.DuplicateCount, ev.CreatedAt, err)
	}
}
