package store

import (
	"context"
	"time"
)

// EventStore persists the retained event log.
type EventStore interface {
	// InsertEvent stores a new event and returns the persisted record (with ID and CreatedAt).
	// When e has a non-empty DedupeKey and a live event already has the same
	// (Source, Endpoint, DedupeKey), nothing new is stored: that event's
	// DuplicateCount is incremented and the original event (its body and
	// headers) is returned. A returned DuplicateCount of 0 means e was stored
	// as a new event (ADR-0007).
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

	// CountEventsMatching returns how many events match opts. Limit and Before
	// are ignored; the other fields use the same rules as ListEvents.
	CountEventsMatching(ctx context.Context, opts ListEventsOpts) (int64, error)

	// ListEventEndpoints returns the distinct non-empty Endpoint values,
	// sorted, across every stored event (filters are not applied).
	ListEventEndpoints(ctx context.Context) ([]string, error)

	// PurgeOlderThan deletes events (and their finished job/attempt history per
	// driver rules) with CreatedAt strictly before cutoff. Returns how many
	// events were removed.
	PurgeOlderThan(ctx context.Context, cutoff time.Time) (int64, error)
}
