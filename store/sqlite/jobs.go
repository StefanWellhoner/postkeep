package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// leaseExpiredError is recorded on the attempt (and job) when RescueExpired
// reclaims a job whose worker stopped extending its lease.
const leaseExpiredError = "lease expired"

// EnqueueJob implements store.JobStore. The queue is created if missing.
// MaxAttempts <= 0 is stored as 1. A missing EventID fails with ErrNotFound.
func (s *session) EnqueueJob(ctx context.Context, j store.NewJob) (store.Job, error) {
	if j.Queue == "" {
		return store.Job{}, fmt.Errorf("sqlite: enqueue job: %w", errEmptyQueueName)
	}
	if j.Kind == "" {
		return store.Job{}, errors.New("sqlite: enqueue job: kind is required")
	}
	now := s.now()
	scheduled := j.ScheduledAt
	if scheduled.IsZero() {
		scheduled = now
	}
	maxAttempts := j.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = defaultMaxAttempts
	}
	var eventID sql.NullInt64
	if j.EventID != nil {
		eventID = sql.NullInt64{Int64: *j.EventID, Valid: true}
	}
	var out store.Job
	err := s.write(ctx, func(q *Queries, wake *bool) error {
		if _, err := q.EnsureQueue(ctx, EnsureQueueParams{Name: j.Queue, Now: toNanos(now)}); err != nil {
			return mapErr("enqueue job: ensure queue", err)
		}
		r, err := q.InsertJob(ctx, InsertJobParams{
			Queue:       j.Queue,
			Kind:        j.Kind,
			Args:        nonNilBytes(j.Args),
			EventID:     eventID,
			MaxAttempts: int64(maxAttempts),
			ScheduledAt: toNanos(scheduled),
			Now:         toNanos(now),
		})
		if err != nil {
			return mapErr("enqueue job", err)
		}
		out = toJob(r)
		*wake = true
		return nil
	})
	return out, err
}

