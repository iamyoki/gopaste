# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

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

[Unreleased]: https://github.com/iamyoki/gopaste/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/iamyoki/gopaste/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/iamyoki/gopaste/releases/tag/v0.1.0
