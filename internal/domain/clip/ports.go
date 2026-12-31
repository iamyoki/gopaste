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
	// ErrAccessibilityDenied indicates OS permission has not been granted for synthesizing Apply keystrokes.
	ErrAccessibilityDenied = errors.New("clip: accessibility permission denied")
	// ErrTargetElevated indicates the target window is running as administrator
	// while GoPaste is not, so OS privilege isolation blocks synthesized Apply keystrokes.
	ErrTargetElevated = errors.New("clip: target application is running as administrator")

	// ErrSyncNotAuthenticated indicates no remote sync credentials are stored.
	ErrSyncNotAuthenticated = errors.New("clip: sync not authenticated")
	// ErrSyncUnauthorized indicates the remote sync provider rejected stored credentials.
	ErrSyncUnauthorized = errors.New("clip: sync unauthorized")
	// ErrSyncMultiRepo indicates the GitHub Authorization grants access to more than one repository.
	ErrSyncMultiRepo = errors.New("clip: sync authorization must grant access to exactly one repository")
	// ErrSyncNoRepo indicates the GitHub Authorization grants access to no repository.
	ErrSyncNoRepo = errors.New("clip: sync authorization grants no repository access")
	// ErrSyncPassphraseRequired indicates encryption or decryption requires a non-empty passphrase.
	ErrSyncPassphraseRequired = errors.New("clip: sync encryption passphrase is required")
	// ErrSyncDecryptionFailed indicates the remote payload could not be decrypted with the provided passphrase.
	ErrSyncDecryptionFailed = errors.New("clip: sync decryption failed")
)

// DefaultMaxManualUploadBytes caps manual Video/Audio/File Clip uploads (10 MiB per ADR-0002).
const DefaultMaxManualUploadBytes int64 = 10 << 20

// RateLimitError indicates the remote sync provider throttled a request.
type RateLimitError struct {
	RetryAfter time.Duration
	StatusCode int
	Message    string
}

func (e *RateLimitError) Error() string {
	if e == nil {
		return "clip: sync rate limited"
	}
	if e.Message != "" {
		return "clip: sync rate limited (" + e.Message + ")"
	}
	return "clip: sync rate limited"
}

// SyncRepoInfo describes a remote repository used for Sync Snapshot storage.
type SyncRepoInfo struct {
	Name          string `json:"name"`
	FullName      string `json:"full_name"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"default_branch"`
}

type syncEncryptionOverrideKey struct{}

// SyncEncryptionOverride holds a per-call encryption mode and passphrase override.
type SyncEncryptionOverride struct {
	Enabled    bool
	Passphrase string
}

// WithSyncEncryption attaches a per-call encryption mode and candidate passphrase
// override to ctx so sync adapters can validate transitions or retry decryption
// without mutating stored credentials or adapter state before success.
func WithSyncEncryption(ctx context.Context, enabled bool, passphrase string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, syncEncryptionOverrideKey{}, SyncEncryptionOverride{
		Enabled:    enabled,
		Passphrase: passphrase,
	})
}

// SyncEncryptionFromContext returns the per-call encryption override attached to ctx, if any.
func SyncEncryptionFromContext(ctx context.Context) (SyncEncryptionOverride, bool) {
	if ctx == nil {
		return SyncEncryptionOverride{}, false
	}
	ov, ok := ctx.Value(syncEncryptionOverrideKey{}).(SyncEncryptionOverride)
	return ov, ok
}

// DeleteRange selects which Clips a graded deletion targets (matched by UpdatedAt).
type DeleteRange uint8

const (
	DeleteRangeLastHour DeleteRange = iota + 1
	DeleteRangeLastDay
	DeleteRangeLast7Days
	DeleteRangeOlderThan30Days
	DeleteRangeAll
)

// IsValidDeleteRange reports whether r is a known DeleteRange value.
func IsValidDeleteRange(r DeleteRange) bool {
	switch r {
	case DeleteRangeLastHour, DeleteRangeLastDay, DeleteRangeLast7Days, DeleteRangeOlderThan30Days, DeleteRangeAll:
		return true
	default:
		return false
	}
}

// MatchesDeleteRange reports whether a Clip with the given pinned flag and
// updatedAt timestamp falls inside DeleteRange r relative to now.
func MatchesDeleteRange(r DeleteRange, pinned bool, updatedAt, now time.Time) bool {
	switch r {
	case DeleteRangeLastHour:
		return !pinned && !updatedAt.Before(now.Add(-time.Hour))
	case DeleteRangeLastDay:
		return !pinned && !updatedAt.Before(now.Add(-24*time.Hour))
	case DeleteRangeLast7Days:
		return !pinned && !updatedAt.Before(now.Add(-7*24*time.Hour))
	case DeleteRangeOlderThan30Days:
		return !pinned && updatedAt.Before(now.Add(-30*24*time.Hour))
	case DeleteRangeAll:
		return true
	default:
		return false
	}
}

