# Opt-in Win+V Takeover via User-Level Keyboard Hook

On Windows, `Win+V` is a **Reserved Shortcut** owned by the shell, so `RegisterHotKey(MOD_WIN, V)` fails with `ERROR_HOTKEY_ALREADY_REGISTERED` (1409). GoPaste keeps `Alt+V` as its default shortcut and offers an opt-in **Take over Win+V** switch in Settings → Interaction (Windows only). While enabled, a `WH_KEYBOARD_LL` adapter in `internal/platform/` swallows bare `Win+V` (ignoring `Win+Shift+V`, `Win+Ctrl+V`, `Win+Alt+V`, and other modifier chords), injects a tagged `VK 0xE8` menu-mask key via `SendInput` so the Start menu does not open, unregisters the `RegisterHotKey` shortcut, and grays the Global Shortcut row as `Win+V` while preserving the user's saved shortcut for when the switch is turned off. This qualifies ADR-0005's zero-hook default: the hook exists only while the user explicitly enables the switch and is scoped to a single reserved shortcut.

## Considered Options

- **`RegisterHotKey` with `MOD_WIN` + `V`**: Rejected because Windows reserves Windows-key combinations for the OS; empirical probe returns `1409`.
- **Disable Windows clipboard history (Settings or policy) and register `Win+V`**: Rejected because it mutates OS settings, is unreliable at user level, and needs administrator policy plus re-login in the worst case.
- **Kernel keyboard filter driver (e.g. Interception) or elevated helper process**: Rejected as disproportionate (driver signing, admin install, antivirus/anti-cheat risk) for a single optional shortcut.
- **Recording `Win+V` through the existing hotkey recorder**: Rejected in favor of a dedicated switch so the Global Shortcut row can stay grayed and the user's previous custom shortcut is preserved.

## Consequences

- No administrator rights are required. When an elevated window has focus, Windows UIPI prevents the unelevated hook from seeing the key; GoPaste cannot detect that press, so Windows clipboard history handles it natively and no notification is shown. The switch's detail text states this.
- Left and right Windows keys are tracked separately, and `vkV` down re-verifies live modifier state with `GetAsyncKeyState` so dropped key-ups across lock screen, UAC, or elevated windows never leave plain `v` stuck, and `Shift`/`Ctrl`/`Alt` chords pass through untouched.
- If grabbing or persisting fails when the switch is toggled, the UI state stays aligned with the actual active hook/shortcut (enabling failure keeps the switch off and the previous shortcut active; disabling failure keeps the switch on and the hook active) and Settings shows an inline error on Windows. If a persisted takeover fails at startup on Windows, GoPaste clears the flag, restores the saved shortcut, and shows an inline error; on non-Windows platforms a persisted flag is silently cleared without showing a Windows error.
- The low-level hook callback is created once with `sync.OnceValue(syscall.NewCallback(...))`, receives `lParam` as `uintptr` (never `unsafe.Pointer`), calls `SendInput` for the tagged mask key (ignored via `dwExtraInfo`, not blanket `LLKHF_INJECTED` filtering so synthetic `Win+V` tests and remappers work consistently) plus a non-blocking enqueue, and returns promptly while a worker goroutine dispatches `root.Post(a.toggleMainPanel)`. All Win32 symbols are resolved during `Grab()`.
- `cx.Cleanup` releases the grabber when the app scope tears down; `Release()` holds the grabber mutex through thread exit and worker exit so concurrent `Grab()`/`Release()` cannot overlap or fire after returning. A package-level `atomic.Pointer` `CompareAndSwap` prevents a second instance from silently clobbering an active hook.
- The research notes, probes, and Windows caveats live in `docs/research/windows-win-v-hotkey.md`.
