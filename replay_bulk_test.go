package postkeep_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// replayBackends runs fn against SQLite and, when POSTKEEP_TEST_POSTGRES_URL
// is set, Postgres (PK-52: bulk replay works on both drivers).
func replayBackends(t *testing.T, fn func(t *testing.T, db store.Store)) {
	t.Run("sqlite", func(t *testing.T) { fn(t, openDB(t)) })
	t.Run("postgres", func(t *testing.T) { fn(t, openPostgres(t, pgDSN(t))) })
}

// seedReplayEvents ingests events on two inputs and two sources, ten minutes
// apart from base, through a Client with one rule per source.
func seedReplayEvents(t *testing.T, c *postkeep.Client, base time.Time) []store.Event {
	t.Helper()
	for _, r := range []postkeep.Rule{
		{Name: "hooks", Source: "webhook", Kind: "deliver", MaxAttempts: 1},
		{Name: "cron", Source: "cron", Kind: "deliver", MaxAttempts: 1},
	} {
		if err := c.AddRule(r); err != nil {
			t.Fatal(err)
		}
	}
	in := []struct{ source, input string }{
		{"webhook", "github"}, {"webhook", "stripe"}, {"webhook", "github"}, {"cron", "nightly"},
	}
	out := make([]store.Event, 0, len(in))
	for i, e := range in {
		ev, _, err := c.Ingest(context.Background(), store.NewEvent{
			Source: e.source, Endpoint: e.input, ContentType: "application/json",
			Body: []byte(`{"n":1}`), CreatedAt: base.Add(time.Duration(i) * 10 * time.Minute),
		})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, ev)
	}
	return out
}

func TestReplayMatching(t *testing.T) {
	base := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	tests := []struct {
		name       string
		opts       postkeep.ReplayMatchingOpts
		wantMatch  int64
		wantEvents int
		wantErr    bool // *ReplayLimitError
	}{
		{name: "dry run counts all", opts: postkeep.ReplayMatchingOpts{DryRun: true}, wantMatch: 4},
		{name: "dry run over cap reports", opts: postkeep.ReplayMatchingOpts{DryRun: true, Max: 2}, wantMatch: 4},
		{name: "by input", opts: postkeep.ReplayMatchingOpts{Filter: postkeep.ReplayFilter{Input: "github"}}, wantMatch: 2, wantEvents: 2},
		{name: "by source", opts: postkeep.ReplayMatchingOpts{Filter: postkeep.ReplayFilter{Source: "cron"}}, wantMatch: 1, wantEvents: 1},
		{name: "by time", opts: postkeep.ReplayMatchingOpts{Filter: postkeep.ReplayFilter{
			ReceivedAfter: base.Add(5 * time.Minute), ReceivedBefore: base.Add(25 * time.Minute),
		}}, wantMatch: 2, wantEvents: 2},
		{name: "no match", opts: postkeep.ReplayMatchingOpts{Filter: postkeep.ReplayFilter{Input: "nope"}}},
		{name: "at cap", opts: postkeep.ReplayMatchingOpts{Max: 4}, wantMatch: 4, wantEvents: 4},
		{name: "over cap", opts: postkeep.ReplayMatchingOpts{Max: 3}, wantMatch: 4, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			replayBackends(t, func(t *testing.T, db store.Store) {
				ctx := context.Background()
				c := newClient(t, db, postkeep.Options{})
				seedReplayEvents(t, c, base)
				before := countJobs(t, db)

				res, err := c.ReplayMatching(ctx, tt.opts)
				var limit *postkeep.ReplayLimitError
				if tt.wantErr {
					if !errors.As(err, &limit) || limit.Matched != tt.wantMatch || limit.Max != tt.opts.Max {
						t.Fatalf("err = %v, want *ReplayLimitError{%d, %d}", err, tt.wantMatch, tt.opts.Max)
					}
				} else if err != nil {
					t.Fatal(err)
				}
				if res.Matched != tt.wantMatch || res.Events != tt.wantEvents || res.Jobs != tt.wantEvents {
					t.Fatalf("result = %+v, want matched %d events/jobs %d", res, tt.wantMatch, tt.wantEvents)
				}
				if res.DryRun != tt.opts.DryRun {
					t.Fatalf("DryRun = %v", res.DryRun)
				}
				if got := countJobs(t, db) - before; got != int64(tt.wantEvents) {
					t.Fatalf("new jobs = %d, want %d", got, tt.wantEvents)
				}
			})
		})
	}
}

