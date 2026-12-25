package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/locales"
)

func colorToNSGo(cv clip.ColorValue) core.Color {
	hex := uint32(cv.R)<<16 | uint32(cv.G)<<8 | uint32(cv.B)
	return core.RGBA(hex, float32(cv.A)/255.0)
}

func colorSwatch(cx *core.Scope, cv clip.ColorValue, size core.Points, testID string) core.Node {
	colors := ui.ColorsOf(cx)
	radius := core.Points(4)
	if size >= 24 {
		radius = 6
	}
	fill := colorToNSGo(cv)

	if cv.HasAlpha() {
		return core.View{
			TestID: testID,
			Style: core.Style{
				Width:        core.Pt(size),
				Height:       core.Pt(size),
				CornerRadius: radius,
				BorderCurve:  core.BorderCurveContinuous,
				BorderWidth:  1,
				Overflow:     core.Hidden,
				FlexShrink:   core.NoShrink,
			},
			StyleFunc: func() core.Style {
				return core.Style{
					Background:  colors.Inset(),
					BorderColor: colors.Line(),
				}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						FlexGrow:   1,
						Background: fill,
					},
				},
			},
		}
	}

	return core.View{
		TestID: testID,
		Style: core.Style{
			Width:        core.Pt(size),
			Height:       core.Pt(size),
			CornerRadius: radius,
			BorderCurve:  core.BorderCurveContinuous,
			BorderWidth:  1,
			Background:   fill,
			FlexShrink:   core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{BorderColor: colors.Line()}
		},
	}
}

func (a *App) colorDetailNode(cx *core.Scope, c clip.Clip) core.Node {
	colors := ui.ColorsOf(cx)
	cv, ok := clip.ParseCSSColor(c.Text)
	if !ok {
		return core.Text{Content: c.Text, Selectable: core.SelectableOn, Style: ui.TypeCode}
	}

	fill := colorToNSGo(cv)
	swatchInner := core.View{
		TestID: "color-swatch-preview",
		Style: core.Style{
			Width:        core.Pct(100),
			Height:       core.Pt(88),
			CornerRadius: 10,
			BorderCurve:  core.BorderCurveContinuous,
			BorderWidth:  1,
			Overflow:     core.Hidden,
			FlexShrink:   core.NoShrink,
		},
		StyleFunc: func() core.Style {
			bg := fill
			if cv.HasAlpha() {
				bg = colors.Inset()
			}
			return core.Style{
				Background:  bg,
				BorderColor: colors.Line(),
			}
		},
	}
	if cv.HasAlpha() {
		swatchInner.Children = []core.Node{
			core.View{
				Style: core.Style{
					FlexGrow:   1,
					Background: fill,
				},
			},
		}
	}

	type formatEntry struct {
		label   string
		value   string
		valID   string
		copyID  string
	}
	hexLabel, rgbLabel, hslLabel := "HEX", "RGB", "HSL"
	if cv.HasAlpha() {
		hexLabel, rgbLabel, hslLabel = "HEXA", "RGBA", "HSLA"
	}
	entries := []formatEntry{
		{label: hexLabel, value: cv.Hex(), valID: "color-value-hex", copyID: "color-copy-hex"},
		{label: rgbLabel, value: cv.RGB(), valID: "color-value-rgb", copyID: "color-copy-rgb"},
		{label: hslLabel, value: cv.HSL(), valID: "color-value-hsl", copyID: "color-copy-hsl"},
	}

	rows := make([]core.Node, 0, len(entries))
	for i, e := range entries {
		val := e.value
		var borders core.Edges
		if i > 0 {
			borders = core.Edges{Top: 1}
		}
		rows = append(rows, core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        10,
				Padding:    core.Symmetric(8, 12),
				Borders:    borders,
			},
			StyleFunc: func() core.Style {
				return core.Style{BorderColor: colors.Line()}
			},
			Children: []core.Node{
				core.Text{
					Content:   e.label,
					Style:     core.Style{FontSize: 12, Width: core.Pt(44), FlexShrink: core.NoShrink},
					StyleFunc: ui.Colored(colors.Muted),
				},
				core.Text{
					TestID:     e.valID,
					Content:    val,
					Selectable: core.SelectableOn,
					Style:      ui.TypeCode.Merge(core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}),
				},
				ui.IconButton{
					TestID:    e.copyID,
					Icon:      lucide.Copy,
					Size:      26,
					IconSize:  14,
					Variant:   ui.IconButtonGhost,
					LabelFunc: func() string { return locales.Copy(cx) },
					Tooltip:   func() string { return locales.Copy(cx) },
					OnPress: func() {
						a.copyTextDirect(cx, val)
					},
				},
			},
		})
	}

	formatsCard := core.View{
		Style: core.Style{
			CornerRadius: 10,
			BorderCurve:  core.BorderCurveContinuous,
			BorderWidth:  1,
			Overflow:     core.Hidden,
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:  colors.Inset(),
				BorderColor: colors.Line(),
			}
		},
		Children: rows,
	}

	return vstack(core.Style{Gap: 12}, swatchInner, formatsCard)
}
