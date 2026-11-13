package store

import (
	"context"
	"time"
)

// Default list limits are the timeline caps plus one, so LoadTimeline can
// detect truncation without loading an unbounded result. A non-positive
// limit argument uses these defaults. Drivers also cap at their max list
// limit.
const (
	DefaultListJobsByEventLimit = 65 // postkeep.DefaultTimelineMaxJobs + 1
	DefaultListAttemptsLimit    = 33 // postkeep.DefaultTimelineMaxAttemptsPerJob + 1
)

// JobStore persists jobs and their attempts.
type JobStore interface {
	// EnqueueJob inserts a job in JobStatePending (or pending-until ScheduledAt).
	EnqueueJob(ctx context.Context, j NewJob) (Job, error)

	// ClaimJobs atomically leases up to Limit pending jobs on Queue for WorkerID.
	// Returns ErrQueuePaused when the queue is paused. May return fewer than Limit
	// (including an empty slice) when nothing is claimable.
	ClaimJobs(ctx context.Context, opts ClaimOpts) ([]Job, error)

	// ExtendLease pushes LeaseExpiresAt forward for a running job owned by WorkerID.
	// Returns ErrNotFound or ErrConflict when the lease is not held by WorkerID.
	ExtendLease(ctx context.Context, opts ExtendLeaseOpts) (Job, error)

	// CompleteJob marks the job completed and appends a successful Attempt
	// with opts metadata (output is capped at MaxAttemptOutputBytes).
	// It only succeeds when WorkerID still holds the lease for Attempt;
	// otherwise it returns ErrConflict (or ErrNotFound if the job is gone).
	CompleteJob(ctx context.Context, opts CompleteOpts) (Job, error)

	// FailJob records a failed Attempt, including any Output on opts
	// (capped at MaxAttemptOutputBytes). When RetryAt is set (and MaxAttempt
	// is false), the job returns to JobStatePending with ScheduledAt =
	// *RetryAt; otherwise it becomes JobStateFailed. Like CompleteJob, it
	// only succeeds when WorkerID still holds the lease for Attempt.
	FailJob(ctx context.Context, opts FailOpts) (Job, error)

	// CancelJob moves a pending or running job to JobStateCancelled.
	// Finished jobs yield ErrConflict; an unknown id yields ErrNotFound.
	CancelJob(ctx context.Context, id int64) (Job, error)

	// ManualRetryJob re-queues a failed job as JobStatePending, claimable
	// immediately (ScheduledAt = now). It clears the lease and last error,
	// keeps existing attempt rows and the attempt counter, and raises
	// MaxAttempts to Attempt + OriginalMaxAttempts so the job gets a fresh
	// full attempt budget of the enqueue-time N without repeating attempt
	// numbers. Jobs that are not failed yield ErrConflict; an unknown id
	// yields ErrNotFound.
	ManualRetryJob(ctx context.Context, id int64) (Job, error)

	// GetJob returns one job by ID, or ErrNotFound.
	GetJob(ctx context.Context, id int64) (Job, error)

	// ListJobs returns jobs newest-first using a keyset cursor.
	ListJobs(ctx context.Context, opts ListJobsOpts) ([]Job, error)

	// CountJobs returns job totals by display state at now.
	CountJobs(ctx context.Context, now time.Time) (JobCounts, error)

	// JobCountsByEvent returns per-event job tallies for the given IDs.
	// Events with no jobs are omitted. The order of the result is undefined.
	JobCountsByEvent(ctx context.Context, eventIDs []int64) ([]EventJobCounts, error)

	// ListJobsByEvent returns jobs linked to eventID, oldest-first (timeline order).
	// A non-positive limit uses DefaultListJobsByEventLimit. The result is always bounded.
	ListJobsByEvent(ctx context.Context, eventID int64, limit int) ([]Job, error)

	// ListAttempts returns attempts for jobID, oldest-first (timeline order).
	// A non-positive limit uses DefaultListAttemptsLimit. The result is always bounded.
	ListAttempts(ctx context.Context, jobID int64, limit int) ([]Attempt, error)

	// RescueExpired reclaims jobs whose lease has expired. Jobs still under
	// MaxAttempts return to JobStatePending (claimable immediately); jobs at
	// MaxAttempts become JobStateFailed with last_error "lease expired". The
	// returned count includes both reclaimed and failed jobs.
	RescueExpired(ctx context.Context, now time.Time) (int64, error)
}
