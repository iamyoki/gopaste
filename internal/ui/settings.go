package ui

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

// settingsWriter serializes background settings writes off the NSGo UI
// goroutine while coalescing rapid resize updates and flushing on shutdown.
type settingsWriter struct {
	mu      sync.Mutex
	store   clip.SettingsStore
	pending *clip.Settings
	running bool
	done    chan struct{}
}

func newSettingsWriter(store clip.SettingsStore) *settingsWriter {
	return &settingsWriter{store: store}
}

func (w *settingsWriter) enqueue(s clip.Settings) {
	if w == nil || w.store == nil {
		return
	}
	cp := s
	w.mu.Lock()
	w.pending = &cp
	if w.running {
		w.mu.Unlock()
		return
	}
	w.running = true
	w.done = make(chan struct{})
	w.mu.Unlock()
	go w.drain()
}

func (w *settingsWriter) drain() {
	for {
		w.mu.Lock()
		next := w.pending
		w.pending = nil
		if next == nil {
			w.running = false
			done := w.done
			w.done = nil
			w.mu.Unlock()
			if done != nil {
				close(done)
			}
			return
		}
		store := w.store
		w.mu.Unlock()
		_ = store.SaveSettings(context.Background(), *next)
	}
}

func (w *settingsWriter) flush() {
	if w == nil || w.store == nil {
		return
	}
	for {
		w.mu.Lock()
		if w.running {
			done := w.done
			w.mu.Unlock()
			if done != nil {
				<-done
			}
			continue
		}
		next := w.pending
		w.pending = nil
		store := w.store
		w.mu.Unlock()
		if next == nil {
			return
		}
		_ = store.SaveSettings(context.Background(), *next)
	}
}

func formatAppVersion(info core.AppInfo) string {
	ver := strings.TrimSpace(info.Version)
	if ver == "" {
		return "dev"
	}
	if !strings.HasPrefix(ver, "v") {
		ver = "v" + ver
	}
	if info.Development {
		return ver + " (dev)"
	}
	return ver
}

// SettingsSection builds an optional additional FormSection inside the
// Settings window (used as an extension seam for GitHub Sync in #8).
type SettingsSection func(cx *core.Scope) core.Node

// WithSettingsStore attaches the SettingsStore used to load and persist preferences.
func WithSettingsStore(store clip.SettingsStore) AppOption {
	return func(a *App) {
		a.settingsStore = store
	}
}

// WithSettingsSection appends an optional section builder to the Settings window.
func WithSettingsSection(fn SettingsSection) AppOption {
	return func(a *App) {
		if fn != nil {
			a.settingsSections = append(a.settingsSections, fn)
		}
	}
}

// WithLaunchAtLoginFunc overrides desktop.SetLaunchAtLogin (used by headless tests).
func WithLaunchAtLoginFunc(fn func(cx *core.Scope, on bool)) AppOption {
	return func(a *App) {
		a.launchAtLoginFn = fn
	}
}

type hotKeyRegistration struct {
	scope   *core.Scope
	handle  *desktop.HotKey
	key     string
	persist bool
}

type settingsState struct {
	prefs               *core.Signal[clip.Settings]
	activeHotKey        *core.Signal[string]
	hotkeyDraft         *core.Signal[string]
	hotkeyRecording     *core.Signal[bool]
	hotkeyError         *core.Signal[string]
	maxStorageDraft     *core.Signal[int64]
	storageStats        *core.Signal[clip.StorageStats]
	dataDirSize         *core.Signal[int64]
	dataDirExists       *core.Signal[bool]
	appIconDirSize      *core.Signal[int64]
	appIconDirExists    *core.Signal[bool]
	dragExportDirSize   *core.Signal[int64]
	dragExportDirExists *core.Signal[bool]
	dirSizeGen          uint64
	deleteMenuOpen      *core.Signal[bool]
	deleteConfirmOpen   *core.Signal[bool]
	deletePendingRange  *core.Signal[clip.DeleteRange]
	deletePendingCount  *core.Signal[int]
	retError            *core.Signal[string]
	winVError           *core.Signal[string]
	hotKeyReg           *core.Signal[*hotKeyRegistration]
	window              *desktop.Window
	hotKeyScope         *core.Scope
}

func (a *App) loadInitialSettings(cx *core.Scope) (clip.Settings, bool) {
	defaultKey := defaultHotKey(cx.Env().OS())
	prefs := clip.DefaultSettings(defaultKey)
	found := false

	if a.settingsStore != nil {
		if saved, ok, err := a.settingsStore.LoadSettings(context.Background()); err == nil && ok {
			saved.HotKey = clip.NormalizeHotKey(saved.HotKey)
			if saved.Validate() == nil {
				prefs = saved
				found = true
			}
		}
	}
	return prefs, found
}

