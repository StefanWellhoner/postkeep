package sqlite

import (
	"context"
	"errors"
	"fmt"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

var errEmptyQueueName = errors.New("sqlite: queue name is required")

// EnsureQueue implements store.QueueStore (upsert by name).
func (s *session) EnsureQueue(ctx context.Context, name string) (store.Queue, error) {
	if name == "" {
		return store.Queue{}, errEmptyQueueName
	}
	if err := store.CheckText("queue", name); err != nil {
		return store.Queue{}, fmt.Errorf("sqlite: ensure queue: %w", err)
	}
	var out store.Queue
	err := s.write(ctx, func(q *Queries, _ *bool) error {
		r, err := q.EnsureQueue(ctx, EnsureQueueParams{Name: name, Now: toNanos(s.now())})
		if err != nil {
			return mapErr(fmt.Sprintf("ensure queue %q", name), err)
		}
		out = toQueue(r)
		return nil
	})
	return out, err
}

// GetQueue implements store.QueueStore.
func (s *session) GetQueue(ctx context.Context, id int64) (store.Queue, error) {
	r, err := s.read().GetQueue(ctx, id)
	if err != nil {
		return store.Queue{}, mapErr(fmt.Sprintf("get queue %d", id), err)
	}
	return toQueue(r), nil
}

// ListQueues implements store.QueueStore (Name ascending, exclusive name cursor).
func (s *session) ListQueues(ctx context.Context, opts store.ListQueuesOpts) ([]store.Queue, error) {
	limit := listLimit(opts.Limit)
	var (
		rs  []Queue
		err error
	)
	if c := opts.After; c != nil {
		rs, err = s.read().ListQueuesAfter(ctx, ListQueuesAfterParams{CursorName: c.Name, Limit: limit})
	} else {
		rs, err = s.read().ListQueues(ctx, limit)
	}
	if err != nil {
		return nil, mapErr("list queues", err)
	}
	out := make([]store.Queue, 0, len(rs))
	for _, r := range rs {
		out = append(out, toQueue(r))
	}
	return out, nil
}

// PauseQueue implements store.QueueStore. Returns ErrNotFound for an unknown queue.
func (s *session) PauseQueue(ctx context.Context, name string) (store.Queue, error) {
	return s.setPaused(ctx, name, true)
}

// ResumeQueue implements store.QueueStore and wakes claim loops.
func (s *session) ResumeQueue(ctx context.Context, name string) (store.Queue, error) {
	return s.setPaused(ctx, name, false)
}

func (s *session) setPaused(ctx context.Context, name string, paused bool) (store.Queue, error) {
	op := "resume queue"
	var p int64
	if paused {
		op, p = "pause queue", 1
	}
	var out store.Queue
	err := s.write(ctx, func(q *Queries, wake *bool) error {
		r, err := q.SetQueuePaused(ctx, SetQueuePausedParams{Paused: p, Now: toNanos(s.now()), Name: name})
		if err != nil {
			return mapErr(fmt.Sprintf("%s %q", op, name), err)
		}
		out = toQueue(r)
		if !paused {
			*wake = true
		}
		return nil
	})
	return out, err
}

// ListQueueStats implements store.QueueStore (Name ascending, exclusive name cursor).
func (s *session) ListQueueStats(ctx context.Context, opts store.ListQueuesOpts) ([]store.QueueStats, error) {
	limit := listLimit(opts.Limit)
	if c := opts.After; c != nil {
		rs, err := s.read().ListQueueStatsAfter(ctx, ListQueueStatsAfterParams{CursorName: c.Name, Limit: limit})
		if err != nil {
			return nil, mapErr("list queue stats", err)
		}
		out := make([]store.QueueStats, 0, len(rs))
		for _, r := range rs {
			out = append(out, toQueueStats(r.ID, r.Name, r.Paused, r.CreatedAt, r.UpdatedAt, r.Depth, r.Running, r.Failed))
		}
		return out, nil
	}
	rs, err := s.read().ListQueueStats(ctx, limit)
	if err != nil {
		return nil, mapErr("list queue stats", err)
	}
	out := make([]store.QueueStats, 0, len(rs))
	for _, r := range rs {
		out = append(out, toQueueStats(r.ID, r.Name, r.Paused, r.CreatedAt, r.UpdatedAt, r.Depth, r.Running, r.Failed))
	}
	return out, nil
}

// CountQueues implements store.QueueStore.
func (s *session) CountQueues(ctx context.Context) (store.QueueCounts, error) {
	r, err := s.read().CountQueues(ctx)
	if err != nil {
		return store.QueueCounts{}, mapErr("count queues", err)
	}
	return store.QueueCounts{Total: r.Total, Paused: r.Paused}, nil
}

func toQueueStats(id int64, name string, paused, createdAt, updatedAt, depth, running, failed int64) store.QueueStats {
	return store.QueueStats{
		Queue:   toQueue(Queue{ID: id, Name: name, Paused: paused, CreatedAt: createdAt, UpdatedAt: updatedAt}),
		Depth:   depth,
		Running: running,
		Failed:  failed,
	}
}
