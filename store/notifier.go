package store

import "context"

// Notifier wakes claim loops when new work may be available.
// It is not a UI/SSE fanout; live updates stay above the store.
//
// The SQLite driver uses an in-process broadcast (sync.Cond, no DB polling);
// Postgres may use LISTEN/NOTIFY.
type Notifier interface {
	// Notify signals that waiters should wake (typically after Enqueue).
	Notify(ctx context.Context) error

	// Wait blocks until Notify is called or ctx is done.
	// On ctx cancellation it returns ctx.Err().
	Wait(ctx context.Context) error
}
