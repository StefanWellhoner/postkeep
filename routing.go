package postkeep

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// EventArgs is the job args payload of every job a Rule enqueues. Register
// handlers for routed kinds with Register[EventArgs] and load the event with
// Client.Store().GetEvent (the job's EventID is set too).
type EventArgs struct {
	EventID int64 `json:"event_id"`
}

// Rule routes matching events to one job kind on one queue. An event matches
// when Source is equal, Endpoint is empty or equal, and every Headers entry
// is present with an equal value (header names compare case-insensitively).
type Rule struct {
	Name        string // optional; used in logs
	Source      string // required, e.g. "webhook"
	Endpoint    string // optional named input endpoint
	Headers     map[string]string
	Kind        string // required job kind
	Queue       string // empty means DefaultQueue
	MaxAttempts int    // <= 0 means the store default
}

// Matches reports whether e satisfies the rule.
func (r Rule) Matches(e store.Event) bool {
	if e.Source != r.Source {
		return false
	}
	if r.Endpoint != "" && e.Endpoint != r.Endpoint {
		return false
	}
	for k, want := range r.Headers {
		if got, ok := headerValue(e.Headers, k); !ok || got != want {
			return false
		}
	}
	return true
}

func headerValue(h map[string]string, name string) (string, bool) {
	if v, ok := h[name]; ok {
		return v, true
	}
	for k, v := range h {
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return "", false
}

// AddRule appends a routing rule. Rules are evaluated in the order added and
// every matching rule enqueues one job.
func (c *Client) AddRule(r Rule) error {
	if r.Source == "" {
		return errors.New("postkeep: add rule: source is required")
	}
	if r.Kind == "" {
		return errors.New("postkeep: add rule: kind is required")
	}
	if r.Queue == "" {
		r.Queue = DefaultQueue
	}
	r.Headers = maps.Clone(r.Headers)
	c.mu.Lock()
	c.rules = append(c.rules, r)
	c.mu.Unlock()
	c.addQueue(r.Queue)
	return nil
}

// Ingest stores e and enqueues one job per matching rule, in a single store
// transaction. It returns the stored event and the jobs it produced (empty
// when no rule matches).
//
// A redelivery (non-empty DedupeKey matching a live event on the same Source
// and Endpoint) stores nothing and enqueues nothing: Ingest returns the
// original event, with DuplicateCount > 0, and no jobs (ADR-0007).
func (c *Client) Ingest(ctx context.Context, e store.NewEvent) (store.Event, []store.Job, error) {
	var (
		ev   store.Event
		jobs []store.Job
	)
	err := c.store.WithTx(ctx, func(tx store.Store) error {
		var err error
		if ev, err = tx.InsertEvent(ctx, e); err != nil {
			return err
		}
		if ev.DuplicateCount > 0 {
			return nil
		}
		jobs, err = c.route(ctx, tx, ev)
		return err
	})
	if err != nil {
		return store.Event{}, nil, fmt.Errorf("postkeep: ingest: %w", err)
	}
	if ev.DuplicateCount > 0 {
		c.metrics.duplicates.Add(ctx, 1, metric.WithAttributes(attribute.String("source", ev.Source)))
		c.log.Info().Ctx(ctx).Int64("event_id", ev.ID).Str("source", ev.Source).Str("endpoint", ev.Endpoint).
			Int("duplicate_count", ev.DuplicateCount).Msg("duplicate delivery suppressed")
		return ev, nil, nil
	}
	c.wake()
	c.metrics.ingested.Add(ctx, 1, metric.WithAttributes(attribute.String("source", ev.Source)))
	c.log.Info().Ctx(ctx).Int64("event_id", ev.ID).Str("source", ev.Source).Str("endpoint", ev.Endpoint).
		Int("jobs", len(jobs)).Msg("event ingested")
	return ev, jobs, nil
}

// Replay re-runs the current rules against a stored event and enqueues a new
// job per matching rule (earlier jobs are left untouched). It returns
// store.ErrNotFound (wrapped) for an unknown event.
func (c *Client) Replay(ctx context.Context, eventID int64) ([]store.Job, error) {
	var jobs []store.Job
	err := c.store.WithTx(ctx, func(tx store.Store) error {
		ev, err := tx.GetEvent(ctx, eventID)
		if err != nil {
			return err
		}
		jobs, err = c.route(ctx, tx, ev)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("postkeep: replay event %d: %w", eventID, err)
	}
	c.wake()
	c.log.Info().Ctx(ctx).Int64("event_id", eventID).Int("jobs", len(jobs)).Msg("event replayed")
	return jobs, nil
}

func (c *Client) route(ctx context.Context, tx store.Store, ev store.Event) ([]store.Job, error) {
	c.mu.RLock()
	rules := append([]Rule(nil), c.rules...)
	c.mu.RUnlock()

	args, err := json.Marshal(EventArgs{EventID: ev.ID})
	if err != nil {
		return nil, err
	}
	jobs := []store.Job{}
	for _, r := range rules {
		if !r.Matches(ev) {
			continue
		}
		id := ev.ID
		j, err := tx.EnqueueJob(ctx, store.NewJob{
			Queue:       r.Queue,
			Kind:        r.Kind,
			Args:        args,
			EventID:     &id,
			MaxAttempts: r.MaxAttempts,
		})
		if err != nil {
			return nil, fmt.Errorf("rule %q: %w", r.Name, err)
		}
		jobs = append(jobs, j)
	}
	return jobs, nil
}
