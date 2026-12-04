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

// MaxRequeueDeadLetters caps the ids accepted by one RequeueDeadLetters call.
// It matches the largest list page, so a selected page always fits.
const MaxRequeueDeadLetters = 1000

// ErrInvalidRequeue means a RequeueDeadLetters id list was empty, held a
// non-positive id, or exceeded MaxRequeueDeadLetters.
var ErrInvalidRequeue = errors.New("store: invalid requeue selection")

// DeadLetterOpts controls ListDeadLetters. Limit <= 0 means the driver
// default.
type DeadLetterOpts struct {
	Queue  string     // empty = all queues
	Kind   string     // empty = all kinds
	Before *JobCursor // nil = start from newest
	Limit  int
}

// RequeueResult reports a RequeueDeadLetters call per distinct id, each slice
// in ascending id order.
type RequeueResult struct {
	Requeued []Job   // moved from the DLQ back to pending, claimable now
	NotDead  []int64 // exist but are not in the DLQ (e.g. already requeued)
	NotFound []int64 // unknown ids
}

// ListDeadLetters returns DLQ jobs newest-first using a keyset cursor. s is
// any JobStore (or a narrower view with ListJobs).
func ListDeadLetters(ctx context.Context, s interface {
	ListJobs(context.Context, ListJobsOpts) ([]Job, error)
}, opts DeadLetterOpts) ([]Job, error) {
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
	return js, nil
}

// RequeueDeadLetters moves the selected DLQ jobs back to pending in one
// transaction, using ManualRetryJob's attempt-budget rule (ADR-0002). Ids
// that are not in the DLQ or do not exist are reported, not treated as
// errors, so repeating a call is a no-op. Any other error rolls back the
// whole selection. Ids are deduplicated and processed in ascending order so
// concurrent selections lock rows in the same order.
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
				res.NotDead = append(res.NotDead, id)
			case errors.Is(err, ErrNotFound):
				res.NotFound = append(res.NotFound, id)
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
