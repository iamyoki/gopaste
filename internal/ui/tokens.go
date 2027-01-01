package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// Spatial rhythm: strict 4pt base grid plus 2pt micro gap for tight icon pairs.
const (
	spaceMicro core.Points = 2
	spaceXS    core.Points = 4
	spaceSM    core.Points = 8
	spaceMD    core.Points = 12
	spaceLG    core.Points = 16
	spaceXL    core.Points = 20
)

// Corner radii mapped directly to NSGo's three canonical tiers.
const (
	radiusChip    core.Points = ui.RadiusSmall   // 4pt: app icons, color swatches, compact badges
	radiusControl core.Points = ui.RadiusControl // 8pt: controls, rows, thumbnails, inline cards
	radiusCard    core.Points = ui.RadiusCard    // 12pt: prominent cards and floating surfaces
)

// Semantic interaction opacity & overlay tokens shared across panels.
const (
	alphaRowHover    float32 = 0.06
	alphaRowSelected float32 = 0.10
	alphaHoverMix    float32 = 0.12
)

var (
	colorIncognitoBackdropClear = core.RGBA(0x000000, 0)
	colorIncognitoBackdrop      = core.RGBA(0x000000, 0.34)
	colorDangerLight            = core.RGB(0xb3322b)
	colorDangerDark             = core.RGB(0xda4949)
)

// applyGoPasteTheme installs GoPaste's custom semantic palette overrides while
// continuing to track live OS accent color changes like NSGo's default theme.
func applyGoPasteTheme(cx *core.Scope) {
	cx.Effect(func() {
		t := core.DefaultTheme().Clone()
		t.Light.Danger = colorDangerLight
		t.Light.SetColor("down", colorDangerLight)
		t.Dark.Danger = colorDangerDark
		t.Dark.SetColor("down", colorDangerDark)
		if accent := cx.Env().AccentColor(); accent != 0 {
			accent |= 0xff
			applyAccentRole(&t.Light, accent, false)
			applyAccentRole(&t.Dark, accent, true)
		}
		cx.SetTheme(t)
	})
}

func applyAccentRole(p *core.Palette, accent core.Color, dark bool) {
	p.Accent = accent
	p.SetColor("accentFill", accent)
	if dark {
		p.AccentHover = core.RGB(0xffffff).Faded(alphaHoverMix).Over(accent)
		p.AccentPressed = core.RGB(0x000000).Faded(alphaHoverMix).Over(accent)
		p.Selection = accent.Faded(0.24)
		p.Focus = accent.Faded(0.80)
		return
	}
	p.AccentHover = core.RGB(0x000000).Faded(alphaHoverMix).Over(accent)
	p.AccentPressed = core.RGB(0x000000).Faded(0.25).Over(accent)
	p.Selection = accent.Faded(0.22)
	p.Focus = accent.Faded(0.55)
}

// Typography aliases keep GoPaste on NSGo's role scale without half-pixel steps.
var (
	typeHeading = ui.TypeHeading // 20/26 semibold — standalone window headings
	typeTitle   = ui.TypeTitle   // 15/20 semibold — dialogs & group titles
	typeBody    = ui.TypeBody    // 13/18 regular  — row previews, search, body & OCR text
	typeLabel   = ui.TypeLabel   // 13/18 medium   — headers, buttons & hotkey recorder
	typeCaption = ui.TypeCaption // 12/16 regular  — meta rows, notes, status & errors
	typeCode    = ui.TypeCode    // 12/18 mono     — color values, filenames & code
)
