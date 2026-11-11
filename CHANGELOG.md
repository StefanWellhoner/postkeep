# Changelog

All notable changes to this project will be documented in this file.

## [Unreleased]

### Changed

- `postkeep.TimelineStore`'s `ListJobsByEvent` and `ListAttempts` now take a `limit` argument (`0` means the default).
- Timeline list queries are bounded, and postkeepd logs API 500s with the error, route, and status, never request or response headers or bodies.

### Fixed

- Bump the Go toolchain to 1.27.4 to pick up the `net/http` MaxBytesReader fix (GO-2026-6859).
