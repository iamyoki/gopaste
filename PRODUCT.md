# Product

<!-- impeccable:product-schema 1 -->

## Platform

adaptive

## Users

- 主要用户：开发者、设计师等高频使用剪贴板与快捷键的桌面效率用户，日常需要在多个应用之间频繁复制和复用代码、链接、色值、截图与文件。
- 典型场景：在编码、设计、写作或排查问题时，希望不离开当前工作流（不切出鼠标找窗口），用快捷键快速唤出、检索、预览并把历史内容直接贴回原应用。

## Product Purpose

GoPaste 是一个面向 macOS 与 Windows 的极简、本地优先桌面剪贴板管理工具（基于 Go 与 NSGo 构建），驻留菜单栏 / 系统托盘，安静捕获日常复制内容并写入本地数据库，在需要时通过全局热键即时检索、预览和复用，以“低打扰、快回贴、高隐私克制”为成功标准。

## Positioning

- **极简本地优先与隐私克制**：全部 **Clip History** 默认保存在本地 `bbolt` 数据库中，自动跳过 **Sensitive Clip**；云端同步（**Sync Snapshot**）完全可选，仅支持用户自有 GitHub 私有仓库（OAuth Device Flow + 可选口令加密），未连接时在界面中完全隐藏相关入口与元数据行。
- **键盘优先与低打扰常驻**：平时隐藏于菜单栏 / 系统托盘（macOS 隐藏 Dock 图标），通过热键唤出，支持模糊搜索、**Auto-Paste**、**Preview Panel** 与异步离线 OCR，尽量不打断心流。
- **跨 macOS 与 Windows 的一致核心体验 + 原生能力复用**：核心交互与数据规则统一，同时复用各平台原生能力（Apple Vision / Windows OCR、来源应用图标提取、全局热键、窗口行为与 Quick Look）。

## Operating Context

- 目标平台：macOS（`macos_arm64` / `macos_x64`）与 Windows（`windows_x64`）原生桌面环境（非 Web 应用，无浏览器 DOM）。
- 运行方式：
  - 启动后默认隐藏于菜单栏 / 系统托盘（Windows 左键点击托盘图标在右下角切换显隐）。
  - 默认全局快捷键：macOS `Ctrl+V`、Windows `Alt+V`（可在设置中自定义）；面板内支持 `Enter`（**Auto-Paste**）、`Shift+Enter`（仅复制）、`Space`（开关 **Preview Panel**，输入或 IME 组词时让位）、`Esc`（逐级关闭弹窗 / **Preview Panel** / 清空搜索 / 隐藏 **Main Panel**）。
- 本地化：内置 `en` 与 `zh-Hans` 语言包（`internal/locales/`），支持 `en-XA` / `ar-XB` 伪本地化测试。

## Capabilities and Constraints

- **多模态捕获与留存**：支持 `Text`、`Link`、`Color`（含色块预览与格式转换复制）、`Image`、`Video`、`Audio`、`File` 等 **Clip Kind**；默认滚动留存上限为 `200` 条 **Clip** / `30` 天（可在设置中调整或设为无限制），**Pinned Clip** 免于自动淘汰和一键清空。
- **核心界面与能力**：
  - **Main Panel**：侧栏 / 详情结构，含来源应用图标、模糊搜索、类别筛选、滚动边缘渐隐、IME 友好焦点处理、8 向缩放与窗口几何持久化、一键恢复窗口。
  - **Preview Panel**：图片缩放、文件拖出、另存副本、音频播放、系统 Quick Look、可折叠 **OCR Text** 区域与可选跨行 **Live Text** 框选。
  - **Sync Snapshot**（可选）：GitHub 私有仓库加密快照同步，手动源文件上传上限 `10 MiB`。
