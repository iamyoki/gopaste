# 发布流程与版本管理

[`cmd/gopaste/nsgo.yaml`](../cmd/gopaste/nsgo.yaml) 的 `version`（SemVer 2.0.0）是唯一版本号来源，与设置页底部 `core.App().Version`、`CHANGELOG.md`、Git Tag（`vX.Y.Z`）和 GitHub Release 保持严格一致。含预发布后缀（`-alpha` / `-beta` / `-rc` 等）的 Tag 会自动标记为 **Pre-release**。

## 标准 4 步闭环（先准备提交，再打 Tag）

1. **准备发版内容**（对 Agent 说「准备发布 `vX.Y.Z`」）：
   - Agent 根据 `git log <上个Tag>..HEAD` 与 commit 引用的 `#issue`，按 Keep a Changelog 1.1.0 起草 `CHANGELOG.md` 的 `## [X.Y.Z] - YYYY-MM-DD` 段落（并更新底部 compare 链接）。
   - 更新 `cmd/gopaste/nsgo.yaml` 的 `version: X.Y.Z`。
   - 运行本地校验：
     ```powershell
     task check
     task test
     task release-check -- -tag vX.Y.Z
     ```
     （等价于直接运行 `go tool nsgo check -target macos,windows ./cmd/gopaste` / `./internal/...` / `./cmd/releasecheck`、`go test -count=1 ./...` 和 `go run ./cmd/releasecheck -tag vX.Y.Z -nsgo cmd/gopaste/nsgo.yaml -changelog CHANGELOG.md`。）
2. **审阅并推送 `main`**：确认 `git diff` 无误后提交并推送：
   ```powershell
   git add cmd/gopaste/nsgo.yaml CHANGELOG.md
   git commit -m "chore(release): prepare vX.Y.Z"
   git push origin main
   ```
3. **打 Tag 触发双端 CI**：
   ```powershell
   git tag vX.Y.Z
   git push origin vX.Y.Z
   ```
   [`.github/workflows/test-and-release.yml`](../.github/workflows/test-and-release.yml) 会先执行 `nsgo check` 与 `ubuntu-latest` / `windows-latest` 测试，通过后再校验 Tag 与 `nsgo.yaml` / `CHANGELOG.md` 一致并截取 Release Notes，随后在 `macos-latest`（先跑一次 macOS 测试）与 `windows-latest` 上并行执行 `nsgo build -release`，最后汇总发布 GitHub Release。
4. **核验 Release**：确认产物与 Release Notes（含自动附加的 `**Full Changelog**` 链接）无误。

## 发版产物

| 平台 | 文件 |
| --- | --- |
| macOS (`macos_arm64`) | `gopaste-<ver>-macos-arm64.dmg`、`.sha256`、`install.sh` |
| macOS (`macos_x64`) | `gopaste-<ver>-macos-x64.dmg`、`.sha256` |
| Windows (`windows_x64`) | `gopaste-<ver>-windows-x64-setup.exe`、`.sha256`、便携版 `gopaste-<ver>-windows-x64.exe`、`.sha256`、`install.ps1` |
| Windows (`windows_arm64`) | `gopaste-<ver>-windows-arm64-setup.exe`、`.sha256`、便携版 `gopaste-<ver>-windows-arm64.exe`、`.sha256` |

## 可选后续：NSGo 签名应用内自动更新

本期采用零密钥发版；后续如需启用自更新，增量接入 3 步：

- 运行 `go tool nsgo keygen -hybrid`，公钥写入 `cmd/gopaste/nsgo.yaml` `updates.key`，私钥存入 GitHub Secret `NSGO_UPDATES_KEY`。
- 在 `release.yml` 中用 `nsgo sign updates` 合并双端签名清单 `nsgo-update.yaml`，上传前执行 `nsgo publish preflight updates -json`。
- 在 `internal/ui/settings.go` 中接入 NSGo `updater` API（`CapabilityOf` / `Status` / `Check`）。