func TestReplayMatchingDefaultsAndStatus(t *testing.T) {
	replayBackends(t, func(t *testing.T, db store.Store) {
		ctx := context.Background()
		c := newClient(t, db, postkeep.Options{})
		evs := seedReplayEvents(t, c, time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC))

		res, err := c.ReplayMatching(ctx, postkeep.ReplayMatchingOpts{DryRun: true})
		if err != nil || res.Max != postkeep.DefaultMaxReplayEvents {
			t.Fatalf("default max = %d err %v, want %d", res.Max, err, postkeep.DefaultMaxReplayEvents)
		}

		// A worker that fails only the stripe event's job, so
		// has_failed_jobs selects that event alone.
		if err := postkeep.Register(c, "deliver", func(_ context.Context, a postkeep.EventArgs) error {
			if a.EventID == evs[1].ID {
				return errors.New("boom")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		start(t, c)
		waitFailedEvent(t, db, evs[1].ID)
		res, err = c.ReplayMatching(ctx, postkeep.ReplayMatchingOpts{Filter: postkeep.ReplayFilter{HasFailedJobs: true}})
		if err != nil || res.Matched != 1 || res.Events != 1 || res.Jobs != 1 {
			t.Fatalf("has_failed_jobs replay = %+v err %v", res, err)
		}
	})
}

// waitFailedEvent polls until eventID has a failed job.
func waitFailedEvent(t *testing.T, db store.Store, eventID int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		n, err := db.CountEventsMatching(context.Background(), store.ListEventsOpts{HasFailedJobs: true})
		if err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("event %d never got a failed job", eventID)
}

func countJobs(t *testing.T, db store.Store) int64 {
	t.Helper()
	var n int64
	var cur *store.JobCursor
	for {
		js, err := db.ListJobs(context.Background(), store.ListJobsOpts{Limit: 1000, Before: cur})
		if err != nil {
			t.Fatal(err)
		}
		n += int64(len(js))
		if len(js) < 1000 {
			return n
		}
		last := js[len(js)-1]
		cur = &store.JobCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
}

// TestReplayMatchingPagesAndBatches lists across several pages and replays
// across several transactions, oldest event first.
func TestReplayMatchingPagesAndBatches(t *testing.T) {
	t.Cleanup(postkeep.SetReplayPaging(3, 2))
	replayBackends(t, func(t *testing.T, db store.Store) {
		ctx := context.Background()
		c := newClient(t, db, postkeep.Options{})
		if err := c.AddRule(postkeep.Rule{Source: "webhook", Kind: "deliver"}); err != nil {
			t.Fatal(err)
		}
		base := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
		var ids []int64
		for i := range 7 {
			ev, _, err := c.Ingest(ctx, store.NewEvent{Source: "webhook", Endpoint: "gh", CreatedAt: base.Add(time.Duration(i) * time.Second)})
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, ev.ID)
		}
		res, err := c.ReplayMatching(ctx, postkeep.ReplayMatchingOpts{})
		if err != nil || res.Matched != 7 || res.Events != 7 || res.Jobs != 7 || res.Skipped != 0 {
			t.Fatalf("result = %+v err %v", res, err)
		}
		js, err := db.ListJobs(ctx, store.ListJobsOpts{Limit: 7})
		if err != nil {
			t.Fatal(err)
		}
		// ListJobs is newest first, so the replay jobs read back newest event first.
		for i, j := range js {
			if want := ids[len(ids)-1-i]; j.EventID == nil || *j.EventID != want {
				t.Fatalf("replay job %d event = %v, want %d", i, j.EventID, want)
			}
		}
	})
}
