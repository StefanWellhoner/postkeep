package store

import (
	"context"
	"time"
)

// EventStore persists the retained event log.
type EventStore interface {
	// InsertEvent stores a new event and returns the persisted record (with ID and CreatedAt).
	// Returns ErrBodyTooLarge when Body exceeds the driver body-size cap,
	// or ErrHeadersTooLarge when the encoded headers exceed the header cap.
	InsertEvent(ctx context.Context, e NewEvent) (Event, error)

	// GetEvent returns one event by ID, or ErrNotFound.
	GetEvent(ctx context.Context, id int64) (Event, error)

	// ListEvents returns events newest-first using a keyset cursor.
	// Listed events omit Body; use GetEvent for the payload.
	ListEvents(ctx context.Context, opts ListEventsOpts) ([]Event, error)

	// CountEvents returns how many events are stored. When since is non-zero,
	// only events with CreatedAt >= since are counted.
	CountEvents(ctx context.Context, since time.Time) (int64, error)

	// PurgeOlderThan deletes events (and their finished job/attempt history per
	// driver rules) with CreatedAt strictly before cutoff. Returns how many
	// events were removed.
	PurgeOlderThan(ctx context.Context, cutoff time.Time) (int64, error)
}
