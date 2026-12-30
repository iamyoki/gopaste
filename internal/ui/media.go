package ui

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "golang.org/x/image/webp"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

const (
	videoThumbMaxEdge     = 320
	mediaMaxAsyncWorkers  = 4
	imageSniffHeaderBytes = 512
)

// mediaThumbs caches asynchronously extracted video first-frame thumbnails,
// durations, image pixel dimensions, sniffed image formats, and file stat metadata.
// All map fields are accessed exclusively on the NSGo engine goroutine.
type mediaThumbs struct {
	root          *core.Scope
	ctx           context.Context
	sem           chan struct{}
	version       *core.Signal[int]
	frames        map[string]*image.RGBA
	durations     map[string]time.Duration
	pending       map[string]bool
	failed        map[string]bool
	dims          map[string]image.Point
	imgFormats    map[string]string
	dimsPending   map[string]bool
	dimsFailed    map[string]bool
	sizes         map[string]int64
	missing       map[string]bool
	statPending   map[string]bool
	dragExportDir string
	dragExports   map[string]dragExportEntry
	incognito     bool
	readMemPath   func(path string) ([]byte, error)
	memImages     map[string][]byte
}

func isMemURI(path string) bool {
	return strings.HasPrefix(path, "mem://")
}

func newMediaThumbs(root *core.Scope, dragExportDir string) *mediaThumbs {
	return &mediaThumbs{
		root:          root,
		ctx:           root.Context(),
		sem:           make(chan struct{}, mediaMaxAsyncWorkers),
		version:       core.NewSignal(root, 0),
		frames:        make(map[string]*image.RGBA),
		durations:     make(map[string]time.Duration),
		pending:       make(map[string]bool),
		failed:        make(map[string]bool),
		dims:          make(map[string]image.Point),
		imgFormats:    make(map[string]string),
		dimsPending:   make(map[string]bool),
		dimsFailed:    make(map[string]bool),
		sizes:         make(map[string]int64),
		missing:       make(map[string]bool),
		statPending:   make(map[string]bool),
		dragExportDir: dragExportDir,
		memImages:     make(map[string][]byte),
	}
}

func (m *mediaThumbs) setIncognito(on bool, readMemPath func(path string) ([]byte, error)) {
	if m == nil {
		return
	}
	m.incognito = on
	m.readMemPath = readMemPath
	clear(m.memImages)
	for k := range m.dims {
		if isMemURI(k) {
			delete(m.dims, k)
		}
	}
	for k := range m.imgFormats {
		if isMemURI(k) {
			delete(m.imgFormats, k)
		}
	}
	for k := range m.dimsPending {
		if isMemURI(k) {
			delete(m.dimsPending, k)
		}
	}
	for k := range m.dimsFailed {
		if isMemURI(k) {
			delete(m.dimsFailed, k)
		}
	}
	for k := range m.sizes {
		if isMemURI(k) {
			delete(m.sizes, k)
		}
	}
	for k := range m.missing {
		if isMemURI(k) {
			delete(m.missing, k)
		}
	}
	for k := range m.statPending {
		if isMemURI(k) {
			delete(m.statPending, k)
		}
	}
	m.bump()
}

func (m *mediaThumbs) memImageBytes(path string) ([]byte, bool) {
	if m == nil || !isMemURI(path) {
		return nil, false
	}
	if data, ok := m.memImages[path]; ok {
		return data, len(data) > 0
	}
	if m.readMemPath == nil {
		return nil, false
	}
	raw, err := m.readMemPath(path)
	if err != nil || len(raw) == 0 {
		return nil, false
	}
	cp := make([]byte, len(raw))
	copy(cp, raw)
	m.memImages[path] = cp
	m.sizes[path] = int64(len(cp))
	header := cp
	if len(header) > imageSniffHeaderBytes {
		header = header[:imageSniffHeaderBytes]
	}
	if sniffed := formatFromExt(clip.SniffImageExtension(header)); sniffed != "" {
		m.imgFormats[path] = sniffed
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(cp)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		m.dims[path] = image.Pt(cfg.Width, cfg.Height)
	}
	return cp, true
}

func (m *mediaThumbs) clipImageSource(c clip.Clip) core.ImageSource {
	if c.Kind != clip.KindImage {
		return core.ImageSource{}
	}
	if isMemURI(c.MediaPath) {
		if data, ok := m.memImageBytes(c.MediaPath); ok {
			return core.ImageSource{Data: data}
		}
		return core.ImageSource{}
	}
	path := m.displayPath(c)
	if path == "" || (m != nil && m.isPathMissing(path)) {
		return core.ImageSource{}
	}
	return core.ImageSource{URI: path}
}

