<p align="center">
  <img src="cmd/gopaste/assets/Icon.png" alt="GoPaste logo" width="96" />
</p>

<h1 align="center">GoPaste</h1>

<p align="center">
  A minimalist, local-first desktop clipboard manager for macOS and Windows, built with Go and <a href="https://github.com/nsgo-dev/nsgo">NSGo</a>.
</p>

<p align="center">
  <a href="https://github.com/iamyoki/gopaste/releases/latest"><img src="https://img.shields.io/github/v/release/iamyoki/gopaste?color=2da44e" alt="Latest release" /></a>
  <img src="https://img.shields.io/badge/Go-1.27.5-00ADD8?logo=go&logoColor=white" alt="Go 1.27.5" />
  <a href="https://github.com/iamyoki/gopaste/releases/latest"><img src="https://img.shields.io/badge/macOS-arm64%20%7C%20x64-6e7681?logo=apple&logoColor=white" alt="macOS arm64 | x64" /></a>
  <a href="https://github.com/iamyoki/gopaste/releases/latest"><img src="https://img.shields.io/badge/Windows-x64%20%7C%20arm64-0078D4" alt="Windows x64 | arm64" /></a>
</p>

<p align="center">
    Efficient UX / Native / No Webview / Local / Github Sync
</p>

## Features

- **Multimodal capture** — Records `Text`, `Link`, `Color` (with swatch preview and format conversion copy), `Image`, `Video`, `Audio`, and `File` Clips into local `bbolt` storage while skipping sensitive clipboard items.
- **Floating Main Panel** — Sidebar/detail layout (**Standard Mode**) with OS-extracted source app icons, fuzzy search, kind filters, scroll-edge fade, IME-friendly focus handling, 8-direction resize with session-scoped window geometry (resets on restart), one-click `Restore window`, and opt-in **Show near text cursor** placement on shortcut (live-size screen-edge avoidance with mouse-pointer fallback). Also includes an optional **Minimal Mode**: a compact frameless transparent dial list without the detail pane (preserving `Space` preview, hidden-until-typing search, and reused kind filters), switchable from Settings → Interaction, the system tray, the Standard Mode More menu, or the Minimal Mode right-click menu.
- **Apply** — Applies the selected Clip to paste: writes it back to the System Clipboard and pastes it directly into the previously active app, falling back to copy-only when needed (with optional elevated-app notices on Windows).
- **Built-in Preview Panel** — Press `Space` (or click media) to zoom images, play videos (full-height container with failure fallback and external player open), drag files out, save copies, play audio, open system Quick Look, and inspect collapsible OCR results.
- **Offline OCR & Live Text** — Asynchronous native OCR (Apple Vision on macOS, Windows OCR on Windows) extracts searchable text from images and powers opt-in cross-line Live Text selection in the Preview Panel.
- **Optional GitHub Sync** — Syncs a **Sync Snapshot** to one user-selected private GitHub repository authorized with a fine-grained GitHub Authorization limited to that repository, using incremental Git commits with periodic orphan compaction, hash-first zero-read media reuse, no-op push skipping, optional passphrase encryption, per-Clip manual upload status for `Video`/`Audio`/`File` Clips, and a `10 MiB` manual source-file upload limit.
- **Incognito Mode** — Optional session from the More menu that uses a fresh, empty in-memory **Clip History** with zero disk writes (`gopaste.db`, `media/`, `appicons/`, temporary drag-export files) and sync disabled; exits immediately when empty or after confirmation when non-empty, clearing memory on exit. Does not control external apps' System Clipboard history.
- **Data management, retention & localization** — Consolidated Settings → Data section with storage-cap retention defaulting to `200 MB` (`50 MB`–`1 GB` or `Unlimited`, measured over `gopaste.db` + `media/` with automatic compaction; Pinned Clips are exempt), graded Delete options (`1h`, `1d`, `7d`, `30d+`, `All`), an overview of all three on-disk directories with Open folder actions, OS file-type fallback icons for missing/unplayable files (plus local `media/` caching for file-backed `Image` Clips up to `10 MiB`), and English / Simplified Chinese (`en`, `zh-Hans`) catalogs.

## Install

