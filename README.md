# Postkeep

Postkeep is a self-hostable event inbox and job runner for Go.

It takes in events from webhooks (and later Kafka, NATS and similar sources), keeps them in a retained log, turns them into jobs with routing rules, and lets you replay any event later. You can see exactly what arrived, which jobs it produced, and how every attempt went.

- **Events first.** Most Go queues start from a job. Postkeep starts from what arrives.
- **Replay.** Every event is kept, so you can re-run it through your routing rules whenever you need to.
- **Library first.** Embed Postkeep in your Go app, or run the standalone `postkeepd` server with its built-in UI.
- **Small footprint.** SQLite first (Postgres later), one binary, and it runs well on a Raspberry Pi 5.
- **Free.** MIT licensed, with no paid tier for core features.

> **Status:** early design. There is no usable code yet. MVP work is tracked in the Postkeep (PK) Jira project (epics for bootstrap, library/store, ingest, jobs, HTTP targets, replay/timeline, UI, and deploy).

## Embedding

The root `postkeep` package is the embeddable API: build a `Client` over a store driver (SQLite today), register typed workers, add routing rules, and `Start` it. Logging uses [zerolog](https://github.com/rs/zerolog) and metrics use an OTel `MeterProvider` you pass in; the library never starts an HTTP server or exporter. See [`examples/embed`](examples/embed) (`go run ./examples/embed`) and the package godoc examples.

`Client.Timeline` (and `LoadTimeline`) assembles the history of one retained event: what arrived (time, headers and body), which current rules match it, the jobs it created (including jobs from `Replay`), and every attempt with status, error and output, in chronological order. Attempt output is already capped at 64 KiB when stored; the timeline also bounds how many jobs and attempts it keeps, and how much output it holds in memory.

Events (`store.Event` / `store.NewEvent`, passed to `Client.Ingest`) carry an optional `DedupeKey`, such as a sender's delivery ID. It is stored and indexed per source and endpoint, but duplicates are not suppressed yet; that comes later.

Inputs implement `source.Source` (package [`source`](source)). The rule is ack after commit: a Source calls `Client.Ingest` (or the `source.Deliver` helper) and acks its sender only when that returns nil. If the commit fails it does not ack, so the sender retries. Sink (outbound delivery) comes later with outbound targets.

To run an input inside the library, register it before `Start` with `Client.RegisterSource(src)`. `Start` runs each registered Source with the Client as its `source.Ingester`, so every input goes through the same `Ingest` and routing rules; `Stop` cancels and waits for them. A new input needs no core changes, only a `source.Source` implementation.

The built-in HTTP input is [`source/webhook`](source/webhook). Configure named endpoints and senders POST to `/in/{name}` (other methods return 405); each request is stored as it arrived (method, path, headers, raw body) and answered `202` only after the commit. An endpoint with a `Secret` requires a `Postkeep-Signature` header of the form `t=<unix seconds>,v1=<hex>`, where `v1` is the lowercase hex HMAC-SHA256 of `t + "." + raw body`, keyed with the secret. Multiple `v1` values are allowed (secret rotation); unknown keys are ignored. The request is rejected if `|now - t|` is greater than 5 minutes (`Config.SignatureTolerance` / `webhook.signature_tolerance`, default 5m). Without a secret the endpoint is open. `DedupeHeader` names the request header that supplies the event's dedupe key.

```go
src, err := webhook.New(webhook.Config{
	Addr:      ":8080",
	Endpoints: []webhook.Endpoint{{Name: "orders", Secret: secret, DedupeHeader: "Delivery-Id"}},
})
// handle err
err = client.RegisterSource(src)
```

## Building postkeepd

`postkeepd` is a single `CGO_ENABLED=0` static binary (modernc SQLite) that embeds the web UI, so `go build` / `go get` need no C compiler or Node. The same binary is built for linux/amd64 (laptops and servers) and linux/arm64 (Raspberry Pi):

```sh
make build                 # host arch, into bin/postkeepd
make build-linux           # linux/amd64 and linux/arm64
make image                 # docker buildx for linux/arm64 and linux/amd64 (no push)
make release-snapshot      # GoReleaser snapshot archives in dist/ (needs goreleaser)
./bin/postkeepd -version   # stamped by the Makefile or GoReleaser
```

`TestLinuxStaticBinaries` cross-compiles those two Linux binaries and checks they are statically linked. It is skipped unless `POSTKEEP_STATIC_BINARY_TEST=1` is set, so a normal `go test` stays fast. CI enables it on pushes to `main` and on `v*` releases; run it locally with `POSTKEEP_STATIC_BINARY_TEST=1 go test ./cmd/postkeepd -run TestLinuxStaticBinaries`.

[`.goreleaser.yml`](.goreleaser.yml) produces the two Linux archives plus checksums, and builds the runtime image below with `skip_push: true`. Pushes to `main` publish the multi-arch image to the Gitea registry as `gitea.wellhoner.com/stefan.wellhoner/postkeep:<commit SHA>` (and `:main`), and `v*` tags run GoReleaser to publish a release and the versioned image ([`.gitea/workflows/publish.yml`](.gitea/workflows/publish.yml), PK-46). The workflow needs the `REGISTRY_USERNAME` and `REGISTRY_TOKEN` Actions secrets.

## Container image

The [Dockerfile](Dockerfile) packages the pre-built static `postkeepd` binary on `gcr.io/distroless/static-debian12:nonroot`. It runs as uid 65532 (`nonroot`), listens on 8080, and stores the SQLite database on a `/data` volume (`POSTKEEP_DB=/data/postkeep.db`). There is no Go or Node build stage — the UI is already embedded in the binary.

```sh
make build-linux
docker buildx build --platform linux/arm64,linux/amd64 -t postkeep:local .
# or: make image
```

That command verifies both architectures build; it does not load a multi-arch image into the local Docker daemon and it does not push. To run the host-arch image, add `--load` and a single `--platform`, then mount a config file (required; `postkeepd` will not start without one) and a data volume:

```sh
docker buildx build --platform linux/amd64 --load -t postkeep:local .
docker run --rm -p 8080:8080 \
  -v "$PWD/postkeepd.yaml:/etc/postkeepd/postkeepd.yaml:ro" \
  -v postkeep-data:/data \
  postkeep:local
```

The default command is `-config /etc/postkeepd/postkeepd.yaml`. Override with `-config` or `POSTKEEP_CONFIG`. GoReleaser (`make release-snapshot`) builds the same image per architecture as `postkeep:<version>-amd64` and `postkeep:<version>-arm64`.

## Running on k3s

[`deploy/k3s`](deploy/k3s) is a Kustomize base Flux can reconcile (PK-47). It runs one `postkeepd` pod (`replicas: 1`, `strategy: Recreate`) so an upgrade removes the old pod before the new one starts, and the SQLite file is never opened by two processes. The database is a 1Gi `local-path` PVC mounted at `/data`. The pod listens on 8080, uses liveness `/healthz` and readiness `/readyz`, and asks for 50m CPU / 64Mi memory with limits of 500m / 256Mi. The Service is ClusterIP and carries `prometheus.io` scrape annotations for `/metrics`.

```sh
kubectl apply -k deploy/k3s
kubectl -n postkeep create secret generic postkeep-auth \
  --from-literal=username=admin \
  --from-literal=password='<your-password>'
# One key per webhook endpoint; the key name is the endpoint name.
# Read the value from a file so it stays out of shell history.
kubectl -n postkeep create secret generic postkeepd-webhook-secrets \
  --from-file=github=./github-webhook-secret
kubectl -n postkeep create secret docker-registry postkeep-registry \
  --docker-server=gitea.wellhoner.com \
  --docker-username='<gitea-user>' \
  --docker-password='<token-with-read:package>'
```

Both Secrets have to exist before the pod can start, and neither is committed to git. `POSTKEEP_AUTH_USERNAME` and `POSTKEEP_AUTH_PASSWORD` are taken from `postkeep-auth`. `postkeepd-webhook-secrets` is mounted read-only at `/etc/postkeepd/secrets`, and the `github` endpoint in [`deploy/k3s/postkeepd.yaml`](deploy/k3s/postkeepd.yaml) reads its HMAC secret from `secret_file: /etc/postkeepd/secrets/github` (PK-95). To add an endpoint, add a key to the Secret and an endpoint with a matching `secret_file` to the config. postkeepd refuses to start if a password or webhook secret is empty, missing, or a placeholder (`change-me`, `changeme`, `replace-me`, `replaceme`, case-insensitive). Secret files are read once at startup, so after changing the Secret restart the pod (`kubectl -n postkeep rollout restart deployment/postkeepd`). The rendered ConfigMap name is hashed, so editing the config file changes the pod spec and Recreate rolls it.

An Ingress and a Prometheus ServiceMonitor live under [`deploy/k3s/optional`](deploy/k3s/optional) and are not applied by the base. Add one to `resources` in [`deploy/k3s/kustomization.yaml`](deploy/k3s/kustomization.yaml) when the cluster has a host, or the operator CRDs.

The image tag is `newTag` in [`deploy/k3s/kustomization.yaml`](deploy/k3s/kustomization.yaml) (`gitea.wellhoner.com/stefan.wellhoner/postkeep:main` until the first versioned tag lands). [`deploy/flux`](deploy/flux) is the GitOps path for an already-running Flux: it watches `deploy/k3s`, scans the Gitea registry, and commits a new `newTag` when a GoReleaser version tag (for example `1.2.3` from a `v1.2.3` git tag) appears. The floating `:main` tag and the commit-SHA tags from a push to `main` are not selected, and neither are the arch-specific `*-amd64` / `*-arm64` tags. `imagePullPolicy` is `IfNotPresent`, so a pod restart keeps the image the node already has until that tag changes.

Secrets are created on the cluster, not in git. `postkeep-git` (in `flux-system`) needs a Gitea token that can push to `main`. `postkeep-registry` is a docker-registry Secret that has to exist in two namespaces: `flux-system`, so ImageRepository can scan the private package, and `postkeep`, which the Deployment already names in `imagePullSecrets`. Apply the CRs once:

```sh
kubectl -n flux-system create secret generic postkeep-git \
  --from-literal=username='<gitea-user>' \
  --from-literal=password='<token-with-write-to-this-repo>'
kubectl -n flux-system create secret docker-registry postkeep-registry \
  --docker-server=gitea.wellhoner.com \
  --docker-username='<gitea-user>' \
  --docker-password='<token-with-read:package>'
kubectl -n postkeep create secret docker-registry postkeep-registry \
  --docker-server=gitea.wellhoner.com \
  --docker-username='<gitea-user>' \
  --docker-password='<token-with-read:package>'
kubectl apply -k deploy/flux
```

The Flux git user has to be allowed to push to `main` (the branch is otherwise protected). After that, publishing a `v*` tag is enough for the new image to roll; no manual `kubectl` is required. The `postkeep-data` PVC and the `postkeep` Namespace are annotated `kustomize.toolkit.fluxcd.io/prune: disabled`, so a prune of the workload Kustomization does not delete the SQLite volume.

## Running postkeepd

`postkeepd` reads a config file with [Viper](https://github.com/spf13/viper) (YAML, TOML or JSON). Copy [`postkeepd.example.yaml`](postkeepd.example.yaml) and edit it; at least one webhook endpoint is required or `postkeepd` refuses to start. The example ships placeholder secrets (`change-me`); replace `auth.password`, any webhook `secret`, and any HTTP target header such as `Authorization` before running. Values `change-me`, `changeme`, and `replace-me` (case-insensitive, with an optional `Bearer` / `Basic` / `Token` prefix) are refused, as is an empty `auth.password` after trim (unless `auth.disabled` is set). The error names the config key and never the value. Listen address, database path and other scalar keys can be overridden from the environment; webhook endpoints, routing rules and HTTP targets stay in the file. A webhook endpoint takes its HMAC secret from either `secret` (inline) or `secret_file` (a path read once at startup, with one trailing newline stripped), never both; setting both is a startup error, and setting neither makes it an open endpoint. There is no environment override for webhook secrets. An empty, unreadable, or placeholder `secret_file` stops startup with an error that names the endpoint and the path but never the contents (PK-95).

```sh
make build
./bin/postkeepd -config postkeepd.yaml   # or POSTKEEP_CONFIG=postkeepd.yaml
```

Scalar keys can be overridden by env (`POSTKEEP_LISTEN`, `POSTKEEP_DB`, `POSTKEEP_LOG_LEVEL`, `POSTKEEP_SHUTDOWN_TIMEOUT`, `POSTKEEP_WEBHOOK_MAX_BODY_BYTES`, `POSTKEEP_WEBHOOK_SIGNATURE_TOLERANCE`, `POSTKEEP_AUTH_USERNAME`, `POSTKEEP_AUTH_PASSWORD`, `POSTKEEP_AUTH_DISABLED`). One HTTP server serves the embedded web UI at `/` (unknown non-`/api` paths fall back to `index.html`), webhooks at `/in/{name}`, `GET /healthz`, `GET /readyz`, `GET /metrics`, `GET /api/events/{id}/timeline`, and the list APIs under `/api`; SIGINT/SIGTERM stops it gracefully. Hashed assets under `/assets/` are served with `Cache-Control: private, max-age=31536000, immutable` and gzip (precomputed) when the client accepts it; `index.html`, `/theme.js`, favicons, and the SPA fallback send `Cache-Control: private, no-cache`. Every postkeepd response includes `X-Content-Type-Options: nosniff`. UI responses also include a Content-Security-Policy with `frame-ancestors 'none'`. The UI is behind the same Basic auth as `/api` (see [Authentication](#authentication)). `/in/{name}`, `/healthz`, `/readyz` and `/metrics` stay unauthenticated.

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

`GET /healthz` returns `200 ok` while the process can serve (liveness). `GET /readyz` returns `200 ok` once the SQLite database is open, migrations are applied and the writer is reachable, and `503` otherwise (readiness). The k3s Deployment probes those paths ([`deploy/k3s`](deploy/k3s)).

`GET /metrics` is a Prometheus scrape endpoint, backed by the OpenTelemetry metrics API. The library records the series; postkeepd wires the Prometheus exporter. Names are prefixed `postkeep_`:

- `postkeep_events_ingested_total` — ingested events, by `source`
- `postkeep_queue_depth` — jobs in a queue, by `queue` and `state` (`pending`, `running`, `failed`)
- `postkeep_jobs_completed_total` — finished job attempts, by `queue`, `kind` and `outcome` (`completed`, `retry`, `failed`)
- `postkeep_job_duration_seconds` — attempt duration, same attributes
- `postkeep_http_target_attempt_duration_seconds` — HTTP target attempt duration, by `target` and `outcome`

Embedders pass an OTel `MeterProvider` in `Options`; the library never starts an exporter.

Routing rules come from config under `routing.rules` (see the example). Each rule needs a `source` (`webhook`) and a job `kind`, and can narrow by `endpoint` and exact `headers` (including `:path` / `:method`); `queue` defaults to `default`. Every matching rule enqueues one job, linked to the event, in the same transaction that stores it. With no rules, events are still stored and no jobs are enqueued.

HTTP forwarding targets come from config under `targets` (see the example). Each target gets a built-in worker in `postkeepd` under job kind `forward.<name>`, so a routing rule with that `kind` forwards matching events. The target URL is fixed operator config (absolute `http`/`https` only, checked at startup), never taken from the event. Only the original body bytes and the headers configured on the target are sent; inbound `Authorization`, `Cookie`, proxy and hop-by-hop headers never are. A 2xx completes the job; redirects are refused and, like any other status or network error, retried with backoff until `max_attempts`. Each attempt stores its HTTP status and a raw response body of at most 64 KiB (`store.MaxAttemptOutputBytes`), with a truncation flag if capture or persistence dropped bytes. Attempts that never received an HTTP response (generic workers, rescue, a missing event, or a failure before headers) leave `http_status` empty, not 0. Loopback, private and link-local destinations are refused (checked on the resolved IP at connect time) unless the target sets `allow_private_networks: true`. Embedders can use the same worker through the `forward` package.

The same server also serves `GET /api/events/{id}/timeline`, which returns one retained event's history as JSON for the UI. `{id}` is the `event_id` from the webhook's `202` body. A missing or non-positive id returns `400`; an unknown event returns `404`. Both errors are `{"error":"..."}`. The payload uses the same caps as `Client.Timeline` (64 jobs, 32 attempts per job, 256 KiB of output in memory). Like every `/api/*` and UI route it requires HTTP Basic auth (see [Authentication](#authentication)).

Secret inbound header values (`Authorization`, `Proxy-Authorization`, `Cookie`, and `Postkeep-Signature`, matched case-insensitively) are replaced with `[redacted]` in API responses. `X-Hub-Signature` and any `X-Hub-Signature-*` header keep a visible algorithm prefix and replace the rest (`sha256=****`). Header names stay visible, including on the top-level `event` and on the arrival entry. Redaction happens only when encoding the HTTP response; stored events and `Client.Timeline` still hold the original values.

```sh
curl -s localhost:8080/api/events/1/timeline
```

The JSON object has:

- `event` — what arrived (id, time, source, endpoint, headers, and `body`). Secret header values are `[redacted]`
- `matches` — the current routing rules that match the event
- `jobs` — the event's jobs, oldest first, each with its attempts
- `entries` — the same history in chronological order (`arrival`, `match`, `job`, `attempt`)
- `truncated` — true when jobs, attempts, or output were dropped to stay within the caps

`body` and `output` are standard JSON base64 strings. `http_status` is omitted when an attempt never received an HTTP response (it is never `0`). `output_truncated` is true when capture or persistence already dropped bytes (stored output is capped at 64 KiB). `output_omitted` is true when the timeline dropped the raw output to stay within the in-memory cap; status, error, and `http_status` remain.

The same `/api` tree (also behind Basic auth) serves list and queue-control endpoints used by the UI:

- `GET /api/events` — recent events, newest first. Each item includes redacted `headers`, a `job_count`, and an `outcome` (`no_rule_matched`, `jobs_pending`, `all_succeeded`, `some_failed`, or `cancelled`). `cancelled` is used only when every job of the event is cancelled; a mix of succeeded and cancelled stays `all_succeeded`. Bodies are omitted; use the timeline API for one event's payload.
- `GET /api/jobs` — jobs, newest first. Each item has the stored `state` (`pending`, `running`, `completed`, `failed`, `cancelled`), a derived `display_state`, and `original_max_attempts` (the enqueue-time budget; a `max_attempts` above it means the job has been manually retried). Filter with `state`, `display_state`, `queue`, and `kind`.
- `GET /api/queues` — queues by name, with `paused`, `depth` (pending jobs), `running`, and `failed`.
- `GET /api/counts` — totals for the sidebar and Overview: `events`, `events_24h`, `jobs` (by display state, plus `total`), `queues`, `queues_paused`, and the configured `webhook_endpoints`, `routing_rules`, and `http_targets`.
- `POST /api/queues/{name}/pause` and `POST /api/queues/{name}/resume` — pause stops new claims from that queue; jobs already running finish. An unknown queue returns `404 {"error":"queue not found"}`.
- `POST /api/jobs/{id}/retry` — re-queues a failed job for immediate pickup with a fresh attempt budget. Attempt history is kept; `max_attempts` is set to `attempt + original_max_attempts` so each retry grants exactly the enqueue-time budget and attempt numbers never repeat. Ineligible states return `409 {"error":"job cannot be retried"}`; an unknown id returns `404 {"error":"job not found"}`.
- `POST /api/jobs/{id}/cancel` — cancels a pending or running job. A failed, completed, or already cancelled job returns `409 {"error":"job cannot be cancelled"}`; an unknown id returns `404 {"error":"job not found"}`.

State-changing `/api` requests (POST, PUT, PATCH, DELETE) also require a non-empty `X-Postkeep-Request` header (the UI sends `1`). Browser requests must send `Sec-Fetch-Site: same-origin` or `none`; `cross-site` and `same-site` are rejected with `403 {"error":"forbidden"}`. Non-browser clients such as curl may omit `Sec-Fetch-Site`. GET, HEAD and OPTIONS are unchanged, and `/in/{name}` is not under `/api`.

List results are bounded: `limit` defaults to 50 and is capped at 1000. Events and jobs take a `before` cursor (the `id` of the last item on the previous page). Queues are name-ascending and take `after` (the last name). Invalid `limit` or `before` values return `400`. Server errors are logged with the error, route, and status, never request or response headers or bodies.

The polled GETs (`/api/events`, `/api/jobs`, `/api/queues`, `/api/counts` and the event timeline) send a strong `ETag` (a hash of the JSON body) with `Cache-Control: private, no-cache`. A request whose `If-None-Match` names the current tag gets `304 Not Modified` with no body, so the UI's 5-second poll costs almost nothing while nothing changes. Error responses carry neither header. See [ADR 0004](docs/adr/0004-live-updates-by-polling.md).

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
curl -s -u "admin:${PASSWORD}" -H "X-Postkeep-Request: 1" -X POST localhost:8080/api/jobs/42/cancel
```

## Developing

Module path: `gitea.wellhoner.com/stefan.wellhoner/postkeep` (Go 1.27+). Local builds can set `GOTOOLCHAIN=go1.27.4` or rely on the `toolchain go1.27.4` line in `go.mod`.

`go get` / `go build ./...` need no Node — the built-in web UI is prebuilt and committed, then embedded in `postkeepd`.

See [CONTRIBUTING.md](CONTRIBUTING.md) for DCO sign-off and clean-room rules.

## Clean-room note

Postkeep is inspired by the ideas behind job queues such as [River](https://riverqueue.com), but it is an independent, clean-room implementation. It is not a fork of River and is not API-compatible with River or River Pro.

No River or River Pro source code, schema, UI layout or documentation wording is copied or used. Postkeep is built only from public, high-level descriptions and general patterns, and contributors must follow the same rule (see [CONTRIBUTING.md](CONTRIBUTING.md)).

## Licence

[MIT](LICENSE) © 2026 Stefan Wellhoner
