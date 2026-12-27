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
	alwaysOnTopFocusCaptureDelay = 80 * time.Millisecond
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

func (a *App) pasteClip(id string) {
	if a.svc == nil || id == "" {
		return
	}
	a.selectedID.Set(id)
	if _, err := a.svc.Select(context.Background(), id, clip.SelectCopyOnly); err != nil {
		return
	}
	// Promote the applied Clip to the top and refresh its UpdatedAt timestamp.
	if _, err := a.svc.Touch(context.Background(), id); err == nil {
		a.refresh(false)
		a.scheduleSync()
	}
	keepVisible := a.alwaysOnTop != nil && a.alwaysOnTop.GetUntracked()
	if keepVisible {
		if a.paster == nil || a.root == nil {
			return
		}
		// Only synthesize paste after restoring focus to the previous window so
		// we never paste into GoPaste's own search input.
		if a.focusRestorer == nil || !a.focusRestorer.Restore() {
			return
		}
	} else {
		// Yield focus to the previously foreground app before synthesizing paste.
		a.hidePanels()
		if a.paster == nil || a.root == nil {
			return
		}
	}
	paster := a.paster
	root := a.root
	// Schedule on the root scope so closing/rerunning Dynamic branches never cancels the timer.
	root.Run(func() {
		bgCtx := root.Context()
		root.AfterFunc(autoPasteDelay, func() {
			go func() {
				err := paster.Paste(bgCtx)
				if errors.Is(err, clip.ErrAccessibilityDenied) {
					root.Post(func() {
						if a.accessibilityDenied != nil {
							a.accessibilityDenied.Set(true)
						}
						if a.pasteError != nil {
							a.pasteError.Set("")
						}
					})
				} else if err != nil {
					if errors.Is(err, context.Canceled) {
						return
					}
					msg := err.Error()
					root.Post(func() {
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
