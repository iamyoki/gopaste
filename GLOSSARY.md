# GoPaste

GoPaste 是一个面向 Windows 与 macOS 的极简、本地优先桌面剪贴板工具，用于捕获、检索和复用日常复制内容。

## Language

**System Clipboard**:
操作系统在各个应用程序之间共享的当前剪贴板缓冲区。
_Avoid_: 系统粘贴板、OS 剪贴板、原生剪贴板

**Clip**:
从 **System Clipboard** 捕获并保存在 **Clip History** 中的单条剪贴板记录（中文界面文案使用「剪贴板记录」，不加空格）。
_Avoid_: 片段、item、snippet

**Clip History**:
GoPaste 在本地维护的、受存储上限约束的 **Clip** 集合。
_Avoid_: 剪切板、历史列表、剪贴板仓库

**Clip Kind**:
根据捕获内容或格式为 **Clip** 标注的类别，包括 `Text`、`Link`、`Color`、`Image`、`Video`、`Audio` 与 `File`。
_Avoid_: 类型、分类、格式、type、category

**Pinned Clip**:
被用户显式固定、免于存储上限滚动淘汰与按时间范围删除的 **Clip**（仅在用户确认「删除全部」时一并移除；中文界面文案使用「已置顶记录」）。
_Avoid_: 收藏、置顶项、锁定条目、favorite

**Sensitive Clip**:
带有来源应用敏感或隐藏标记、不应进入 **Clip History** 的 **System Clipboard** 内容。
_Avoid_: 隐私条目、密码记录、secret

**Apply**:
选中 **Clip** 后将其写回 **System Clipboard** 并立即粘贴回此前前台应用的交互动作（即 Apply to paste，应用以粘贴）。
_Avoid_: 自动粘贴、Auto-Paste、直接粘贴、一键粘贴、快速粘贴

**Preview Panel**:
通过空格键或点击媒体内容唤出、用于查看 **Clip** 完整内容与 **OCR Text** 的独立预览浮窗。
_Avoid_: Quick Look 窗口、详情页、预览弹窗

**Main Panel**:
通过全局快捷键或系统托盘图标唤出、用于浏览、搜索与复用 **Clip History** 的主悬浮面板。
_Avoid_: 主窗口、剪贴板弹窗、主浮窗

**Standard Mode**:
**Main Panel** 的默认双栏展示形态，同时呈现 **Clip History** 列表、筛选与搜索栏、底栏及右侧详情区。
_Avoid_: 常规模式、完整模式、双栏模式、默认面板

**Minimal Mode**:
**Main Panel** 的极简悬浮展示形态，隐藏多余界面元素与右侧详情区、仅聚焦 **Clip** 列表，搜索框仅在键入时浮现，并保留 **Preview Panel** 预览能力。
_Avoid_: 精简模式、紧凑模式、迷你模式、极简面板

**Reserved Shortcut**:
由操作系统占用、无法通过常规全局快捷键注册接口占用的快捷键组合（如 Windows 的 `Win+V`）；GoPaste 可在用户显式开启后接管它来呼出 **Main Panel**。
_Avoid_: 系统快捷键、冲突快捷键、WinV 快捷键

**Live Text**:
在 **Preview Panel** 的 `Image` 类型 **Clip** 画面上叠加可跨行框选与复制的 **OCR Text** 交互层。
_Avoid_: 图片选字框、文字叠层、OCR 浮层

**OCR Text**:
从 `Image` 类型 **Clip** 中离线识别提取、可供搜索与复制的文本内容。
_Avoid_: 图片文字、识别结果、扫描文本

**Sync Snapshot**:
同步至远端 **Sync Repository** 的当前有效 **Clip History** 状态集合。
_Avoid_: 备份包、提交历史、云端副本

**Sync Repository**:
用户显式选择并授权给 GoPaste 的单个远端仓库，用于存放该用户的 **Sync Snapshot**。
_Avoid_: 同步目录、云仓库、备份仓库

**GitHub Authorization**:
用户授予 GoPaste 使用的 GitHub 凭据；GoPaste 只读写用户指定的单个 **Sync Repository**，该凭据保存在操作系统钥匙串中并由用户随时撤销。
_Avoid_: token、PAT、密钥（连接引导的粘贴输入框按界面约定例外使用“粘贴令牌” / “Paste token”）

**System Notification**:
由操作系统通知中心展示、在 **Main Panel** 失焦或关闭后仍可见的提醒。
_Avoid_: 页内横幅、弹窗、toast

**Incognito Mode**:
GoPaste 提供的临时隐私会话模式；期间 **Clip History** 仅保存在初始为空的内存中，不落盘且不同步至 **Sync Repository**，退出后立即清空，但不干预外部应用对 **System Clipboard** 的读写。
_Avoid_: 无痕模型、隐私模式、隐身模式、临时剪贴板
