// Package clip contains GoPaste's core domain model, retention and deduplication
// rules, use-case service, and port interfaces. It has zero UI or storage
// implementation dependencies.
package clip

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// Kind classifies a captured Clip.
type Kind string

const (
	KindText  Kind = "text"
	KindLink  Kind = "link"
	KindColor Kind = "color"
	KindImage Kind = "image"
	KindVideo Kind = "video"
	KindAudio Kind = "audio"
	KindFile  Kind = "file"
)

// SelectMode controls what happens when a user activates a Clip.
type SelectMode uint8

const (
	SelectAutoPaste SelectMode = iota
	SelectCopyOnly
)

// Clip is a single record captured from the System Clipboard into Clip History.
type Clip struct {
	ID         string
	Kind       Kind
	Hash       string
	Text       string
	URL        string
	FilePath   string
	FileName   string
	FileSize   int64
	MediaPath  string
	Source     string
	SourceID   string
	OCRText    string
	OCRBlocks  []OCRBlock
	Pinned     bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
	UploadedAt time.Time
}

// CaptureInput represents raw content read from the System Clipboard.
type CaptureInput struct {
	Kind      Kind
	Text      string
	ImageData []byte
	FilePath  string
	FileName  string
	FileSize  int64
	Source    string
	SourceID  string
	Sensitive bool
}

// Filter scopes Clip History queries. An empty Kind matches all kinds.
type Filter struct {
	Kind  Kind
	Query string
}

// DefaultMaxStorageBytes is the default rolling Clip History storage cap (200 MiB).
const DefaultMaxStorageBytes int64 = 200 << 20

// RetentionPolicy bounds Clip History disk usage for non-pinned Clips.
// Zero MaxBytes means unlimited.
type RetentionPolicy struct {
	MaxBytes int64
}

// DefaultRetentionPolicy returns GoPaste's default rolling retention limits.
func DefaultRetentionPolicy() RetentionPolicy {
	return RetentionPolicy{
		MaxBytes: DefaultMaxStorageBytes,
	}
}

// ClassifyText returns KindColor for a single-line valid CSS color,
// KindLink for a single-line http/https URL, and KindText otherwise.
func ClassifyText(text string) Kind {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n") {
		return KindText
	}
	if _, ok := ParseCSSColor(trimmed); ok {
		return KindColor
	}
	if strings.ContainsAny(trimmed, " \t") {
		return KindText
	}
	u, err := url.ParseRequestURI(trimmed)
	if err != nil {
		return KindText
	}
	if (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		return KindLink
	}
	return KindText
}

// ClassifyFilePath maps a local file path extension to KindImage, KindVideo, KindAudio, or KindFile.
func ClassifyFilePath(path string) Kind {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(path))) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".svg", ".heic", ".heif", ".avif", ".tiff", ".tif", ".ico":
		return KindImage
	case ".mp4", ".mov", ".mkv", ".webm", ".avi", ".m4v":
		return KindVideo
	case ".mp3", ".wav", ".m4a", ".flac", ".aac", ".ogg", ".opus", ".wma":
		return KindAudio
	default:
		return KindFile
	}
}

// ComputeHash returns a deterministic SHA-256 hex digest scoped by Kind.
func ComputeHash(kind Kind, data []byte) string {
	h := sha256.New()
	h.Write([]byte(kind))
	h.Write([]byte{0})
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}
