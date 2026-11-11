# Postkeep web UI

React/TypeScript SPA for Postkeep, built on the PK-68 app shell. Events, jobs
and queues pages (PK-40) load live data from the `postkeepd` JSON APIs with
TanStack Query and zod validation at the API boundary. Theme preference is
browser-local, defaults to System, and follows OS changes.

## Validate

Use Node 20.19+ (the CI workflow uses Node 20) and pnpm 10:

```sh
pnpm install --frozen-lockfile
pnpm lint
pnpm typecheck
pnpm test
pnpm format:check
pnpm build
pnpm preview
```

Commit `dist` after a passing full build. A second build must leave it unchanged;
the UI workflow checks that `ui/web/dist` matches a clean
`pnpm install --frozen-lockfile && pnpm run build`. `make check` at the
repository root covers Go. `postkeepd` embeds `dist` with `go:embed` and serves
it (PK-43).

## Local development

`pnpm dev` proxies `/api` and `/in` to `http://127.0.0.1:8080`. Run
`postkeepd` with Basic auth disabled, or sign in to the same origin once the
UI is served from the binary.

Lists poll every five seconds. New events on the first page of the Events list
do not jump the table; a "N new events" pill applies the latest page. SSE live
updates are PK-44.

## Manual checks

- Events, Jobs, Queues, Overview, Settings and NotFound in Dawn and Rosé Pine.
- Sidebar live counts, Overview stat cards with thousands separators, sub-lines
  and "View →" links, and the 404 "Requested /path" chip.
- Pause and resume on the Queues page, including the confirm dialog.
- Native sidebar navigation/list/link semantics, `aria-current`, and amber
  active indicator.
- Theme radio-group Arrow/Home/End keys, persistent selection, System default.
- Locked 7-day retention with linked helper text.

Palette fidelity is not an AA contrast sign-off. Dana's review is required
before design approval; do not silently replace palette roles with generic
colors.

Later scope: event detail (PK-42), retry and cancel (PK-41), SSE (PK-44).
Webhook endpoints, routing rules and HTTP targets pages are still placeholders.
Settings server values remain a mock preview.
