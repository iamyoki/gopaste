package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

// WithIncognitoStoreFactory registers the constructor that returns a fresh,
// empty in-memory clip.Store each time Incognito Mode is entered. Keeping this
// behind a factory preserves the DIP boundary so internal/ui never imports
// internal/storage/memory.
func WithIncognitoStoreFactory(fn func() clip.Store) AppOption {
	return func(a *App) {
		a.incognitoStoreFactory = fn
	}
}

// WithFileAccess attaches the host FileAccess adapter used when constructing
// the incognito clip.Service so file-backed Image Clips can be cached into
// memory without touching disk.
func WithFileAccess(fa clip.FileAccess) AppOption {
	return func(a *App) {
		a.fileAccess = fa
	}
}

func (a *App) isIncognito() bool {
	return a != nil && a.incognito != nil && a.incognito.GetUntracked()
}

func (a *App) dataSvc() *clip.Service {
	if a == nil {
		return nil
	}
	if a.persistentSvc != nil {
		return a.persistentSvc
	}
	return a.svc
}

func (a *App) toggleIncognito() {
	if a.isIncognito() {
		a.requestExitIncognito()
		return
	}
	a.enterIncognito()
}

func (a *App) resetModeState() {
	a.closePreviewPanelNoFocus()
	if a.preview != nil {
		a.preview.releaseAudio()
		a.preview.resetLiveText()
		a.preview.resetZoom()
		clear(a.preview.backfilledOCR)
	}
	if a.ocr != nil {
		a.ocr.resetForModeSwitch()
	}
	if a.settings != nil {
		a.settings.deleteMenuOpen.Set(false)
		a.settings.deleteConfirmOpen.Set(false)
	}
	a.menuOpen.Set(false)
	a.clearConfirmOpen.Set(false)
	a.incognitoExitConfirmOpen.Set(false)
	a.query.Set("")
	a.kind.Set("")
	a.selectedID.Set("")
}

func (a *App) enterIncognito() {
	if a == nil || a.isIncognito() || a.incognitoStoreFactory == nil || a.root == nil {
		return
	}
	memStore := a.incognitoStoreFactory()
	if memStore == nil {
		return
	}

	if a.sync != nil {
		a.sync.pauseForIncognito()
	}
	if a.settingsWriter != nil {
		a.settingsWriter.flush()
	}

	a.incognitoStore = memStore
	a.incognitoSvc = clip.NewService(clip.ServiceOptions{
		Store:     memStore,
		Files:     a.fileAccess,
		Clipboard: a.clipboard,
		OCR:       a.ocrAdapter,
		Paster:    a.paster,
		Syncer:    nil,
		Policy:    clip.RetentionPolicy{MaxBytes: clip.DefaultMaxStorageBytes},
		PolicySet: true,
		Now:       a.root.WallTime,
	})

	if a.appIcons != nil {
		a.appIcons.setIncognito(true)
	}
	if a.media != nil {
		incSvc := a.incognitoSvc
		a.media.setIncognito(true, func(path string) ([]byte, error) {
			return incSvc.ReadImage(clip.Clip{Kind: clip.KindImage, MediaPath: path})
		})
	}

	a.svc = a.incognitoSvc
	a.resetModeState()
	a.incognito.Set(true)
	a.refresh(true)
}

func (a *App) requestExitIncognito() {
	if a == nil || !a.isIncognito() {
		return
	}
	a.menuOpen.Set(false)
	if len(a.allClips.GetUntracked()) == 0 {
		a.exitIncognito()
		return
	}
	a.incognitoExitConfirmOpen.Set(true)
}

func (a *App) exitIncognito() {
	if a == nil || !a.isIncognito() {
		return
	}

	a.svc = a.persistentSvc
	if a.incognitoStore != nil {
		_ = a.incognitoStore.Close()
		a.incognitoStore = nil
	}
	a.incognitoSvc = nil

	if a.media != nil {
		a.media.setIncognito(false, nil)
	}
	if a.appIcons != nil {
		a.appIcons.setIncognito(false)
	}

	a.resetModeState()
	a.incognito.Set(false)
	a.refresh(true)
}

