# Penpot token map

Maps every Penpot colour token used in the [PK-40 list-screen notes](pk-40/README.md), the [PK-42 event-detail notes](pk-42/README.md), the [PK-41 retry notes](pk-41/README.md) and the [PK-44 live-updates notes](pk-44/README.md) onto a `--color-*` variable in [`ui/web/src/colors.css`](../../ui/web/src/colors.css) (PK-68 / PR 22). Use these variables. Never invent hex, and do not add a second `docs/design/tokens.css`.

Light = Rosé Pine Dawn. Dark = Rosé Pine (main). In the README, `status.*.*` means `.fg`, `.bg` and `.border`. `sidebar.text.active` is `sidebar.textActive` in Penpot.

Dawn `text.primary` is `#575279` on purpose: that is the official Dawn text token in `colors.css` and in the rose-pine npm package. The current Rosé Pine website shows `#464261` for the same role; do not switch to that value.

`colors.css` is the source of truth for tokens that already have a variable, even when a mix percentage in a component is slightly different from the design map. Proposed values in [New variables needed](#new-variables-needed) come from the official palette only (Dawn / Rosé Pine role names and hex). Unknowns would be marked TBD; there are none in this list.

The nine variables below were added to `colors.css` in PK-40. StatusBadge uses `--color-paused-*` and `--color-replay-*`; the Table header uses `--color-surface-hover` (`bg.tableHeader`); SideNav uses `--color-sidebar-border`.

## Existing variables

| Penpot token | CSS variable | Notes |
|---|---|---|
| `bg.page` | `--color-canvas` | Dawn / main base. |
| `bg.surface` | `--color-surface` | Dawn / main surface. |
| `bg.subtle` | `--color-surface-muted` | Dawn / main overlay. |
| `bg.tableHeader` | `--color-surface-hover` | No dedicated table-header variable. Values are hlLow, the same as `bg.rowHover`. The Table component currently paints the header with `--color-surface-muted` (`bg.subtle`); use `--color-surface-hover` for this token. |
| `bg.rowHover` | `--color-surface-hover` | Dawn / main hlLow. |
| `bg.code` | `--color-canvas` | Same values as `bg.page` (Dawn / main base). Used for the event-detail body well. |
| `border.default` | `--color-border` | Dawn / main hlMed. |
| `text.primary` | `--color-text` | Dawn text `#575279` / main text `#E0DEF4`. Dawn `#575279` matches `colors.css` and the rose-pine npm package; the current Rosé Pine site shows `#464261` — keep `#575279`. |
| `text.secondary` | `--color-text-muted` | No dedicated secondary variable. Same value as `text.muted` (subtle). |
| `text.muted` | `--color-text-muted` | Dawn / main subtle. |
| `text.inverse` | `--color-on-inverse` | Dawn surface `#FFFAF3` / main base `#191724`. Toast and inverted-on-solid copy. |
| `accent.default` | `--color-primary` | Dawn pine / main foam. Same hue as `--color-success`. |
| `brand.ink` | `--color-inverse` | Inverse surface used for toast backgrounds. Light is `#464261` in `colors.css` rather than Dawn text `#575279`; still use the CSS variable, do not invent a replacement hex. Dark is main text `#E0DEF4`. |
| `brand.amber` | `--color-brand-amber` | Dawn / main gold. |
| `sidebar.bg` | `--color-sidebar` | Dawn overlay / main surface. |
| `sidebar.item.active` | `--color-surface-active` | No dedicated sidebar-item variable. SideNav already uses this for the active item. |
| `sidebar.text` | `--color-text` | Same values as `text.primary`. |
| `sidebar.text.active` (`sidebar.textActive`) | `--color-text` | Same values as `sidebar.text`. |
| `sidebar.muted` | `--color-text-muted` | Same values as `text.muted`. SideNav already uses this for muted sidebar copy. |
| `skeleton` | `--color-border` | No dedicated skeleton-base variable. Values are hlMed, the same as `border.default`. The Skeleton component already uses `--color-border`. |
| `overlay.scrim` | `--color-scrim` | Confirm-dialog dimmer. Dark matches the design map (main base `#191724` @ 65%). In light, `colors.css` uses `#464261` @ 40% rather than Dawn text `#575279` @ 40%; still use the CSS variable, do not invent a replacement hex. |
| `status.info.fg` | `--color-info` | Dawn / main iris. |
| `status.info.bg` | `--color-info` | No dedicated bg variable. Use StatusBadge `info`: `color-mix(in srgb, var(--color-info) 14%, var(--color-surface))`. |
| `status.info.border` | `--color-info` | No dedicated border variable. Use StatusBadge `info`: `color-mix(in srgb, var(--color-info) 32%, var(--color-surface))`. |
| `status.success.fg` | `--color-success` | Dawn pine / main foam. Same value as `--color-primary`. |
| `status.success.bg` | `--color-success` | No dedicated bg variable. Use StatusBadge `success`: `color-mix(in srgb, var(--color-success) 14%, var(--color-surface))`. |
| `status.success.border` | `--color-success` | No dedicated border variable. Use StatusBadge `success`: `color-mix(in srgb, var(--color-success) 32%, var(--color-surface))`. |
| `status.danger.fg` | `--color-danger` | Dawn / main love. |
| `status.danger.bg` | `--color-danger` | No dedicated bg variable. Use StatusBadge `danger`: `color-mix(in srgb, var(--color-danger) 14%, var(--color-surface))`. |
| `status.danger.border` | `--color-danger` | No dedicated border variable. Use StatusBadge `danger`: `color-mix(in srgb, var(--color-danger) 32%, var(--color-surface))`. |
| `status.neutral.fg` | `--color-text-muted` | StatusBadge `neutral` uses this. |
| `status.neutral.bg` | `--color-surface-muted` | StatusBadge `neutral` uses this. |
| `status.neutral.border` | `--color-border` | StatusBadge `neutral` uses this. |
| `status.warn.fg` | `--color-warning-text` | StatusBadge `warning` uses this. In dark this is gold, matching the design map. In light, `colors.css` uses `#464261` rather than Dawn text `#575279`; still use the CSS variable, do not invent a replacement hex. |
| `status.warn.bg` | `--color-warning-bg` | StatusBadge `warning` uses this. |
| `status.warn.border` | `--color-warning-border` | StatusBadge `warning` uses this. |
| `status.paused.bg` | `--color-surface` | Same as StatusBadge `outline` background. Foreground and border have no existing variable; see below. |

## Button danger

The existing `Button` danger variant in `ui/web` maps as below. These are not new Penpot tokens and need no new CSS variables. Cancel is out of scope for PK-41 (a later follow-up); do not use this variant on the PK-41 Retry control.

| Use | CSS variable | Notes |
|---|---|---|
| Solid Cancel / destructive background | `--color-danger` | Dawn / main love. Same value as `status.danger.fg`. |
| Solid Cancel label | `--color-on-danger` | Dawn canvas / main base. Already used by Button `danger`. |
| Solid Cancel hover | `--color-danger-hover` | Already in `colors.css`. |
| Solid Cancel active | `--color-danger-active` | Already in `colors.css`. |

If a later Cancel UI uses a solid danger button, use this mapping. PK-41 Retry uses `Button` secondary, primary (confirm), and ghost only; see the [PK-41 notes](pk-41/README.md).

## New variables needed

These Penpot tokens have no dedicated variable in `colors.css`, and no existing variable matches both themes. Do not invent hex. Proposed names follow the `--color-*` pattern already in the file. Light and dark values are the official Dawn / Rosé Pine roles from the design map.

Where a close reuse exists (replay vs success/accent), that is noted so a named variable can wait if you prefer to ship with the existing colour.

| Penpot token | Proposed CSS variable | Light (Dawn) | Dark (Rosé Pine) | Notes |
|---|---|---|---|---|
| `border.strong` | `--color-border-strong` | hlHigh `#CECACD` | hlHigh `#524F67` | Stronger than `--color-border` (hlMed). `--color-border-accent` is not this token (light is iris, not hlHigh). |
| `accent.subtle` | `--color-accent-subtle` | pine `#286983` @ 10% (`rgb(40 105 131 / 0.10)`) | foam `#9CCFD8` @ 12% (`rgb(156 207 216 / 0.12)`) | Not in `colors.css`. StatusBadge `accent` / `success` tints use a 14% mix of `--color-primary` / `--color-success` on `--color-surface`, which is close but not this token. |
| `accent.border` | `--color-accent-border` | pine `#286983` @ 35% (`rgb(40 105 131 / 0.35)`) | foam `#9CCFD8` @ 35% (`rgb(156 207 216 / 0.35)`) | Do not use `--color-border-accent`: that is iris `#907AA9` in light, and only matches this token in dark. |
| `sidebar.border` | `--color-sidebar-border` | hlMed `#DFDAD9` | hlLow `#21202E` | Light matches `--color-border`; dark does not (`--color-border` is hlMed `#403D52`). SideNav currently uses `--color-border`. |
| `status.replay.fg` | `--color-replay` | pine `#286983` | foam `#9CCFD8` | Same values as `--color-success` / `--color-primary`. StatusBadge has no replay colour. Reuse StatusBadge `success` or `accent` until a named variable exists; distinguish replay with the `Tag/Replay` label. |
| `status.replay.bg` | `--color-replay-bg` | pine `#286983` @ 10% (`rgb(40 105 131 / 0.10)`) | foam `#9CCFD8` @ 12% (`rgb(156 207 216 / 0.12)`) | Same values as proposed `--color-accent-subtle`. Same reuse note as `status.replay.fg`. |
| `status.replay.border` | `--color-replay-border` | pine `#286983` @ 35% (`rgb(40 105 131 / 0.35)`) | foam `#9CCFD8` @ 35% (`rgb(156 207 216 / 0.35)`) | Same values as proposed `--color-accent-border`. Same reuse note as `status.replay.fg`. |
| `status.paused.fg` | `--color-paused` | subtle `#797593` | rose `#EBBCBA` | StatusBadge has a pause icon but no paused colour. Light matches `--color-text-muted`; dark rose is not in `colors.css`, so this needs its own variable. |
| `status.paused.border` | `--color-paused-border` | rose `#D7827E` | rose `#EBBCBA` @ 70% (`rgb(235 188 186 / 0.70)`) | Queues use a dashed rose border. There is no rose variable in `colors.css`. Background is existing `--color-surface` (see above). |
