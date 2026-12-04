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
	// are driver-defined; SQLite may reuse the open transaction. In
	// particular, when the outer fn swallows an error returned by a nested
	// WithTx, whether the nested writes persist is driver-defined: SQLite
	// keeps them (one shared transaction), Postgres rolls them back (a
	// savepoint). Return the nested error to get the same result on both.
	WithTx(ctx context.Context, fn func(Store) error) error
}