func (a *App) clipImageSource(c clip.Clip) core.ImageSource {
	if a == nil || a.media == nil {
		if isMemURI(c.MediaPath) && a != nil && a.svc != nil {
			if data, err := a.svc.ReadImage(c); err == nil && len(data) > 0 {
				return core.ImageSource{Data: data}
			}
			return core.ImageSource{}
		}
		if path := clipFilePath(c); path != "" {
			return core.ImageSource{URI: path}
		}
		return core.ImageSource{}
	}
	return a.media.clipImageSource(c)
}

func (m *mediaThumbs) runAsync(work func()) {
	if m == nil || m.ctx == nil || m.root == nil || m.root.Disposed() {
		return
	}
	go func() {
		select {
		case m.sem <- struct{}{}:
			defer func() { <-m.sem }()
		case <-m.ctx.Done():
			return
		}
		if m.ctx.Err() != nil {
			return
		}
		work()
	}()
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
	m.runAsync(func() {
		vf, err := core.ExtractVideoFrame(ctx, path, core.VideoFrameOptions{
			At:      0,
			MaxEdge: videoThumbMaxEdge,
		})
		m.root.Post(func() {
			delete(m.pending, path)
			if err != nil {
				m.failed[path] = true
				m.bump()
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
				changed = true
			}
			if changed {
				m.bump()
			}
		})
	})
	return nil
}

