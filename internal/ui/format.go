package ui

import (
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

var allKindOrder = []clip.Kind{
	clip.KindText,
	clip.KindLink,
	clip.KindColor,
	clip.KindImage,
	clip.KindVideo,
	clip.KindAudio,
	clip.KindFile,
}

func hstack(style core.Style, children ...core.Node) core.Node {
	baseStyle := core.Style{Direction: core.Row, AlignItems: core.AlignCenter}
	return core.View{Style: baseStyle.Merge(style), Children: children}
}

func vstack(style core.Style, children ...core.Node) core.Node {
	baseStyle := core.Style{Direction: core.Column}
	return core.View{Style: baseStyle.Merge(style), Children: children}
}

func mergeDragProps(baseProps, dragProps core.DesktopViewProps) core.DesktopViewProps {
	if dragProps.DragFiles != nil {
		baseProps.DragFiles = dragProps.DragFiles
		baseProps.OnDragFilesEnd = dragProps.OnDragFilesEnd
	}
	return baseProps
}

func filterVisibleKinds(all []clip.Clip) []clip.Kind {
	present := make(map[clip.Kind]bool)
	for _, c := range all {
		present[c.Kind] = true
	}
	out := make([]clip.Kind, 0, len(allKindOrder)+1)
	out = append(out, "")
	for _, k := range allKindOrder {
		if present[k] {
			out = append(out, k)
		}
	}
	return out
}

func rowPreviewText(c clip.Clip) string {
	var txt string
	switch c.Kind {
	case clip.KindLink:
		txt = c.URL
		if txt == "" {
			txt = c.Text
		}
	case clip.KindImage:
		txt = clip.NormalizeOCRText(c.OCRText)
		if txt == "" {
			return ""
		}
	case clip.KindVideo, clip.KindAudio, clip.KindFile:
		txt = c.FileName
		if txt == "" {
			txt = c.FilePath
		}
	default:
		txt = c.Text
	}
	if txt == "" {
		txt = string(c.Kind)
	}
	return strings.Join(strings.Fields(txt), " ")
}

func kindFilterTestID(k clip.Kind) string {
	if k == "" {
		return "filter-all"
	}
	return "filter-" + string(k)
}

func kindFilterLabel(cx *core.Scope, k clip.Kind) string {
	switch k {
	case clip.KindText:
		return locales.FilterText(cx)
	case clip.KindLink:
		return locales.FilterLink(cx)
	case clip.KindColor:
		return locales.FilterColor(cx)
	case clip.KindImage:
		return locales.FilterImage(cx)
	case clip.KindVideo:
		return locales.FilterVideo(cx)
	case clip.KindAudio:
		return locales.FilterAudio(cx)
	case clip.KindFile:
		return locales.FilterFile(cx)
	default:
		return locales.FilterAll(cx)
	}
}

func kindBadgeLabel(cx *core.Scope, k clip.Kind) string {
	switch k {
	case clip.KindText:
		return locales.KindTextBadge(cx)
	case clip.KindLink:
		return locales.KindLinkBadge(cx)
	case clip.KindColor:
		return locales.KindColorBadge(cx)
	case clip.KindImage:
		return locales.KindImageBadge(cx)
	case clip.KindVideo:
		return locales.KindVideoBadge(cx)
	case clip.KindAudio:
		return locales.KindAudioBadge(cx)
	case clip.KindFile:
		return locales.KindFileBadge(cx)
	default:
		return string(k)
	}
}

func kindIcon(k clip.Kind) func() *core.SVG {
	switch k {
	case clip.KindLink:
		return lucide.Link
	case clip.KindColor:
		return lucide.Palette
	case clip.KindImage:
		return lucide.Image
	case clip.KindVideo:
		return lucide.Film
	case clip.KindAudio:
		return lucide.AudioLines
	case clip.KindFile:
		return lucide.File
	default:
		return lucide.FileText
	}
}

func kindTint(cx *core.Scope, colors ui.Colors, k clip.Kind) core.Color {
	switch k {
	case clip.KindLink:
		return colors.Accent()
	case clip.KindColor:
		// Distinct rose/magenta categorical hue differentiates Color clips from Link (Accent).
		if cx.Dark() {
			return core.RGB(0xf472b6)
		}
		return core.RGB(0xdb2777)
	case clip.KindImage:
		return colors.Up()
	case clip.KindVideo:
		return colors.Warn()
	case clip.KindAudio:
		// Distinct purple categorical hue differentiates Audio clips from Video (Warn) and Image (Up).
		if cx.Dark() {
			return core.RGB(0xc084fc)
		}
		return core.RGB(0x9333ea)
	default:
		return colors.Muted()
	}
}

func formatRelativeTime(cx *core.Scope, t time.Time) string {
	if t.IsZero() {
		return locales.TimeJustNow(cx)
	}
	d := cx.WallTime().Sub(t)
	if d < time.Minute {
		return locales.TimeJustNow(cx)
	}
	if d < time.Hour {
		return locales.TimeMinutesAgo(cx, strconv.Itoa(int(d/time.Minute)))
	}
	if d < 24*time.Hour {
		return locales.TimeHoursAgo(cx, strconv.Itoa(int(d/time.Hour)))
	}
	return locales.TimeDaysAgo(cx, strconv.Itoa(int(d/(24*time.Hour))))
}
