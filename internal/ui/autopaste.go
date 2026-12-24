package ui

import (
	"context"
	"errors"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/platform"
	"gopaste/locales"
)

const autoPasteDelay = 50 * time.Millisecond

// WithPaster attaches the Auto-Paste adapter invoked after writing back a Clip
// and hiding the floating panels.
func WithPaster(p clip.Paster) AppOption {
	return func(a *App) {
		a.paster = p
	}
}

// WithAlwaysOnTop sets the initial "keep on top" state of the main panel.
func WithAlwaysOnTop(on bool) AppOption {
	return func(a *App) {
		a.initialAlwaysOnTop = on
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
	// Always yield focus to the previously foreground app before synthesizing paste.
	a.hidePanels()
	if a.paster == nil || a.root == nil {
		return
	}
	paster := a.paster
	root := a.root
	// Schedule on the root scope so closing/rerunning Dynamic branches never cancels the timer.
	root.Run(func() {
		bgCtx := root.Context()
		root.AfterFunc(autoPasteDelay, func() {
			go func() {
				err := paster.Paste(bgCtx)
				if errors.Is(err, platform.ErrAccessibilityDenied) {
					root.Post(func() {
						if a.accessibilityDenied != nil {
							a.accessibilityDenied.Set(true)
						}
					})
				} else if err == nil {
					root.Post(func() {
						if a.accessibilityDenied != nil && a.accessibilityDenied.GetUntracked() {
							a.accessibilityDenied.Set(false)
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

func (a *App) autoPasteFooterActions(cx *core.Scope) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			ui.IconButton{
				TestID:    "always-on-top-btn",
				Icon:      lucide.ArrowUpToLine,
				LabelFunc: func() string { return locales.ActionAlwaysOnTop(cx) },
				Tooltip:   func() string { return locales.ActionAlwaysOnTop(cx) },
				Size:      26,
				IconSize:  14,
				Selected:  a.alwaysOnTop.Get,
				OnPress: func() {
					a.alwaysOnTop.Set(!a.alwaysOnTop.GetUntracked())
				},
			},
			ui.Button{
				TestID:   "copy-btn",
				TextFunc: func() string { return locales.ActionCopy(cx) },
				Icon:     lucide.Copy,
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				Shortcut: "shift+enter",
				OnPress:  a.copySelected,
			},
			ui.Button{
				TestID:   "paste-btn",
				TextFunc: func() string { return locales.ActionPaste(cx) },
				Icon:     lucide.ClipboardPaste,
				Variant:  ui.ButtonPrimary,
				Size:     ui.SizeSmall,
				Shortcut: "enter",
				OnPress:  a.pasteSelected,
			},
		},
	}
}

func (a *App) accessibilityBanner(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: a.accessibilityDenied.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "accessibility-banner",
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          8,
					Padding:      core.Symmetric(8, 10),
					CornerRadius: 8,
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
						Style:       core.Style{FlexGrow: 1, FontSize: 12},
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
									cx.OpenURL(platform.AccessibilitySettingsURL, nil)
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
	}
}