func (a *App) incognitoBackdropNode(cx *core.Scope) core.Node {
	return core.View{
		TestID: "incognito-sidebar-backdrop",
		Style:  ui.FillRest,
		StyleFunc: func() core.Style {
			bg := core.RGBA(0x000000, 0)
			if a.incognito.Get() {
				bg = core.RGBA(0x000000, 0.34)
			}
			st := core.Style{Background: bg}
			if !cx.Env().ReduceMotion() {
				st.Transition = core.Transition{
					Duration:   220 * time.Millisecond,
					Easing:     core.EaseInOut,
					Properties: core.TransitionBackground,
				}
			}
			return st
		},
	}
}

func (a *App) incognitoActiveButtonNode(cx *core.Scope) core.Node {
	return core.Show{
		When: a.incognito.Get,
		Then: func(cx *core.Scope) core.Node {
			return ui.Tooltip{
				Placement: core.PlaceTop,
				TextFunc:  func() string { return locales.IncognitoActiveTooltip(cx) },
				Trigger: base.Button{
					TestID:    "incognito-active-btn",
					LabelFunc: func() string { return locales.IncognitoActive(cx) },
					Desktop:   core.DesktopViewProps{WindowDrag: core.WindowDragOff},
					OnPress:   func(core.PressEvent) { a.requestExitIncognito() },
					Style: core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          spaceXS,
						Height:       core.Pt(26),
						Padding:      core.Symmetric(0, spaceSM),
						CornerRadius: radiusControl,
						BorderCurve:  core.BorderCurveContinuous,
						Background:   core.ColorText.Faded(0.10),
						Color:        core.ColorText,
						FlexShrink:   core.NoShrink,
						Hover: &core.Style{
							Background: core.ColorText.Faded(0.14),
						},
						Active: &core.Style{
							Background: core.ColorText.Faded(0.18),
						},
						FocusVisible: ui.FocusRing(0),
					},
					StyleFunc: func() core.Style {
						if cx.Env().ReduceMotion() {
							return core.Style{}
						}
						return core.Style{
							Transition: core.Transition{
								Duration:   150 * time.Millisecond,
								Easing:     core.EaseInOut,
								Properties: core.TransitionBackground,
							},
						}
					},
					Children: []core.Node{
						core.Icon{
							SVG:   lucide.Ghost(),
							Style: core.Style{Width: core.Pt(13), Height: core.Pt(13), FlexShrink: core.NoShrink},
						},
						core.Text{
							ContentFunc:   func() string { return locales.IncognitoActive(cx) },
							MaxLines:      1,
							EllipsizeMode: core.EllipsizeTail,
							Style:         typeCaption,
						},
					},
				},
			}
		},
	}
}

func (a *App) incognitoExitConfirmDialogNode(cx *core.Scope) core.Node {
	return ui.AlertDialog{
		TestID:       "incognito-exit-confirm-dialog",
		Open:         a.incognitoExitConfirmOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) { a.incognitoExitConfirmOpen.Set(open) },
		TitleFunc:    func() string { return locales.IncognitoExitConfirmTitle(cx) },
		DescriptionFunc: func() string {
			return locales.IncognitoExitConfirmDesc(cx)
		},
		Actions: []ui.AlertAction{
			{
				TestID:   "incognito-exit-cancel-btn",
				TextFunc: func() string { return locales.Cancel(cx) },
				Variant:  ui.ButtonOutline,
				Role:     core.AlertCancel,
			},
			{
				TestID:   "incognito-exit-confirm-btn",
				TextFunc: func() string { return locales.IncognitoExitConfirmAction(cx) },
				Variant:  ui.ButtonDanger,
				Role:     core.AlertDestructive,
				OnPress:  a.exitIncognito,
			},
		},
	}
}
