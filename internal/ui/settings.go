package ui

import (
	"context"
	"strconv"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/platform"
	"gopaste/locales"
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
	prefs         *core.Signal[clip.Settings]
	activeHotKey  *core.Signal[string]
	hotkeyDraft   *core.Signal[string]
	hotkeyError   *core.Signal[string]
	hotkeyStatus  *core.Signal[string]
	maxItemsDraft *core.Signal[string]
	maxDaysDraft  *core.Signal[string]
	retError      *core.Signal[string]
	retStatus     *core.Signal[string]
	hotKeyReg     *core.Signal[*hotKeyRegistration]
	window        *desktop.Window
	hotKeyScope   *core.Scope
}

func (a *App) loadInitialSettings(cx *core.Scope) (clip.Settings, bool) {
	defaultKey := platform.DefaultHotKey(cx.Env().OS())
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
		prefs:         core.NewSignal(cx, prefs),
		activeHotKey:  core.NewSignal(cx, prefs.HotKey),
		hotkeyDraft:   core.NewSignal(cx, prefs.HotKey),
		hotkeyError:   core.NewSignal(cx, ""),
		hotkeyStatus:  core.NewSignal(cx, ""),
		maxItemsDraft: core.NewSignal(cx, strconv.Itoa(prefs.MaxItems)),
		maxDaysDraft:  core.NewSignal(cx, strconv.Itoa(prefs.MaxDays)),
		retError:      core.NewSignal(cx, ""),
		retStatus:     core.NewSignal(cx, ""),
		hotKeyReg:     core.NewSignalFunc[*hotKeyRegistration](cx, nil, nil),
	}
	a.settings = st

	a.bindHotKeyEffect(cx)
	a.registerHotKey(prefs.HotKey, false)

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
					st.hotkeyStatus.Set("")
					return
				}
				st.prefs.Set(cur)
				st.hotkeyDraft.Set(reg.key)
				st.hotkeyStatus.Set(locales.SettingsHotkeySaved(cx, a.formatKeyLabel(cx, reg.key)))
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
			st.hotkeyStatus.Set("")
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

// OpenSettings opens the single-instance Settings window, or shows and focuses
// it if it is already open (preserving any unsaved drafts).
func (a *App) OpenSettings() {
	if a.root == nil || a.settings == nil {
		return
	}
	st := a.settings
	if st.window != nil && !st.window.Closed() {
		st.window.Show()
		st.window.Focus()
		return
	}

	cur := st.prefs.GetUntracked()
	st.hotkeyDraft.Set(st.activeHotKey.GetUntracked())
	st.maxItemsDraft.Set(strconv.Itoa(cur.MaxItems))
	st.maxDaysDraft.Set(strconv.Itoa(cur.MaxDays))

	win := desktop.OpenWindow(a.root, desktop.WindowOptions{
		Title:  locales.SettingsTitle(a.root),
		Width:  460,
		Height: 540,
		Key:    "gopaste-settings",
	}, a.settingsWindowView)
	st.window = win
	if win != nil {
		win.OnClose(a.root, func() {
			if st.window == win {
				st.window = nil
			}
		})
	}
}

func (a *App) applyHotKey(cx *core.Scope, raw string) {
	if a.settings == nil {
		return
	}
	st := a.settings
	normalized := clip.NormalizeHotKey(raw)
	candidate := st.prefs.GetUntracked()
	candidate.HotKey = normalized
	if err := candidate.Validate(); err != nil {
		st.hotkeyError.Set(locales.SettingsHotkeyInvalid(cx))
		st.hotkeyStatus.Set("")
		return
	}
	prev := st.activeHotKey.GetUntracked()
	if normalized == prev {
		st.hotkeyDraft.Set(normalized)
		st.hotkeyError.Set("")
		st.hotkeyStatus.Set(locales.SettingsHotkeySaved(cx, a.formatKeyLabel(cx, normalized)))
		return
	}
	st.hotkeyError.Set("")
	st.hotkeyStatus.Set("")
	a.registerHotKey(normalized, true)
}

