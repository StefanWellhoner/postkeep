package drivertest

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

var eventCases = []testCase{
	{"EmptyStoreListsNothing", testEventsEmpty},
	{"InsertGetRoundTrip", testEventRoundTrip},
	{"InsertDefaultsCreatedAt", testEventDefaultCreatedAt},
	{"GetMissingIsNotFound", testEventGetMissing},
	{"DedupeKeyStoredWithoutSuppress", testEventDedupeNoSuppress},
	{"ListKeysetCursor", testEventListCursor},
	{"CountEvents", testEventCounts},
	{"ListOmitsBody", testEventListOmitsBody},
}

func testEventsEmpty(t *testing.T, s store.Store) {
	es := must(s.ListEvents(ctx(t), store.ListEventsOpts{})).get(t)
	if len(es) != 0 {
		t.Fatalf("ListEvents on empty store = %v, want none", eventIDs(es))
	}
	js := must(s.ListJobs(ctx(t), store.ListJobsOpts{})).get(t)
	if len(js) != 0 {
		t.Fatalf("ListJobs on empty store = %v, want none", jobIDs(js))
	}
	qs := must(s.ListQueues(ctx(t), store.ListQueuesOpts{})).get(t)
	if len(qs) != 0 {
		t.Fatalf("ListQueues on empty store = %v, want none", queueNames(qs))
	}
}

func testEventRoundTrip(t *testing.T, s store.Store) {
	tests := []struct {
		name string
		in   store.NewEvent
	}{
		{"full", store.NewEvent{
			Source:      "webhook",
			Endpoint:    "github",
			ContentType: "application/json",
			Headers:     map[string]string{"X-Event": "push", "X-Multi": "a, b"},
			Body:        []byte(`{"ref":"main"}`),
			DedupeKey:   "delivery-1",
			CreatedAt:   base,
		}},
		{"minimal", store.NewEvent{Source: "webhook", Endpoint: "bare", CreatedAt: base.Add(time.Second)}},
		{"binary body", store.NewEvent{Source: "webhook", Endpoint: "bin", Body: []byte{0, 1, 2, 0xff}, CreatedAt: base.Add(2 * time.Second)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := must(s.InsertEvent(ctx(t), tt.in)).get(t)
			if got.ID == 0 {
				t.Fatal("InsertEvent returned ID 0")
			}
			checkEvent(t, got, tt.in)
			checkEvent(t, must(s.GetEvent(ctx(t), got.ID)).get(t), tt.in)
		})
	}
}

func checkEvent(t *testing.T, got store.Event, want store.NewEvent) {
	t.Helper()
	if got.Source != want.Source || got.Endpoint != want.Endpoint || got.ContentType != want.ContentType || got.DedupeKey != want.DedupeKey {
		t.Fatalf("event %d = %+v, want fields of %+v", got.ID, got, want)
	}
	if !sameHeaders(got.Headers, want.Headers) {
		t.Fatalf("event %d headers = %v, want %v", got.ID, got.Headers, want.Headers)
	}
	if !sameBytes(got.Body, want.Body) {
		t.Fatalf("event %d body = %q, want %q", got.ID, got.Body, want.Body)
	}
	if !got.CreatedAt.Equal(want.CreatedAt) {
		t.Fatalf("event %d CreatedAt = %v, want %v", got.ID, got.CreatedAt, want.CreatedAt)
	}
}

func testEventDefaultCreatedAt(t *testing.T, s store.Store) {
	before := time.Now().Add(-time.Minute)
	e := must(s.InsertEvent(ctx(t), newEvent("now"))).get(t)
	after := time.Now().Add(time.Minute)
	if e.CreatedAt.Before(before) || e.CreatedAt.After(after) {
		t.Fatalf("CreatedAt = %v, want close to now", e.CreatedAt)
	}
}

func testEventGetMissing(t *testing.T, s store.Store) {
	_, err := s.GetEvent(ctx(t), 424242)
	wantErr(t, err, store.ErrNotFound)
}

