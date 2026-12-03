package postgres

import (
	"context"
	"fmt"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// DefaultPurgeBatchSize is how many eligible events one PurgeOlderThan
// statement deletes. Each batch commits on its own, so a large backlog never
// becomes one long transaction. It matches store/sqlite.
const DefaultPurgeBatchSize = 500

// purgeBatchSize is DefaultPurgeBatchSize, overridable in tests.
var purgeBatchSize = DefaultPurgeBatchSize

// afterPurgeBatch, if set, is called with each batch's delete count. Tests
// use it to check that a purge ran in more than one batch.
var afterPurgeBatch func(int64)

// InsertEvent implements store.EventStore.
func (s *session) InsertEvent(ctx context.Context, e store.NewEvent) (store.Event, error) {
	if limit := s.c.opts.MaxBodyBytes; limit > 0 && int64(len(e.Body)) > limit {
		return store.Event{}, fmt.Errorf("postgres: insert event: body is %d bytes, cap is %d: %w",
			len(e.Body), limit, store.ErrBodyTooLarge)
	}
	headers, err := encodeHeaders(e.Headers)
	if err != nil {
		return store.Event{}, fmt.Errorf("postgres: insert event: encode headers: %w", err)
	}
	if limit := s.c.opts.MaxHeaderBytes; limit > 0 && int64(len(headers)) > limit {
		return store.Event{}, fmt.Errorf("postgres: insert event: headers are %d bytes, cap is %d: %w",
			len(headers), limit, store.ErrHeadersTooLarge)
	}
	createdAt := s.now()
	if !e.CreatedAt.IsZero() {
		createdAt = toDBTime(e.CreatedAt)
	}
	r, err := s.q.InsertEvent(ctx, InsertEventParams{
		CreatedAt:   createdAt,
		Source:      e.Source,
		Endpoint:    e.Endpoint,
		ContentType: e.ContentType,
		Headers:     headers,
		Body:        nonNilBytes(e.Body),
		DedupeKey:   e.DedupeKey,
	})
	if err != nil {
		return store.Event{}, mapErr("insert event", err)
	}
	return toEvent(r)
}

// GetEvent implements store.EventStore.
func (s *session) GetEvent(ctx context.Context, id int64) (store.Event, error) {
	r, err := s.q.GetEvent(ctx, id)
	if err != nil {
		return store.Event{}, mapErr(fmt.Sprintf("get event %d", id), err)
	}
	return toEvent(r)
}

// ListEvents implements store.EventStore: newest first, keyset on
// (CreatedAt, ID). Listed events omit Body; use GetEvent for the payload.
func (s *session) ListEvents(ctx context.Context, opts store.ListEventsOpts) ([]store.Event, error) {
	p := ListEventsParams{
		Input:          opts.Input,
		ReceivedAfter:  optBound(opts.ReceivedAfter),
		ReceivedBefore: optBound(opts.ReceivedBefore),
		HasFailedJobs:  opts.HasFailedJobs,
		RowLimit:       listLimit(opts.Limit),
	}
	if c := opts.Before; c != nil {
		// Cursors come from listed events, which are whole microseconds.
		at := toDBTime(c.CreatedAt)
		p.CursorCreatedAt, p.CursorID = &at, c.ID
	}
	rs, err := s.q.ListEvents(ctx, p)
	if err != nil {
		return nil, mapErr("list events", err)
	}
	out := make([]store.Event, 0, len(rs))
	for _, r := range rs {
		e, err := toListedEvent(r)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// CountEvents implements store.EventStore. A zero since counts every event.
func (s *session) CountEvents(ctx context.Context, since time.Time) (int64, error) {
	n, err := s.q.CountEvents(ctx, optBound(since))
	if err != nil {
		return 0, mapErr("count events", err)
	}
	return n, nil
}

// CountEventsMatching implements store.EventStore. Limit and Before are
// ignored.
func (s *session) CountEventsMatching(ctx context.Context, opts store.ListEventsOpts) (int64, error) {
	n, err := s.q.CountEventsMatching(ctx, CountEventsMatchingParams{
		Input:          opts.Input,
		ReceivedAfter:  optBound(opts.ReceivedAfter),
		ReceivedBefore: optBound(opts.ReceivedBefore),
		HasFailedJobs:  opts.HasFailedJobs,
	})
	if err != nil {
		return 0, mapErr("count events matching", err)
	}
	return n, nil
}

// ListEventEndpoints implements store.EventStore.
func (s *session) ListEventEndpoints(ctx context.Context) ([]string, error) {
	names, err := s.q.ListEventEndpoints(ctx)
	if err != nil {
		return nil, mapErr("list event endpoints", err)
	}
	if names == nil {
		return []string{}, nil
	}
	return names, nil
}

// PurgeOlderThan implements store.EventStore. Events created strictly before
// cutoff are deleted with their finished jobs and those jobs' attempts (ON
// DELETE CASCADE). Events that still have a pending or running job are kept,
// so retention never deletes live work.
//
// Deletion runs in batches of DefaultPurgeBatchSize, one statement (and so
// one transaction) each, oldest first. Rows another purger has locked are
// skipped, so concurrent purgers share the work.
func (s *session) PurgeOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	limit := int32(purgeBatchSize)
	if limit <= 0 {
		limit = DefaultPurgeBatchSize
	}
	p := PurgeEventsBatchParams{Cutoff: boundTime(cutoff), BatchSize: limit}
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, err := s.q.PurgeEventsBatch(ctx, p)
		if err != nil {
			return total, mapErr("purge events", err)
		}
		total += n
		if hook := afterPurgeBatch; hook != nil {
			hook(n)
		}
		if n < int64(limit) {
			return total, nil
		}
	}
}
