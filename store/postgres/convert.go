package postgres

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// Postgres SQLSTATE codes the driver maps to store sentinels.
const (
	pgUniqueViolation     = "23505"
	pgForeignKeyViolation = "23503"
	// pgInsufficientPrivilege is raised when the role lacks a privilege,
	// such as CREATE on the database for CREATE SCHEMA.
	pgInsufficientPrivilege = "42501"
)

// toDBTime normalises t to what timestamptz stores: UTC, truncated (never
// rounded, which is what Postgres would do) to microseconds.
func toDBTime(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// boundTime converts a filter bound to microseconds, rounding up. Stored
// times are whole microseconds, so for any stored v, v >= t exactly when
// v >= boundTime(t), and v < t exactly when v < boundTime(t). Both inclusive
// lower bounds and exclusive upper bounds keep their meaning at nanosecond
// input precision.
func boundTime(t time.Time) time.Time {
	v := toDBTime(t)
	if v.Before(t) {
		v = v.Add(time.Microsecond)
	}
	return v
}

// optBound maps a zero time to NULL (no filter) and anything else to
// boundTime.
func optBound(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	v := boundTime(t)
	return &v
}

func nonNilBytes(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}

func nilIfEmpty(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	return b
}

// encodeHeaders returns the Go JSON encoding of h. The header cap is measured
// on this encoding (as in store/sqlite), not on jsonb's normalised form.
func encodeHeaders(h map[string]string) ([]byte, error) {
	if len(h) == 0 {
		return []byte("{}"), nil
	}
	return json.Marshal(h)
}

func decodeHeaders(id int64, raw []byte) (map[string]string, error) {
	var h map[string]string
	if err := json.Unmarshal(raw, &h); err != nil {
		return nil, fmt.Errorf("postgres: decode headers of event %d: %w", id, err)
	}
	if len(h) == 0 {
		return nil, nil
	}
	return h, nil
}

func toEvent(r PostkeepEvent) (store.Event, error) {
	h, err := decodeHeaders(r.ID, r.Headers)
	if err != nil {
		return store.Event{}, err
	}
	return store.Event{
		ID:             r.ID,
		CreatedAt:      r.CreatedAt.UTC(),
		Source:         r.Source,
		Endpoint:       r.Endpoint,
		ContentType:    r.ContentType,
		Headers:        h,
		Body:           nilIfEmpty(r.Body),
		DedupeKey:      r.DedupeKey,
		DuplicateCount: int(r.DuplicateCount),
	}, nil
}

// toListedEvent maps a list row, which deliberately omits the body.
func toListedEvent(r ListEventsRow) (store.Event, error) {
	return toEvent(PostkeepEvent{
		ID: r.ID, CreatedAt: r.CreatedAt, Source: r.Source, Endpoint: r.Endpoint,
		ContentType: r.ContentType, Headers: r.Headers, DedupeKey: r.DedupeKey,
		DuplicateCount: r.DuplicateCount,
	})
}

// mapErr wraps err with op and translates driver errors into store
// sentinels: no rows becomes ErrNotFound, a unique violation ErrConflict,
// and a foreign key violation ErrNotFound (a referenced row is missing).
func mapErr(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("postgres: %s: %w", op, store.ErrNotFound)
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case pgUniqueViolation:
			return fmt.Errorf("postgres: %s: %w: %w", op, store.ErrConflict, err)
		case pgForeignKeyViolation:
			return fmt.Errorf("postgres: %s: %w: %w", op, store.ErrNotFound, err)
		}
	}
	return fmt.Errorf("postgres: %s: %w", op, err)
}

func toJob(r PostkeepJob) store.Job {
	j := store.Job{
		ID:                  r.ID,
		Queue:               r.Queue,
		Kind:                r.Kind,
		Args:                nilIfEmpty(r.Args),
		State:               store.JobState(r.State),
		Attempt:             int(r.Attempt),
		MaxAttempts:         int(r.MaxAttempts),
		OriginalMaxAttempts: int(r.OriginalMaxAttempts),
		ScheduledAt:         r.ScheduledAt.UTC(),
		LeaseOwner:          r.LeaseOwner,
		LastError:           r.LastError,
		CreatedAt:           r.CreatedAt.UTC(),
		UpdatedAt:           r.UpdatedAt.UTC(),
	}
	if r.LeaseExpiresAt != nil {
		t := r.LeaseExpiresAt.UTC()
		j.LeaseExpiresAt = &t
	}
	if r.EventID.Valid {
		id := r.EventID.Int64
		j.EventID = &id
	}
	return j
}

func toJobs(rs []PostkeepJob) []store.Job {
	out := make([]store.Job, 0, len(rs))
	for _, r := range rs {
		out = append(out, toJob(r))
	}
	return out
}

func toAttempt(r PostkeepJobAttempt) store.Attempt {
	a := store.Attempt{
		ID:              r.ID,
		JobID:           r.JobID,
		Number:          int(r.Number),
		StartedAt:       r.StartedAt.UTC(),
		FinishedAt:      r.FinishedAt.UTC(),
		Error:           r.Error,
		Output:          nilIfEmpty(r.Output),
		OutputTruncated: r.OutputTruncated,
	}
	// Missing HTTP metadata is NULL, never 0.
	if r.HttpStatus.Valid && r.HttpStatus.Int32 != 0 {
		v := int(r.HttpStatus.Int32)
		a.HTTPStatus = &v
	}
	if r.OutputOriginalSize.Valid {
		v := r.OutputOriginalSize.Int64
		a.OutputOriginalSize = &v
	}
	return a
}

func toQueue(r PostkeepQueue) store.Queue {
	return store.Queue{
		ID:        r.ID,
		Name:      r.Name,
		Paused:    r.Paused,
		CreatedAt: r.CreatedAt.UTC(),
		UpdatedAt: r.UpdatedAt.UTC(),
	}
}
