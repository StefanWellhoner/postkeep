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

How should a manual retry grant a fresh budget while keeping attempt numbers unique?

This is recorded from Parker's architecture decision on PK-41 (Jira comment 10233) and implemented in PK-89.

## Decision Drivers

* Attempt numbers must never repeat, and existing attempt rows must be kept.
* A manual retry should grant a fresh full attempt budget, not a single extra attempt.
* Prefer no schema change.
* The worker's lease-backoff `RetryJob` path must not be reused; manual retry is a distinct store method.

## Considered Options

* Reset `attempt` to 0 and keep `max_attempts` unchanged
* Keep `attempt`, set `max_attempts = attempt + max_attempts` (the values at retry time)
* Add an `original_max_attempts` column and always set `max_attempts = attempt + original_max_attempts`

## Decision Outcome

Chosen option: "Keep `attempt`, set `max_attempts = attempt + max_attempts` (the values at retry time)", because attempt rows are uniquely keyed by number, this grants a fresh budget of the job's current `max_attempts` more claims, and it needs no schema change.

On a failed job the store runs a single conditional `UPDATE ... WHERE id = ? AND state = 'failed'`. It moves the job to `pending` with `scheduled_at = now`, clears the lease and `last_error`, leaves `attempt` unchanged, and sets `max_attempts = attempt + max_attempts` (SQLite evaluates the right-hand side from the current row). An unknown id is `ErrNotFound`; any other state, including a concurrent transition that matches no row, is `ErrConflict`.

Examples:

- Failed early at attempt 1 of 3: retry leaves attempt at 1 and raises `max_attempts` to 4, so the job may be claimed three more times (attempts 2, 3, and 4).
- Exhausted at attempt 2 of 2: retry leaves attempt at 2 and raises `max_attempts` to 4, so the job may be claimed twice more (attempts 3 and 4).

Cancel is unchanged: only `pending` or `running` jobs can be cancelled. A failed job is already terminal.

### Consequences

* Good, because attempt numbers stay unique and the earlier attempt rows remain on the job.
* Good, because the first (and typical) manual retry grants exactly the enqueue-time budget again.
* Bad, because a later manual retry, after the raised ceiling has itself been exhausted, adds the *current* `max_attempts` rather than the enqueue-time budget (for example 4 then 8, not 2 then 2). An `original_max_attempts` column would keep the grant at the original N every time; we can add that later if operators need it.
* Neutral, because this is pre-1.0 and two-way.

### Confirmation

PK-89 implements this decision. Store and HTTP tests cover the eligible transition, ineligible states, unknown ids, preserved attempt numbers, and a concurrent update that matches no row (`ErrConflict` / HTTP 409).

## Pros and Cons of the Options

### Reset `attempt` to 0 and keep `max_attempts` unchanged

* Good, because the remaining budget would equal the original `max_attempts` on every retry.
* Bad, because the next claim would try to insert `job_attempts.number = 1` and violate `UNIQUE (job_id, number)`.

### Keep `attempt`, set `max_attempts = attempt + max_attempts` (the values at retry time)

The chosen scheme, specified under Decision Outcome.

* Good, because attempt numbers never repeat and no migration is required.
* Good, because the first retry matches "fresh full budget" of the job's original `max_attempts`.
* Bad, because a subsequent manual retry after exhaustion grants a larger budget (the current ceiling), not the enqueue-time N.

### Add an `original_max_attempts` column and always set `max_attempts = attempt + original_max_attempts`

* Good, because every manual retry would grant exactly the enqueue-time budget.
* Bad, because it needs a schema change for a case we can document and revisit if needed.

## More Information

Parker recorded the decision on PK-41 (comment 10233). The HTTP routes are `POST /api/jobs/{id}/retry` and `POST /api/jobs/{id}/cancel`, with the same `X-Postkeep-Request` CSRF pattern as queue pause/resume.
