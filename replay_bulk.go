package postkeep

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// DefaultMaxReplayEvents is the default cap on how many events one
// ReplayMatching run may replay (PK-52).
const DefaultMaxReplayEvents = 10000

// replayBatchSize is how many events ReplayMatching replays per store
// transaction, so a large run never holds the SQLite writer lock for long.
// A var only so tests can shrink it.
var replayBatchSize = 200

// replayListPage is the page size used to collect matching event ids (the
// drivers' largest list page). A var only so tests can shrink it.
var replayListPage = 1000

// ReplayFilter selects stored events for ReplayMatching. Zero fields match
// everything; set fields combine with AND, using the same rules as
// store.ListEventsOpts.
type ReplayFilter struct {
	Source         string    // exact Event.Source, e.g. "webhook"
	Input          string    // exact Event.Endpoint (named input)
	ReceivedAfter  time.Time // inclusive lower bound on CreatedAt
	ReceivedBefore time.Time // exclusive upper bound on CreatedAt
	HasFailedJobs  bool      // only events with at least one failed job
}

func (f ReplayFilter) listOpts() store.ListEventsOpts {
	return store.ListEventsOpts{
		Source:         f.Source,
		Input:          f.Input,
		ReceivedAfter:  f.ReceivedAfter,
		ReceivedBefore: f.ReceivedBefore,
		HasFailedJobs:  f.HasFailedJobs,
	}
}

// ReplayMatchingOpts controls ReplayMatching.
type ReplayMatchingOpts struct {
	Filter ReplayFilter
	// Max caps the events one run may replay; <= 0 means
	// DefaultMaxReplayEvents. A run that matches more is rejected with a
	// *ReplayLimitError before anything is enqueued.
	Max int
	// DryRun only counts the matching events: nothing is enqueued and the
	// cap is reported, not enforced.
	DryRun bool
}

// ReplayMatchingResult reports a ReplayMatching run.
type ReplayMatchingResult struct {
	Matched int64 // events matching the filter when the run started
	Max     int   // the cap that applied
	DryRun  bool
	Events  int // events replayed (0 for a dry run)
	Jobs    int // jobs created by the replayed events
	Skipped int // matched events purged before they could be replayed
}

// ReplayLimitError means a ReplayMatching run matched more events than its
// cap. Nothing was enqueued.
type ReplayLimitError struct {
	Matched int64
	Max     int
}

func (e *ReplayLimitError) Error() string {
	return fmt.Sprintf("postkeep: replay matches %d events, more than the limit of %d; narrow the filters", e.Matched, e.Max)
}

// ReplayMatching replays every stored event that matches opts.Filter, like
// Replay does for one event: each event runs through the current routing
// rules and gets a fresh job per matching rule, and earlier jobs are left
// untouched. Events are replayed oldest first, in transactions of a few
// hundred events.
//
// With DryRun set it only counts the matching events. Otherwise a run that
// matches more than the cap returns a *ReplayLimitError and enqueues
// nothing. If a batch fails, the error is returned together with the
// counts of the batches that already committed.
func (c *Client) ReplayMatching(ctx context.Context, opts ReplayMatchingOpts) (ReplayMatchingResult, error) {
	res := ReplayMatchingResult{Max: opts.Max, DryRun: opts.DryRun}
	if res.Max <= 0 {
		res.Max = DefaultMaxReplayEvents
	}
	lo := opts.Filter.listOpts()
	n, err := c.store.CountEventsMatching(ctx, lo)
	if err != nil {
		return res, fmt.Errorf("postkeep: replay matching: count: %w", err)
	}
	res.Matched = n
	if opts.DryRun || n == 0 {
		return res, nil
	}
	if n > int64(res.Max) {
		return res, &ReplayLimitError{Matched: n, Max: res.Max}
	}
	ids, err := c.matchingEventIDs(ctx, lo, res.Max)
	if err != nil {
		return res, err
	}
	for batch := range slices.Chunk(ids, replayBatchSize) {
		if err := ctx.Err(); err != nil {
			return res, fmt.Errorf("postkeep: replay matching: %w", err)
		}
		events, jobs, skipped, err := c.replayBatch(ctx, batch)
		if err != nil {
			return res, fmt.Errorf("postkeep: replay matching: %w", err)
		}
		res.Events += events
		res.Jobs += jobs
		res.Skipped += skipped
		c.wake()
	}
	c.log.Info().Ctx(ctx).Int64("matched", res.Matched).Int("events", res.Events).Int("jobs", res.Jobs).
		Int("skipped", res.Skipped).Msg("events replayed in bulk")
	return res, nil
}

// matchingEventIDs collects the ids matching lo, oldest first. It fails
// with a *ReplayLimitError when more than limit events match (the set can
// grow between the count and the listing).
func (c *Client) matchingEventIDs(ctx context.Context, lo store.ListEventsOpts, limit int) ([]int64, error) {
	var ids []int64
	lo.Limit = replayListPage
	for {
		page, err := c.store.ListEvents(ctx, lo)
		if err != nil {
			return nil, fmt.Errorf("postkeep: replay matching: list: %w", err)
		}
		for _, ev := range page {
			ids = append(ids, ev.ID)
		}
		if len(ids) > limit {
			return nil, &ReplayLimitError{Matched: int64(len(ids)), Max: limit}
		}
		if len(page) < replayListPage {
			break
		}
		last := page[len(page)-1]
		lo.Before = &store.EventCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	slices.Reverse(ids) // listed newest first; replay in received order
	return ids, nil
}

// replayBatch replays ids in one transaction. An event purged since it was
// listed is skipped, not an error.
func (c *Client) replayBatch(ctx context.Context, ids []int64) (events, jobs, skipped int, err error) {
	err = c.store.WithTx(ctx, func(tx store.Store) error {
		events, jobs, skipped = 0, 0, 0
		for _, id := range ids {
			ev, err := tx.GetEvent(ctx, id)
			if errors.Is(err, store.ErrNotFound) {
				skipped++
				continue
			}
			if err != nil {
				return fmt.Errorf("event %d: %w", id, err)
			}
			js, err := c.route(ctx, tx, ev)
			if err != nil {
				return fmt.Errorf("event %d: %w", id, err)
			}
			events++
			jobs += len(js)
		}
		return nil
	})
	if err != nil {
		return 0, 0, 0, err
	}
	return events, jobs, skipped, nil
}
