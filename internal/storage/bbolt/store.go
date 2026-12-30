// Package bbolt implements clip.Store backed by go.etcd.io/bbolt plus
// content-addressed media files on disk (see ADR-0001).
//
// On-disk layout under dataDir:
//   - gopaste.db   (bbolt buckets: "clips" keyed by ID, "hashes" hash->ID index, "meta" for schema version)
//   - media/       (planned for content-addressed image blobs keyed by SHA-256 hash)
package bbolt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"

	"gopaste/internal/domain/clip"
)

const (
	dbFileName       = "gopaste.db"
	schemaVersionKey = "schema_version"
	schemaVersion    = "1"
)

var (
	bucketClips      = []byte("clips")
	bucketHashes     = []byte("hashes")
	bucketMeta       = []byte("meta")
	bucketTombstones = []byte("tombstones")

	errStoreClosed = errors.New("bbolt: store is closed")
)

var (
	_ clip.Store          = (*Store)(nil)
	_ clip.TombstoneStore = (*Store)(nil)
)

type clipRecord struct {
	ID         string          `json:"id"`
	Kind       clip.Kind       `json:"kind"`
	Hash       string          `json:"hash"`
	Text       string          `json:"text,omitempty"`
	URL        string          `json:"url,omitempty"`
	FilePath   string          `json:"file_path,omitempty"`
	FileName   string          `json:"file_name,omitempty"`
	FileSize   int64           `json:"file_size,omitempty"`
	MediaPath  string          `json:"media_path,omitempty"`
	Source     string          `json:"source,omitempty"`
	SourceID   string          `json:"source_id,omitempty"`
	OCRText    string          `json:"ocr_text,omitempty"`
	OCRBlocks  []clip.OCRBlock `json:"ocr_blocks,omitempty"`
	Pinned     bool            `json:"pinned,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at"`
	UploadedAt time.Time       `json:"uploaded_at,omitempty"`
}

func toRecord(c clip.Clip) clipRecord {
	var blocks []clip.OCRBlock
	if len(c.OCRBlocks) > 0 {
		blocks = append([]clip.OCRBlock(nil), c.OCRBlocks...)
	}
	var uploadedAt time.Time
	if !c.UploadedAt.IsZero() {
		uploadedAt = c.UploadedAt.UTC()
	}
	return clipRecord{
		ID:         c.ID,
		Kind:       c.Kind,
		Hash:       c.Hash,
		Text:       c.Text,
		URL:        c.URL,
		FilePath:   c.FilePath,
		FileName:   c.FileName,
		FileSize:   c.FileSize,
		MediaPath:  c.MediaPath,
		Source:     c.Source,
		SourceID:   c.SourceID,
		OCRText:    c.OCRText,
		OCRBlocks:  blocks,
		Pinned:     c.Pinned,
		CreatedAt:  c.CreatedAt.UTC(),
		UpdatedAt:  c.UpdatedAt.UTC(),
		UploadedAt: uploadedAt,
	}
}

func (r clipRecord) toClip() clip.Clip {
	var blocks []clip.OCRBlock
	if len(r.OCRBlocks) > 0 {
		blocks = append([]clip.OCRBlock(nil), r.OCRBlocks...)
	}
	var uploadedAt time.Time
	if !r.UploadedAt.IsZero() {
		uploadedAt = r.UploadedAt.UTC()
	}
	return clip.Clip{
		ID:         r.ID,
		Kind:       r.Kind,
		Hash:       r.Hash,
		Text:       r.Text,
		URL:        r.URL,
		FilePath:   r.FilePath,
		FileName:   r.FileName,
		FileSize:   r.FileSize,
		MediaPath:  r.MediaPath,
		Source:     r.Source,
		SourceID:   r.SourceID,
		OCRText:    r.OCRText,
		OCRBlocks:  blocks,
		Pinned:     r.Pinned,
		CreatedAt:  r.CreatedAt.UTC(),
		UpdatedAt:  r.UpdatedAt.UTC(),
		UploadedAt: uploadedAt,
	}
}

// Store implements clip.Store backed by a bbolt database file in dataDir.
type Store struct {
	dataDir string
	matcher clip.Matcher
	mu      sync.RWMutex
	mediaMu sync.Mutex
	db      *bolt.DB
}

