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

// ResultFunc observes every forwarding attempt. It runs on the worker
// goroutine after the engine-owned collector has recorded status and
// output; keep it fast. It must not insert attempts or call
// CompleteJob/FailJob — the engine is the sole finalization owner.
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
		// Record metadata for the engine's finalization transaction. A
		// missing event never reaches this path, so those attempts keep
		// a NULL http_status. Status 0 (no response) is also stored as
		// NULL, not 0.
		postkeep.RecordAttempt(ctx, attemptMeta(res))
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
	if err := f.UseMeter(c.Meter()); err != nil {
		return err
	}
	return postkeep.Register(c, f.Kind(), Handler(c.Store(), f, onResult))
}

func attemptMeta(res Result) store.AttemptMeta {
	meta := store.AttemptMeta{Output: res.Body, OutputTruncated: res.Truncated}
	if res.StatusCode != 0 {
		code := res.StatusCode
		meta.HTTPStatus = &code
	}
	return meta
}
