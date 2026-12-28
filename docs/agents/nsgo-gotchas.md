# NSGo Gotchas (v0.7.0)

Verified behaviors not obvious from NSGo's public signatures:

- **`MoveTo` (`WindowSetAnchor`) moves a visible panel immediately.** Calling it from live frame tracking (`trackPanelFrameEffect`) fights the OS drag loop and causes severe move/resize flicker (especially after `SetFrame(Move: true)` clears NSGo's anchor). Sync the anchor only once right before refocusing (e.g. closing Preview Panel when an earlier `ShowAt` anchor is stale).
- **`ShowAt` caches `anchorBounds` on `core.Window`.** Subsequent bare `Show()`, `Focus()`, and `Toggle()` replay that placement. After a tray-corner `ShowAt`, resolve the target center-top frame before showing (via `ShowAt`), never call bare `Show()` first or the panel flashes at the tray corner. `SetFrame` with `Move: true` clears `anchorBounds`.
- **Keep Windows 11 Acrylic live on `OpenPanel`.** Do not pass `panelOpts.Frame` at creation time; use `ShowAt` plus size-only `SetFrame(Move: false)`.
- **`base.SetScrollbarTheme` is per-window tree (`cx.tree().bars`), not app-global.** Install it inside every window root view (`mainPanelView`, `previewPanelView`, `settingsWindowView`).
- **Text selection inside `WindowDragOn` containers.** Put `Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOff}` on a wrapping selectable view (or the text node itself), otherwise dragging moves the window instead of selecting text.
- **Drag-out limits.** `core.DesktopViewProps.DragFiles` carries local file paths and preserves short clicks (single-click select, double-click apply), evaluated reactively inside render effects. `desktop.StartDrag` rejects `text/plain` and `text/uri-list`.
- **OS constant.** macOS is `core.OSMacOS` (not `core.OSDarwin`).
- **macOS `LSUIElement`.** Keep `Main Panel` at `core.WindowLevelFloating` while shown on `core.OSMacOS`; `alwaysOnTop` controls blur-hide only.
- **`core.Text` truncation.** Set `EllipsizeMode: core.EllipsizeTail` alongside `MaxLines: 1` explicitly (enforced by `internal/ui/text_truncation_test.go`).
- **Windows `WS_POPUP` Acrylic & `PrintWindow` (`#6504`/`#6653`).** `SetWindowMaterial` only calls `DwmSetWindowAttribute` and cannot re-activate live Acrylic on a `WS_POPUP` panel; an in-place `SetWindowPos` with both position and size (no `SWP_NOMOVE`/`SWP_NOSIZE`) is required (see `internal/ui/backdrop_windows.go`). `nsgo mcp screenshot` uses `PrintWindow` on Windows and drops alpha, so it cannot verify DWM translucency.
- **`nsgo dev` window frame cache.** `dev_window_frame.go` caches window frames by `WindowOptions.Key` across hot reloads, so changed `Width`/`Height` defaults may not appear in `nsgo dev` until the cached frame is reset or run from a standalone build.
- **`nsgo mcp` protocol quirks.** Call `tools/list` once after `notifications/initialized` before invoking custom app tools; `press` takes `selector` (not `target`) and `scroll` takes `by` or numeric `to` (not `dy`).
