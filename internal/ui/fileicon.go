package ui

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/core"

	"gopaste/internal/domain/clip"
)

// WithFileIcon attaches the OS-native file-type / default-application icon
// extractor used for missing or unplayable file/media placeholders.
func WithFileIcon(extractor clip.FileIcon) AppOption {
	return func(a *App) {
		a.fileIconAdapter = extractor
	}
}

// fileIcons asynchronously extracts and caches OS file-type icons in memory
// keyed by normalized lowercase extension (zero disk writes, Incognito safe).
type fileIcons struct {
	root      *core.Scope
	ctx       context.Context
	extractor clip.FileIcon
	sem       chan struct{}
	version   *core.Signal[int]
	data      map[string][]byte
	pending   map[string]bool
	failed    map[string]bool
}

func newFileIcons(root *core.Scope, extractor clip.FileIcon) *fileIcons {
	return &fileIcons{
		root:      root,
		ctx:       root.Context(),
		extractor: extractor,
		sem:       make(chan struct{}, mediaMaxAsyncWorkers),
		version:   core.NewSignal(root, 0),
		data:      make(map[string][]byte),
		pending:   make(map[string]bool),
		failed:    make(map[string]bool),
	}
}

func (fi *fileIcons) bump() {
	if fi != nil && fi.version != nil {
		fi.version.Set(fi.version.GetUntracked() + 1)
	}
}

func normalizeExtKey(ext string) string {
	e := strings.ToLower(strings.TrimSpace(ext))
	if e != "" && !strings.HasPrefix(e, ".") {
		e = "." + e
	}
	return e
}

func (fi *fileIcons) iconSource(ext string) core.ImageSource {
	if fi == nil || fi.extractor == nil || fi.root == nil || fi.root.Disposed() {
		return core.ImageSource{}
	}
	key := normalizeExtKey(ext)
	_ = fi.version.Get()
	if raw, ok := fi.data[key]; ok && len(raw) > 0 {
		return core.ImageSource{Data: raw}
	}
	if fi.pending[key] || fi.failed[key] {
		return core.ImageSource{}
	}
	fi.pending[key] = true
	ctx := fi.ctx
	extractor := fi.extractor
	go func() {
		select {
		case fi.sem <- struct{}{}:
			defer func() { <-fi.sem }()
		case <-ctx.Done():
			return
		}
		if ctx.Err() != nil {
			return
		}
		raw, err := extractor.ExtractFileIcon(ctx, key)
		if fi.root == nil || fi.root.Disposed() {
			return
		}
		fi.root.Post(func() {
			delete(fi.pending, key)
			if err != nil || len(raw) == 0 {
				fi.failed[key] = true
				return
			}
			fi.data[key] = append([]byte(nil), raw...)
			fi.bump()
		})
	}()
	return core.ImageSource{}
}

func clipFileExtension(c clip.Clip) string {
	for _, candidate := range []string{c.FileName, c.FilePath, c.MediaPath} {
		if ext := filepath.Ext(strings.TrimSpace(candidate)); ext != "" {
			return strings.ToLower(ext)
		}
	}
	return ""
}

func (a *App) fallbackFileIconNode(c clip.Clip, fallback func() *core.SVG, iconSize, svgSize core.Points, testID string) core.Node {
	ext := clipFileExtension(c)
	return core.Dynamic(func(_ *core.Scope) core.Node {
		if a != nil && a.fileIcons != nil && ext != "" {
			if src := a.fileIcons.iconSource(ext); !src.Empty() {
				return core.Image{
					TestID:     testID,
					Source:     src,
					ResizeMode: core.Contain,
					Style: core.Style{
						Width:      core.Pt(iconSize),
						Height:     core.Pt(iconSize),
						FlexShrink: core.NoShrink,
					},
				}
			}
		}
		return core.Icon{
			SVG: fallback(),
			Style: core.Style{
				Width:      core.Pt(svgSize),
				Height:     core.Pt(svgSize),
				FlexShrink: core.NoShrink,
				Color:      core.ColorTextMuted,
			},
		}
	})
}