// SetMatcher replaces the clip.Matcher used by List. Passing nil restores clip.DefaultMatcher.
func (s *Store) SetMatcher(m clip.Matcher) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.matcher = m
}

// Open initializes a bbolt-backed Store rooted at dataDir.
func Open(dataDir string) (*Store, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("bbolt: dataDir is empty")
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("bbolt: create dataDir: %w", err)
	}
	dbPath := filepath.Join(dataDir, dbFileName)
	db, err := bolt.Open(dbPath, 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("bbolt: open %s: %w", dbPath, err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		if _, err := tx.CreateBucketIfNotExists(bucketClips); err != nil {
			return err
		}
		if _, err := tx.CreateBucketIfNotExists(bucketHashes); err != nil {
			return err
		}
		if _, err := tx.CreateBucketIfNotExists(bucketTombstones); err != nil {
			return err
		}
		meta, err := tx.CreateBucketIfNotExists(bucketMeta)
		if err != nil {
			return err
		}
		if meta.Get([]byte(schemaVersionKey)) == nil {
			if err := meta.Put([]byte(schemaVersionKey), []byte(schemaVersion)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("bbolt: init schema: %w", err)
	}
	return &Store{
		dataDir: dataDir,
		db:      db,
	}, nil
}

// DataDir returns the directory backing this Store.
func (s *Store) DataDir() string { return s.dataDir }

func (s *Store) withView(fn func(tx *bolt.Tx) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	return s.db.View(fn)
}

func (s *Store) withUpdate(fn func(tx *bolt.Tx) error) error {
	// Hold RLock so concurrent writers cannot race with compaction/Close swapping s.db.
	// bbolt serializes concurrent Update transactions internally.
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	return s.db.Update(fn)
}

func (s *Store) Save(ctx context.Context, c clip.Clip) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(toRecord(c))
	if err != nil {
		return fmt.Errorf("bbolt: marshal clip: %w", err)
	}
	idKey := []byte(c.ID)
	// Always acquire s.mu before s.mediaMu to prevent deadlock with compaction.
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return errStoreClosed
	}
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	return s.db.Update(func(tx *bolt.Tx) error {
		clips := tx.Bucket(bucketClips)
		hashes := tx.Bucket(bucketHashes)
		if prevRaw := clips.Get(idKey); prevRaw != nil {
			var prev clipRecord
			if err := json.Unmarshal(prevRaw, &prev); err != nil {
				return fmt.Errorf("bbolt: unmarshal previous clip: %w", err)
			}
			if prev.Hash != "" && prev.Hash != c.Hash {
				if err := hashes.Delete([]byte(prev.Hash)); err != nil {
					return err
				}
			}
		}
		if err := clips.Put(idKey, data); err != nil {
			return err
		}
		if c.Hash != "" {
			if err := hashes.Put([]byte(c.Hash), idKey); err != nil {
				return err
			}
			// If a Clip is saved with UpdatedAt newer than an existing tombstone, clear it.
			if tb := tx.Bucket(bucketTombstones); tb != nil {
				if rawTS := tb.Get([]byte(c.Hash)); rawTS != nil {
					if delAt, err := time.Parse(time.RFC3339Nano, string(rawTS)); err == nil && !delAt.After(c.UpdatedAt.UTC()) {
						if err := tb.Delete([]byte(c.Hash)); err != nil {
							return err
						}
					}
				}
			}
		}
		return nil
	})
}

func (s *Store) FindByHash(ctx context.Context, hash string) (clip.Clip, bool, error) {
	if err := ctx.Err(); err != nil {
		return clip.Clip{}, false, err
	}
	var found clip.Clip
	var ok bool
	err := s.withView(func(tx *bolt.Tx) error {
		hashes := tx.Bucket(bucketHashes)
		clips := tx.Bucket(bucketClips)
		id := hashes.Get([]byte(hash))
		if id == nil {
			return nil
		}
		raw := clips.Get(id)
		if raw == nil {
			return nil
		}
		var rec clipRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return fmt.Errorf("bbolt: unmarshal clip: %w", err)
		}
		found = rec.toClip()
		ok = true
		return nil
	})
	if err != nil {
		return clip.Clip{}, false, err
	}
	return found, ok, nil
}

