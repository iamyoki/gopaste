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
	mu      sync.Mutex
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

func (s *Store) database() (*bolt.DB, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil, errStoreClosed
	}
	return s.db, nil
}

func (s *Store) Save(ctx context.Context, c clip.Clip) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	db, err := s.database()
	if err != nil {
		return err
	}
	data, err := json.Marshal(toRecord(c))
	if err != nil {
		return fmt.Errorf("bbolt: marshal clip: %w", err)
	}
	idKey := []byte(c.ID)
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	return db.Update(func(tx *bolt.Tx) error {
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
	db, err := s.database()
	if err != nil {
		return clip.Clip{}, false, err
	}
	var found clip.Clip
	var ok bool
	err = db.View(func(tx *bolt.Tx) error {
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
	db, err := s.database()
	if err != nil {
		return clip.Clip{}, err
	}
	var found clip.Clip
	err = db.View(func(tx *bolt.Tx) error {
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
	db, err := s.database()
	if err != nil {
		return nil, err
	}
	var out []clip.Clip
	err = db.View(func(tx *bolt.Tx) error {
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
	s.mu.Lock()
	matcher := s.matcher
	s.mu.Unlock()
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
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	db, err := s.database()
	if err != nil {
		return 0, err
	}
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()

	var removed int
	var referenced map[string]struct{}
	err = db.Update(func(tx *bolt.Tx) error {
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
			referenced, err = collectReferencedMedia(clips)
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
	}
	return removed, nil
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

func clipUpdatedDesc(atA time.Time, idA string, atB time.Time, idB string) bool {
	if !atA.Equal(atB) {
		return atA.After(atB)
	}
	return idA < idB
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
	return s.removeAndGC(ctx, deletedAt, func(clips *bolt.Bucket) ([]keyPair, error) {
		var toDelete []keyPair
		err := clips.ForEach(func(k, v []byte) error {
			var rec clipRecord
			if err := json.Unmarshal(v, &rec); err != nil {
				return fmt.Errorf("bbolt: unmarshal clip: %w", err)
			}
			toDelete = append(toDelete, newKeyPair(k, rec.Hash))
			return nil
		})
		return toDelete, err
	})
}

func (s *Store) Prune(ctx context.Context, policy clip.RetentionPolicy, now time.Time) (int, error) {
	return s.removeAndGC(ctx, now.UTC(), func(clips *bolt.Bucket) ([]keyPair, error) {
		var unpinned []clipRecord
		var toDelete []keyPair
		err := clips.ForEach(func(k, v []byte) error {
			var rec clipRecord
			if err := json.Unmarshal(v, &rec); err != nil {
				return fmt.Errorf("bbolt: unmarshal clip: %w", err)
			}
			if rec.Pinned {
				return nil
			}
			if policy.MaxAge > 0 && now.Sub(rec.UpdatedAt) > policy.MaxAge {
				toDelete = append(toDelete, newKeyPair(k, rec.Hash))
				return nil
			}
			unpinned = append(unpinned, rec)
			return nil
		})
		if err != nil {
			return nil, err
		}
		if policy.MaxItems > 0 && len(unpinned) > policy.MaxItems {
			sort.Slice(unpinned, func(i, j int) bool {
				return clipUpdatedDesc(unpinned[i].UpdatedAt, unpinned[i].ID, unpinned[j].UpdatedAt, unpinned[j].ID)
			})
			for _, rec := range unpinned[policy.MaxItems:] {
				toDelete = append(toDelete, newKeyPair([]byte(rec.ID), rec.Hash))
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
	db, err := s.database()
	if err != nil {
		return nil, err
	}
	out := make(map[string]time.Time)
	err = db.View(func(tx *bolt.Tx) error {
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
	db, err := s.database()
	if err != nil {
		return err
	}
	return db.Update(func(tx *bolt.Tx) error {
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
	db, err := s.database()
	if err != nil {
		return err
	}
	return db.Update(func(tx *bolt.Tx) error {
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
