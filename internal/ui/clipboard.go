package ui

import (
	"context"
	"encoding/binary"
	"os"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"gopaste/internal/domain/clip"
)

const (
	clipboardPollInterval   = 250 * time.Millisecond
	clipboardMaxBusyRetries = 12
)

// ScopeClipboard adapts NSGo's System Clipboard API on the app root scope to
// clip.Clipboard while notifying the background watcher of self-writes so they
// are not echoed back into Clip History.
type ScopeClipboard struct {
	cx          *core.Scope
	onSelfWrite func()
}

var _ clip.Clipboard = (*ScopeClipboard)(nil)

// NewClipboard constructs a ScopeClipboard bound to the app root scope.
func NewClipboard(cx *core.Scope) *ScopeClipboard {
	return &ScopeClipboard{cx: cx}
}

func (c *ScopeClipboard) setOnSelfWrite(fn func()) {
	c.onSelfWrite = fn
}

func (c *ScopeClipboard) write(ctx context.Context, fn func(*core.Scope)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.cx == nil {
		return nil
	}
	fn(c.cx)
	if c.onSelfWrite != nil {
		c.onSelfWrite()
	}
	return nil
}

// WriteText writes text to the System Clipboard.
func (c *ScopeClipboard) WriteText(ctx context.Context, text string) error {
	return c.write(ctx, func(cx *core.Scope) { cx.SetClipboard(text) })
}

// WriteImage writes encoded image bytes to the System Clipboard.
func (c *ScopeClipboard) WriteImage(ctx context.Context, data []byte) error {
	return c.write(ctx, func(cx *core.Scope) { cx.SetClipboardImage(data) })
}

// WriteFiles writes local file paths to the System Clipboard.
func (c *ScopeClipboard) WriteFiles(ctx context.Context, paths []string) error {
	return c.write(ctx, func(cx *core.Scope) { cx.WriteClipboardFiles(paths) })
}

var presenceSensitiveFormats = []string{
	"org.nspasteboard.ConcealedType",
	"org.nspasteboard.TransientType",
	"com.agilebits.onepassword",
	"ExcludeClipboardContentFromMonitorProcessing",
	"Clipboard Viewer Ignore",
	"x-kde-passwordManagerHint",
}

const historyOptOutFormat = "CanIncludeInClipboardHistory"

func isPresenceSensitiveFormat(format string) bool {
	for _, marker := range presenceSensitiveFormats {
		if strings.EqualFold(format, marker) {
			return true
		}
	}
	return false
}

func hasPresenceSensitiveFormat(formats []string) bool {
	for _, f := range formats {
		if isPresenceSensitiveFormat(f) {
			return true
		}
	}
	return false
}

func hasHistoryOptOutFormat(formats []string) bool {
	for _, f := range formats {
		if strings.EqualFold(f, historyOptOutFormat) {
			return true
		}
	}
	return false
}

func isSensitiveClipboardItems(items []core.ClipboardItem) bool {
	for _, item := range items {
		for _, rep := range item.Representations {
			if isPresenceSensitiveFormat(rep.Type) {
				return true
			}
			// Fail closed on missing, truncated, or zero DWORD values.
			if strings.EqualFold(rep.Type, historyOptOutFormat) {
				if len(rep.Data) < 4 || binary.LittleEndian.Uint32(rep.Data[:4]) == 0 {
					return true
				}
			}
		}
	}
	return false
}

type clipboardWatcher struct {
	cx               *core.Scope
	interval         time.Duration
	reader           clip.ClipboardReader
	onCapture        func(clip.CaptureInput)
	resolveSource    func(sourceID, fallback string) string
	lastChangeCount  int64
	busyCount        int64
	busyRetries      int
	selfWritePending int
	polling          bool
}

func newClipboardWatcher(cx *core.Scope, interval time.Duration, onCapture func(clip.CaptureInput)) *clipboardWatcher {
	return &clipboardWatcher{
		cx:              cx,
		interval:        interval,
		onCapture:       onCapture,
		lastChangeCount: -1,
	}
}

func (w *clipboardWatcher) start() {
	if w.cx == nil || w.cx.Disposed() {
		return
	}
	w.cx.ClipboardChangeCount(func(n int64) {
		if n >= 0 {
			w.lastChangeCount = n
		}
		w.schedule()
	})
}

