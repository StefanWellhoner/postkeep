---
status: accepted
date: 2026-12-06
decision-makers: Parker, Stefan (one-way doors)
consulted: Eli, Paige, Dana
informed: Percy
---

# Duplicate event suppression by dedupe key

## Context and Problem Statement

Webhook senders retry, so the same delivery can arrive more than once. Since v0.1.0 every event can carry a `dedupe_key` (for the webhook source, the value of the endpoint's `DedupeHeader`). It is stored and indexed by the non-unique partial index `events_dedupe_idx (source, endpoint, dedupe_key) WHERE dedupe_key <> ''`, but redeliveries still create a new event and a new set of jobs, so a target can receive the same delivery twice.

[PK-53](https://pulse-engine.atlassian.net/browse/PK-53) asks for duplicate detection. Parker's spec is [PK-53 comment 10349](https://pulse-engine.atlassian.net/browse/PK-53?focusedCommentId=10349), and Paige's updated Done-when applies. This ADR records the storage and write-path decisions on both drivers (SQLite and Postgres, [ADR-0006](0006-postgres-storage-driver.md) D2: one logical schema, two dialects).

## Decision Drivers

* A redelivery must never produce a second set of jobs, including when several copies arrive at the same time.
* The sender must get the same answer for a redelivery as for the first delivery, so it stops retrying.
* Upgrading a v0.1.0 database must not fail, delete events, or rewrite keys, even when it already holds several events per key.
* SQLite and Postgres must behave the same, through the shared conformance suite.
* The change stays small: no flag, no per-delivery history, no new UI views.

## Constraints considered

* CI runs Postgres 16 as a service container and SQLite in-process: testing only. The concurrency test runs on both drivers there.
* The migrator is forward-only ([ADR-0006](0006-postgres-storage-driver.md)): delivery only. The down migration ships as a hand-run `.down.sql` file that the migrator ignores.

## Considered Options

* Unique partial index plus `INSERT … ON CONFLICT DO UPDATE` that counts duplicates on the original row.
* Look up the key first, then insert when it is missing.
* Store every delivery and suppress only the jobs (keep a per-delivery history).

## Decision Outcome

Chosen option: "unique partial index plus `INSERT … ON CONFLICT DO UPDATE`", because it is atomic in one statement on both drivers, needs no extra locking to be safe under concurrency, and keeps one event per delivery with a counter.

### Decisions

* **D1, uniqueness.** `events_dedupe_idx` becomes `UNIQUE (source, endpoint, dedupe_key) WHERE dedupe_key <> '' AND duplicate_of IS NULL`. The key is scoped to source and endpoint, so the same key on another endpoint or source is a different event. An empty (or missing) key is never deduplicated.
* **D2, write path.** `InsertEvent` is `INSERT … ON CONFLICT (source, endpoint, dedupe_key) WHERE dedupe_key <> '' AND duplicate_of IS NULL DO UPDATE SET duplicate_count = events.duplicate_count + 1 RETURNING *`. A returned `duplicate_count` of 0 means a new row; anything above 0 means the delivery was folded into the existing event. Both drivers decide this from `duplicate_count` alone (no `xmax` on Postgres).
* **D3, what a duplicate does.** `Client.Ingest` enqueues no jobs for a duplicate and returns the original event (its original body and headers; the redelivery's payload is not stored) with no jobs. The webhook source answers `202` with the original `event_id`, exactly like the first delivery.
* **D4, counter.** New column `duplicate_count` (`NOT NULL DEFAULT 0`), exposed as `store.Event.DuplicateCount` and as `duplicate_count` on `GET /api/events` items and the event in `GET /api/events/{id}/timeline`. The delivery count is `duplicate_count + 1`. The UI shows "Received Nx" only when that is above 1, on the Events list row and the event detail page.
* **D5, upgrading databases with existing duplicates.** New nullable column `duplicate_of`. The migration (SQLite 0007, Postgres 0002) points every later row of an existing `(source, endpoint, dedupe_key)` group at the earliest row (lowest id), sets the earliest row's `duplicate_count` to the number of later rows, and only then creates the unique index, whose `duplicate_of IS NULL` predicate leaves the legacy rows out. No event is deleted and no key is changed. Legacy rows keep their own jobs and stay visible as events.
* **D6, `duplicate_of` is not a foreign key.** A foreign key would either block retention from purging the earliest row or, with `ON DELETE SET NULL`, turn two legacy rows back into index members and break uniqueness. As a plain column it is only a marker.
* **D7, retention.** Suppression only applies to live events. `created_at` stays the first delivery's time and redeliveries do not refresh it, so retention purges the event on the original schedule; a redelivery after the purge creates a fresh event and jobs.
* **D8, reversibility.** `0007_events_duplicates.down.sql` (SQLite) and `0002_events_duplicates.down.sql` (Postgres) restore the previous index, drop both columns and remove the version row, keeping every event. Counts gathered after the upgrade are lost on the way down.

### Consequences

* Good, because concurrent same-key deliveries resolve inside the database: Postgres's `ON CONFLICT` waits for the first inserter, and SQLite serialises writers, so exactly one caller sees `duplicate_count = 0` and enqueues jobs.
* Good, because the upgrade cannot fail on data that v0.1.0 accepted, and needs no operator clean-up.
* Good, because the public API only grows (`DuplicateCount`, `duplicate_count`); no method signature changes.
* Bad, because a sender that reuses a dedupe key for a genuinely different payload now loses the second payload. This is a behaviour change from v0.1.0 and is called out in the CHANGELOG.
* Bad, because validation and size caps run before the conflict check, so a redelivery that is now oversized or invalid is refused (413/400) even though the original exists.
* Neutral, because there is no per-delivery history: only the count, not the redeliveries' times, headers or bodies.
* Neutral, because the UI does not get a push when a redelivery is folded in. Ingest correctly skips `Client.wake` (that signal is for workers). The Events list and event detail page poll `GET /api/events` and `GET /api/events/{id}/timeline` every 5 seconds (and on window focus), and both payloads include `duplicate_count`. The ETag is a hash of the response body, so the next poll returns 200 with the updated "Received Nx" (or shows it for the first time) rather than 304. The count will not change until that poll.

### Confirmation

* Conformance suite (`store/drivertest`, group `Duplicates`) on both drivers: sequential redelivery, 8 concurrent same-key deliveries (one event, one job, count 7), empty key never coalesced, same key on different endpoint or source kept separate, redelivery after a retention purge creates a fresh event.
* Migration tests seed duplicate keys at the previous schema (SQLite schema 5, the v0.1.0 schema; Postgres schema 1), migrate, check the backfill, suppress a redelivery, run the down migration and re-apply: `TestMigrateDuplicatesFromV010`, `TestMigrateDuplicatesWithExistingKeys`.
* `TestSchemaMatchesSQLite` keeps the two schemas in step.
