package clip

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrNotFound indicates a requested Clip does not exist in storage.
	ErrNotFound = errors.New("clip: not found")
	// ErrFileTooLarge indicates a manual upload exceeds the configured byte cap.
	ErrFileTooLarge = errors.New("clip: file exceeds upload size limit")
	// ErrNotConfigured indicates an optional adapter (such as GitHub sync) has not been configured yet.
	ErrNotConfigured = errors.New("clip: adapter not configured")
)

// Store persists Clip History locally.
type Store interface {
	Save(ctx context.Context, c Clip) error
	FindByHash(ctx context.Context, hash string) (Clip, bool, error)
	Get(ctx context.Context, id string) (Clip, error)
	List(ctx context.Context, filter Filter) ([]Clip, error)
	Delete(ctx context.Context, id string) error
	ClearUnpinned(ctx context.Context) (int, error)
	Prune(ctx context.Context, policy RetentionPolicy, now time.Time) (int, error)
	Close() error
}

// MediaStore persists and reads content-addressed media blobs (such as Image Clips).
type MediaStore interface {
	SaveMedia(hash string, data []byte) (string, error)
	ReadMedia(path string) ([]byte, error)
}

// MediaLookup is an optional MediaStore extension that locates an existing
// content-addressed media blob on disk by Clip hash without re-writing it.
type MediaLookup interface {
	FindMedia(hash string) (string, bool)
}

// Clipboard writes a Clip back to the System Clipboard.
type Clipboard interface {
	WriteText(ctx context.Context, text string) error
	WriteImage(ctx context.Context, data []byte) error
	WriteFiles(ctx context.Context, paths []string) error
}

// OCR extracts offline text from image bytes.
type OCR interface {
	Recognize(ctx context.Context, imageData []byte) (string, error)
}

// StructuredOCR is an optional OCR extension that returns normalized
// bounding boxes alongside full OCR Text for Live Text overlays.
type StructuredOCR interface {
	OCR
	RecognizeStructured(ctx context.Context, imageData []byte) (OCRResult, error)
}

// Paster triggers a paste keystroke into the previously focused application.
type Paster interface {
	Paste(ctx context.Context) error
}

// Syncer synchronizes Clip History snapshots with a remote private repository.
type Syncer interface {
	PushSnapshot(ctx context.Context, clips []Clip) error
	PullSnapshot(ctx context.Context) ([]Clip, error)
	UploadMedia(ctx context.Context, c Clip, maxBytes int64) error
}

// SnapshotSyncer is an optional Syncer extension that transfers deletion
// tombstones alongside Sync Snapshot Clips so deletes/clears/prunes are not
// resurrected during cross-device merges.
type SnapshotSyncer interface {
	Syncer
	PushSnapshotWithTombstones(ctx context.Context, clips []Clip, deleted map[string]time.Time) error
	PullSnapshotWithTombstones(ctx context.Context) ([]Clip, map[string]time.Time, error)
}

// TombstoneStore is an optional Store extension that persists deletion
// tombstones keyed by Clip hash.
type TombstoneStore interface {
	ListTombstones(ctx context.Context) (map[string]time.Time, error)
	PutTombstones(ctx context.Context, tombstones map[string]time.Time) error
	DeleteTombstone(ctx context.Context, hash string) error
}

// Secrets stores sensitive credentials (such as GitHub tokens) in the OS keychain.
type Secrets interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
	Delete(ctx context.Context, key string) error
}
