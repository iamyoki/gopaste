# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.10.3] - 2027-01-02

### Changed
- Synced `.impeccable/design.json` sidecar with current `DESIGN.md`, `internal/ui/tokens.go`, and UI components (updated `crimson-down` to `#B3322B` / `#DA4949`, removed unused categorical hues, added custom motion tokens and `Hotkey Recorder`, aligned component snippets and focus rings, and refreshed `designMdFingerprint`).
- Cleaned up remaining obsolete copy in `DESIGN.md` (`categorical hues`, `cyan focus rings`, and `Clip Kind tints`).

### Fixed
- Stabilized the manual upload button tooltip test (`TestManualUploadTimestampPerClipAndTooltip`) under async panel rebuilds.

## [0.10.2] - 2027-01-02

### Changed
- Aligned GoPaste design tokens, `DESIGN.md`, and UI details against the codebase (`internal/ui/tokens.go` interaction alpha & incognito backdrop tokens, pinned **Clip** row right-padding reservation, `Minimal Mode` kind-bar `MaxWidth` alignment to `240pt`, `Color` formats card `Border` token, `Settings` hotkey recorder `MinWidth: 160pt`, sync passphrase field height `30pt`, and removal of unused `clearConfirmOpen` / `menuClear` state and catalogs).
- Synced custom `danger` theme colors from Figma (`#B3322B` light / `#DA4949` dark) via root `applyGoPasteTheme` while preserving live OS accent tracking.
- Localized Simplified Chinese `previewOCRLabel` to `OCR 文本` and aligned Chinese **Clip** / **Pinned Clip** wording in `zh-Hans.yaml` and `GLOSSARY.md` (`剪贴板记录` / `已置顶记录`).
- Redesigned `README.md` with custom single-row SVG download buttons (macOS/Windows x64 & arm64), a 2×2 **Main Panel** / **Minimal Mode** preview gallery, a collapsible Design System section, and tightened, priority-ordered `Features` bullets.

## [0.10.1] - 2027-01-01

