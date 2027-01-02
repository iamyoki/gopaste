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
</p>

<p align="center">
  <a href="https://github.com/iamyoki/gopaste/releases/download/v0.10.3/gopaste-0.10.3-macos-arm64.dmg"><img src="docs/assets/download-macos-arm64.svg" alt="Download GoPaste for macOS Apple Silicon (arm64)" width="180" /></a>&nbsp;<a href="https://github.com/iamyoki/gopaste/releases/download/v0.10.3/gopaste-0.10.3-macos-x64.dmg"><img src="docs/assets/download-macos-x64.svg" alt="Download GoPaste for macOS Intel (x64)" width="180" /></a>&nbsp;<a href="https://github.com/iamyoki/gopaste/releases/download/v0.10.3/gopaste-0.10.3-windows-x64-setup.exe"><img src="docs/assets/download-windows-x64.svg" alt="Download GoPaste for Windows x64" width="180" /></a>&nbsp;<a href="https://github.com/iamyoki/gopaste/releases/download/v0.10.3/gopaste-0.10.3-windows-arm64-setup.exe"><img src="docs/assets/download-windows-arm64.svg" alt="Download GoPaste for Windows ARM64" width="180" /></a>
</p>

<p align="center">
  <sub>Native · No Webview · Local-first · Optional GitHub Sync · <a href="https://github.com/iamyoki/gopaste/releases/latest">Portable builds &amp; SHA-256</a></sub>
</p>

## Preview

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/assets/main-panel-light.png" alt="GoPaste Main Panel (Light)" width="100%" /><br />
      <sub><b>Main Panel · Light</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/assets/main-panel-dark.png" alt="GoPaste Main Panel (Dark)" width="100%" /><br />
      <sub><b>Main Panel · Dark</b></sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/assets/minimal-mode-light.png" alt="GoPaste Minimal Mode (Light)" width="78%" /><br />
      <sub><b>Minimal Mode · Light</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/assets/minimal-mode-dark.png" alt="GoPaste Minimal Mode (Dark)" width="78%" /><br />
      <sub><b>Minimal Mode · Dark</b></sub>
    </td>
  </tr>
</table>

<details>
  <summary><b>Design System</b></summary>
  <br />
  <p align="center">
    <img src="docs/assets/foundations.png" alt="GoPaste Design System Foundations" width="100%" />
  </p>
  <p align="center"><sub>Extracted directly from <code>internal/ui/tokens.go</code> and <code>nsgo@v0.8.0</code> — see <a href="DESIGN.md">DESIGN.md</a>.</sub></p>
</details>

## Features

- **Standard & Minimal Mode** — Switch between a full sidebar/detail workbench and a borderless floating dial list.
- **Take over `Win+V` (Windows)** — Optionally replace system clipboard history; press `Enter` to Apply straight back.
- **Cursor or fixed placement** — Summon near the text cursor (with edge avoidance) or keep a fixed position.
- **Offline OCR & Live Text** — Native on-device OCR (Apple Vision / Windows OCR) with selectable image overlays.
- **Weighted fuzzy search** — Fast fuzzy ranking across text, OCR content, and clip kinds.
- **Space Quick Preview** — Zoom images, play video/audio, or open system Quick Look.
- **Drag & drop** — Drag images and files directly out into other apps.
- **Always on top & continuous paste** — Pin the panel above windows and keep it focused for rapid pastes.
- **Incognito Mode** — Isolated in-memory session with zero disk writes; cleared instantly on exit.
- **Free GitHub Sync** — Optional multi-device sync via your own private GitHub repository, with optional encryption.
- **Transparent local storage** — 100% local by default; every data directory is listed with one-click open.
- **7 Clip Kinds** — Text, Link, Color (`HEX`/`RGB`/`HSL`), Image, Video, Audio, and File (`en` / `zh-Hans`).

## Install

Direct downloads for **`v0.10.3`** ([all release assets](https://github.com/iamyoki/gopaste/releases/latest)):

| Platform | Download | Notes |
| --- | --- | --- |
| macOS (Apple Silicon) | [`gopaste-0.10.3-macos-arm64.dmg`](https://github.com/iamyoki/gopaste/releases/download/v0.10.3/gopaste-0.10.3-macos-arm64.dmg) | Also ships `.sha256` & `install.sh` |
| macOS (Intel) | [`gopaste-0.10.3-macos-x64.dmg`](https://github.com/iamyoki/gopaste/releases/download/v0.10.3/gopaste-0.10.3-macos-x64.dmg) | Also ships `.sha256` |
| Windows (x64) | [`setup.exe`](https://github.com/iamyoki/gopaste/releases/download/v0.10.3/gopaste-0.10.3-windows-x64-setup.exe) · [portable `.exe`](https://github.com/iamyoki/gopaste/releases/download/v0.10.3/gopaste-0.10.3-windows-x64.exe) | Also ships `.sha256` & `install.ps1` |
| Windows (ARM64) | [`setup.exe`](https://github.com/iamyoki/gopaste/releases/download/v0.10.3/gopaste-0.10.3-windows-arm64-setup.exe) · [portable `.exe`](https://github.com/iamyoki/gopaste/releases/download/v0.10.3/gopaste-0.10.3-windows-arm64.exe) | Also ships `.sha256` |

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
