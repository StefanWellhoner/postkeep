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
	{"ListKeysetCursor", testEventListCursor},
	{"CountEvents", testEventCounts},
	{"ListOmitsBody", testEventListOmitsBody},
	{"ListAndCountFilters", testEventListFilters},
	{"ListAndCountSourceFilter", testEventListSourceFilter},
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

func testEventListFilters(t *testing.T, s store.Store) {
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	insertAt := func(endpoint string, at time.Time) store.Event {
		t.Helper()
		in := newEvent(endpoint)
		in.CreatedAt = at
		return must(s.InsertEvent(ctx(t), in)).get(t)
	}
	failFor := func(eventID int64) {
		t.Helper()
		j := must(s.EnqueueJob(ctx(t), store.NewJob{
			Queue: "q", Kind: "k", EventID: &eventID, MaxAttempts: 1,
		})).get(t)
		c := claimOne(t, s, "q", "w-fail", time.Minute)
		if c.ID != j.ID {
			t.Fatalf("claimed %d, want %d", c.ID, j.ID)
		}
		must(s.FailJob(ctx(t), failMax(c, "boom", base.Add(24*time.Hour)))).get(t)
	}
	completeFor := func(eventID int64) {
		t.Helper()
		j := must(s.EnqueueJob(ctx(t), store.NewJob{
			Queue: "q", Kind: "k", EventID: &eventID, MaxAttempts: 1,
		})).get(t)
		c := claimOne(t, s, "q", "w-ok", time.Minute)
		if c.ID != j.ID {
			t.Fatalf("claimed %d, want %d", c.ID, j.ID)
		}
		must(s.CompleteJob(ctx(t), heldComplete(c, store.AttemptMeta{}))).get(t)
	}

	githubOld := insertAt("github", base)
	stripe := insertAt("stripe", base.Add(time.Hour))
	githubFailed := insertAt("github", base.Add(2*time.Hour))
	shop := insertAt("shop-orders", base.Add(3*time.Hour))
	completeFor(stripe.ID)
	failFor(githubFailed.ID)
	failFor(shop.ID)

	ids := func(opts store.ListEventsOpts) []int64 {
		t.Helper()
		return eventIDs(must(s.ListEvents(ctx(t), opts)).get(t))
	}
	count := func(opts store.ListEventsOpts) int64 {
		t.Helper()
		return must(s.CountEventsMatching(ctx(t), opts)).get(t)
	}

	if got, want := ids(store.ListEventsOpts{Input: "github"}), []int64{githubFailed.ID, githubOld.ID}; !slices.Equal(got, want) {
		t.Fatalf("input=github = %v, want %v", got, want)
	}
	if n := count(store.ListEventsOpts{Input: "github"}); n != 2 {
		t.Fatalf("CountEventsMatching(input=github) = %d, want 2", n)
	}

	after := store.ListEventsOpts{ReceivedAfter: base.Add(90 * time.Minute)}
	if got, want := ids(after), []int64{shop.ID, githubFailed.ID}; !slices.Equal(got, want) {
		t.Fatalf("received_after = %v, want %v", got, want)
	}

	before := store.ListEventsOpts{ReceivedBefore: base.Add(90 * time.Minute)}
	if got, want := ids(before), []int64{stripe.ID, githubOld.ID}; !slices.Equal(got, want) {
		t.Fatalf("received_before = %v, want %v", got, want)
	}

	window := store.ListEventsOpts{
		ReceivedAfter:  base.Add(30 * time.Minute),
		ReceivedBefore: base.Add(2*time.Hour + 30*time.Minute),
	}
	if got, want := ids(window), []int64{githubFailed.ID, stripe.ID}; !slices.Equal(got, want) {
		t.Fatalf("received window = %v, want %v", got, want)
	}

	failed := store.ListEventsOpts{HasFailedJobs: true}
	if got, want := ids(failed), []int64{shop.ID, githubFailed.ID}; !slices.Equal(got, want) {
		t.Fatalf("has_failed_jobs = %v, want %v", got, want)
	}
	if n := count(failed); n != 2 {
		t.Fatalf("CountEventsMatching(has_failed_jobs) = %d, want 2", n)
	}

	combined := store.ListEventsOpts{
		Input:         "github",
		ReceivedAfter: base.Add(time.Hour),
		HasFailedJobs: true,
	}
	if got, want := ids(combined), []int64{githubFailed.ID}; !slices.Equal(got, want) {
		t.Fatalf("combined filters = %v, want %v", got, want)
	}
	if n := count(combined); n != 1 {
		t.Fatalf("CountEventsMatching(combined) = %d, want 1", n)
	}

	page1 := must(s.ListEvents(ctx(t), store.ListEventsOpts{Input: "github", Limit: 1})).get(t)
	if len(page1) != 1 || page1[0].ID != githubFailed.ID {
		t.Fatalf("filtered page 1 = %v, want [%d]", eventIDs(page1), githubFailed.ID)
	}
	page2 := must(s.ListEvents(ctx(t), store.ListEventsOpts{
		Input:  "github",
		Limit:  1,
		Before: &store.EventCursor{CreatedAt: page1[0].CreatedAt, ID: page1[0].ID},
	})).get(t)
	if len(page2) != 1 || page2[0].ID != githubOld.ID {
		t.Fatalf("filtered page 2 = %v, want [%d]", eventIDs(page2), githubOld.ID)
	}

	if n := must(s.CountEvents(ctx(t), time.Time{})).get(t); n != 4 {
		t.Fatalf("CountEvents(all) = %d, want 4 (signature must stay unfiltered)", n)
	}
	names := must(s.ListEventEndpoints(ctx(t))).get(t)
	if want := []string{"github", "shop-orders", "stripe"}; !slices.Equal(names, want) {
		t.Fatalf("ListEventEndpoints = %v, want %v", names, want)
	}
}

// testEventListSourceFilter covers ListEventsOpts.Source (PK-52): an exact
// match on Event.Source that combines with the other filters.
func testEventListSourceFilter(t *testing.T, s store.Store) {
	base := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	insert := func(source, endpoint string, at time.Time) store.Event {
		t.Helper()
		in := newEvent(endpoint)
		in.Source = source
		in.CreatedAt = at
		return must(s.InsertEvent(ctx(t), in)).get(t)
	}
	hookGitHub := insert("webhook", "github", base)
	cronGitHub := insert("cron", "github", base.Add(time.Minute))
	cronNightly := insert("cron", "nightly", base.Add(2*time.Minute))

	tests := []struct {
		name string
		opts store.ListEventsOpts
		want []int64
	}{
		{"any source", store.ListEventsOpts{}, []int64{cronNightly.ID, cronGitHub.ID, hookGitHub.ID}},
		{"source only", store.ListEventsOpts{Source: "cron"}, []int64{cronNightly.ID, cronGitHub.ID}},
		{"source and input", store.ListEventsOpts{Source: "cron", Input: "github"}, []int64{cronGitHub.ID}},
		{"source and time", store.ListEventsOpts{Source: "cron", ReceivedBefore: base.Add(90 * time.Second)}, []int64{cronGitHub.ID}},
		{"unknown source", store.ListEventsOpts{Source: "nope"}, []int64{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := eventIDs(must(s.ListEvents(ctx(t), tt.opts)).get(t))
			if got == nil {
				got = []int64{}
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("ListEvents = %v, want %v", got, tt.want)
			}
			if n := must(s.CountEventsMatching(ctx(t), tt.opts)).get(t); n != int64(len(tt.want)) {
				t.Fatalf("CountEventsMatching = %d, want %d", n, len(tt.want))
			}
		})
	}
}
