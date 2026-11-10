# PK-40 — Events, jobs and queues list screens

Design exports for [PK-40](https://pulse-engine.atlassian.net/browse/PK-40) (epic [PK-8](https://pulse-engine.atlassian.net/browse/PK-8)). Build these lists on the PK-68 shell, components and theme already in `ui/web`.

Penpot file: Postkeep (`52a5041f-08a1-80f1-8008-c2f4b351af4b`). The Penpot connector was not connected when this pack was assembled, so nothing new was exported from the live file.

## Theme and tokens

Use colour tokens, never raw hex. The source of truth in the repo is `ui/web/src/colors.css` (PK-68 / PR 22), with both themes:

- Light = Rosé Pine Dawn (`text.primary` is the Dawn text token)
- Dark = Rosé Pine

Do not add a second `docs/design/tokens.css`. Semantic token names used in Penpot and in the notes below (`bg.page`, `text.primary`, `status.danger.fg`, …) map onto the `--color-*` variables in that CSS file.

**Important:** the events, jobs, queues, empty, loading, reconnecting, live-off and 404 PNGs in this folder are desktop exports of the original indigo theme (1024×640). They predate the Rosé Pine retokening. Treat them as layout, components, copy and states — not as a colour source. The Overview light and dark PNGs are the Rosé Pine 2× exports and are the colour reference for the shell and polish items below.

No mobile exports exist.

## Screens in this folder

| File | Screen / state | Theme | What it covers |
|---|---|---|---|
| `events-list.png` | Events list, populated | Indigo, desktop | Columns, filters, “N new events” pill, outcome badges, replay tag, pagination, sidebar counts, Live indicator |
| `events-empty.png` | Events empty | Indigo, desktop | “No events yet”, sample `curl` to `/in/{name}`, Copy command, endpoint list |
| `events-loading.png` | Events loading | Indigo, desktop | Filter and table row skeletons |
| `events-reconnecting.png` | Events, live reconnecting | Indigo, desktop | Reconnecting indicator, warning banner, Refresh now, stale list. Also feeds PK-44 |
| `events-live-updates-off.png` | Events, live updates cut | Indigo, desktop | Offline indicator, header Refresh, info banner. Cut-order #1 / PK-44 |
| `jobs-list.png` | Jobs list, populated | Indigo, desktop | State tabs with counts, queue/kind filters, state badges, replay tag, pagination. No retry/cancel (see below) |
| `queues.png` | Queues list + pause confirm | Indigo, desktop | Depth, Active/Paused, Pause/Resume, paused banner, confirm dialog |
| `overview-light.png` | Overview (polish) | Rosé Pine Dawn, desktop 2× | Sidebar counts, stat cards with thousands separators, sub-lines and “View →” links |
| `overview-dark.png` | Overview (polish) | Rosé Pine, desktop 2× | Same layout as light |
| `not-found.png` | Page not found (polish) | Indigo, desktop | “Requested /path” chip, Go to Overview, View events |

## Components and tokens

Shared chrome on every screen: `Sidebar`, `NavItem` / `NavItem` active, `BrandMark`, `BrandWordmark`, `PageHeader`, `LiveIndicator`.

Shared tokens: `bg.page`, `bg.surface`, `bg.subtle`, `bg.tableHeader`, `bg.rowHover`, `border.default`, `border.strong`, `text.primary`, `text.secondary`, `text.muted`, `accent.default`, `accent.subtle`, `accent.border`, `brand.amber`, `sidebar.bg`, `sidebar.item.active`, `sidebar.text`, `sidebar.text.active` (Penpot: `sidebar.textActive`), `sidebar.muted`, `sidebar.border`, `skeleton`.

### Events list

Components: `FilterSelect`, `FilterChip` / `FilterChip` active, `Tag/Provisional`, `NewEventsPill`, `Table` / `TableHeader` / `TableRow`, `StatusBadge` (event outcomes), `Tag/Replay`, `Button` (pagination), `EmptyState`, `Skeleton` / `SkeletonRow`, `Banner` (reconnect / live-off), `LiveIndicator` (Live, Reconnecting, Offline).

Event outcome badges:

- Jobs pending → `status.info.*`
- All succeeded → `status.success.*`
- Some failed → `status.danger.*`
- No rule matched → `status.neutral.*`
- Replayed → `status.replay.*` (`Tag/Replay`)

Filters shown: Input, Received (time range), removable “Has failed jobs” chip. No free-text search in MVP. Pagination is Previous / Next with “Showing *n–m* of *total*”. New rows should not jump the table; use the “N new events” pill.

### Jobs list

Components: `FilterTab` / `FilterTab` active, `FilterSelect` (Queue, Kind), `Tag/Provisional`, `Table`, `StatusBadge` (job states), `Tag/Replay`, `Button` (pagination). Last-error copy uses `status.danger.fg`. Failed tab label uses `status.danger.fg` so failed jobs stay prominent.

Job state badges (labels are still marked provisional in the mock):

- Scheduled, Cancelled → `status.neutral.*`
- Available, Running → `status.info.*`
- Retrying → `status.warn.*`
- Completed → `status.success.*`
- Failed → `status.danger.*`

### Queues

Components: `Banner` (paused queue), `Table`, `StatusBadge` (Active → `status.success.*`, Paused → `status.paused.*`, dashed rose border), `Button` secondary Pause and primary Resume, `ConfirmDialog`. Failed counts use `status.danger.fg`.

Pause stops new claims; jobs already running finish. Pause/Resume is cut-order #2 — the action column must be removable without breaking the table layout. Confirm before pause.

### Overview and 404 polish (in PK-40’s Done when)

Overview: `StatCard`, `StatusBadge`, `Banner` (unsigned endpoint warning → `status.warn.*`), `Table`, text links in `accent.default`. Counts use thousands separators (for example “1,284”). Sidebar nav shows live counts on the right (for example Events 842).

404: “Requested /path” chip on `bg.subtle` / `border.default`, `Button` primary and secondary.

## Retry and cancel on the jobs list (PK-41)

Do not implement retry or cancel in PK-40. This jobs-list export has no row-level actions; the note on the screen is “No bulk actions in MVP — retry or cancel one job at a time.”

PK-41 designs those actions. They will live on this jobs list (failed → Retry; failed, scheduled or running → Cancel) and on the PK-42 event timeline. Leave room at the trailing edge of the job row so an action slot can land later, but ship the list without those buttons.

## Coverage versus gaps

Covered (indigo desktop, unless noted):

- Events, jobs and queues populated lists
- Events empty and loading
- Events filters and pagination; jobs state tabs, extra filters and pagination
- Status badges as listed above
- Queues depth, paused state, Pause/Resume and the pause confirm dialog
- Live / Reconnecting / Offline chrome on the events list (full live-update behaviour is PK-44)
- Overview polish in Rosé Pine light and dark
- 404 “Requested /path” chip (indigo only)

Missing — do not invent these; they still need designing or exporting in Penpot:

- Rosé Pine light and dark for the events, jobs and queues lists, and for events empty / loading / reconnecting / live-off. A dark Events list (board 02) was copied onto “Screens · Dark” in Penpot but never exported. Dark Jobs (07) and Queues (06) were not on that page when the last Penpot notes were written, so they may still need designing.
- Rosé Pine 404
- Mobile layouts for any of these screens
- Events: filtered-empty, and a generic API/error state (the only error export is live reconnecting, not “API unreachable”)
- Jobs: empty overall, empty per state (for example “No failed jobs”), loading, error, live disconnected
- Queues: empty, loading, error, action pending / action failed (as standalone states)
- States S02, S03, S05, S07 and S09 were built in Penpot but never exported (export API timeouts). Their contents are not in this pack, so they are not used as references here.

Basic auth has been split out to PK-71 and has no login screen in MVP.
