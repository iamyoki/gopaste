package ui

import (
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"gopaste/internal/domain/clip"
)

const dragExportDirName = "gopaste-drag-export"

type dragExportEntry struct {
	clipID string
	path   string
}

// dragExportSupportedKind reports whether a Clip without a file of its own can
// still be dragged out as a generated file. NSGo 0.8 only drags files out to
// other apps (DesktopViewProps.DragFiles); desktop.StartDrag carries custom
// application/x-nsgo-value.* payloads only and rejects text/plain and
// text/uri-list, so Text/Link/Color clips materialize a small cached file and
// drag that.
func dragExportSupportedKind(kind clip.Kind) bool {
	switch kind {
	case clip.KindText, clip.KindLink, clip.KindColor:
		return true
	default:
		return false
	}
}

func sanitizeDragFileStem(raw string, maxRunes int) string {
	raw = strings.TrimSpace(raw)
	var b strings.Builder
	runes := 0
	prevDash := false
	for _, r := range raw {
		if unicode.IsControl(r) {
			continue
		}
		if unicode.IsSpace(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
			continue
		}
		if runes >= maxRunes {
			break
		}
		b.WriteRune(r)
		runes++
		prevDash = false
	}
	return strings.Trim(b.String(), ".-_ ")
}

func firstNonEmptyLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line != "" {
			return line
		}
	}
	return ""
}

func clipLinkHref(c clip.Clip) string {
	if strings.TrimSpace(c.URL) != "" {
		return c.URL
	}
	return c.Text
}

func linkExportStem(href string) string {
	if u, err := url.Parse(href); err == nil && u.Hostname() != "" {
		return sanitizeDragFileStem(u.Hostname(), 40)
	}
	return "link"
}

func macWeblocContent(rawURL string) string {
	return "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" +
		"<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n" +
		"<plist version=\"1.0\">\n<dict>\n\t<key>URL</key>\n\t<string>" + html.EscapeString(rawURL) + "</string>\n</dict>\n</plist>\n"
}

func clipExportHash(c clip.Clip) string {
	h := strings.TrimSpace(c.Hash)
	if h == "" {
		h = clip.ComputeHash(c.Kind, []byte(c.Text))
	}
	if h == "" {
		h = strings.TrimSpace(c.ID)
	}
	if h == "" {
		return "clip"
	}
	return sanitizeDragFileStem(h, 8)
}

func (m *mediaThumbs) exportDir() string {
	if m != nil && strings.TrimSpace(m.dragExportDir) != "" {
		return m.dragExportDir
	}
	return filepath.Join(os.TempDir(), dragExportDirName)
}

// exportDragFile writes a cached file for a Text, Link or Color Clip and
// returns its absolute path. The clip's content hash is in the filename, so a
// repeated DragFiles evaluation is cheap and returns the same path.
func (m *mediaThumbs) exportDragFile(c clip.Clip) string {
	if m != nil && m.incognito {
		return ""
	}
	if !dragExportSupportedKind(c.Kind) {
		return ""
	}
	hash := clipExportHash(c)
	key := string(c.Kind) + ":" + c.ID + ":" + hash
	if m != nil {
		if m.dragExports == nil {
			m.dragExports = make(map[string]dragExportEntry)
		}
		if entry, ok := m.dragExports[key]; ok {
			if info, err := os.Stat(entry.path); err == nil && !info.IsDir() {
				return entry.path
			}
			delete(m.dragExports, key)
		}
	}

	var (
		content []byte
		stem    string
		ext     = ".txt"
	)
	switch c.Kind {
	case clip.KindText:
		content = []byte(c.Text)
		stem = sanitizeDragFileStem(firstNonEmptyLine(c.Text), 40)
		if stem == "" {
			stem = "text"
		}
	case clip.KindColor:
		content = []byte(c.Text)
		stem = sanitizeDragFileStem(c.Text, 24)
		if stem == "" {
			stem = "color"
		}
	case clip.KindLink:
		href := clipLinkHref(c)
		stem = linkExportStem(href)
		if stem == "" {
			stem = "link"
		}
		if runtime.GOOS == "darwin" {
			ext = ".webloc"
			content = []byte(macWeblocContent(href))
		} else {
			ext = ".url"
			content = []byte("[InternetShortcut]\r\nURL=" + href + "\r\n")
		}
	default:
		return ""
	}

	dir := m.exportDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	name := fmt.Sprintf("%s-%s%s", stem, hash, ext)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		return ""
	}
	if m != nil {
		m.dragExports[key] = dragExportEntry{clipID: c.ID, path: path}
	}
	return path
}

// removeDragExportsForClip evicts cached drag-export entries for id and
// removes their files from disk unless another live entry references them.
func (m *mediaThumbs) removeDragExportsForClip(id string) {
	if id == "" {
		return
	}
	m.evictDragExports(func(entry dragExportEntry) bool {
		return entry.clipID == id
	})
}

// pruneDragExports evicts cached drag-export entries whose Clips are no longer
// present in live and removes any now-unreferenced files from disk.
func (m *mediaThumbs) pruneDragExports(live []clip.Clip) {
	if m == nil || len(m.dragExports) == 0 {
		return
	}
	liveIDs := make(map[string]struct{}, len(live))
	for _, c := range live {
		liveIDs[c.ID] = struct{}{}
	}
	m.evictDragExports(func(entry dragExportEntry) bool {
		_, ok := liveIDs[entry.clipID]
		return !ok
	})
}

func (m *mediaThumbs) evictDragExports(drop func(dragExportEntry) bool) {
	if m == nil || len(m.dragExports) == 0 {
		return
	}
	var dropped []string
	for key, entry := range m.dragExports {
		if drop(entry) {
			dropped = append(dropped, entry.path)
			delete(m.dragExports, key)
		}
	}
	m.removeUnreferencedDragFiles(dropped)
}

func (m *mediaThumbs) removeUnreferencedDragFiles(paths []string) {
	if len(paths) == 0 {
		return
	}
	stillUsed := make(map[string]struct{}, len(m.dragExports))
	for _, entry := range m.dragExports {
		stillUsed[entry.path] = struct{}{}
	}
	removed := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		if _, keep := stillUsed[path]; keep {
			continue
		}
		if _, done := removed[path]; done {
			continue
		}
		removed[path] = struct{}{}
		_ = os.Remove(path)
	}
}

// clearDragExports drops all cached drag-export entries and removes every item
// inside the drag-export temp directory (including orphans from prior sessions).
func (m *mediaThumbs) clearDragExports() {
	if m == nil {
		return
	}
	clear(m.dragExports)
	dir := m.exportDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
	}
}