// StorageStats reports disk usage and clip counts for local Clip History storage.
type StorageStats struct {
	DBBytes       int64
	MediaBytes    int64
	TotalBytes    int64
	UnpinnedCount int
	PinnedCount   int
}

// Store persists Clip History locally.
type Store interface {
	Save(ctx context.Context, c Clip) error
	FindByHash(ctx context.Context, hash string) (Clip, bool, error)
	Get(ctx context.Context, id string) (Clip, error)
	List(ctx context.Context, filter Filter) ([]Clip, error)
	Delete(ctx context.Context, id string) error
	ClearUnpinned(ctx context.Context) (int, error)
	DeleteByRange(ctx context.Context, r DeleteRange, now time.Time) (int, error)
	StorageUsage(ctx context.Context) (StorageStats, error)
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

// FileAccess reads and inspects file paths referenced by Clips (such as
// file-backed Image Clips). Implementations live in outer adapters so the
// core domain package stays free of host filesystem imports.
type FileAccess interface {
	ReadFile(path string) ([]byte, error)
	StatFile(path string) (size int64, exists bool)
}

// Clipboard writes a Clip back to the System Clipboard.
type Clipboard interface {
	WriteText(ctx context.Context, text string) error
	WriteImage(ctx context.Context, data []byte) error
	WriteFiles(ctx context.Context, paths []string) error
}

// ClipboardSnapshot holds raw content read directly from the System Clipboard.
// When Busy is true, the clipboard could not be read due to transient
// contention and callers should retry without advancing their seen counter.
type ClipboardSnapshot struct {
	Files     []string
	ImageData []byte
	Text      string
	Busy      bool
	Sensitive bool
}

// ClipboardReader is an optional platform adapter for synchronous,
// contention-safe reads of the System Clipboard (handling multi-format images
// such as CF_HDROP + image/png + CF_DIBV5/CF_DIB and OpenClipboard retries).
type ClipboardReader interface {
	ReadSnapshot(ctx context.Context) (ClipboardSnapshot, error)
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

// FocusRestorer captures the previously foreground window before GoPaste takes
// focus and restores keyboard focus to it when Apply runs.
type FocusRestorer interface {
	Capture()
	Restore() bool
}

// CaretRect describes the screen bounding box of the active OS text input
// caret or selection in NSGo desktop logical points (primary display top-left
// origin, Y growing down).
type CaretRect struct {
	X      float64
	Y      float64
	Width  float64
	Height float64
}

// CaretLocator queries the screen bounds of the active text input caret in
// another application. Returns ok=false when no text input has focus,
// permission is missing, or the query times out.
type CaretLocator interface {
	CaretBounds(ctx context.Context) (CaretRect, bool)
}

// ReservedShortcutGrabber intercepts an OS-reserved shortcut (such as Win+V on
// Windows) that RegisterHotKey cannot claim, invoking onTrigger while grabbed.
type ReservedShortcutGrabber interface {
	Grab(shortcut string, onTrigger func()) bool
	Release()
}

// FocusTracker is optionally implemented by FocusRestorer adapters that can
// observe OS foreground-window transitions via system events without polling.
type FocusTracker interface {
	StartTracking()
	StopTracking()
}

// ElevationChecker is optionally implemented by FocusRestorer adapters that can
// detect whether the captured target window runs at a higher privilege level
// than GoPaste (blocking synthesized Apply keystrokes via Windows UIPI).
type ElevationChecker interface {
	IsTargetElevated() bool
}

// AppIcon extracts a PNG icon for a source application identifier (executable
// path or AUMID on Windows, bundle identifier on macOS).
type AppIcon interface {
	ExtractIcon(ctx context.Context, sourceID string) ([]byte, error)
}

// FileIcon extracts a PNG icon for a file extension (e.g. ".jpg", ".mp4")
// representing the OS default associated application or file type without
// requiring the file to exist on disk.
type FileIcon interface {
	ExtractFileIcon(ctx context.Context, ext string) ([]byte, error)
}

// Syncer synchronizes Clip History snapshots with a remote repository.
type Syncer interface {
	PushSnapshot(ctx context.Context, clips []Clip) error
	PullSnapshot(ctx context.Context) ([]Clip, error)
	UploadMedia(ctx context.Context, c Clip, maxBytes int64) error
}

// SyncClient exposes remote sync authentication, repository setup, encryption
// mode switching, and manual media upload behind one domain seam so the UI
// does not depend on concrete sync adapters (such as internal/sync/github).
type SyncClient interface {
	Syncer
	TokenKey() string
	PassphraseKey() string
	MaxManualUploadBytes() int64
	RepoFullName() string
	SetRepoFullName(fullName string)
	SetEncryptionEnabled(enabled bool)
	ResetSession()
	AuthenticatedUser(ctx context.Context) (string, error)
	ValidateAuthorization(ctx context.Context, token string) (SyncRepoInfo, error)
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
