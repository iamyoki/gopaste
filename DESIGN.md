---
name: GoPaste
description: Quiet, local-first native desktop clipboard workbench for macOS and Windows
colors:
  electric-utility-blue: "#007aff"
  electric-utility-blue-hover: "#006be0"
  electric-utility-blue-pressed: "#005cbf"
  on-accent: "#ffffff"
  paper-canvas: "#ffffff"
  elevated-sheet: "#ffffff"
  recessed-well: "#f1f1f1"
  input-well: "#fdfdfd"
  raised-control: "#ffffff"
  graphite-ink: "#333333"
  code-ink: "#373737"
  muted-ink: "rgba(51, 51, 51, 0.55)"
  faint-ink: "rgba(51, 51, 51, 0.38)"
  hairline-mist: "rgba(51, 51, 51, 0.12)"
  border-edge: "rgba(51, 51, 51, 0.16)"
  cyan-info: "#0891b2"
  emerald-up: "#059669"
  amber-warn: "#b45309"
  crimson-down: "#b3322b"
typography:
  heading:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', sans-serif"
    fontSize: "20px"
    fontWeight: 600
    lineHeight: "26px"
  title:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', sans-serif"
    fontSize: "15px"
    fontWeight: 600
    lineHeight: "20px"
  body:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', sans-serif"
    fontSize: "13px"
    fontWeight: 400
    lineHeight: "18px"
  label:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', sans-serif"
    fontSize: "13px"
    fontWeight: 500
    lineHeight: "18px"
  caption:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', sans-serif"
    fontSize: "12px"
    fontWeight: 400
    lineHeight: "16px"
  code:
    fontFamily: "ui-monospace, SFMono-Regular, Consolas, monospace"
    fontSize: "12px"
    fontWeight: 400
    lineHeight: "18px"
rounded:
  chip: "4px"
  control: "8px"
  card: "12px"
spacing:
  micro: "2px"
  xs: "4px"
  sm: "8px"
  md: "12px"
  lg: "16px"
  xl: "20px"
components:
  button-primary:
    backgroundColor: "{colors.electric-utility-blue}"
    textColor: "{colors.on-accent}"
    typography: "{typography.label}"
    rounded: "{rounded.control}"
    height: "28px"
    padding: "0 12px"
  button-primary-hover:
    backgroundColor: "{colors.electric-utility-blue-hover}"
  button-secondary:
    backgroundColor: "transparent"
    textColor: "{colors.graphite-ink}"
    typography: "{typography.label}"
    rounded: "{rounded.control}"
    height: "28px"
    padding: "0 12px"
  button-danger-icon:
    backgroundColor: "transparent"
    textColor: "{colors.muted-ink}"
    rounded: "{rounded.control}"
    size: "28px"
  search-bar:
    backgroundColor: "{colors.input-well}"
    textColor: "{colors.graphite-ink}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    height: "34px"
    padding: "0 8px"
  clip-row:
    backgroundColor: "transparent"
    textColor: "{colors.graphite-ink}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "8px"
  ocr-card:
    backgroundColor: "{colors.recessed-well}"
    textColor: "{colors.graphite-ink}"
    rounded: "{rounded.control}"
    padding: "12px"
  color-formats-card:
    backgroundColor: "{colors.recessed-well}"
    textColor: "{colors.graphite-ink}"
    rounded: "{rounded.card}"
    padding: "8px 12px"
  hotkey-recorder:
    backgroundColor: "{colors.input-well}"
    textColor: "{colors.graphite-ink}"
    typography: "{typography.label}"
    rounded: "{rounded.control}"
    height: "30px"
    padding: "0 12px"
---

# Design System: GoPaste

## Overview

**Creative North Star: "The Quiet Workbench"**

GoPaste is built as a calm, precision desktop instrument that stays invisible until summoned and gets out of the way the moment a Clip is pasted back. Every surface inherits NSGo's semantic system palette and native popover material so the Main Panel and Preview Panel feel like quiet hardware tools resting on top of macOS and Windows rather than web cards ported into a frame.

Visual hierarchy comes from subtle surface recession, continuous rounded edges, and hairline dividers instead of heavy shadows, decorative gradients, or stacked chrome. Color is strictly functional: one system accent blue anchors primary actions, links, and active input focus, while a tiny set of categorical hues helps developers and designers distinguish Clip Kinds at a glance inside dense history lists.

