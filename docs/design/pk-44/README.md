# PK-44 — Live updates

Design notes for [PK-44](https://pulse-engine.atlassian.net/browse/PK-44) (epic [PK-8](https://pulse-engine.atlassian.net/browse/PK-8)). Live chrome already sits on the PK-68 / PK-40 shell (`LiveIndicator` in `PageHeader`). This pack specifies the states, placement, motion and accessibility for list updates. Build on the components and theme already in `ui/web`.

Penpot file: Postkeep (`52a5041f-08a1-80f1-8008-c2f4b351af4b`). The Penpot connector was not connected when this pack was assembled (`No Penpot instance connected`), so nothing new was exported from the live file. These notes reuse the existing desktop exports already in the PK-40 (and PK-42) packs. No new screens were invented.

## Ticket scope

The original ticket text still says SSE and “lists update within ~1s”. [PK-44 comment 10216](https://pulse-engine.atlassian.net/browse/PK-44?focusedCommentId=10216) (Paige, 2026-11-13) amends Done-when and the mechanism for MVP. Use the amended rules below; do not treat SSE as an MVP assumption.

- **Mechanism (MVP):** 5s polling, already on `main` (`POLL_INTERVAL_MS`). The healthy chip stays `Live · 5s`, as [PR 36 QA comment 259](https://gitea.wellhoner.com/stefan.wellhoner/postkeep/pulls/36#issuecomment-259) must-fix 3 asked and as `liveLabel()` already returns. The indigo exports still say `Live`; treat them as the same chip, with the updated copy.
- **Done when:** open lists reflect new or changed rows within about 5s with no manual reload; the chip keeps `Live · 5s`; polling stops while the tab is hidden; a failed poll shows a stale or offline state on the chip (and the existing banner), instead of silently freezing.
- **Out of scope (MVP):** multi-instance fan-out (from the ticket); a user pause or toggle for live updates (comment 10216); SSE (moves to Next). Parker owns the mechanism and can override if polling hurts the Pi.

## Decisions

Recorded from [PK-44 comment 10216](https://pulse-engine.atlassian.net/browse/PK-44?focusedCommentId=10216):

1. **Transport.** Polling stays for MVP. SSE moves to Next. Done-when is the 5s / hidden-tab / stale-or-offline rule above, not the original ~1s SSE wording.
2. **User pause.** A user pause or toggle for live updates is out of scope for MVP (Next). [`events-live-updates-off.png`](../pk-40/events-live-updates-off.png) (S10) is a **server / build variant** (cut-order #1) for builds without live updates, not a toggle.
3. **New rows.** Only Events gets the “N new events” pill and the top-row highlight. Jobs, Queues and Overview refresh in place.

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
| [`../pk-40/events-reconnecting.png`](../pk-40/events-reconnecting.png) | Events, live reconnecting | Indigo, desktop 1024×640 | Warning chip, warning banner, Refresh now, stale list kept on screen. Closest board for a failed poll; use the polling copy in [Stale or offline](#stale-or-offline-failed-poll), not the SSE-era `Reconnecting…` label |
| [`../pk-40/events-live-updates-off.png`](../pk-40/events-live-updates-off.png) | Events, live updates cut | Indigo, desktop 1024×640 | `Offline - live updates off` chip, header Refresh, info banner. Build variant (cut-order #1), not a user pause. No live pill, no “N new events”, explicit Refresh |
| [`../pk-40/events-loading.png`](../pk-40/events-loading.png) | Events loading | Indigo, desktop 1024×640 | Filter and table skeletons; the header chip still reads `Live` |
| [`../pk-40/jobs-list.png`](../pk-40/jobs-list.png) | Jobs list, populated, live | Indigo, desktop 1024×640 | `Live` chip in the page header. No “N new jobs” pill and no new-row highlight — refresh in place |
| [`../pk-40/overview-light.png`](../pk-40/overview-light.png) | Overview, live | Rosé Pine Dawn, desktop 2× | `Live` chip in the page header; colour reference for light. Counts and tables refresh in place |
| [`../pk-40/overview-dark.png`](../pk-40/overview-dark.png) | Overview, live | Rosé Pine, desktop 2× | Same layout as light |
| [`../pk-40/queues.png`](../pk-40/queues.png) | Queues, live | Indigo, desktop 1024×640 | Same header chip; depth and counts refresh in place. Queue pause is a different feature, not a live-stream pause |
| [`../pk-42/event-detail.png`](../pk-42/event-detail.png) | Event detail, populated | Indigo, desktop 1024×882 | Header `LiveIndicator`, plus “Updating live” on the timeline (specified in PK-42) |

The PR 36 QA captures under `/workspace/postkeep/qa/pr36/` (not in this repo) confirm the same header placement on Overview, Events and Jobs in Rosé Pine, still labelled `Live` before must-fix 3 landed. Do not treat those captures as the source for the healthy copy.

## Placement of the Live indicator

Shared chrome: `Sidebar`, `NavItem` / `NavItem` active, `BrandMark`, `BrandWordmark`, `PageHeader`, `LiveIndicator`.

On Overview, Events and Jobs, `LiveIndicator` sits in the right-hand `PageHeader` aside — trailing any page-specific actions (PK-41 already places job-detail Cancel / Retry immediately before it). The `Page` container on `main` mounts this chip on every page that uses it, so the same placement also appears on Queues (drawn in `queues.png`) and, in code, on Settings and the 404 page. There is no export that hides the chip on those pages. Do not invent a different placement per list.

The healthy label is `Live · 5s`. Derive the number from the interval (`POLL_INTERVAL_MS` today); do not hard-code a second copy.

## States

### Live polling

Drawn on the populated Events, Jobs, Queues and Overview boards, and on Events loading. Chip: green / `status.success.*` (`--color-success`) label and dot, on `bg.surface` with `border.default`. Copy in the exports is `Live`; use `Live · 5s` as above.

Jobs, Queues and Overview refresh in place. New event rows must not jump the table — see [New rows arrived](#new-rows-arrived).

### Stale or offline (failed poll)

A failed poll must be visible on the **Live chip itself**, not only on the banner. There is no dedicated board for this copy: [`../pk-40/events-reconnecting.png`](../pk-40/events-reconnecting.png) is the layout to reuse (warning chip, warning banner, Refresh now, stale list kept on screen). Use existing tokens only; no new variables and no raw hex.

**`Stale · retrying`** — first failed poll while the page already has data, and while a retry is in flight.

- Label and dot: warning. Label `status.warn.fg` (`--color-warning-text`), dot `--color-warning`. Same chip chrome (`bg.surface`, `border.default`).
- S06’s chip reads `Reconnecting…`. That is this slot; use `Stale · retrying` so the copy is honest about polling.
- Banner (`Banner` warning, `role="alert"`): “Can't reach the API” / “Retrying every few seconds; lists may be stale.” / “Refresh now”. The stale list stays on screen. S06’s “Reconnecting to live updates...” / “Connection lost 6s ago…” is the same banner slot; use the polling copy above (already on `main`). There is no Jobs, Queues or Overview failed-poll board; reuse this Events pattern, do not invent different copy.

**`Offline`** — first failed poll when there is no cached data (first-load failure), or when retries have stopped and the list is still not fresh.

- Copy: `Offline`. This is not S10’s `Offline - live updates off` (that build variant is below).
- Label and dot: muted. Label `text.muted` (`--color-text-muted`), dot `text.muted`. Warning is reserved for `Stale · retrying`.
- Banner on first load (`Banner` warning): “Couldn't load events” (or jobs / queues) plus the API error or “Please try again.”, with “Refresh now”. If a stale list is still on screen and retries have stopped, keep the list and the “Can't reach the API” banner, with “Refresh now”.

**Trigger and recovery.** The chip leaves `Live · 5s` on the first failed poll — do not wait for a second failure. The next successful poll, or a successful Refresh now, returns the chip to `Live · 5s` and dismisses the banner. No success toast.

**Announcements.** Put `aria-live="polite"` on the chip (or a visually hidden equivalent) so a status change is announced in words, not only by colour. Announce the visible label, spoken naturally: “Stale, retrying”, “Offline”, and on recovery “Live, 5 seconds”. Do not use `assertive`; the warning banner already uses `role="alert"`.

SideNav already shows a danger `Offline` badge and “Can't reach API” when the counts query fails. That footer treatment stays; it is not a substitute for the header chip states above. The danger `Offline` chip currently in `LiveIndicator.css` on `main` should follow this muted `Offline` spec instead, so it is not confused with S10 and is not a third (danger) treatment.

### Live updates off (build variant, not a toggle)

A user control to pause or resume the live stream is out of scope for MVP (Next). Do not invent a pause toggle.

[`../pk-40/events-live-updates-off.png`](../pk-40/events-live-updates-off.png) is a **server / build variant** (cut-order #1) for builds that run without live updates. Chip copy: `Offline - live updates off`. The dot and label are muted / `status.neutral.*` / `text.muted`, not danger. Banner (`Banner` info): “Live updates are off” / “This server runs without live updates. Refresh to see new events.” / “Refresh”. A `Refresh` button also sits in the header, before the chip. There is no “N new events” pill.

Do not reuse this “Offline - live updates off” copy for a failed poll. That is [Stale or offline](#stale-or-offline-failed-poll).

### New rows arrived

Drawn only on [`../pk-40/events-list.png`](../pk-40/events-list.png), and **only Events** uses this pattern:

- A centered `NewEventsPill` above the table: “↑ 3 new events”, solid `accent.default` (`--color-primary`) with `text.inverse` / `--color-on-primary`. It is a control — clicking it reveals the new rows.
- The table itself does not jump. That rule is already in the PK-40 pack.
- The top visible row has a leading `accent.default` bar and a subtle `accent.subtle` fill (proposed `--color-accent-subtle`; until that variable lands, follow the reuse note in [`token-map.md`](../token-map.md)). Only that top row is highlighted in the export, even though the pill counts three. Do not invent a highlight on every pending row, a fade duration, or a selection state.

Jobs, Queues and Overview have no “N new …” pill and no new-row highlight in the exports. They refresh in place. Do not add a pill or highlight there.

## Hidden tab

Polling stops while the tab is hidden, and resumes on focus with an immediate refresh. Paige noted that the default background behaviour is enough; do not invent a custom hidden-tab mode.

The chip does **not** change just because polling has paused. It stays on its last state (usually `Live · 5s`; or `Stale · retrying` / `Offline` if it was already failed). There is no “Paused” or “Hidden” label, and no `aria-live` announcement for the pause itself.

On focus, refresh immediately and then resume the 5s interval. If that refresh succeeds, the chip is (or returns to) `Live · 5s`, with the recovery announcement only if the chip had left Live. If it fails, apply [Stale or offline](#stale-or-offline-failed-poll) as usual.

## Motion and accessibility

No motion is drawn in the exports: the chip is a static dot and label, the new-row tint is a static fill, and the pill does not animate in. Do not invent a pulse or a slide. If a subtle pulse on the live dot, or a short fade on the new-row tint, is added in implementation, it must honour `prefers-reduced-motion: reduce` — no pulse, no fade, instant state change, static tint allowed.

Announce count changes with `aria-live="polite"`, not `assertive`: sidebar nav counts, Overview stat values, the “N new events” count, and list totals / “Showing n–m of total”. The table body itself is not a live region (that would re-announce the whole list). The new-events pill is the polite signal that rows are waiting. Chip status changes use the same polite live region, with the wording in [Stale or offline](#stale-or-offline-failed-poll).

`Banner` warning / danger already uses `role="alert"`; `Banner` info uses `role="status"`. Keep that for stale / offline, live-off and load errors so the banner, not a second assertive region, announces the failure. The `LiveIndicator` text should stay visible (colour is not the only signal). Do not auto-focus or auto-scroll the table when new rows arrive; the pill is the opt-in.

The loading export still shows a healthy `Live` chip over skeletons. Code has a `Connecting…` / `loading` status that is not in any board. Do not invent that as a required label; it is listed as a gap.

## Coverage versus gaps

Covered:

- `LiveIndicator` placement in the page header on Overview, Events and Jobs (and Queues, as already drawn)
- Healthy live chip, with the `Live · 5s` polling label from PR 36 must-fix 3
- Failed-poll chip states: `Stale · retrying` (warning) and `Offline` (muted), including trigger, recovery and `aria-live` wording, reusing the S06 layout
- Live-updates-off server / build variant (cut-order #1): muted “Offline - live updates off” chip, info banner, header Refresh, no new-events pill
- “N new events” pill and top-row accent highlight on the Events list only, without jumping the table; Jobs, Queues and Overview refresh in place
- Hidden-tab behaviour: polling pauses, chip unchanged, immediate refresh on focus
- Token reuse only; no new `--color-*` variables
- Reduced-motion and `aria-live="polite"` rules for counts and chip status

Missing — do not invent these; they still need designing or exporting in Penpot:

- A dedicated board for the `Stale · retrying` / `Offline` chip copy (S06 is layout-only; the labels above are specified here, not drawn)
- Failed-poll or live-off boards for Jobs, Queues or Overview (reuse the Events pattern)
- `Connecting…` / loading on the chip (in code, not in the loading export)
- Rosé Pine light and dark for the Events / Jobs live, failed-poll and live-off boards (Overview is the colour reference)
- Mobile layouts
- Motion (pulse, fade) — none is drawn
- Timeline-only stale / offline chrome on event detail (PK-42 already lists reconnecting / offline as a gap)
- States S02, S03, S05, S07 and S09 were built in Penpot but never exported (export API timeouts). Their contents are not in this pack, so they are not used as references here.

Out of scope for PK-44 MVP: SSE (Next; Parker owns the mechanism), a user pause or toggle for live updates (Next), wiring Replay (PK-36 / PK-38), retry and cancel (PK-41), event-detail timeline layout (PK-42), queue pause / resume (PK-40), multi-instance fan-out.
