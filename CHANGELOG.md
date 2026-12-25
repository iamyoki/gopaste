# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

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

[Unreleased]: https://github.com/iamyoki/gopaste/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/iamyoki/gopaste/releases/tag/v0.1.0
