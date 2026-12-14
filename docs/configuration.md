# Configuration and API reference

`postkeepd` reads a config file with [Viper](https://github.com/spf13/viper) (YAML, TOML or JSON). Copy [`postkeepd.example.yaml`](../postkeepd.example.yaml) and edit it; at least one webhook endpoint is required or `postkeepd` refuses to start. The example ships placeholder secrets (`change-me`); replace `auth.password`, any webhook `secret`, and any HTTP target header such as `Authorization` before running. Values `change-me`, `changeme`, and `replace-me` (case-insensitive, with an optional `Bearer` / `Basic` / `Token` prefix) are refused, as is an empty `auth.password` after trim (unless `auth.disabled` is set). The error names the config key and never the value. Listen address, database path and other scalar keys can be overridden from the environment; webhook endpoints, routing rules and HTTP targets stay in the file. A webhook endpoint takes its HMAC secret from either `secret` (inline) or `secret_file` (a path read once at startup, with one trailing newline stripped), never both; setting both is a startup error, and setting neither makes it an open endpoint. There is no environment override for webhook secrets. An empty, unreadable, or placeholder `secret_file` stops startup with an error that names the endpoint and the path but never the contents (PK-95).

```sh
make build
./bin/postkeepd -config postkeepd.yaml   # or POSTKEEP_CONFIG=postkeepd.yaml
```

Scalar keys can be overridden by env (`POSTKEEP_LISTEN`, `POSTKEEP_DB`, `POSTKEEP_LOG_LEVEL`, `POSTKEEP_SHUTDOWN_TIMEOUT`, `POSTKEEP_WEBHOOK_MAX_BODY_BYTES`, `POSTKEEP_WEBHOOK_SIGNATURE_TOLERANCE`, `POSTKEEP_AUTH_USERNAME`, `POSTKEEP_AUTH_PASSWORD`, `POSTKEEP_AUTH_DISABLED`, `POSTKEEP_REDACT_HEADERS`). One HTTP server serves the embedded web UI at `/` (unknown non-`/api` paths fall back to `index.html`), webhooks at `/in/{name}`, `GET /healthz`, `GET /readyz`, `GET /metrics`, `GET /api/events/{id}/timeline`, and the list APIs under `/api`; SIGINT/SIGTERM stops it gracefully. Hashed assets under `/assets/` are served with `Cache-Control: private, max-age=31536000, immutable` and gzip (precomputed) when the client accepts it; `index.html`, `/theme.js`, favicons, and the SPA fallback send `Cache-Control: private, no-cache`. Every postkeepd response includes `X-Content-Type-Options: nosniff`. UI responses also include a Content-Security-Policy with `frame-ancestors 'none'`. The UI is behind the same Basic auth as `/api` (see [Authentication](#authentication)). `/in/{name}`, `/healthz`, `/readyz` and `/metrics` stay unauthenticated.

```sh
body='{"hello":"world"}'
t=$(date +%s)
# Use the real webhook secret you put in the config, not a placeholder.
sig=$(printf '%s.%s' "$t" "$body" | openssl dgst -sha256 -hmac "$WEBHOOK_SECRET" -hex | cut -d' ' -f2)
curl -i -H "Postkeep-Signature: t=$t,v1=$sig" -d "$body" localhost:8080/in/github   # 202 {"event_id":1}
```

To sign a request, take the current unix time in seconds as `t`, compute HMAC-SHA256 over the string `t` + `"."` + the exact raw body bytes, and send the lowercase hex digest as `v1`. A captured request can only be replayed within the skew window; changing `t` without recomputing `v1` fails verification. Body-only signatures (a bare hex digest of the body) are not accepted.

An endpoint without a `secret` is open: anyone who can reach it can store events.

### Authentication

`postkeepd` protects `/api/*` and the UI routes with HTTP Basic auth. Everything except `/in/{name}` (senders use the per-endpoint `secret`), `/healthz`, `/readyz` and `/metrics` requires credentials, and `postkeepd` refuses to start unless they are set or auth is explicitly disabled. Set them in the config file:

```yaml
auth:
  username: admin
  password: "your-password"  # not change-me, changeme, or replace-me
```

or, to keep the password out of the file, from the environment (`POSTKEEP_AUTH_USERNAME`, `POSTKEEP_AUTH_PASSWORD`):

```sh
POSTKEEP_AUTH_USERNAME=admin POSTKEEP_AUTH_PASSWORD="$PASSWORD" ./bin/postkeepd -config postkeepd.yaml
curl -u "admin:${PASSWORD}" localhost:8080/api/events/1/timeline
```

To run without authentication (for example behind a trusted reverse proxy), opt out explicitly with `auth.disabled: true` (`POSTKEEP_AUTH_DISABLED=true`); `postkeepd` logs a warning at startup. The username must not contain `:`. There are no sessions, roles or TLS: Basic credentials are sent in clear text, so serve `postkeepd` over HTTPS (for example behind a TLS-terminating proxy) when it is reachable beyond localhost.

### Health and metrics

Logs are JSON via [zerolog](https://github.com/rs/zerolog); `log_level` / `POSTKEEP_LOG_LEVEL` sets the level (`debug`, `info`, `warn`, `error`). The same logger is passed into the library.

`GET /healthz` returns `200 ok` while the process can serve (liveness). `GET /readyz` returns `200 ok` once the SQLite database is open, migrations are applied and the writer is reachable, and `503` otherwise (readiness). The k3s Deployment probes those paths ([`deploy/k3s`](../deploy/k3s)).

`GET /metrics` is a Prometheus scrape endpoint, backed by the OpenTelemetry metrics API. The library records the series; postkeepd wires the Prometheus exporter. Names are prefixed `postkeep_`:

- `postkeep_events_ingested_total` — ingested events, by `source`
- `postkeep_events_duplicates_total` — redeliveries suppressed by dedupe key, by `source`
- `postkeep_queue_depth` — jobs in a queue, by `queue` and `state` (`pending`, `running`, `failed`)
- `postkeep_jobs_completed_total` — finished job attempts, by `queue`, `kind` and `outcome` (`completed`, `retry`, `failed`)
- `postkeep_job_duration_seconds` — attempt duration, same attributes
- `postkeep_http_target_attempt_duration_seconds` — HTTP target attempt duration, by `target` and `outcome`

Embedders pass an OTel `MeterProvider` in `Options`; the library never starts an exporter.

Routing rules come from config under `routing.rules` (see the example). Each rule needs a `source` (`webhook`) and a job `kind`, and can narrow by `endpoint` and exact `headers` (including `:path` / `:method`); `queue` defaults to `default`. Every matching rule enqueues one job, linked to the event, in the same transaction that stores it. With no rules, events are still stored and no jobs are enqueued.

HTTP forwarding targets come from config under `targets` (see the example). Each target gets a built-in worker in `postkeepd` under job kind `forward.<name>`, so a routing rule with that `kind` forwards matching events. The target URL is fixed operator config (absolute `http`/`https` only, checked at startup), never taken from the event. Only the original body bytes and the headers configured on the target are sent; inbound `Authorization`, `Cookie`, proxy and hop-by-hop headers never are. A 2xx completes the job; redirects are refused and, like any other status or network error, retried with backoff until `max_attempts`. Each attempt stores its HTTP status and a raw response body of at most 64 KiB (`store.MaxAttemptOutputBytes`), with a truncation flag if capture or persistence dropped bytes. Attempts that never received an HTTP response (generic workers, rescue, a missing event, or a failure before headers) leave `http_status` empty, not 0. Loopback, private and link-local destinations are refused (checked on the resolved IP at connect time) unless the target sets `allow_private_networks: true`. Embedders can use the same worker through the `forward` package.

The same server also serves `GET /api/events/{id}/timeline`, which returns one retained event's history as JSON for the UI. `{id}` is the `event_id` from the webhook's `202` body. A missing or non-positive id returns `400`; an unknown event returns `404`. Both errors are `{"error":"..."}`. The payload uses the same caps as `Client.Timeline` (64 jobs, 32 attempts per job, 256 KiB of output in memory). Like every `/api/*` and UI route it requires HTTP Basic auth (see [Authentication](#authentication)).

Secret inbound header values are replaced with `[redacted]` in API responses; see [Redacted headers](#redacted-headers).

```sh
curl -s localhost:8080/api/events/1/timeline
```

### Redacted headers

The timeline (`GET /api/events/{id}/timeline`) replaces the values of secret inbound headers. Header names stay visible, and the same masking applies to the top-level `event`, the arrival entry, and the headers of each routing rule under `matches` and in the match entries (a rule that matches on `X-Gitlab-Token` would otherwise show the expected token). Matching is case-insensitive. The event list (`GET /api/events`) does not include `headers`; it exposes `method` and `path` instead.

These headers are always redacted. They cannot be removed or overridden:

| Header | Shown as |
| --- | --- |
| `Authorization` | `[redacted]` |
| `Proxy-Authorization` | `[redacted]` |
| `Cookie` | `[redacted]` |
| `Set-Cookie` | `[redacted]` |
| `Postkeep-Signature` | `[redacted]` |
| `X-Api-Key` | `[redacted]` |
| `X-Gitlab-Token` | `[redacted]` |
| `Stripe-Signature` | `[redacted]` |
| `X-Hub-Signature-256` | `sha256=****` |

`X-Hub-Signature` and every other `X-Hub-Signature-*` header keep a visible algorithm prefix and mask the rest, the same way.

To redact more headers, add their names with `redact_headers` in the config file or with `POSTKEEP_REDACT_HEADERS`, a comma-separated list. The environment variable replaces the file list when both are set. The setting is add-only: an empty or unset list, or repeating a default, changes nothing, and a name that is not a valid HTTP header name stops startup.

```yaml
redact_headers: [X-Internal-Token, X-Partner-Secret]
```

```sh
POSTKEEP_REDACT_HEADERS="X-Internal-Token,X-Partner-Secret" ./bin/postkeepd -config postkeepd.yaml
```

Redaction happens only when `postkeepd` encodes an HTTP response; stored events and `Client.Timeline` still hold the original values. The embeddable library never serves HTTP, so it has no redaction option of its own.

The JSON object has:

- `event` — what arrived (id, time, source, endpoint, headers, and `body`). Secret header values are `[redacted]`
- `matches` — the current routing rules that match the event
- `jobs` — the event's jobs, oldest first, each with its attempts
- `entries` — the same history in chronological order (`arrival`, `match`, `job`, `attempt`)
- `truncated` — true when jobs, attempts, or output were dropped to stay within the caps

`body` and `output` are standard JSON base64 strings. `http_status` is omitted when an attempt never received an HTTP response (it is never `0`). `output_truncated` is true when capture or persistence already dropped bytes (stored output is capped at 64 KiB). `output_omitted` is true when the timeline dropped the raw output to stay within the in-memory cap; status, error, and `http_status` remain.

The same `/api` tree (also behind Basic auth) serves list and queue-control endpoints used by the UI:

- `GET /api/events` — recent events, newest first. Each item includes `method` and `path` (the stored request-line values; empty when those pseudo-headers were not stored), a `job_count`, a `duplicate_count` (redeliveries folded into the event by its dedupe key; the delivery count is `duplicate_count + 1`), and an `outcome` (`no_rule_matched`, `jobs_pending`, `all_succeeded`, `some_failed`, or `cancelled`). `cancelled` is used only when every job of the event is cancelled; a mix of succeeded and cancelled stays `all_succeeded`. Bodies are omitted; use the timeline API for one event's payload. Filter with `input` (exact endpoint name), `source` (exact source kind, for example `webhook`), `received_after` / `received_before` (RFC 3339, after inclusive and before exclusive), and `has_failed_jobs` (a boolean; when true, only events with at least one failed job). Filters combine with the existing `limit` / `before` keyset. The response also includes `total` (the filtered count) and `inputs` (distinct endpoint names across every stored event, unfiltered). A range where `received_after` is not strictly before `received_before` returns `400`.
- `POST /api/events/replay` — bulk replay (PK-52): replays every retained event that matches a filter, each through the **current** routing rules, creating fresh jobs and leaving earlier jobs and attempts untouched. The JSON body takes the same filter names as `GET /api/events`: `source`, `input`, `received_after`, `received_before` (RFC 3339), and `has_failed_jobs`; omit a filter to ignore it, and an empty body `{}` matches every retained event. Add `"dry_run": true` to only count. A dry run returns `200 {"dry_run":true,"matched":1240,"max":10000,"over_limit":false,"replayed":0,"jobs":0,"skipped":0}` and changes nothing; `over_limit` is true when `matched` is above the cap `max`. A real run within the cap returns the same shape with `dry_run` false and `replayed` (events replayed), `jobs` (jobs created) and `skipped` (matched events purged before their turn). A run that matches more than the cap returns `422 {"error":"replay matches 12345 events, more than the limit of 10000; narrow the filters","matched":12345,"max":10000}` and creates no jobs. The cap is `replay.max_events` (env `POSTKEEP_REPLAY_MAX_EVENTS`), default 10,000. Events are replayed oldest first. The run continues if the client disconnects and is bounded to 5 minutes. Like the other state-changing routes it needs the `X-Postkeep-Request` header; a non-POST method returns `405`, a bad filter or unknown field `400`, another content type `415`, and a body over 8 KiB `413`. A real run while another bulk replay is running returns `409` `{"error":"a bulk replay is already running"}` (dry runs are not gated). If a run fails partway, it returns `500` `{"error":"bulk replay failed after replaying N events","replayed":N,"jobs":J,"skipped":S}` with the counts that committed, so a retry can be judged against them. The Events page **Replay matching** action uses this endpoint.
- `GET /api/jobs` — jobs, newest first. Each item has the stored `state` (`pending`, `running`, `completed`, `failed`, `cancelled`), a derived `display_state`, and `original_max_attempts` (the enqueue-time budget; a `max_attempts` above it means the job has been manually retried). Filter with `state`, `display_state`, `queue`, and `kind`.
- `GET /api/queues` — queues by name, with `paused`, `depth` (pending jobs), `running`, and `failed`.
- `GET /api/counts` — totals for the sidebar and Overview: `events`, `events_24h`, `jobs` (by display state, plus `total`), `queues`, `queues_paused`, and the configured `webhook_endpoints`, `routing_rules`, and `http_targets`.
- `POST /api/queues/{name}/pause` and `POST /api/queues/{name}/resume` — pause stops new claims from that queue; jobs already running finish. An unknown queue returns `404 {"error":"queue not found"}`.
- `POST /api/jobs/{id}/retry` — re-queues a failed job for immediate pickup with a fresh attempt budget. Attempt history is kept; `max_attempts` is set to `attempt + original_max_attempts` so each retry grants exactly the enqueue-time budget and attempt numbers never repeat. Ineligible states return `409 {"error":"job cannot be retried"}`; an unknown id returns `404 {"error":"job not found"}`.
- `POST /api/jobs/{id}/cancel` — cancels a pending or running job. A failed, completed, or already cancelled job returns `409 {"error":"job cannot be cancelled"}`; an unknown id returns `404 {"error":"job not found"}`.
- `GET /api/dead-letters` — the dead letter queue: jobs that ran out of attempts, failed permanently, or lost their lease on the last attempt. Newest first, with the same item shape and `limit` / `before` paging as `GET /api/jobs`, plus `failure_reason` (`exhausted`, `permanent`, or `lease_expired`) and `last_error`. Filter with `queue` and `kind`. This returns the same set of jobs as `GET /api/jobs?state=failed` with the same filters; neither endpoint is deprecated. A Permanent error on the last remaining attempt is reported as `exhausted`, because that marker is not stored.
- `POST /api/dead-letters/requeue` — re-queues a selection of dead letter jobs in one transaction, each with a fresh attempt budget as `retry` gives. Send `Content-Type: application/json` and `{"ids":[1,2,3]}` (1 to 1000 ids, body up to 64 KiB). Unknown JSON fields are rejected. The response is `200 {"requeued":[...jobs],"skipped":[{"id":…,"reason":"no_longer_failed"|"not_found"},…]}`: ids that are no longer dead letters (for example, already requeued) or unknown are listed in `skipped`, so repeating a request is safe and still 200. An empty, oversized or malformed body returns `400`, a body over 64 KiB `413`, another content type `415`.

State-changing `/api` requests (POST, PUT, PATCH, DELETE) also require a non-empty `X-Postkeep-Request` header (the UI sends `1`). Browser requests must send `Sec-Fetch-Site: same-origin` or `none`; `cross-site` and `same-site` are rejected with `403 {"error":"forbidden"}`. Non-browser clients such as curl may omit `Sec-Fetch-Site`. GET, HEAD and OPTIONS are unchanged, and `/in/{name}` is not under `/api`.

List results are bounded: `limit` defaults to 50 and is capped at 1000. Events and jobs take a `before` cursor (the `id` of the last item on the previous page). Queues are name-ascending and take `after` (the last name). Invalid `limit` or `before` values return `400`. Server errors are logged with the error, route, and status, never request or response headers or bodies.

The polled GETs (`/api/events`, `/api/jobs`, `/api/queues`, `/api/counts` and the event timeline) send a strong `ETag` (a hash of the JSON body) with `Cache-Control: private, no-cache`. A request whose `If-None-Match` names the current tag gets `304 Not Modified` with no body, so the UI's 5-second poll costs almost nothing while nothing changes. Error responses carry neither header. See [ADR 0004](adr/0004-live-updates-by-polling.md).

`display_state` splits pending jobs with a caller-supplied clock (never the database's own now):

- `available` — `pending` and `scheduled_at <= now` (including a retry that is due)
- `scheduled` — `pending`, `scheduled_at > now`, and `attempt = 0`
- `retrying` — `pending`, `scheduled_at > now`, and `attempt > 0`
- `running`, `completed`, `failed`, `cancelled` — the stored state under the same name

```sh
curl -s -u "admin:${PASSWORD}" localhost:8080/api/counts
curl -s -u "admin:${PASSWORD}" 'localhost:8080/api/jobs?display_state=available&limit=20'
curl -s -u "admin:${PASSWORD}" -H "X-Postkeep-Request: 1" -X POST localhost:8080/api/queues/default/pause
curl -s -u "admin:${PASSWORD}" -H "X-Postkeep-Request: 1" -X POST localhost:8080/api/jobs/42/retry
curl -s -u "admin:${PASSWORD}" -H "X-Postkeep-Request: 1" -H "Content-Type: application/json" \
  -d '{"ids":[42,43]}' localhost:8080/api/dead-letters/requeue
curl -s -u "admin:${PASSWORD}" -H "X-Postkeep-Request: 1" -X POST localhost:8080/api/jobs/42/cancel
```