func (w *clipboardWatcher) schedule() {
	if w.cx == nil || w.cx.Disposed() {
		return
	}
	w.cx.AfterFunc(w.interval, w.poll)
}

func (w *clipboardWatcher) markSelfWrite() {
	if w.cx == nil || w.cx.Disposed() {
		return
	}
	w.selfWritePending++
	w.cx.ClipboardChangeCount(func(n int64) {
		if n >= 0 {
			w.lastChangeCount = n
		}
		if w.selfWritePending > 0 {
			w.selfWritePending--
		}
	})
}

func (w *clipboardWatcher) aborted() bool {
	return w.cx.Disposed() || w.selfWritePending > 0
}

func (w *clipboardWatcher) poll() {
	if w.cx == nil || w.cx.Disposed() {
		return
	}
	if w.selfWritePending > 0 || w.polling {
		w.schedule()
		return
	}
	w.polling = true
	finish := func() {
		w.polling = false
		w.schedule()
	}
	w.cx.ClipboardChangeCount(func(count int64) {
		if w.aborted() || count < 0 || count == w.lastChangeCount {
			finish()
			return
		}
		seenCount := count
		if w.reader != nil {
			w.readWithPlatformReader(seenCount, finish)
			return
		}
		w.cx.ClipboardFormats(func(formats []string) {
			if w.aborted() {
				finish()
				return
			}
			if hasPresenceSensitiveFormat(formats) {
				w.lastChangeCount = seenCount
				finish()
				return
			}
			if hasHistoryOptOutFormat(formats) {
				w.cx.ReadClipboardItems(func(items []core.ClipboardItem, err error) {
					if w.aborted() {
						finish()
						return
					}
					// Fail closed if the opt-out format cannot be inspected.
					if err != nil || isSensitiveClipboardItems(items) {
						w.lastChangeCount = seenCount
						finish()
						return
					}
					w.readAndEmitContent(seenCount, finish)
				})
				return
			}
			w.readAndEmitContent(seenCount, finish)
		})
	})
}

func (w *clipboardWatcher) readWithPlatformReader(seenCount int64, finish func()) {
	reader := w.reader
	source, sourceID := w.frontmostSource()
	ctx := w.cx.Context()
	go func() {
		snap, err := reader.ReadSnapshot(ctx)
		if w.cx == nil || w.cx.Disposed() {
			return
		}
		w.cx.Post(func() {
			if w.aborted() {
				finish()
				return
			}
			if err != nil || snap.Busy {
				if w.busyCount != seenCount {
					w.busyCount = seenCount
					w.busyRetries = 0
				}
				w.busyRetries++
				if w.busyRetries >= clipboardMaxBusyRetries {
					// Stop retrying permanently unreadable payloads for this change.
					w.lastChangeCount = seenCount
					w.busyRetries = 0
				}
				finish()
				return
			}
			w.busyRetries = 0
			if snap.Sensitive {
				w.lastChangeCount = seenCount
				finish()
				return
			}
			if len(snap.Files) > 0 {
				inputs := make([]clip.CaptureInput, 0, len(snap.Files))
				for _, path := range snap.Files {
					info, statErr := os.Stat(path)
					if statErr != nil || info.IsDir() {
						continue
					}
					inputs = append(inputs, clip.CaptureInput{
						Kind:     clip.ClassifyFilePath(path),
						FilePath: path,
						FileName: info.Name(),
						FileSize: info.Size(),
						Source:   source,
						SourceID: sourceID,
					})
				}
				if len(inputs) > 0 {
					w.commitIfUnchanged(seenCount, finish, func() {
						if w.onCapture != nil {
							for _, in := range inputs {
								w.onCapture(in)
							}
						}
					})
					return
				}
			}
			if len(snap.ImageData) > 0 {
				data := snap.ImageData
				w.commitIfUnchanged(seenCount, finish, func() {
					if w.onCapture != nil {
						w.onCapture(clip.CaptureInput{
							Kind:      clip.KindImage,
							ImageData: data,
							Source:    source,
							SourceID:  sourceID,
						})
					}
				})
				return
			}
			w.commitIfUnchanged(seenCount, finish, func() {
				if w.onCapture != nil && snap.Text != "" {
					w.onCapture(clip.CaptureInput{
						Kind:     clip.KindText,
						Text:     snap.Text,
						Source:   source,
						SourceID: sourceID,
					})
				}
			})
		})
	}()
}

