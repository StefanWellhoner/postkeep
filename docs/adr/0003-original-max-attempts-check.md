---
status: accepted
date: 2026-11-15
decision-makers: Parker
consulted: Eli
---

# Enforce original_max_attempts > 0 with a jobs table rebuild

## Context and Problem Statement

Schema version 4 (PK-89, [ADR 0002](0002-manual-retry-attempt-budget.md)) added `jobs.original_max_attempts INTEGER NOT NULL DEFAULT 0`. SQLite needs that default for `ADD COLUMN ... NOT NULL` and cannot drop it later. An insert path that forgot the column would silently store 0, and a manual retry would then grant no attempts. Parker asked for `CHECK (original_max_attempts > 0)` in PR 51 review 48, and PK-90 adds it.

SQLite has no `ALTER TABLE ... ADD CONSTRAINT`. The migrator runs each migration inside one transaction, where `PRAGMA foreign_keys` cannot be switched off. `job_attempts.job_id` references `jobs(id) ON DELETE CASCADE`, so dropping `jobs` would delete every attempt row.

How do we enforce the rule on existing databases without losing attempt history?

## Decision Drivers

* Existing jobs and their attempt history must survive the migration unchanged.
* The rule must hold for every insert and update path, not just `InsertJob`.
* The schema should read as a CHECK, so sqlc and readers see the rule where it lives.
* The change must work inside the in-house migrator's per-migration transaction.

## Considered Options

* Rebuild `jobs` and `job_attempts` with the CHECK
* `BEFORE INSERT` / `BEFORE UPDATE` triggers that `RAISE(ABORT)`
* A drivertest assertion only, with no schema change

## Decision Outcome

Chosen option: "Rebuild `jobs` and `job_attempts` with the CHECK", because it is the only option that puts a real CHECK on the column and drops the unwanted `DEFAULT 0`, and rebuilding the child table too avoids the cascade.

Migration 5 first repairs any `original_max_attempts <= 0` to `MAX(max_attempts, 1)`. It then creates `jobs_new` (with the CHECK and without the default) and `job_attempts_new` referencing `jobs_new`, copies both, drops `job_attempts` before `jobs`, renames both new tables, and recreates every jobs index from versions 1 and 3.

### Consequences

* Good, because the database rejects 0 from any path, and a missing column on insert now fails NOT NULL instead of defaulting to 0.
* Good, because attempt rows and the `ON DELETE CASCADE` link are kept.
* Bad, because the migration rewrites `jobs` and `job_attempts` in one transaction. That is fine at typical sizes, but a very large retained jobs table will block writes briefly during the upgrade. The CHANGELOG says so.
* Neutral, because later migrations that touch these tables must start from the version 5 DDL.

### Confirmation

`TestMigrateOriginalMaxAttemptsCheckFromV4` starts from a v4 database with a 0 row and checks that the row is repaired, that the jobs DDL contains the CHECK, that inserts and updates of 0 fail, that attempts can be inserted and cascade on job delete, and that `PRAGMA foreign_key_check` is clean. The existing driver suite runs against the rebuilt schema.

## Pros and Cons of the Options

### Rebuild `jobs` and `job_attempts` with the CHECK

* Good, because it is a real CHECK in the table DDL.
* Good, because it also removes `DEFAULT 0`.
* Bad, because it is a larger migration that has to recreate indexes.

### `BEFORE INSERT` / `BEFORE UPDATE` triggers that `RAISE(ABORT)`

* Good, because the migration is small and does not rewrite data.
* Bad, because the rule lives in triggers rather than in the column definition, and `DEFAULT 0` stays.

### A drivertest assertion only, with no schema change

* Good, because it needs no migration.
* Bad, because only the tested insert path is covered, and the database still accepts 0.