func (s *Store) Get(ctx context.Context, id string) (clip.Clip, error) {
	if err := ctx.Err(); err != nil {
		return clip.Clip{}, err
	}
	var found clip.Clip
	err := s.withView(func(tx *bolt.Tx) error {
		raw := tx.Bucket(bucketClips).Get([]byte(id))
		if raw == nil {
			return clip.ErrNotFound
		}
		var rec clipRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return fmt.Errorf("bbolt: unmarshal clip: %w", err)
		}
		found = rec.toClip()
		return nil
	})
	if err != nil {
		return clip.Clip{}, err
	}
	return found, nil
}

func (s *Store) List(ctx context.Context, filter clip.Filter) ([]clip.Clip, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []clip.Clip
	err := s.withView(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketClips).ForEach(func(_, v []byte) error {
			var rec clipRecord
			if err := json.Unmarshal(v, &rec); err != nil {
				return fmt.Errorf("bbolt: unmarshal clip: %w", err)
			}
			c := rec.toClip()
			if filter.Kind != "" && c.Kind != filter.Kind {
				return nil
			}
			out = append(out, c)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	matcher := s.matcher
	s.mu.RUnlock()
	if matcher == nil {
		matcher = clip.DefaultMatcher
	}
	return matcher.FilterAndSort(out, filter.Query), nil
}

func (s *Store) removeAndGC(
	ctx context.Context,
	deletedAt time.Time,
	collect func(clips *bolt.Bucket) ([]keyPair, error),
) (int, error) {
	return s.removeAndGCWithPolicy(ctx, deletedAt, clip.RetentionPolicy{}, collect)
}

func (s *Store) removeAndGCWithPolicy(
	ctx context.Context,
	deletedAt time.Time,
	policy clip.RetentionPolicy,
	collect func(clips *bolt.Bucket) ([]keyPair, error),
) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	// Always acquire s.mu before s.mediaMu to prevent deadlock with compaction.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return 0, errStoreClosed
	}
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()

	var removed int
	var liveDataBytes int64
	var referenced map[string]struct{}
	err := s.db.Update(func(tx *bolt.Tx) error {
		clips := tx.Bucket(bucketClips)
		hashes := tx.Bucket(bucketHashes)
		tb, err := tx.CreateBucketIfNotExists(bucketTombstones)
		if err != nil {
			return err
		}
		toDelete, err := collect(clips)
		if err != nil {
			return err
		}
		tsBytes := []byte(deletedAt.UTC().Format(time.RFC3339Nano))
		for _, kp := range toDelete {
			if err := deleteKeyPair(clips, hashes, kp); err != nil {
				return err
			}
			if len(kp.hash) > 0 {
				if err := tb.Put(kp.hash, tsBytes); err != nil {
					return err
				}
			}
		}
		removed = len(toDelete)
		if removed > 0 {
			referenced, liveDataBytes, err = collectReferencedMediaAndBytes(clips)
			if err != nil {
				return err
			}
		} else if policy.MaxBytes > 0 && s.dbFileSizeLocked()+s.mediaBytesLocked() > policy.MaxBytes {
			_, liveDataBytes, err = collectReferencedMediaAndBytes(clips)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if removed > 0 {
		if err := s.gcOrphanMedia(referenced); err != nil {
			return removed, err
		}
		if err := s.compactIfNeededLocked(policy, liveDataBytes); err != nil {
			return removed, err
		}
	} else if policy.MaxBytes > 0 && s.dbFileSizeLocked() > liveDataBytes && s.dbFileSizeLocked()+s.mediaBytesLocked() > policy.MaxBytes {
		if err := s.compactIfNeededLocked(policy, liveDataBytes); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func (s *Store) mediaBytesLocked() int64 {
	dir := s.mediaDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	return total
}

func (s *Store) dbFileSizeLocked() int64 {
	info, err := os.Stat(filepath.Join(s.dataDir, dbFileName))
	if err != nil {
		return 0
	}
	return info.Size()
}

// compactIfNeededLocked compacts gopaste.db when deletions left substantial
// reclaimable slack (Windows-safe swap under s.mu + s.mediaMu).
func (s *Store) compactIfNeededLocked(policy clip.RetentionPolicy, liveDataBytes int64) error {
	if s.db == nil {
		return nil
	}
	dbFileSize := s.dbFileSizeLocked()
	if dbFileSize <= 0 {
		return nil
	}
	reclaimable := dbFileSize - liveDataBytes
	shouldCompact := dbFileSize > 2*liveDataBytes && reclaimable >= 1<<20
	if !shouldCompact && policy.MaxBytes > 0 {
		mediaBytes := s.mediaBytesLocked()
		if dbFileSize+mediaBytes > policy.MaxBytes && reclaimable >= 64<<10 {
			shouldCompact = true
		}
	}
	if !shouldCompact {
		return nil
	}

	dbPath := filepath.Join(s.dataDir, dbFileName)
	compactPath := dbPath + ".compact"
	bakPath := dbPath + ".bak"
	_ = os.Remove(compactPath)

	dst, err := bolt.Open(compactPath, 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return fmt.Errorf("bbolt: open compact db: %w", err)
	}
	if err := bolt.Compact(dst, s.db, 0); err != nil {
		_ = dst.Close()
		_ = os.Remove(compactPath)
		return fmt.Errorf("bbolt: compact db: %w", err)
	}
	if err := dst.Close(); err != nil {
		_ = os.Remove(compactPath)
		return fmt.Errorf("bbolt: close compact db: %w", err)
	}

	if info, err := os.Stat(compactPath); err == nil && info.Size() >= dbFileSize {
		_ = os.Remove(compactPath)
		return nil
	}

	if err := s.db.Close(); err != nil {
		_ = os.Remove(compactPath)
		return fmt.Errorf("bbolt: close db before compact swap: %w", err)
	}
	s.db = nil

	_ = os.Remove(bakPath)
	if err := os.Rename(dbPath, bakPath); err != nil {
		_ = os.Remove(compactPath)
		if reopened, reopenErr := bolt.Open(dbPath, 0o600, &bolt.Options{Timeout: 2 * time.Second}); reopenErr == nil {
			s.db = reopened
		}
		return fmt.Errorf("bbolt: backup db for compact swap: %w", err)
	}
	if err := os.Rename(compactPath, dbPath); err != nil {
		_ = os.Rename(bakPath, dbPath)
		_ = os.Remove(compactPath)
		if reopened, reopenErr := bolt.Open(dbPath, 0o600, &bolt.Options{Timeout: 2 * time.Second}); reopenErr == nil {
			s.db = reopened
		}
		return fmt.Errorf("bbolt: replace db with compacted file: %w", err)
	}

	reopened, err := bolt.Open(dbPath, 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		_ = os.Rename(bakPath, dbPath)
		if fallback, fbErr := bolt.Open(dbPath, 0o600, &bolt.Options{Timeout: 2 * time.Second}); fbErr == nil {
			s.db = fallback
		}
		return fmt.Errorf("bbolt: reopen compacted db: %w", err)
	}
	s.db = reopened
	_ = os.Remove(bakPath)
	return nil
}

// StorageUsage reports the on-disk size of gopaste.db and media/ plus clip counts.
func (s *Store) StorageUsage(ctx context.Context) (clip.StorageStats, error) {
	if err := ctx.Err(); err != nil {
		return clip.StorageStats{}, err
	}
	// Always acquire s.mu before s.mediaMu to prevent deadlock with compaction.
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db == nil {
		return clip.StorageStats{}, errStoreClosed
	}
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()

	var stats clip.StorageStats
	err := s.db.View(func(tx *bolt.Tx) error {
		clips := tx.Bucket(bucketClips)
		if clips == nil {
			return nil
		}
		return clips.ForEach(func(_, v []byte) error {
			var rec clipRecord
			if err := json.Unmarshal(v, &rec); err != nil {
				return fmt.Errorf("bbolt: unmarshal clip: %w", err)
			}
			if rec.Pinned {
				stats.PinnedCount++
			} else {
				stats.UnpinnedCount++
			}
			return nil
		})
	})
	if err != nil {
		return clip.StorageStats{}, err
	}
	stats.DBBytes = s.dbFileSizeLocked()
	stats.MediaBytes = s.mediaBytesLocked()
	stats.TotalBytes = stats.DBBytes + stats.MediaBytes
	return stats, nil
}

// DeleteByRange removes Clips matching r relative to now, records tombstones
// at now.UTC(), GCs orphan media, and compacts gopaste.db when needed.
func (s *Store) DeleteByRange(ctx context.Context, r clip.DeleteRange, now time.Time) (int, error) {
	if !clip.IsValidDeleteRange(r) {
		return 0, fmt.Errorf("bbolt: invalid delete range %d", r)
	}
	return s.removeAndGCWithPolicy(ctx, now.UTC(), clip.RetentionPolicy{}, func(clips *bolt.Bucket) ([]keyPair, error) {
		var toDelete []keyPair
		err := clips.ForEach(func(k, v []byte) error {
			var rec clipRecord
			if err := json.Unmarshal(v, &rec); err != nil {
				return fmt.Errorf("bbolt: unmarshal clip: %w", err)
			}
			if clip.MatchesDeleteRange(r, rec.Pinned, rec.UpdatedAt, now) {
				toDelete = append(toDelete, newKeyPair(k, rec.Hash))
			}
			return nil
		})
		return toDelete, err
	})
}

func (s *Store) Delete(ctx context.Context, id string) error {
	return s.DeleteAt(ctx, id, time.Now().UTC())
}

// DeleteAt removes a single Clip by ID and records its deletion tombstone at deletedAt.
func (s *Store) DeleteAt(ctx context.Context, id string, deletedAt time.Time) error {
	idKey := []byte(id)
	_, err := s.removeAndGC(ctx, deletedAt, func(clips *bolt.Bucket) ([]keyPair, error) {
		raw := clips.Get(idKey)
		if raw == nil {
			return nil, nil
		}
		var rec clipRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return nil, fmt.Errorf("bbolt: unmarshal clip: %w", err)
		}
		return []keyPair{newKeyPair(idKey, rec.Hash)}, nil
	})
	return err
}

type keyPair struct {
	id   []byte
	hash []byte
}

func newKeyPair(id []byte, hash string) keyPair {
	kp := keyPair{id: append([]byte(nil), id...)}
	if hash != "" {
		kp.hash = []byte(hash)
	}
	return kp
}

func deleteKeyPair(clips, hashes *bolt.Bucket, kp keyPair) error {
	if len(kp.hash) > 0 && string(hashes.Get(kp.hash)) == string(kp.id) {
		if err := hashes.Delete(kp.hash); err != nil {
			return err
		}
	}
	return clips.Delete(kp.id)
}

func (s *Store) ClearUnpinned(ctx context.Context) (int, error) {
	return s.ClearUnpinnedAt(ctx, time.Now().UTC())
}

// ClearUnpinnedAt removes all unpinned Clips and records deletion tombstones at deletedAt.
func (s *Store) ClearUnpinnedAt(ctx context.Context, deletedAt time.Time) (int, error) {
	return s.removeAndGC(ctx, deletedAt, func(clips *bolt.Bucket) ([]keyPair, error) {
		var toDelete []keyPair
		err := clips.ForEach(func(k, v []byte) error {
			var rec clipRecord
			if err := json.Unmarshal(v, &rec); err != nil {
				return fmt.Errorf("bbolt: unmarshal clip: %w", err)
			}
			if rec.Pinned {
				return nil
			}
			toDelete = append(toDelete, newKeyPair(k, rec.Hash))
			return nil
		})
		return toDelete, err
	})
}

// ClearAll removes every Clip (including Pinned Clips).
func (s *Store) ClearAll(ctx context.Context) (int, error) {
	return s.ClearAllAt(ctx, time.Now().UTC())
}

// ClearAllAt removes every Clip (including Pinned Clips) and records deletion tombstones at deletedAt.
func (s *Store) ClearAllAt(ctx context.Context, deletedAt time.Time) (int, error) {
	return s.DeleteByRange(ctx, clip.DeleteRangeAll, deletedAt)
}

func (s *Store) Prune(ctx context.Context, policy clip.RetentionPolicy, now time.Time) (int, error) {
	if policy.MaxBytes <= 0 {
		return 0, nil
	}
	return s.removeAndGCWithPolicy(ctx, now.UTC(), policy, func(clips *bolt.Bucket) ([]keyPair, error) {
		type candidate struct {
			rec       clipRecord
			jsonLen   int64
			mediaNorm string
		}
		var unpinned []candidate
		var estimated int64
		mediaRefCount := make(map[string]int)
		mediaSize := make(map[string]int64)

		err := clips.ForEach(func(_, v []byte) error {
			var rec clipRecord
			if err := json.Unmarshal(v, &rec); err != nil {
				return fmt.Errorf("bbolt: unmarshal clip: %w", err)
			}
			jlen := int64(len(v))
			estimated += jlen
			var norm string
			if rec.MediaPath != "" {
				norm = normMediaPath(rec.MediaPath)
				if _, seen := mediaSize[norm]; !seen {
					if info, statErr := os.Stat(rec.MediaPath); statErr == nil && info.Mode().IsRegular() {
						mediaSize[norm] = info.Size()
					} else {
						mediaSize[norm] = 0
					}
					estimated += mediaSize[norm]
				}
				mediaRefCount[norm]++
			}
			if !rec.Pinned {
				unpinned = append(unpinned, candidate{
					rec:       rec,
					jsonLen:   jlen,
					mediaNorm: norm,
				})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if estimated <= policy.MaxBytes || len(unpinned) == 0 {
			return nil, nil
		}

		// Evict oldest unpinned first (UpdatedAt ascending, tie-break ID descending).
		sort.Slice(unpinned, func(i, j int) bool {
			if !unpinned[i].rec.UpdatedAt.Equal(unpinned[j].rec.UpdatedAt) {
				return unpinned[i].rec.UpdatedAt.Before(unpinned[j].rec.UpdatedAt)
			}
			return unpinned[i].rec.ID > unpinned[j].rec.ID
		})

		var toDelete []keyPair
		for _, item := range unpinned {
			if estimated <= policy.MaxBytes {
				break
			}
			toDelete = append(toDelete, newKeyPair([]byte(item.rec.ID), item.rec.Hash))
			estimated -= item.jsonLen
			if item.mediaNorm != "" {
				mediaRefCount[item.mediaNorm]--
				if mediaRefCount[item.mediaNorm] == 0 {
					estimated -= mediaSize[item.mediaNorm]
				}
			}
		}
		return toDelete, nil
	})
}

// ListTombstones returns persisted deletion tombstones keyed by Clip hash.
func (s *Store) ListTombstones(ctx context.Context) (map[string]time.Time, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make(map[string]time.Time)
	err := s.withView(func(tx *bolt.Tx) error {
		tb := tx.Bucket(bucketTombstones)
		if tb == nil {
			return nil
		}
		return tb.ForEach(func(k, v []byte) error {
			ts, err := time.Parse(time.RFC3339Nano, string(v))
			if err != nil {
				return nil
			}
			out[string(k)] = ts.UTC()
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PutTombstones upserts deletion tombstones, keeping the newest timestamp per hash.
func (s *Store) PutTombstones(ctx context.Context, tombstones map[string]time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(tombstones) == 0 {
		return nil
	}
	return s.withUpdate(func(tx *bolt.Tx) error {
		tb, err := tx.CreateBucketIfNotExists(bucketTombstones)
		if err != nil {
			return err
		}
		for hash, ts := range tombstones {
			if hash == "" || ts.IsZero() {
				continue
			}
			next := ts.UTC()
			key := []byte(hash)
			if raw := tb.Get(key); raw != nil {
				if prev, err := time.Parse(time.RFC3339Nano, string(raw)); err == nil && prev.After(next) {
					continue
				}
			}
			if err := tb.Put(key, []byte(next.Format(time.RFC3339Nano))); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteTombstone removes a deletion tombstone for hash.
func (s *Store) DeleteTombstone(ctx context.Context, hash string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if hash == "" {
		return nil
	}
	return s.withUpdate(func(tx *bolt.Tx) error {
		tb := tx.Bucket(bucketTombstones)
		if tb == nil {
			return nil
		}
		return tb.Delete([]byte(hash))
	})
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}
