# Architecture Decision Records

This directory holds Postkeep's Architecture Decision Records. Start a new ADR from [adr-template.md](adr-template.md).

## Decision principles

Product and public API decisions are made for the product and its consumers first. CI runner or infrastructure limits, such as the Pi runner, may only shape how we test, build, or deliver, never what we build. If an infrastructure limit would force a product or API compromise, escalate it to Stefan as a one-way-door decision rather than working around it quietly. Authors list those constraints in the Constraints considered section of each new ADR, and state whether each one affects only testing or delivery, or the product or API.

## Index

* [0001](0001-webhook-signature-scheme.md): Webhook HMAC signature scheme (accepted)
* [0002](0002-manual-retry-attempt-budget.md): Manual retry attempt budget (accepted)
* [0003](0003-original-max-attempts-check.md): Enforce original_max_attempts > 0 with a jobs table rebuild (accepted)
* [0004](0004-live-updates-by-polling.md): Live list updates by polling with ETag revalidation (accepted)
* [0005](0005-expose-a-top-level-sqlite-store-constructor.md): Expose a top-level SQLite store constructor (accepted)
* [0006](0006-postgres-storage-driver.md): Postgres storage driver and transactional enqueue (accepted)
* [0007](0007-duplicate-suppression.md): Duplicate event suppression by dedupe key (accepted)
* [0008](0008-postgres-packaging-and-operations.md): Postgres packaging and operations for postkeepd, amends 0006 (proposed)