Confirmed visual rejections exclude ornate decoration, broad gradients, marketing-style card stacks, purely decorative color, heavy drop shadows, sharp hard-edged corners, and thick borders.

**Key Characteristics:**
- Native popover translucency (`WindowMaterialPopover`) with restrained, flat tonal layering across Main Panel, Preview Panel, and Settings.
- Single system accent blue (`#007aff` light / `#0a84ff` dark) paired with neutral graphite ink and hairline opacity rules.
- Consolidated desktop token scale in `internal/ui/tokens.go`: 4 font sizes / 6 semantic roles, 3 corner radii (`4 / 8 / 12px`), and a strict 4pt spacing grid (`2 / 4 / 8 / 12 / 16 / 20px`).
- Continuous-curve corners mapped directly to NSGo's `RadiusSmall`, `RadiusControl`, and `RadiusCard`.
- Keyboard-first cues: subtle keycap glyphs inside action buttons, clear cyan focus rings, and quiet hover states built from low-opacity text tints.

## Colors

A disciplined neutral palette derived from NSGo's `core.DefaultTheme()` paired with one system accent blue and strictly scoped categorical tints; dark mode mirrors every semantic role automatically via NSGo's semantic `core.Color*` / `ui.Color*` tokens.

### Primary
- **Electric Utility Blue** (`#007aff` light; hover `#006be0`, pressed `#005cbf`; dark `#0a84ff`, hover `#2793ff`, pressed `#0974e0`): Primary action button (`Apply`), Link Clip text and Link / file-like Clip row previews, active search bar / hotkey recorder border, and OCR header icon. Paired with pure white **On Accent** (`#ffffff`).

### Neutral
- **Paper Canvas** (`#ffffff` light / `#1f1f1f` dark): Base window background behind Settings and page surfaces (`colors.Background`).
- **Elevated Sheet** (`#ffffff` light / `#292929` dark): Floating popup surface (`colors.Surface`); rendered translucent with blur (`rgba(..., 0.45)` + `blur(24px)`) inside macOS system menus.
- **Recessed Well** (`#f1f1f1` light / `#282828` dark): Embedded secondary containers (`colors.Inset`), including the OCR card, color formats card, media placeholder, media filename block, audio player card, and Preview Panel file card.
- **Input Well** (`#fdfdfd` light / `#242424` dark): Editable control background (`colors.Field`) for the search bar and hotkey recorder.
- **Raised Control** (`#ffffff` light / `#333333` dark): Active pill or elevated surface inside tracks (`colors.Raised`).
- **Graphite Ink** (`#333333` light / `#eaeaea` dark): Primary text and icon ink (`colors.Text`). Also drives translucent hover (`6%` on rows and ghost controls), selection (`10%` on active Clip rows), and divider opacity ramps.
- **Code Ink** (`#373737` light / `#dddddd` dark): Monospace values, color format outputs, and filename blocks (`colors.Code`).
- **Muted Ink** (`rgba(51, 51, 51, 0.55)` light / `rgba(234, 234, 234, 0.55)` dark): Metadata labels, clip count, timestamps, inactive icons, secondary keycaps, and OCR preview text.
- **Faint Ink** (`rgba(51, 51, 51, 0.38)` light / `rgba(234, 234, 234, 0.38)` dark): Placeholder and quietest hint ink (`colors.Faint`).
- **Hairline Mist** (`rgba(51, 51, 51, 0.12)` light / `rgba(234, 234, 234, 0.10)` dark): 1px top dividers between metadata rows, color format rows, and the Main Panel footer (`colors.Line`).
- **Border Edge** (`rgba(51, 51, 51, 0.16)` light / `rgba(234, 234, 234, 0.16)` dark): 1px outer frame for inputs, secondary buttons, popups, and swatches (`colors.Border` / `colors.FieldBorder`).

### Semantic Tints
- **Focus Ring** (`rgba(0, 122, 255, 0.55)` light / `rgba(10, 132, 255, 0.80)` dark): 2px keyboard `FocusRing` outline (`core.ColorFocus` via `ui.FocusRing`).
- **Cyan Info** (`#0891b2` light / `#64d2ff` dark): Informational tone (`ui.ColorInfo`).
- **Emerald Up** (`#059669` light / `#79bea1` dark): Success and synced status (`colors.Up`).
- **Amber Warn** (`#b45309` light / `#e6b567` dark): OCR/audio error and warning messages (`colors.Warn`).
- **Crimson Down** (`#b3322b` light / `#da4949` dark): Destructive delete button hover/active tint (`14%`/`22%` fill), Settings validation errors, and the macOS missing-Accessibility red dot badge on the More button (`colors.Down`).

