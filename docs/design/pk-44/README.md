# PK-44 — Live updates

Design notes for [PK-44](https://pulse-engine.atlassian.net/browse/PK-44) (epic [PK-8](https://pulse-engine.atlassian.net/browse/PK-8)). Live chrome already sits on the PK-68 / PK-40 shell (`LiveIndicator` in `PageHeader`). This pack specifies the states, placement, motion and accessibility for list updates. Build on the components and theme already in `ui/web`.

Penpot file: Postkeep (`52a5041f-08a1-80f1-8008-c2f4b351af4b`). The Penpot connector was not connected when this pack was assembled (`No Penpot instance connected`), so nothing new was exported from the live file. These notes reuse the existing desktop exports already in the PK-40 (and PK-42) packs. No new screens were invented.

## Ticket scope

State rules below are only what [PK-44](https://pulse-engine.atlassian.net/browse/PK-44) says, plus the live chrome already drawn in the PK-40 / PK-42 packs. Do not extend them.

- **Scope:** a stream from `postkeepd` (server-sent events or equivalent), driven by the Notifier, for event / job / queue changes. The UI subscribes and updates lists, and reconnects on drop.
- **Done when:** lists update within ~1s of a change, without a page reload.
- **Out of scope (from the ticket):** multi-instance fan-out (single replica in MVP).
- **Stack (locked 2026-10-09):** SSE endpoint on stdlib `net/http` (`http.Flusher`); React `EventSource` client with reconnect.

What is already on `main` is a PK-40 stand-in, not the ticket’s locked stack: React Query polls lists and counts every 5s (`POLL_INTERVAL_MS`). [PR 36 QA comment 259](https://gitea.wellhoner.com/stefan.wellhoner/postkeep/pulls/36#issuecomment-259) must-fix 3 asked the healthy label to admit that interval (for example `Live · 5s`). That copy is now what `liveLabel()` returns. The indigo exports still say `Live`; treat them as the same chip, with the updated copy.

Whether PK-44 keeps 5s polling or switches to SSE is an open question for Paige (see the end of this file). 5s polling cannot meet the ~1s Done-when. This pack specifies the chrome, which works with either mechanism; it does not choose the transport.

## Theme and tokens

Use colour tokens, never raw hex. The source of truth in the repo is `ui/web/src/colors.css` (PK-68 / PR 22), with both themes:

- Light = Rosé Pine Dawn (`text.primary` is the Dawn text token)
- Dark = Rosé Pine

Do not add a second `docs/design/tokens.css`. Semantic token names used in Penpot and in the notes below (`bg.page`, `text.primary`, `status.danger.fg`, …) map onto the `--color-*` variables in that CSS file. See [`docs/design/token-map.md`](../token-map.md).

**Important:** the events, jobs, reconnecting and live-off PNGs linked below are desktop exports of the original indigo theme (1024×640). They predate the Rosé Pine retokening. Treat them as layout, components, copy and states — not as a colour source. The Overview light and dark PNGs are the Rosé Pine 2× exports and are the colour reference for the chip on that shell.

No new colour tokens are required. No mobile exports exist.

## Screens

There is no new PNG in this folder. Live-update states already live in the PK-40 pack (same files already on `main`). Event-detail “Updating live” lives in the PK-42 pack.

| File | Screen / state | Theme | What it covers |
|---|---|---|---|
| [`../pk-40/events-list.png`](../pk-40/events-list.png) | Events list, populated, live | Indigo, desktop 1024×640 | `Live` chip in the page header, “↑ 3 new events” pill, leading accent bar and tint on the top row |
| [`../pk-40/events-reconnecting.png`](../pk-40/events-reconnecting.png) | Events, live reconnecting | Indigo, desktop 1024×640 | `Reconnecting…` chip, warning banner, Refresh now, stale list kept on screen |
| [`../pk-40/events-live-updates-off.png`](../pk-40/events-live-updates-off.png) | Events, live updates cut | Indigo, desktop 1024×640 | `Offline - live updates off` chip, header Refresh, info banner. Annotation: variant for builds without SSE (cut-order #1); no live pill, no “N new events”, explicit Refresh |
| [`../pk-40/events-loading.png`](../pk-40/events-loading.png) | Events loading | Indigo, desktop 1024×640 | Filter and table skeletons; the header chip still reads `Live` |
| [`../pk-40/jobs-list.png`](../pk-40/jobs-list.png) | Jobs list, populated, live | Indigo, desktop 1024×640 | `Live` chip in the page header. No “N new jobs” pill and no new-row highlight |
| [`../pk-40/overview-light.png`](../pk-40/overview-light.png) | Overview, live | Rosé Pine Dawn, desktop 2× | `Live` chip in the page header; colour reference for light |
| [`../pk-40/overview-dark.png`](../pk-40/overview-dark.png) | Overview, live | Rosé Pine, desktop 2× | Same layout as light |
| [`../pk-40/queues.png`](../pk-40/queues.png) | Queues, live | Indigo, desktop 1024×640 | Same header chip. Queue pause is a different feature, not a live-stream pause |
| [`../pk-42/event-detail.png`](../pk-42/event-detail.png) | Event detail, populated | Indigo, desktop 1024×882 | Header `LiveIndicator`, plus “Updating live” on the timeline (specified in PK-42) |

The PR 36 QA captures under `/workspace/postkeep/qa/pr36/` (not in this repo) confirm the same header placement on Overview, Events and Jobs in Rosé Pine, still labelled `Live` before must-fix 3 landed. Do not treat those captures as the source for the healthy copy.

## Placement of the Live indicator

Shared chrome: `Sidebar`, `NavItem` / `NavItem` active, `BrandMark`, `BrandWordmark`, `PageHeader`, `LiveIndicator`.

On Overview, Events and Jobs, `LiveIndicator` sits in the right-hand `PageHeader` aside — trailing any page-specific actions (PK-41 already places job-detail Cancel / Retry immediately before it). The `Page` container on `main` mounts this chip on every page that uses it, so the same placement also appears on Queues (drawn in `queues.png`) and, in code, on Settings and the 404 page. There is no export that hides the chip on those pages. Do not invent a different placement per list.

The healthy label is `Live · 5s` while the UI is polling on a 5s interval. Derive the number from the interval (`POLL_INTERVAL_MS` today), do not hard-code a second copy. If PK-44 ships SSE and drops polling, that suffix no longer applies — do not invent the SSE label here.

## States

### Live polling

Drawn on the populated Events, Jobs, Queues and Overview boards, and on Events loading. Chip: green / `status.success.*` (`--color-success`) label and dot, on `bg.surface` with `border.default`. Copy in the exports is `Live`; use `Live · 5s` as above.

Counts and list rows that are already on the screen may refresh in place. New event rows must not jump the table — see [New rows arrived](#new-rows-arrived).

### Paused / live updates off

No user control to pause or resume the live stream is drawn in any export, and the ticket does not ask for one. Do not invent a pause toggle.

The only related export is [`../pk-40/events-live-updates-off.png`](../pk-40/events-live-updates-off.png): a **server / build variant** (cut-order #1) for builds without SSE. Chip copy: `Offline - live updates off`. The dot and label are muted / `status.neutral.*` / `text.muted`, not danger. Banner (`Banner` info): “Live updates are off” / “This server runs without live updates. Refresh to see new events.” / “Refresh”. A `Refresh` button also sits in the header, before the chip. There is no “N new events” pill.

Do not reuse this “Offline” copy for a failed poll or a dropped stream. That is the reconnecting / error path below.

### Stale or reconnecting

Drawn on [`../pk-40/events-reconnecting.png`](../pk-40/events-reconnecting.png). Chip: `Reconnecting…`, warning colour — label `status.warn.fg` (`--color-warning-text`), dot `--color-warning`. The stale list stays on screen. Banner (`Banner` warning, `role="alert"`): “Reconnecting to live updates...” / “Connection lost 6s ago. Retrying every few seconds; lists may be stale.” / “Refresh now”.

The “Connection lost *Ns* ago” wording is what that board shows. There is no Jobs, Queues or Overview reconnecting board; reuse this Events pattern, do not invent different copy.

On `main`, a stale refetch (`isError` with data still shown) uses the title “Can't reach the API” and the body “Retrying every few seconds; lists may be stale.” The export title is the reconnecting line above. Prefer the export’s reconnecting title when a stream or poll is retrying; do not invent a third banner.

### Error

There is no standalone “API unreachable” / first-load error export. PK-40 already listed that as a gap. The only error-adjacent live export is the reconnecting board above.

On `main`, a first-load failure (no data) uses `Banner` warning: “Couldn't load events” (or jobs / queues) plus the API error or “Please try again.”, with “Refresh now”. SideNav also shows a danger `Offline` badge and “Can't reach API” when the counts query fails. Keep those patterns; do not invent a danger-tone live chip or a new error board.

The code path that maps a failed, not-currently-fetching counts query to a danger `Offline` chip is not in the exports. Do not treat S10’s muted “Offline - live updates off” and a connection failure as the same state.

### New rows arrived

Drawn only on [`../pk-40/events-list.png`](../pk-40/events-list.png):

- A centered `NewEventsPill` above the table: “↑ 3 new events”, solid `accent.default` (`--color-primary`) with `text.inverse` / `--color-on-primary`. It is a control — clicking it reveals the new rows.
- The table itself does not jump. That rule is already in the PK-40 pack.
- The top visible row has a leading `accent.default` bar and a subtle `accent.subtle` fill (proposed `--color-accent-subtle`; until that variable lands, follow the reuse note in [`token-map.md`](../token-map.md)). Only that top row is highlighted in the export, even though the pill counts three. Do not invent a highlight on every pending row, a fade duration, or a selection state.

There is no “N new jobs” (or queues / Overview) pill, and no new-row highlight, in those exports. Do not invent them. Jobs, queues and Overview currently refresh in place on `main`.

## Motion and accessibility

No motion is drawn in the exports: the chip is a static dot and label, the new-row tint is a static fill, and the pill does not animate in. Do not invent a pulse or a slide. If a subtle pulse on the live dot, or a short fade on the new-row tint, is added in implementation, it must honour `prefers-reduced-motion: reduce` — no pulse, no fade, instant state change, static tint allowed.

Announce count changes with `aria-live="polite"`, not `assertive`: sidebar nav counts, Overview stat values, the “N new events” count, and list totals / “Showing n–m of total”. The table body itself is not a live region (that would re-announce the whole list). The new-events pill is the polite signal that rows are waiting.

`Banner` warning / danger already uses `role="alert"`; `Banner` info uses `role="status"`. Keep that for reconnecting, live-off and load errors so the banner, not a second assertive region, announces the failure. The `LiveIndicator` text should stay visible (colour is not the only signal). Do not auto-focus or auto-scroll the table when new rows arrive; the pill is the opt-in.

The loading export still shows a healthy `Live` chip over skeletons. Code has a `Connecting…` / `loading` status that is not in any board. Do not invent that as a required label; it is listed as a gap.

## Coverage versus gaps

Covered:

- `LiveIndicator` placement in the page header on Overview, Events and Jobs (and Queues, as already drawn)
- Healthy live chip, with the `Live · 5s` polling label from PR 36 must-fix 3
- Reconnecting / stale list, warning banner and Refresh now (Events)
- Live-updates-off server / build variant (cut-order #1): muted offline chip, info banner, header Refresh, no new-events pill
- “N new events” pill and top-row accent highlight on the Events list, without jumping the table
- Token reuse only; no new `--color-*` variables
- Reduced-motion and `aria-live="polite"` rules for counts

Missing — do not invent these; they still need designing or exporting in Penpot, or a product call (see open questions):

- A user control to pause or resume live updates (not in the ticket, not in any export)
- A healthy-state label for SSE, if polling is replaced (the interval suffix would be wrong)
- Reconnecting, live-off, new-row pill / highlight, or first-load error boards for Jobs, Queues or Overview
- A distinct connection-error chip that is not S10’s “live updates off” and not S06’s `Reconnecting…`
- `Connecting…` / loading on the chip (in code, not in the loading export)
- Rosé Pine light and dark for the Events / Jobs live, reconnecting and live-off boards (Overview is the colour reference)
- Mobile layouts
- Motion (pulse, fade) — none is drawn
- Timeline-only reconnecting / offline chrome on event detail (PK-42 already lists this)
- States S02, S03, S05, S07 and S09 were built in Penpot but never exported (export API timeouts). Their contents are not in this pack, so they are not used as references here.

## Open questions for Paige

1. **Transport vs Done-when.** The ticket locks SSE and “lists update within ~1s”. `main` polls every 5s and honestly labels `Live · 5s`. Should PK-44 switch to SSE (and what should the healthy chip say), or is polling acceptable if the Done-when is revised?
2. **User-paused live updates.** Not in the ticket. S10 is a build without SSE, not a pause toggle. In or out of MVP?
3. **Jobs, queues and Overview.** Only Events has the “N new …” pill and top-row highlight. Should the other lists pin the same way, or is in-place refresh enough?

Out of scope for PK-44: wiring Replay (PK-36 / PK-38), retry and cancel (PK-41), event-detail timeline layout (PK-42), queue pause / resume (PK-40), multi-instance fan-out.
