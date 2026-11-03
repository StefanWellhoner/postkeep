package store

import "context"

// Store is the single wiring surface for a storage driver. Concrete drivers
// (e.g. store/sqlite) implement Store; the library core depends only on this
// package's interfaces, never on a driver package.
//
// The four narrow interfaces are embedded so one value satisfies all contracts.
// Method names are entity-prefixed (GetEvent, ListJobs, …) so they do not collide
// when promoted onto Store. Fakes may still implement only EventStore / JobStore /
// QueueStore / Notifier in isolation.
type Store interface {
	EventStore
	JobStore
	QueueStore
	Notifier

	// WithTx runs fn inside a single driver transaction. The Store passed to fn
	// is scoped to that transaction (same interface set). Nested WithTx calls
	// are driver-defined; SQLite may reuse the open transaction.
	WithTx(ctx context.Context, fn func(Store) error) error
}
