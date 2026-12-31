# Caret-Anchored Main Panel Placement

GoPaste supports an opt-in `ShowAtCaret` setting (default off) that positions the **Main Panel** near the active text input caret when opened via global shortcut or **Reserved Shortcut** (`Win+V` on Windows), leaving tray-icon opens at the bottom-right corner. On Windows, caret lookup uses a 3-tier chain (`GetGUIThreadInfo` → UI Automation `TextPattern2.GetCaretRange` / `TextPattern.GetSelection` → MSAA `OBJID_CARET` targeting `hwndCaret`, `hwndFocus`, then `fgHWND`) with an `80ms` timeout guarding the COM tiers, tight caret/character bounds checks (preventing wide input boxes from anchoring to their right border), and physical-to-logical mapping mirroring NSGo's `layoutMonitors` multi-DPI space. On macOS, lookup runs a read-only `AXUIElement` query (`AXFocusedUIElement` → `AXSelectedTextRange` → `AXBoundsForRange`) reusing the existing Accessibility permission without mutating third-party `AXEnhancedUserInterface` and applying the same tight bounds checks.

When no reliable text caret is available (e.g., apps with custom-drawn inputs such as WeChat 4.x Qt, elevated windows under UIPI, or ungranted macOS Accessibility), placement falls back to the current mouse pointer (`desktop.CursorPoint`), and only falls back to the default/session-dragged position when the pointer itself is unavailable. Placement always uses the live (possibly user-resized) **Main Panel** size with 4-tier `VisibleFrame` avoidance (right → left → below → above → work-area clamp). Automatic placement keeps a dedicated `panelCaretPos` / `panelCaretActive` flag so the restore button lights up while leaving session manual-drag memory (`panelMoved` / `panelLastPos`) untouched until the user actually drags the panel.

## Considered Options

- **Fallback directly to center-top when no text caret is focused**: Superseded after live testing because apps like WeChat 4.x (Qt) do not expose a text caret; anchoring to the mouse pointer keeps **Main Panel** near where the user clicked/typed.
- **Global input hooks or polling for caret position**: Rejected for consistency with [ADR-0005](0005-windows-focus-restore-and-nonactivating-preview.md); querying synchronously right before showing **Main Panel** avoids background overhead and antivirus friction.
- **Setting `AXEnhancedUserInterface` on third-party macOS apps**: Rejected because mutating another app's accessibility attribute can degrade its window animations and responsiveness.
- **Reusing `panelMoved` / `panelLastPos` for caret/pointer placement**: Rejected because an automatic open would overwrite the fallback position for subsequent default opens when the user never dragged **Main Panel**.

## Consequences

- Classic Win32 controls, WinUI/UWP editors, browsers, terminals, and most Electron/VS Code inputs anchor **Main Panel** beside the caret or active selection; apps without accessible carets (such as WeChat 4.x Qt) anchor near the mouse pointer instead of jumping away.
- Wide input boxes no longer falsely anchor to the input's far right border; empty boxes collapse to their left edge and non-empty boxes returning only control-sized rects fall through cleanly.
- User-resized **Main Panel** dimensions directly drive right/left/below/above flip decisions on every shortcut open.
- Automatic caret/pointer placement lights up the restore-size/position button without polluting manual-drag memory; dragging away transitions cleanly into normal manual-drag tracking.
