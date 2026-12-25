## Agent skills

### Issue tracker

Issues live in GitHub Issues at `iamyoki/gopaste`, managed with the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

The five canonical triage labels use their default names. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context layout (`GLOSSARY.md` + `docs/adr/`). See `docs/agents/domain.md`.

### Milestones & Releases

- Use GitHub Milestones (`vX.Y.Z`) to group each release's Spec and child issues; see `docs/agents/issue-tracker.md`.
- `nsgo.yaml` `version` is the single source of truth; follow `docs/releasing.md` (prepare `CHANGELOG.md` + `nsgo.yaml` commit before pushing the `vX.Y.Z` tag).
