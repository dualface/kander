# Web UI Design System (`kander web`)

`kander web` aligns its visual language with QuickTUI UIv2. All color, radius, spacing, elevation, typography, control size, and motion tokens live in a single stylesheet, `web/src/styles/tokens.css`, paired with bundled fonts in `web/src/styles/fonts.css` and inline linear SVG icons in `web/src/ui/Icon.tsx`.

## Design Rules

- **Single source of tokens**: `web/src/styles/tokens.css` is the only stylesheet allowed to declare raw colors (`#hex`, `rgb()`, `rgba()`, `hsl()`, `hsla()`). All other stylesheets consume CSS custom properties from `tokens.css`.
- **Single-source dark theme**: Theme-varying color and elevation tokens are declared once on `:root` using CSS `light-dark(<light>, <dark>)`. `html[data-theme="light"]`, `html[data-theme="dark"]`, and `html[data-theme="auto"]` switch only `color-scheme` (`light`, `dark`, `light dark`), so `data-theme="dark"` and `data-theme="auto"` under dark system preference resolve identically without duplicating dark values.
- **Typography**: Allowed font sizes are `11`, `12`, `13`, `15`, `17`, `24`, `28`, and `34` px, declared as custom properties (`--font-size-11` through `--font-size-34`) in `tokens.css` and referenced by every `font-size` declaration across all stylesheets, with `15px` body copy (`line-height: 1.55`). UI text uses `Inter` (`--font-sans`), monospaced content uses `JetBrains Mono` (`--font-mono`), and CJK characters fall back to system fonts.
- **Radii and elevation**: Floating controls, buttons, and filter chips use `--radius-pill` (`999px`); task cards, skeleton cards, and empty-column placeholders use `--radius-card` (`11px`, intentionally halved from QuickTUI UIv2's `22px` by user decision—do not revert to `22px` when syncing UIv2 tokens); grouped lists use `--radius-group` (`20px`); menus use `--radius-panel` (`16px`); modal sheets use `--radius-sheet` (`28px`); inputs and tiles use `--radius-tile` (`12px`); status badges use `--radius-badge` (`6px`). Elevation levels are E0 (flat, separated by surface contrast), E1 (`--elevation-1`), and E2 (`--elevation-2`).
- **Scrollbars**: `web/src/styles/scrollbar.css` (imported last in `web/src/main.tsx`) styles every scrollable region declared with `overflow`/`overflow-x`/`overflow-y` `auto` or `scroll` plus `textarea` (enforced by `styleRules.test.ts`), while `.board-chips` hides its scrollbar across all pointer types without disabling horizontal scroll or keyboard scroll-into-view. All other custom scrollbar rules are scoped to `@media (hover: hover) and (pointer: fine) and (forced-colors: none)` so touch devices and high-contrast/forced-colors environments keep native scrollbars. Inside that media query, WebKit/Chromium rules are guarded by `@supports selector(::-webkit-scrollbar)` and Firefox standard rules (`scrollbar-width: thin` and `scrollbar-color`) are guarded by `@supports not selector(::-webkit-scrollbar)` so the two sets never override each other. Scrollbars stay transparent at rest (`var(--clear)`), reveal in `var(--handle)` on container `:hover` or `[data-scrolling]` (managed by `useScrollActivity` with an 800ms hide delay after the last scroll event), and darken/brighten to `var(--text-tertiary)` on thumb `:hover` and `var(--text-secondary)` on thumb `:active`. Chromium fades `--scrollbar-thumb` over `160ms ease` (disabled under `prefers-reduced-motion: reduce`) using a `10px` scrollbar with transparent track/corner, hidden arrows, and a `6px` `--radius-pill` thumb (`2px` transparent border with `background-clip: padding-box`). Rounded overlay tracks (`.ui-sheet`, `.ui-alert`, `.ui-menu`, `.attention-list-expanded .ui-grouped-list-surface`) inset their vertical track margins away from corners, and `.column-body` retains `scrollbar-gutter: stable` offset into the `16px` column gap so card width and alignment remain invariant.
- **Emphasis and contrast**: At most one solid `--accent` primary button per view; secondary actions use `--fill-secondary` or `--accent-soft`. Selection uses `--accent-soft` fill rather than an accent outline; keyboard focus uses `:focus-visible` with a `2px` `--accent` outline. Informational text maintains at least `4.5:1` contrast and icons at least `3:1`: text on `--accent-soft` uses `--text-primary` (reserving `--accent` for icons), `--status-attention` text is placed on `--bg-surface` (pairing `--text-primary`/`--text-secondary` with an attention icon on `--bg-page` or `--bg-sidebar`), and `--text-tertiary` is limited to placeholders, disabled states, and decorative icons.
- **Status and icons**: Status indicators always pair color with text or with an icon and readable label. Icons are inline linear SVGs (`viewBox="0 0 24 24"`, `stroke-width="1.8"`, round caps and joins) provided by `web/src/ui/Icon.tsx`, avoiding emoji or character glyphs.
- **Hit targets and motion**: Touch viewports (`<780px`) use at least `44×44` px targets; wider viewports use `44px` (`--size-control`) for primary controls and `36px` (`--size-inline-button`) for inline secondary buttons. All Web motion—including enter/exit transitions and `.icon-spin` loading animations—is capped at `200ms` (`0.2s`), while `--duration-spinner-rotation` (`0.8s`) is preserved in `tokens.css` for UIv2 token parity. Under `prefers-reduced-motion: reduce`, transitions are disabled and `.icon-spin` switches from rotation to a `200ms` opacity fade.

## Token Source and Update Process

Tokens in `web/src/styles/tokens.css` are derived from QuickTUI UIv2 (`tokens.css` generated from `tokens.json`). Every shared custom property keeps its exact UIv2 name and light/dark values, with one explicit user-decided exception: `--radius-card` is `11px` (intentionally different from QuickTUI UIv2's `22px`) and must not be reverted to `22px` when syncing tokens.

### Kander-Specific Extension Tokens

Tokens not defined in QuickTUI UIv2 are restricted to kanban column sizing, desktop detail-collapse breakpoints, the eight allowed UIv2 font-size custom properties, and the animated scrollbar thumb property:

| Token | Value | Purpose |
| --- | --- | --- |
| `--size-board-column-min` | `260px` | Equal minimum width shared by all kanban columns (`flex: 1 0 var(--size-board-column-min)` for empty, populated, archived/trash, and skeleton columns) |
| `--size-split-detail-collapse` | `1424px` | Viewport width below which opening card detail collapses the sidebar |
| `--font-size-11` .. `--font-size-34` | `11px`, `12px`, `13px`, `15px`, `17px`, `24px`, `28px`, `34px` | Allowed UIv2 font sizes enforced across all stylesheets |
| `--scrollbar-thumb` | `@property` (`<color>`, `inherits: true`, `initial-value: transparent`, in `scrollbar.css`) | Per-scroller animated thumb color for fine-pointer WebKit/Chromium scrollbars |

### Updating Tokens

1. Compare the upstream QuickTUI UIv2 `tokens.css` against `web/src/styles/tokens.css`.
2. Update matching custom properties in `:root` using `light-dark(<light>, <dark>)` for theme-varying values and plain values for theme-invariant dimensions, radii, and typography, while preserving `--radius-card: 11px` (user-decided override of UIv2's `22px`). Keep dark values written once.
3. Do not introduce non-UIv2 custom properties outside the extension tokens listed above without updating this document.
4. Run `npm run typecheck`, `npm run test` (including `tokens.test.ts`, `styleRules.test.ts`, `contrast.test.ts`, and `catalog.test.ts`), `npm run build`, and `npm run check:dist` in `web/`, and commit the updated `internal/web/dist/`.

## Bundled Fonts and Licenses

`kander web` operates strictly offline (`default-src 'self'`; no external font hosts). Latin variable-weight WOFF2 fonts and their full SIL Open Font License (OFL) texts are bundled into `internal/web/dist/assets/` and embedded in the `kander` binary via `internal/web/assets.go` (`font/woff2` for `.woff2`, `text/plain; charset=utf-8` for `.txt`):

| Font | Source file | Weights | Embedded asset | License |
| --- | --- | --- | --- | --- |
| Inter (Latin) | `web/src/fonts/inter-latin.woff2` | `400 700` | `/assets/inter-latin.woff2` | `/assets/OFL-inter.txt` (SIL OFL 1.1) |
| JetBrains Mono (Latin) | `web/src/fonts/jetbrains-mono-latin.woff2` | `400 800` | `/assets/jetbrains-mono-latin.woff2` | `/assets/OFL-jetbrainsmono.txt` (SIL OFL 1.1) |

Both font files and license texts are sourced from QuickTUI (`website/fonts/`). CJK fonts are intentionally not bundled due to binary size and fall back to system fonts (`-apple-system`, `SF Pro Text`, `PingFang SC`, `system-ui`, `sans-serif`).

## Breakpoints

Breakpoints follow QuickTUI UIv2 split-view thresholds:

| Tier | Viewport width | Token | Layout |
| --- | --- | --- | --- |
| Wide | `>= 1044px` | `--size-split-wide-min` | Persistent `264px` sidebar (`--size-split-sidebar`) plus main content; opening card detail (`560px`, `--size-split-session-inspector`) collapses the sidebar when viewport width is `< 1424px` (`--size-split-detail-collapse`) |
| Medium | `780px` – `1043px` | `--size-split-medium-min` | Sidebar collapsed by default and opened as an elevated overlay with scrim |
| Narrow | `< 780px` | `< --size-split-medium-min` | Single-column layout; overlay sidebar; full-page detail, issue detail, and settings sections |
