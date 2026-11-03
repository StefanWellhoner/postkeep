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

// ListQueues implements store.QueueStore (Name ascending, keyset on Name, ID).
func (s *session) ListQueues(ctx context.Context, opts store.ListQueuesOpts) ([]store.Queue, error) {
	limit := listLimit(opts.Limit)
	var (
		rs  []Queue
		err error
	)
	if c := opts.After; c != nil {
		rs, err = s.read().ListQueuesAfter(ctx, ListQueuesAfterParams{CursorName: c.Name, CursorID: c.ID, Limit: limit})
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