func (a *App) resetHotKey(cx *core.Scope) {
	defaultKey := platform.DefaultHotKey(cx.Env().OS())
	a.applyHotKey(cx, defaultKey)
}

func (a *App) saveRetention(cx *core.Scope) {
	if a.settings == nil {
		return
	}
	st := a.settings
	maxItems, errItems := strconv.Atoi(strings.TrimSpace(st.maxItemsDraft.GetUntracked()))
	maxDays, errDays := strconv.Atoi(strings.TrimSpace(st.maxDaysDraft.GetUntracked()))
	if errItems != nil || errDays != nil || maxItems <= 0 || maxDays <= 0 {
		st.retError.Set(locales.SettingsRetentionInvalid(cx))
		st.retStatus.Set("")
		return
	}

	cur := st.prefs.GetUntracked()
	cur.MaxItems = maxItems
	cur.MaxDays = maxDays
	if err := cur.Validate(); err != nil {
		st.retError.Set(locales.SettingsRetentionInvalid(cx))
		st.retStatus.Set("")
		return
	}

	if a.svc != nil {
		if _, err := a.svc.UpdatePolicy(context.Background(), cur.RetentionPolicy()); err != nil {
			st.retError.Set(err.Error())
			st.retStatus.Set("")
			return
		}
		a.refresh(false)
		a.scheduleSync()
	}
	if err := a.persistSettings(cur); err != nil {
		st.retError.Set(err.Error())
		st.retStatus.Set("")
		return
	}
	st.prefs.Set(cur)
	st.maxItemsDraft.Set(strconv.Itoa(maxItems))
	st.maxDaysDraft.Set(strconv.Itoa(maxDays))
	st.retError.Set("")
	st.retStatus.Set(locales.SettingsRetentionSaved(cx))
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
		st.retStatus.Set("")
		return
	}
	st.prefs.Set(cur)
	if a.launchAtLoginFn != nil {
		a.launchAtLoginFn(cx, on)
	} else {
		desktop.SetLaunchAtLogin(cx, on)
	}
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
	key := platform.DefaultHotKey(cx.Env().OS())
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

