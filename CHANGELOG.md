# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.3.2] - 2026-12-28

### Added
- Keyboard parity inside the **Preview Panel** (`↑`/`↓` to navigate **Clip History**, `←`/`→` to switch **Clip Kind** filters, `Enter` to **Auto-Paste**, `Shift+Enter` to copy) without stealing focus from the preview window.
- Smart **Preview Panel** placement beside the **Main Panel** sidebar (`mainFrame.X + sidebarWidth + 8pt`, clamped within the active display) so the history list remains visible while previewing.
- `close: bool` parameter on the `open_settings` MCP automation tool (`internal/ui/automation.go`), matching `open_preview`.

### Changed
- Unified all **Preview Panel** **Clip Kinds** around a single top-toolbar + `radiusCard` inset-stage layout (`core.BorderCurveContinuous`, `1px` hairline border), removed the bottom metadata/action footer row, dropped redundant Copy/Apply buttons, kept `Open` / `Quick Look` / **Live Text** in the top-right toolbar, scaled `Color` hero swatches to `180pt`, expanded the preview OCR card scroll height (`200pt`), constrained `Text` reading measure (`760pt`), and showed link hostnames in the preview header with `EllipsizeTail`.
- Made category toolbar icons and preview header icons neutral monochrome (removing `color-kind-rose` and `audio-kind-violet` tints from UI and `DESIGN.md`).
- Switched **Clip** row pin buttons to floating absolute overlays, shifted the `ScanText` icon left of the pin button to prevent overlap, and widened horizontal right-edge fade masks (`55% → 100%` for OCR previews, `65% → 100%` for text rows).
- Improved dark-mode **Preview Panel** link contrast with a semantic background sheet and brightened link tint, raised the initial Settings window height from `540pt` to `660pt`, and refined the `README.md` release/platform badges and tagline.
- Clarified the `nsgotest` vs `nsgo mcp` verification split in `AGENTS.md` and `PRODUCT.md`.

