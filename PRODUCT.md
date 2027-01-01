# Product

<!-- impeccable:product-schema 1 -->

## Platform

adaptive

## Users

- Primary users: developers, designers, and other shortcut-driven desktop power users who frequently copy and reuse code, links, colors, screenshots, and files across apps.
- Typical scenario: during coding, design, writing, or debugging, they want to summon, search, preview, and paste earlier items back into the active app without leaving the keyboard flow.

## Product Purpose

GoPaste is a minimalist, local-first desktop clipboard manager for macOS and Windows (built with Go and NSGo). It lives quietly in the menu bar / system tray, captures what you copy into a local database, and lets you search, preview, and reuse Clips via a global shortcut—measuring success by low distraction, fast recall, and strict privacy restraint.

## Positioning

- **Minimalist, local-first, privacy-restrained**: all **Clip History** stays in a local `bbolt` database while skipping **Sensitive Clips**; cloud sync (**Sync Snapshot**) is strictly optional, limited to one user-selected GitHub **Sync Repository** (single-repository GitHub Authorization + optional passphrase encryption), and completely hidden from the UI while disconnected.
- **Keyboard-first, quiet residency**: starts hidden in the menu bar / system tray (Dock icon hidden on macOS), summoned on demand with fuzzy search, **Apply**, **Preview Panel**, and async offline OCR that stay out of the way of focus.
- **Consistent cross-OS core with native capabilities**: shares unified core behavior across macOS and Windows while reusing OS-native OCR (Apple Vision / Windows OCR), source app icons, global hotkeys, window behavior, and Quick Look.
  - Windows only: opt-in **Take over Win+V** switch in Settings → Interaction takes over the OS-reserved `Win+V` shortcut (graying the Global Shortcut row as `Win+V` while keeping the saved shortcut) instead of opening Windows clipboard history; disabled by default, and elevated windows still fall through to Windows.

## Operating Context

- Targets: macOS (`macos_arm64` / `macos_x64`) and Windows (`windows_x64` / `windows_arm64`) native desktops (no web DOM).
- Residency & shortcuts:
  - Starts hidden in the menu bar / system tray (on Windows, left-clicking the tray icon toggles the **Main Panel** at the bottom-right corner).
  - Default global shortcut: `Ctrl+V` (macOS) / `Alt+V` (Windows), configurable in Settings (plus opt-in **Take over Win+V** on Windows). In-panel keys: `Enter` (**Apply**), `Shift+Enter` (copy only), `Space` (toggle **Preview Panel** when the list has focus; yields to the search field and IME composition), `↑/↓` (select a Clip and blur the search field; `←/→` cycle **Clip Kinds** when the search field is empty or unfocused, otherwise move the caret), `Esc` (dismiss dialog, close **Preview Panel**, clear search, or hide **Main Panel**).
- Localization: `en` and `zh-Hans` catalogs (`internal/locales/`), with `en-XA` / `ar-XB` pseudo-locale support.

## Capabilities and Constraints

- **Multimodal capture & retention**: captures `Text`, `Link`, `Color` (swatch preview and format conversion copy), `Image`, `Video`, `Audio`, and `File` **Clip Kinds**; Settings → Data consolidates storage-cap retention defaulting to `200 MB` (`50 MB`–`1 GB` or `Unlimited`, measured over `gopaste.db` + `media/` with automatic compaction; **Pinned Clips** are exempt), graded Delete (`1h` / `1d` / `7d` / `30d+` / `All`), and an overview of all three on-disk directories with Open folder actions. File-backed `Image` **Clips** up to `10 MiB` are cached locally in `media/`; missing or unplayable files show compact placeholders with OS file-type fallback icons.
- **Incognito Mode**: toggleable from the **Main Panel** More menu; switches to a fresh, empty in-memory **Clip History** with zero disk writes and sync disabled (sidebar dims smoothly, neutral selected `Incognito` button sits leftmost in the footer button row), clearing memory on exit. Does not control external apps' **System Clipboard** history.
- **Core surfaces**:
  - **Main Panel**: **Standard Mode** sidebar/detail layout with OS-extracted source app icons, fuzzy search, kind filters, scroll-edge fade, IME-friendly focus handling, 8-direction resize with session-scoped geometry (resets on restart), one-click `Restore window`, and opt-in Settings → Interaction **Show near text cursor** placement (shortcut-only caret anchoring with live-size 4-tier edge avoidance and mouse-pointer fallback); optional **Minimal Mode** (lazily opened frameless transparent dial list without the detail pane, hidden-until-typing search bar, reused kind filter bar with delayed hide on All, `Space` preview, macOS native frosted glass, and click-blank dismissal; switchable from Settings → Interaction, tray, Standard Mode More menu, or Minimal Mode right-click menu with no mode-toggle hotkey).
  - **Preview Panel**: image zoom, full-height video playback with failure fallback, file drag-out, save copy, audio playback, system Quick Look, collapsible **OCR Text**, and opt-in cross-line **Live Text** selection.
  - **Sync Snapshot** (optional): GitHub **Sync Repository** snapshot sync using incremental commits with periodic orphan compaction, per-Clip upload timestamps for manual-upload kinds (`Video`/`Audio`/`File`), a `10 MiB` manual source-file upload limit, and optional passphrase encryption.
