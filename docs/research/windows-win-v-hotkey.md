# Intercepting Windows Win+V for GoPaste's Main Panel hotkey

Research date: 2026-12-30. Machine probed: Windows 11 Pro build 26200 (NT 10.0.26200), medium integrity (S-1-16-8192), GoPaste + PowerToys running, clipboard history enabled (`HKCU\Software\Microsoft\Clipboard\EnableClipboardHistory = 1`, `ShellHotKeyUsed = 1`).

## Summary / verdict

- **`RegisterHotKey(MOD_WIN, 'V')` cannot be used as-is.** Microsoft's docs state that Windows-key combinations are "reserved for use by the operating system" ([RegisterHotKey](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-registerhotkey)), and an empirical probe returned `ERROR_HOTKEY_ALREADY_REGISTERED` (1409). NSGo's `desktop.RegisterHotKey` maps `meta` to `MOD_WIN` and would surface this as `HotKeyTaken` (`nsgo@v0.8.0/internal/platform/windows/hotkey.go:18-60`).
- **A user-level `WH_KEYBOARD_LL` hook can see and suppress Win+V from an unelevated process.** Verified empirically on this machine. The subtlety: swallowing only `V` makes Windows open the **Start menu** when `Win` is released; the hook must also neutralize that (inject a tagged "menu mask" key, as AutoHotkey does). A probe using an unassigned `VK 0xE8` mask key prevented the Start menu while still swallowing both `V` events.
- **No documented, supported API lets an application take over Win+V.** PowerToys itself uses Win+Shift+V for Advanced Paste and remaps keys through a low-level hook, not a takeover API.
- **Disabling clipboard history is not a clean solution.** Settings-off + `EnableClipboardHistory=0` does not reliably free Win+V (the shell still consumes it; `ShellHotKeyUsed=1` was observed alongside `EnableClipboardHistory=0` in the Tools3000 issue), and Microsoft's own support page says pressing Win+V when history is off shows the "Turn on" prompt. A machine policy (`AllowClipboardHistory=0`) plus sign-out may release it (user report), but that is admin/policy work and an OS-settings mutation.
- **Most elegant for GoPaste:** keep the default `alt+v` and NSGo `RegisterHotKey` path untouched, and add an **opt-in** reserved-hotkey grabber adapter in `internal/platform/` (DIP port in `internal/domain/clip`, injected from `cmd/gopaste/main.go`) used only when the user explicitly records `meta+v` on Windows. It is a scoped, deliberate exception to ADR-0005's "zero global keyboard hooks" stance and should be recorded in a new ADR. Cost: roughly 150-250 lines of Windows adapter + ~50-100 lines UI wiring + tests.

## Mechanism comparison

| Mechanism | Feasible on Win10/11? | Privilege / elevation | Can suppress Win+V? | Caveats | Code cost in this repo |
|---|---|---|---|---|---|
| `RegisterHotKey(MOD_WIN, V)` | No while shell owns Win+V | User | No (fails 1409) | Docs reserve Win-key combos for the OS; NSGo already reports `HotKeyTaken` | Zero (already fails cleanly) |
| Disable clipboard history, then `RegisterHotKey(MOD_WIN, V)` | Unreliable | User (Settings) / admin (policy) | Only after state change | Mutates user's OS settings; Settings toggle alone does not free it; inconsistent reports; relogin needed for policy path; `EnableClipboardHistory` is undocumented | Low, but bad UX and fragile |
| `WH_KEYBOARD_LL` low-level hook | Yes (probed) | User; elevated windows need matching elevation | Yes | Start-menu side effect; `LowLevelHooksTimeout` silent removal; must return fast; UIPI limit with elevated windows; global keyboard hook may draw AV/anti-cheat scrutiny | Medium: ~150-250 lines adapter + UI/tests; conflicts with ADR-0005 unless opt-in |
| `WH_KEYBOARD` (non-low-level) | No | 鈥?| Requires DLL injection | Docs: global hooks must be in DLLs; UIPI blocks injection | Not viable |
| Raw Input (`RegisterRawInputDevices`, maybe `RIDEV_INPUTSINK`) | Receives only | User | **No** | Docs: raw input monitors asynchronously; cannot stop shell from seeing Win+V | Not viable for suppression |
| Keyboard filter / class driver (e.g. Interception) | Yes, but kernel driver | Admin install + signed driver | Yes (below hook layer) | Kernel driver signing/attestation, install/reboot, BSOD/anti-cheat risk; massive overkill | Very high / out of scope |
| Shell/AppUserModel/supported extension | No such API found | 鈥?| No | RegisterHotKey docs + PowerToys/AHK behavior show no supported takeover path | N/A |

