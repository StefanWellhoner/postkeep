---
status: accepted
date: 2026-11-13
decision-makers: Parker
consulted: Eli
---

# Manual retry attempt budget

## Context and Problem Statement

PK-89 adds a library and HTTP manual retry for a failed job. The job must get a fresh full attempt budget and be claimable immediately, without losing the history of earlier attempts.

`job_attempts` has a unique constraint on `(job_id, number)` and is listed in number order. `jobs.attempt` is incremented on each claim and copied into `job_attempts.number`. Resetting `attempt` to 0 would therefore collide with existing attempt rows.

How should a manual retry grant a fresh budget while keeping attempt numbers unique, including when the operator retries more than once?

Parker's first architecture decision is on PK-41 (Jira comment 10233). He chose the `original_max_attempts` column on PR 51 (comment 379). It is implemented in PK-89.

## Decision Drivers

* Attempt numbers must never repeat, and existing attempt rows must be kept.
* Every manual retry must grant exactly the enqueue-time budget N, not a growing ceiling.
* The worker's lease-backoff `RetryJob` path must not be reused; manual retry is a distinct store method.
* The project is pre-1.0, so an additive column is acceptable.

## Considered Options

* Reset `attempt` to 0 and keep `max_attempts` unchanged
* Keep `attempt`, set `max_attempts = attempt + max_attempts` (the values at retry time)
* Add an `original_max_attempts` column and always set `max_attempts = attempt + original_max_attempts`

## Decision Outcome

Chosen option: "Add an `original_max_attempts` column and always set `max_attempts = attempt + original_max_attempts`", because attempt rows are uniquely keyed by number and every manual retry must grant exactly the enqueue-time N attempts. Adding the current `max_attempts` would double the budget on a later retry (4 then 8), which goes against the PK-41 decision.

`original_max_attempts` is `INTEGER NOT NULL`, set at insert from `max_attempts`. Migration 4 adds the column with `DEFAULT 0`, which SQLite requires when adding a NOT NULL column, and backfills existing rows from `max_attempts`. SQLite cannot drop a column default, so `DEFAULT 0` remains on the schema; new rows still set the column explicitly at insert. Existing jobs have never been manually retried, so that backfill is the original budget.

On a failed job the store runs a single conditional `UPDATE ... WHERE id = ? AND state = 'failed'`. It moves the job to `pending` with `scheduled_at = now`, clears the lease and `last_error`, leaves `attempt` and `original_max_attempts` unchanged, and sets `max_attempts = attempt + original_max_attempts`. An unknown id is `ErrNotFound`; any other state, including a concurrent transition that matches no row, is `ErrConflict`.

Examples, with an enqueue-time budget of 2:

- Exhausted at attempt 2 of 2: retry leaves attempt at 2 and raises `max_attempts` to 4, so the job may be claimed twice more (attempts 3 and 4).
- Exhausted again at attempt 4 of 4: a second retry leaves attempt at 4 and raises `max_attempts` to 6 (not 8).

Cancel is unchanged: only `pending` or `running` jobs can be cancelled. A failed job is already terminal.

### Consequences

* Good, because attempt numbers stay unique and the earlier attempt rows remain on the job.
* Good, because every manual retry grants exactly the enqueue-time budget, including a second retry after the raised ceiling is exhausted.
* Neutral, because it needs a small additive migration. That is easy to undo pre-1.0.

### Confirmation

PK-89 implements this decision. Store tests cover two successive retries with N=2 (`max_attempts` goes 2, then 4, then 6), plus the eligible transition, ineligible states, unknown ids, preserved attempt numbers, a v3-to-v4 backfill, and a concurrent update that matches no row (`ErrConflict` / HTTP 409).

PK-90 adds `CHECK (original_max_attempts > 0)` in schema version 5, exposes the column on the job list, retry/cancel, and timeline payloads, and has the HTTP retry and cancel routes call `Client.Retry` / `Client.Cancel`.

## Pros and Cons of the Options

### Reset `attempt` to 0 and keep `max_attempts` unchanged

* Good, because the remaining budget would equal the original `max_attempts` on every retry.
* Bad, because the next claim would try to insert `job_attempts.number = 1` and violate `UNIQUE (job_id, number)`.

### Keep `attempt`, set `max_attempts = attempt + max_attempts` (the values at retry time)

* Good, because attempt numbers never repeat and no migration is required.
* Good, because the first retry matches a fresh budget of the job's original `max_attempts`.
* Bad, because a subsequent manual retry after exhaustion grants a larger budget (the current ceiling), not the enqueue-time N.

### Add an `original_max_attempts` column and always set `max_attempts = attempt + original_max_attempts`

The chosen scheme, specified under Decision Outcome.

* Good, because every manual retry grants exactly the enqueue-time budget.
* Good, because attempt numbers never repeat.
* Neutral, because it needs an additive column and a backfill migration. That is acceptable pre-1.0.

## More Information

Parker recorded the initial retry/cancel rules on PK-41 (comment 10233) and chose this budget rule on PR 51 (comment 379). The HTTP routes are `POST /api/jobs/{id}/retry` and `POST /api/jobs/{id}/cancel`, with the same `X-Postkeep-Request` CSRF pattern as queue pause/resume.