func (w *clipboardWatcher) frontmostSource() (name, id string) {
	if w.cx == nil || w.cx.Disposed() {
		return "", ""
	}
	type frontInfo struct {
		name string
		id   string
	}
	info := core.Untracked(w.cx, func() frontInfo {
		if !desktop.CanReadFrontmostApp(w.cx) {
			return frontInfo{}
		}
		front := desktop.FrontmostApp(w.cx)
		if selfID := core.App().ID; selfID != "" && front.ID == selfID {
			return frontInfo{}
		}
		return frontInfo{name: front.Name, id: front.ID}
	})
	if w.resolveSource != nil && (info.name != "" || info.id != "") {
		info.name = w.resolveSource(info.id, info.name)
	}
	return info.name, info.id
}

func (w *clipboardWatcher) readAndEmitContent(seenCount int64, finish func()) {
	w.cx.ReadClipboardFiles(func(uris []string) {
		if w.aborted() {
			finish()
			return
		}
		source, sourceID := w.frontmostSource()
		var fileInputs []clip.CaptureInput
		for _, raw := range uris {
			f, err := core.FileFromURL(raw)
			if err != nil || f.Path == "" {
				continue
			}
			size := f.Size
			if size <= 0 {
				if info, err := os.Stat(f.Path); err == nil && !info.IsDir() {
					size = info.Size()
				}
			}
			fileInputs = append(fileInputs, clip.CaptureInput{
				Kind:     clip.ClassifyFilePath(f.Path),
				FilePath: f.Path,
				FileName: f.Name,
				FileSize: size,
				Source:   source,
				SourceID: sourceID,
			})
		}
		if len(fileInputs) > 0 {
			w.commitIfUnchanged(seenCount, finish, func() {
				if w.onCapture != nil {
					for _, in := range fileInputs {
						w.onCapture(in)
					}
				}
			})
			return
		}
		w.readAndEmitImageOrText(seenCount, source, sourceID, finish)
	})
}

func (w *clipboardWatcher) readAndEmitImageOrText(seenCount int64, source, sourceID string, finish func()) {
	w.cx.HasClipboardImage(func(hasImage bool) {
		if w.aborted() {
			finish()
			return
		}
		if !hasImage {
			w.readAndEmitText(seenCount, source, sourceID, finish)
			return
		}
		w.cx.ReadClipboardImage(func(img core.ClipboardImage, ok bool, err error) {
			if w.aborted() {
				finish()
				return
			}
			if err != nil || !ok || len(img.PNG) == 0 {
				w.readAndEmitText(seenCount, source, sourceID, finish)
				return
			}
			data := img.PNG
			w.commitIfUnchanged(seenCount, finish, func() {
				if w.onCapture != nil {
					w.onCapture(clip.CaptureInput{
						Kind:      clip.KindImage,
						ImageData: data,
						Source:    source,
						SourceID:  sourceID,
					})
				}
			})
		})
	})
}

func (w *clipboardWatcher) readAndEmitText(seenCount int64, source, sourceID string, finish func()) {
	w.cx.ReadClipboard(func(text string) {
		if w.aborted() {
			finish()
			return
		}
		w.commitIfUnchanged(seenCount, finish, func() {
			if w.onCapture != nil {
				w.onCapture(clip.CaptureInput{
					Kind:     clip.KindText,
					Text:     text,
					Source:   source,
					SourceID: sourceID,
				})
			}
		})
	})
}

func (w *clipboardWatcher) commitIfUnchanged(seenCount int64, finish func(), emit func()) {
	// Confirm the clipboard did not change (e.g. to a sensitive clip) while reading.
	w.cx.ClipboardChangeCount(func(afterCount int64) {
		defer finish()
		if w.aborted() || afterCount != seenCount {
			return
		}
		w.lastChangeCount = seenCount
		emit()
	})
}
