package ui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/core"

	"gopaste/internal/domain/clip"
)

func (a *App) resolveSourceName(sourceID, fallback string) string {
	if a != nil && a.sourceNameFn != nil {
		return a.sourceNameFn(sourceID, fallback)
	}
	return fallback
}

// WithAppIcon attaches the OS-native source-application icon extractor.
func WithAppIcon(extractor clip.AppIcon) AppOption {
	return func(a *App) {
		a.appIconAdapter = extractor
	}
}

// appIcons asynchronously extracts and caches source-application icon PNGs on
// disk (under CacheDir/appicons/) keyed by SHA-256 of SourceID. All maps and
// signals are accessed exclusively on the NSGo engine goroutine.
type appIcons struct {
	root      *core.Scope
	ctx       context.Context
	extractor clip.AppIcon
	cacheDir  string
	sem       chan struct{}
	version   *core.Signal[int]
	paths     map[string]string
	pending   map[string]bool
	failed    map[string]bool
}

func newAppIcons(root *core.Scope, extractor clip.AppIcon) *appIcons {
	var cacheDir string
	if root != nil {
		if base := strings.TrimSpace(root.CacheDir()); base != "" {
			cacheDir = filepath.Join(base, "appicons")
		}
	}
	return &appIcons{
		root:      root,
		ctx:       root.Context(),
		extractor: extractor,
		cacheDir:  cacheDir,
		sem:       make(chan struct{}, mediaMaxAsyncWorkers),
		version:   core.NewSignal(root, 0),
		paths:     make(map[string]string),
		pending:   make(map[string]bool),
		failed:    make(map[string]bool),
	}
}

func (ic *appIcons) bump() {
	if ic != nil && ic.version != nil {
		ic.version.Set(ic.version.GetUntracked() + 1)
	}
}

func appIconCachePath(cacheDir, sourceID string) string {
	if cacheDir == "" || sourceID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(sourceID))
	return filepath.Join(cacheDir, hex.EncodeToString(sum[:])+".png")
}

func (ic *appIcons) iconPath(sourceID string) string {
	id := strings.TrimSpace(sourceID)
	if ic == nil || id == "" {
		return ""
	}
	_ = ic.version.Get()
	if p, ok := ic.paths[id]; ok {
		return p
	}
	if ic.pending[id] || ic.failed[id] || ic.extractor == nil || ic.root == nil || ic.root.Disposed() {
		return ""
	}
	ic.pending[id] = true
	ctx := ic.ctx
	cachePath := appIconCachePath(ic.cacheDir, id)
	extractor := ic.extractor
	go func() {
		select {
		case ic.sem <- struct{}{}:
			defer func() { <-ic.sem }()
		case <-ctx.Done():
			return
		}
		if ctx.Err() != nil {
			return
		}
		if cachePath != "" {
			if info, err := os.Stat(cachePath); err == nil && !info.IsDir() && info.Size() > 0 {
				ic.finish(id, cachePath, nil)
				return
			}
		}
		data, err := extractor.ExtractIcon(ctx, id)
		if err != nil || len(data) == 0 {
			ic.finish(id, "", err)
			return
		}
		if cachePath == "" {
			ic.finish(id, "", os.ErrInvalid)
			return
		}
		if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
			ic.finish(id, "", err)
			return
		}
		tmpPath := cachePath + ".tmp"
		if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
			_ = os.Remove(tmpPath)
			ic.finish(id, "", err)
			return
		}
		if err := os.Rename(tmpPath, cachePath); err != nil {
			_ = os.Remove(tmpPath)
			ic.finish(id, "", err)
			return
		}
		ic.finish(id, cachePath, nil)
	}()
	return ""
}

func (ic *appIcons) finish(id, path string, err error) {
	if ic.root == nil || ic.root.Disposed() {
		return
	}
	ic.root.Post(func() {
		delete(ic.pending, id)
		if err != nil || path == "" {
			ic.failed[id] = true
			return
		}
		ic.paths[id] = path
		ic.bump()
	})
}

// iconNode returns a reactive image node showing the source application's icon,
// or nil when sourceID is empty or icon extraction fails.
func (ic *appIcons) iconNode(sourceID, testID string, size core.Points) core.Node {
	id := strings.TrimSpace(sourceID)
	if ic == nil || id == "" {
		return nil
	}
	return core.Dynamic(func(_ *core.Scope) core.Node {
		path := ic.iconPath(id)
		if path == "" {
			return nil
		}
		return core.Image{
			TestID:     testID,
			Source:     core.ImageSource{URI: path},
			ResizeMode: core.Contain,
			Style: core.Style{
				Width:        core.Pt(size),
				Height:       core.Pt(size),
				CornerRadius: radiusChip,
				FlexShrink:   core.NoShrink,
			},
		}
	})
}