## Detailed evidence

### 1. `RegisterHotKey` with `MOD_WIN` + `V`

- [RegisterHotKey docs](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-registerhotkey): `MOD_WIN` 鈥?"Keyboard shortcuts that involve the WINDOWS key are reserved for use by the operating system." The same page notes "some pre-existing, default hotkeys registered by the OS (such as PrintScreen...) may be overridden by another hot key registration when one of the app's windows is in the foreground"; this did **not** help for Win+V in our probe.
- NSGo v0.8.0 `internal/platform/windows/hotkey.go:18-29,47-60`: `modWin = 0x0008`, `modNoRepeat = 0x4000`, `errHotKeyAlreadyRegistered = 1409` -> `driver.HotKeyTaken`. So `desktop.RegisterHotKey(cx, "meta+v", fn)` fails as `HotKeyTaken`.
- **Empirical probe** (tiny Go program calling `RegisterHotKey(0, 1, mods, vk)`; transient, unregistered immediately):

| Shortcut | Result |
|---|---|
| `MOD_WIN + V` and `MOD_WIN|MOD_NOREPEAT + V` | **FAIL 1409** ("Hot key is already registered.") |
| `MOD_WIN + SHIFT + V` | FAIL 1409 (PowerToys Advanced Paste default; see [PowerToys docs](https://learn.microsoft.com/en-us/windows/powertoys/advanced-paste)) |
| `MOD_WIN + E`, `MOD_WIN + C` | FAIL 1409 (shell-reserved) |
| `MOD_ALT + V` | FAIL 1409 (running GoPaste holds default `alt+v`) |
| `MOD_WIN + F9`, `Ctrl+Alt+Shift+F9`, `Alt+Shift+F10` | **SUCCESS** (control: arbitrary Win combos register; only shell-held ones fail) |

### 2. `WH_KEYBOARD_LL` low-level keyboard hook

Primary-source facts:

- [LowLevelKeyboardProc](https://learn.microsoft.com/en-us/windows/win32/winmsg/lowlevelkeyboardproc): hook is called "in the context of the thread that installed it... the thread that installed the hook must have a message loop." Return nonzero to prevent the message reaching the rest of the hook chain or target window. Callback must complete in less than `LowLevelHooksTimeout` (`HKCU\Control Panel\Desktop`, ms); on Windows 7+ "the hook is silently removed without being called. There is no way for the application to know whether the hook is removed." Windows 10 1709+ caps the timeout at 1000 ms. Docs recommend a dedicated thread that hands work to a worker and returns immediately.
- [SetWindowsHookExA](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-setwindowshookexa): `WH_KEYBOARD_LL` is **global only**, and low-level hooks are not injected into other processes (the callback runs on the installing thread); scope is threads "in the same desktop as the calling thread"; global hooks are "a shared resource" and "should be restricted to special-purpose applications."
- [About Hooks](https://learn.microsoft.com/en-us/windows/win32/winmsg/about-hooks): "Hooks tend to slow down the system because they increase the amount of processing the system must perform for each message. You should install a hook only when necessary, and remove it as soon as possible."
- **Elevation / UIPI:** [PowerToys Keyboard Manager troubleshooting](https://learn.microsoft.com/en-us/windows/powertoys/keyboard-manager): "Remapping won't work on an app or window if that window is running in administrator (elevated) mode and PowerToys is not running as administrator." AutoHotkey's [FAQ](https://www.autohotkey.com/docs/v2/FAQ.htm) similarly says "a non-elevated program cannot spy on input intended for an elevated program" and recommends UI Access or running as administrator. I did not find a Microsoft Win32 doc sentence specifically about `WH_KEYBOARD_LL` vs elevated foreground windows; the PowerToys/AHK docs are the strongest primary-adjacent evidence. Secure desktop/UAC/lock screen is a different desktop and is out of reach (SetWindowsHookEx scope + PowerToys docs: doesn't work on password screens).
- **Hook removal:** PowerToys PR [#49654](https://github.com/microsoft/PowerToys/pull/49654) confirms "Windows silently unregisters a low-level hook whose callback exceeds `LowLevelHooksTimeout` (300 ms by default). There is no notification and no API to ask whether an HHOOK is still installed" and adds a reinstall watchdog. Treat 300 ms as observed/PowerToys-stated; Microsoft docs only state the cap (1000 ms).
- **AutoHotkey confirms the Start-menu problem and the mask-key solution:** AHK docs ([Hotkeys](https://www.autohotkey.com/docs/v2/Hotkeys.htm)): "Pressing a hotkey which includes Win may result in extra simulated keystrokes (Ctrl by default). See A_MenuMaskKey." Source `source/hotkey.cpp` says Win hotkeys require the keyboard hook "to prevent the Start Menu from appearing" and `source/hook.cpp` has `sDisguiseNextMenu` / "disguise the next up-event for lwin/rwin to suppress Start Menu." AHK's `$` prefix forces the keyboard hook ([docs](https://www.autohotkey.com/docs/v2/Hotkeys.htm)); `#v`/`$#v` hotkeys therefore use the hook.
- **Empirical probes** (all transient, self-unhooking Go programs on this machine):
  1. Hook installed unelevated with a dedicated `LockOSThread` goroutine + `PeekMessageW`/`GetMessageW` loop; sent Win down, V down, V up, Win up via `SendInput`. Callback saw `VK 0x56` down/up with `VK_LWIN` held and returned 1 to swallow (events had `LLKHF_INJECTED`, `flags=0x10/0x90` because they were synthesized; a physical keyboard would not set `LLKHF_INJECTED`). Result: both V events swallowed, **but foreground changed from OpenCode (`RuneWindow`) to `SearchHost.exe` / `Windows.UI.Core.CoreWindow` 鈥?the Start menu opened.**
  2. Same hook, but on swallowing V-down it injected an unassigned key `VK 0xE8` down/up tagged with a unique `dwExtraInfo` (own hook ignores that tag). Result: both V events swallowed and foreground **stayed** on OpenCode (Start menu did not open). This is the AHK-style "menu mask key" technique (also described by the Tools3000 issue below as `suppressWinStartMenu`/`kInternalKeyboardExtraInfoTag`).
- **AV / anti-cheat:** no primary-source measurement; Microsoft's own docs warn hooks slow the system and should be special-purpose. ADR-0005 (`docs/adr/0005-windows-focus-restore-and-nonactivating-preview.md:7`) already records the repo's concern about "antivirus/anti-cheat friction" from `WH_KEYBOARD_LL`. An opt-in, only-while-selected hook is much lower risk than the rejected always-on input-forwarding design, but this remains a judgment call.

### 3. Disabling Windows clipboard history

- Microsoft support [Using the clipboard](https://support.microsoft.com/en-us/windows/apps/using-the-clipboard): "To turn your clipboard on for the first time, select Windows logo key + V, and then select Turn on." So Win+V is a shell-owned entry point even when history is off.
- Documented policy: [Policy CSP 鈥?Experience AllowClipboardHistory](https://learn.microsoft.com/en-us/windows/client-management/mdm/policy-csp-experience) (`HKLM\Software\Policies\Microsoft\Windows\System\AllowClipboardHistory = 0`, device scope, admin/Intune).
- This machine currently has `HKCU\Software\Microsoft\Clipboard\EnableClipboardHistory = 1` and `ShellHotKeyUsed = 1` (undocumented value name; only observed, semantics not documented by Microsoft).
- Issues: [Ditto #777](https://github.com/sabrogden/Ditto/issues/777) (Win11 24H2: Win+V register fails; workarounds require disabling clipboard history and/or `IsCloudAndHistoryFeatureAvailable=0` and restarting explorer; one user reports it only worked after setting both HKCU `EnableClipboardHistory=0` **and** HKLM `AllowClipboardHistory=0`, then signing out). Contra: [Tools3000 #482](https://github.com/yuan278501381/Tools3000/issues/482) observed `EnableClipboardHistory=0, ShellHotKeyUsed=1` and Win+V still leaking to the Windows shell clipboard panel. Verdict: not reliable, not user-level, and hostile UX for a clipboard app.

### 4. What handles Win+V

- Clipboard history is a Windows shell feature ([support article](https://support.microsoft.com/en-us/windows/apps/using-the-clipboard)); Win+V is a shell hotkey. Evidence that another desktop registration owns it: `RegisterHotKey(MOD_WIN, V)` fails 1409 while `MOD_WIN+F9` succeeds; `ShellHotKeyUsed=1` in HKCU\Software\Microsoft\Clipboard. On this machine `explorer.exe`, `ShellExperienceHost.exe`, and `TextInputHost.exe` (`MicrosoftWindows.Client.CBS`) are running.
- **Uncertainty:** I could not empirically confirm the exact popup process. Two attempts sending Win+V via `SendInput` produced no visible top-level window change (possibly the flyout is non-activating/pre-created or synthetic input is ignored), so I did not verify whether `TextInputHost.exe` or `ShellExperienceHost.exe` hosts the Win11 clipboard history UI. Treat the specific host process as unconfirmed; the shell ownership of the shortcut is well supported.

### 5. NSGo v0.8.0 and GoPaste's hosting options

- Public API: `desktop.RegisterHotKey` only (`nsgo@v0.8.0/desktop/app.go:196`); no public low-level keyboard hook or suppression API. NSGo's only `SetWindowsHookExW` is an internal `WH_MOUSE_LL` pointer watch (`internal/platform/windows/pointerwatch.go`), and raw keyboard input exists internally for gamepad/pointer-lock/embedded keys 鈥?Go's `internal/` rule prevents GoPaste importing them.
- NSGo's pointer watch is a useful **design precedent** (`pointerwatch.go:17-21,51-53,190-241`): one process-wide hook, dedicated `runtime.LockOSThread` goroutine with its own `PeekMessageW`/`GetMessageW` loop, callback registered once via `sync.OnceValue(syscall.NewCallback(...))`, callback only does a non-blocking send to a buffered channel and otherwise returns fast.
- GoPaste already has exactly this pattern in `internal/platform/focus_windows.go:327-449` (`SetWinEventHook` + dedicated message-loop thread with `PeekMessageW`, `GetMessageW`, `PostThreadMessageW(WM_QUIT)`), plus `SendInput` in `internal/platform/paster_windows.go:40-79`. So the hook adapter fits existing files and style.
- **ADR-0005 constraint:** `docs/adr/0005-windows-focus-restore-and-nonactivating-preview.md:3,7,13` explicitly chose **zero global `WH_KEYBOARD_LL`/`WH_MOUSE_LL` hooks** and rejected hooks for input forwarding (~500 lines, AV/anti-cheat friction, UIPI). Any Win+V hook is a qualification of that decision and needs an ADR update explaining it is opt-in and scoped to a single reserved shortcut.
- Settings/UI today: default `alt+v` on Windows (`internal/ui/platform_defaults.go:9-13`); domain already accepts `meta` as a modifier (`internal/domain/clip/settings.go:124-145,216-235`); NSGo's recorder returns `"meta+v"` (`core/keys.go:174-186`) and labels it `Win+V` (`core/keys_test.go:558`). Registration flow is `registerHotKey` + `bindHotKeyEffect` in `internal/ui/settings.go:206-272`; a taken key keeps the old working hotkey and shows `SettingsHotkeyTaken`.
- Tests: `cmd/gopaste/settings_app_test.go:122-233` drives rebind via `nsgotest.HotKeyTaken("alt+x")` and `app.HotKey(...)`. `nsgotest.HotKey` only dispatches shortcuts registered through NSGo's hotkey table (`nsgo@v0.8.0/nsgotest/reports.go:573-593`), so a grabber path needs a fake grabber in tests.

## Go-specific pitfalls for `WH_KEYBOARD_LL`

- `syscall.NewCallback` docs (`C:\Program Files\Go\src\syscall\syscall_windows.go:228-246`): limited callbacks per process, memory never released, at least 1024 guaranteed; runtime `cb_max = 2000` (`runtime\zcallback_windows.go:5`). => Create the callback **once** (package-level/`sync.OnceValue`, as NSGo does), never per registration.
- The callback runs on the installing thread, so lock an OS thread with `runtime.LockOSThread` and pump messages; create the queue first with `PeekMessageW` before publishing the thread ID (NSGo pointerwatch comment lines 195-199).
- Do not allocate/block/call back into Go UI code inside the hook callback. Extract `KBDLLHOOKSTRUCT` and copy fields during the callback (pointer is only valid while it runs), enqueue non-blockingly, let a worker goroutine run GoPaste's toggle via the NSGo UI thread (e.g. `a.root.Run(a.toggleMainPanel)`, the pattern already used in `settings.go:258`).
- `KBDLLHOOKSTRUCT.dwExtraInfo` / `LLKHF_INJECTED`: ignore your own injected mask key by unique `dwExtraInfo` tag (and avoid swallowing synthetic Win+V from other tools / your own Auto-Paste path).
- Known Go callback issue example: [golang/go#59650](https://github.com/golang/go/issues/59650) (closed for missing info) shows hook callbacks silently not firing without a message loop; NSGo's pointerwatch and GoPaste's focus tracker are better local references.

## Recommended approach for GoPaste

> **Superseded by [ADR-0007](../adr/0007-win-v-takeover-via-keyboard-hook.md):** The final implementation uses a dedicated Windows-only **Take over Win+V** switch (Settings.TakeOverWinV), clip.ReservedShortcutGrabber, preserved custom Settings.HotKey, SendInput mask-key injection (tagged with dwExtraInfo), Shift/Ctrl/Alt exclusion, GetAsyncKeyState validation, and oot.Post dispatch. The original pre-grilling recommendation is kept below for research history.

1. **Keep defaults unchanged.** `alt+v` and all non-reserved shortcuts keep using NSGo `desktop.RegisterHotKey`. No hook is installed unless the user explicitly selects `Win+V` on Windows, so ADR-0005's hook-free default remains true.
2. **Add a tiny domain port** in `internal/domain/clip` (pure Go), e.g. `ReservedHotKeyGrabber` with `Grab(key string, fn func()) bool` / `Release()` (naming up to the implementer). Keeps UI independent of Win32 per `docs/adr/0001-lightweight-dip-architecture.md`.
3. **Implement the adapter** in `internal/platform/` (`reserved_hotkey_windows.go` + `_other.go` stub), with a compile-time `var _ clip.ReservedHotKeyGrabber = ...` check beside it (same convention as `paster_windows.go:54-59`). Mirror `focus_windows.go`'s dedicated `LockOSThread` + `PeekMessageW`/`GetMessageW` loop. Match `VK_LWIN`/`VK_RWIN` held + `V` down/up, swallow both V events, inject a tagged menu-mask key (unassigned `VK 0xE8` or AHK-style mask key) so the Start menu does not open, ignore repeats, release/unhook on `Release()`/process exit. Use a single process-wide callback. Optional watchdog to reinstall if Windows silently drops the hook (PowerToys PR #49654).
4. **Wire through `cmd/gopaste/main.go`** like `platform.NewFocusRestorer()` today: `ui.WithReservedHotKeyGrabber(platform.NewReservedHotKeyGrabber())` in `appWithOptions`.
5. **UI flow in `internal/ui/settings.go`:** in `registerHotKey`, if `key` normalizes to `meta+v` on Windows and the grabber is attached, use it; otherwise try NSGo `desktop.RegisterHotKey` and, on `HotKeyTaken`, fall back to the grabber if it supports the key. Keep the existing "candidate first, promote on success, keep previous on failure" state machine from `bindHotKeyEffect`; report failure as `SettingsHotkeyUnsupported`/`SettingsHotkeyTaken` as today. Persist `HotKey: "meta+v"` unchanged. The recorder/domain/label already produce and display `Win+V`; optionally add one settings hint (e.g. "GoPaste will replace Windows clipboard history for Win+V") and warn that elevated windows may not be intercepted.
6. **Tests:** add a headless `settings_app_test.go` case using a fake grabber: recording `meta+v` calls `Grab`, invokes the callback (fake trigger), toggles Main Panel, persists across restart, and releases when switching back to `alt+v`; failure path keeps the previous shortcut. Assert the grabber is never used for `alt+v` or non-Windows envs.
7. **Docs:** add an ADR qualifying ADR-0005 (opt-in hook limited to reserved OS shortcut), and note the UIPI/elevation and Windows-update caveats in `docs/agents/nsgo-gotchas.md` or the ADR.

If a hook is judged unacceptable for the product, the clean alternative is to **not offer Win+V at all** and keep documenting Windows clipboard history as owning it; the disabled-history/registry route should be rejected.

## Could not verify / uncertainties

- Exact process hosting the Win11 clipboard history flyout (likely shell XAML/host; not empirically observed here).
- Whether `HKCU\Software\Microsoft\Clipboard\ShellHotKeyUsed` has documented semantics (observed only).
- Whether the mask-key technique works identically on all Windows 10/11 builds, with other keyboard layouts, or with third-party hooks (e.g. PowerToys Keyboard Manager) active; only one Win11 26200 machine was probed.
- Exact UIPI behavior for `WH_KEYBOARD_LL` on elevated foreground windows from a Microsoft Win32 doc (evidence is PowerToys/AHK docs, not a direct Win32 spec sentence).
- Antivirus/SmartScreen/anti-cheat reputation impact of a signed GoPaste binary installing a keyboard hook (no primary measurement).
