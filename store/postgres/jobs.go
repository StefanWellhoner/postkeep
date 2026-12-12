package postgres

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// defaultMaxAttempts replaces a non-positive NewJob.MaxAttempts.
const defaultMaxAttempts = 1

// EnqueueJob implements store.JobStore. The queue is created if missing.
// MaxAttempts <= 0 is stored as 1. A missing EventID fails with ErrNotFound.
// Claim loops are woken when the job is due now.
func (s *session) EnqueueJob(ctx context.Context, j store.NewJob) (store.Job, error) {
	if j.Queue == "" {
		return store.Job{}, fmt.Errorf("postgres: enqueue job: %w", errEmptyQueueName)
	}
	if j.Kind == "" {
		return store.Job{}, errors.New("postgres: enqueue job: kind is required")
	}
	if err := store.CheckJobTexts(j); err != nil {
		return store.Job{}, fmt.Errorf("postgres: enqueue job: %w", err)
	}
	now := s.now()
	scheduled := now
	if !j.ScheduledAt.IsZero() {
		scheduled = toDBTime(j.ScheduledAt)
	}
	maxAttempts := j.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = defaultMaxAttempts
	}
	var eventID pgtype.Int8
	if j.EventID != nil {
		eventID = pgtype.Int8{Int64: *j.EventID, Valid: true}
	}
	var out store.Job
	err := s.write(ctx, func(q *Queries, wake *bool) error {
		if _, err := ensureQueue(ctx, q, j.Queue, now); err != nil {
			return mapErr("enqueue job: ensure queue", err)
		}
		r, err := q.InsertJob(ctx, InsertJobParams{
			Queue:       j.Queue,
			Kind:        j.Kind,
			Args:        nonNilBytes(j.Args),
			EventID:     eventID,
			MaxAttempts: int32(min(maxAttempts, maxInt32)),
			ScheduledAt: scheduled,
			Now:         now,
		})
		if err != nil {
			return mapErr("enqueue job", err)
		}
		out = toJob(r)
		if !scheduled.After(now) {
			*wake = true
		}
		return nil
	})
	return out, err
}

const maxInt32 = 1<<31 - 1