func (a *App) initSettingsWithPrefs(cx *core.Scope, prefs clip.Settings, found bool) {
	st := &settingsState{
		prefs:               core.NewSignal(cx, prefs),
		activeHotKey:        core.NewSignal(cx, prefs.HotKey),
		hotkeyDraft:         core.NewSignal(cx, prefs.HotKey),
		hotkeyRecording:     core.NewSignal(cx, false),
		hotkeyError:         core.NewSignal(cx, ""),
		maxStorageDraft:     core.NewSignal(cx, prefs.EffectiveMaxStorageBytes()),
		storageStats:        core.NewSignal(cx, clip.StorageStats{}),
		dataDirSize:         core.NewSignal(cx, int64(0)),
		dataDirExists:       core.NewSignal(cx, false),
		appIconDirSize:      core.NewSignal(cx, int64(0)),
		appIconDirExists:    core.NewSignal(cx, false),
		dragExportDirSize:   core.NewSignal(cx, int64(0)),
		dragExportDirExists: core.NewSignal(cx, false),
		deleteMenuOpen:      core.NewSignal(cx, false),
		deleteConfirmOpen:   core.NewSignal(cx, false),
		deletePendingRange:  core.NewSignal(cx, clip.DeleteRange(0)),
		deletePendingCount:  core.NewSignal(cx, 0),
		retError:            core.NewSignal(cx, ""),
		winVError:           core.NewSignal(cx, ""),
		hotKeyReg:           core.NewSignalFunc[*hotKeyRegistration](cx, nil, nil),
	}
	a.settings = st

	cx.Cleanup(func() {
		if a.reservedShortcut != nil {
			a.reservedShortcut.Release()
		}
	})
	a.bindHotKeyEffect(cx)
	if prefs.TakeOverWinV && cx.Env().OS() == core.OSWindows && a.grabWinV() {
		// Win+V is taken over; no NSGo global hotkey is registered.
	} else {
		if prefs.TakeOverWinV {
			prefs.TakeOverWinV = false
			st.prefs.Set(prefs)
			_ = a.persistSettings(prefs)
			if cx.Env().OS() == core.OSWindows {
				st.winVError.Set(locales.SettingsWinVTaken(cx))
			}
		}
		a.registerHotKey(prefs.HotKey, false)
	}

	// On first run (no persisted settings), seed the login-item toggle from the OS.
	if !found && a.launchAtLoginFn == nil {
		desktop.LaunchAtLogin(cx, func(on bool) {
			if st.prefs.GetUntracked().LaunchAtLogin == on {
				return
			}
			cur := st.prefs.GetUntracked()
			cur.LaunchAtLogin = on
			st.prefs.Set(cur)
		})
	}
}

func (a *App) bindHotKeyEffect(cx *core.Scope) {
	st := a.settings
	cx.Effect(func() {
		reg := st.hotKeyReg.Get()
		if reg == nil || reg.handle == nil {
			return
		}
		state := reg.handle.State()
		switch state {
		case core.HotKeyPending:
			return
		case core.HotKeyRegistered:
			// Promote the newly registered candidate scope and dispose the old one.
			if st.hotKeyScope != nil && st.hotKeyScope != reg.scope {
				st.hotKeyScope.Dispose()
			}
			st.hotKeyScope = reg.scope
			a.hotKey = reg.handle
			st.activeHotKey.Set(reg.key)
			if reg.persist {
				reg.persist = false
				cur := st.prefs.GetUntracked()
				cur.HotKey = reg.key
				if err := a.persistSettings(cur); err != nil {
					st.hotkeyError.Set(err.Error())
					return
				}
				st.prefs.Set(cur)
				st.hotkeyDraft.Set(reg.key)
			}
			st.hotkeyError.Set("")
		case core.HotKeyTaken, core.HotKeyUnsupported:
			// Keep the previous working hotkey scope alive; only dispose the failed candidate.
			if reg.scope != nil && reg.scope != st.hotKeyScope {
				reg.scope.Dispose()
				reg.scope = nil
			}
			label := a.formatKeyLabel(cx, reg.key)
			if state == core.HotKeyTaken {
				st.hotkeyError.Set(locales.SettingsHotkeyTaken(cx, label))
			} else {
				st.hotkeyError.Set(locales.SettingsHotkeyUnsupported(cx, label))
			}
		}
	})
}

func (a *App) registerHotKey(key string, persist bool) {
	if a.root == nil || a.settings == nil {
		return
	}
	st := a.settings
	a.root.Run(func() {
		// Register in a fresh child scope FIRST so any existing working hotkey
		// remains active if the candidate is taken or unsupported.
		child := a.root.Child()
		child.Run(func() {
			hk := desktop.RegisterHotKey(child, key, a.toggleMainPanel)
			st.hotKeyReg.Set(&hotKeyRegistration{
				scope:   child,
				handle:  hk,
				key:     key,
				persist: persist,
			})
		})
	})
}

func (a *App) grabWinV() bool {
	if a.reservedShortcut == nil {
		return false
	}
	return a.reservedShortcut.Grab(clip.WinVShortcut, func() {
		if a.root != nil {
			a.root.Post(a.toggleMainPanel)
		}
	})
}

func (a *App) releaseRegisteredHotKey() {
	st := a.settings
	if st == nil {
		return
	}
	if reg := st.hotKeyReg.GetUntracked(); reg != nil && reg.scope != nil {
		if reg.scope != st.hotKeyScope {
			reg.scope.Dispose()
		}
		reg.scope = nil
	}
	if st.hotKeyScope != nil {
		st.hotKeyScope.Dispose()
		st.hotKeyScope = nil
	}
	st.hotKeyReg.Set(nil)
	a.hotKey = nil
}

func (a *App) winVTakenOver(cx *core.Scope) bool {
	if a.settings == nil || cx.Env().OS() != core.OSWindows {
		return false
	}
	return a.settings.prefs.Get().TakeOverWinV
}

func (a *App) winVTakenOverUntracked(cx *core.Scope) bool {
	if a.settings == nil || cx.Env().OS() != core.OSWindows {
		return false
	}
	return a.settings.prefs.GetUntracked().TakeOverWinV
}

