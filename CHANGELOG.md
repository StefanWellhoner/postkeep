# Changelog

All notable changes to this project will be documented in this file.

## [Unreleased]

### Added

- postkeepd JSON APIs under `/api` for listing events, jobs and queues, a counts endpoint for the sidebar and Overview, and queue pause/resume (PK-73).
- `display_state` on listed jobs, derived in Go from the stored state plus `scheduled_at` and `attempt` (available, scheduled, or retrying for pending jobs). Store counts and filters use the same rule, with `now` passed as a query parameter.
- An index on `jobs (state, scheduled_at)` so those display-state counts and filters can use it.

### Fixed

- Bump the Go toolchain to 1.27.4 to address [GO-2026-6859](https://pkg.go.dev/vuln/GO-2026-6859) (`net/http` MaxBytesReader header race).