func (a *App) settingsWindowView(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	st := a.settings

	children := []core.Node{
		core.Text{
			ContentFunc: func() string { return locales.SettingsTitle(cx) },
			Role:        core.RoleHeader,
			Style:       ui.TypeHeading,
		},
		ui.FormSection{
			TitleFunc:  func() string { return locales.SettingsSectionShortcut(cx) },
			FooterFunc: func() string { return locales.SettingsSectionShortcutFooter(cx) },
			Children: []core.Node{
				ui.FormRow{
					TitleFunc:  func() string { return locales.SettingsHotkeyLabel(cx) },
					DetailFunc: func() string { return locales.SettingsHotkeyCurrent(cx, a.activeHotKeyLabel(cx)) },
					Control: ui.Field{
						TestID:          "settings-hotkey-input",
						Value:           st.hotkeyDraft.Get,
						PlaceholderFunc: func() string { return locales.SettingsHotkeyPlaceholder(cx) },
						Style:           core.Style{Width: core.Pt(190), Padding: core.Symmetric(6, 8)},
						OnChange:        st.hotkeyDraft.Set,
					},
				},
				core.View{
					Style: core.Style{
						Direction:      core.Row,
						JustifyContent: core.JustifyEnd,
						Gap:            8,
						Padding:        core.Symmetric(10, 12),
					},
					Children: []core.Node{
						ui.Button{
							TestID:   "settings-hotkey-reset",
							TextFunc: func() string { return locales.SettingsHotkeyReset(cx) },
							Variant:  ui.ButtonGhost,
							Size:     ui.SizeSmall,
							OnPress:  func() { a.resetHotKey(cx) },
						},
						ui.Button{
							TestID:   "settings-hotkey-apply",
							TextFunc: func() string { return locales.SettingsHotkeyApply(cx) },
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							OnPress:  func() { a.applyHotKey(cx, st.hotkeyDraft.GetUntracked()) },
						},
					},
				},
			},
		},
		core.Show{
			When: func() bool { return st.hotkeyError.Get() != "" },
			Then: func(cx *core.Scope) core.Node {
				return core.Text{
					TestID:      "settings-hotkey-error",
					ContentFunc: st.hotkeyError.Get,
					Style:       core.Style{FontSize: 12},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Down()} },
				}
			},
		},
		core.Show{
			When: func() bool { return st.hotkeyError.Get() == "" && st.hotkeyStatus.Get() != "" },
			Then: func(cx *core.Scope) core.Node {
				return core.Text{
					TestID:      "settings-hotkey-status",
					ContentFunc: st.hotkeyStatus.Get,
					Style:       core.Style{FontSize: 12},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Up()} },
				}
			},
		},
		ui.FormSection{
			TitleFunc:  func() string { return locales.SettingsSectionRetention(cx) },
			FooterFunc: func() string { return locales.SettingsSectionRetentionFooter(cx) },
			Children: []core.Node{
				ui.FormRow{
					TitleFunc: func() string { return locales.SettingsMaxItemsLabel(cx) },
					Control: ui.Field{
						TestID:   "settings-max-items",
						Value:    st.maxItemsDraft.Get,
						Style:    core.Style{Width: core.Pt(110), Padding: core.Symmetric(6, 8)},
						OnChange: st.maxItemsDraft.Set,
					},
				},
				ui.FormRow{
					TitleFunc: func() string { return locales.SettingsMaxDaysLabel(cx) },
					Control: ui.Field{
						TestID:   "settings-max-days",
						Value:    st.maxDaysDraft.Get,
						Style:    core.Style{Width: core.Pt(110), Padding: core.Symmetric(6, 8)},
						OnChange: st.maxDaysDraft.Set,
					},
				},
				core.View{
					Style: core.Style{
						Direction:      core.Row,
						JustifyContent: core.JustifyEnd,
						Padding:        core.Symmetric(10, 12),
					},
					Children: []core.Node{
						ui.Button{
							TestID:   "settings-retention-save",
							TextFunc: func() string { return locales.SettingsRetentionSave(cx) },
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							OnPress:  func() { a.saveRetention(cx) },
						},
					},
				},
			},
		},
		core.Show{
			When: func() bool { return st.retError.Get() != "" },
			Then: func(cx *core.Scope) core.Node {
				return core.Text{
					TestID:      "settings-retention-error",
					ContentFunc: st.retError.Get,
					Style:       core.Style{FontSize: 12},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Down()} },
				}
			},
		},
		core.Show{
			When: func() bool { return st.retError.Get() == "" && st.retStatus.Get() != "" },
			Then: func(cx *core.Scope) core.Node {
				return core.Text{
					TestID:      "settings-retention-status",
					ContentFunc: st.retStatus.Get,
					Style:       core.Style{FontSize: 12},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Up()} },
				}
			},
		},
		ui.FormSection{
			TitleFunc: func() string { return locales.SettingsSectionSystem(cx) },
			Children: []core.Node{
				ui.FormRow{
					TitleFunc:  func() string { return locales.SettingsLaunchAtLoginLabel(cx) },
					DetailFunc: func() string { return locales.SettingsLaunchAtLoginDetail(cx) },
					Control: ui.Switch{
						TestID:    "settings-launch-at-login",
						LabelFunc: func() string { return locales.SettingsLaunchAtLoginLabel(cx) },
						Checked:   func() bool { return st.prefs.Get().LaunchAtLogin },
						OnChange:  func(on bool) { a.setLaunchAtLogin(cx, on) },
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

	return core.View{
		TestID: "settings-window",
		Style:  core.Style{FlexGrow: 1},
		StyleFunc: func() core.Style {
			return core.Style{
				Background: colors.Background(),
				Color:      colors.Text(),
			}
		},
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Padding: core.All(16), Gap: 12},
						Children: children,
					},
				},
			},
		},
	}
}
