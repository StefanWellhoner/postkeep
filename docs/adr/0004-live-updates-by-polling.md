---
status: accepted
date: 2026-11-15
decision-makers: Parker, Paige
consulted: Eli, Dana
---

# Live list updates by polling with ETag revalidation

## Context and Problem Statement

PK-44 asks for lists (events, jobs, queues, Overview) that update without a reload. The ticket text originally locked SSE on `net/http` with an `EventSource` client and a ~1s target. [Comment 10216](https://pulse-engine.atlassian.net/browse/PK-44?focusedCommentId=10216) amended Done-when for MVP: open lists reflect changes within about 5s, polling stops while the tab is hidden, a failed poll shows a stale or offline chip, and SSE moves to Next. [Comment 10218](https://pulse-engine.atlassian.net/browse/PK-44?focusedCommentId=10218) adds that an idle poll must be cheap, via a since-cursor or ETag that leads to an indexed query or a 304. Parker confirmed 5s polling for MVP and owns the mechanism.

postkeepd runs as one process on a Raspberry Pi 5. How should the UI get live updates, and how do we keep an idle poll cheap?

## Decision Drivers

* Done-when in PK-44 comments 10216 and 10218
* Low steady-state cost on a Pi: CPU, memory, open connections, goroutines
* No new long-lived server state to leak (subscribers, heartbeats, write deadlines on streams)
* Fits the existing stack: TanStack Query already polls every 5s (`POLL_INTERVAL_MS`), Basic auth and CSRF already cover `/api`
* Correctness for fields derived from the request time

## Considered Options

* Polling every 5s with a body-hash ETag and `304 Not Modified`
* Polling with a write-generation ETag (in-process change counter)
* Polling with a since-cursor on each list
* SSE stream driven by the Notifier

## Decision Outcome

Chosen option: "Polling every 5s with a body-hash ETag and `304 Not Modified`", because it meets the amended Done-when with no long-lived server state, and it cannot serve stale data.

postkeepd wraps the polled GETs (`/api/events`, `/api/jobs`, `/api/queues`, `/api/counts`, `/api/events/{id}/timeline`) in `withETag`. It buffers the 200 body, sets a strong `ETag` (truncated SHA-256 of the body) and `Cache-Control: private, no-cache`, and answers a matching `If-None-Match` with 304 and no body. Errors pass through without cache headers. The UI fetches GETs with `cache: "no-cache"`, so the browser always revalidates and transparently serves its cached body on a 304; no client code handles 304 itself.

TanStack Query keeps `refetchInterval: 5000` with `refetchIntervalInBackground: false` (polling stops while the tab is hidden) and `refetchOnWindowFocus: true` (immediate refresh on focus).

### Consequences

* Good, because an unchanged poll sends no body and the UI does no JSON parse, zod check or re-render.
* Good, because there is no subscriber registry, heartbeat or stream to leak; each poll is an ordinary bounded request.
* Good, because the ETag reflects exactly what the client would see, including `display_state` (which depends on `now`) and `events_24h`.
* Neutral, because the indexed `LIMIT` list queries still run on each poll. With one open tab that is one small read transaction on the WAL reader pool every 5s per visible list, which is negligible on the Pi.
* Bad, because updates arrive within about 5s rather than ~1s. Accepted for MVP by comment 10216.

### Confirmation

`cmd/postkeepd/etag_test.go` checks the 304 path on every list and counts endpoint, that a new event changes the tag, that errors carry no cache headers, and runs a concurrent poll test under `go test -race`. UI tests cover the chip states and the `cache: "no-cache"` fetch option. Parker reviews the PR.

## Pros and Cons of the Options

### Polling with a body-hash ETag

* Good, because it is a small stateless wrapper on stdlib `net/http`.
* Good, because it is always correct, whatever the handler derives.
* Neutral, because the query still runs; only transfer and client work are saved.

### Polling with a write-generation ETag

An atomic counter bumped on each committed write; the ETag is the counter plus the URL, checked before running the query.

* Good, because an idle poll would skip the query entirely.
* Bad, because `display_state` and `events_24h` change with time, not writes, so the list could stay stale until the next write.
* Bad, because every write path (store, retention, migrations) must bump it, which is easy to miss.

### Polling with a since-cursor

* Good, because it returns only new rows.
* Bad, because it misses changed rows (job state, outcome) unless every table tracks `updated_at` with an index, and it needs merge logic in the UI.

### SSE driven by the Notifier

* Good, because it gives ~1s updates.
* Bad, because it adds long-lived connections, a bounded subscriber set, heartbeats, per-stream write deadlines that conflict with the server `WriteTimeout`, and reconnect logic in the UI. The Notifier today only wakes claim loops, and does not cover event inserts or job state changes.
* Bad, because comment 10216 moves it to Next.

## More Information

Revisit when SSE comes back from Next, or if a profile on the Pi shows the 5s list queries matter. A write generation could then short-circuit the query for endpoints with no time-derived fields (events, queues).
