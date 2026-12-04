package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// The dead letter queue (DLQ) holds jobs that will not run again without an
// operator: retries exhausted, a permanent failure, or a lease that expired
// on the last attempt. Membership is the stored JobStateFailed; there is no
// separate table or state, so these helpers work on any Store. Callers should
// use them (not a raw state filter) so the membership rule has one home.
// ListDeadLetters and ListJobs with State=JobStateFailed return the same set.

// MaxRequeueDeadLetters caps the ids accepted by one RequeueDeadLetters call.
// It matches the largest list page, so a selected page always fits.
const MaxRequeueDeadLetters = 1000

// LeaseExpiredError is the LastError both drivers write when RescueExpired
// moves a job to failed. DeadLetterReason treats this exact string as a lost
// lease.
const LeaseExpiredError = "lease expired"

// ErrInvalidRequeue means a RequeueDeadLetters id list was empty, held a
// non-positive id, or exceeded MaxRequeueDeadLetters.
var ErrInvalidRequeue = errors.New("store: invalid requeue selection")

// DeadLetterReason is a best-effort classification of why a job is in the
// DLQ, derived only from fields already stored on Job (no schema change).
type DeadLetterReason string

const (
	// DeadLetterReasonExhausted means the job used its full attempt budget.
	// A Permanent error on the last remaining attempt is also reported as
	// exhausted: Permanent is not stored, only the inner error text, so the
	// two cases cannot be told apart.
	DeadLetterReasonExhausted DeadLetterReason = "exhausted"
	// DeadLetterReasonPermanent means the job failed before using its
	// current attempt budget (Attempt < MaxAttempts), which is how the
	// Client records a Permanent error.
	DeadLetterReasonPermanent DeadLetterReason = "permanent"
	// DeadLetterReasonLeaseExpired means LastError is LeaseExpiredError,
	// the string RescueExpired writes.
	DeadLetterReasonLeaseExpired DeadLetterReason = "lease_expired"
)

// DeadLetter is one job in the dead letter queue, plus the derived reason.
type DeadLetter struct {
	Job
	Reason DeadLetterReason
}

// DeadLetterOpts controls ListDeadLetters. Limit <= 0 means the driver
// default.
type DeadLetterOpts struct {
	Queue  string     // empty = all queues
	Kind   string     // empty = all kinds
	Before *JobCursor // nil = start from newest
	Limit  int
}

// RequeueSkipReason says why an id was not requeued.
type RequeueSkipReason string

const (
	// RequeueSkipNotDead means the id exists but is not in the DLQ (for
	// example, it was already requeued).
	RequeueSkipNotDead RequeueSkipReason = "no_longer_failed"
	// RequeueSkipNotFound means the id is unknown.
	RequeueSkipNotFound RequeueSkipReason = "not_found"
)

// RequeueSkip is one id that RequeueDeadLetters did not requeue.
type RequeueSkip struct {
	ID     int64
	Reason RequeueSkipReason
}

// RequeueResult reports a RequeueDeadLetters call per distinct id.
// Requeued is in ascending id order; Skipped is too.
type RequeueResult struct {
	Requeued []Job         // moved from the DLQ back to pending, claimable now
	Skipped  []RequeueSkip // not requeued, with a reason
}

// DeadLetterReasonOf classifies a failed job from fields already on Job.
// A non-failed job returns the empty string.
//
//   - lease_expired: LastError is LeaseExpiredError
//   - permanent: failed with Attempt < MaxAttempts
//   - exhausted: otherwise
//
// See the constant comments for the last-attempt Permanent ambiguity.
func DeadLetterReasonOf(j Job) DeadLetterReason {
	if j.State != JobStateFailed {
		return ""
	}
	if j.LastError == LeaseExpiredError {
		return DeadLetterReasonLeaseExpired
	}
	if j.Attempt < j.MaxAttempts {
		return DeadLetterReasonPermanent
	}
	return DeadLetterReasonExhausted
}

// ListDeadLetters returns DLQ jobs newest-first using a keyset cursor. s is
// any JobStore (or a narrower view with ListJobs). The result is the same
// set as ListJobs with State=JobStateFailed and the same filters, with a
// failure reason on each item.
func ListDeadLetters(ctx context.Context, s interface {
	ListJobs(context.Context, ListJobsOpts) ([]Job, error)
}, opts DeadLetterOpts) ([]DeadLetter, error) {
	js, err := s.ListJobs(ctx, ListJobsOpts{
		Queue:  opts.Queue,
		Kind:   opts.Kind,
		State:  JobStateFailed,
		Before: opts.Before,
		Limit:  opts.Limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list dead letters: %w", err)
	}
	out := make([]DeadLetter, len(js))
	for i, j := range js {
		out[i] = DeadLetter{Job: j, Reason: DeadLetterReasonOf(j)}
	}
	return out, nil
}

// RequeueDeadLetters moves the selected DLQ jobs back to pending in one
// transaction, using ManualRetryJob's attempt-budget rule (ADR-0002). Ids
// that are not in the DLQ or do not exist are reported in Skipped, not
// treated as errors, so repeating a call is a no-op. Any other error rolls
// back the whole selection. Ids are deduplicated and processed in ascending
// order so concurrent selections lock rows in the same order.
func RequeueDeadLetters(ctx context.Context, s Store, ids []int64) (RequeueResult, error) {
	if len(ids) == 0 || len(ids) > MaxRequeueDeadLetters {
		return RequeueResult{}, fmt.Errorf("requeue dead letters: %d ids (want 1..%d): %w", len(ids), MaxRequeueDeadLetters, ErrInvalidRequeue)
	}
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	if sorted[0] <= 0 {
		return RequeueResult{}, fmt.Errorf("requeue dead letters: id %d: %w", sorted[0], ErrInvalidRequeue)
	}
	var res RequeueResult
	err := s.WithTx(ctx, func(tx Store) error {
		res = RequeueResult{}
		for _, id := range sorted {
			j, err := tx.ManualRetryJob(ctx, id)
			switch {
			case err == nil:
				res.Requeued = append(res.Requeued, j)
			case errors.Is(err, ErrConflict):
				res.Skipped = append(res.Skipped, RequeueSkip{ID: id, Reason: RequeueSkipNotDead})
			case errors.Is(err, ErrNotFound):
				res.Skipped = append(res.Skipped, RequeueSkip{ID: id, Reason: RequeueSkipNotFound})
			default:
				return err
			}
		}
		return nil
	})
	if err != nil {
		return RequeueResult{}, fmt.Errorf("requeue dead letters: %w", err)
	}
	return res, nil
}