func (m *mediaThumbs) videoFrameFailed(path string) bool {
	if m == nil || path == "" {
		return false
	}
	_ = m.version.Get()
	return m.failed[path]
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

func (m *mediaThumbs) ensureImageMeta(path string) {
	if m == nil || path == "" || isMemURI(path) || m.dimsPending[path] || m.dimsFailed[path] || m.root == nil || m.root.Disposed() {
		return
	}
	if _, ok := m.dims[path]; ok {
		return
	}
	m.dimsPending[path] = true
	m.runAsync(func() {
		var (
			cfg     image.Config
			sniffed string
			err     error
		)
		f, openErr := os.Open(path)
		if openErr != nil {
			err = openErr
		} else {
			var header [imageSniffHeaderBytes]byte
			n, _ := io.ReadFull(f, header[:])
			if n > 0 {
				sniffed = formatFromExt(clip.SniffImageExtension(header[:n]))
			}
			if _, seekErr := f.Seek(0, io.SeekStart); seekErr == nil {
				cfg, _, err = image.DecodeConfig(f)
			} else {
				err = seekErr
			}
			_ = f.Close()
		}
		m.root.Post(func() {
			delete(m.dimsPending, path)
			changed := false
			if sniffed != "" {
				if m.imgFormats[path] != sniffed {
					m.imgFormats[path] = sniffed
					changed = true
				}
			}
			if err == nil && cfg.Width > 0 && cfg.Height > 0 {
				m.dims[path] = image.Pt(cfg.Width, cfg.Height)
				changed = true
			} else if sniffed == "" {
				m.dimsFailed[path] = true
			} else {
				m.dimsFailed[path] = true
			}
			if changed {
				m.bump()
			}
		})
	})
}

func (m *mediaThumbs) imageDims(path string) (int, int, bool) {
	if m == nil || path == "" {
		return 0, 0, false
	}
	if isMemURI(path) {
		_, _ = m.memImageBytes(path)
		if pt, ok := m.dims[path]; ok {
			return pt.X, pt.Y, pt.X > 0 && pt.Y > 0
		}
		return 0, 0, false
	}
	_ = m.version.Get()
	if pt, ok := m.dims[path]; ok {
		return pt.X, pt.Y, pt.X > 0 && pt.Y > 0
	}
	m.ensureImageMeta(path)
	return 0, 0, false
}

func (m *mediaThumbs) imageFormat(path string) string {
	if m == nil || path == "" {
		return ""
	}
	if isMemURI(path) {
		_, _ = m.memImageBytes(path)
		return m.imgFormats[path]
	}
	_ = m.version.Get()
	if fmtName, ok := m.imgFormats[path]; ok {
		return fmtName
	}
	m.ensureImageMeta(path)
	return ""
}

func (m *mediaThumbs) recheckPath(path string) {
	if m == nil || path == "" || isMemURI(path) || m.root == nil || m.root.Disposed() {
		return
	}
	delete(m.statPending, path)
	m.runAsync(func() {
		info, err := os.Stat(path)
		m.root.Post(func() {
			if err != nil || info.IsDir() {
				m.missing[path] = true
				delete(m.sizes, path)
			} else {
				delete(m.missing, path)
				m.sizes[path] = info.Size()
			}
			m.bump()
		})
	})
}

func (m *mediaThumbs) ensureStat(path string) {
	if m == nil || path == "" || isMemURI(path) || m.root == nil || m.root.Disposed() {
		return
	}
	if _, ok := m.sizes[path]; ok {
		return
	}
	if m.missing[path] || m.statPending[path] {
		return
	}
	m.statPending[path] = true
	m.runAsync(func() {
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
	})
}

func (m *mediaThumbs) fileSizeKnown(path string, known int64) (int64, bool) {
	if known > 0 {
		return known, true
	}
	if m == nil || path == "" {
		return 0, false
	}
	if isMemURI(path) {
		if data, ok := m.memImageBytes(path); ok {
			return int64(len(data)), true
		}
		return 0, false
	}
	_ = m.version.Get()
	if sz, ok := m.sizes[path]; ok {
		return sz, true
	}
	m.ensureStat(path)
	return 0, false
}

// isPathMissing checks cached existence and subscribes to stat completions so
// reactive props such as DesktopViewProps.DragFiles clear when a file vanishes.
func (m *mediaThumbs) isPathMissing(path string) bool {
	if m == nil || path == "" {
		return true
	}
	if isMemURI(path) {
		_, ok := m.memImageBytes(path)
		return !ok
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

// displayPath resolves the path used for rendering and dragging an image clip,
// preferring in-memory URIs during Incognito Mode and falling back to MediaPath
// when a dual-path clip's original FilePath is missing.
func (m *mediaThumbs) displayPath(c clip.Clip) string {
	if c.Kind == clip.KindImage && isMemURI(c.MediaPath) {
		return c.MediaPath
	}
	if c.Kind == clip.KindImage && c.MediaPath != "" && c.FilePath != "" && m != nil && m.isPathMissing(c.FilePath) {
		return c.MediaPath
	}
	return clipFilePath(c)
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
	if m != nil && m.incognito && (isMemURI(c.MediaPath) || dragExportSupportedKind(c.Kind)) {
		return core.DesktopViewProps{}
	}
	if initial := clipFilePath(c); initial != "" && !isMemURI(initial) && filepath.IsAbs(initial) {
		return core.DesktopViewProps{
			DragFiles: func() []string {
				if m != nil && m.incognito && isMemURI(c.MediaPath) {
					return nil
				}
				path := m.displayPath(c)
				if path == "" || isMemURI(path) || !filepath.IsAbs(path) {
					return nil
				}
				if m != nil && m.isPathMissing(path) {
					return nil
				}
				return []string{path}
			},
			OnDragFilesEnd: func(core.DragOperation) {},
		}
	}
	if dragExportSupportedKind(c.Kind) {
		return core.DesktopViewProps{
			DragFiles: func() []string {
				if m != nil && m.incognito {
					return nil
				}
				if path := m.exportDragFile(c); path != "" {
					return []string{path}
				}
				return nil
			},
			OnDragFilesEnd: func(core.DragOperation) {},
		}
	}
	return core.DesktopViewProps{}
}

func (m *mediaThumbs) supportsDragFiles(c clip.Clip) bool {
	if m != nil && m.incognito && (isMemURI(c.MediaPath) || dragExportSupportedKind(c.Kind)) {
		return false
	}
	if p := clipFilePath(c); p != "" && !isMemURI(p) && filepath.IsAbs(p) {
		return true
	}
	return dragExportSupportedKind(c.Kind)
}

func (a *App) reportFileActionError(cx *core.Scope, path string, err error) {
	if path != "" && a.media != nil {
		a.media.recheckPath(path)
	}
	scope := a.root
	if scope == nil {
		scope = cx
	}
	if scope == nil {
		return
	}
	msg := locales.ActionDisabledFileMissing(scope)
	if err != nil && strings.TrimSpace(err.Error()) != "" {
		msg = err.Error()
	}
	a.showNotification(core.Notification{
		ID:    notifIDFileActionFailed,
		Title: locales.ActionFileErrorTitle(scope),
		Body:  msg,
	})
}

func (a *App) openClipFile(cx *core.Scope, c clip.Clip) {
	path := c.FilePath
	if path == "" || isMemURI(path) {
		return
	}
	name := c.FileName
	scope := a.root
	if scope == nil {
		scope = cx
	}
	scope.OpenFile(core.SharedFile{Path: path, Name: name}, func(ok bool, err error) {
		if err != nil || !ok {
			a.reportFileActionError(scope, path, err)
		}
	})
}

func (a *App) revealClipFile(cx *core.Scope, path string) {
	if path == "" || isMemURI(path) {
		return
	}
	scope := a.root
	if scope == nil {
		scope = cx
	}
	desktop.RevealFile(scope, path, func(err error) {
		if err != nil {
			a.reportFileActionError(scope, path, err)
		}
	})
}

func (a *App) saveClipFile(cx *core.Scope, c clip.Clip) {
	path := clipFilePath(c)
	if a.media != nil {
		path = a.media.displayPath(c)
	}
	if path == "" || isMemURI(path) {
		return
	}
	scope := a.root
	if scope == nil {
		scope = cx
	}
	scope.SaveFile(core.SaveOptions{
		Path: path,
		Name: clipSuggestedName(c),
	}, func(_ bool, _ string, err error) {
		if err != nil {
			a.reportFileActionError(scope, path, err)
		}
	})
}

func formatFromExt(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" {
		return ""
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

// mediaFormatInfo returns a human-readable uppercase format label (e.g. PNG, JPEG, MP4, MP3, PDF).
// Extensionless image clips return "" so callers can populate the format via magic-byte sniffing.
func mediaFormatInfo(c clip.Clip) string {
	candidates := []string{c.FileName, c.FilePath, c.MediaPath}
	for _, s := range candidates {
		if s == "" {
			continue
		}
		if fmtName := formatFromExt(filepath.Ext(s)); fmtName != "" {
			return fmtName
		}
	}
	return ""
}

func isFileLikeKind(kind clip.Kind) bool {
	return kind == clip.KindFile || kind == clip.KindVideo || kind == clip.KindAudio
}

func hasFileBackedPath(kind clip.Kind) bool {
	return kind == clip.KindImage || isFileLikeKind(kind)
}

func (m *mediaThumbs) thumbnailNode(c clip.Clip, testID string, width, height core.Length, resize core.ResizeMode) core.Node {
	if c.Kind == clip.KindImage {
		if path := clipFilePath(c); path != "" {
			if (isMemURI(c.MediaPath) || (c.MediaPath != "" && c.FilePath != "")) && m != nil {
				return core.Dynamic(func(_ *core.Scope) core.Node {
					src := m.clipImageSource(c)
					if src.Empty() {
						return nil
					}
					return core.Image{
						TestID:     testID,
						Source:     src,
						ResizeMode: resize,
						Style: core.Style{
							Width:        width,
							Height:       height,
							CornerRadius: radiusControl,
							FlexShrink:   core.NoShrink,
						},
					}
				})
			}
			src := core.ImageSource{URI: path}
			if m != nil {
				src = m.clipImageSource(c)
				if src.Empty() {
					return nil
				}
			}
			return core.Image{
				TestID:     testID,
				Source:     src,
				ResizeMode: resize,
				Style: core.Style{
					Width:        width,
					Height:       height,
					CornerRadius: radiusControl,
					FlexShrink:   core.NoShrink,
				},
			}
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
					CornerRadius: radiusControl,
					FlexShrink:   core.NoShrink,
				},
			}
		})
	}
	return nil
}

func (a *App) previewOpenActionNode(cx *core.Scope, c clip.Clip) core.Node {
	if !hasFileBackedPath(c.Kind) || c.FilePath == "" {
		return nil
	}
	path := c.FilePath
	cc := c
	isMissing := func() bool {
		return a.media != nil && a.media.isPathMissing(path)
	}
	btn := ui.Button{
		TestID:   "action-open-file",
		TextFunc: func() string { return locales.ActionOpenFile(cx) },
		Icon:     lucide.ExternalLink,
		Variant:  ui.ButtonOutline,
		Disabled: isMissing,
		OnPress: func() {
			a.openClipFile(cx, cc)
		},
	}
	return ui.Tooltip{
		TextFunc: func() string {
			if isMissing() {
				return locales.ActionDisabledFileMissing(cx)
			}
			return locales.ActionOpenFile(cx)
		},
		Trigger: btn,
	}
}

func (a *App) mediaActionsNode(cx *core.Scope, c clip.Clip) core.Node {
	openBtn := a.previewOpenActionNode(cx, c)
	if openBtn == nil {
		return nil
	}
	path := c.FilePath
	isMissing := func() bool {
		return a.media != nil && a.media.isPathMissing(path)
	}
	revealBtn := ui.Tooltip{
		TextFunc: func() string {
			if isMissing() {
				return locales.ActionDisabledFileMissing(cx)
			}
			return locales.ActionRevealFile(cx)
		},
		Trigger: ui.Button{
			TestID:   "action-reveal-file",
			TextFunc: func() string { return locales.ActionRevealFile(cx) },
			Icon:     lucide.FolderOpen,
			Variant:  ui.ButtonOutline,
			Size:     ui.SizeSmall,
			Disabled: isMissing,
			OnPress: func() {
				a.revealClipFile(cx, path)
			},
		},
	}
	return core.View{
		Style:    core.Style{Direction: core.Row, Gap: spaceSM, AlignItems: core.AlignCenter},
		Children: []core.Node{openBtn, revealBtn},
	}
}

func formatStorageBytes(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	return formatFileSize(bytes)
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