func (a *App) setTakeOverWinV(cx *core.Scope, on bool) {
	if a.settings == nil {
		return
	}
	st := a.settings
	cur := st.prefs.GetUntracked()
	if cur.TakeOverWinV == on {
		return
	}
	if on {
		if cx.Env().OS() != core.OSWindows || !a.grabWinV() {
			st.winVError.Set(locales.SettingsWinVTaken(cx))
			return
		}
		next := cur
		next.TakeOverWinV = true
		if err := a.persistSettings(next); err != nil {
			if a.reservedShortcut != nil {
				a.reservedShortcut.Release()
			}
			st.winVError.Set(err.Error())
			return
		}
		a.releaseRegisteredHotKey()
		st.prefs.Set(next)
		st.hotkeyRecording.Set(false)
		st.hotkeyError.Set("")
		st.winVError.Set("")
		return
	}
	next := cur
	next.TakeOverWinV = false
	if err := a.persistSettings(next); err != nil {
		st.winVError.Set(err.Error())
		return
	}
	if a.reservedShortcut != nil {
		a.reservedShortcut.Release()
	}
	st.prefs.Set(next)
	st.winVError.Set("")
	st.hotkeyRecording.Set(false)
	if next.HotKey != "" {
		a.registerHotKey(next.HotKey, false)
	}
}

// OpenSettings opens the single-instance Settings window, or shows and focuses
// it if it is already open (preserving any unsaved drafts).
func (a *App) OpenSettings() {
	if a.root == nil || a.settings == nil {
		return
	}
	st := a.settings
	if st.window != nil && !st.window.Closed() {
		a.refreshNotificationPermission(a.root)
		a.refreshAccessibilityPermission(a.root)
		a.refreshStorageInfo(a.root)
		st.window.Show()
		st.window.Focus()
		return
	}

	cur := st.prefs.GetUntracked()
	st.hotkeyDraft.Set(st.activeHotKey.GetUntracked())
	st.hotkeyRecording.Set(false)
	st.maxStorageDraft.Set(cur.EffectiveMaxStorageBytes())
	st.deleteMenuOpen.Set(false)
	st.deleteConfirmOpen.Set(false)
	a.refreshStorageInfo(a.root)

	win := desktop.OpenWindow(a.root, desktop.WindowOptions{
		Title:  locales.SettingsTitle(a.root),
		Width:  460,
		Height: 660,
		Key:    "gopaste-settings",
	}, a.settingsWindowView)
	st.window = win
	a.refreshNotificationPermission(a.root)
	a.refreshAccessibilityPermission(a.root)
	if win != nil {
		win.OnClose(a.root, func() {
			if st.window == win {
				st.window = nil
			}
		})
	}
}

func (a *App) applyHotKey(cx *core.Scope, raw string) {
	if a.settings == nil || a.winVTakenOverUntracked(cx) {
		return
	}
	st := a.settings
	normalized := clip.NormalizeHotKey(raw)
	candidate := st.prefs.GetUntracked()
	candidate.HotKey = normalized
	if err := candidate.Validate(); err != nil {
		st.hotkeyError.Set(locales.SettingsHotkeyInvalid(cx))
		return
	}
	prev := st.activeHotKey.GetUntracked()
	if normalized == prev {
		st.hotkeyDraft.Set(normalized)
		st.hotkeyError.Set("")
		return
	}
	st.hotkeyError.Set("")
	a.registerHotKey(normalized, true)
}

func (a *App) resetHotKey(cx *core.Scope) {
	if a.winVTakenOverUntracked(cx) {
		return
	}
	defaultKey := defaultHotKey(cx.Env().OS())
	a.applyHotKey(cx, defaultKey)
}

func (a *App) appIconCacheDir(cx *core.Scope) string {
	if a.appIcons != nil && strings.TrimSpace(a.appIcons.cacheDir) != "" {
		return a.appIcons.cacheDir
	}
	if cx != nil {
		if baseDir := strings.TrimSpace(cx.CacheDir()); baseDir != "" {
			return filepath.Join(baseDir, "appicons")
		}
	}
	return ""
}

func (a *App) dragExportCacheDir() string {
	if a.media != nil {
		return a.media.exportDir()
	}
	if strings.TrimSpace(a.dragExportDir) != "" {
		return a.dragExportDir
	}
	return filepath.Join(os.TempDir(), dragExportDirName)
}

func dirSizeAndExists(path string) (int64, bool) {
	if strings.TrimSpace(path) == "" {
		return 0, false
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return 0, false
	}
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if fi, fiErr := d.Info(); fiErr == nil && fi.Mode().IsRegular() {
			total += fi.Size()
		}
		return nil
	})
	return total, true
}

func (a *App) refreshStorageInfo(cx *core.Scope) {
	if a.settings == nil {
		return
	}
	st := a.settings
	if ds := a.dataSvc(); ds != nil {
		if stats, err := ds.StorageUsage(context.Background()); err == nil {
			st.storageStats.Set(stats)
		}
	}
	root := a.root
	if root == nil || root.Disposed() {
		return
	}
	dataDir := a.dataDir
	iconDir := a.appIconCacheDir(cx)
	dragDir := a.dragExportCacheDir()
	st.dirSizeGen++
	gen := st.dirSizeGen
	go func() {
		dataSize, dataExists := dirSizeAndExists(dataDir)
		iconSize, iconExists := dirSizeAndExists(iconDir)
		dragSize, dragExists := dirSizeAndExists(dragDir)
		if root.Disposed() {
			return
		}
		root.Post(func() {
			if root.Disposed() || a.settings != st || st.dirSizeGen != gen {
				return
			}
			st.dataDirSize.Set(dataSize)
			st.dataDirExists.Set(dataExists)
			st.appIconDirSize.Set(iconSize)
			st.appIconDirExists.Set(iconExists)
			st.dragExportDirSize.Set(dragSize)
			st.dragExportDirExists.Set(dragExists)
		})
	}()
}