// ClaimJobs implements store.JobStore. Due pending jobs (ScheduledAt <= now)
// are claimed oldest-scheduled first with one UPDATE...RETURNING inside a
// BEGIN IMMEDIATE transaction, so concurrent claimers never share a job.
// An unknown queue yields an empty slice.
func (s *session) ClaimJobs(ctx context.Context, opts store.ClaimOpts) ([]store.Job, error) {
	if opts.WorkerID == "" {
		return nil, errors.New("sqlite: claim jobs: worker id is required")
	}
	if opts.Lease <= 0 {
		return nil, errors.New("sqlite: claim jobs: lease must be positive")
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 1
	}
	now := s.now()
	out := []store.Job{}
	err := s.write(ctx, func(q *Queries, _ *bool) error {
		qr, err := q.GetQueueByName(ctx, opts.Queue)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return mapErr(fmt.Sprintf("claim jobs: queue %q", opts.Queue), err)
		}
		if qr.Paused != 0 {
			return fmt.Errorf("sqlite: claim jobs: queue %q: %w", opts.Queue, store.ErrQueuePaused)
		}
		rs, err := q.ClaimJobs(ctx, ClaimJobsParams{
			WorkerID:       opts.WorkerID,
			LeaseExpiresAt: toNanos(now.Add(opts.Lease)),
			Now:            toNanos(now),
			Queue:          opts.Queue,
			Limit:          int64(limit),
		})
		if err != nil {
			return mapErr(fmt.Sprintf("claim jobs: queue %q", opts.Queue), err)
		}
		// RETURNING order is unspecified; restore claim order.
		slices.SortFunc(rs, func(a, b Job) int {
			if a.ScheduledAt != b.ScheduledAt {
				return cmpInt64(a.ScheduledAt, b.ScheduledAt)
			}
			return cmpInt64(a.ID, b.ID)
		})
		out = toJobs(rs)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func cmpInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// ExtendLease implements store.JobStore. Returns ErrNotFound for an unknown job
// and ErrConflict when the job is not running under WorkerID.
func (s *session) ExtendLease(ctx context.Context, opts store.ExtendLeaseOpts) (store.Job, error) {
	if opts.Lease <= 0 {
		return store.Job{}, errors.New("sqlite: extend lease: lease must be positive")
	}
	now := s.now()
	var out store.Job
	err := s.write(ctx, func(q *Queries, _ *bool) error {
		r, err := q.ExtendLease(ctx, ExtendLeaseParams{
			LeaseExpiresAt: toNanos(now.Add(opts.Lease)),
			Now:            toNanos(now),
			ID:             opts.JobID,
			WorkerID:       opts.WorkerID,
		})
		if errors.Is(err, sql.ErrNoRows) {
			return notHeld(ctx, q, "extend lease", opts.JobID)
		}
		if err != nil {
			return mapErr(fmt.Sprintf("extend lease of job %d", opts.JobID), err)
		}
		out = toJob(r)
		return nil
	})
	return out, err
}

// notHeld explains why a guarded UPDATE matched no row: the job is missing
// (ErrNotFound) or in the wrong state / owned by someone else (ErrConflict).
func notHeld(ctx context.Context, q *Queries, op string, id int64) error {
	j, err := q.GetJob(ctx, id)
	if err != nil {
		return mapErr(fmt.Sprintf("%s: job %d", op, id), err)
	}
	return fmt.Errorf("sqlite: %s: job %d is %s (lease owner %q): %w", op, id, j.State, j.LeaseOwner, store.ErrConflict)
}

// runningJob loads a job that must be running, for Complete/Fail.
func runningJob(ctx context.Context, q *Queries, op string, id int64) (Job, error) {
	j, err := q.GetJob(ctx, id)
	if err != nil {
		return Job{}, mapErr(fmt.Sprintf("%s: job %d", op, id), err)
	}
	if j.State != string(store.JobStateRunning) {
		return Job{}, fmt.Errorf("sqlite: %s: job %d is %s, not running: %w", op, id, j.State, store.ErrConflict)
	}
	return j, nil
}

func attemptStart(j Job, now time.Time) int64 {
	if j.AttemptedAt.Valid {
		return j.AttemptedAt.Int64
	}
	return toNanos(now)
}

func bool01(v bool) int64 {
	if v {
		return 1
	}
	return 0
}

// insertJobAttempt appends one attempt inside the caller's write transaction,
// applying the 64 KiB output cap and recording HTTP / truncation metadata.
// A missing or zero HTTP status is stored as NULL, never 0.
func insertJobAttempt(ctx context.Context, q *Queries, j Job, now time.Time, errMsg string, meta store.AttemptMeta) error {
	out, truncated, orig := store.BoundAttemptOutput(meta.Output, meta.OutputTruncated)
	params := InsertAttemptParams{
		JobID:           j.ID,
		Number:          j.Attempt,
		StartedAt:       attemptStart(j, now),
		FinishedAt:      toNanos(now),
		Error:           errMsg,
		Output:          out,
		OutputTruncated: bool01(truncated),
	}
	if meta.HTTPStatus != nil && *meta.HTTPStatus != 0 {
		params.HttpStatus = sql.NullInt64{Int64: int64(*meta.HTTPStatus), Valid: true}
	}
	if meta.HTTPStatus != nil || meta.Output != nil || meta.OutputTruncated {
		params.OutputOriginalSize = sql.NullInt64{Int64: orig, Valid: true}
	}
	_, err := q.InsertAttempt(ctx, params)
	return err
}

// CompleteJob implements store.JobStore. The job must be running (else ErrConflict).
// Output is capped at store.MaxAttemptOutputBytes (64 KiB).
func (s *session) CompleteJob(ctx context.Context, opts store.CompleteOpts) (store.Job, error) {
	now := s.now()
	var out store.Job
	err := s.write(ctx, func(q *Queries, _ *bool) error {
		const op = "complete job"
		j, err := runningJob(ctx, q, op, opts.JobID)
		if err != nil {
			return err
		}
		if err := insertJobAttempt(ctx, q, j, now, "", opts.AttemptMeta); err != nil {
			return mapErr(fmt.Sprintf("%s %d: record attempt", op, j.ID), err)
		}
		r, err := q.FinishJob(ctx, FinishJobParams{
			State:     string(store.JobStateCompleted),
			LastError: j.LastError,
			Now:       toNanos(now),
			ID:        j.ID,
		})
		if err != nil {
			return mapErr(fmt.Sprintf("%s %d", op, j.ID), err)
		}
		out = toJob(r)
		return nil
	})
	return out, err
}

// FailJob implements store.JobStore. The job must be running (else ErrConflict).
// With RetryAt set and MaxAttempt false the job returns to pending at *RetryAt
// (and claim loops are woken); otherwise it becomes failed. Output is capped
// at store.MaxAttemptOutputBytes (64 KiB).
func (s *session) FailJob(ctx context.Context, opts store.FailOpts) (store.Job, error) {
	now := s.now()
	var out store.Job
	err := s.write(ctx, func(q *Queries, wake *bool) error {
		const op = "fail job"
		j, err := runningJob(ctx, q, op, opts.JobID)
		if err != nil {
			return err
		}
		if err := insertJobAttempt(ctx, q, j, now, opts.Error, opts.AttemptMeta); err != nil {
			return mapErr(fmt.Sprintf("%s %d: record attempt", op, j.ID), err)
		}
		var r Job
		if opts.RetryAt != nil && !opts.MaxAttempt {
			r, err = q.RetryJob(ctx, RetryJobParams{
				ScheduledAt: toNanos(*opts.RetryAt),
				LastError:   opts.Error,
				Now:         toNanos(now),
				ID:          j.ID,
			})
			*wake = true
		} else {
			r, err = q.FinishJob(ctx, FinishJobParams{
				State:     string(store.JobStateFailed),
				LastError: opts.Error,
				Now:       toNanos(now),
				ID:        j.ID,
			})
		}
		if err != nil {
			return mapErr(fmt.Sprintf("%s %d", op, j.ID), err)
		}
		out = toJob(r)
		return nil
	})
	return out, err
}

// CancelJob implements store.JobStore. Only pending or running jobs can be
// cancelled; finished jobs yield ErrConflict.
func (s *session) CancelJob(ctx context.Context, id int64) (store.Job, error) {
	now := s.now()
	var out store.Job
	err := s.write(ctx, func(q *Queries, _ *bool) error {
		r, err := q.CancelJob(ctx, CancelJobParams{Now: toNanos(now), ID: id})
		if errors.Is(err, sql.ErrNoRows) {
			return notHeld(ctx, q, "cancel job", id)
		}
		if err != nil {
			return mapErr(fmt.Sprintf("cancel job %d", id), err)
		}
		out = toJob(r)
		return nil
	})
	return out, err
}

// GetJob implements store.JobStore.
func (s *session) GetJob(ctx context.Context, id int64) (store.Job, error) {
	r, err := s.read().GetJob(ctx, id)
	if err != nil {
		return store.Job{}, mapErr(fmt.Sprintf("get job %d", id), err)
	}
	return toJob(r), nil
}

// ListJobs implements store.JobStore (newest first, keyset on CreatedAt, ID).
func (s *session) ListJobs(ctx context.Context, opts store.ListJobsOpts) ([]store.Job, error) {
	limit := listLimit(opts.Limit)
	var (
		rs  []Job
		err error
	)
	if c := opts.Before; c != nil {
		rs, err = s.read().ListJobsBefore(ctx, ListJobsBeforeParams{
			Queue:           opts.Queue,
			State:           string(opts.State),
			CursorCreatedAt: toNanos(c.CreatedAt),
			CursorID:        c.ID,
			Limit:           limit,
		})
	} else {
		rs, err = s.read().ListJobs(ctx, ListJobsParams{Queue: opts.Queue, State: string(opts.State), Limit: limit})
	}
	if err != nil {
		return nil, mapErr("list jobs", err)
	}
	return toJobs(rs), nil
}

// ListJobsByEvent implements store.JobStore (oldest first). A non-positive
// limit uses store.DefaultListJobsByEventLimit; the query is always bounded.
func (s *session) ListJobsByEvent(ctx context.Context, eventID int64, limit int) ([]store.Job, error) {
	rs, err := s.read().ListJobsByEvent(ctx, ListJobsByEventParams{
		EventID: sql.NullInt64{Int64: eventID, Valid: true},
		Limit:   listBound(limit, store.DefaultListJobsByEventLimit),
	})
	if err != nil {
		return nil, mapErr(fmt.Sprintf("list jobs of event %d", eventID), err)
	}
	return toJobs(rs), nil
}

// ListAttempts implements store.JobStore (oldest first). A non-positive
// limit uses store.DefaultListAttemptsLimit; the query is always bounded.
func (s *session) ListAttempts(ctx context.Context, jobID int64, limit int) ([]store.Attempt, error) {
	rs, err := s.read().ListAttempts(ctx, ListAttemptsParams{
		JobID: jobID,
		Limit: listBound(limit, store.DefaultListAttemptsLimit),
	})
	if err != nil {
		return nil, mapErr(fmt.Sprintf("list attempts of job %d", jobID), err)
	}
	out := make([]store.Attempt, 0, len(rs))
	for _, r := range rs {
		out = append(out, toAttempt(r))
	}
	return out, nil
}

// RescueExpired implements store.JobStore. Running jobs whose lease expired at
// or before now get a "lease expired" attempt recorded. When Attempt is still
// below MaxAttempts the job returns to pending, claimable immediately (no
// backoff). When Attempt >= MaxAttempts it is finished as failed — the same
// terminal path FailJob uses on a final handler failure. The returned count
// includes both reclaimed and failed jobs. Callers invoke it periodically;
// the driver runs no background goroutine.
func (s *session) RescueExpired(ctx context.Context, now time.Time) (int64, error) {
	var n int64
	err := s.write(ctx, func(q *Queries, wake *bool) error {
		rs, err := q.ListExpiredLeases(ctx, toNanos(now))
		if err != nil {
			return mapErr("rescue expired: list", err)
		}
		for _, j := range rs {
			if err := insertJobAttempt(ctx, q, j, now, leaseExpiredError, store.AttemptMeta{}); err != nil {
				return mapErr(fmt.Sprintf("rescue expired: job %d: record attempt", j.ID), err)
			}
			if j.Attempt >= j.MaxAttempts {
				if _, err := q.FinishJob(ctx, FinishJobParams{
					State:     string(store.JobStateFailed),
					LastError: leaseExpiredError,
					Now:       toNanos(s.now()),
					ID:        j.ID,
				}); err != nil {
					return mapErr(fmt.Sprintf("rescue expired: job %d: fail at max attempts", j.ID), err)
				}
				continue
			}
			if _, err := q.RetryJob(ctx, RetryJobParams{
				ScheduledAt: toNanos(now),
				LastError:   leaseExpiredError,
				Now:         toNanos(s.now()),
				ID:          j.ID,
			}); err != nil {
				return mapErr(fmt.Sprintf("rescue expired: job %d", j.ID), err)
			}
		}
		n = int64(len(rs))
		if n > 0 {
			*wake = true
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