### Fixed
- Fixed **Minimal Mode**'s hidden `core.Scroll` `OnScroll` callback overwriting `selectedID` back to a stale scroll offset whenever **Clips** updated while hidden or in **Standard Mode**, ensuring newly captured **Clips** are selected by default when reopening the panel while preserving the existing selection when no new capture arrived.
- Fixed **Main Panel** scroll position after new captures and mode switches: newly captured **Clips** now scroll the list to the top upon reopen (while retaining the prior scroll offset when reopening with no new captures), and switching between **Standard Mode** and **Minimal Mode** automatically reveals the currently selected **Clip**.
- Fixed cold-starting in **Standard Mode** and switching to **Minimal Mode** for the first time hiding the **Minimal Mode** panel immediately (guarded the lazily opened panel's initial native-attach `LifecycleBackground` report and mode-switch transition, and mounted panels after assigning their window fields so `Visible()` effects subscribe reliably).

## [0.10.0] - 2027-01-01

### Added
- Optional **Minimal Mode / 极简模式** (`Settings.MinimalMode`, default off), switchable from Settings → **Interaction**, the system tray menu, the **Standard Mode** More menu, or the **Minimal Mode** right-click menu (no mode-toggle hotkey): a lazily opened transparent frameless dial panel (`372×376pt`, `gopaste-minimal`) hiding the detail pane while preserving `Space` **Preview Panel**; features a centered dial-snapping virtualized `core.Scroll` + `core.List` (`NoBounces`, `SnapToInterval: 48pt`, clamped discrete mouse-wheel notch stepping, generous `22%` top/bottom fade mask, neutral **Preview Panel**-matched semantic tokens, vivid accent border with low-chroma OS-accent fallback, progressively lighter borderless unselected cards, macOS native behind-window frosted glass via `BackdropRegular`/`BackdropThin`, `Image` rows hiding **OCR Text**, click-blank dismissal, same-width hidden-until-typing IME-safe search bar, and **Standard Mode**'s reused **Clip Kind** toolbar above-right with `1.5s` delayed hide on All), documented in `GLOSSARY.md`, `DESIGN.md`, `PRODUCT.md`, `README.md`, and ADR-0011.

### Changed
- Documented caret-anchored **Main Panel** behavior and aligned the Settings window height (`478bf0a`), deduplicated shared panel lifecycle effects (`bindMainPanelLifecycle`), added MCP `set_mode` automation support, and recorded verified NSGo v0.8.0 transparent-panel/menu/wheel gotchas in `docs/agents/nsgo-gotchas.md`.

### Fixed
- Tightened Windows and macOS **Show near text cursor** caret locators so unfocused or non-editable outer containers (`Window`, `Pane`, `Text`, `Button`, read-only `Document` / `AXWebArea`, inactive `TextPattern2::GetCaretRange`, tall non-caret rects, and empty non-input containers) cleanly return `false` and fall back to the mouse pointer instead of anchoring far off-target.

## [0.9.0] - 2027-01-01

### Added
- Opt-in **Show near text cursor / 显示时跟随输入光标** toggle in Settings → **Interaction** (default off) that positions the **Main Panel** near the active text input caret on global shortcut or **Reserved Shortcut** (`Win+V` on Windows) using live resized panel dimensions and 4-tier `VisibleFrame` avoidance (right → left → below → above → work-area clamp), falling back to the mouse pointer when no accessible text caret is available (such as custom-drawn inputs) while keeping tray-icon opens at the bottom-right corner and preserving session manual-drag memory separately from the restore button.
- Cross-platform zero-cgo `clip.CaretLocator` adapters: Windows 3-tier Win32 `GetGUIThreadInfo` / UI Automation (`TextPattern2`/`TextPattern` with tight caret/character bounds validation and `80ms` COM timeout) / MSAA `OBJID_CARET` with multi-DPI `layoutMonitors` coordinate mapping, and macOS read-only `AXUIElement` reusing Accessibility permission, documented in ADR-0010.

### Changed
- Renamed the Settings → **Global Shortcut** row label to `Toggle visibility` / `切换显示隐藏`.

### Fixed
- Fixed search ranking within the `Prefix` and `Substring` tiers so newer **Clips** always sort ahead of older **Clips** regardless of text length or match offset, while keeping **Pinned Clip** priority, `Exact > Prefix > Substring > Fuzzy` tiers, field weights, and fuzzy subsequence scoring intact (`#38`).

## [0.8.2] - 2026-12-30

### Changed
- **Hash-first remote media reuse** (`#36`): GitHub **Sync Snapshot** pushes now index remote `media/<hash>.*` blobs (strictly matching `.enc` suffix) before reading local files, performing zero `ReadMedia` disk reads and zero `POST /git/blobs` uploads for unchanged remote `Image` **Clips** while preserving `MediaSize` via lightweight metadata stat or cached snapshot fallback (including when the local image file is missing).
- **No-op push skipping** (`#36`): compares the canonical **Sync Snapshot** state (`Clips`, normalized deletion tombstones, and active `media/*` paths, ignoring top-level `UpdatedAt` and compaction counters) to skip blob uploads, tree/commit creation, and ref updates when nothing changed.
- **Streamlined tree-based pulls & push-through cache** (`#36`): pulls resolve `snapshot.enc` vs `snapshot.json` and missing image blobs directly from the remote `HEAD` tree by blob SHA (eliminating `GET /repos` checks and plaintext `snapshot.enc` 404 probes). Successful pushes immediately update the local pull cache (guarded by a concurrency generation counter, healing missing local images with empty `MediaPath`, and clearing stale cache on empty repo/branch).
- **Incremental Git commits & periodic orphan compaction** (`#37`, `#35`): ordinary pushes build on `base_tree` with `parents: [headCommitSHA]`, send only new/updated blobs plus explicit `"sha": null` deletions for removed `media/*` blobs (leaving `uploads/*` untouched), and update the branch ref with `force: false`. Orphan compaction (`no base_tree`, `parents: []`, `force: true`, counters reset to `0`) runs only on initial branch creation, forced rewrites (encryption transitions / forgotten-passphrase resets), opposite snapshot format presence, or configurable `CompactCommitThreshold` (default `50`) and `CompactDeletedMediaThreshold` (default `20`).
- Added ADR-0009, renamed ADR-0002 to `docs/adr/0002-github-pat-and-snapshot-sync.md`, and updated `README.md` and `PRODUCT.md`.

### Fixed
- Handled non-fast-forward ref update rejections safely by invalidating the local pull cache and returning an error without force-overwriting another device's concurrent commit (`#37`).
- Protected `uploads/*` on truncated remote trees by refusing destructive orphan compaction (keeping periodic pushes incremental on `base_tree` and failing explicit forced rewrites/format switches).
- Preserved compaction counters on direct `PushSnapshot` calls after `UploadMedia` (when pull cache misses remote `HEAD`) by fetching remote snapshot metadata instead of resetting counters to `0`.
- Fixed in-flight push/pull cache writes racing with concurrent `SetEncryptionEnabled`, `SetRepoFullName`, or `ResetSession` invalidations, and ensured push-through cache does not mask missing local `Image` **Clips** on subsequent pulls.

## [0.8.1] - 2026-12-30

### Fixed
- Fixed a race where an in-flight sync goroutine or queued async settings write could still touch `gopaste.db` after entering **Incognito Mode** by canceling in-flight sync (`pauseForIncognito`) and flushing pending settings writes before switching to the in-memory store (`f837513`).
- Fixed Windows CI (`pwsh`) failing on the `Test` workflow's Linux `-race` shell conditional by splitting into separate OS-gated steps (`ea3f21f`).

## [0.8.0] - 2026-12-30

### Added
- Consolidated retention into Settings → **Data** (`#32`): single storage-cap selector (`50 MB`, `100 MB`, `200 MB` default, `500 MB`, `1 GB`, `Unlimited`) measured over `gopaste.db` + `media/` with automatic `bbolt` compaction, **Pinned Clip** exemption with an inline over-cap notice, graded **Delete data** options (`Last 1 hour`, `Last 24 hours`, `Last 7 days`, `Older than 30 days`, `All`) with tombstones and pinned protection, and an overview of all three on-disk directories (clip data, app icon cache, temporary files) with Open folder buttons and sizes.
- Added in-memory, zero-disk **Incognito Mode** (`#34`): toggleable from the **Main Panel** More menu with a `Ghost` icon, darkened sidebar backdrop transition (`220ms EaseInOut`), neutral selected `Incognito` footer button, zero writes to `gopaste.db` / `media/` / `appicons/` / `gopaste-drag-export/`, sync hidden and disabled (including Settings Data mutations), empty vs non-empty exit confirmation with simplified copy, and clean startup in normal mode.
- Added OS default associated file-type icon fallback (`clip.FileIcon`, `SHGetFileInfoW` on Windows and `NSWorkspace.iconForFileType:` on macOS) cached purely in memory for missing or unplayable images, videos, and files.
- Enabled `-race` on the `ubuntu-latest` CI test job, switched `internal/domain/clip/deps_test.go` to automatically discover outer adapter packages under `internal/`, and recorded ADR-0008 plus three NSGo v0.8.0 gotchas.

### Changed
- Removed the redundant bottom **Upload Source File** button from the **Preview Panel** for `Video`, `Audio`, and `File` **Clips** (manual upload remains on the **Main Panel** detail Sync row), and expanded the **Preview Panel** video container to fill remaining vertical space.
- Updated Settings → **Data** labels (`删除数据` / `操作` / `临时文件`) and simplified **Incognito Mode** tooltip and exit-dialog copy.
- Updated the manual upload icon tooltip to `点击同步一次，仅文字、图片自动同步` / `Sync once; only text and images sync automatically`.
- Cached newly captured file-backed `Image` **Clips** up to `10 MiB` into local `media/` storage so temporary folder cleanups no longer break previews.
- Updated `README.md`, `PRODUCT.md`, `DESIGN.md`, `GLOSSARY.md`, and `AGENTS.md` for storage-cap retention, **Incognito Mode**, and `internal/storage/memory/`.

### Fixed
- Fixed file-backed `Image` **Clips** coloring **OCR Text** row previews in link blue; only `Link` and file-like (`Video`, `Audio`, `File`) **Clips** now use accent blue (`#33`).
- Fixed missing source files leaving blank thumbnails and a `280pt` blank detail area by rendering compact missing-file placeholders (with OS file-type icons when available), disabling Open / Save As / Reveal with explanatory tooltips, and surfacing errors instead of silent callbacks (`#33`).
- Fixed black/unplayable video previews (e.g. non-Media-Foundation codecs) showing no recovery path by wiring `core.Video.OnError` and `videoFrameFailed` fallbacks with an external-player Open action and removing `DragFiles` interception over the native video control bar (`#33`).
- Fixed `Video`, `Audio`, and `File` **Clips** falsely displaying the global **Sync Snapshot** `lastSyncedAt` timestamp by persisting and syncing per-Clip `UploadedAt` (showing `Not synced yet` until manually uploaded) (`#33`).
- Fixed `bbolt` compaction vs concurrent read/write locking (`sync.RWMutex`), slack compaction when `removed == 0` over cap, in-flight `appicons/` write race after entering **Incognito Mode**, Settings Data mutation guards during **Incognito Mode**, and synchronous directory walking on the UI thread.

## [0.7.0] - 2026-12-30

### Added
- Added a Windows-only **Take over Win+V** switch in Settings → Interaction: while enabled, GoPaste intercepts the OS-reserved `Win+V` shortcut to toggle the Main Panel instead of opening Windows clipboard history, grays the Global Shortcut row as `Win+V` without losing the saved shortcut, leaves `Win+Shift+V`/`Win+Ctrl+V`/`Win+Alt+V` untouched, and falls back to Windows for elevated foreground windows.

### Changed
- Tightened the **Take over Win+V** setting description to a single quiet line matching sibling Interaction rows.
- Enabled `setup-nsgo` caching in the CI check and release validation jobs.

### Fixed
- Fixed the Main Panel briefly disappearing and reappearing after **Apply** when **Keep panel focused after Apply** is enabled without **Always on Top** by lifting the panel to topmost synchronously during the focus handoff and restoring normal window level only after refocusing.

## [0.6.0] - 2026-12-30

### Changed
- Replaced GitHub Sync OAuth Device Flow (`repo` scope, all repositories) with a guided GitHub Authorization flow limited to a single private repository: collapsed connect row, numbered setup screen, prefilled new-repo and authorization pages, private-only single-repository dry-run validation (`visibility=private`), clickable repository link under the **Private repository / 私有仓库** row (no visibility chip), and no automatic repository creation.
- Replaced transient in-panel notices (Apply failures and connectivity/alerts) with OS System Notifications, requested on first launch and controlled by a new Settings → System → Notifications switch; macOS Accessibility guidance moved to a red dot badge on More and a Settings → System → Accessibility row (hidden on Windows).
- Updated GitHub Sync copy and status for non-technical users, added friendly connection/auth-expiry notifications, and removed obsolete Device Flow/OAuth Client ID documentation and configuration.
- Polished connected Sync settings: status caption has no trailing punctuation, the encryption switch is disabled while a sync transition runs, the Main Panel footer keeps only a quiet spinning sync icon (no blue highlight, tint, or status text), and a saved encryption passphrase collapses into a masked display with a Reset button instead of an inline green confirmation.

### Fixed
- Fixed GitHub Authorization validation mistaking metadata-visible repositories for token scope: validation now queries `visibility=private`, skips entries where `permissions.push` is `false`, dry-run probes remaining candidates via `POST /git/blobs` with an empty JSON body `{}` (`422` = writable, no Git objects created), bootstraps empty repositories (`409` or read-only `GET /contents`) through the Contents API, and fails explicitly at the 100-page listing cap instead of silently truncating.
- Fixed connected sync reporting success without pushing data: connecting now triggers an initial pull/merge/push, connected Settings shows the sync status caption under Status (without trailing punctuation), and the destructive "关闭同步 / Turn off sync" action moved to the final row as "关闭 / Turn Off".
- Fixed sync and notification edge cases: deferred initial `hasSynced`/`lastSyncedAt` until the first sync succeeds, moved token cleanup off the UI thread, guarded cancelled connects against overwriting `repoFullName`, reused full session/timer reset on `ErrSyncUnauthorized` (including manual source uploads), cleared plaintext passphrase drafts on save, refreshed notification permission on Settings open and app activation, added macOS notification-settings URL fallback, handled rate limits in connect failure notifications, fixed the horizontal layout of the OS-notifications-off hint row, and aligned `Apply` terminology and `README.md`/`PRODUCT.md` docs.
- Refined the GitHub connect flow into a three-step setup screen with inline repository-access instructions, an empty-token-disabled Connect button, in-button connecting spinner, private-repository default on creation, animated screen/layout transitions, and removal of the old first-screen title/guide while configuring.

## [0.5.1] - 2026-12-29

### Changed
- Added `go fmt ./...` to `task check` and a formatting check to CI, and formatted the existing Go files that were not gofmt-clean.
- Split CI and Release into [`.github/workflows/test.yml`](.github/workflows/test.yml) (push/PR checks and tests) and [`.github/workflows/release.yml`](.github/workflows/release.yml) (tag-triggered lightweight `nsgo check`/`go fmt`/tag validation plus dual-platform release build & publish) to eliminate duplicate test runs and runner contention during releases.
- Applied and reviewed repo-wide `go fix ./...` modernizations (`range`-over-int, `slices`, `maps`, `strings.Cut`/`SplitSeq`/`FieldsSeq`, `errors.AsType`, and embedded struct literal cleanup) following the NSGo v0.8.0 upgrade (#30).
- Replaced behavior-preserving `StyleFunc` color closures and `ui.ColorsOf(cx)` / `cx.Dark()` indirection in `internal/ui` with direct NSGo 0.8 semantic `core.Color` / `ui.Color*` tokens (and removed the build-time `previewLinkColor` helper so `preview-link` restyles live with `core.ColorAccent`) (#27).

### Fixed
- Window geometry (Main Panel position/size, Preview Panel size, sidebar width) is remembered in memory only for the current session and resets to defaults on restart; the footer restore button works within the session and hides after restart. Removed `Settings.SidebarWidth`, `Settings.PreviewWidth`/`PreviewHeight`, and the legacy `Settings.Panel*` geometry fields and persistence code.
- Removed the dead `secs` local variable in `RateLimitError.Error()` (`internal/domain/clip/ports.go`), which `go fix`'s `minmax` rewrite exposed as an unused-variable compile error (#30).
- Moved Text/Link/Color drag-export temp files from `CacheDir()/drag-export` into a dedicated `os.TempDir()/gopaste-drag-export` directory (`0o700` dir, `0o600` file where supported), added `os.Stat` existence verification with clean re-materialization if deleted externally mid-session, added explicit lifecycle cleanup on Clip deletion, retention pruning, Clear All History, and app startup, and switched `clipRowNode`'s `Desktop.DragFiles` callback to the reactive `clipRowClip(r)` accessor so recycled `core.List` rows update immediately when search filtering or kind switching replaces row 0 in place (#31).

## [0.5.0] - 2026-12-29

### Changed
- Upgraded NSGo from `v0.7.0` to `v0.8.0` and migrated `internal/ui` to the new color and style APIs: `ui.Colored` / `ui.Filled` became `core.Style` closures, `ui.FocusRing` dropped its scope argument, `ui.Spacer{}` became `core.Spacer()`, `ui.Link.OnPress` takes `core.PressEvent`, and `OnWheel` returns `bool`; regenerated `internal/locales/catalog_gen.go` with the v0.8.0 toolchain.
- macOS release builds pass `-sign -` so they keep v0.7's ad-hoc signature under NSGo 0.8's unsigned-by-default packaging.
- Verified the Windows `WS_POPUP` Acrylic and `TitleBarHidden` shrink workarounds (`internal/ui/backdrop_windows.go`) and the Preview Panel non-activating subclass (`internal/ui/preview_window_windows.go`) are still required in v0.8.0: `nsgo-dev/nsgo#6504` and PR `#6653` remain open, the affected NSGo code is unchanged, and `WindowOptions` has no `NoActivate`.

### Fixed
- Fixed Main Panel blank-area window dragging after NSGo v0.8.0 by opening it with `PanelOptions.Floating: true` (NSGo 0.8 ignores `WindowDrag` on non-floating panels).
- Fixed sidebar resize lag by moving the Clip list to a virtualized `core.List` with reactive recycled rows, persisted the remembered sidebar width (debounced save; `Settings.SidebarWidth`), showed the footer restore button when the sidebar width differs from default, and made restore reset the sidebar width too.
- Changed Main Panel opening focus: the selected Clip row keeps the keyboard context instead of auto-focusing search-input, so Space opens the Preview Panel immediately; the first typed key (including the first key of a Chinese IME composition) moves focus into search-input through NSGo `FocusOnTyping`, and Backspace still edits the query from the list context.
- Added drag-out for Text, Link and Color clips (clip rows plus Link detail and Color detail swatch): NSGo v0.8 `DragFiles` only drags files to external apps, so these clips materialize a cached export file on demand under `CacheDir()/drag-export` (`.txt`; Windows `.url` / macOS `.webloc` for Links), while Image, File, Video and Audio keep dragging their original file paths.

## [0.4.4] - 2026-12-29

### Changed
- Unified **Main Panel** padding around a compensated `12pt` grid for the `SidebarShellInset` glass chrome: sidebar search/list/footer use `8pt` compensated left/right padding, the sidebar toggle and Clip Kind toolbar align with the search bar edges, the detail pane keeps `12pt` padding with no stray right margin, and the detail content top aligns with the search bar.
- Reworked **Clip** rows: moved the pin button to an absolute overlay at the right edge, removed the trailing Clip Kind icon and right-edge fade mask, made the preview text fill remaining width, and tinted Link / file-like preview text with the accent blue; clip text gap stays `spaceSM`.
- Reworked **Clip** detail actions: Link URLs and file-backed media filenames are now plain accent-blue `ui.Link` text with hover underline and click-to-open instead of boxed labels and outline buttons (no tooltips), and detail link metadata no longer leaves a large vertical gap.
- Removed trailing fade masks from Clip preview text and aligned the empty/no-match state to render once in the detail pane.
- Unified Settings right-hand input controls (hotkey recorder, retention selects, sync repository and passphrase fields) to a shared `160pt` width.
- Removed fixed line height from footer `Copy` / `Apply` button labels so they center vertically like standard `ui.Button` controls.
- Added source-app and Clip Kind to Clip-row accessible names.
- Updated `DESIGN.md`, `PRODUCT.md`, and `README.md` for the new layout and keyboard behavior.

### Fixed
- Fixed the search field showing no visible caret or accent border when focused empty, while keeping Space and Left/Right native editing inside the query and only blurring to filter/navigate when the query is empty.
- Fixed detail image height calculation to use the actual resizable sidebar width instead of assuming `310pt`.
- Updated Main Panel keyboard tests and added regression coverage for focus, empty-state deduplication, row accessible names, link preview colors, settings control widths, and toggle/toolbar alignment.

## [0.4.3] - 2026-12-28

### Changed
- Merged CI and Release into a single [`.github/workflows/test-and-release.yml`](.github/workflows/test-and-release.yml) pipeline (`check` + `test` on `ubuntu-latest` / `windows-latest` → tag-gated `validate` → `build` → `publish`), simplified `nsgo check` to `go tool nsgo check -target macos,windows`, and reduced release-time `macos-latest` runner usage to a single VM.

### Fixed
- Fixed **Main Panel** Acrylic staying opaque when opening from the Windows system tray and when subsequently reopening via `Alt+V` at center-top by deferring the `+1px` backdrop refresh via `PostMessageW` on every `SWP_SHOWWINDOW` (removing the first-show-only guard and avoiding a double bounce per show).

## [0.4.2] - 2026-12-28

### Fixed
- Fixed Windows **Main Panel** appearing opaque on the very first `Alt+V` show of a fresh launch by posting one deferred `RegisterWindowMessageW("GoPaste.RefreshAcrylic")` refresh after the initial `SWP_SHOWWINDOW` (avoiding collision with NSGo's internal `wmApply = 0x8001`).
- Fixed the spurious `restore-size-btn` appearing on first launch when `trackPanelFrameEffect` observed an unplaced `(0, 0)` frame before NSGo's `presentFirst()` / `placePanel()` moved the panel to its canonical center-top position.

## [0.4.1] - 2026-12-28

> Note: `v0.4.0` was not published to GitHub Releases due to a macOS runner queue timeout; `v0.4.1` is the latest release and includes everything from `v0.4.0` plus the fixes below.

### Added
- Windows ARM64 (`windows_arm64`) release builds (installer + portable executable) alongside `windows_x64`, `macos_arm64`, and `macos_x64` using NSGo's shorthand `targets: [macos, windows]`.

### Changed
- Kept **Main Panel** size and position strictly in runtime memory instead of persisting them to `gopaste.db`, so every fresh launch starts cleanly at the canonical default geometry (`780×520`).
- Clarified **Apply** (`Apply to paste` / `应用以粘贴`) terminology in `GLOSSARY.md` and `README.md`, and refreshed README copy.
- Simplified release/CI targets to `[macos, windows]` (one `macos-latest` runner and one `windows-latest` runner per release) and skipped redundant `main` push CI for `cmd/gopaste/nsgo.yaml` version bumps to cut release-time macOS runner contention from 3 to 1.

### Fixed
- Fixed Windows 11 **Main Panel** Acrylic dropping to its opaque `#545454` fallback across hide/show, drag, and restore flows by subclassing the `WS_POPUP` panel and bouncing height by `+1px` on `WM_WINDOWPOSCHANGED` (`SWP_SHOWWINDOW`, without `SWP_NOREDRAW`).
- Eliminated the `2px` progressive height shrink and hide/show jitter caused by NSGo v0.7.0 applying `topBorder()` inside `WM_NCCALCSIZE` on `WS_POPUP` panels while `panelPixels()` reads `GetClientRect`.
- Simplified Windows `restorePanelSize` back to `SetFrame(next)` while ensuring live Acrylic refresh when restoring an already-visible default-sized panel.

## [0.4.0] - 2026-12-28

### Added
- Windows synchronous clipboard reader (`internal/platform/clipboard_windows.go`, `dib_windows.go`) behind `clip.ClipboardReader` with `OpenClipboard` retry, `runtime.LockOSThread()`, `CF_HDROP` fast path, `IsClipboardFormatAvailable` contention retry, and priority decoding across `PNG`, `image/png`, `image/jpeg`, `image/jpg`, `image/webp`, `image/gif`, `CF_DIBV5`, and `CF_DIB`.
- Event-driven Windows foreground tracking (`clip.FocusTracker` using `SetWinEventHook(EVENT_SYSTEM_FOREGROUND)` with zero polling), child-control focus restoration (`GetGUIThreadInfo` + `AttachThreadInput` + `SetFocus`), and UIPI privilege-elevation detection (`clip.ElevationChecker`) with non-blocking Administrator target notices.
- New **Interaction** (`交互`) Settings section placed below **Global Shortcut**, with descriptions for **Move to top on Apply** (`PromoteOnApply`, default `false`) and **Keep panel focused after Apply** (`KeepFocusOnApply`, default `false`), keeping **Main Panel** open and refocused after Apply for consecutive pastes when enabled.
- Key repeat (`Repeat: true`) on `←`/`→`/`↑`/`↓` in both **Main Panel** and **Preview Panel**, plus fade-safe automatic scroll-into-view (`Reveal` with `40pt` vertical margin past the `24pt` scroll masks).
- Always-visible `14×14` **Clip Kind** icons (`clip-kind-icon-*`, `45%` muted opacity) aligned down the right edge of every **Clip** row (replacing `ScanText` on left-list `Image` rows), with the floating pin button positioned immediately to their left.
- Architecture decision record `docs/adr/0005-windows-focus-restore-and-nonactivating-preview.md` and `internal/ui/text_truncation_test.go` enforcing explicit `EllipsizeMode` on single-line `core.Text`.

### Changed
- Renamed `Auto-Paste` to `Apply` in `GLOSSARY.md` and aligned Chinese/English Settings copy (`交互`, `应用`, `数据` replacing `危险操作` / `Danger Zone`).
- Unified the **Main Panel** sidebar on a crisp `12pt` left/right alignment grid so the toggle button, `kind-toolbar`, `search-bar`, **Clip** rows, app icons, and right-side kind icons align vertically while keeping rows clear of the overlay scrollbar track.
- Unified horizontal right-edge text fade masks (`65% → 100%`) across both OCR preview rows and regular **Clip** rows.
- Switching **Clip Kind** tabs (keyboard or click) now selects the first **Clip** in that category and scrolls the list back to the top.
- Kept **Apply** order unchanged by default (`PromoteOnApply: false`); when enabled and **Main Panel** stays visible, scroll offset stays put and selection remains at the previous row index.

### Fixed
- Fixed intermittent missed captures of large multi-format WeChat images (e.g., `CF_HDROP` + `image/png` + `CF_DIBV5`) caused by `OpenClipboard` contention and unconditional `lastChangeCount` latching.
- Fixed Windows **Apply** focus restoration in both unpinned and Always-on-Top modes, closed **Preview Panel** automatically on **Apply**, and stopped bare `Window.Focus()` from shrinking `Main Panel` height or dropping Windows 11 Acrylic on refocus (`focusMainPanelInPlace` + `refreshMainPanelBackdrop`).
- Fixed **Preview Panel** and Settings window being occluded behind a pinned **Main Panel** by syncing `WindowLevelFloating` and making **Preview Panel** a non-activating owned popup (`WS_EX_NOACTIVATE` + `MA_NOACTIVATE` + `GWLP_HWNDPARENT` + manual caption drag) on Windows.
- Fixed **Always on Top** Apply targeting the first foreground app instead of the latest when switching directly between external apps (A → B → C).
- Added `Overflow: core.Hidden` and extra right margin on **Clip** rows to eliminate the faint hover right-edge artifact against the overlay scrollbar.

## [0.3.2] - 2026-12-28

### Added
- Keyboard parity inside the **Preview Panel** (`↑`/`↓` to navigate **Clip History**, `←`/`→` to switch **Clip Kind** filters, `Enter` to **Auto-Paste**, `Shift+Enter` to copy) without stealing focus from the preview window.
- Smart **Preview Panel** placement beside the **Main Panel** sidebar (`mainFrame.X + sidebarWidth + 8pt`, clamped within the active display) so the history list remains visible while previewing.
- `close: bool` parameter on the `open_settings` MCP automation tool (`internal/ui/automation.go`), matching `open_preview`.

### Changed
- Unified all **Preview Panel** **Clip Kinds** around a single top-toolbar + `radiusCard` inset-stage layout (`core.BorderCurveContinuous`, `1px` hairline border), removed the bottom metadata/action footer row, dropped redundant Copy/Apply buttons, kept `Open` / `Quick Look` / **Live Text** in the top-right toolbar, scaled `Color` hero swatches to `180pt`, expanded the preview OCR card scroll height (`200pt`), constrained `Text` reading measure (`760pt`), and showed link hostnames in the preview header with `EllipsizeTail`.
- Made category toolbar icons and preview header icons neutral monochrome (removing `color-kind-rose` and `audio-kind-violet` tints from UI and `DESIGN.md`).
- Switched **Clip** row pin buttons to floating absolute overlays, shifted the `ScanText` icon left of the pin button to prevent overlap, and widened horizontal right-edge fade masks (`55% → 100%` for OCR previews, `65% → 100%` for text rows).
- Improved dark-mode **Preview Panel** link contrast with a semantic background sheet and brightened link tint, raised the initial Settings window height from `540pt` to `660pt`, and refined the `README.md` release/platform badges and tagline.
- Clarified the `nsgotest` vs `nsgo mcp` verification split in `AGENTS.md` and `PRODUCT.md`.

### Fixed
- Restored live Windows 11 Acrylic on the **Main Panel** after closing the **Preview Panel** without flashing through `WindowMaterialNone`, using a temporary in-place `SetWindowPos` refresh matching `nsgo-dev/nsgo#6653` (#6504).
- Fixed **Live Text** overlay readability and clipping by restoring legible foreground text inside clamped row bounds with `MinimumFontScale: 0.30`.
- Fixed **Preview Panel** image zoom/pan sizing to measure the real viewport (`OnLayout`) and clamp pan offsets to `(0, 0)` when fitted at `<=100%` zoom.

## [0.3.1] - 2026-12-27

### Added
- Shared UI token definitions (`internal/ui/tokens.go`) consolidating typography (`12 / 13 / 15 / 20px`), corner radii (`4 / 8 / 12px`), and spacing (`2 / 4 / 8 / 12 / 16 / 20px`) across `internal/ui/`.
- Dev/test-only NSGo MCP automation hooks (`internal/ui/automation.go`: `show_panel`, `hide_panel`, `open_settings`, `open_preview`, `set_filter`, and `app://state` resource; compiled as no-ops outside `-automation` and test builds).
- `task dev-automation` shortcut in `Taskfile.yml` for launching GoPaste with `-automation` enabled, plus `PRODUCT.md` and `DESIGN.md` project design documentation.

### Changed
- Improved left-list `Image` **OCR Text** readability by removing redundant `0.72` opacity stacking on top of muted color and moving the horizontal fade mask start from `55%` to `75%`.
- Increased metadata row vertical padding from `4pt` to `8pt` and resized trailing metadata action icon buttons (`action-save-file`, `action-reveal-file`, `action-upload-source`) from `22×22` to `16×16` so single-line metadata rows share a uniform height.
- Standardized Settings action buttons (`settings-clear-history-btn`, `settings-sync-connect`, `settings-sync-now`, `settings-sync-disconnect`, `settings-sync-passphrase-save`) from `SizeSmall` (`24pt / 12px`) to `SizeDefault` (`28pt / 13px`) to match **Main Panel** footer actions and Settings controls.
- Clarified the Settings Danger Zone row title (`Clear history` / `清空历史`) so it no longer repeats the action button label (`Clear All History` / `清空所有记录`).
- Streamlined `AGENTS.md` and aligned `README.md` with `task dev-automation`, `PRODUCT.md`, and `DESIGN.md`.

## [0.3.0] - 2026-12-27

### Added
- Native file drag-out (`DragFiles`) on file and media **Clip** rows (`Image`, `Video`, `Audio`, `File`) in the **Main Panel** left list, preserving single-click selection, double-click **Auto-Paste**, and pin toggles (#23).
- Always-on-Top **Auto-Paste** focus restoration (`clip.FocusRestorer` with Windows/macOS adapters), keeping **Main Panel** and **Preview Panel** visible on Apply, recapturing focus on app switch while pinned, and safely falling back to copy-only if focus cannot be restored (#21).
- `clip.FileAccess` domain port keeping `internal/domain/clip` free of direct host filesystem imports for future Web/remote portability.
- Architecture dependency-boundary test (`internal/domain/clip/deps_test.go`) and NSGo v0.7.0 gotchas reference (`docs/agents/nsgo-gotchas.md`).
- Project `README.md` with split platform badges linked to the latest release.

### Changed
- Classified copied local image files (`.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.bmp`, `.svg`, `.heic`, `.heif`, `.avif`, `.tiff`, `.tif`, `.ico`) as `Image` **Clips** by reference with no local 10 MiB limit, full local preview and **OCR Text**, `WriteFiles` write-back (falling back to cached media `WriteImage`), and **Sync Snapshot** file-path fallback preserving original extensions within the 10 MiB sync upload cap (#20).
- Visually distinguished left-list `Image` **OCR Text** with reduced opacity, left-to-right fade-out gradient mask, and a right-aligned `ScanText` icon; unified the right-side OCR card icon to `ScanText` (#23).
- Adopted NSGo's floating overlay scrollbar theme across **Main Panel**, **Preview Panel**, and Settings; aligned list row edges (`8pt`) with the search bar; moved **Restore window** to the bottom-left footer beside Always on Top as a `RotateCcwSquare` icon button with updated tooltip (`还原窗口默认尺寸和位置`); trimmed leading `共` from Simplified Chinese **Clip** counts (#24).
- Polished the Settings window: aligned the heading with `12pt` horizontal padding, moved Reset Default left of the shortcut recorder as a conditional `RotateCcw` icon button, removed transient success status lines and unused locale keys, and increased section spacing to `20pt` (#26).
- Switched app and tray icons to E2 and optimized CI to skip docs/meta-only changes and cancel superseded runs on `main`.

### Fixed
- Set `LSUIElement` in macOS `Info.plist` to keep GoPaste out of the Dock and kept **Main Panel** at `WindowLevelFloating` while shown on macOS so it floats above active apps like Finder (#22).
- Fixed **Main Panel** position resetting after dragging and opening/closing **Preview Panel**, eliminated violent move/resize flicker when dragging after clicking **Restore window**, stopped tray open + resize without drag from overwriting remembered hotkey coordinates, and prevented tray → hide → hotkey reopen from flashing at the bottom-right corner (#22).
- Truncated metadata Name and Path rows to a single line with explicit `EllipsizeTail` and full-text hover tooltips, and disabled window drag across all metadata value rows (`Kind`, `Source`, `Time`, `Sync`, `Name`, `Size`, `Format`, `Duration`, `Path`) so text can be drag-selected consistently (#25).

## [0.2.0] - 2026-12-27

### Added
- Rounded app and tray icons.
- OS-extracted source application icons (`clip.AppIcon`) across Clip History rows and the Main Panel detail header (persisted locally via `SourceID`, omitted when unavailable).
- Scrollable Clip History top/bottom dynamic transparent fade mask.
- Default-collapsed toggle for OCR Text cards in both the Main Panel detail view and the Preview Panel, preserving expand state across async OCR refreshes.
- Uniform `Sync` metadata row showing last sync time and manual source upload action (hidden when disconnected).
- Independent tray left-click behavior opening the Main Panel at the display bottom-right corner and toggling hide on repeat clicks.
- `macos_x64` release build artifact in `.github/workflows/release.yml` alongside `macos_arm64` and `windows_x64`.

### Changed
- Unified Main Panel detail metadata row styling, enlarged image/video preview width (with `MaxHeight`), moved `Restore window` button to the detail header with updated copy and tooltip, and hid the footer sync button when disconnected.
- Reorganized project layout to `cmd/gopaste/` and `internal/locales/`, decoupled UI adapters with `clip.SyncClient` and compile-time port assertions, and split UI modules by responsibility.
- Upgraded GitHub Actions workflow steps to latest major versions and forwarded `CLI_ARGS` in `Taskfile.yml` `dev` task.

### Fixed
- Fixed Windows 11 Acrylic turning opaque on the Main Panel by using `ShowAt` placement with size-only `SetFrame(Move: false)` (preserving macOS `NSPanel` behavior).
- Resolved generic `"Electron"` source application names on Windows (such as GitHub Desktop) using the executable's `ProductName` version resource.

## [0.1.0] - 2026-12-26

### Added
- Multimodal clipboard capture for text, links, colors (with swatch preview and multi-format conversion copy), images, videos, audio, and local files, persisted locally in `bbolt`.
- Floating main panel with sidebar/detail shell, 8-direction resize and persisted window geometry/position, restore button, pin/delete/clear management, and drag-and-drop reordering.
- Fuzzy search (`sahilm/fuzzy`), kind filters, and IME-friendly search focus flow.
- Cross-platform Auto-Paste with graceful fallback and macOS accessibility permission guidance.
- Built-in Preview Panel (`Space`) with image zoom, file drag-out, Save As, audio playback, and system Quick Look integration.
- Native offline asynchronous OCR with CJK text cleanup, searchable OCR text, and opt-in Live Text overlay selection on image previews.
- GitHub private repository sync using Device Flow authorization, incremental snapshots (10 MiB manual source upload limit), custom repository name creation, optional passphrase encryption with clear enable/disable/reset transitions, and rate-limit handling.
- Settings window for global shortcut recording, retention policy (`Max items` / `Max days`), launch at login, danger-zone clear all, and an app version footer sourced from `core.App().Version`.
- Release engineering baseline: `nsgo.yaml` single-source versioning, `windows.portable: true` portable executable packaging, `cmd/releasecheck` validation/extractor CLI, and GitHub Actions CI & dual-platform tag release workflows.

[Unreleased]: https://github.com/iamyoki/gopaste/compare/v0.10.3...HEAD
[0.10.3]: https://github.com/iamyoki/gopaste/compare/v0.10.2...v0.10.3
[0.10.2]: https://github.com/iamyoki/gopaste/compare/v0.10.1...v0.10.2
[0.10.1]: https://github.com/iamyoki/gopaste/compare/v0.10.0...v0.10.1
[0.10.0]: https://github.com/iamyoki/gopaste/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/iamyoki/gopaste/compare/v0.8.2...v0.9.0
[0.8.2]: https://github.com/iamyoki/gopaste/compare/v0.8.1...v0.8.2
[0.8.1]: https://github.com/iamyoki/gopaste/compare/v0.8.0...v0.8.1
[0.8.0]: https://github.com/iamyoki/gopaste/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/iamyoki/gopaste/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/iamyoki/gopaste/compare/v0.5.1...v0.6.0
[0.5.1]: https://github.com/iamyoki/gopaste/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/iamyoki/gopaste/compare/v0.4.4...v0.5.0
[0.4.4]: https://github.com/iamyoki/gopaste/compare/v0.4.3...v0.4.4
[0.4.3]: https://github.com/iamyoki/gopaste/compare/v0.4.2...v0.4.3
[0.4.2]: https://github.com/iamyoki/gopaste/compare/v0.4.1...v0.4.2
[0.4.1]: https://github.com/iamyoki/gopaste/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/iamyoki/gopaste/compare/v0.3.2...v0.4.0
[0.3.2]: https://github.com/iamyoki/gopaste/compare/v0.3.1...v0.3.2
[0.3.1]: https://github.com/iamyoki/gopaste/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/iamyoki/gopaste/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/iamyoki/gopaste/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/iamyoki/gopaste/releases/tag/v0.1.0
