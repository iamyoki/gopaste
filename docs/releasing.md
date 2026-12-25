# 发布流程与版本管理指南

GoPaste 以 [`nsgo.yaml`](../nsgo.yaml) 的 `version` 字段作为**唯一版本号真相源**（Single Source of Truth），所有发布产物、应用内展示版本、`CHANGELOG.md`、Git Tag 与 GitHub Release 均严格与其对齐。

## 单一真相源

| 位置 | 来源 / 规则 |
| --- | --- |
| `nsgo.yaml` `version` | 唯一真相源，遵循 [SemVer 2.0.0](https://semver.org/spec/v2.0.0.html)（`X.Y.Z` 或 `X.Y.Z-alpha.1` / `-beta.1` / `-rc.1`） |
| 应用内设置页底部 | 构建时由 NSGo 自动注入 `core.App().Version`（开发构建显示 `(dev)` 后缀，发布构建显示 `GoPaste vX.Y.Z`） |
| `CHANGELOG.md` | 遵循 [Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/)，由 Agent 起草 + 维护者审阅定稿 |
| Git Tag | `v<nsgo.yaml.version>`，作为触发发版 CI 的唯一开关 |
| GitHub Release | 由 `.github/workflows/release.yml` 自动校验、打包并截取对应 `CHANGELOG.md` 段落发布；含预发布后缀（`-alpha` / `-beta` / `-rc` 等）时自动标记为 **Pre-release** |

## 完整发布闭环（注意顺序：先准备提交，再打 Tag）

**不要先推 Tag 再写 Changelog。** CI 会在检测到 `v*.*.*` Tag 时立即强校验 `Tag == v<nsgo.yaml.version>` 且 `CHANGELOG.md` 中已存在对应的非空版本段落。

标准 5 步闭环如下：

1. **开发与 Milestone 收口**
   - 每个计划版本对应一个 GitHub Milestone（如 `v0.2.0`），将 Spec 与子工单归入该 Milestone。
   - 日常 push 到 `main` 或提 PR 时，[`.github/workflows/ci.yml`](../.github/workflows/ci.yml) 自动执行跨端检查（`macos_arm64,windows_x64`）和双端测试。
   - 开发期间无需修改 `nsgo.yaml` 的版本号。

2. **发版准备 Commit（Agent 起草 + 人工确认）**
   - Milestone 下工单关闭后，向 Agent 发出指令（例如）：
     > 「准备发布 `v0.2.0`：读取上个 Tag 到 HEAD 的提交记录和 Milestone 下已关闭的工单，起草 `CHANGELOG.md` 并更新 `nsgo.yaml`，跑完校验后等我确认再提交并推 Tag。」
   - Agent 会执行：
     - 汇总上个 Tag → `HEAD` 的 `git log` 与已关闭工单，去除开发过程噪音，整理面向用户的 `## [X.Y.Z] - YYYY-MM-DD` 段落写入 `CHANGELOG.md`（并更新底部 compare 链接）；
     - 更新 `nsgo.yaml` 的 `version: X.Y.Z`；
     - 运行本地校验：
       ```powershell
       go tool nsgo check -target macos_arm64,windows_x64
       go test -count=1 ./...
       go run ./cmd/releasecheck -tag vX.Y.Z -nsgo nsgo.yaml -changelog CHANGELOG.md
       ```
   - 维护者审阅 `git diff` 确认措辞与版本号无误。

3. **提交并合入 `main`**
   ```powershell
   git add nsgo.yaml CHANGELOG.md
   git commit -m "chore(release): prepare vX.Y.Z"
   git push origin main
   ```

4. **打 Tag 并推送（触发自动打包与发布）**
   ```powershell
   git tag vX.Y.Z
   git push origin vX.Y.Z
   ```
   - [`.github/workflows/release.yml`](../.github/workflows/release.yml) 自动执行：
     1. `validate`：运行 `cmd/releasecheck`，强校验 Tag 与 `nsgo.yaml` 一致、提取 `CHANGELOG.md` 对应段落并附加 `**Full Changelog**` 对比链接、识别是否为 Pre-release；
     2. `build`：在 `macos-latest` 和 `windows-latest` 上使用 `nsgo-dev/setup-nsgo@v1`（`version: go.mod`）运行 `nsgo check`、`go test -count=1 ./...` 和 `nsgo build -release -release-notes release-notes.md`；
     3. `publish`：汇总双端产物并自动创建 GitHub Release。

5. **收尾**
   - 检查 GitHub Release 页面上的产物与 Release Notes。
   - 关闭对应的 GitHub Milestone（`vX.Y.Z`）。

## 发版产物

| 平台 | 文件 | 说明 |
| --- | --- | --- |
| macOS (`macos_arm64`) | `gopaste-<ver>-macos-arm64.dmg` | 拖拽安装磁盘镜像 |
| macOS | `gopaste-<ver>-macos-arm64.dmg.sha256` | SHA-256 校验文件 |
| macOS | `install.sh` | 一键安装脚本（含 checksum 校验） |
| Windows (`windows_x64`) | `gopaste-<ver>-windows-x64-setup.exe` | 标准用户安装程序 |
| Windows | `gopaste-<ver>-windows-x64-setup.exe.sha256` | 安装包 SHA-256 校验文件 |
| Windows | `gopaste-<ver>-windows-x64.exe` | 单文件绿色便携版（`windows.portable: true`） |
| Windows | `gopaste-<ver>-windows-x64.exe.sha256` | 便携版 SHA-256 校验文件 |
| Windows | `install.ps1` | PowerShell 一键安装脚本（含 checksum 校验） |

## 后续可选扩展：接入 NSGo 签名应用内自动更新

本期采用零密钥发版方案。后续如需接入 NSGo 原生签名自更新（`nsgo-update.yaml`），可按以下增量步骤启用：

1. 本地生成混合签名密钥对：
   ```powershell
   go tool nsgo keygen -hybrid
   ```
   - 将**公钥**写入 `nsgo.yaml` 的 `updates.key` 并提交到仓库；
   - 将**私钥**存入 GitHub Repository Secret `NSGO_UPDATES_KEY`。
2. 在 `.github/workflows/release.yml` 的 `build` / `publish` 阶段传入 `NSGO_UPDATES_KEY`：
   - 收集双端安装包后使用 `nsgo sign updates` 合并生成统一签名的 `nsgo-update.yaml`；
   - 上传前运行 `nsgo publish preflight updates -json` 强校验签名、大小、URL 与 SHA-256；
   - 将 `nsgo-update.yaml`（以及必要时的 `appcast-*.xml`）一并上传至 GitHub Release。
3. 在 `internal/ui/settings.go` 中接入 NSGo `updater` API（`updater.CapabilityOf`、`updater.Status`、`updater.Check`），提供「检查更新」按钮与更新状态反馈。
