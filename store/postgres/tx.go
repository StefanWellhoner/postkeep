package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// write runs fn with the session's transaction, or in a new READ COMMITTED
// transaction for the root handle, so a multi-statement write (claim,
// finalize, rescue, enqueue) commits as one unit. fn sets *wake when the
// committed change should wake claim loops.
func (s *session) write(ctx context.Context, fn func(q *Queries, wake *bool) error) error {
	if s.external {
		var wake bool
		if err := fn(s.q, &wake); err != nil {
			return err
		}
		if wake {
			return s.sendNotify(ctx)
		}
		return nil
	}
	if s.tx != nil {
		return fn(s.q, s.wake)
	}
	return s.c.inTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx, wake *bool) error {
		return fn(s.c.queries(tx), wake)
	})
}

// inTx begins a transaction on the pool, runs fn, and commits. When fn set
// *wake, pg_notify is sent inside the transaction (Postgres delivers it to
// listeners on commit and drops it on rollback) and local waiters are woken
// after the commit succeeds. The transaction is rolled back on error or panic.
func (c *core) inTx(ctx context.Context, opts pgx.TxOptions, fn func(tx pgx.Tx, wake *bool) error) (err error) {
	tx, err := c.pool.BeginTx(ctx, opts)
	if err != nil {
		return fmt.Errorf("postgres: begin: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			// Roll back on a context that outlives a cancelled ctx, so the
			// connection goes back to the pool clean.
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
			defer cancel()
			if rerr := tx.Rollback(rctx); rerr != nil && !errors.Is(rerr, pgx.ErrTxClosed) {
				err = errors.Join(err, fmt.Errorf("postgres: rollback: %w", rerr))
			}
		}
	}()
	var wake bool
	if err := fn(tx, &wake); err != nil {
		return err
	}
	if wake {
		if err := c.queries(tx).Notify(ctx, c.channel); err != nil {
			return fmt.Errorf("postgres: notify: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit: %w", err)
	}
	committed = true
	if wake {
		c.notify.broadcast()
	}
	return nil
}

// WithTx runs fn in one driver-owned READ COMMITTED transaction. The Store
// passed to fn is scoped to it and reads its own uncommitted writes. Nested
// WithTx calls run in a savepoint, so an error from the inner fn undoes only
// the inner work (the error still reaches the outer fn). Wake-ups (Notify,
// enqueue, resume, rescue, retries) are sent only if the outermost
// transaction commits. fn must not retain the scoped Store.
func (s *session) WithTx(ctx context.Context, fn func(store.Store) error) error {
	if s.tx != nil {
		return s.savepoint(ctx, fn)
	}
	return s.c.inTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx, wake *bool) error {
		return fn(&session{c: s.c, q: s.c.queries(tx), tx: tx, wake: wake})
	})
}

func (s *session) savepoint(ctx context.Context, fn func(store.Store) error) (err error) {
	sp, err := s.tx.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: savepoint: %w", err)
	}
	released := false
	defer func() {
		if !released {
			if rerr := sp.Rollback(ctx); rerr != nil && !errors.Is(rerr, pgx.ErrTxClosed) {
				err = errors.Join(err, fmt.Errorf("postgres: rollback to savepoint: %w", rerr))
			}
		}
	}()
	// The savepoint keeps its own wake flag and hands it to the parent only
	// on release, so work undone by a rolled-back savepoint wakes nobody.
	var wake bool
	if err := fn(&session{c: s.c, q: s.c.queries(sp), tx: sp, wake: &wake}); err != nil {
		return err
	}
	if err := sp.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: release savepoint: %w", err)
	}
	released = true
	if wake {
		if s.external {
			return s.sendNotify(ctx)
		}
		*s.wake = true
	}
	return nil
}

// sendNotify runs pg_notify on the session's transaction (or the pool for
// the root handle). Postgres delivers it when that transaction commits.
func (s *session) sendNotify(ctx context.Context) error {
	if err := s.q.Notify(ctx, s.c.channel); err != nil {
		return fmt.Errorf("postgres: notify: %w", err)
	}
	return nil
}

// WithReadTx runs fn in a REPEATABLE READ READ ONLY transaction, so every
// query in fn sees one snapshot. Writes through the Store passed to fn fail.
// Nested WithReadTx or WithTx calls inside it reuse the open transaction;
// inside WithTx, WithReadTx reuses the write transaction. fn must not retain
// the scoped Store.
func (s *session) WithReadTx(ctx context.Context, fn func(store.Store) error) error {
	if s.tx != nil {
		return fn(s)
	}
	opts := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	return s.c.inTx(ctx, opts, func(tx pgx.Tx, _ *bool) error {
		// Notify inside a read transaction has nothing to announce, so its
		// wake flag is never sent.
		return fn(&session{c: s.c, q: s.c.queries(tx), tx: tx, wake: new(bool)})
	})
}
