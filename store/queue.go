package store

import "context"

// QueueStore manages named work queues.
type QueueStore interface {
	// EnsureQueue creates the queue if missing and returns the current record.
	// Name is the stable key used by ClaimJobs / PauseQueue / ResumeQueue.
	EnsureQueue(ctx context.Context, name string) (Queue, error)

	// GetQueue returns a queue by int64 ID, or ErrNotFound.
	GetQueue(ctx context.Context, id int64) (Queue, error)

	// ListQueues returns queues ordered by Name ascending using a keyset cursor.
	ListQueues(ctx context.Context, opts ListQueuesOpts) ([]Queue, error)

	// PauseQueue marks the named queue paused so ClaimJobs returns ErrQueuePaused.
	PauseQueue(ctx context.Context, name string) (Queue, error)

	// ResumeQueue clears the paused flag on the named queue.
	ResumeQueue(ctx context.Context, name string) (Queue, error)
}
