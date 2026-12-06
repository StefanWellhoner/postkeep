package sqlite

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	msqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// Timestamps are stored as UTC Unix nanoseconds.
func toNanos(t time.Time) int64   { return t.UTC().UnixNano() }
func fromNanos(n int64) time.Time { return time.Unix(0, n).UTC() }
func nullNanos(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := fromNanos(n.Int64)
	return &t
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

func encodeHeaders(h map[string]string) (string, error) {
	if len(h) == 0 {
		return "{}", nil
	}
	b, err := json.Marshal(h)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func toEvent(r Event) (store.Event, error) {
	var h map[string]string
	if r.Headers != "" && r.Headers != "{}" {
		if err := json.Unmarshal([]byte(r.Headers), &h); err != nil {
			return store.Event{}, fmt.Errorf("sqlite: decode headers of event %d: %w", r.ID, err)
		}
	}
	return store.Event{
		ID:             r.ID,
		CreatedAt:      fromNanos(r.CreatedAt),
		Source:         r.Source,
		Endpoint:       r.Endpoint,
		ContentType:    r.ContentType,
		Headers:        h,
		Body:           nilIfEmpty(r.Body),
		DedupeKey:      r.DedupeKey,
		DuplicateCount: int(r.DuplicateCount),
	}, nil
}

// toListedEvent maps a list-query row, which deliberately omits body.
func toListedEvent(id, createdAt int64, source, endpoint, contentType, headers, dedupeKey string, duplicateCount int64) (store.Event, error) {
	return toEvent(Event{
		ID: id, CreatedAt: createdAt, Source: source, Endpoint: endpoint,
		ContentType: contentType, Headers: headers, DedupeKey: dedupeKey,
		DuplicateCount: duplicateCount,
	})
}

func toJob(r Job) store.Job {
	j := store.Job{
		ID:                  r.ID,
		Queue:               r.Queue,
		Kind:                r.Kind,
		Args:                nilIfEmpty(r.Args),
		State:               store.JobState(r.State),
		Attempt:             int(r.Attempt),
		MaxAttempts:         int(r.MaxAttempts),
		OriginalMaxAttempts: int(r.OriginalMaxAttempts),
		ScheduledAt:         fromNanos(r.ScheduledAt),
		LeaseOwner:          r.LeaseOwner,
		LeaseExpiresAt:      nullNanos(r.LeaseExpiresAt),
		LastError:           r.LastError,
		CreatedAt:           fromNanos(r.CreatedAt),
		UpdatedAt:           fromNanos(r.UpdatedAt),
	}
	if r.EventID.Valid {
		id := r.EventID.Int64
		j.EventID = &id
	}
	return j
}

func toJobs(rs []Job) []store.Job {
	out := make([]store.Job, 0, len(rs))
	for _, r := range rs {
		out = append(out, toJob(r))
	}
	return out
}

func toAttempt(r JobAttempt) store.Attempt {
	a := store.Attempt{
		ID:              r.ID,
		JobID:           r.JobID,
		Number:          int(r.Number),
		StartedAt:       fromNanos(r.StartedAt),
		FinishedAt:      fromNanos(r.FinishedAt),
		Error:           r.Error,
		Output:          nilIfEmpty(r.Output),
		OutputTruncated: r.OutputTruncated != 0,
	}
	// A stored 0 is treated as absent; missing HTTP metadata is NULL, not 0.
	if r.HttpStatus.Valid && r.HttpStatus.Int64 != 0 {
		v := int(r.HttpStatus.Int64)
		a.HTTPStatus = &v
	}
	if r.OutputOriginalSize.Valid {
		v := r.OutputOriginalSize.Int64
		a.OutputOriginalSize = &v
	}
	return a
}

func toQueue(r Queue) store.Queue {
	return store.Queue{
		ID:        r.ID,
		Name:      r.Name,
		Paused:    r.Paused != 0,
		CreatedAt: fromNanos(r.CreatedAt),
		UpdatedAt: fromNanos(r.UpdatedAt),
	}
}

// mapErr wraps err with op and translates driver errors into store sentinels:
// no rows → ErrNotFound, UNIQUE/PRIMARY KEY violations → ErrConflict, and
// FOREIGN KEY violations → ErrNotFound (a referenced row is missing).
func mapErr(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("sqlite: %s: %w", op, store.ErrNotFound)
	}
	var se *msqlite.Error
	if errors.As(err, &se) {
		switch se.Code() {
		case sqlite3.SQLITE_CONSTRAINT_UNIQUE, sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY:
			return fmt.Errorf("sqlite: %s: %w: %w", op, store.ErrConflict, err)
		case sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY:
			return fmt.Errorf("sqlite: %s: %w: %w", op, store.ErrNotFound, err)
		}
	}
	return fmt.Errorf("sqlite: %s: %w", op, err)
}
