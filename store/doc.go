// Package store defines the dialect-neutral storage contracts used by the
// Postkeep library: EventStore, JobStore, QueueStore, and Notifier, plus the
// Store facade and domain types.
//
// Drivers (store/sqlite today; Postgres later) implement Store. The library
// core must depend only on this package — never on a concrete driver, and never
// on sqlc-generated types (those stay private to each driver package).
package store
