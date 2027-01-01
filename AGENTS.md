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

Single-context lightweight DIP (see `docs/adr/0001-lightweight-dip-architecture.md`), enforced by `internal/domain/clip/deps_test.go`:

- `internal/domain/clip`: pure Go core; keep it free of `os`, `os/exec`, `net/http`, `nsgo`, `bbolt`, and outer packages.
- `cmd/gopaste/main.go`: sole composition root.
- Outer packages (`storage/bbolt`, `storage/memory`, `sync/github`, `platform`, `ui`) must not import each other (except `ui` → `locales`). Declare compile-time `var _ clip.<Port> = ...` checks beside each adapter.
- Editing UI layout, styling, or tokens? Follow `DESIGN.md` and `internal/ui/tokens.go`.
- Modifying NSGo window placement, drag, scrollbars, selection, drag-out, transparent panels, menus, or wheel? Read `docs/agents/nsgo-gotchas.md`.
- Regression/layout/state tests → `nsgotest` (`task test`). Live visual inspection or MCP debugging → `task dev-automation` + `go tool nsgo mcp ./cmd/gopaste`, registering custom tools/resources in `internal/ui/automation.go` (outside `internal/domain/clip`).

### Releases

`cmd/gopaste/nsgo.yaml` `version` is the single source of truth; follow `docs/releasing.md` (prepare the `CHANGELOG.md` + `cmd/gopaste/nsgo.yaml` commit before pushing the `vX.Y.Z` tag).
