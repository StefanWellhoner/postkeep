# Postkeep UI foundation (PK-68)

React/TypeScript app shell and presentational components, ported from Stefan Wellhoner's PR #1 (`382c607`). Overview and server settings are explicit mock previews: no API wiring or live connection is implemented. Theme preference is browser-local, defaults to System, and follows OS changes.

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

Commit `dist` after a passing full build. A second build must leave it unchanged; the UI workflow checks that `ui/web/dist` matches a clean `pnpm install --frozen-lockfile && pnpm run build`. `make check` at the repository root covers Go. `postkeepd` embeds `dist` with `go:embed` and serves it (PK-43).

## Manual checks

- Overview, Settings and NotFound in Dawn and Rosé Pine.
- Native sidebar navigation/list/link semantics, `aria-current`, and amber active indicator.
- Theme radio-group Arrow/Home/End keys, persistent selection, System default.
- Locked 7-day retention with linked helper text; provisional badges distinguish mock counts.
- Stat values wrap rather than ellipsize at narrower widths.

Palette fidelity is not an AA contrast sign-off. Dana's review is required before design approval; do not silently replace palette roles with generic colors.

Later scope: API wiring, events/jobs/queues pages, nav counts, 404 path chip, real stat sub-lines and view actions, paused/replay variants. No runtime or toolchain Go changes are included.