- **技术与平台约束**：
  - 技术栈：`Go 1.27.5` + `NSGo`（`cmd/gopaste/nsgo.yaml` 为版本唯一来源，`single_instance: strict`，因 `bbolt` 独占锁与 `js/wasm` 不兼容性不支持 `-target web`）。
  - macOS **Auto-Paste** 依赖辅助功能权限（`Privacy & Security → Accessibility`）；未授权时降级为仅复制并提示跳转系统设置。
  - 领域术语必须遵循 `GLOSSARY.md`（使用 **System Clipboard**、**Clip**、**Clip History**、**Clip Kind**、**Pinned Clip**、**Sensitive Clip**、**Auto-Paste**、**Preview Panel**、**Main Panel**、**Live Text**、**OCR Text**、**Sync Snapshot**）。
- **运行时 UI 检查与验证约束（NSGo MCP）**：
  - 本项目为 NSGo 原生桌面应用，**没有 Web DOM / 页面 URL**，不要调用 `browser_*` 或 `impeccable shot` 对其截图。
  - 使用 `task dev-automation`（即 `go tool nsgo dev -automation ./cmd/gopaste`）配合 `go tool nsgo mcp ./cmd/gopaste` 检查运行中界面：
    - 调 `snapshot` 时传 `bounds: true` 获取精确逻辑点坐标框（默认不含坐标）；
    - **Main Panel** 与 **Preview Panel** 启动时默认隐藏，且 `windows` 可能将隐藏的 **Preview Panel** 标为 `default: true`（直接截图会得到纯黑图），因此调 `screenshot` 前需先确认窗口已唤出并**显式指定可见的 `window` ID**；
    - 因 `single_instance: strict`，若未检测到 `cmd/gopaste/.nsgo/automation.yaml`，不要擅自启动会顶掉用户当前运行中窗口的新实例（先询问用户）。
  - 如需核对单个节点的完整运行时 `Style`、`Box`（`margin`/`border`/`padding`）、组件名或源码行号，配合 `task dev-automation -- -devtools` 的浏览器 Elements 面板与 `internal/ui/*.go` 源码查看。
- **尚未决定的事项**：无公开设计系统文档（`DESIGN.md` 尚未生成）。

## Brand Commitments

- 产品名称：`GoPaste`。
- 现有图标资产：`cmd/gopaste/assets/Icon.png`、`cmd/gopaste/assets/IconWindows.png`、`internal/ui/tray_icon.png`。
- 领域用语约束：严格使用 `GLOSSARY.md` 定义的术语。
- 界面文案：同时维护 `en` 与 `zh-Hans`（`internal/locales/en.yaml`、`internal/locales/zh-Hans.yaml`）。

## Evidence on Hand

- 仓库文档与定义：`README.md`、`GLOSSARY.md`、`docs/adr/`（架构、GitHub Device Flow 与快照同步、原生 OCR 与内置预览面板、目录结构）、`cmd/gopaste/nsgo.yaml`、`Taskfile.yml`。
- 代码与资源：`internal/ui/`（NSGo 桌面界面）、`internal/locales/`、`cmd/gopaste/assets/`。
- **不包含 / 禁止编造**：仓库中无用户评价、基准跑分、定价方案、订阅计划或营销站点数据，后续设计工作不得虚构此类内容。

## Product Principles

1. **安静驻留，即时可用**：默认退居托盘/菜单栏，唤出、检索与回贴的每一步都以减少打断和按键次数为先。
2. **本地优先，隐私克制**：敏感内容默认不落库；可选功能（如云同步）在未启用时保持界面零存在感。
3. **键盘完整可达**：核心浏览、筛选、预览、复制、粘贴与关闭链路均可纯键盘高效完成，并妥善兼容 IME 组词。
4. **一致体验，尊重原生**：跨 macOS 与 Windows 保持清晰统一的产品结构，同时不违背各操作系统的原生能力与权限边界。

## Accessibility & Inclusion

- 键盘优先操作与清晰焦点流转（`Esc` 分层退出，`Space` 在输入框与 IME 组词态下让位）。
- 完整支持 `en` 与 `zh-Hans` 双语界面，并保留 `en-XA` / `ar-XB` 伪本地化检测能力以防文本截断或漏翻。
- 对 macOS 辅助功能权限缺失提供温和降级（保留复制并附带系统设置指引）。