func (a *App) applyStorageCap(cx *core.Scope, maxBytes int64) {
	if a.settings == nil || a.isIncognito() {
		return
	}
	st := a.settings
	if maxBytes < 0 {
		st.retError.Set(locales.SettingsRetentionInvalid(cx))
		return
	}

	cur := st.prefs.GetUntracked()
	cur.MaxStorageBytes = maxBytes
	cur.StorageCapConfigured = true
	if err := cur.Validate(); err != nil {
		st.retError.Set(locales.SettingsRetentionInvalid(cx))
		return
	}

	if ds := a.dataSvc(); ds != nil {
		if _, err := ds.UpdatePolicy(context.Background(), cur.RetentionPolicy()); err != nil {
			st.retError.Set(err.Error())
			return
		}
		a.refresh(false)
		a.scheduleSync()
		a.refreshStorageInfo(cx)
	}
	if err := a.persistSettings(cur); err != nil {
		st.retError.Set(err.Error())
		return
	}
	st.prefs.Set(cur)
	st.maxStorageDraft.Set(maxBytes)
	st.retError.Set("")
}

func deleteRangeLabel(cx *core.Scope, r clip.DeleteRange) string {
	switch r {
	case clip.DeleteRangeLastHour:
		return locales.SettingsDeleteRangeLastHour(cx)
	case clip.DeleteRangeLastDay:
		return locales.SettingsDeleteRangeLastDay(cx)
	case clip.DeleteRangeLast7Days:
		return locales.SettingsDeleteRangeLast7Days(cx)
	case clip.DeleteRangeOlderThan30Days:
		return locales.SettingsDeleteRangeOlderThan30Days(cx)
	case clip.DeleteRangeAll:
		return locales.SettingsDeleteRangeAll(cx)
	default:
		return ""
	}
}

func (a *App) openDeleteConfirm(cx *core.Scope, r clip.DeleteRange) {
	ds := a.dataSvc()
	if a.settings == nil || ds == nil || a.isIncognito() {
		return
	}
	st := a.settings
	count, err := ds.CountByRange(context.Background(), r)
	if err != nil {
		st.retError.Set(err.Error())
		return
	}
	st.retError.Set("")
	st.deletePendingRange.Set(r)
	st.deletePendingCount.Set(count)
	st.deleteConfirmOpen.Set(true)
}

func (a *App) confirmDeleteRange(cx *core.Scope) {
	ds := a.dataSvc()
	if a.settings == nil || ds == nil || a.isIncognito() {
		return
	}
	st := a.settings
	r := st.deletePendingRange.GetUntracked()
	if !clip.IsValidDeleteRange(r) {
		return
	}
	if _, err := ds.DeleteByRange(context.Background(), r); err != nil {
		st.retError.Set(err.Error())
		return
	}
	if r == clip.DeleteRangeAll && !a.isIncognito() {
		a.media.clearDragExports()
	}
	st.retError.Set("")
	a.refresh(false)
	a.scheduleSync()
	a.refreshStorageInfo(cx)
}

func (a *App) openDirectory(cx *core.Scope, path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	if a.openDirFn != nil {
		a.openDirFn(cx, path)
		return
	}
	scope := a.root
	if scope == nil {
		scope = cx
	}
	scope.OpenFile(core.SharedFile{Path: path}, func(ok bool, err error) {
		if err != nil || !ok {
			a.reportFileActionError(scope, path, err)
		}
	})
}

func (a *App) directoryRow(
	cx *core.Scope,
	idPrefix string,
	titleFn func() string,
	path string,
	sizeFn func() int64,
	existsFn func() bool,
) core.Node {
	return ui.FormRow{
		TestID:    idPrefix + "-row",
		TitleFunc: titleFn,
		Below: ui.Tooltip{
			Text: path,
			Trigger: core.Text{
				TestID:        idPrefix + "-path",
				Content:       path,
				MaxLines:      1,
				EllipsizeMode: core.EllipsizeTail,
				Style:         typeCode.Merge(core.Style{Color: core.ColorTextMuted}),
			},
		},
		Value: func() string {
			if !existsFn() {
				return locales.SettingsDirNotCreated(cx)
			}
			return formatStorageBytes(sizeFn())
		},
		Control: ui.IconButton{
			TestID:   idPrefix + "-open",
			Icon:     lucide.FolderOpen,
			Size:     28,
			IconSize: 15,
			Variant:  ui.IconButtonGhost,
			Disabled: func() bool { return !existsFn() },
			LabelFunc: func() string {
				if !existsFn() {
					return locales.SettingsDirNotCreatedTooltip(cx)
				}
				return locales.SettingsDirOpen(cx)
			},
			Tooltip: func() string {
				if !existsFn() {
					return locales.SettingsDirNotCreatedTooltip(cx)
				}
				return locales.SettingsDirOpen(cx)
			},
			OnPress: func() {
				if !existsFn() {
					return
				}
				a.openDirectory(cx, path)
			},
		},
	}
}

func isModifierOnlyKey(key string) bool {
	switch key {
	case "shift", "ctrl", "control", "alt", "option", "meta", "cmd", "command", "super", "win":
		return true
	default:
		return false
	}
}

func (a *App) setLaunchAtLogin(cx *core.Scope, on bool) {
	if a.settings == nil {
		return
	}
	st := a.settings
	cur := st.prefs.GetUntracked()
	cur.LaunchAtLogin = on
	if err := a.persistSettings(cur); err != nil {
		st.retError.Set(err.Error())
		return
	}
	st.prefs.Set(cur)
	if a.launchAtLoginFn != nil {
		a.launchAtLoginFn(cx, on)
	} else {
		desktop.SetLaunchAtLogin(cx, on)
	}
}

func (a *App) setPromoteOnApply(on bool) {
	if a.settings == nil {
		return
	}
	st := a.settings
	cur := st.prefs.GetUntracked()
	cur.PromoteOnApply = on
	if err := a.persistSettings(cur); err != nil {
		st.retError.Set(err.Error())
		return
	}
	st.prefs.Set(cur)
}