### Fixed
- Restored live Windows 11 Acrylic on the **Main Panel** after closing the **Preview Panel** without flashing through `WindowMaterialNone`, using a temporary in-place `SetWindowPos` refresh matching `nsgo-dev/nsgo#6653` (#6504).
- Fixed **Live Text** overlay readability and clipping by restoring legible foreground text inside clamped row bounds with `MinimumFontScale: 0.30`.
- Fixed **Preview Panel** image zoom/pan sizing to measure the real viewport (`OnLayout`) and clamp pan offsets to `(0, 0)` when fitted at `<=100%` zoom.

## [0.3.1] - 2026-12-27

### Added
- Shared UI token definitions (`internal/ui/tokens.go`) consolidating typography (`12 / 13 / 15 / 20px`), corner radii (`4 / 8 / 12px`), and spacing (`2 / 4 / 8 / 12 / 16 / 20px`) across `internal/ui/`.
- Dev/test-only NSGo MCP automation hooks (`internal/ui/automation.go`: `show_panel`, `hide_panel`, `open_settings`, `open_preview`, `set_filter`, and `app://state` resource; compiled as no-ops outside `-automation` and test builds).
- `task dev-automation` shortcut in `Taskfile.yml` for launching GoPaste with `-automation` enabled, plus `PRODUCT.md` and `DESIGN.md` project design documentation.

### Changed
- Improved left-list `Image` **OCR Text** readability by removing redundant `0.72` opacity stacking on top of muted color and moving the horizontal fade mask start from `55%` to `75%`.
- Increased metadata row vertical padding from `4pt` to `8pt` and resized trailing metadata action icon buttons (`action-save-file`, `action-reveal-file`, `action-upload-source`) from `22×22` to `16×16` so single-line metadata rows share a uniform height.
- Standardized Settings action buttons (`settings-clear-history-btn`, `settings-sync-connect`, `settings-sync-now`, `settings-sync-disconnect`, `settings-sync-passphrase-save`) from `SizeSmall` (`24pt / 12px`) to `SizeDefault` (`28pt / 13px`) to match **Main Panel** footer actions and Settings controls.
- Clarified the Settings Danger Zone row title (`Clear history` / `清空历史`) so it no longer repeats the action button label (`Clear All History` / `清空所有记录`).
- Streamlined `AGENTS.md` and aligned `README.md` with `task dev-automation`, `PRODUCT.md`, and `DESIGN.md`.

## [0.3.0] - 2026-12-27

### Added
- Native file drag-out (`DragFiles`) on file and media **Clip** rows (`Image`, `Video`, `Audio`, `File`) in the **Main Panel** left list, preserving single-click selection, double-click **Auto-Paste**, and pin toggles (#23).
- Always-on-Top **Auto-Paste** focus restoration (`clip.FocusRestorer` with Windows/macOS adapters), keeping **Main Panel** and **Preview Panel** visible on Apply, recapturing focus on app switch while pinned, and safely falling back to copy-only if focus cannot be restored (#21).
- `clip.FileAccess` domain port keeping `internal/domain/clip` free of direct host filesystem imports for future Web/remote portability.
- Architecture dependency-boundary test (`internal/domain/clip/deps_test.go`) and NSGo v0.7.0 gotchas reference (`docs/agents/nsgo-gotchas.md`).
- Project `README.md` with split platform badges linked to the latest release.

### Changed
- Classified copied local image files (`.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.bmp`, `.svg`, `.heic`, `.heif`, `.avif`, `.tiff`, `.tif`, `.ico`) as `Image` **Clips** by reference with no local 10 MiB limit, full local preview and **OCR Text**, `WriteFiles` write-back (falling back to cached media `WriteImage`), and **Sync Snapshot** file-path fallback preserving original extensions within the 10 MiB sync upload cap (#20).
- Visually distinguished left-list `Image` **OCR Text** with reduced opacity, left-to-right fade-out gradient mask, and a right-aligned `ScanText` icon; unified the right-side OCR card icon to `ScanText` (#23).
- Adopted NSGo's floating overlay scrollbar theme across **Main Panel**, **Preview Panel**, and Settings; aligned list row edges (`8pt`) with the search bar; moved **Restore window** to the bottom-left footer beside Always on Top as a `RotateCcwSquare` icon button with updated tooltip (`还原窗口默认尺寸和位置`); trimmed leading `共` from Simplified Chinese **Clip** counts (#24).
- Polished the Settings window: aligned the heading with `12pt` horizontal padding, moved Reset Default left of the shortcut recorder as a conditional `RotateCcw` icon button, removed transient success status lines and unused locale keys, and increased section spacing to `20pt` (#26).
- Switched app and tray icons to E2 and optimized CI to skip docs/meta-only changes and cancel superseded runs on `main`.

### Fixed
- Set `LSUIElement` in macOS `Info.plist` to keep GoPaste out of the Dock and kept **Main Panel** at `WindowLevelFloating` while shown on macOS so it floats above active apps like Finder (#22).
- Fixed **Main Panel** position resetting after dragging and opening/closing **Preview Panel**, eliminated violent move/resize flicker when dragging after clicking **Restore window**, stopped tray open + resize without drag from overwriting remembered hotkey coordinates, and prevented tray → hide → hotkey reopen from flashing at the bottom-right corner (#22).
- Truncated metadata Name and Path rows to a single line with explicit `EllipsizeTail` and full-text hover tooltips, and disabled window drag across all metadata value rows (`Kind`, `Source`, `Time`, `Sync`, `Name`, `Size`, `Format`, `Duration`, `Path`) so text can be drag-selected consistently (#25).

## [0.2.0] - 2026-12-27

### Added
- Rounded app and tray icons.
- OS-extracted source application icons (`clip.AppIcon`) across Clip History rows and the Main Panel detail header (persisted locally via `SourceID`, omitted when unavailable).
- Scrollable Clip History top/bottom dynamic transparent fade mask.
- Default-collapsed toggle for OCR Text cards in both the Main Panel detail view and the Preview Panel, preserving expand state across async OCR refreshes.
- Uniform `Sync` metadata row showing last sync time and manual source upload action (hidden when disconnected).
- Independent tray left-click behavior opening the Main Panel at the display bottom-right corner and toggling hide on repeat clicks.
- `macos_x64` release build artifact in `.github/workflows/release.yml` alongside `macos_arm64` and `windows_x64`.

### Changed
- Unified Main Panel detail metadata row styling, enlarged image/video preview width (with `MaxHeight`), moved `Restore window` button to the detail header with updated copy and tooltip, and hid the footer sync button when disconnected.
- Reorganized project layout to `cmd/gopaste/` and `internal/locales/`, decoupled UI adapters with `clip.SyncClient` and compile-time port assertions, and split UI modules by responsibility.
- Upgraded GitHub Actions workflow steps to latest major versions and forwarded `CLI_ARGS` in `Taskfile.yml` `dev` task.

### Fixed
- Fixed Windows 11 Acrylic turning opaque on the Main Panel by using `ShowAt` placement with size-only `SetFrame(Move: false)` (preserving macOS `NSPanel` behavior).
- Resolved generic `"Electron"` source application names on Windows (such as GitHub Desktop) using the executable's `ProductName` version resource.

## [0.1.0] - 2026-12-26

### Added
- Multimodal clipboard capture for text, links, colors (with swatch preview and multi-format conversion copy), images, videos, audio, and local files, persisted locally in `bbolt`.
- Floating main panel with sidebar/detail shell, 8-direction resize and persisted window geometry/position, restore button, pin/delete/clear management, and drag-and-drop reordering.
- Fuzzy search (`sahilm/fuzzy`), kind filters, and IME-friendly search focus flow.
- Cross-platform Auto-Paste with graceful fallback and macOS accessibility permission guidance.
- Built-in Preview Panel (`Space`) with image zoom, file drag-out, Save As, audio playback, and system Quick Look integration.
- Native offline asynchronous OCR with CJK text cleanup, searchable OCR text, and opt-in Live Text overlay selection on image previews.
- GitHub private repository sync using Device Flow authorization, incremental snapshots (10 MiB manual source upload limit), custom repository name creation, optional passphrase encryption with clear enable/disable/reset transitions, and rate-limit handling.
- Settings window for global shortcut recording, retention policy (`Max items` / `Max days`), launch at login, danger-zone clear all, and an app version footer sourced from `core.App().Version`.
- Release engineering baseline: `nsgo.yaml` single-source versioning, `windows.portable: true` portable executable packaging, `cmd/releasecheck` validation/extractor CLI, and GitHub Actions CI & dual-platform tag release workflows.

[Unreleased]: https://github.com/iamyoki/gopaste/compare/v0.3.2...HEAD
[0.3.2]: https://github.com/iamyoki/gopaste/compare/v0.3.1...v0.3.2
[0.3.1]: https://github.com/iamyoki/gopaste/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/iamyoki/gopaste/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/iamyoki/gopaste/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/iamyoki/gopaste/releases/tag/v0.1.0
