package sqlite

import (
	"context"
	"fmt"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// InsertEvent implements store.EventStore.
func (s *session) InsertEvent(ctx context.Context, e store.NewEvent) (store.Event, error) {
	if err := store.CheckEventTexts(e); err != nil {
		return store.Event{}, fmt.Errorf("sqlite: insert event: %w", err)
	}
	if limit := s.c.opts.MaxBodyBytes; limit > 0 && int64(len(e.Body)) > limit {
		return store.Event{}, fmt.Errorf("sqlite: insert event: body is %d bytes, cap is %d: %w",
			len(e.Body), limit, store.ErrBodyTooLarge)
	}
	headers, err := encodeHeaders(e.Headers)
	if err != nil {
		return store.Event{}, fmt.Errorf("sqlite: insert event: encode headers: %w", err)
	}
	if limit := s.c.opts.MaxHeaderBytes; limit > 0 && int64(len(headers)) > limit {
		return store.Event{}, fmt.Errorf("sqlite: insert event: headers are %d bytes, cap is %d: %w",
			len(headers), limit, store.ErrHeadersTooLarge)
	}
	createdAt := e.CreatedAt
	if createdAt.IsZero() {
		createdAt = s.now()
	}
	var out store.Event
	err = s.write(ctx, func(q *Queries, _ *bool) error {
		r, err := q.InsertEvent(ctx, InsertEventParams{
			CreatedAt:   toNanos(createdAt),
			Source:      e.Source,
			Endpoint:    e.Endpoint,
			ContentType: e.ContentType,
			Headers:     headers,
			Body:        nonNilBytes(e.Body),
			DedupeKey:   e.DedupeKey,
		})
		if err != nil {
			return mapErr("insert event", err)
		}
		out, err = toEvent(r)
		return err
	})
	return out, err
}

// GetEvent implements store.EventStore.
func (s *session) GetEvent(ctx context.Context, id int64) (store.Event, error) {
	r, err := s.read().GetEvent(ctx, id)
	if err != nil {
		return store.Event{}, mapErr(fmt.Sprintf("get event %d", id), err)
	}
	return toEvent(r)
}

// ListEvents implements store.EventStore (newest first, keyset on CreatedAt, ID).
// Listed rows omit Body; callers that need the payload should use GetEvent.
func (s *session) ListEvents(ctx context.Context, opts store.ListEventsOpts) ([]store.Event, error) {
	limit := listLimit(opts.Limit)
	input, source, after, before, hasFailed := eventListFilter(opts)
	if c := opts.Before; c != nil {
		rs, err := s.read().ListEventsBefore(ctx, ListEventsBeforeParams{
			Input:           input,
			Source:          source,
			ReceivedAfter:   after,
			ReceivedBefore:  before,
			HasFailedJobs:   hasFailed,
			CursorCreatedAt: toNanos(c.CreatedAt),
			CursorID:        c.ID,
			Limit:           limit,
		})
		if err != nil {
			return nil, mapErr("list events", err)
		}
		out := make([]store.Event, 0, len(rs))
		for _, r := range rs {
			e, err := toListedEvent(r.ID, r.CreatedAt, r.Source, r.Endpoint, r.ContentType, r.Headers, r.DedupeKey, r.DuplicateCount)
			if err != nil {
				return nil, err
			}
			out = append(out, e)
		}
		return out, nil
	}
	rs, err := s.read().ListEvents(ctx, ListEventsParams{
		Input:          input,
		Source:         source,
		ReceivedAfter:  after,
		ReceivedBefore: before,
		HasFailedJobs:  hasFailed,
		Limit:          limit,
	})
	if err != nil {
		return nil, mapErr("list events", err)
	}
	out := make([]store.Event, 0, len(rs))
	for _, r := range rs {
		e, err := toListedEvent(r.ID, r.CreatedAt, r.Source, r.Endpoint, r.ContentType, r.Headers, r.DedupeKey, r.DuplicateCount)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// DefaultPurgeBatchSize is how many eligible events one PurgeOlderThan
// transaction deletes. The method loops until a short batch remains, so a
// large backlog is cleared without holding the single writer lock for one
// huge DELETE. 500 is the bound from the PK-80 security-review fix, chosen
// to keep a purge batch inside the 5s busy_timeout on the Pi.
const DefaultPurgeBatchSize = 500

// purgeBatchSize is DefaultPurgeBatchSize, overridable in tests.
var purgeBatchSize = DefaultPurgeBatchSize

// afterPurgeBatch, if set, is called with the number of events deleted in
// each batch. Tests use it to assert that a purge ran in more than one
// transaction.
var afterPurgeBatch func(int64)

// PurgeOlderThan implements store.EventStore. Events created before cutoff
// are deleted together with their finished jobs and those jobs' attempts (ON
// DELETE CASCADE). Events that still have pending or running jobs are kept
// until that work finishes, so retention never deletes live work.
//
// Deletion runs in batches of DefaultPurgeBatchSize, each in its own write
// transaction, so ingest can proceed between batches.
func (s *session) PurgeOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	cutoffNs := toNanos(cutoff)
	limit := int64(purgeBatchSize)
	if limit <= 0 {
		limit = DefaultPurgeBatchSize
	}
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		var n int64
		err := s.write(ctx, func(q *Queries, _ *bool) error {
			var err error
			n, err = q.PurgeEventsOlderThan(ctx, PurgeEventsOlderThanParams{
				Cutoff:    cutoffNs,
				BatchSize: limit,
			})
			return mapErr("purge events", err)
		})
		if err != nil {
			return total, err
		}
		total += n
		if hook := afterPurgeBatch; hook != nil {
			hook(n)
		}
		if n < limit {
			return total, nil
		}
	}
}

// CountEvents implements store.EventStore. A zero since counts every event.
func (s *session) CountEvents(ctx context.Context, since time.Time) (int64, error) {
	var (
		n   int64
		err error
	)
	if since.IsZero() {
		n, err = s.read().CountEvents(ctx)
	} else {
		n, err = s.read().CountEventsSince(ctx, toNanos(since))
	}
	if err != nil {
		return 0, mapErr("count events", err)
	}
	return n, nil
}

func eventListFilter(opts store.ListEventsOpts) (input, source string, after, before int64, hasFailed string) {
	input = opts.Input
	source = opts.Source
	if !opts.ReceivedAfter.IsZero() {
		after = toNanos(opts.ReceivedAfter)
	}
	if !opts.ReceivedBefore.IsZero() {
		before = toNanos(opts.ReceivedBefore)
	}
	if opts.HasFailedJobs {
		hasFailed = "1"
	}
	return
}

// CountEventsMatching implements store.EventStore. Limit and Before are ignored.
func (s *session) CountEventsMatching(ctx context.Context, opts store.ListEventsOpts) (int64, error) {
	input, source, after, before, hasFailed := eventListFilter(opts)
	n, err := s.read().CountEventsMatching(ctx, CountEventsMatchingParams{
		Input:          input,
		Source:         source,
		ReceivedAfter:  after,
		ReceivedBefore: before,
		HasFailedJobs:  hasFailed,
	})
	if err != nil {
		return 0, mapErr("count events matching", err)
	}
	return n, nil
}

// ListEventEndpoints implements store.EventStore.
func (s *session) ListEventEndpoints(ctx context.Context) ([]string, error) {
	names, err := s.read().ListEventEndpoints(ctx)
	if err != nil {
		return nil, mapErr("list event endpoints", err)
	}
	if names == nil {
		return []string{}, nil
	}
	return names, nil
}
