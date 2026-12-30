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

func metaValueText(txt core.Text) core.Node {
	txt.Selectable = core.SelectableOn
	txt.Style = typeCaption.Merge(core.Style{
		FlexShrink: core.Shrink(1),
		MinWidth:   core.Pt(0),
		TextAlign:  core.TextAlignRight,
		Color:      core.ColorText,
	}).Merge(txt.Style)
	return core.View{
		Selectable: true,
		Desktop:    core.DesktopViewProps{WindowDrag: core.WindowDragOff},
		Style:      core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		Children:   []core.Node{txt},
	}
}

func (a *App) previewMetaCard(cx *core.Scope, c clip.Clip) core.Node {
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
				addRow := func(labelFn func(*core.Scope) string, value, testID string, truncateWithTooltip bool, trailing core.Node) {
					if value == "" && trailing == nil {
						return
					}
					txt := core.Text{
						TestID:  testID,
						Content: value,
					}
					if truncateWithTooltip {
						txt.MaxLines = 1
						txt.EllipsizeMode = core.EllipsizeTail
					}
					valNode := metaValueText(txt)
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
							Gap:            spaceMD,
							Padding:        core.Symmetric(spaceSM, 0),
							Borders:        core.Edges{Top: 1},
							BorderColor:    ui.ColorLine,
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return labelFn(cx) },
								Style:       typeCaption.Merge(core.Style{FlexShrink: core.NoShrink, Color: core.ColorTextMuted}),
							},
							core.View{
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyEnd,
									Gap:            spaceXS,
									FlexGrow:       1,
									MinWidth:       core.Pt(0),
								},
								Children: valChildren,
							},
						},
					})
				}

				addRow(locales.PreviewMetaName, c.FileName, "preview-file-name", true, nil)

				metaPath := filePath
				if a.media != nil {
					if dp := a.media.displayPath(c); isMemURI(dp) {
						metaPath = dp
					}
				}
				sizeBytes, sizeKnown := a.media.fileSizeKnown(metaPath, c.FileSize)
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
					displayPath := filePath
					if a.media != nil {
						displayPath = a.media.displayPath(c)
					}
					if !isMemURI(displayPath) {
						saveMissing := func() bool {
							return a.media != nil && a.media.isPathMissing(displayPath)
						}
						saveBtn = ui.IconButton{
							TestID:    "action-save-file",
							Icon:      lucide.Download,
							LabelFunc: func() string { return locales.ActionSaveFile(cx) },
							Tooltip: func() string {
								if saveMissing() {
									return locales.ActionDisabledFileMissing(cx)
								}
								return locales.ActionSaveFile(cx)
							},
							Variant:  ui.IconButtonGhost,
							Size:     16,
							IconSize: 12,
							Disabled: saveMissing,
							OnPress:  func() { a.saveClipFile(actionScope, cc) },
						}
					}
				}
				addRow(locales.PreviewMetaSize, sizeLabel, "preview-file-size", false, saveBtn)

				formatLabel := mediaFormatInfo(c)
				if c.Kind == clip.KindImage && metaPath != "" {
					if formatLabel == "" {
						formatLabel = a.media.imageFormat(metaPath)
					}
					if w, h, ok := a.media.imageDims(metaPath); ok {
						if formatLabel != "" {
							formatLabel = fmt.Sprintf("%s · %d×%d", formatLabel, w, h)
						} else {
							formatLabel = fmt.Sprintf("%d×%d", w, h)
						}
					}
				}
				addRow(locales.PreviewMetaFormat, formatLabel, "preview-file-format", false, nil)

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
					addRow(locales.PreviewMetaDuration, formatPlaybackDuration(dur), "preview-file-duration", false, nil)
				}

				var revealBtn core.Node
				if filePath != "" && !isMemURI(filePath) {
					revealPath := filePath
					revealMissing := func() bool {
						return a.media != nil && a.media.isPathMissing(revealPath)
					}
					revealBtn = ui.IconButton{
						TestID:    "action-reveal-file",
						Icon:      lucide.FolderOpen,
						LabelFunc: func() string { return locales.ActionRevealFile(cx) },
						Tooltip: func() string {
							if revealMissing() {
								return locales.ActionDisabledFileMissing(cx)
							}
							return locales.ActionRevealFile(cx)
						},
						Variant:  ui.IconButtonGhost,
						Size:     16,
						IconSize: 12,
						Disabled: revealMissing,
						OnPress:  func() { a.revealClipFile(actionScope, revealPath) },
					}
				}
				addRow(locales.PreviewMetaPath, filePath, "preview-file-path", true, revealBtn)

				return core.View{Children: rows}
			}),
		},
	}
}