// ClaimJobs implements store.JobStore. One short transaction reads the
// queue (unknown: empty result; paused: ErrQueuePaused) and claims up to
// Limit due pending jobs, oldest scheduled first, with one
// UPDATE ... FROM a MATERIALIZED CTE that picks the ids with LIMIT ... FOR
// UPDATE SKIP LOCKED (an IN subquery can be re-run and over-claim, PK-106).
// Concurrent claimers skip each other's rows instead of waiting, and never
// share a job.
func (s *session) ClaimJobs(ctx context.Context, opts store.ClaimOpts) ([]store.Job, error) {
	if opts.WorkerID == "" {
		return nil, errors.New("postgres: claim jobs: worker id is required")
	}
	if err := store.CheckText("worker id", opts.WorkerID); err != nil {
		return nil, fmt.Errorf("postgres: claim jobs: %w", err)
	}
	if opts.Lease <= 0 {
		return nil, errors.New("postgres: claim jobs: lease must be positive")
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 1
	}
	now := s.now()
	out := []store.Job{}
	err := s.write(ctx, func(q *Queries, _ *bool) error {
		qr, err := q.GetQueueByName(ctx, opts.Queue)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return mapErr(fmt.Sprintf("claim jobs: queue %q", opts.Queue), err)
		}
		if qr.Paused {
			return fmt.Errorf("postgres: claim jobs: queue %q: %w", opts.Queue, store.ErrQueuePaused)
		}
		rs, err := q.ClaimJobs(ctx, ClaimJobsParams{
			WorkerID:       opts.WorkerID,
			LeaseExpiresAt: toDBTime(now.Add(opts.Lease)),
			Now:            now,
			Queue:          opts.Queue,
			RowLimit:       int32(min(limit, maxInt32)),
		})
		if err != nil {
			return mapErr(fmt.Sprintf("claim jobs: queue %q", opts.Queue), err)
		}
		// RETURNING order is unspecified; restore claim order.
		slices.SortFunc(rs, func(a, b PostkeepJob) int {
			if c := a.ScheduledAt.Compare(b.ScheduledAt); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
		out = toJobs(rs)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ExtendLease implements store.JobStore. Returns ErrNotFound for an unknown
// job and ErrConflict when the job is not running under WorkerID.
func (s *session) ExtendLease(ctx context.Context, opts store.ExtendLeaseOpts) (store.Job, error) {
	if opts.Lease <= 0 {
		return store.Job{}, errors.New("postgres: extend lease: lease must be positive")
	}
	now := s.now()
	var out store.Job
	err := s.write(ctx, func(q *Queries, _ *bool) error {
		r, err := q.ExtendLease(ctx, ExtendLeaseParams{
			LeaseExpiresAt: toDBTime(now.Add(opts.Lease)),
			Now:            now,
			ID:             opts.JobID,
			WorkerID:       opts.WorkerID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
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
// (ErrNotFound) or in the wrong state or lease (ErrConflict).
func notHeld(ctx context.Context, q *Queries, op string, id int64) error {
	j, err := q.GetJob(ctx, id)
	if err != nil {
		return mapErr(fmt.Sprintf("%s: job %d", op, id), err)
	}
	return fmt.Errorf("postgres: %s: job %d is %s (lease owner %q): %w", op, id, j.State, j.LeaseOwner, store.ErrConflict)
}

// heldJob locks a job that must be running under workerID at attempt, for
// Complete and Fail. The row lock makes a second finalizer of the same lease
// wait and then see the new state. A missing job is ErrNotFound; any other
// mismatch is ErrConflict.
func heldJob(ctx context.Context, q *Queries, op string, id int64, workerID string, attempt int) (PostkeepJob, error) {
	j, err := q.GetJobForUpdate(ctx, id)
	if err != nil {
		return PostkeepJob{}, mapErr(fmt.Sprintf("%s: job %d", op, id), err)
	}
	if j.State != string(store.JobStateRunning) || j.LeaseOwner != workerID || int(j.Attempt) != attempt {
		return PostkeepJob{}, fmt.Errorf("postgres: %s: job %d is %s (lease owner %q attempt %d): %w",
			op, id, j.State, j.LeaseOwner, j.Attempt, store.ErrConflict)
	}
	return j, nil
}

// insertJobAttempt appends one attempt inside the caller's transaction,
// applying the store's output cap and recording HTTP and truncation
// metadata. A missing or zero HTTP status is stored as NULL, never 0.
func insertJobAttempt(ctx context.Context, q *Queries, j PostkeepJob, now time.Time, errMsg string, meta store.AttemptMeta) error {
	out, truncated, orig := store.BoundAttemptOutput(meta.Output, meta.OutputTruncated)
	errMsg = store.SanitizeText(errMsg)
	started := now
	if j.AttemptedAt != nil {
		started = *j.AttemptedAt
	}
	p := InsertAttemptParams{
		JobID:           j.ID,
		Number:          j.Attempt,
		StartedAt:       started,
		FinishedAt:      now,
		Error:           errMsg,
		Output:          nonNilBytes(out),
		OutputTruncated: truncated,
	}
	if meta.HTTPStatus != nil && *meta.HTTPStatus != 0 {
		p.HttpStatus = pgtype.Int4{Int32: int32(min(max(*meta.HTTPStatus, 0), maxInt32)), Valid: true}
	}
	if meta.HTTPStatus != nil || meta.Output != nil || meta.OutputTruncated {
		p.OutputOriginalSize = pgtype.Int8{Int64: orig, Valid: true}
	}
	_, err := q.InsertAttempt(ctx, p)
	return err
}

// CompleteJob implements store.JobStore. The job must be running under
// opts.WorkerID at opts.Attempt (else ErrConflict). The attempt row and the
// state change commit together.
func (s *session) CompleteJob(ctx context.Context, opts store.CompleteOpts) (store.Job, error) {
	now := s.now()
	var out store.Job
	err := s.write(ctx, func(q *Queries, _ *bool) error {
		const op = "complete job"
		j, err := heldJob(ctx, q, op, opts.JobID, opts.WorkerID, opts.Attempt)
		if err != nil {
			return err
		}
		if err := insertJobAttempt(ctx, q, j, now, "", opts.AttemptMeta); err != nil {
			return mapErr(fmt.Sprintf("%s %d: record attempt", op, j.ID), err)
		}
		r, err := q.FinishJob(ctx, FinishJobParams{
			State:     string(store.JobStateCompleted),
			LastError: j.LastError,
			Now:       now,
			ID:        j.ID,
			WorkerID:  opts.WorkerID,
			Attempt:   j.Attempt,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return notHeld(ctx, q, op, opts.JobID)
		}
		if err != nil {
			return mapErr(fmt.Sprintf("%s %d", op, j.ID), err)
		}
		out = toJob(r)
		return nil
	})
	return out, err
}

// FailJob implements store.JobStore. The job must be running under
// opts.WorkerID at opts.Attempt (else ErrConflict). With RetryAt set and
// MaxAttempt false the job returns to pending at *RetryAt and claim loops
// are woken; otherwise it becomes failed.
func (s *session) FailJob(ctx context.Context, opts store.FailOpts) (store.Job, error) {
	opts.Error = store.SanitizeText(opts.Error)
	now := s.now()
	var out store.Job
	err := s.write(ctx, func(q *Queries, wake *bool) error {
		const op = "fail job"
		j, err := heldJob(ctx, q, op, opts.JobID, opts.WorkerID, opts.Attempt)
		if err != nil {
			return err
		}
		if err := insertJobAttempt(ctx, q, j, now, opts.Error, opts.AttemptMeta); err != nil {
			return mapErr(fmt.Sprintf("%s %d: record attempt", op, j.ID), err)
		}
		var r PostkeepJob
		if opts.RetryAt != nil && !opts.MaxAttempt {
			r, err = q.RetryJob(ctx, RetryJobParams{
				ScheduledAt: toDBTime(*opts.RetryAt),
				LastError:   opts.Error,
				Now:         now,
				ID:          j.ID,
				WorkerID:    opts.WorkerID,
				Attempt:     j.Attempt,
			})
			// A retry scheduled for later sends no wake-up; the poll finds it.
			*wake = !toDBTime(*opts.RetryAt).After(now)
		} else {
			r, err = q.FinishJob(ctx, FinishJobParams{
				State:     string(store.JobStateFailed),
				LastError: opts.Error,
				Now:       now,
				ID:        j.ID,
				WorkerID:  opts.WorkerID,
				Attempt:   j.Attempt,
			})
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return notHeld(ctx, q, op, opts.JobID)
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
// cancelled; finished jobs yield ErrConflict and a missing job ErrNotFound.
func (s *session) CancelJob(ctx context.Context, id int64) (store.Job, error) {
	now := s.now()
	var out store.Job
	err := s.write(ctx, func(q *Queries, _ *bool) error {
		r, err := q.CancelJob(ctx, CancelJobParams{Now: now, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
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

// ManualRetryJob implements store.JobStore. Only failed jobs can be retried;
// any other state yields ErrConflict. Max attempts become attempt +
// original max attempts, and claim loops are woken.
//
// Before the job turns pending again, its event row is locked FOR KEY SHARE.
// That conflicts with retention's FOR UPDATE on the event, so a purge either
// skips the event or finishes deleting it first (the retry then reports
// ErrNotFound). Locking the event before the job keeps the lock order the
// same as the purge's (event, then its jobs by cascade), so the two cannot
// deadlock.
func (s *session) ManualRetryJob(ctx context.Context, id int64) (store.Job, error) {
	now := s.now()
	var out store.Job
	err := s.write(ctx, func(q *Queries, wake *bool) error {
		const op = "manual retry job"
		eventID, err := q.GetJobEventID(ctx, id)
		if err != nil {
			return mapErr(fmt.Sprintf("%s %d", op, id), err)
		}
		if eventID.Valid {
			if _, err := q.LockEventKeyShare(ctx, eventID.Int64); err != nil {
				return mapErr(fmt.Sprintf("%s %d: lock event %d", op, id, eventID.Int64), err)
			}
		}
		r, err := q.ManualRetryJob(ctx, ManualRetryJobParams{Now: now, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return notHeld(ctx, q, op, id)
		}
		if err != nil {
			return mapErr(fmt.Sprintf("%s %d", op, id), err)
		}
		out = toJob(r)
		*wake = true
		return nil
	})
	return out, err
}

// GetJob implements store.JobStore.
func (s *session) GetJob(ctx context.Context, id int64) (store.Job, error) {
	r, err := s.q.GetJob(ctx, id)
	if err != nil {
		return store.Job{}, mapErr(fmt.Sprintf("get job %d", id), err)
	}
	return toJob(r), nil
}

// ListJobs implements store.JobStore (newest first, keyset on CreatedAt, ID).
// A zero opts.Now means the driver clock.
func (s *session) ListJobs(ctx context.Context, opts store.ListJobsOpts) ([]store.Job, error) {
	now := s.now()
	if !opts.Now.IsZero() {
		now = toDBTime(opts.Now)
	}
	p := ListJobsParams{
		Queue:        opts.Queue,
		State:        string(opts.State),
		Kind:         opts.Kind,
		DisplayState: string(opts.DisplayState),
		Now:          now,
		RowLimit:     listLimit(opts.Limit),
	}
	if c := opts.Before; c != nil {
		at := toDBTime(c.CreatedAt)
		p.CursorCreatedAt, p.CursorID = &at, c.ID
	}
	rs, err := s.q.ListJobs(ctx, p)
	if err != nil {
		return nil, mapErr("list jobs", err)
	}
	return toJobs(rs), nil
}

// CountJobs implements store.JobStore in one statement, so the counts come
// from a single snapshot. A zero now means the driver clock.
func (s *session) CountJobs(ctx context.Context, now time.Time) (store.JobCounts, error) {
	at := s.now()
	if !now.IsZero() {
		at = toDBTime(now)
	}
	r, err := s.q.CountJobsAt(ctx, at)
	if err != nil {
		return store.JobCounts{}, mapErr("count jobs", err)
	}
	c := store.JobCounts{
		Available: r.Available,
		Scheduled: r.Scheduled,
		Retrying:  r.Retrying,
		Running:   r.Running,
		Completed: r.Completed,
		Failed:    r.Failed,
		Cancelled: r.Cancelled,
	}
	c.Total = c.Scheduled + c.Available + c.Running + c.Retrying + c.Completed + c.Failed + c.Cancelled
	return c, nil
}

// JobCountsByEvent implements store.JobStore. Events without jobs are
// omitted; an empty input returns nil.
func (s *session) JobCountsByEvent(ctx context.Context, eventIDs []int64) ([]store.EventJobCounts, error) {
	if len(eventIDs) == 0 {
		return nil, nil
	}
	rows, err := s.q.JobCountsByEventIDs(ctx, eventIDs)
	if err != nil {
		return nil, mapErr("job counts by event", err)
	}
	out := make([]store.EventJobCounts, 0, len(rows))
	for _, r := range rows {
		out = append(out, store.EventJobCounts{
			EventID:    r.EventID,
			Total:      r.Total,
			Unfinished: r.Unfinished,
			Failed:     r.Failed,
			Cancelled:  r.Cancelled,
		})
	}
	return out, nil
}

// ListJobsByEvent implements store.JobStore (oldest first). A non-positive
// limit uses store.DefaultListJobsByEventLimit; the query is always bounded.
func (s *session) ListJobsByEvent(ctx context.Context, eventID int64, limit int) ([]store.Job, error) {
	rs, err := s.q.ListJobsByEvent(ctx, ListJobsByEventParams{
		EventID:  pgtype.Int8{Int64: eventID, Valid: true},
		RowLimit: listBound(limit, store.DefaultListJobsByEventLimit),
	})
	if err != nil {
		return nil, mapErr(fmt.Sprintf("list jobs of event %d", eventID), err)
	}
	return toJobs(rs), nil
}

// ListAttempts implements store.JobStore (oldest first). A non-positive
// limit uses store.DefaultListAttemptsLimit; the query is always bounded.
func (s *session) ListAttempts(ctx context.Context, jobID int64, limit int) ([]store.Attempt, error) {
	rs, err := s.q.ListAttempts(ctx, ListAttemptsParams{
		JobID:    jobID,
		RowLimit: listBound(limit, store.DefaultListAttemptsLimit),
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

// rescueBatchSize is how many expired leases one RescueExpired batch
// handles; overridable in tests.
var rescueBatchSize = 500

// RescueExpired implements store.JobStore. Running jobs whose lease expired
// at or before now get a "lease expired" attempt. Below MaxAttempts the job
// returns to pending, claimable at once; at MaxAttempts it fails. The count
// includes both. Every timestamp written is now, so one rescue pass reads as
// one point in time. Jobs are handled in batches, each its own transaction,
// locked with SKIP LOCKED, so several processes can rescue concurrently
// without doing the same job twice and a large backlog never becomes one
// long transaction.
func (s *session) RescueExpired(ctx context.Context, now time.Time) (int64, error) {
	at := toDBTime(now)
	limit := int32(max(rescueBatchSize, 1))
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		var n int
		err := s.write(ctx, func(q *Queries, wake *bool) error {
			rs, err := q.LockExpiredLeases(ctx, LockExpiredLeasesParams{Now: at, BatchSize: limit})
			if err != nil {
				return mapErr("rescue expired: list", err)
			}
			n = len(rs)
			for _, j := range rs {
				if err := rescueOne(ctx, q, j, at); err != nil {
					return err
				}
			}
			if n > 0 {
				*wake = true
			}
			return nil
		})
		if err != nil {
			return total, err
		}
		total += int64(n)
		if n < int(limit) {
			return total, nil
		}
	}
}

// rescueOne records the lease-expired attempt for j and either fails it (at
// max attempts) or makes it claimable at at.
func rescueOne(ctx context.Context, q *Queries, j PostkeepJob, at time.Time) error {
	if err := insertJobAttempt(ctx, q, j, at, store.LeaseExpiredError, store.AttemptMeta{}); err != nil {
		return mapErr(fmt.Sprintf("rescue expired: job %d: record attempt", j.ID), err)
	}
	if j.Attempt >= j.MaxAttempts {
		if _, err := q.FinishJob(ctx, FinishJobParams{
			State:     string(store.JobStateFailed),
			LastError: store.LeaseExpiredError,
			Now:       at,
			ID:        j.ID,
			WorkerID:  j.LeaseOwner,
			Attempt:   j.Attempt,
		}); err != nil {
			return mapErr(fmt.Sprintf("rescue expired: job %d: fail at max attempts", j.ID), err)
		}
		return nil
	}
	if _, err := q.RetryJob(ctx, RetryJobParams{
		ScheduledAt: at,
		LastError:   store.LeaseExpiredError,
		Now:         at,
		ID:          j.ID,
		WorkerID:    j.LeaseOwner,
		Attempt:     j.Attempt,
	}); err != nil {
		return mapErr(fmt.Sprintf("rescue expired: job %d", j.ID), err)
	}
	return nil
}
