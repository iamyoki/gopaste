package ui

import (
	"context"
	"errors"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

const (
	autoPasteDelay               = 50 * time.Millisecond
	postApplyRefocusDelay        = 40 * time.Millisecond
	alwaysOnTopFocusCaptureDelay = 80 * time.Millisecond
	alwaysOnTopFocusPollInterval = 150 * time.Millisecond
)

func (a *App) cancelPendingFocusCapture() {
	if a.stopFocusCapture != nil {
		a.stopFocusCapture()
		a.stopFocusCapture = nil
	}
}

func (a *App) scheduleFocusCapture(cx *core.Scope) {
	a.cancelPendingFocusCapture()
	if a.focusRestorer == nil || cx == nil {
		return
	}
	a.stopFocusCapture = cx.AfterFunc(alwaysOnTopFocusCaptureDelay, func() {
		a.stopFocusCapture = nil
		if a.alwaysOnTop == nil || !a.alwaysOnTop.GetUntracked() {
			return
		}
		if a.mainPanel == nil || !core.Untracked(cx, a.mainPanel.Visible) {
			return
		}
		if a.focusRestorer != nil {
			a.focusRestorer.Capture()
		}
	})
}

// WithPaster attaches the Auto-Paste adapter invoked after writing back a Clip
// and hiding the floating panels (or restoring focus when Always on Top is active).
func WithPaster(p clip.Paster) AppOption {
	return func(a *App) {
		a.paster = p
	}
}

// WithFocusRestorer attaches the adapter used to capture and restore the
// previously foreground window when Auto-Paste keeps Main Panel visible.
func WithFocusRestorer(fr clip.FocusRestorer) AppOption {
	return func(a *App) {
		a.focusRestorer = fr
	}
}

func (a *App) copyClip(id string) {
	if a.svc == nil || id == "" {
		return
	}
	a.selectedID.Set(id)
	if _, err := a.svc.Select(context.Background(), id, clip.SelectCopyOnly); err == nil {
		if a.alwaysOnTop == nil || !a.alwaysOnTop.GetUntracked() {
			a.hidePanels()
		}
	}
}

func (a *App) copySelected() {
	id := a.selectedID.GetUntracked()
	if id != "" {
		a.copyClip(id)
	}
}

func (a *App) promoteOnApplyEnabled() bool {
	return a.settings != nil && a.settings.prefs.GetUntracked().PromoteOnApply
}

func (a *App) keepFocusOnApplyEnabled() bool {
	return a.settings != nil && a.settings.prefs.GetUntracked().KeepFocusOnApply
}

func (a *App) clipIndex(id string) int {
	if id == "" || a.clips == nil {
		return -1
	}
	for i, it := range a.clips.GetUntracked() {
		if it.ID == id {
			return i
		}
	}
	return -1
}

func (a *App) pasteClip(id string) {
	if a.svc == nil || id == "" {
		return
	}
	oldIdx := a.clipIndex(id)
	a.selectedID.Set(id)
	if _, err := a.svc.Select(context.Background(), id, clip.SelectCopyOnly); err != nil {
		return
	}
	alwaysOnTop := a.alwaysOnTop != nil && a.alwaysOnTop.GetUntracked()
	keepFocus := a.keepFocusOnApplyEnabled()
	keepVisible := alwaysOnTop || keepFocus
	if keepVisible && a.previewOpen != nil && a.previewOpen.GetUntracked() {
		a.closePreviewPanelNoFocus()
	}
	if a.promoteOnApplyEnabled() {
		if _, err := a.svc.Touch(context.Background(), id); err == nil {
			a.refresh(false)
			a.scheduleSync()
			// Option A: when Main Panel stays visible (Always on Top), keep the
			// scroll offset untouched and keep selection at the old row index so
			// arrow-key navigation and consecutive Apply keep working in place.
			if keepVisible && oldIdx >= 0 {
				items := a.clips.GetUntracked()
				if len(items) > 0 {
					idx := oldIdx
					if idx >= len(items) {
						idx = len(items) - 1
					}
					a.selectedID.Set(items[idx].ID)
				}
			}
		}
	}
	elevated := false
	if ec, ok := a.focusRestorer.(clip.ElevationChecker); ok {
		elevated = ec.IsTargetElevated()
	}
	if keepVisible {
		if a.paster == nil || a.root == nil {
			return
		}
		if elevated {
			if a.pasteError != nil {
				a.pasteError.Set(locales.PasteErrorElevated(a.root))
			}
			return
		}
		if keepFocus && !alwaysOnTop {
			// Suppress blur-hide while focus temporarily visits the target app
			// to receive the synthesized Ctrl+V.
			a.applyingPaste = true
		}
		// Only synthesize paste after restoring focus to the previous window so
		// we never paste into GoPaste's own search input.
		if a.focusRestorer == nil || !a.focusRestorer.Restore() {
			a.applyingPaste = false
			if a.focusRestorer != nil && a.pasteError != nil {
				a.pasteError.Set(locales.PasteErrorFocusRestore(a.root))
			}
			return
		}
	} else {
		// Yield focus to the previously foreground app before synthesizing paste.
		a.hidePanels()
		if a.paster == nil || a.root == nil {
			return
		}
		if elevated {
			if a.pasteError != nil {
				a.pasteError.Set(locales.PasteErrorElevated(a.root))
			}
			return
		}
	}
	paster := a.paster
	focusRestorer := a.focusRestorer
	root := a.root
	// Schedule on the root scope so closing/rerunning Dynamic branches never cancels the timer.
	root.Run(func() {
		bgCtx := root.Context()
		root.AfterFunc(autoPasteDelay, func() {
			go func() {
				// In unpinned mode, explicitly restore the previously captured
				// window/control after hiding so Windows doesn't strand focus
				// on the taskbar or another window.
				if !keepVisible && focusRestorer != nil {
					if focusRestorer.Restore() {
						select {
						case <-time.After(15 * time.Millisecond):
						case <-bgCtx.Done():
							return
						}
					}
				}
				err := paster.Paste(bgCtx)
				if errors.Is(err, clip.ErrAccessibilityDenied) {
					root.Post(func() {
						a.applyingPaste = false
						if a.accessibilityDenied != nil {
							a.accessibilityDenied.Set(true)
						}
						if a.pasteError != nil {
							a.pasteError.Set("")
						}
					})
				} else if errors.Is(err, clip.ErrTargetElevated) {
					root.Post(func() {
						a.applyingPaste = false
						if a.pasteError != nil {
							a.pasteError.Set(locales.PasteErrorElevated(root))
						}
					})
				} else if err != nil {
					if errors.Is(err, context.Canceled) {
						return
					}
					msg := err.Error()
					root.Post(func() {
						a.applyingPaste = false
						if a.pasteError != nil {
							a.pasteError.Set(locales.PasteErrorPrefix(root, msg))
						}
					})
				} else {
					root.Post(func() {
						if a.accessibilityDenied != nil && a.accessibilityDenied.GetUntracked() {
							a.accessibilityDenied.Set(false)
						}
						if a.pasteError != nil && a.pasteError.GetUntracked() != "" {
							a.pasteError.Set("")
						}
					})
					if keepFocus {
						// Give the target app a brief moment to process Ctrl+V,
						// then return keyboard focus to Main Panel for rapid
						// consecutive selection and Apply.
						select {
						case <-time.After(postApplyRefocusDelay):
						case <-bgCtx.Done():
							root.Post(func() { a.applyingPaste = false })
							return
						}
						root.Post(func() {
							defer func() { a.applyingPaste = false }()
							if !a.keepFocusOnApplyEnabled() {
								return
							}
							if a.mainPanel == nil || !core.Untracked(root, a.mainPanel.Visible) {
								return
							}
							if a.settings != nil && a.settings.window != nil && !a.settings.window.Closed() {
								return
							}
							if !focusMainPanelInPlace(a.mainPanel) {
								a.mainPanel.Focus()
							} else {
								root.AfterFunc(0, func() {
									if a.mainPanel == nil || a.root == nil || a.root.Disposed() {
										return
									}
									if core.Untracked(root, a.mainPanel.Visible) {
										refreshMainPanelBackdrop(a.mainPanel)
									}
								})
							}
							if a.query != nil && a.query.GetUntracked() == "" {
								a.panelFocusRef.Focus()
							}
						})
					} else {
						root.Post(func() { a.applyingPaste = false })
					}
				}
			}()
		})
	})
}

func (a *App) pasteSelected() {
	id := a.selectedID.GetUntracked()
	if id != "" {
		a.pasteClip(id)
	}
}

func (a *App) accessibilityBanner(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{FlexShrink: core.NoShrink},
		Children: []core.Node{
			core.Show{
				When: a.accessibilityDenied.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "accessibility-banner",
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          spaceSM,
							Margin:       core.Symmetric(spaceSM, spaceMD),
							Padding:      core.Symmetric(spaceSM, spaceMD),
							CornerRadius: radiusControl,
							BorderWidth:  1,
						},
						StyleFunc: func() core.Style {
							return core.Style{
								Background:  colors.Inset(),
								BorderColor: colors.Warn(),
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.AccessibilityDeniedBanner(cx) },
								Style:       typeCaption.Merge(core.Style{FlexGrow: 1}),
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
							},
							ui.Button{
								TestID:   "open-accessibility-settings",
								TextFunc: func() string { return locales.AccessibilityOpenSettings(cx) },
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress: func() {
									cx.OpenPermissionSettings(core.PermissionAccessibility, func(opened bool) {
										if !opened {
											cx.OpenURL(accessibilitySettingsURL, nil)
										}
									})
								},
							},
							ui.IconButton{
								TestID:    "dismiss-accessibility-banner",
								Icon:      lucide.X,
								LabelFunc: func() string { return locales.AccessibilityDismiss(cx) },
								Size:      22,
								IconSize:  12,
								OnPress: func() {
									a.accessibilityDenied.Set(false)
								},
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return !a.accessibilityDenied.Get() && a.pasteError.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "paste-error-banner",
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          spaceSM,
							Margin:       core.Symmetric(spaceSM, spaceMD),
							Padding:      core.Symmetric(spaceSM, spaceMD),
							CornerRadius: radiusControl,
							BorderWidth:  1,
						},
						StyleFunc: func() core.Style {
							return core.Style{
								Background:  colors.Inset(),
								BorderColor: colors.Down(),
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: a.pasteError.Get,
								Style:       typeCaption.Merge(core.Style{FlexGrow: 1}),
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
							},
							ui.IconButton{
								TestID:    "dismiss-paste-error-banner",
								Icon:      lucide.X,
								LabelFunc: func() string { return locales.AccessibilityDismiss(cx) },
								Size:      22,
								IconSize:  12,
								OnPress: func() {
									a.pasteError.Set("")
								},
							},
						},
					}
				},
			},
		},
	}
}
