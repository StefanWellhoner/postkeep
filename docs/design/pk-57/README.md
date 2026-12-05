# PK-57 · Dead letter queue: UI treatment

Ticket: [PK-57](https://pulse-engine.atlassian.net/browse/PK-57) (epic PK-10 Next, v0.2).
Penpot file **Postkeep**: page **Screens** (light, row at y=7000) and page **Screens · Dark** (dark, row at y=2000). Every board is named with the `DLQ /` prefix.

Scope: jobs that run out of retries go to the dead letter queue. You can inspect them there and re-queue one job or a selection.
Out of scope: automatic re-drive policies, DLQ retention/TTL, alerting, bulk replay by filter (PK-52).

## Screens

Each screen is exported at 2x (2880 px wide): `light/` is Mode = Light (Dawn), `dark/` is Mode = Dark (Rosé Pine).

| # | Board | File | What it shows |
|---|---|---|---|
| 01 | `DLQ / 01 List` | `01-list.png` | Filters (Queue, Kind), the intro note ("Jobs that failed their final retry. They also show under Failed in Jobs. Re-queue runs them again."), a table (checkbox · Job · Kind · Queue · Attempts · **Reason** · Last error · Died · row **Re-queue**), and pagination. Reasons are mixed: Retries exhausted, Permanent and Lease expired. |
| 02 | `DLQ / 02 List · selection` | `02-list-selection.png` | 3 rows checked (row tint `accent.subtle`), header checkbox indeterminate. The bulk bar replaces the filter row: "3 selected · Clear selection · Selection applies to this page only" plus **Re-queue 3 jobs** (Primary). |
| 03 | `DLQ / 03 Confirm re-queue` | `03-confirm.png` | Scrim plus the ConfirmDialog "Re-queue 3 jobs?" Body: "They'll run again on their original queue with a fresh set of retries. Attempt history stays on each job." The note gives the next runs for the selection (attempt 6 of 10, 4 of 6 and 2 of 6). Buttons: Cancel and **Re-queue 3 jobs**. |
| 04 | `DLQ / 04 Re-queued toast` | `04-requeued-toast.png` | The re-queued rows have left the list (142 → 139). Toast / Success "3 jobs re-queued" / "Back on ci-bridge and mail with a fresh set of retries." |
| 05 | `DLQ / 05 Job detail` | `05-job-detail.png` | Adapted from 08 Job detail: header **↻ Re-queue job**, Banner / Error "Dead after 5 of 5 attempts", metadata with a **Dead** pill, a **Reason** pill and a Died time, the attempts table, Args, HTTP target. Note: "Re-queue adds 5 more attempts (next run is attempt 6 of 10). The attempts above stay in its history." |
| 06 | `DLQ / 06 Empty` | `06-empty.png` | EmptyState "No dead jobs" with a **View jobs** button. |
| 07 | `DLQ / 07 Loading` | `07-loading.png` | Filters, the table header (with Reason), and 8 SkeletonRows. |
| 08 | `DLQ / 08 First-load error` | `08-first-load-error.png` | Chip **Offline**. Banner / Warning "Couldn't load dead letters" with the raw `error` string as the detail (example: "list dead letters") and **Refresh now**. Placeholder rows below. |
| 09 | `DLQ / 09 Stale (cached data)` | `09-stale.png` | Chip **Stale · retrying**. Banner / Warning "Can't reach the API" / "Retrying every few seconds; lists may be stale." over the cached list. |
| 10 | `DLQ / 10 Partial re-queue` | `10-partial-requeue.png` | After a partial result (API returns 200 with `requeued` and `skipped`). Warning banner "2 re-queued, 1 skipped" listing the skipped job id and reason ("job_01JA3C6R0F skipped: no longer failed."). The skipped row stays in the list, still selected, with the bulk bar "1 selected · Re-queue 1 job". |

## Components used

Sidebar (detached in the DLQ boards to add **Dead letter** under PROCESSING; the main component is unchanged), PageHeader + LiveIndicator (Live / Offline / Reconnecting relabelled "Stale · retrying"), FilterSelect, TableHeader, TableRow / Default, SkeletonRow, EmptyState, Banner / Warning, Banner / Error, ConfirmDialog, Button (Primary / Secondary / Ghost), Toast / Success, StatusBadge / Job / Failed (relabelled **Dead** in detail and **Permanent** in the list), StatusBadge / Job / Cancelled (relabelled **Retries exhausted**), StatusBadge / Attempt / Lease expired.
**New:** `Checkbox / Unchecked | Checked | Indeterminate` on the Components page. Its colours are bound to the tokens `bg.surface`, `border.strong`, `accent.default` and `text.inverse`.

## Tokens

Every fill and stroke inside the DLQ boards is bound to a token from the `Mode` theme (sets `Postkeep/Light (Dawn)` / `Postkeep/Dark (Rosé Pine)`). The final scan found 0 unbound fills or strokes; transparent and image fills are excluded. Shadows on the dialog and toast can't be bound to tokens.
**No new tokens.** The Dead and Permanent pills reuse `status.danger.*`, Lease expired reuses `status.warn.*` and Retries exhausted reuses `status.neutral.*`.

Tokens used: `bg.page`, `bg.surface`, `bg.code`, `bg.tableHeader`, `border.default`, `border.strong`, `text.primary`, `text.secondary`, `text.muted`, `text.inverse` (only on accent, danger and toast surfaces), `accent.default`, `accent.subtle` (selected row, bulk bar), `accent.border`, `brand.ink` (toast), `brand.amber`, `sidebar.bg`, `sidebar.item.active`, `sidebar.text`, `sidebar.border` (sidebar only), `status.danger.fg|bg|border`, `status.warn.fg|bg|border`, `status.neutral.bg`, `status.replay.bg`, `skeleton`, `overlay.scrim`.

The dark boards are copies of the light boards with the same token bindings. They render in Rosé Pine when the `Mode` theme is set to **Dark**; the file is left on Mode = Light. The older dark boards (01, 02, 03, 08, 10) use static `dark/*` library colours instead.

## Behaviour notes

- **Entry:** sidebar **Dead letter** sits under PROCESSING, after Queues. Its count shows the number of dead jobs and is hidden when there are none.
- **List:** sorted by Died, newest first. Died shows relative time; the exact time is on the detail screen. Last error is one line, truncated, in `status.danger.fg`.
- **Re-queue one job:** use the row **Re-queue** (Ghost) button or the detail header button. Both open the ConfirmDialog with N = 1 ("Re-queue job_…?").
- **Re-queue a selection:** checking any row swaps the filter row for the bulk bar. The header checkbox selects or clears the whole page. **Re-queue N jobs**, then the confirm step, then a success toast, and the rows leave the list.
- **Empty / loading:** the empty state appears only after a successful load with 0 jobs. Loading shows the header and skeleton rows.
- **Errors (same as PK-91/99/100):**
  - First-load failure, no data: warning banner "Couldn't load dead letters" + the raw `error` string + **Refresh now**; chip **Offline**. A storage failure on `GET /api/dead-letters` is 500 with an operation name such as "list dead letters"; a bad query is 400 with "invalid limit" or "invalid before". There is never a 503. A network failure is the Offline / stale case, not a body.
  - Cached data present: stale banner "Can't reach the API" / "Retrying every few seconds; lists may be stale."; chip **Stale · retrying**.
  - Banner placement: top of the content, under the header.
- **Partial re-queue (board 10):** the API returns 200 with `requeued` and `skipped` lists; each skipped id carries a reason (`no_longer_failed` or `not_found`). The UI shows a warning-tone banner "N re-queued, M skipped" listing the skipped ids and reasons. Re-queued rows leave the list, and skipped rows stay, still selected. A success-only toast would hide the skips.
- **Re-queue request error:** a failed re-queue request (400 "invalid ids", 413, 415 or 405) shows Toast / Error "Couldn't re-queue jobs", with the raw `error` string as the detail. The selection stays. This is not drawn as a board.
- **Attempts (ADR-0002):** re-queue does **not** reset attempts. It keeps the attempt history and raises `max_attempts` to `attempt + original_max_attempts`. A job that died at 2 of 2 next runs as 3 of 4; one that died at 5 of 5 runs as 6 of 10; a Permanent job that died at 1 of 5 runs as 2 of 6. Attempt numbers never repeat, and the Attempts column is not reset to 1.
- **Failed vs DLQ:** the DLQ is the set of jobs in the failed state, so dead jobs still show under Failed on the Jobs list. `GET /api/dead-letters` and `GET /api/jobs?state=failed` return the same set.
- **Failure reason:** each DLQ item has `last_error` and a derived `failure_reason`: `exhausted`, `permanent` or `lease_expired`. A Permanent error on the last remaining attempt is reported as `exhausted`. It is shown as a **Reason** pill column before Last error in the list (neutral "Retries exhausted", danger "Permanent", warn "Lease expired") and as a **Reason** field in job detail.
- **Selection limits:** selection is one page only; select-all belongs to PK-52. The requeue endpoint caps a request at 1000 ids.

## Field list (list and detail)

| Field | Source | Notes |
|---|---|---|
| Job | job id | link to detail |
| Kind | job kind | mono |
| Queue | queue name | mono |
| Attempts | `attempt` / `max_attempts` | for example 5/5, or 1/5 for a Permanent job that died early |
| Reason | `failure_reason` | `exhausted` → "Retries exhausted", `permanent` → "Permanent", `lease_expired` → "Lease expired" |
| Last error | `last_error` | one line, truncated in the list |
| Died | time the job reached the failed state | relative in the list, exact on detail |

## Open questions: resolved (Eli, PR 86 comment 732)

1. **Attempts reset:** no. Re-queue gives a fresh budget on top and keeps the history (ADR-0002). Boards 03, 04 and 05 show this (for example next run 6 of 10).
2. **Failed vs DLQ:** dead jobs still show under Failed in Jobs; both views list the same jobs. The list intro note says so.
3. **Selection scope:** one page only; select-all is PK-52. No change.
4. **Partial failure:** the API returns 200 with `requeued` and `skipped`. Board 10 shows it.
5. **Discard or cancel:** out of scope for PK-57. Re-queue only.
6. **Banner detail:** resolved (Eli, PR 85). Error bodies are always JSON `{"error": "<short message>"}`, and there is never a 503. Board 08 uses the title "Couldn't load dead letters" and the raw `error` string as the detail (example: "list dead letters"), matching the Events banner. A re-queue request error is described above; no extra board.

## Follow-ups: main-component token mis-bindings (not changed here)

These main components are bound to tokens that match in Light but resolve wrongly in Dark. The DLQ boards override them on the instances only.

| Main component | Current binding | Should be |
|---|---|---|
| TableRow / Default | fill `text.inverse`; border `sidebar.border` | `bg.surface`; `border.default` |
| TableHeader | fill `bg.rowHover`; border `sidebar.border` | `bg.tableHeader`; `border.default` |
| SkeletonRow | fill `text.inverse`; bars and border `sidebar.border` | `bg.surface`; bars `skeleton`, border `border.default` |
| Button (Secondary) | fill `text.inverse`; label `sidebar.text` | `bg.surface`; `text.primary` |
| ConfirmDialog | fill `text.inverse`; stroke and divider `sidebar.border`; title and button labels `sidebar.text` | `bg.surface`; `border.default`; `text.primary` |
| EmptyState | fill `text.inverse`; stroke `sidebar.border`; title and code `sidebar.text` | `bg.surface`; `border.default`; `text.primary` |
| LiveIndicator / * | fill `text.inverse`; stroke `sidebar.border`; Reconnecting dot `sidebar.text` | `bg.surface`; `border.default`; `status.warn.fg` |
| Banner / Warning | dot, title and action `sidebar.text` | `status.warn.fg` (gold in Dark) |
| Toast / Success, Toast / Error | fill `sidebar.text` | `brand.ink` |
| NavItem / Active | fill `sidebar.border` | `sidebar.item.active` |
| Sidebar | fill `status.neutral.bg` | `sidebar.bg` |
| FilterSelect | value `sidebar.text` | `text.primary` |

Also: the Light set still has `text.primary` / `sidebar.text` / `brand.ink` = `#464261`, while `rose-pine-mapping.md` has Dawn text as `#575279`.
