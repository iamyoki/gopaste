## Agent skills

### Issue tracker

Issues live in GitHub Issues at `iamyoki/gopaste`, managed with the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

The five canonical triage labels use their default names. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context layout (`GLOSSARY.md` + `docs/adr/`). See `docs/agents/domain.md`.

### Project layout

All executables live under `cmd/` (`cmd/gopaste/` holds the NSGo desktop app, `nsgo.yaml`, and app integration tests; `cmd/releasecheck/` holds the release validator). Translation catalogs live in `internal/locales/`, and root `Taskfile.yml` wraps common commands (`task dev`, `task check`, `task test`, `task build`, `task release-check`). See `docs/adr/0004-cmd-gopaste-layout.md`.

### Releases

`cmd/gopaste/nsgo.yaml` `version` is the single source of truth; follow `docs/releasing.md` (prepare the `CHANGELOG.md` + `cmd/gopaste/nsgo.yaml` commit before pushing the `vX.Y.Z` tag).
