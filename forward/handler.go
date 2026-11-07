package forward

import (
	"context"
	"errors"
	"fmt"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// EventGetter loads the event a forwarding job points at.
type EventGetter interface {
	GetEvent(ctx context.Context, id int64) (store.Event, error)
}

// ResultFunc observes every forwarding attempt. It is the seam for
// recording attempt status and output on the timeline (PK-35). It runs on
// the worker goroutine; keep it fast.
type ResultFunc func(ctx context.Context, res Result, err error)

// Handler returns a job handler that loads the job's event and forwards its
// original body bytes with f. Only f's configured headers are sent; the
// event's inbound headers are never forwarded. A missing event or a blocked
// destination fails the job permanently; other failures are retried by the
// job engine. onResult may be nil.
func Handler(events EventGetter, f *Forwarder, onResult ResultFunc) func(context.Context, postkeep.EventArgs) error {
	return func(ctx context.Context, args postkeep.EventArgs) error {
		ev, err := events.GetEvent(ctx, args.EventID)
		if err != nil {
			err = fmt.Errorf("forward %s: load event %d: %w", f.t.Name, args.EventID, err)
			if errors.Is(err, store.ErrNotFound) {
				return postkeep.Permanent(err)
			}
			return err
		}
		res, err := f.Do(ctx, ev.Body)
		if onResult != nil {
			onResult(ctx, res, err)
		}
		if errors.Is(err, ErrBlockedAddress) {
			return postkeep.Permanent(err)
		}
		return err
	}
}

// Register registers f's Handler on c under f.Kind(), loading events from
// c.Store(). Route events to it with a Rule whose Kind is f.Kind().
func Register(c *postkeep.Client, f *Forwarder, onResult ResultFunc) error {
	return postkeep.Register(c, f.Kind(), Handler(c.Store(), f, onResult))
}