**The One Accent Rule.** Electric Utility Blue is reserved for interactive intent (primary action, links, active focus border, OCR glyph) and the Link / file-like row previews that replace the removed Clip Kind glyphs; never apply it to passive backgrounds, decorative borders, or category toolbar icons.

**The Semantic Token Rule.** Views bind semantic `core.Color*` / `ui.Color*` tokens rather than raw hex literals.

## Typography

**Body / UI Fonts:** System sans-serif via NSGo's native font resolver (`system-ui, -apple-system, 'Segoe UI', sans-serif`).
**Code / Value Fonts:** Platform monospace (`core.FontMonospace` / `ui-monospace, SFMono-Regular, Consolas, monospace`).

Every text node maps directly to the six aliases in `internal/ui/tokens.go` (4 distinct sizes, zero half-pixel steps), keeping scanning rhythm crisp across dense Clip History lists and detail panes. *(Live Text overlay boxes inside `preview.go` remain dynamically sized from the rendered image scale.)*

### Hierarchy
- **Heading** (`typeHeading` — `20px`, weight `600`, line-height `26px`): Settings window title (`ui.TypeHeading`).
- **Title** (`typeTitle` — `15px`, weight `600`, line-height `20px`): Group or dialog headings (`ui.TypeTitle`).
- **Body** (`typeBody` — `13px`, weight `400`, line-height `18px`): Search input, Clip row previews (max 2 lines), detail body copy, Link text, and OCR body (`ui.TypeBody`).
- **Label** (`typeLabel` — `13px`, weight `500`, line-height `18px`): Header titles, fallback app label, footer shortcut action buttons (`Copy`, `Apply`), and Settings hotkey recorder (`ui.TypeLabel`).
- **Caption** (`typeCaption` — `12px`, weight `400`, line-height `16px`): Metadata keys/values, clip counts, relative timestamps, OCR status/empty notes, OCR preview row text, zoom percentage, banners, Settings footer version, and inline validation errors (`ui.TypeCaption`). Uses `weight 600` exclusively for the OCR card header label.
- **Code** (`typeCode` — `12px`, weight `400`, line-height `18px`, monospace): Color conversion values (`HEX`/`RGB`/`HSL`), media filenames, and technical strings (`ui.TypeCode`).

**The Tight-Scale Rule.** Keep desktop UI text strictly on the 4-size NSGo scale (`12 / 13 / 15 / 20px`) via `typeHeading` / `typeTitle` / `typeBody` / `typeLabel` / `typeCaption` / `typeCode`; never introduce half-pixel or `11px` orphan sizes.

## Layout

Desktop-first multi-surface layout on a strict **4pt spacing grid** (`spaceXS = 4`, `spaceSM = 8`, `spaceMD = 12`, `spaceLG = 16`, `spaceXL = 20`) plus `spaceMicro = 2` for tight icon groups and scrollbar-free rows:

