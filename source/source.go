// Package source defines the contract for Postkeep inputs: anything that
// receives events from an outside sender (HTTP webhooks today; Kafka, NATS and
// similar later) and hands them to Postkeep.
//
// # Ack after commit
//
// A Source must only acknowledge a delivery to its sender after the event has
// been durably committed. In practice that means: call [Ingester.Ingest]
// (satisfied by *postkeep.Client), and ack only when it returns a nil error.
// Client.Ingest returns only after the event and its routed jobs are committed
// in one store transaction, so a nil error means the event is safe.
//
// If the commit fails, the Source must not ack. It should instead signal
// failure in whatever way makes the sender retry (for example an HTTP 5xx, or
// leaving a broker message un-acked). Postkeep never acks on a Source's behalf
// and there is no auto-ack helper that hides the failure case; [Deliver] is a
// thin helper that encodes the ordering and returns the commit error unchanged.
//
// Acking before the commit, or acking regardless of the result, can lose
// events and breaks this contract.
//
// Retries mean a sender may deliver the same event more than once. Sources
// should set [store.NewEvent.DedupeKey] when the sender provides a delivery ID;
// a redelivery with the same key, source and endpoint is then folded into the
// original event (no new event, no new jobs) and Ingest returns the original
// event, so the source can answer it exactly like the first delivery
// (ADR-0007).
//
// Sink (outbound delivery) is not defined yet; it comes with outbound targets
// (PK-33).
package source

import (
	"context"
	"errors"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// Ingester durably commits an inbound event. *postkeep.Client satisfies it.
//
// Ingest must return a nil error only once the event is committed; a non-nil
// error means the event was not stored and the sender must not be acked.
//
// The interface lives here, not in the root package, so that source (and
// implementations such as source/webhook) never import postkeep, and postkeep
// may import source without an import cycle.
type Ingester interface {
	Ingest(ctx context.Context, e store.NewEvent) (store.Event, []store.Job, error)
}

// Source receives events from an outside sender and commits them through an
// Ingester, acking each delivery only after its commit succeeds (see the
// package documentation).
type Source interface {
	// Name identifies the source, for logs and the stored event's Source field.
	Name() string
	// Run receives deliveries and commits them through in until ctx is
	// cancelled or a fatal error occurs. It returns nil on clean shutdown.
	Run(ctx context.Context, in Ingester) error
}

// AckFunc acknowledges one delivery to its sender. It receives the committed
// event.
type AckFunc func(ctx context.Context, ev store.Event) error

// ErrNilIngester is returned by Deliver when no Ingester is given.
var ErrNilIngester = errors.New("source: nil ingester")

// Deliver commits e through in and, only if the commit succeeds, calls ack with
// the committed event. If Ingest fails, ack is not called and the Ingest error
// is returned unchanged so the Source can tell its sender to retry. An error
// from ack is returned as is; the event is already committed at that point, so
// a sender retry yields a duplicate rather than a loss.
func Deliver(ctx context.Context, in Ingester, e store.NewEvent, ack AckFunc) (store.Event, error) {
	if in == nil {
		return store.Event{}, ErrNilIngester
	}
	ev, _, err := in.Ingest(ctx, e)
	if err != nil {
		return store.Event{}, err
	}
	if ack != nil {
		if err := ack(ctx, ev); err != nil {
			return ev, err
		}
	}
	return ev, nil
}