func (a *App) setKeepFocusOnApply(on bool) {
	if a.settings == nil {
		return
	}
	st := a.settings
	cur := st.prefs.GetUntracked()
	cur.KeepFocusOnApply = on
	if err := a.persistSettings(cur); err != nil {
		st.retError.Set(err.Error())
		return
	}
	st.prefs.Set(cur)
}

func (a *App) setShowAtCaret(on bool) {
	if a.settings == nil {
		return
	}
	st := a.settings
	cur := st.prefs.GetUntracked()
	cur.ShowAtCaret = on
	if err := a.persistSettings(cur); err != nil {
		st.retError.Set(err.Error())
		return
	}
	st.prefs.Set(cur)
}

func (a *App) persistSettings(s clip.Settings) error {
	if a.settingsStore == nil {
		return nil
	}
	if a.settingsWriter != nil {
		a.settingsWriter.flush()
	}
	return a.settingsStore.SaveSettings(context.Background(), s)
}

func (a *App) persistSettingsAsync(s clip.Settings) {
	if a.settingsWriter != nil {
		a.settingsWriter.enqueue(s)
		return
	}
	_ = a.persistSettings(s)
}

func (a *App) activeHotKeyLabel(cx *core.Scope) string {
	if a.winVTakenOver(cx) {
		return a.formatKeyLabel(cx, clip.WinVShortcut)
	}
	key := defaultHotKey(cx.Env().OS())
	if a.settings != nil {
		if cur := a.settings.activeHotKey.Get(); cur != "" {
			key = cur
		}
	}
	return a.formatKeyLabel(cx, key)
}

func (a *App) formatKeyLabel(cx *core.Scope, key string) string {
	if label := cx.KeyLabel(key); label != "" {
		return label
	}
	return key
}

const settingsControlWidth core.Points = 160

func settingsAlignedError(testID string, msgFn func() string) core.Node {
	return core.Show{
		When: func() bool { return msgFn() != "" },
		Then: func(*core.Scope) core.Node {
			return core.View{
				Style: core.Style{Padding: core.Symmetric(0, spaceMD)},
				Children: []core.Node{
					core.Text{
						TestID:      testID,
						ContentFunc: msgFn,
						Style:       typeCaption.Merge(core.Style{Color: ui.ColorDown}),
					},
				},
			}
		},
	}
}

