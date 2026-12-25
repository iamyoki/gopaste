package ui

import (
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/locales"
)

const videoThumbMaxEdge = 320

// mediaThumbs caches asynchronously extracted video first-frame thumbnails,
// durations, image pixel dimensions, and file stat metadata.
// All map fields are accessed exclusively on the NSGo engine goroutine.
type mediaThumbs struct {
	root        *core.Scope
	ctx         context.Context
	version     *core.Signal[int]
	frames      map[string]*image.RGBA
	durations   map[string]time.Duration
	pending     map[string]bool
	failed      map[string]bool
	dims        map[string]image.Point
	dimsPending map[string]bool
	dimsFailed  map[string]bool
	sizes       map[string]int64
	missing     map[string]bool
	statPending map[string]bool
}

func newMediaThumbs(root *core.Scope) *mediaThumbs {
	return &mediaThumbs{
		root:        root,
		ctx:         root.Context(),
		version:     core.NewSignal(root, 0),
		frames:      make(map[string]*image.RGBA),
		durations:   make(map[string]time.Duration),
		pending:     make(map[string]bool),
		failed:      make(map[string]bool),
		dims:        make(map[string]image.Point),
		dimsPending: make(map[string]bool),
		dimsFailed:  make(map[string]bool),
		sizes:       make(map[string]int64),
		missing:     make(map[string]bool),
		statPending: make(map[string]bool),
	}
}

func (m *mediaThumbs) bump() {
	if m != nil && m.version != nil {
		m.version.Set(m.version.GetUntracked() + 1)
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
			if err != nil {
				m.failed[path] = true
				return
			}
			changed := false
			if vf.Duration > 0 {
				m.durations[path] = vf.Duration
				changed = true
			}
			if vf.Image != nil {
				m.frames[path] = vf.Image
				changed = true
			} else if vf.Duration <= 0 {
				m.failed[path] = true
			}
			if changed {
				m.bump()
			}
		})
	}()
	return nil
}

func (m *mediaThumbs) videoDuration(path string) time.Duration {
	if m == nil || path == "" {
		return 0
	}
	_ = m.version.Get()
	if d, ok := m.durations[path]; ok {
		return d
	}
	// Ensure extraction has been triggered so Duration populates asynchronously.
	_ = m.videoFrame(path)
	return 0
}

func (m *mediaThumbs) imageDims(path string) (int, int, bool) {
	if m == nil || path == "" {
		return 0, 0, false
	}
	_ = m.version.Get()
	if pt, ok := m.dims[path]; ok {
		return pt.X, pt.Y, pt.X > 0 && pt.Y > 0
	}
	if m.dimsPending[path] || m.dimsFailed[path] || m.root == nil || m.root.Disposed() {
		return 0, 0, false
	}
	m.dimsPending[path] = true
	go func() {
		f, err := os.Open(path)
		var cfg image.Config
		if err == nil {
			cfg, _, err = image.DecodeConfig(f)
			_ = f.Close()
		}
		m.root.Post(func() {
			delete(m.dimsPending, path)
			if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
				m.dimsFailed[path] = true
				return
			}
			m.dims[path] = image.Pt(cfg.Width, cfg.Height)
			m.bump()
		})
	}()
	return 0, 0, false
}

func (m *mediaThumbs) ensureStat(path string) {
	if m == nil || path == "" || m.root == nil || m.root.Disposed() {
		return
	}
	if _, ok := m.sizes[path]; ok {
		return
	}
	if m.missing[path] || m.statPending[path] {
		return
	}
	m.statPending[path] = true
	go func() {
		info, err := os.Stat(path)
		m.root.Post(func() {
			delete(m.statPending, path)
			if err != nil || info.IsDir() {
				m.missing[path] = true
				m.bump()
				return
			}
			delete(m.missing, path)
			m.sizes[path] = info.Size()
			m.bump()
		})
	}()
}

func (m *mediaThumbs) fileSize(path string, known int64) int64 {
	if known > 0 {
		return known
	}
	if m == nil || path == "" {
		return 0
	}
	_ = m.version.Get()
	if sz, ok := m.sizes[path]; ok {
		return sz
	}
	m.ensureStat(path)
	return 0
}

func (m *mediaThumbs) isPathMissing(path string) bool {
	if m == nil || path == "" {
		return true
	}
	_ = m.version.Get()
	if m.missing[path] {
		return true
	}
	m.ensureStat(path)
	return false
}

func clipFilePath(c clip.Clip) string {
	if c.FilePath != "" {
		return c.FilePath
	}
	if c.Kind == clip.KindImage && c.MediaPath != "" {
		return c.MediaPath
	}
	return ""
}

func clipSuggestedName(c clip.Clip) string {
	if c.FileName != "" {
		return c.FileName
	}
	if p := clipFilePath(c); p != "" {
		return filepath.Base(p)
	}
	return ""
}

func (m *mediaThumbs) dragFilesProps(c clip.Clip) core.DesktopViewProps {
	path := clipFilePath(c)
	if path == "" || !filepath.IsAbs(path) {
		return core.DesktopViewProps{}
	}
	return core.DesktopViewProps{
		DragFiles: func() []string {
			if m != nil && m.isPathMissing(path) {
				return nil
			}
			return []string{path}
		},
		OnDragFilesEnd: func(core.DragOperation) {},
	}
}

func saveClipFile(cx *core.Scope, c clip.Clip) {
	path := clipFilePath(c)
	if path == "" {
		return
	}
	cx.SaveFile(core.SaveOptions{
		Path: path,
		Name: clipSuggestedName(c),
	}, func(bool, string, error) {})
}

// mediaFormatInfo returns a human-readable uppercase format label (e.g. PNG, JPEG, MP4, MP3, PDF).
func mediaFormatInfo(c clip.Clip) string {
	candidates := []string{c.FileName, c.FilePath, c.MediaPath}
	for _, s := range candidates {
		if s == "" {
			continue
		}
		ext := strings.ToLower(strings.TrimSpace(filepath.Ext(s)))
		if ext == "" {
			continue
		}
		switch ext {
		case ".jpg", ".jpeg":
			return "JPEG"
		case ".png":
			return "PNG"
		case ".gif":
			return "GIF"
		case ".webp":
			return "WEBP"
		case ".bmp":
			return "BMP"
		case ".svg":
			return "SVG"
		default:
			return strings.ToUpper(strings.TrimPrefix(ext, "."))
		}
	}
	if c.Kind == clip.KindImage {
		return "PNG"
	}
	return ""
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

func previewOpenActionNode(cx *core.Scope, c clip.Clip) core.Node {
	if !isFileLikeKind(c.Kind) || c.FilePath == "" {
		return nil
	}
	path := c.FilePath
	name := c.FileName
	return ui.Button{
		TestID:   "action-open-file",
		TextFunc: func() string { return locales.ActionOpenFile(cx) },
		Icon:     lucide.ExternalLink,
		Variant:  ui.ButtonOutline,
		Size:     ui.SizeSmall,
		OnPress: func() {
			cx.OpenFile(core.SharedFile{Path: path, Name: name}, func(bool, error) {})
		},
	}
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
