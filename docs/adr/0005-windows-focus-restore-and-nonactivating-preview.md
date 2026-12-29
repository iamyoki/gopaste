# Hook-free Windows Focus Restore, UIPI Detection, and Non-activating Preview Panel

On Windows, GoPaste keeps the **Main Panel** normally activatable (zero global `WH_KEYBOARD_LL`/`WH_MOUSE_LL` hooks by default; see [ADR-0007](0007-win-v-takeover-via-keyboard-hook.md) for the opt-in `Win+V` takeover exception), restores both the previous foreground window and its focused child control (`GetGUIThreadInfo` + `AttachThreadInput` + `SetFocus`) on **Apply** in both unpinned and Always-on-Top modes, checks `TokenElevation` so elevated (Administrator) target windows surface an explicit "copied — paste manually" System Notification instead of failing silently under UIPI, and marks the **Preview Panel** non-activating (`WS_EX_NOACTIVATE` + `MA_NOACTIVATE`) and owned by the **Main Panel** (`GWLP_HWNDPARENT`) while syncing `WindowLevelFloating` so previews neither steal focus nor fall behind a pinned **Main Panel**.

## Considered Options

- **Low-level keyboard/mouse hooks (`WH_KEYBOARD_LL` + `WH_MOUSE_LL`) with `WS_EX_NOACTIVATE` on Main Panel**: Rejected because it adds ~500 lines of Win32 input forwarding and WndProc subclass complexity, raises antivirus/anti-cheat friction, still cannot bypass Windows UIPI for Administrator-elevated target windows, and must temporarily activate for real during CJK IME composition anyway.
- **Plain `WS_EX_NOACTIVATE` Main Panel without hooks**: Rejected because users cannot immediately type/search with IME or use `Up`/`Down`/`Space`/`Enter` on open without temporarily hijacking keys via global `RegisterHotKey`.
- **Leaving `Preview Panel` as an unowned normal `OpenWindow`**: Rejected because opening or clicking it steals focus from **Main Panel**, and Windows strictly orders `WindowLevelNormal` behind a pinned `WindowLevelFloating` **Main Panel**.

## Consequences

- Direct typing, Chinese IME search, and keyboard navigation work natively in **Main Panel** with zero hook overhead or security-software warnings.
- **Apply** reliably restores focus to the exact target edit control on non-elevated Windows apps, and fails visibly with a System Notification when focus restoration fails or the target app is elevated (alert surface updated by ADR-0006).
- **Preview Panel** floats above **Main Panel** when pinned (via synced `WindowLevelFloating` + `GWLP_HWNDPARENT`) and keeps clicking, scrolling, buttons, and **Live Text** selection non-activating on Windows.
- By default, **Apply** leaves **Clip History** order untouched (`PromoteOnApply: false`); users who enable "Move to top on Apply" in Settings get promotion while preserving scroll offset and row-index selection when **Main Panel** stays visible.