func (a *App) settingsWindowView(cx *core.Scope) core.Node {
	base.SetScrollbarTheme(cx, ui.ScrollbarTheme(cx))
	st := a.settings
	cx.Effect(func() {
		if cx.Env().OS() == core.OSMacOS || a.alwaysOnTop.Get() {
			desktop.SetWindowLevel(cx, desktop.WindowLevelFloating)
		} else {
			desktop.SetWindowLevel(cx, desktop.WindowLevelNormal)
		}
	})

	var recorderRef core.Ref
	recorder := core.View{
		TestID:    "settings-hotkey-recorder",
		Ref:       &recorderRef,
		Role:      core.RoleButton,
		Focusable: func() bool { return !a.winVTakenOver(cx) },
		Disabled:  func() bool { return a.winVTakenOver(cx) },
		LabelFunc: func() string { return locales.SettingsHotkeyLabel(cx) },
		OnPress: func(core.PressEvent) {
			if a.winVTakenOverUntracked(cx) {
				return
			}
			next := !st.hotkeyRecording.GetUntracked()
			st.hotkeyRecording.Set(next)
			if next {
				st.hotkeyError.Set("")
				recorderRef.Focus()
			}
		},
		OnBlur: func() {
			if st.hotkeyRecording.GetUntracked() {
				st.hotkeyRecording.Set(false)
			}
		},
		OnKeyDown: func(ev core.KeyEvent) bool {
			if !st.hotkeyRecording.GetUntracked() {
				return false
			}
			if ev.Key == "escape" {
				st.hotkeyRecording.Set(false)
				return true
			}
			if isModifierOnlyKey(ev.Key) {
				return true
			}
			combo := ev.Shortcut()
			if combo == "" {
				return true
			}
			st.hotkeyRecording.Set(false)
			st.hotkeyDraft.Set(combo)
			a.applyHotKey(cx, combo)
			return true
		},
		Style: core.Style{
			MinWidth:       core.Pt(settingsControlWidth),
			Height:         core.Pt(30),
			Padding:        core.Symmetric(0, spaceMD),
			CornerRadius:   radiusControl,
			BorderCurve:    core.BorderCurveContinuous,
			BorderWidth:    1,
			Background:     ui.ColorField,
			FocusVisible:   ui.FocusRing(0),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Disabled:       ui.Dimmed(),
		},
		StyleFunc: func() core.Style {
			taken := a.winVTakenOver(cx)
			border := ui.ColorFieldBorder
			if !taken && st.hotkeyRecording.Get() {
				border = core.ColorAccent
			}
			cursor := core.CursorPointer
			if taken {
				cursor = core.CursorDefault
			}
			return core.Style{
				BorderColor: border,
				Cursor:      cursor,
			}
		},
		Children: []core.Node{
			core.Text{
				TestID: "settings-hotkey-recorder-text",
				ContentFunc: func() string {
					if st.hotkeyRecording.Get() {
						return locales.SettingsHotkeyRecording(cx)
					}
					return a.activeHotKeyLabel(cx)
				},
				Style: typeLabel,
				StyleFunc: func() core.Style {
					if a.winVTakenOver(cx) {
						return core.Style{Color: core.ColorTextMuted}
					}
					if st.hotkeyRecording.Get() {
						return core.Style{Color: core.ColorAccent}
					}
					return core.Style{Color: core.ColorText}
				},
			},
		},
	}

	maxStorageOptions := []ui.Option[int64]{
		{Value: 50 << 20, Label: "50 MB", TestID: "max-storage-50mb"},
		{Value: 100 << 20, Label: "100 MB", TestID: "max-storage-100mb"},
		{Value: 200 << 20, Label: "200 MB", TestID: "max-storage-200mb"},
		{Value: 500 << 20, Label: "500 MB", TestID: "max-storage-500mb"},
		{Value: 1 << 30, Label: "1 GB", TestID: "max-storage-1gb"},
		{Value: 0, LabelFunc: func() string { return locales.SettingsUnlimited(cx) }, TestID: "max-storage-0"},
	}

	children := []core.Node{
		core.View{
			Style: core.Style{Padding: core.Symmetric(0, spaceMD)},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return locales.SettingsTitle(cx) },
					Role:        core.RoleHeader,
					Style:       typeHeading,
				},
			},
		},
		ui.FormSection{
			TitleFunc: func() string { return locales.SettingsSectionShortcut(cx) },
			Children: []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						if a.winVTakenOver(cx) {
							return *ui.Dimmed()
						}
						return core.Style{Opacity: core.Alpha(1)}
					},
					Children: []core.Node{
						ui.FormRow{
							TitleFunc: func() string { return locales.SettingsHotkeyLabel(cx) },
							Control: core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: spaceXS},
								Children: []core.Node{
									core.Show{
										When: func() bool {
											return !a.winVTakenOver(cx) && st.activeHotKey.Get() != defaultHotKey(cx.Env().OS())
										},
										Then: func(cx *core.Scope) core.Node {
											return ui.IconButton{
												TestID:    "settings-hotkey-reset",
												Icon:      lucide.RotateCcw,
												Size:      26,
												IconSize:  14,
												Variant:   ui.IconButtonGhost,
												LabelFunc: func() string { return locales.SettingsHotkeyReset(cx) },
												Tooltip:   func() string { return locales.SettingsHotkeyReset(cx) },
												OnPress: func() {
													st.hotkeyRecording.Set(false)
													a.resetHotKey(cx)
												},
											}
										},
									},
									recorder,
								},
							},
						},
					},
				},
			},
		},
		settingsAlignedError("settings-hotkey-error", st.hotkeyError.Get),
		ui.FormSection{
			TitleFunc: func() string { return locales.SettingsSectionPreferences(cx) },
			Children: []core.Node{
				ui.FormRow{
					TitleFunc:  func() string { return locales.SettingsPromoteOnApplyLabel(cx) },
					DetailFunc: func() string { return locales.SettingsPromoteOnApplyDetail(cx) },
					Control: ui.Switch{
						TestID:    "settings-promote-on-apply",
						LabelFunc: func() string { return locales.SettingsPromoteOnApplyLabel(cx) },
						Checked:   func() bool { return st.prefs.Get().PromoteOnApply },
						OnChange:  a.setPromoteOnApply,
					},
				},
				ui.FormRow{
					TitleFunc:  func() string { return locales.SettingsKeepFocusOnApplyLabel(cx) },
					DetailFunc: func() string { return locales.SettingsKeepFocusOnApplyDetail(cx) },
					Control: ui.Switch{
						TestID:    "settings-keep-focus-on-apply",
						LabelFunc: func() string { return locales.SettingsKeepFocusOnApplyLabel(cx) },
						Checked:   func() bool { return st.prefs.Get().KeepFocusOnApply },
						OnChange:  a.setKeepFocusOnApply,
					},
				},
				ui.FormRow{
					TestID:    "settings-show-at-caret-row",
					TitleFunc: func() string { return locales.SettingsShowAtCaretLabel(cx) },
					DetailFunc: func() string {
						if cx.Env().OS() == core.OSMacOS {
							return locales.SettingsShowAtCaretDetailMacOS(cx)
						}
						return locales.SettingsShowAtCaretDetail(cx)
					},
					Control: ui.Switch{
						TestID:    "settings-show-at-caret",
						LabelFunc: func() string { return locales.SettingsShowAtCaretLabel(cx) },
						Checked:   func() bool { return st.prefs.Get().ShowAtCaret },
						OnChange:  a.setShowAtCaret,
					},
				},
				ui.FormRow{
					TestID:     "settings-minimal-mode-row",
					TitleFunc:  func() string { return locales.SettingsMinimalModeLabel(cx) },
					DetailFunc: func() string { return locales.SettingsMinimalModeDetail(cx) },
					Control: ui.Switch{
						TestID:    "settings-minimal-mode",
						LabelFunc: func() string { return locales.SettingsMinimalModeLabel(cx) },
						Checked:   func() bool { return st.prefs.Get().MinimalMode },
						OnChange:  a.setMinimalMode,
					},
				},
				core.Show{
					When: func() bool { return cx.Env().OS() == core.OSWindows },
					Then: func(cx *core.Scope) core.Node {
						return ui.FormRow{
							TitleFunc:  func() string { return locales.SettingsWinVLabel(cx) },
							DetailFunc: func() string { return locales.SettingsWinVDetail(cx) },
							TestID:     "settings-takeover-winv-row",
							Control: ui.Switch{
								TestID:    "settings-takeover-winv",
								LabelFunc: func() string { return locales.SettingsWinVLabel(cx) },
								Checked:   func() bool { return st.prefs.Get().TakeOverWinV },
								OnChange:  func(on bool) { a.setTakeOverWinV(cx, on) },
							},
						}
					},
				},
			},
		},
		core.Show{
			When: func() bool { return cx.Env().OS() == core.OSWindows },
			Then: func(*core.Scope) core.Node {
				return settingsAlignedError("settings-winv-error", st.winVError.Get)
			},
		},
		ui.FormSection{
			TitleFunc: func() string { return locales.SettingsSectionSystem(cx) },
			Children: []core.Node{
				ui.FormRow{
					TitleFunc: func() string { return locales.SettingsLaunchAtLoginLabel(cx) },
					Control: ui.Switch{
						TestID:    "settings-launch-at-login",
						LabelFunc: func() string { return locales.SettingsLaunchAtLoginLabel(cx) },
						Checked:   func() bool { return st.prefs.Get().LaunchAtLogin },
						OnChange:  func(on bool) { a.setLaunchAtLogin(cx, on) },
					},
				},
				ui.FormRow{
					TitleFunc:  func() string { return locales.SettingsNotificationsLabel(cx) },
					DetailFunc: func() string { return locales.SettingsNotificationsDetail(cx) },
					TestID:     "settings-notifications-row",
					Control: ui.Switch{
						TestID:    "settings-notifications",
						LabelFunc: func() string { return locales.SettingsNotificationsLabel(cx) },
						Checked:   func() bool { return st.prefs.Get().IsNotificationsEnabled() },
						OnChange:  func(on bool) { a.setNotificationsEnabled(cx, on) },
					},
				},
				core.Show{
					When: func() bool {
						p := a.notificationPerm.Get()
						return p == core.NotificationsDenied || p == core.NotificationsUnavailable
					},
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        spaceSM,
								Padding:    core.Symmetric(spaceXS, spaceMD),
							},
							Children: []core.Node{
								core.Text{
									TestID:      "settings-notifications-system-off",
									ContentFunc: func() string { return locales.SettingsNotificationsSystemOff(cx) },
									Style:       typeCaption.Merge(core.Style{Color: core.ColorTextMuted, FlexGrow: 1}),
								},
								ui.Button{
									TestID:   "settings-notifications-open-system",
									TextFunc: func() string { return locales.SettingsNotificationsOpenSystem(cx) },
									Variant:  ui.ButtonOutline,
									Size:     ui.SizeSmall,
									OnPress:  func() { a.openNotificationPermissionSettings(cx) },
								},
							},
						}
					},
				},
				core.Show{
					When: func() bool { return cx.Env().OS() == core.OSMacOS },
					Then: func(cx *core.Scope) core.Node {
						return ui.FormRow{
							TitleFunc: func() string { return locales.SettingsAccessibilityLabel(cx) },
							DetailFunc: func() string {
								if a.accessibilityDenied.Get() {
									return locales.SettingsAccessibilityDeniedDetail(cx)
								}
								return locales.SettingsAccessibilityDetail(cx)
							},
							TestID: "settings-accessibility-row",
							Control: ui.Button{
								TestID:   "settings-accessibility-open",
								TextFunc: func() string { return locales.SettingsAccessibilityGrant(cx) },
								Variant:  ui.ButtonOutline,
								OnPress:  func() { a.openAccessibilityPermissionSettings(cx) },
							},
						}
					},
				},
			},
		},
	}
	for _, buildSection := range a.settingsSections {
		if node := buildSection(cx); node != nil {
			children = append(children, node)
		}
	}

	appIconDir := a.appIconCacheDir(cx)
	dragExportDir := a.dragExportCacheDir()
	isIncognito := func() bool {
		return a.incognito != nil && a.incognito.Get()
	}

	children = append(children, ui.FormSection{
		TitleFunc: func() string { return locales.SettingsSectionDanger(cx) },
		Children: []core.Node{
			core.Show{
				When: isIncognito,
				Then: func(*core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Padding: core.Edges{Top: spaceXS, Bottom: spaceXS, Left: spaceMD, Right: spaceMD},
						},
						Children: []core.Node{
							core.Text{
								TestID:      "settings-incognito-data-disabled",
								ContentFunc: func() string { return locales.SettingsIncognitoDataDisabled(cx) },
								Style:       typeCaption.Merge(core.Style{Color: core.ColorTextMuted}),
							},
						},
					}
				},
			},
			ui.FormRow{
				TestID:    "settings-storage-cap-row",
				TitleFunc: func() string { return locales.SettingsStorageCapLabel(cx) },
				DetailFunc: func() string {
					stats := st.storageStats.Get()
					capBytes := st.maxStorageDraft.Get()
					used := formatStorageBytes(stats.TotalBytes)
					if capBytes > 0 {
						return locales.SettingsStorageUsageWithCap(cx, used, formatStorageBytes(capBytes))
					}
					return locales.SettingsStorageUsageUnlimited(cx, used)
				},
				Control: ui.Select[int64]{
					TestID:   "settings-max-storage",
					Options:  maxStorageOptions,
					Value:    st.maxStorageDraft.Get,
					Disabled: isIncognito,
					Style:    core.Style{Width: core.Pt(settingsControlWidth)},
					OnChange: func(v int64) {
						a.applyStorageCap(cx, v)
					},
				},
			},
			core.Show{
				When: func() bool {
					capBytes := st.maxStorageDraft.Get()
					stats := st.storageStats.Get()
					return capBytes > 0 && stats.TotalBytes > capBytes && stats.UnpinnedCount == 0
				},
				Then: func(*core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Padding: core.Edges{Top: spaceXS, Bottom: spaceSM, Left: spaceMD, Right: spaceMD},
						},
						Children: []core.Node{
							core.Text{
								TestID:      "settings-pinned-exceeds-cap",
								ContentFunc: func() string { return locales.SettingsPinnedExceedsCapWarning(cx) },
								Style:       typeCaption.Merge(core.Style{Color: core.ColorWarning}),
							},
						},
					}
				},
			},
			ui.FormRow{
				TestID:    "settings-delete-row",
				TitleFunc: func() string { return locales.SettingsDeleteLabel(cx) },
				Control: core.Dynamic(func(cx *core.Scope) core.Node {
					if isIncognito() {
						return ui.Tooltip{
							TextFunc: func() string { return locales.SettingsIncognitoDataDisabled(cx) },
							Trigger: ui.Button{
								TestID:   "settings-delete-menu-btn",
								TextFunc: func() string { return locales.SettingsDeleteButton(cx) },
								Icon:     lucide.Trash,
								Variant:  ui.ButtonDanger,
								Disabled: func() bool { return true },
							},
						}
					}
					return ui.Menu{
						TestID:       "settings-delete-menu-btn",
						Open:         st.deleteMenuOpen.Get,
						OnOpenChange: func(open bool, _ base.Reason) { st.deleteMenuOpen.Set(open) },
						Placement:    core.PlaceTop,
						Align:        core.AlignEnd,
						Trigger: ui.Button{
							TextFunc: func() string { return locales.SettingsDeleteButton(cx) },
							Icon:     lucide.Trash,
							Variant:  ui.ButtonDanger,
						},
						Children: []core.Node{
							ui.MenuItem{
								TestID:   "delete-range-1h",
								TextFunc: func() string { return locales.SettingsDeleteRangeLastHour(cx) },
								OnSelect: func() { a.openDeleteConfirm(cx, clip.DeleteRangeLastHour) },
							},
							ui.MenuItem{
								TestID:   "delete-range-1d",
								TextFunc: func() string { return locales.SettingsDeleteRangeLastDay(cx) },
								OnSelect: func() { a.openDeleteConfirm(cx, clip.DeleteRangeLastDay) },
							},
							ui.MenuItem{
								TestID:   "delete-range-7d",
								TextFunc: func() string { return locales.SettingsDeleteRangeLast7Days(cx) },
								OnSelect: func() { a.openDeleteConfirm(cx, clip.DeleteRangeLast7Days) },
							},
							ui.MenuItem{
								TestID:   "delete-range-30d",
								TextFunc: func() string { return locales.SettingsDeleteRangeOlderThan30Days(cx) },
								OnSelect: func() { a.openDeleteConfirm(cx, clip.DeleteRangeOlderThan30Days) },
							},
							ui.MenuSeparator{},
							ui.MenuItem{
								TestID:   "delete-range-all",
								TextFunc: func() string { return locales.SettingsDeleteRangeAll(cx) },
								Variant:  ui.MenuItemDanger,
								OnSelect: func() { a.openDeleteConfirm(cx, clip.DeleteRangeAll) },
							},
						},
					}
				}),
			},
			a.directoryRow(
				cx,
				"data-dir-clip",
				func() string { return locales.SettingsDirClipData(cx) },
				a.dataDir,
				st.dataDirSize.Get,
				st.dataDirExists.Get,
			),
			a.directoryRow(
				cx,
				"data-dir-appicons",
				func() string { return locales.SettingsDirAppIcons(cx) },
				appIconDir,
				st.appIconDirSize.Get,
				st.appIconDirExists.Get,
			),
			a.directoryRow(
				cx,
				"data-dir-dragexport",
				func() string { return locales.SettingsDirDragExport(cx) },
				dragExportDir,
				st.dragExportDirSize.Get,
				st.dragExportDirExists.Get,
			),
		},
	},
		settingsAlignedError("settings-retention-error", st.retError.Get),
		core.View{
			Style: core.Style{
				AlignItems: core.AlignCenter,
				Margin:     core.Edges{Top: spaceXS, Bottom: spaceXS},
			},
			Children: []core.Node{
				core.Text{
					TestID:      "settings-app-version",
					ContentFunc: func() string { return locales.SettingsVersionFooter(cx, formatAppVersion(a.appInfo)) },
					Style:       typeCaption.Merge(core.Style{Color: core.ColorTextMuted}),
				},
			},
		})

	return core.View{
		TestID: "settings-window",
		Style: core.Style{
			FlexGrow:   1,
			Background: core.ColorBackground,
			Color:      core.ColorText,
		},
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Padding: core.All(spaceLG), Gap: spaceXL},
						Children: children,
					},
				},
			},
			ui.AlertDialog{
				TestID:       "settings-delete-confirm-dialog",
				Open:         st.deleteConfirmOpen.Get,
				OnOpenChange: func(open bool, _ base.Reason) { st.deleteConfirmOpen.Set(open) },
				TitleFunc: func() string {
					if st.deletePendingRange.Get() == clip.DeleteRangeAll {
						return locales.SettingsDeleteConfirmAllTitle(cx)
					}
					return locales.SettingsDeleteConfirmTitle(cx)
				},
				DescriptionFunc: func() string {
					r := st.deletePendingRange.Get()
					count := strconv.Itoa(st.deletePendingCount.Get())
					if r == clip.DeleteRangeAll {
						return locales.SettingsDeleteConfirmAllDesc(cx, count)
					}
					return locales.SettingsDeleteConfirmRangeDesc(cx, count, deleteRangeLabel(cx, r))
				},
				Actions: []ui.AlertAction{
					{
						TestID:   "delete-cancel-btn",
						TextFunc: func() string { return locales.Cancel(cx) },
						Variant:  ui.ButtonOutline,
						Role:     core.AlertCancel,
					},
					{
						TestID:   "delete-confirm-btn",
						TextFunc: func() string { return locales.SettingsDeleteConfirmAction(cx) },
						Variant:  ui.ButtonDanger,
						Role:     core.AlertDestructive,
						OnPress:  func() { a.confirmDeleteRange(cx) },
					},
				},
			},
		},
	}
}
