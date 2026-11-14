# PK-41 — Retry on the event timeline

Design pack for [PK-41](https://pulse-engine.atlassian.net/browse/PK-41) (epic [PK-8](https://pulse-engine.atlassian.net/browse/PK-8)). This supersedes the earlier indigo job-detail export in this folder. **Retry only**, shown under a failed job on the PK-42 event-detail timeline. There is no Cancel control, no jobs-list action, and no job-detail page in this ticket.

Build on the PK-68 shell, the `Button` component already in `ui/web`, and the shipped PK-42 timeline (`EventDetailPage`). The action calls `POST /api/jobs/{id}/retry` from PK-89 ([PR 51](https://gitea.wellhoner.com/stefan.wellhoner/postkeep/pulls/51), [ADR 0002](../../adr/0002-manual-retry-attempt-budget.md)).

Penpot was not connected, so these boards were rendered from `mocks.html` (CSS variables from `ui/web/src/colors.css`) and captured at 2× with headless Chromium. Use the PNGs as the visual reference; use this README for copy, tokens, spacing, and behaviour.

## Theme and tokens

Use colour tokens, never raw hex. The source of truth in the repo is `ui/web/src/colors.css` (PK-68 / PR 22), with both themes:

- Light = Rosé Pine Dawn (`text.primary` is the Dawn text token)
- Dark = Rosé Pine

Do not add a second `docs/design/tokens.css`. Semantic names below (`bg.page`, `text.primary`, `status.danger.fg`, …) map onto `--color-*` variables in that CSS file. See [`docs/design/token-map.md`](../token-map.md).

The timeline must match the shipped PK-42 treatment exactly: a continuous spine in `border.default` / `--color-border`, and 8px dots with a 3px `bg.surface` / `--color-surface` ring (`box-shadow: 0 0 0 3px var(--color-surface)`).

## Screens in this folder

Mock job `12` and the timestamps are display stand-ins. The timeline API uses numeric ids.

| File | State | Theme |
|---|---|---|
| `retry-states-light.png` | All states on one board | Rosé Pine Dawn, 2× |
| `retry-states-dark.png` | All states on one board | Rosé Pine, 2× |
| `retry-default-light.png` / `retry-default-dark.png` | Default Retry button | Dawn / Rosé Pine |
| `retry-confirm-light.png` / `retry-confirm-dark.png` | Inline confirm | Dawn / Rosé Pine |
| `retry-pending-light.png` / `retry-pending-dark.png` | Pending, disabled, `aria-busy` | Dawn / Rosé Pine |
| `retry-success-light.png` / `retry-success-dark.png` | New queued entry, button hidden | Dawn / Rosé Pine |
| `retry-error-409-light.png` / `retry-error-409-dark.png` | 409, muted warning plus refresh hint | Dawn / Rosé Pine |
| `retry-error-404-light.png` / `retry-error-404-dark.png` | 404, inline error | Dawn / Rosé Pine |
| `retry-focus-light.png` / `retry-focus-dark.png` | `:focus-visible` on Retry | Dawn / Rosé Pine |

`mocks.html` is the source for those boards. It is not a product surface.

The older `job-detail.png` (indigo, Cancel confirm, job-detail page) has been removed; that page is out of scope.

## Placement

Show Retry only on the **final state row of a job whose current state is failed** (“Failed · 3 of 3 attempts” in the fixture). Put it in the existing `event-detail__item-actions` slot, directly under that row’s title and detail. Do not show it on arrival, match, job-created, or attempt rows, and do not show it on succeeded, pending, running, or cancelled jobs.

After a successful retry the job is `pending`, so Retry **hides** — including on the historical Failed row. The Failed row itself stays in the timeline as history; a new queued entry is appended (see Success).

The PK-42 boards and the current page still draw a disabled “Retry job” and “Cancel job” pair as unwired slots. This pack replaces that pair: the label is **Retry**, Cancel is removed, and the control is wired in this ticket.

## Copy strings

| State | Copy | Notes |
|---|---|---|
| Default button | `Retry` | Shortened from the PK-42 slot label “Retry job” so it fits the row and matches confirm / pending. |
| Confirm prompt | `Retry this job?` | Inline, in the same actions row. |
| Confirm action | `Retry` | Affirms the prompt. |
| Confirm dismiss | `Keep` | Returns to the default button. |
| Pending button | `Retrying…` | Ellipsis character, same as “running…” on the timeline. |
| Success entry title | `Queued · manual retry` | New row after the historical Failed row. Same job, not a new job. |
| Success entry detail | `Next attempt 4 of 6 · same target` | Fixture only. 3 of 3 exhausted, then a manual retry, grants the enqueue-time budget of 3 (ADR 0002): `max_attempts` becomes 6, next claim is attempt 4. Substitute the real numbers. |
| 409 warning | `This job can’t be retried. It may already have been retried, or it is no longer failed.` | Friendlier than the API body `job cannot be retried`. Do not show the status code in the UI. |
| 409 hint | `Refresh the timeline to see its current state.` | Second line of the same muted block. |
| 409 action | `Refresh` | Ghost button. Refetch the timeline; Retry returns only if the job is still failed. |
| 404 error | `Job not found. It may have been purged.` | Friendlier than the API body `job not found`. Do not show the status code in the UI. |

## States

### 1. Default

`Button` **secondary**, **small**, label `Retry`. Secondary (not ghost, not primary): a quiet bordered control that still reads as an action on a failed row. Ghost is reserved for Keep and Refresh. Primary is reserved for the confirm action.

### 2. Confirm (inline, not a modal)

Clicking Retry replaces the button with an inline prompt in the same row: `Retry this job?`, then `Retry` (`Button` primary, small) and `Keep` (`Button` ghost, small).

**Rationale for inline over a modal.** Manual retry is a non-destructive write: the same job is re-queued, attempt history is kept, and nothing is deleted. The operator needs to see *which* failed job they are retrying, so the confirm should stay in that row. A modal would cover the timeline and is already the pattern for heavier actions (Replay re-runs current routing rules; Cancel stops a pending or running job — and Cancel is out of scope here). An inline confirm is also fewer steps and has no scrim.

Keep (or Escape) restores the default button and does not call the API.

### 3. Pending

The confirm Retry is replaced by a single **disabled** secondary small button with a 12px spinner and the label `Retrying…`. Set `aria-busy="true"` on the button and on the actions container. Announce `Retrying…` with a polite live region.

The product `Button:disabled` style uses `opacity: 0.5`, which is correct for an unavailable action but too faint for an in-progress one. **Override opacity to 1** in this state, use `text.muted` / `--color-text-muted` for the label, and set `cursor: wait`. The control stays disabled so it cannot be activated again.

The spinner uses `--color-secondary` (track at 25% mix, head at 100%). In the product, animate it; honour `prefers-reduced-motion: reduce` (static). The exports freeze the spinner at a 45° turn so the frame is stable.

### 4. Success

On a 2xx response, refetch (or prepend to) the timeline:

- The historical `Failed · 3 of 3 attempts` row remains, **without** Retry.
- A new entry is appended: title `Queued · manual retry`, detail as above, timestamp of the retry, dot `status.info` / `--color-info` (same pending/running treatment as PK-42).

Retry stays hidden while the job is not failed. Do not invent a success toast; the new timeline entry *is* the result.

This is the same job moved to `pending`, not a newly created job and not a Replay group.

### 5. Error 409

The API returns 409 when the job is no longer failed or has already been retried (`{"error":"job cannot be retried"}`). Hide Retry. Show the muted warning and refresh hint under the failed row, with a `Refresh` ghost button. After a refresh, show Retry again only if the job is still failed; otherwise the timeline should already show the queued or later state.

Use `role="alert"` on the warning block. Do not use a toast or a `Banner` for this row-level conflict.

### 6. Error 404

The API returns 404 when the job id is unknown (`{"error":"job not found"}`). Hide Retry. Show the inline error in `status.danger.fg` / `--color-danger`, with `role="alert"`. No extra action in this pack; the rest of the timeline can stay as last rendered.

## Tokens per element

| Element | Tokens | CSS variables |
|---|---|---|
| Timeline panel | `bg.surface`, `border.default`, `text.primary` | `--color-surface`, `--color-border`, `--color-text` |
| Page behind the panel | `bg.page` | `--color-canvas` |
| Spine | `border.default` | `--color-border` |
| Dot ring | `bg.surface` | `--color-surface` |
| Neutral / job-created dot | `status.neutral.fg` | `--color-text-muted` |
| Failed attempt / failed job dot | `status.danger.fg` | `--color-danger` |
| Queued (manual retry) dot | `status.info.fg` | `--color-info` |
| Row title | `text.primary`, 16px, weight 600 | `--color-text` |
| Row detail, run label, timestamps | `text.muted`, 13px detail / 11px uppercase run / 12px mono time | `--color-text-muted`, `--font-mono` |
| Default Retry, pending chrome | `Button` secondary: `--color-surface`, `--color-secondary`, `--color-secondary-border`; hover `--color-surface-hover` | as Button secondary |
| Confirm `Retry` | `Button` primary: `--color-primary`, `--color-on-primary`; focus `--color-primary` | as Button primary |
| Keep, Refresh | `Button` ghost: `--color-primary`; hover `--color-surface-hover` | as Button ghost |
| Confirm prompt | `text.primary`, 13px, weight 600 | `--color-text` |
| Pending label | `text.muted` (full opacity, not the default disabled fade) | `--color-text-muted` |
| Pending spinner | `--color-secondary` | `--color-secondary` |
| 409 warning and hint | `text.muted`, 13px | `--color-text-muted` |
| 404 error | `status.danger.fg`, 13px | `--color-danger` |
| `:focus-visible` on secondary Retry | 2px outline, offset 2px, `--color-secondary-border` | Button secondary focus |
| `:focus-visible` on primary / ghost | 2px outline, offset 2px, `--color-primary` | Button primary / ghost focus |

No new colour variables are required.

## Spacing and type

Reuse the shipped timeline and `Button` small styles; do not invent a third size.

- Panel: 16px 20px padding, 12px radius, 1px `border.default`.
- Timeline row: 10px 0 padding; grid `1.25rem minmax(0, 1fr) auto`; column gap 12px.
- Dot: 8px, `margin-top: 6px`, ring 3px `--color-surface`.
- Actions row: `display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-top: 8px`.
- 409 block: column stack, 8px gap, warning then Refresh. The hint is a second line in the same muted paragraph (`display: block; margin-top: 2px`).
- 404 / 409 text: 13px, line-height 1.4, `margin-top: 8px` when it follows the detail (404).
- `Button` small: 5px 10px padding, 14px, weight 600, 5px radius, min-height 24px.
- Typeface: Inter, 16px body, matching `ui/web`.

## Accessibility and keyboard order

Focus rings are the existing `Button:focus-visible` treatment (2px solid, 2px offset). See `retry-focus-*.png` for default Retry. Confirm `Retry`, Keep, and Refresh use the same ring in their variant colour; do not invent a different focus style.

| State | Tab order | Other keys and a11y |
|---|---|---|
| Default | 1. `Retry` | Activating it opens confirm. |
| Confirm | 1. `Retry` (confirm) 2. `Keep` | Focus moves to confirm `Retry` when the prompt opens (the operator just chose Retry, and the action is not destructive). Escape activates Keep. The group has `role="group"` and is labelled by the prompt. |
| Pending | No activatable control | `disabled`, `aria-busy="true"`, polite live announcement of `Retrying…`. Focus may remain on the disabled button. |
| Success | Retry is gone | The new queued entry is the result. Optionally move the new row into view. A polite announcement is enough; no toast. |
| 409 | 1. `Refresh` | `role="alert"` on the warning block. |
| 404 | None added | `role="alert"` on the error text. |

## Out of scope

- Cancel in the UI (Paige: follow-up; cancel applies to pending and running jobs only, and a failed job cannot be cancelled).
- Jobs-list row actions.
- A job-detail page.
- Bulk actions and the dead letter queue.
- Wiring Replay (PK-36 / PK-38).
- Mobile layouts, loading, and a generic unreachable-API state for this page (those belong to PK-42 / PK-44 where they already exist).
- A success or error toast for retry (errors are inline; success is a timeline entry).
- Hover boards (use the existing `Button` hover tokens).
- Showing HTTP status codes in the UI copy.

## Assumptions

- The default label is `Retry`, not “Retry job”.
- Success appends a queued entry on the **same** job and hides the button; it does not create a new job or a Replay group. The Failed row is kept as history.
- The success detail in the fixture follows ADR 0002 for an enqueue-time budget of 3 exhausted at attempt 3. Implementation should use the job’s real `attempt` and `max_attempts` after the retry.
- 409 and 404 use the designed sentences above rather than raw API error strings. Status codes stay in this README, not on the screen.
- Confirm focus lands on `Retry`, not on `Keep`, because the operator already initiated the action and retry is not destructive.
- The pending button is disabled but visually full-opacity, so “Retrying…” stays readable.