Download the latest build from [GitHub Releases](https://github.com/iamyoki/gopaste/releases/latest):

| Platform | Artifact |
| --- | --- |
| macOS (Apple Silicon) | `gopaste-<version>-macos-arm64.dmg` (plus `.sha256` and `install.sh`) |
| macOS (Intel) | `gopaste-<version>-macos-x64.dmg` (plus `.sha256`) |
| Windows (x64) | `gopaste-<version>-windows-x64-setup.exe` or portable `gopaste-<version>-windows-x64.exe` (plus `.sha256` and `install.ps1`) |
| Windows (ARM64) | `gopaste-<version>-windows-arm64-setup.exe` or portable `gopaste-<version>-windows-arm64.exe` (plus `.sha256`) |

> [!NOTE]
> GoPaste starts hidden in the menu bar / system tray (with the Dock icon hidden on macOS). On Windows, left-clicking the tray icon opens the **Main Panel** at the bottom-right corner and toggles hide on repeat clicks.

> [!IMPORTANT]
> On macOS, **Apply** (apply to paste) requires Accessibility permission (**Privacy & Security → Accessibility**). Without it, GoPaste still copies the selected Clip and sends a System Notification; a red dot on the More button guides you to Settings → System → Accessibility. The optional **Show near text cursor** setting also reuses this permission and falls back to the mouse pointer when unavailable.

## Keyboard Shortcuts

| Shortcut | Action |
| --- | --- |
| `Ctrl+V` (macOS) / `Alt+V` (Windows) | Toggle **Main Panel** (configurable in Settings; Windows also offers an opt-in **Take over Win+V** switch in Settings → Interaction, leaving elevated windows to Windows) |
| `Enter` | **Apply** selected Clip (apply to paste) |
| `Shift+Enter` | Copy selected Clip only |
| `Space` | Open / close **Preview Panel** when the Clip list has focus (the search field keeps native Space editing) |
| `Esc` | Dismiss dialog, close **Preview Panel**, clear search, or hide **Main Panel** |

## GitHub Sync Configuration

GitHub Sync asks you to choose one private repository and authorize GoPaste with a fine-grained GitHub Authorization limited to that repository (`Contents: Read and write`). The connect flow links directly to GitHub's new-repository page and a prefilled authorization page, then validates that the authorization grants access to exactly one private repository.

> [!TIP]
> Sync is completely optional and stays hidden from the **Main Panel** footer and metadata rows while disconnected. Important events such as Apply failures and connection results are delivered as system notifications.

## Development

### Prerequisites

- **Go `1.27.5`** or later (`nsgo` is pinned via the `tool` directive in `go.mod`).
- **[Task](https://taskfile.dev)** (optional, wraps commands in `Taskfile.yml`).
- macOS builds (`.app` signing and `.dmg` packaging) require macOS tools (`codesign`, `hdiutil`); Windows builds run natively on Windows `x64`.

### Common Commands

```sh
# Start with hot reload
task dev                                # or: go tool nsgo dev ./cmd/gopaste
task dev-automation                     # enable agent UI automation over `go tool nsgo mcp ./cmd/gopaste`

# Common DevTools / debugging flags (forwarded before ./cmd/gopaste)
task dev -- -devtools                   # open browser DevTools (views, state, profiler, test recorder)
task dev -- -panel                      # embed the in-app DevTools debug panel
task dev -- -layout=bounds,grid=8       # overlay layout boxes and grid audit
task dev -- -highlight -fps -trace      # highlight updated views, show FPS monitor, trace commits
task dev -- -profile cpu                # capture runtime profile (cpu, heap, or trace)
task dev -- -lang zh-Hans               # launch with a specific locale (or pseudo locale: en-XA / ar-XB)

# Check translation catalogs and vet macOS & Windows targets
task check

# Run unit and app integration tests
task test

# Build for the current platform into dist/
task build
```

For NSGo's browser dev server flags (such as `-target web -port 8080 -host 127.0.0.1 -open=false`):

> [!NOTE]
> GoPaste currently targets macOS and Windows desktops only. Passing `-target web` fails to compile at present because `go.etcd.io/bbolt` does not support `js/wasm`. Use `-devtools` above to inspect the running desktop app in a browser instead.

You can also validate a release tag against `cmd/gopaste/nsgo.yaml` and `CHANGELOG.md`:

```sh
task release-check -- -tag vX.Y.Z
```

## Architecture

GoPaste follows a single-context lightweight dependency-inversion layout:

```text
cmd/
  gopaste/           Composition root (main.go), nsgo.yaml, assets, app tests
  releasecheck/      Release tag & changelog validator CLI
internal/
  domain/clip/       Pure Go core: models, rules, Service, and port interfaces
  storage/bbolt/     Local bbolt persistence (history, tombstones, media, settings, compaction)
  storage/memory/    Zero-disk in-memory Store & MediaStore for Incognito Mode
  sync/github/       GitHub fine-grained authorization and incremental snapshot sync
  platform/          OS-native OCR, Apply (paste synthesis), focus restore, caret locator, clipboard reader, reserved-shortcut takeover (Win+V), app icons, file-type icons, and app name resolution
  ui/                NSGo desktop shell plus scoped clipboard and secrets adapters
  locales/           Translation catalogs (en.yaml, zh-Hans.yaml, catalog_gen.go)
docs/
  adr/               Architecture decision records
  releasing.md       Release workflow and artifact checklist
GLOSSARY.md          Project domain terminology
PRODUCT.md           Product scope, constraints, and MCP inspection notes
DESIGN.md            UI design system and token guide
```

- `internal/domain/clip` has zero dependencies on `nsgo`, `bbolt`, or any outer adapter package.
- `cmd/gopaste/main.go` is the sole composition root wiring concrete adapters into `clip.Service` and `internal/ui`.
- Outer packages do not import each other (except `internal/ui` → `internal/locales` for copy).

> [!NOTE]
> See [`GLOSSARY.md`](GLOSSARY.md) for domain terms and [`docs/adr/`](docs/adr/) for key architecture decisions.
