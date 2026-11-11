# PK-41 — Retry and cancel

Design exports for [PK-41](https://pulse-engine.atlassian.net/browse/PK-41) (epic [PK-8](https://pulse-engine.atlassian.net/browse/PK-8)). Retry and Cancel live on the PK-42 event timeline (under a job entry) and on the PK-40 jobs list (row actions). Build them on the PK-68 shell, components and theme already in `ui/web`.

Penpot file: Postkeep (`52a5041f-08a1-80f1-8008-c2f4b351af4b`). The Penpot connector was not connected when this pack was assembled (`No Penpot instance connected`), so nothing new was exported from the live file. These PNGs are the existing desktop exports. No new screens were invented.

Build order (from the [PK-8 comment](https://pulse-engine.atlassian.net/browse/PK-8)): PK-40, then PK-42, then PK-41. Placement slots for Retry and Cancel were already called out in those packs; this pack specifies the actions themselves.

## Theme and tokens

Use colour tokens, never raw hex. The source of truth in the repo is `ui/web/src/colors.css` (PK-68 / PR 22), with both themes:

- Light = Rosé Pine Dawn (`text.primary` is the Dawn text token)
- Dark = Rosé Pine

Do not add a second `docs/design/tokens.css`. Semantic token names used in Penpot and in the notes below (`bg.page`, `text.primary`, `status.danger.fg`, …) map onto the `--color-*` variables in that CSS file. See [`docs/design/token-map.md`](../token-map.md).

**Important:** `job-detail.png` in this folder, and the jobs-list and indigo event-detail boards in the PK-40 / PK-42 packs, are desktop exports of the original indigo theme. They predate the Rosé Pine retokening. Treat them as layout, components, copy and states — not as a colour source. The event-detail light and dark PNGs in the PK-42 pack are the Rosé Pine 2× exports and are the colour reference for the timeline placement.

No mobile exports exist.

## Which states allow which action

State rules below are only what [PK-41](https://pulse-engine.atlassian.net/browse/PK-41) says. Do not extend them to other job states.

- **Retry:** retry a failed job manually. Done when: a job that exhausted retries can be retried from the UI and succeeds against a fixed target.
- **Cancel:** cancel a failed, scheduled or running job. Done when: cancel stops a running or scheduled job.
- **Result:** the action result appears on the event timeline.
- **Out of scope (from the ticket):** dead letter queue (Next); bulk actions.

## Screens

The only new export in this folder is the job-detail board, which is the one place a Cancel confirm is drawn. Timeline and jobs-list placement live in the PK-42 and PK-40 packs (same files already on `main`).

| File | Screen / state | Theme | What it covers |
|---|---|---|---|
| `job-detail.png` | Job detail, failed job, with Cancel confirm | Indigo, desktop 1024×711 | Page-header Cancel (danger) and Retry (primary), failed banner, confirm dialog on Cancel. Annotation on the board is quoted below; it is not an extra state rule |
| [`../pk-42/event-detail.png`](../pk-42/event-detail.png) | Event detail, populated, with timeline | Indigo, desktop 1024×882 | `Retry job` (secondary) and `Cancel job` (text button) under a failed job’s final state |
| [`../pk-42/event-detail-light.png`](../pk-42/event-detail-light.png) | Event detail, populated | Rosé Pine Dawn, desktop 2× (2880×2480) | Same timeline placement; colour reference for light |
| [`../pk-42/event-detail-dark.png`](../pk-42/event-detail-dark.png) | Event detail, populated | Rosé Pine, desktop 2× (2880×2480) | Same layout as light |
| [`../pk-40/jobs-list.png`](../pk-40/jobs-list.png) | Jobs list, populated | Indigo, desktop 1024×640 | State tabs, row content, and the note “No bulk actions in MVP — retry or cancel one job at a time.” **No row-level Retry or Cancel** |

Mock job and event IDs (`job_…`, `evt_…`) are display stand-ins.

## Components and tokens

Shared chrome: `Sidebar`, `NavItem` / `NavItem` active, `BrandMark`, `BrandWordmark`, `PageHeader`, `LiveIndicator`.

Shared tokens: `bg.page`, `bg.surface`, `bg.subtle`, `bg.tableHeader`, `bg.rowHover`, `border.default`, `border.strong`, `text.primary`, `text.secondary`, `text.muted`, `text.inverse`, `accent.default`, `accent.subtle`, `accent.border`, `brand.ink`, `brand.amber`, `sidebar.bg`, `sidebar.item.active`, `sidebar.text`, `sidebar.text.active` (Penpot: `sidebar.textActive`), `sidebar.muted`, `sidebar.border`, `overlay.scrim`.

The failed banner and job-state badge use `status.danger.*`. Confirm dialogs sit on `overlay.scrim`.

### Placement on the event timeline (PK-42)

On the populated event-detail boards, `Retry job` (`Button` secondary) and `Cancel job` (text button) sit directly under the failed job’s final state (“Failed · 3 of 3 attempts”). That is the enabled placement for a failed job on the timeline.

The text `Cancel job` in those exports uses the same accent/link treatment as other text actions, not the solid danger fill. In Rosé Pine, use `accent.default` (`--color-primary`). `Retry job` stays `Button` secondary.

The Replay #1 group in the same boards shows a running attempt (`status.info.*`) with **no** Retry or Cancel under that job. There is no scheduled job with Cancel on the timeline either. Do not invent those placements; they are listed as gaps.

### Placement on the jobs list (PK-40)

[`../pk-40/jobs-list.png`](../pk-40/jobs-list.png) has no row-level actions. The note on the screen is “No bulk actions in MVP — retry or cancel one job at a time.” The PK-40 pack already asked to leave room at the trailing edge of the job row so an action slot can land later. That slot is still empty in the export. **Do not invent row buttons, menus or icons for this list.**

### Placement on job detail

`job-detail.png` is a failed job (`job_01J9ZM2K7F`, 5 of 5 attempts). In the `PageHeader`, right-aligned before `LiveIndicator`: `Cancel job` (`Button` danger, solid) then `Retry job` (`Button` primary, solid, with a retry icon). This is a different treatment from the timeline (secondary + text). Use each surface as drawn; do not invent a third treatment for the jobs list.

`Button` danger already exists in `ui/web` and maps to `--color-danger`, `--color-on-danger`, `--color-danger-hover` and `--color-danger-active`. See [`docs/design/token-map.md`](../token-map.md). `Retry job` uses `accent.default` / `--color-primary` (and `--color-on-primary` for the label).

A `Banner` above the metadata uses `status.danger.*`: “Failed after 5 of 5 attempts” / “Retry runs it again now (manual retry). Cancel marks it cancelled. Both show on the event timeline.” / “View event →” (`accent.default`).

### Button states

**Enabled.** Drawn for a failed job on the timeline (secondary Retry, text Cancel) and on job detail (danger Cancel, primary Retry).

**Disabled, with a reason.** Not in any export. Do not invent the disabled copy or the way the reason is shown.

**Pending.** Not in any export. Do not invent a spinner or in-progress label on the buttons.

**Failed toast.** No retry or cancel failed toast is exported. The PK-42 board [`../pk-42/replay-confirm-and-failed-toast.png`](../pk-42/replay-confirm-and-failed-toast.png) shows the existing `Toast` error pattern — `brand.ink` background, `text.inverse` copy, Dismiss — but the copy there is for Replay, not for these actions. Reuse the toast component when a retry or cancel fails; there is no retry/cancel toast copy or board.

**Succeeded.** No success toast, and no timeline entry for a manual retry or a cancel, is exported. The ticket says the action result appears on the event timeline; the job-detail banner repeats that. Do not invent the result entry or a success toast.

### Cancel confirm (destructive)

A confirm for Cancel is supported: it is drawn on `job-detail.png` (`ConfirmDialog` on `overlay.scrim`), over a failed job. Copy in the export:

- Title: “Cancel job_01J9ZM2K7F?”
- Body: “The job will be marked cancelled and won't run again. Its attempts stay in the history and on the event timeline.”
- Note on `bg.subtle`: “You can still replay the source event to create fresh jobs.”
- Actions: Keep job (`Button` secondary), Cancel job (`Button` danger)

There is no confirm for Retry in any export. There is no separate confirm board for a running or scheduled job.

The annotation on this board reads: “Retry is manual retry of a failed job; whether it resets the attempt count is provisional. Cancel is allowed for failed, scheduled and running jobs (confirm for running). Confirm dialog (shown on Cancel).” The allowed states in that sentence match the ticket. “Confirm for running” is what the board says, even though the dialog is shown on a failed job. Whether Retry resets the attempt count is marked provisional on the board — do not treat it as decided.

## Coverage versus gaps

Covered:

- Retry and Cancel placement, enabled, under a failed job on the event timeline (indigo, plus Rosé Pine light and dark for that same layout)
- Retry and Cancel placement, enabled, in the job-detail page header (indigo only)
- Cancel confirm (destructive) on job detail, with the copy above
- Failed-job banner copy that the result of either action shows on the event timeline
- Jobs list context, including the “no bulk actions” note and the absence of row actions
- Allowed states, limited to what PK-41 says
- `Button` danger mapped to existing `--color-danger*` / `--color-on-danger` variables (no new tokens)

Missing — do not invent these; they still need designing or exporting in Penpot:

- Row-level Retry and Cancel on the jobs list (enabled, disabled, pending, or otherwise)
- Cancel (or Retry) on a running or scheduled job, on the timeline or on job detail
- Disabled actions with a reason
- Pending / in-progress button state
- A failed toast for retry or cancel (only the Replay failed toast exists, as a component pattern)
- A succeeded state: toast, and the timeline entry for the action result
- Rosé Pine light and dark for job detail (including the confirm dialog) and for the jobs list
- Mobile layouts
- Job detail loading, not found or purged, and a generic API/error state
- Confirm specifically on a running job, as a separate board, if it should differ from the failed-job dialog already exported
- States S02, S03, S05, S07 and S09 were built in Penpot but never exported (export API timeouts). Their contents are not in this pack, so they are not used as references here.

Out of scope for PK-41: dead letter queue (Next), bulk actions, wiring Replay (PK-36 / PK-38), live updates as a feature (PK-44).
