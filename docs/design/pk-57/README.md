# PK-57 · Dead letter queue: UI treatment

Ticket: [PK-57](https://pulse-engine.atlassian.net/browse/PK-57) (epic PK-10 Next, v0.2).
Penpot file **Postkeep**: page **Screens** (light, row at y=7000) and page **Screens · Dark** (dark, row at y=2000). Every board is named with the `DLQ /` prefix.

Scope: jobs that run out of retries go to the dead letter queue. You can inspect them there and re-queue one job or a selection.
Out of scope: automatic re-drive policies, DLQ retention/TTL, alerting, bulk replay by filter (PK-52).

## Screens

Each screen is exported at 1024 px wide: `light/` is Mode = Light (Dawn), `dark/` is Mode = Dark (Rosé Pine).

| # | Board | File | What it shows |
|---|---|---|---|
| 01 | `DLQ / 01 List` | `01-list.png` | Filters (Queue, Kind), the helper note, a table (checkbox · Job · Kind · Queue · Attempts · Last error · Died · row **Re-queue**), and pagination. |
| 02 | `DLQ / 02 List · selection` | `02-list-selection.png` | 3 rows checked (row tint `accent.subtle`), header checkbox indeterminate. The bulk bar replaces the filter row: "3 selected · Clear selection · Selection applies to this page only" plus **Re-queue 3 jobs** (Primary). |
| 03 | `DLQ / 03 Confirm re-queue` | `03-confirm.png` | Scrim plus the ConfirmDialog "Re-queue 3 jobs?". The note sums up the selection by kind and queue. Buttons: Cancel and **Re-queue 3 jobs**. |
| 04 | `DLQ / 04 Re-queued toast` | `04-requeued-toast.png` | The re-queued rows have left the list (142 → 139). Toast / Success "3 jobs re-queued". |
| 05 | `DLQ / 05 Job detail` | `05-job-detail.png` | Adapted from 08 Job detail: header **↻ Re-queue job**, Banner / Error "Dead after 5 of 5 attempts", metadata with a **Dead** pill and a Died time, the attempts table, Args, HTTP target. |
| 06 | `DLQ / 06 Empty` | `06-empty.png` | EmptyState "No dead jobs" with a **View jobs** button. |
| 07 | `DLQ / 07 Loading` | `07-loading.png` | Filters, the table header, and 8 SkeletonRows. |
| 08 | `DLQ / 08 First-load error` | `08-first-load-error.png` | Chip **Offline**. Banner / Warning "Couldn't load dead jobs" with the API detail and **Refresh now**. Placeholder rows below. |
| 09 | `DLQ / 09 Stale (cached data)` | `09-stale.png` | Chip **Stale · retrying**. Banner / Warning "Can't reach the API" / "Retrying every few seconds; lists may be stale." over the cached list. |

## Components used

Sidebar (detached in the DLQ boards to add **Dead letter** under PROCESSING; the main component is unchanged), PageHeader + LiveIndicator (Live / Offline / Reconnecting relabelled "Stale · retrying"), FilterSelect, TableHeader, TableRow / Default, SkeletonRow, EmptyState, Banner / Warning, Banner / Error, ConfirmDialog, Button (Primary / Secondary / Ghost), Toast / Success, StatusBadge / Job / Failed (relabelled **Dead**), StatusBadge / Attempt.
**New:** `Checkbox / Unchecked | Checked | Indeterminate` on the Components page. Its colours are bound to the tokens `bg.surface`, `border.strong`, `accent.default` and `text.inverse`.

## Tokens

Every fill and stroke inside the DLQ boards is bound to a token from the `Mode` theme (sets `Postkeep/Light (Dawn)` / `Postkeep/Dark (Rosé Pine)`). The final scan found 0 unbound fills or strokes; transparent and image fills are excluded. Shadows on the dialog and toast can't be bound to tokens.
**No new tokens.** The Dead pill reuses `status.danger.*`.

Tokens used: `bg.page`, `bg.surface`, `bg.code`, `bg.tableHeader`, `border.default`, `border.strong`, `text.primary`, `text.secondary`, `text.muted`, `text.inverse` (only on accent, danger and toast surfaces), `accent.default`, `accent.subtle` (selected row, bulk bar), `accent.border`, `brand.ink` (toast), `brand.amber`, `sidebar.bg`, `sidebar.item.active`, `sidebar.text`, `sidebar.border` (sidebar only), `status.danger.fg|bg|border`, `status.warn.fg|bg|border`, `status.neutral.bg`, `status.replay.bg`, `skeleton`, `overlay.scrim`.

The dark boards are copies of the light boards with the same token bindings. They render in Rosé Pine when the `Mode` theme is set to **Dark**; the file is left on Mode = Light. The older dark boards (01, 02, 03, 08, 10) use static `dark/*` library colours instead.

## Behaviour notes

- **Entry:** sidebar **Dead letter** sits under PROCESSING, after Queues. Its count shows the number of dead jobs and is hidden when there are none.
- **List:** sorted by Died, newest first. Died shows relative time; the exact time is on the detail screen. Last error is one line, truncated, in `status.danger.fg`.
- **Re-queue one job:** use the row **Re-queue** (Ghost) button or the detail header button. Both open the ConfirmDialog with N = 1 ("Re-queue job_…?").
- **Re-queue a selection:** checking any row swaps the filter row for the bulk bar. The header checkbox selects or clears the whole page. **Re-queue N jobs**, then the confirm step, then a success toast, and the rows leave the list.
- **Empty / loading:** the empty state appears only after a successful load with 0 jobs. Loading shows the header and skeleton rows.
- **Errors (same as PK-91/99/100):**
  - First-load failure, no data: warning banner "Couldn't load dead jobs" + API detail + **Refresh now**; chip **Offline**.
  - Cached data present: stale banner "Can't reach the API" / "Retrying every few seconds; lists may be stale."; chip **Stale · retrying**.
  - Banner placement: top of the content, under the header.
- **Re-queue failure (not drawn):** suggest Toast / Error with counts, e.g. "2 of 3 re-queued · 1 failed: <reason>", leaving the failed rows selected.

## Open questions (Eli / Parker)

1. **Attempts reset:** does re-queue reset attempts, so the next run is attempt 1 of N, and keep the attempt history on the job? Boards 03, 04 and 05 assume both.
2. **Failed vs DLQ:** how does the Jobs list "Failed" state relate to the DLQ? Do dead jobs leave Jobs, or show there as Failed too?
3. **Selection scope:** is selection limited to one page? "Select all 142" would overlap PK-52 (bulk replay by filter).
4. **Partial failure:** what should a partial re-queue failure show? A suggestion is in the behaviour notes; it isn't drawn.
5. **Discard:** can a dead job be discarded or cancelled from the DLQ? Only re-queue is designed.
6. **Banner detail:** the first-load banner uses a generic API message, because the DLQ API path and error shape aren't known yet.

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
