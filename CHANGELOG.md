# Changelog

All notable changes to this project will be documented in this file.

## [Unreleased]

### Breaking

- `CompleteOpts` and `FailOpts` now require `WorkerID` and `Attempt`. A finalize that no longer holds that lease, including a zero-value call that only passes `JobID`, returns `ErrConflict` and writes nothing (PK-77).

### Added

- `postkeepd` is built as a `CGO_ENABLED=0` static binary for linux/amd64 and linux/arm64. [`.goreleaser.yml`](.goreleaser.yml) produces those archives (and checksums); `make build-linux` cross-compiles the same way, and `make release-snapshot` writes a local snapshot into `dist/`. `postkeepd -version` prints the stamped version, commit, and build date (PK-45).
- An end-to-end postkeepd test covers the PK-33 acceptance path: a webhook is forwarded to an HTTP target, automatic retries appear on the timeline API, and manual retry of the exhausted job then succeeds.
- Event detail can replay the event: Replay event opens a confirm dialog, then calls `POST /api/events/{id}/replay` with the `X-Postkeep-Request` header. A toast reports the jobs created, that no rule matches now, or why it failed (purged event, unreachable API). Once the event is outside the 7-day retention window, Replay is disabled and a muted note next to it says why. Confirm ignores a second click while the request is in flight. Jobs created by a replay are grouped on the timeline under a tinted Replay #n card with when it ran and how many jobs it created, apart from the untouched original run. Replays are not stored as separate records: jobs created more than 1 s after arrival count as a replay, and jobs created within 1 s of each other share one, so two replays less than 1 s apart show as one card (PK-36). The shared `Dialog` gains a `closeDisabled` prop.
- Live list updates by 5-second polling (PK-44, [ADR 0004](docs/adr/0004-live-updates-by-polling.md)). The header chip reads `Live · 5s`, switches to `Stale · retrying` (warning) on the first failed poll while data is on screen or `Offline` (muted) when nothing has loaded, announces changes through a polite live region, and returns to Live on the next good poll. Polling pauses while the tab is hidden and refetches on focus. On Events, the top row revealed by the "↑ N new events" pill gets the accent bar and `--color-accent-subtle` fill; list totals, sidebar counts and Overview stats are polite live regions.
- The polled GET APIs (events, jobs, queues, counts, timeline) send a body-hash `ETag` with `Cache-Control: private, no-cache` and answer a matching `If-None-Match` with `304 Not Modified`, so an idle poll returns no body (PK-44).
- `POST /api/events/{id}/replay` runs one stored event through the current routing rules via `Client.Replay` and returns the new jobs as `{"jobs":[...]}` (an empty list when no rule matches). Original jobs and attempts are untouched. It uses the same auth and `X-Postkeep-Request` CSRF check as job retry/cancel; an unknown or purged event returns 404, an invalid id 400, and a non-POST request 405. The library signature `Client.Replay(ctx, eventID)` is unchanged (PK-38).
- `POST /api/jobs/{id}/retry` and `POST /api/jobs/{id}/cancel` re-queue a failed job or cancel a pending/running one, behind the same auth and `X-Postkeep-Request` CSRF pattern as queue pause/resume. The library adds `Client.Retry` and the store adds `ManualRetryJob` (not the worker's lease-backoff `RetryJob`). An ineligible state returns 409; an unknown id returns 404. Manual retry keeps attempt rows, leaves the attempt counter unchanged, and sets `max_attempts = attempt + original_max_attempts` so each retry grants exactly the enqueue-time budget (PK-89, [ADR 0002](docs/adr/0002-manual-retry-attempt-budget.md)). The HTTP handlers go through those Client methods, so cancelling a running job wakes the claim loop and both actions are logged (PK-90).
- Event detail shows a Retry button under a failed job on the timeline, with an inline confirm. A successful retry refetches the timeline so a Queued · manual retry entry appears under the historical Failed row; a conflict shows a muted warning and Refresh, a missing job shows an inline error, and a network error shows a muted warning and keeps Retry (PK-41, PK-90).
- Event detail page with headers, pretty or raw body, and the event-to-job timeline (PK-42).
- The SQLite store caps encoded event headers at 64 KiB by default (`sqlite.Options.MaxHeaderBytes`; zero means the default, negative disables). Oversized headers fail with `store.ErrHeadersTooLarge` before any row is written. The webhook Source maps that to the same 413 `body too large` response as the body cap and logs the size at debug (PK-79).
- postkeepd sets `X-Content-Type-Options: nosniff` on every response via a process-wide wrapper, including `/api` JSON, webhook ingest, and Basic-auth 401s (PK-86).
- UI responses send `X-Content-Type-Options: nosniff` and a Content-Security-Policy that includes `frame-ancestors 'none'`. The theme boot script moved from an inline tag in `index.html` to `/theme.js` so the CSP can use `script-src 'self'` (PK-83).
- postkeepd and the webhook Source set ReadTimeout, WriteTimeout, IdleTimeout, and MaxHeaderBytes (64 KiB) on their HTTP servers (PK-75). `/in/{name}` is POST-only (405 otherwise), caps concurrent ingest with 503 and Retry-After, applies a per-request body read deadline, wraps the body in MaxBytesReader (413 on overflow), and rejects a missing or non-hex `Postkeep-Signature` before reading the body when a secret is set. `validate()` rejects a negative `webhook.max_body_bytes`.
- The web UI lists recent events, jobs by display state, and queues, with polling refresh, live sidebar/Overview counts, and queue pause/resume (PK-40). Responses are loaded with TanStack Query and checked with zod. Nine `--color-*` tokens from the PK-40 design pack were added to `ui/web/src/colors.css`.
- postkeepd serves the built web UI from the binary (`go:embed` of `ui/web/dist`) with an SPA fallback for unknown non-`/api` paths, gzip when the client accepts it, long-cache immutable headers for hashed assets, and `Cache-Control: no-cache` for `index.html` (PK-43). The same Basic auth as `/api` covers the UI; `/in/*`, `/healthz` and `/metrics` stay unauthenticated. CI fails if committed `ui/web/dist` does not match a clean `pnpm install --frozen-lockfile && pnpm run build`.
- postkeepd JSON APIs under `/api` for listing events, jobs and queues, a counts endpoint for the sidebar and Overview, and queue pause/resume (PK-73).
- `display_state` on listed jobs, derived in Go from the stored state plus `scheduled_at` and `attempt` (available, scheduled, or retrying for pending jobs). Store counts and filters use the same rule, with `now` passed as a query parameter.
- An index on `jobs (state, scheduled_at)` so those display-state counts and filters can use it.
- Event list `outcome` value `cancelled`, used only when every job of the event is cancelled. A mix of succeeded and cancelled stays `all_succeeded`.

### Changed

- The Live chip's `Offline` state is muted (`--color-text-muted`) instead of danger, and `Reconnecting…` is now `Stale · retrying`, per the PK-44 design pack (PK-44).
- Job list, job mutation, and event-timeline payloads include `original_max_attempts`, the enqueue-time budget. The event-detail UI uses it to detect a queued manual retry (PK-90).
- Schema version 5 adds `CHECK (original_max_attempts > 0)`. The migration rebuilds `jobs` and `job_attempts` (SQLite cannot add a CHECK in place) and drops the temporary `DEFAULT 0` from version 4 (PK-90, [ADR 0003](docs/adr/0003-original-max-attempts-check.md)).
- Schema version 4 adds `jobs.original_max_attempts` (`INTEGER NOT NULL`, set from `max_attempts` at insert). The migration backfills existing rows from `max_attempts` in one transaction, rewriting every jobs row. That is fine at typical sizes; Pi operators with a large retained jobs table should expect a brief lock during the upgrade (PK-89, PK-90).
- The event list and timeline APIs redact `X-Hub-Signature` and `X-Hub-Signature-*` header values (case-insensitive), keeping a visible algorithm prefix (`sha256=****`). Existing `[redacted]` markers and stored events are unchanged (PK-88).
- **Breaking:** `Postkeep-Signature` is now `t=<unix seconds>,v1=<hex>`, where `v1` is the lowercase hex HMAC-SHA256 of `t + "." + raw body`. Requests with `|now - t|` greater than 5 minutes (configurable via `webhook.signature_tolerance`, default 5m) are rejected. Body-only signatures no longer verify. There is no legacy mode (PK-78).
- postkeepd passes `webhook.max_body_bytes` into `sqlite.OpenDB`, so the store body cap matches the webhook read limit. The store header cap stays on the 64 KiB default; there is no postkeepd config key for it (PK-79).
- UI shell responses (`index.html`, `/theme.js`, favicons, and the SPA fallback) send `Cache-Control: private, no-cache` instead of bare `no-cache` (PK-86).
- CSRF path matching is locked in with table tests for `//api/...`, `/foo/../api/...`, `/API/...`, a trailing slash, and `/api%2f...`. The web UI API client sets `X-Postkeep-Request` last on mutating requests so caller headers cannot overwrite it (PK-85).
- Hashed UI assets are served with `Cache-Control: private, max-age=31536000, immutable` instead of `public`, so a shared cache cannot store Authorization-gated files (PK-83).
- Gzip for compressible UI files is precomputed when the handler is built, not on every request (PK-83).
- POST, PUT, PATCH and DELETE under `/api` now require a non-empty `X-Postkeep-Request` header and, when `Sec-Fetch-Site` is present, a value of `same-origin` or `none`. `cross-site` and `same-site` requests are rejected with `403 {"error":"forbidden"}`. Non-browser clients that omit `Sec-Fetch-Site` are allowed when the custom header is present (PK-76). GET, HEAD and OPTIONS, and webhook ingest at `/in/{name}`, are unchanged.
- `postkeep.TimelineStore`'s `ListJobsByEvent` and `ListAttempts` now take a `limit` argument (`0` means the default).
- Timeline list queries are bounded, and postkeepd logs API 500s with the error, route, and status, never request or response headers or bodies.

### Fixed

- `FinishJob` and `RetryJob` only take effect when `lease_owner` and `attempt` still match the caller, so a worker that finishes after RescueExpired reclaimed the job cannot overwrite the new owner's result. Handlers now run with a context deadline just under the lease duration so finalization can land before the lease expires (PK-77).
- `isPublicPath` matches the cleaned path, so `/in/../x` is not treated as public (PK-83).
- SPA routes with a trailing slash (for example `/settings/`) serve the app instead of 404 (PK-83).
- Queue list `after` is exclusive on name (names are unique), so a small `limit` no longer repeats the cursor row.
- `ListEvents` selects list columns only and does not load bodies. `GET /api/queues` counts pending, running and failed jobs via a grouped subquery instead of joining every job. Multi-query list and counts reads use one read snapshot.
- Bump the Go toolchain to 1.27.4 to address [GO-2026-6859](https://pkg.go.dev/vuln/GO-2026-6859) (`net/http` MaxBytesReader header race).
