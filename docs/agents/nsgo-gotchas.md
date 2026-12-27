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
- **`core.Text` truncation.** Set `EllipsizeMode: core.EllipsizeTail` alongside `MaxLines: 1` explicitly.