- **Technical constraints**:
  - Stack: `Go 1.27.5` + `NSGo` (`cmd/gopaste/nsgo.yaml` is the version source of truth, `single_instance: strict`; `-target web` is unsupported because `bbolt` excludes `js/wasm`).
  - macOS **Apply** requires Accessibility permission (`Privacy & Security → Accessibility`); when missing, GoPaste falls back to copy-only and guides the user via a System Notification, a red dot on More, and Settings → System → Accessibility. Optional **Show near text cursor** placement reuses this permission and falls back to the mouse pointer when absent.
  - Follow `GLOSSARY.md` canonical domain terms (**System Clipboard**, **Clip**, **Clip History**, **Clip Kind**, **Pinned Clip**, **Sensitive Clip**, **Apply**, **Preview Panel**, **Main Panel**, **Standard Mode**, **Minimal Mode**, **Live Text**, **OCR Text**, **Sync Snapshot**, **Incognito Mode**).
- **Runtime UI inspection & verification**:
  - Regression, layout, and state checks use `nsgotest` (`task test`). For live visual inspection of this native desktop app (no web DOM), use `task dev-automation` + `go tool nsgo mcp ./cmd/gopaste` rather than `browser_*` or `impeccable shot`.
  - Read `app://state` and use custom tools `show_panel(pin: true)`, `open_preview`, `open_settings`, `set_filter`, and `set_mode` (works right after hot reload without waiting for the global hotkey); pass `bounds: true` to `snapshot` and an explicit visible `window` ID to `screenshot`.
  - If `cmd/gopaste/.nsgo/automation.yaml` is missing, ask before starting a new instance so `single_instance: strict` does not replace the user's running window.
  - Use `task dev-automation -- -devtools` alongside `internal/ui/*.go` when inspecting full runtime `Box` (`margin`/`border`/`padding`) and `Style` fields.
- **Design system**: documented in `DESIGN.md` and `.impeccable/design.json`; UI numeric tokens live in `internal/ui/tokens.go`.

## Brand Commitments

- Product name: `GoPaste`.
- Existing icon assets: `cmd/gopaste/assets/Icon.png`, `cmd/gopaste/assets/IconWindows.png`, `internal/ui/tray_icon.png`.
- Domain vocabulary: follow `GLOSSARY.md`.
- Localization: maintain both `en` and `zh-Hans` (`internal/locales/en.yaml`, `internal/locales/zh-Hans.yaml`).

## Evidence on Hand

- Docs & configuration: `README.md`, `GLOSSARY.md`, `docs/adr/` (architecture, snapshot sync, single-repository GitHub authorization & notifications, native OCR & built-in preview panel, `cmd/gopaste` layout), `cmd/gopaste/nsgo.yaml`, `Taskfile.yml`.
- Implementation & assets: `internal/ui/`, `internal/locales/`, `cmd/gopaste/assets/`.
- **Not present / do not fabricate**: no testimonials, benchmarks, pricing tiers, subscription plans, or marketing site claims.

## Product Principles

1. **Quiet residency, instant recall**: stay tucked in the menu bar / system tray and minimize keystrokes from summon to paste.
2. **Local-first, privacy-restrained**: skip sensitive clipboard content by default and keep optional sync invisible while disconnected.
3. **Keyboard-complete**: keep browsing, filtering, previewing, copying, pasting, and dismissing fully operable via keyboard with IME-safe focus handling.
4. **Consistent core, native respect**: preserve a coherent layout across macOS and Windows while honoring each OS's native APIs and permission boundaries.

## Accessibility & Inclusion

- Keyboard-first workflows with layered `Esc` dismissal, native Space/arrow editing inside the search field, and IME-friendly yielding while composing.
- Full `en` and `zh-Hans` localization with `en-XA` / `ar-XB` pseudo-locale testing to catch truncation and missing translations.
- Graceful copy-only fallback with a System Settings prompt when macOS Accessibility permission is absent.
