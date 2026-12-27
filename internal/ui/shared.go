package ui

import (
	"context"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

// hideWindowControlsEffect keeps custom frameless window controls hidden
// across title-bar and caller-supplied reactive state transitions.
func hideWindowControlsEffect(cx *core.Scope, extraDeps ...func()) {
	cx.Effect(func() {
		_ = desktop.TitleBar(cx)
		for _, dep := range extraDeps {
			dep()
		}
		desktop.SetWindowControls(cx, desktop.WindowControls{Hidden: true})
	})
	cx.AfterFunc(0, func() {
		desktop.SetWindowControls(cx, desktop.WindowControls{Hidden: true})
	})
}

func (a *App) copyTextDirect(cx *core.Scope, text string) {
	if text == "" {
		return
	}
	if a.clipboard != nil {
		_ = a.clipboard.WriteText(context.Background(), text)
		return
	}
	cx.SetClipboard(text)
}

func selectableMetaValue(child core.Node) core.Node {
	return core.View{
		Selectable: true,
		Desktop:    core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		Style:      core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		Children:   []core.Node{child},
	}
}

func (a *App) previewMetaCard(cx *core.Scope, c clip.Clip) core.Node {
	colors := ui.ColorsOf(cx)
	filePath := clipFilePath(c)
	actionScope := a.root
	if actionScope == nil {
		actionScope = cx
	}
	return core.View{
		TestID: "preview-meta-card",
		Style:  core.Style{FlexShrink: core.NoShrink},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				rows := make([]core.Node, 0, 5)
				addRow := func(labelFn func(*core.Scope) string, value, testID string, selectable, truncateWithTooltip bool, trailing core.Node) {
					if value == "" && trailing == nil {
						return
					}
					sel := core.SelectableAuto
					if selectable {
						sel = core.SelectableOn
					}
					maxLines := 0
					var ellipsizeMode core.EllipsizeMode
					if truncateWithTooltip {
						maxLines = 1
						ellipsizeMode = core.EllipsizeTail
					}
					valNode := core.Node(core.Text{
						TestID:        testID,
						Content:       value,
						MaxLines:      maxLines,
						EllipsizeMode: ellipsizeMode,
						Selectable:    sel,
						Style:         ui.TypeCaption.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), TextAlign: core.TextAlignRight}),
						StyleFunc:     ui.Colored(colors.Text),
					})
					if selectable {
						valNode = selectableMetaValue(valNode)
					}
					if truncateWithTooltip {
						valNode = ui.Tooltip{
							Text:    value,
							Style:   core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
							Trigger: valNode,
						}
					}
					valChildren := []core.Node{valNode}
					if trailing != nil {
						valChildren = append(valChildren, trailing)
					}
					rows = append(rows, core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Gap:            12,
							Padding:        core.Symmetric(6, 0),
							Borders:        core.Edges{Top: 1},
						},
						StyleFunc: func() core.Style {
							return core.Style{BorderColor: colors.Line()}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return labelFn(cx) },
								Style:       ui.TypeCaption.Merge(core.Style{FlexShrink: core.NoShrink}),
								StyleFunc:   ui.Colored(colors.Muted),
							},
							core.View{
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyEnd,
									Gap:            6,
									FlexGrow:       1,
									MinWidth:       core.Pt(0),
								},
								Children: valChildren,
							},
						},
					})
				}

				addRow(locales.PreviewMetaName, c.FileName, "preview-file-name", true, true, nil)

				sizeBytes, sizeKnown := a.media.fileSizeKnown(filePath, c.FileSize)
				sizeLabel := formatFileSize(sizeBytes)
				if sizeLabel == "" && filePath != "" {
					if sizeKnown {
						sizeLabel = "0 B"
					} else {
						sizeLabel = "—"
					}
				}
				var saveBtn core.Node
				if filePath != "" {
					cc := c
					saveBtn = ui.IconButton{
						TestID:    "action-save-file",
						Icon:      lucide.Download,
						LabelFunc: func() string { return locales.ActionSaveFile(cx) },
						Tooltip:   func() string { return locales.ActionSaveFile(cx) },
						Variant:   ui.IconButtonGhost,
						Size:      22,
						IconSize:  13,
						OnPress:   func() { saveClipFile(actionScope, cc) },
					}
				}
				addRow(locales.PreviewMetaSize, sizeLabel, "preview-file-size", false, false, saveBtn)

				formatLabel := mediaFormatInfo(c)
				if c.Kind == clip.KindImage && filePath != "" {
					if formatLabel == "" {
						formatLabel = a.media.imageFormat(filePath)
					}
					if w, h, ok := a.media.imageDims(filePath); ok {
						if formatLabel != "" {
							formatLabel = fmt.Sprintf("%s · %d×%d", formatLabel, w, h)
						} else {
							formatLabel = fmt.Sprintf("%d×%d", w, h)
						}
					}
				}
				addRow(locales.PreviewMetaFormat, formatLabel, "preview-file-format", false, false, nil)

				var dur time.Duration
				switch c.Kind {
				case clip.KindVideo:
					dur = a.media.videoDuration(c.FilePath)
				case clip.KindAudio:
					if a.preview != nil {
						d := a.preview.audioDur.Get()
						if a.preview.audioClipID == c.ID {
							dur = d
						}
					}
				}
				if dur > 0 {
					addRow(locales.PreviewMetaDuration, formatPlaybackDuration(dur), "preview-file-duration", false, false, nil)
				}

				var revealBtn core.Node
				if filePath != "" {
					revealPath := filePath
					revealBtn = ui.IconButton{
						TestID:    "action-reveal-file",
						Icon:      lucide.FolderOpen,
						LabelFunc: func() string { return locales.ActionRevealFile(cx) },
						Tooltip:   func() string { return locales.ActionRevealFile(cx) },
						Variant:   ui.IconButtonGhost,
						Size:      22,
						IconSize:  13,
						OnPress:   func() { desktop.RevealFile(actionScope, revealPath, func(error) {}) },
					}
				}
				addRow(locales.PreviewMetaPath, filePath, "preview-file-path", true, true, revealBtn)

				return core.View{Children: rows}
			}),
		},
	}
}
