# Place Desktop App Entry Point Under `cmd/gopaste/` and Catalogs Under `internal/locales/`

GoPaste keeps the desktop NSGo app (`main.go`, `nsgo.yaml`, and its `package main` integration tests) under `cmd/gopaste/`, places generated translation catalogs in `internal/locales/`, and exposes root-level workflows via `Taskfile.yml`. Because NSGo v0.7.0 strictly decodes `nsgo.yaml` without a `build.main` field and always runs `go build .` inside the directory containing `nsgo.yaml`, the manifest must move alongside `main.go` and explicitly resolve `i18n.dir: ../../internal/locales` and `build.output: ../../dist`. We chose this over NSGo's default root-level layout so every executable (including future CLI/Agent binaries noted in ADR 0001) lives symmetrically under `cmd/` while the repository root stays limited to module-level files.

## Considered Options

- **Keep `main.go` and `nsgo.yaml` at root (NSGo default)**: Rejected because it leaves the primary executable asymmetric with `cmd/releasecheck` and future `cmd/` binaries, and keeps app test files cluttering the root directory.
- **Move only `main.go` to `cmd/gopaste/` while keeping `nsgo.yaml` at root**: Rejected because NSGo v0.7.0 requires `nsgo.yaml` and `package main` in the same directory.
- **Split app wiring into `internal/app` with per-OS entry points**: Rejected because GoPaste shares a single cross-platform NSGo shell (`main.go` is ~98 lines); keeping composition and `package main` tests together in `cmd/gopaste/` avoids unnecessary indirection.
- **Place catalogs in `cmd/gopaste/locales/`**: Rejected because `internal/ui` imports the generated catalog package, and packages under `internal/` should not depend on `cmd/`.

## Consequences

- `cmd/gopaste/nsgo.yaml` sets `i18n.dir: ../../internal/locales` and `build.output: ../../dist` because NSGo resolves both paths relative to `nsgo.yaml`, not the module root; future desktop assets or resources (`assets/`, `resources/`) belong under `cmd/gopaste/`.
- Because `nsgo check ./cmd/gopaste` only runs `go vet ./...` inside `cmd/gopaste/`, `Taskfile.yml` and CI explicitly check `./cmd/gopaste`, `./internal/...`, and `./cmd/releasecheck`.
- CI workflows (`.github/workflows/test.yml` and `.github/workflows/release.yml`) invoke `go tool nsgo` / `nsgo` / `go test` / `go run ./cmd/releasecheck` directly without requiring `go-task` on runners, while `Taskfile.yml` provides the ergonomic root entry point for local development.
