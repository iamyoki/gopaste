package ui

import (
	"context"
	"fmt"
	"image"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/locales"
)

const videoThumbMaxEdge = 320

// mediaThumbs caches asynchronously extracted video first-frame thumbnails.
// All map fields are accessed exclusively on the NSGo engine goroutine.
type mediaThumbs struct {
	root    *core.Scope
	ctx     context.Context
	version *core.Signal[int]
	frames  map[string]*image.RGBA
	pending map[string]bool
	failed  map[string]bool
}

func newMediaThumbs(root *core.Scope) *mediaThumbs {
	return &mediaThumbs{
		root:    root,
		ctx:     root.Context(),
		version: core.NewSignal(root, 0),
		frames:  make(map[string]*image.RGBA),
		pending: make(map[string]bool),
		failed:  make(map[string]bool),
	}
}

func (m *mediaThumbs) videoFrame(path string) *image.RGBA {
	if m == nil || path == "" {
		return nil
	}
	// Subscribe callers so they re-render when an async extraction finishes.
	_ = m.version.Get()
	if img, ok := m.frames[path]; ok {
		return img
	}
	if m.pending[path] || m.failed[path] || m.root == nil || m.root.Disposed() {
		return nil
	}
	m.pending[path] = true
	ctx := m.ctx
	go func() {
		vf, err := core.ExtractVideoFrame(ctx, path, core.VideoFrameOptions{
			At:      0,
			MaxEdge: videoThumbMaxEdge,
		})
		m.root.Post(func() {
			delete(m.pending, path)
			if err != nil || vf.Image == nil {
				m.failed[path] = true
				return
			}
			m.frames[path] = vf.Image
			m.version.Set(m.version.GetUntracked() + 1)
		})
	}()
	return nil
}

func isFileLikeKind(kind clip.Kind) bool {
	return kind == clip.KindFile || kind == clip.KindVideo || kind == clip.KindAudio
}

func (m *mediaThumbs) thumbnailNode(c clip.Clip, testID string, width, height core.Length, resize core.ResizeMode) core.Node {
	if c.Kind == clip.KindImage && c.MediaPath != "" {
		return core.Image{
			TestID:     testID,
			Source:     core.ImageSource{URI: c.MediaPath},
			ResizeMode: resize,
			Style: core.Style{
				Width:        width,
				Height:       height,
				CornerRadius: 6,
				FlexShrink:   core.NoShrink,
			},
		}
	}
	if c.Kind == clip.KindVideo && c.FilePath != "" && m != nil {
		path := c.FilePath
		return core.Dynamic(func(_ *core.Scope) core.Node {
			frame := m.videoFrame(path)
			if frame == nil {
				return nil
			}
			return core.Image{
				TestID:     testID,
				Source:     core.ImageSource{Pixels: frame, Frozen: true},
				ResizeMode: resize,
				Style: core.Style{
					Width:        width,
					Height:       height,
					CornerRadius: 6,
					FlexShrink:   core.NoShrink,
				},
			}
		})
	}
	return nil
}

func mediaActionsNode(cx *core.Scope, c clip.Clip) core.Node {
	if !isFileLikeKind(c.Kind) || c.FilePath == "" {
		return nil
	}
	path := c.FilePath
	name := c.FileName
	return core.View{
		Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter},
		Children: []core.Node{
			ui.Button{
				TestID:   "action-open-file",
				TextFunc: func() string { return locales.ActionOpenFile(cx) },
				Icon:     lucide.ExternalLink,
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				OnPress: func() {
					cx.OpenFile(core.SharedFile{Path: path, Name: name}, func(bool, error) {})
				},
			},
			ui.Button{
				TestID:   "action-reveal-file",
				TextFunc: func() string { return locales.ActionRevealFile(cx) },
				Icon:     lucide.FolderOpen,
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				OnPress: func() {
					desktop.RevealFile(cx, path, func(error) {})
				},
			},
		},
	}
}

func formatFileSize(bytes int64) string {
	if bytes <= 0 {
		return ""
	}
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case bytes >= gb:
		return fmt.Sprintf("%.1f GB", float64(bytes)/float64(gb))
	case bytes >= mb:
		return fmt.Sprintf("%.1f MB", float64(bytes)/float64(mb))
	case bytes >= kb:
		return fmt.Sprintf("%.1f KB", float64(bytes)/float64(kb))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}
