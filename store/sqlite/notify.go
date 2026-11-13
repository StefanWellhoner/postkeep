package sqlite

import (
	"context"
	"sync"
)

// notifier is an in-process broadcast built on sync.Cond. Each broadcast bumps
// a generation; Wait returns once the generation it started on has passed.
// Context cancellation is bridged into the Cond with context.AfterFunc.
type notifier struct {
	mu   sync.Mutex
	cond *sync.Cond
	gen  uint64
}

func (n *notifier) init() { n.cond = sync.NewCond(&n.mu) }

func (n *notifier) broadcast() {
	n.mu.Lock()
	n.gen++
	n.mu.Unlock()
	n.cond.Broadcast()
}

func (n *notifier) wait(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	start := n.gen
	stop := context.AfterFunc(ctx, func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		n.cond.Broadcast()
	})
	defer stop()
	for n.gen == start {
		if err := ctx.Err(); err != nil {
			return err
		}
		n.cond.Wait()
	}
	return nil
}

// Notify wakes every goroutine blocked in Wait on this DB. Inside WithTx the
// wake is deferred until the transaction commits (and dropped on rollback).
// EnqueueJob, ResumeQueue, RescueExpired, FailJob-with-retry, and
// ManualRetryJob notify automatically. Wake-ups are in-process only.
func (s *session) Notify(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.tx != nil {
		*s.wake = true
		return nil
	}
	s.c.notify.broadcast()
	return nil
}

// Wait blocks until the next Notify (or automatic wake) on this DB, or until
// ctx is done, in which case it returns ctx.Err(). Do not call it inside
// WithTx: it would hold the single writer connection while blocked.
func (s *session) Wait(ctx context.Context) error {
	return s.c.notify.wait(ctx)
}
