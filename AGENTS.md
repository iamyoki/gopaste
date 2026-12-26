## Agent skills

### Issue tracker

Issues live in GitHub Issues at `iamyoki/gopaste`, managed with the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

The five canonical triage labels use their default names. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context layout (`GLOSSARY.md` + `docs/adr/`). See `docs/agents/domain.md`.

### Project layout

All executables live under `cmd/` (`cmd/gopaste/` holds the NSGo desktop app, `nsgo.yaml`, and app integration tests; `cmd/releasecheck/` holds the release validator). Translation catalogs live in `internal/locales/`, and root `Taskfile.yml` wraps common commands (`task dev`, `task check`, `task test`, `task build`, `task release-check`). See `docs/adr/0004-cmd-gopaste-layout.md`.

### Architecture & dependency rules

GoPaste uses a single-context lightweight DIP layout (see `docs/adr/0001-lightweight-dip-architecture.md`):

- `internal/domain/clip`: pure Go core (models, rules, `Service`, and port interfaces in `ports.go`). Must not import `nsgo`, `bbolt`, or any outer adapter package.
- `cmd/gopaste/main.go`: sole composition root; instantiates concrete adapters and injects them into `clip.Service` and `internal/ui`.
- Outer packages must not import each other (except `internal/ui` → `internal/locales` for copy):
  - `internal/storage/bbolt`: implements `clip.Store`, `clip.TombstoneStore`, `clip.MediaStore`, `clip.MediaLookup`, `clip.SettingsStore`.
  - `internal/sync/github`: implements `clip.Syncer`, `clip.SyncClient`, `clip.SnapshotSyncer`.
  - `internal/platform`: OS-native adapters implementing `clip.OCR`, `clip.StructuredOCR`, `clip.Paster`.
  - `internal/ui`: NSGo desktop shell plus NSGo-scoped adapters `ScopeClipboard` (`clip.Clipboard`) and `ScopeSecrets` (`clip.Secrets`). Declare compile-time `var _ clip.<Port> = ...` checks beside each adapter implementation.
- `internal/ui/` file grouping (flat package, prefixed by responsibility): `app.go` (shell/lifecycle/shortcuts), `history.go` (Clip History actions), `panel_views.go` (Main Panel views), `format.go` (pure formatters), `resize.go` (8-way resize & frame tracking), `sync_controller.go` / `sync_views.go` / `secrets.go` (Sync Snapshot), `preview.go` / `preview_audio.go` / `live_text.go` (Preview Panel & Live Text), `shared.go` (cross-view helpers), `clipboard.go`, `ocr.go`, `media.go`, `autopaste.go`, `settings.go`, `color.go`, `platform_defaults.go`, `icons.go`.

### Releases

`cmd/gopaste/nsgo.yaml` `version` is the single source of truth; follow `docs/releasing.md` (prepare the `CHANGELOG.md` + `cmd/gopaste/nsgo.yaml` commit before pushing the `vX.Y.Z` tag).