// Dedupe is storage only until a later ticket adds suppression: two events
// with the same key must both insert and keep the key.
func testEventDedupeNoSuppress(t *testing.T, s store.Store) {
	in := newEvent("dedupe")
	in.DedupeKey = "same-key"
	a := must(s.InsertEvent(ctx(t), in)).get(t)
	b := must(s.InsertEvent(ctx(t), in)).get(t)
	if a.ID == b.ID {
		t.Fatalf("both inserts returned ID %d, want distinct events", a.ID)
	}
	for _, id := range []int64{a.ID, b.ID} {
		if got := must(s.GetEvent(ctx(t), id)).get(t); got.DedupeKey != "same-key" {
			t.Fatalf("event %d DedupeKey = %q, want %q", id, got.DedupeKey, "same-key")
		}
	}
}

func testEventListCursor(t *testing.T, s store.Store) {
	// Five distinct timestamps plus two events sharing one, to exercise the ID
	// tiebreak. Inserted out of order on purpose.
	offsets := []time.Duration{3, 0, 4, 1, 2, 2, 5}
	var all []store.Event
	for i, off := range offsets {
		in := newEvent("list")
		in.DedupeKey = string(rune('a' + i))
		in.CreatedAt = base.Add(off * time.Second)
		all = append(all, must(s.InsertEvent(ctx(t), in)).get(t))
	}
	slices.SortFunc(all, func(a, b store.Event) int { // newest first
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return cmp64(b.ID, a.ID)
	})
	want := eventIDs(all)

	for _, limit := range []int{1, 2, 3, 100} {
		t.Run("limit="+strconv.Itoa(limit), func(t *testing.T) {
			var got []int64
			var cur *store.EventCursor
			for page := 0; ; page++ {
				if page > len(want)+1 {
					t.Fatalf("pagination did not terminate; got %v", got)
				}
				es := must(s.ListEvents(ctx(t), store.ListEventsOpts{Before: cur, Limit: limit})).get(t)
				if len(es) > limit {
					t.Fatalf("page has %d events, limit %d", len(es), limit)
				}
				if len(es) == 0 {
					break
				}
				got = append(got, eventIDs(es)...)
				last := es[len(es)-1]
				cur = &store.EventCursor{CreatedAt: last.CreatedAt, ID: last.ID}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("paged IDs = %v, want %v", got, want)
			}
		})
	}
}

func cmp64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func testEventCounts(t *testing.T, s store.Store) {
	if n := must(s.CountEvents(ctx(t), time.Time{})).get(t); n != 0 {
		t.Fatalf("empty CountEvents = %d, want 0", n)
	}
	for i, off := range []time.Duration{0, time.Hour, 2 * time.Hour} {
		in := newEvent("count")
		in.DedupeKey = string(rune('a' + i))
		in.CreatedAt = base.Add(off)
		must(s.InsertEvent(ctx(t), in)).get(t)
	}
	if n := must(s.CountEvents(ctx(t), time.Time{})).get(t); n != 3 {
		t.Fatalf("CountEvents(all) = %d, want 3", n)
	}
	if n := must(s.CountEvents(ctx(t), base.Add(time.Hour))).get(t); n != 2 {
		t.Fatalf("CountEvents(since base+1h) = %d, want 2", n)
	}
	if n := must(s.CountEvents(ctx(t), base.Add(3*time.Hour))).get(t); n != 0 {
		t.Fatalf("CountEvents(since after all) = %d, want 0", n)
	}
}

func testEventListOmitsBody(t *testing.T, s store.Store) {
	in := newEvent("omit-body")
	in.Body = []byte(`{"secret":"payload"}`)
	in.Headers = map[string]string{"X-Test": "1"}
	got := must(s.InsertEvent(ctx(t), in)).get(t)
	if !sameBytes(got.Body, in.Body) {
		t.Fatalf("InsertEvent dropped the body")
	}
	listed := must(s.ListEvents(ctx(t), store.ListEventsOpts{Limit: 10})).get(t)
	var found *store.Event
	for i := range listed {
		if listed[i].ID == got.ID {
			found = &listed[i]
			break
		}
	}
	if found == nil {
		t.Fatal("ListEvents did not return the event")
	}
	if len(found.Body) != 0 {
		t.Fatalf("ListEvents body = %q, want empty", found.Body)
	}
	if !sameHeaders(found.Headers, in.Headers) {
		t.Fatalf("ListEvents headers = %v, want %v", found.Headers, in.Headers)
	}
	loaded := must(s.GetEvent(ctx(t), got.ID)).get(t)
	if !sameBytes(loaded.Body, in.Body) {
		t.Fatalf("GetEvent body = %q, want %q", loaded.Body, in.Body)
	}
}