- **Main Panel** (`ui.SidebarShell`, `SidebarShellInset` floating glass): Default sidebar width `310pt` (resizable `260pt`–`420pt`), paired with a flexible detail pane and persistent 8-direction outer window resize (`DefaultMainPanelHeight = 520pt`; `~780×518pt` observed on Windows due to the `WM_NCCALCSIZE` 2px workaround). Sidebar and content sit as inset translucent panes with the absolutely positioned drag handle overlaying the gap between them and the standard sidebar toggle at the leading header edge (`SidebarShellInset` uses an internal `5pt` inset / `10pt` radius; `-4pt` compensation aligns within 1pt).
  - Sidebar header (`48pt` tall): right-aligned scrollable Clip Kind icon toolbar (`26×26pt` buttons, `2pt` gap, soft horizontal edge fades, max width `240pt`); the action strip compensates the header's `12pt` trailing padding by `4pt` so its last icon aligns with the search bar's right edge, and a `-4pt` inset compensation aligns the leading sidebar toggle with the search bar's left edge.
  - Search bar (`34pt` tall) inside `8pt` horizontal padding (`4pt` compensated for `SidebarShellInset`'s internal margin and gutter) above the Clip list.
  - Clip History list: scrollable rows with `8pt` (`spaceSM`) vertical gap and `8pt` padding on both sides (also compensated `4pt` for the inset shell); its compact overlay scrollbar sits at the right edge without reserving a layout margin.
  - Scroll-edge fade: `24px` linear alpha mask fades top/bottom edges of overflowing Clip lists.
  - Detail scroll pane: top aligned with the sidebar search bar, `12pt` left/right/bottom padding, with `12pt` vertical section rhythm.
  - Detail footer: `8pt × 12pt` padding anchored beneath a `1px` top hairline (`Hairline Mist`), splitting destructive delete (left) from `Copy` and `Apply` (right, `8pt` gap); the sidebar footer uses the shell's `8pt` side inset.
- **Preview Panel**: Standalone frameless popover window (`title bar hidden`, default/min sizes persisted in settings) with a `40pt` header bar (`0 × 12pt` padding, `8pt` gap), `16pt` padded content stage (`12pt` gap), zoom toolbar (`4pt` gap), and collapsible OCR card.
- **Settings Window**: Single-instance `460×660pt` scrollable window using grouped `ui.FormSection` / `ui.FormRow` blocks with `16pt` outer padding and `20pt` section spacing (`spaceXL`); the right-hand input column (hotkey recorder, storage-cap select, sync repository/passphrase fields) shares one `160pt` width, with switches and buttons aligned to the same right edge.
- **Minimal Mode (Floating Dial List)**: Pure transparent frameless `desktop.Panel` (`372×376pt`, lazily opened as `gopaste-minimal`) housing a centered `340pt` column (`16pt` transparent dismiss margins left/right, `80pt` top floating overlay zone, `288pt` virtualized dial viewport via `core.Scroll` + `core.List` with `122pt` top/bottom spacers so first and last rows center cleanly, `8pt` bottom margin, hidden scrollbar, and generous `22%` / `~64pt` top/bottom linear alpha fade mask).
  - **Shared card language, accent focus & macOS glass**: every Clip row has fixed `44pt` height, `radiusControl` (`8pt` continuous) shape, `16×16pt` app icon, `4pt` outer row-to-row gap, and `4pt 8pt` inner padding with `8pt` (`spaceSM`) inner gap. No text shadows or `DropShadow` filters; colors use pure neutral semantic tokens aligned with **Preview Panel**. The centered selected row gets a `1px` vivid accent border (`resolveMinimalAccent` keeps vibrant OS accents and falls back to `#007aff`/`#0a84ff` when the OS reports a desaturated accent like Windows Light Bloom `#526472`). On macOS, floating surfaces use native behind-window frosted glass (`BackdropRegular` on selected card, search bar, kind bar, and incognito badge; `BackdropThin` on unselected rows) with lighter tint alphas (`0.55` selected; `0.38 / 0.26 / 0.16` unselected; `0.55` search bar; `0.50` kind/incognito bars with `Blur(20)`). On Windows/other, cards use `0.80` selected and borderless unselected rows fading outward at `0.60 / 0.42 / 0.26` opacity.
  - **Dial interaction & Image Clips**: `core.Scroll` sets `NoBounces: true` and `SnapToInterval: 48pt` to eliminate rubber-band rebound at edges and settle touchpad momentum cleanly on row intervals; discrete mouse-wheel notches (`WheelActivation{Source: core.WheelNotches}`, `deltaY < 0 → +1`, `deltaY > 0 → -1`, clamped without wraparound) step one row at a time before `core.Scroll` scrolls. `Image` rows show only the source app icon and aspect-preserving thumbnail (`36pt` tall, no OCR text). Window dragging is disabled (`WindowDragOff`); clicking any blank area (`minimal-backdrop-dismiss` or empty list tail) hides the panel. `ShowAtCaret` aligns the dial's centered selected row (`y + 224pt`) with the caret midpoint; default summons use Standard Mode's upper-third center (`computeDefaultPanelFrame`) independently of Standard Mode's drag offset.
  - **Same-width floating search, reused kind tabs & menu**: `340×34pt` search bar (`radiusControl`, `ui.ColorField.Faded(0.82)`, matching the Clip column width exactly) stays mounted at `Opacity: 0` / `PointerEventsNone` (`Top: 42pt`) and reveals automatically on focus, typing (IME-safe), or non-empty query. Above-right of the search bar (`Top: 4pt, Height: 34pt`), borderless `minimal-kind-bar` (`Padding: 4pt`, `core.ColorSurface.Faded(0.76)`) reuses Standard Mode's `kindIconToolbarNode` (`kind-toolbar-scroll`), staying visible even when search has text and waiting `1.5s` before auto-hiding when **Clip Kind** returns to `All`. Active **Incognito Mode** badge sits borderless at the top-left. `ui.SetAdapt` sets `CompactOff` / `TouchOff` so `ui.ContextMenu` opens as a crisp cursor-anchored desktop popup without a scrim sheet (`Pin`/`Unpin`, `Delete`, `Always on top`, `Switch to Standard Mode`, `Settings`). No keyboard shortcut switches modes.

## Elevation & Depth

GoPaste uses **flat tonal layering** inside native popover windows rather than heavy card drop shadows.

- **Window Shell**: Native OS translucency via `core.WindowMaterialPopover` on both Main Panel and Preview Panel (`ui.Fins` renders macOS menu glass with `blur(24px)` when available, falling back to opaque `Surface` elsewhere).
- **In-Panel Layers**: Content groups sit flat on **Paper Canvas** or step gently down into **Recessed Well** (`#f1f1f1` / `#282828`) and **Input Well** (`#fdfdfd` / `#242424`), separated by `1px` **Hairline Mist** or **Border Edge** lines.
- **Shadow Vocabulary** (inherited from `nsgo@v0.8.0/ui/theme.go` for floating/control surfaces only):
  - `raised`: `0 1px 2px rgba(0, 0, 0, 0.07)` light / `0.20` dark — raised buttons and controls.
  - `knob`: `0 1px 2px rgba(0, 0, 0, 0.20)` light / `0.35` dark — switch thumbs.
  - `pill`: `0 1px 2px rgba(0, 0, 0, 0.14)` light / `0.40` dark — selected segmented pills.
  - `menu` / `glass`: `0 4px 16px rgba(0, 0, 0, 0.14)` light / `0.30` dark — menus, popovers, floating toolbars.
  - `dialog`: `0 8px 24px rgba(0, 0, 0, 0.20)` light / `0.45` dark — modal confirmation dialogs over `scrim` (`rgba(0, 0, 0, 0.18)` light / `0.50` dark).

**The Flat-Well Rule.** Never add drop shadows to inline detail cards (OCR card, color format card, metadata rows, file cards); express separation with `Recessed Well` fill and `1px` `Hairline Mist` or `Border Edge` lines.

## Shapes

Every element uses `core.BorderCurveContinuous` (squircle-smooth native rounding) on **three exact radii** from `internal/ui/tokens.go`:

- **Chip (`radiusChip` — `4px`, `ui.RadiusSmall`)**: OS-extracted source app icons (`16×16pt`), inline color swatches (`< 24pt`), and Live Text overlay chips.
- **Control (`radiusControl` — `8px`, `ui.RadiusControl`)**: Primary/secondary buttons, delete icon button, search bar, Clip rows, OCR card, OCR toggle, thumbnails, media previews/placeholders, media filename blocks, audio player card, banners, sync buttons, and hotkey recorder.
- **Card (`radiusCard` — `12px`, `ui.RadiusCard`)**: Color detail preview swatch (`88pt` tall), color formats card, Preview Panel file card, floating menus, popovers, and modal dialogs.

- **Compact desktop control sizes** (intentional non-4pt exceptions kept consistent across panels): `26×26pt` header/footer/toolbar icon buttons (`14pt` glyphs), `34pt` search bar and Minimal Mode floating bars, `30pt` hotkey recorder and sync passphrase display box, `22×22pt` row pin button (`12pt` glyph), and `13/14/15pt` Lucide icons.
- **Settings buttons & Preview buttons**: Preview Panel and Settings use NSGo's default `ui.Button` height; only the Main Panel detail footer shortcut buttons explicitly enforce `28pt` height.
- **Border rules**: Borders are strictly `1px` solid (`Border Edge` on outer controls, `Hairline Mist` on internal row separators), with `2px` `Focus Ring` (`core.ColorFocus`) outlines reserved solely for `:focus-visible` keyboard focus rings.

## Components

### Primary Shortcut Action Button (`Apply`)
Compact solid-accent trigger combining localized label and subtle keycap glyph (`↵`).
- Shape: `28px` height, `0 12px` padding, `8px` continuous radius, `1px` accent border.
- Typography: `typeLabel` (`13px` / `500` / `18px`).
- Colors: `Electric Utility Blue` fill & border with `On Accent` text; keycap icon at `80%` `On Accent` opacity.
- States: Hover fades fill to `88%`, active to `78%`, keyboard focus shows `2px` `Focus Ring` (`offset 0`).

### Secondary Shortcut Action Button (`Copy`)
Quiet outlined sibling displaying `⇧↵` beside the label.
- Shape: `28px` height, `0 12px` padding, `8px` continuous radius, `1px` `Hairline Mist` border.
- Typography: `typeLabel` (`13px` / `500` / `18px`).
- Colors: Transparent fill, `Graphite Ink` text, `Muted Ink` keycap glyphs.
- States: Hover `6%` `Graphite Ink` tint, active `10%`, focus shows `2px` `Focus Ring`.

### Destructive Icon Button (`Delete`)
Icon-only trash button anchored on the left of the detail footer with tooltip.
- Shape: `28×28px` square, `8px` radius, `15px` Lucide trash icon.
- Colors: Transparent idle with `Muted Ink` glyph; shifts to `Crimson Down` glyph on `14%` `Crimson Down` tint on hover (`22%` on active).

### Search Bar
Single-line well; when Main Panel opens, focus rests on the selected Clip row so Space opens Preview Panel and the first typed key moves into the search field (IME composes from that key); the caret stays hidden until focus is in the field.
- Shape: `34px` height, `0 8px` padding, `8px` gap, `8px` continuous radius, `1px` border, `15px` muted search icon, optional `20×20px` clear button when non-empty, inside `8pt` sidebar padding (`4pt` compensated for the inset shell).
- Typography: `typeBody` (`13px` / `400`).
- Colors: `Input Well` fill, `Border Edge` idle border switching to `Electric Utility Blue` on focus with a visible caret; the caret only hides when focus leaves the search field.
### Clip Row
Dense, scannable history row pairing source identity, preview, and hover-revealed pin control.
- Shape: `8px` padding, `8px` continuous radius, `8px` horizontal gap; displays `16×16px` app icon (`4px` radius), optional `32×32px` thumbnail (`8px` radius) or `16×16px` color swatch (`4px` radius), up to 2 lines of `typeBody` (`13px`) growing to the row's full inner width, and an absolutely positioned `22×22px` pin button (`12px` icon) overlaid at the row's right edge.
- Colors: Link and file-like previews use `Electric Utility Blue` to distinguish types without trailing kind glyphs; OCR preview text stays `Muted Ink`.
- States: Idle transparent (pin hidden at `0%` opacity unless pinned); hover `6%` `Graphite Ink` tint (reveals pin button); selected `10%` `Graphite Ink` tint.

### Incognito Mode Cues
- **Sidebar backdrop**: `SidebarShell.Backdrop` overlays `rgba(0, 0, 0, 0.34)` behind the translucent left sidebar (leaving the inset content card crisp) with a `220ms` `EaseInOut` background transition (respecting `ReduceMotion`).
- **Active indicator (`incognito-active-btn`)**: sits leftmost in the footer button row with `lucide.Ghost` and `typeCaption` text in the neutral selected style matching `IconButtonGhost` (`ColorText.Faded(0.10)` fill, Hover `0.14`, Active `0.18`, `ColorText` foreground; no accent blue, preserving **The One Accent Rule**).

### Detail Link

Clickable text inside the detail pane for Link Clips and file-backed media filenames.
- Shape: plain accent-blue text with no surrounding box or trailing button; grows with content and wraps as needed.
- Behavior: hover underlines; press opens the URL or file; receives the standard keyboard `FocusRing` and keeps `WindowDragOff` so drags do not move the panel.

### Kind Icon Toolbar
Compact horizontal filter rail in the sidebar header showing only Clip Kinds present in history (plus `All`).
- Shape: `26×26px` icon buttons (`14px` Lucide icons), `2px` gap, soft edge fades when scrolling.
- Colors: Neutral monochrome (`colors.Muted` / `colors.Text`) to keep the header restrained; selected state handled by NSGo `ui.IconButton` active styling.

### Collapsible OCR Card
Recessed inspection card beneath media items in both Detail Pane and Preview Panel.
- Shape: `12px` padding, `8px` continuous radius, `8px` gap; collapsed by default (resets when switching Clips), `124pt` inner scroll cap inside Main Panel.
- Anatomy: Toggle button (`chevron` + `13px` `ScanText` icon in `Electric Utility Blue` + `12px` semibold `Muted Ink` label, `8px` radius, `2px 4px` padding) paired with ghost small action buttons (`Re-recognize`, `Copy OCR`, `4px` gap).
- States: Idle text (`typeBody`) / empty caption / `Recognizing...` muted caption / error message in `Amber Warn`.

### Color Swatch & Formats Card
Dedicated swatch preview and copyable conversion table (`HEX`/`RGB`/`HSL`, or `HEXA`/`RGBA`/`HSLA` when translucent).
- Shape: `88pt`-tall `12px`-rounded swatch preview above a `12px`-rounded `Recessed Well` card bordered by `1px` `Border Edge` (`12px` gap between them); internal rows padded `8px 12px` with `1px` `Hairline Mist` top dividers, `8px` gap, `44pt`-wide muted `typeCaption` label, `typeCode` monospace value, and `26×26px` ghost copy button.

### Hotkey Recorder (Settings)
Interactive key-capture pill matching input well styling.
- Shape: Min width `160pt`, `30px` height, `0 12px` padding, `8px` continuous radius, `1px` border.
- Typography: `typeLabel` (`13px` / `500`).
- States: Shows formatted active shortcut in `Graphite Ink`; recording mode switches border and text to `Electric Utility Blue` and listens until non-modifier key or `Escape`. While Windows **Take over Win+V** is enabled, the entire shortcut row dims (`ui.Dimmed()`), the recorder shows `Win+V` in `Muted Ink` as non-focusable with `CursorDefault`, and the reset button hides.

## Do's and Don'ts

### Do:
- **Do** import and use the shared aliases in `internal/ui/tokens.go` (`spaceMicro`–`spaceXL`, `radiusChip`/`radiusControl`/`radiusCard`, `typeHeading`–`typeCode`) instead of writing raw layout, radius, or font-size literals.
- **Do** use semantic `core.Color*` / `ui.Color*` tokens (`core.ColorBackground`, `core.ColorSurface`, `ui.ColorInset`, `ui.ColorField`, `core.ColorText`, `core.ColorTextMuted`, `ui.ColorLine`, `ui.ColorFieldBorder`, `core.ColorAccent`, `core.ColorSuccess`, `core.ColorWarning`, `ui.ColorDown`) so light and dark modes stay synchronized automatically.
- **Do** apply `core.BorderCurveContinuous` with the three established radii (`4px`, `8px`, `12px`) and `1px` borders.
- **Do** express depth inside panels with `Recessed Well` (`#f1f1f1` / `#282828`) and `1px` `Hairline Mist` dividers rather than card shadows.
- **Do** reserve `Electric Utility Blue` (`#007aff` / `#0a84ff`) for interactive intent (`Apply`, links, active focus border, OCR icon) and keep category toolbar icons neutral monochrome.
- **Do** keep `>= 8pt` (`spaceSM`) right-edge scrollbar clearance in `clip-list-content` and `>= 10pt` (`spaceMD = 12pt`) in `detail-scroll-content` so overlay scrollbars remain draggable on Windows.

### Don't:
- **Don't** introduce half-pixel or orphan font sizes (`11px`, `12.5px`, `13.5px`), intermediate radii (`3px`, `6px`, `10px`), or off-grid spacing (`3px`, `5px`, `6px`, `7px`, `10px`, `14px`).
- **Don't** introduce heavy drop shadows, decorative gradients, or stacked marketing cards inside Main Panel, Preview Panel, or Settings.
- **Don't** hardcode raw light-only hex colors for chrome, text, or surfaces (breaks dark mode and system contrast).
- **Don't** add purely decorative accent colors or introduce new hues beyond the established Clip Kind tints and semantic status roles.
- **Don't** use sharp `0px` corners on interactive controls/cards or thick (`>= 2px`) structural borders (reserve `2px` strictly for keyboard `FocusRing`).
- **Don't** display sync chrome or disconnected sync metadata rows inside Main Panel while GitHub Sync is disconnected.
