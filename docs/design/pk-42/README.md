# PK-42 — Event detail and timeline

Design exports for [PK-42](https://pulse-engine.atlassian.net/browse/PK-42) (epic [PK-8](https://pulse-engine.atlassian.net/browse/PK-8)). Build the event detail page on the PK-68 shell, components and theme already in `ui/web`, and on the PK-40 lists (the events list is the entry point). The timeline data comes from `GET /api/events/{id}/timeline` (PK-39 / [PR 26](https://gitea.wellhoner.com/stefan.wellhoner/postkeep/pulls/26)).

Penpot file: Postkeep (`52a5041f-08a1-80f1-8008-c2f4b351af4b`). The Penpot connector was not connected when this pack was assembled (`No Penpot instance connected`), so nothing new was exported from the live file. These PNGs are the existing desktop exports.

Build order (from the [PK-8 comment](https://pulse-engine.atlassian.net/browse/PK-8)): PK-40, then PK-42, then PK-41. The Replay button is designed here but ships after PK-36. Retry and cancel live on this timeline (and on the PK-40 jobs list) and ship in PK-41.

## Theme and tokens

Use colour tokens, never raw hex. The source of truth in the repo is `ui/web/src/colors.css` (PK-68 / PR 22), with both themes:

- Light = Rosé Pine Dawn (`text.primary` is the Dawn text token)
- Dark = Rosé Pine

Do not add a second `docs/design/tokens.css`. Semantic token names used in Penpot and in the notes below (`bg.page`, `text.primary`, `status.danger.fg`, …) map onto the `--color-*` variables in that CSS file. See [`docs/design/token-map.md`](../token-map.md).

**Important:** the indigo event-detail, replay-confirm and event-not-found PNGs in this folder are desktop exports of the original indigo theme. They predate the Rosé Pine retokening. Treat them as layout, components, copy and states — not as a colour source. The event-detail light and dark PNGs are the Rosé Pine 2× exports and are the colour reference for this screen.

No mobile exports exist.

## Screens in this folder

| File | Screen / state | Theme | What it covers |
|---|---|---|---|
| `event-detail.png` | Event detail, populated, with timeline | Indigo, desktop 1024×882 | Header metadata, headers table, pretty-printed body, event-to-job timeline (original run + Replay #1), Replay and Copy as curl, Retry/Cancel on a failed job, live updating |
| `event-detail-light.png` | Event detail, populated | Rosé Pine Dawn, desktop 2× (2880×2480) | Same layout as indigo; colour reference for light |
| `event-detail-dark.png` | Event detail, populated | Rosé Pine, desktop 2× (2880×2480) | Same layout as light |
| `replay-confirm-and-failed-toast.png` | Replay confirm + failed toast | Indigo, desktop 1024×640 | Confirm dialog and error toast. The backdrop is the events list (an optional replay entry point); the same dialog and toast apply when Replay is triggered from event detail |
| `event-not-found.png` | Event not found or purged | Indigo, desktop 1024×640 | “Event not found”, 7-day retention explanation, requested ID chip, Back to events |

Mock event and job IDs (`evt_…`, `job_…`) are display stand-ins. The timeline API uses numeric `id` values.

## Components and tokens

Shared chrome on every screen: `Sidebar`, `NavItem` / `NavItem` active, `BrandMark`, `BrandWordmark`, `PageHeader`, `LiveIndicator`.

Shared tokens: `bg.page`, `bg.surface`, `bg.subtle`, `bg.tableHeader`, `bg.rowHover`, `bg.code`, `border.default`, `border.strong`, `text.primary`, `text.secondary`, `text.muted`, `text.inverse`, `accent.default`, `accent.subtle`, `accent.border`, `brand.ink`, `brand.amber`, `sidebar.bg`, `sidebar.item.active`, `sidebar.text`, `sidebar.text.active` (Penpot: `sidebar.textActive`), `sidebar.muted`, `sidebar.border`, `skeleton`, `overlay.scrim`.

### Event detail (header and payload)

Components: `PageHeader`, `Button` secondary (`Copy as curl`) and primary (`Replay event`), `LiveIndicator`, key/value metadata row, headers table, body well with `Pretty` / `Raw` toggle (active Pretty uses `accent.default`).

Metadata shown: event ID (title and breadcrumb), input/source name, received timestamp, method and path (labelled REQUEST), dedupe key, body size and content type, “Replayable until” (received + 7 days). Header values and the body use Mono. Pretty-printed JSON sits in a `bg.code` well.

### Event-to-job timeline

Components: `TimelineItem`, attempt/status dots, `Tag/Replay`, `Button` secondary (`Retry job`), text button (`Cancel job`), `LiveIndicator` (“Updating live”).

Group the original run separately from later replay generations. In the export, Replay #1 is a tinted card (`status.replay.bg` / `status.replay.border`) with a `Tag/Replay` (“Replay #1”) and attribution (who/when, “evaluated with CURRENT rules · originals untouched”).

Entry types shown in the export:

1. Event arrived — method, path, body size, signature verified
2. Routing rules matched — rule names and actions
3. Job created — job ID, kind, queue or HTTP target (including jobs created by a replay)
4. Attempt — number, duration, HTTP status, error, truncated output, or “running…” while live
5. Job final state — for example “Failed · 3 of 3 attempts”

Attempt and job colours (same as the PK-40 job-state badges where they overlap):

- Succeeded attempt → `status.success.*`
- Failed attempt / failed job → `status.danger.*`
- Running / updating live / pending → `status.info.*`
- Arrival and job created (neutral) → `status.neutral.*`
- Replay generation → `status.replay.*`

`matches` from the API is the *current* in-memory rule set, not a historical record. The original-run “rules matched” line is what happened at arrival; a later replay group may show fewer matches if rules have changed (as in the export: “gh-forward no longer matches: rule changed”).

Truncation: the export marks truncated attempt output with “(truncated)”. If the API sets `truncated` or `output_omitted`, say so on the attempt line. There is no separate “timeline truncated” board in this pack.

### Header redaction (PR 26)

The headers table must never show raw secret values, even if `GET /api/events/{id}/timeline` still returns stored inbound headers as-is (PR 26 maps `event.headers` through unchanged; Parker’s review on that PR asked to redact known secret headers in the JSON).

Parker’s list: `Authorization`, `Cookie`, `Proxy-Authorization`, `Postkeep-Signature`. Redact other signature headers the same way — the export already does this for `X-Hub-Signature-256`, shown as `sha256=**** (verified)`.

Display rule, taken from that row (do not invent a different treatment):

- Keep the header name
- Replace the secret with `****`
- If the value has a visible scheme or algorithm prefix (for example `sha256=` or `Bearer `), keep the prefix and redact the rest
- A trailing `(verified)` is allowed when the arrival notes that signature verification succeeded
- `Copy as curl` must use the same redaction; never put a secret into the clipboard

The export does not include rows for `Authorization`, `Cookie`, `Proxy-Authorization` or `Postkeep-Signature`. When those names appear, use the same `****` treatment. Do not invent a new headers-redaction screen.

### Replay (designed here, ships after PK-36)

The primary `Replay event` button is designed in the page header of the event-detail exports. **Do not ship it as a working action in PK-42.** Until PK-36 / PK-38 land, hide it or leave it visibly disabled, with no confirm flow wired up. The confirm dialog and failed toast are in `replay-confirm-and-failed-toast.png` so the interaction is specified for when replay ships.

When it does ship:

- Confirm first (`ConfirmDialog` on `overlay.scrim`). Copy in the export: “Replay this event?” / “Replay sends {id} through the CURRENT routing rules and creates fresh jobs. The original jobs and attempts stay untouched.” / “Rules may have changed since this event arrived on {date}.” Actions: Cancel, Replay event (primary).
- After a failure, `Toast` error (`brand.ink` background, `text.inverse` copy): “Replay failed” plus the reason, Dismiss.
- Disable Replay, with an explanation, if the event is outside the 7-day retention window. That disabled-outside-retention state is not in this pack (see gaps).
- Group new jobs under a new Replay #n card; leave the original run untouched.

### Retry and cancel (slots for PK-41)

The populated timeline already places `Retry job` (secondary button) and `Cancel job` (text button) under a failed job’s final state. **Do not implement those actions in PK-42.** They ship in PK-41, on this timeline and on the PK-40 jobs list (failed → Retry; failed, scheduled or running → Cancel). Keep the placement so the buttons can land on the failed (and later scheduled/running) job entries without a layout change; ship PK-42 without wiring them. There is no standalone retry/cancel confirm board in this pack. Action results appearing as later timeline entries also belong to PK-41.

## Coverage versus gaps

Covered:

- Populated event detail: identity, input, received time, method and path, dedupe key, body size/type, replayable-until, headers, pretty-printed body with Pretty/Raw
- Event-to-job timeline: arrival, rules matched, job created, attempts (failed, succeeded, running), job final state, original run vs Replay #1 grouping, live “Updating live”
- Replay button placement in the header, plus confirm dialog and failed toast (indigo; backdrop is the events list)
- Retry and Cancel placement under a failed timeline job (not wired in this ticket)
- Signature header redaction as shown (`X-Hub-Signature-256` → `sha256=**** (verified)`)
- Event not found / purged (indigo)
- Rosé Pine light and dark for the populated event detail

Missing — do not invent these; they still need designing or exporting in Penpot:

- Rosé Pine light and dark for the replay confirm / failed toast and for event-not-found
- Mobile layouts
- Event detail loading
- Event detail API/error (unreachable), as opposed to event-not-found
- No jobs / no routing rule matched
- Lease expired / rescued as a timeline entry (described in the brief, not in these exports)
- Replay in progress and replay succeeded (only confirm + failed toast are exported)
- Replay disabled or hidden because the event is outside retention, with the explanation
- Timeline-only live reconnecting / offline chrome on this page (the events-list live-off states live in the PK-40 pack and feed PK-44)
- A headers table that itself shows `Authorization`, `Cookie`, `Proxy-Authorization` or `Postkeep-Signature` rows (apply the same redaction; no extra board)
- States S02, S03, S05, S07 and S09 were built in Penpot but never exported (export API timeouts). Their contents are not in this pack, so they are not used as references here.

Out of scope for PK-42: result comparison (Later), OpenTelemetry links (Next), wiring Replay (PK-36 / PK-38), wiring retry/cancel (PK-41), live updates as a feature (PK-44).
