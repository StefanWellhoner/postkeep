package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

var errEmptyQueueName = errors.New("postgres: queue name is required")

// EnsureQueue implements store.QueueStore: it returns the named queue,
// creating it unpaused if missing. An existing queue row is read, never
// locked or rewritten.
func (s *session) EnsureQueue(ctx context.Context, name string) (store.Queue, error) {
	if name == "" {
		return store.Queue{}, errEmptyQueueName
	}
	if err := store.CheckText("queue", name); err != nil {
		return store.Queue{}, fmt.Errorf("postgres: ensure queue: %w", err)
	}
	var out store.Queue
	err := s.write(ctx, func(q *Queries, _ *bool) error {
		r, err := ensureQueue(ctx, q, name, s.now())
		if err != nil {
			return mapErr(fmt.Sprintf("ensure queue %q", name), err)
		}
		out = toQueue(r)
		return nil
	})
	return out, err
}

// ensureQueue inserts the queue if missing and returns its row. When the
// insert reports a conflict (the queue exists, possibly committed by a
// concurrent transaction after ours started), the row is read back; under
// READ COMMITTED that read sees the committed row.
func ensureQueue(ctx context.Context, q *Queries, name string, now time.Time) (PostkeepQueue, error) {
	r, err := q.InsertQueueIfMissing(ctx, InsertQueueIfMissingParams{Name: name, Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return q.GetQueueByName(ctx, name)
	}
	return r, err
}

// GetQueue implements store.QueueStore.
func (s *session) GetQueue(ctx context.Context, id int64) (store.Queue, error) {
	r, err := s.q.GetQueue(ctx, id)
	if err != nil {
		return store.Queue{}, mapErr(fmt.Sprintf("get queue %d", id), err)
	}
	return toQueue(r), nil
}

func queueCursor(c *store.QueueCursor) pgtype.Text {
	if c == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: c.Name, Valid: true}
}

// ListQueues implements store.QueueStore (Name ascending, exclusive name
// cursor).
func (s *session) ListQueues(ctx context.Context, opts store.ListQueuesOpts) ([]store.Queue, error) {
	rs, err := s.q.ListQueues(ctx, ListQueuesParams{CursorName: queueCursor(opts.After), RowLimit: listLimit(opts.Limit)})
	if err != nil {
		return nil, mapErr("list queues", err)
	}
	out := make([]store.Queue, 0, len(rs))
	for _, r := range rs {
		out = append(out, toQueue(r))
	}
	return out, nil
}

// PauseQueue implements store.QueueStore. Returns ErrNotFound for an unknown
// queue.
func (s *session) PauseQueue(ctx context.Context, name string) (store.Queue, error) {
	return s.setPaused(ctx, name, true)
}

// ResumeQueue implements store.QueueStore and wakes claim loops.
func (s *session) ResumeQueue(ctx context.Context, name string) (store.Queue, error) {
	return s.setPaused(ctx, name, false)
}

func (s *session) setPaused(ctx context.Context, name string, paused bool) (store.Queue, error) {
	op := "resume queue"
	if paused {
		op = "pause queue"
	}
	var out store.Queue
	err := s.write(ctx, func(q *Queries, wake *bool) error {
		r, err := q.SetQueuePaused(ctx, SetQueuePausedParams{Paused: paused, Now: s.now(), Name: name})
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

// ListQueueStats implements store.QueueStore (Name ascending, exclusive name
// cursor).
func (s *session) ListQueueStats(ctx context.Context, opts store.ListQueuesOpts) ([]store.QueueStats, error) {
	rs, err := s.q.ListQueueStats(ctx, ListQueueStatsParams{CursorName: queueCursor(opts.After), RowLimit: listLimit(opts.Limit)})
	if err != nil {
		return nil, mapErr("list queue stats", err)
	}
	out := make([]store.QueueStats, 0, len(rs))
	for _, r := range rs {
		out = append(out, store.QueueStats{
			Queue: toQueue(PostkeepQueue{
				ID: r.ID, Name: r.Name, Paused: r.Paused, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
			}),
			Depth:   r.Depth,
			Running: r.Running,
			Failed:  r.Failed,
		})
	}
	return out, nil
}

// CountQueues implements store.QueueStore.
func (s *session) CountQueues(ctx context.Context) (store.QueueCounts, error) {
	r, err := s.q.CountQueues(ctx)
	if err != nil {
		return store.QueueCounts{}, mapErr("count queues", err)
	}
	return store.QueueCounts{Total: r.Total, Paused: r.Paused}, nil
}
