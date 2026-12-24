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
	bucketClips  = []byte("clips")
	bucketHashes = []byte("hashes")
	bucketMeta   = []byte("meta")

	errStoreClosed = errors.New("bbolt: store is closed")
)

type clipRecord struct {
	ID        string    `json:"id"`
	Kind      clip.Kind `json:"kind"`
	Hash      string    `json:"hash"`
	Text      string    `json:"text,omitempty"`
	URL       string    `json:"url,omitempty"`
	FilePath  string    `json:"file_path,omitempty"`
	FileName  string    `json:"file_name,omitempty"`
	FileSize  int64     `json:"file_size,omitempty"`
	MediaPath string    `json:"media_path,omitempty"`
	Source    string    `json:"source,omitempty"`
	OCRText   string    `json:"ocr_text,omitempty"`
	Pinned    bool      `json:"pinned,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func toRecord(c clip.Clip) clipRecord {
	return clipRecord{
		ID:        c.ID,
		Kind:      c.Kind,
		Hash:      c.Hash,
		Text:      c.Text,
		URL:       c.URL,
		FilePath:  c.FilePath,
		FileName:  c.FileName,
		FileSize:  c.FileSize,
		MediaPath: c.MediaPath,
		Source:    c.Source,
		OCRText:   c.OCRText,
		Pinned:    c.Pinned,
		CreatedAt: c.CreatedAt.UTC(),
		UpdatedAt: c.UpdatedAt.UTC(),
	}
}

func (r clipRecord) toClip() clip.Clip {
	return clip.Clip{
		ID:        r.ID,
		Kind:      r.Kind,
		Hash:      r.Hash,
		Text:      r.Text,
		URL:       r.URL,
		FilePath:  r.FilePath,
		FileName:  r.FileName,
		FileSize:  r.FileSize,
		MediaPath: r.MediaPath,
		Source:    r.Source,
		OCRText:   r.OCRText,
		Pinned:    r.Pinned,
		CreatedAt: r.CreatedAt.UTC(),
		UpdatedAt: r.UpdatedAt.UTC(),
	}
}

// Store implements clip.Store backed by a bbolt database file in dataDir.
type Store struct {
	dataDir string
	mu      sync.Mutex
	db      *bolt.DB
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
	q := strings.ToLower(strings.TrimSpace(filter.Query))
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
			if q != "" && !matchesQuery(c, q) {
				return nil
			}
			out = append(out, c)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		return clipUpdatedDesc(out[i].UpdatedAt, out[i].ID, out[j].UpdatedAt, out[j].ID)
	})
	return out, nil
}

func (s *Store) Delete(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	db, err := s.database()
	if err != nil {
		return err
	}
	idKey := []byte(id)
	var removed bool
	var referenced map[string]struct{}
	err = db.Update(func(tx *bolt.Tx) error {
		clips := tx.Bucket(bucketClips)
		hashes := tx.Bucket(bucketHashes)
		raw := clips.Get(idKey)
		if raw == nil {
			return nil
		}
		var rec clipRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return fmt.Errorf("bbolt: unmarshal clip: %w", err)
		}
		if err := deleteKeyPair(clips, hashes, newKeyPair(idKey, rec.Hash)); err != nil {
			return err
		}
		removed = true
		referenced, err = collectReferencedMedia(clips)
		return err
	})
	if err != nil {
		return err
	}
	if removed {
		return s.gcOrphanMedia(referenced)
	}
	return nil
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
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	db, err := s.database()
	if err != nil {
		return 0, err
	}
	var removed int
	var referenced map[string]struct{}
	err = db.Update(func(tx *bolt.Tx) error {
		clips := tx.Bucket(bucketClips)
		hashes := tx.Bucket(bucketHashes)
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
		if err != nil {
			return err
		}
		for _, kp := range toDelete {
			if err := deleteKeyPair(clips, hashes, kp); err != nil {
				return err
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

func (s *Store) Prune(ctx context.Context, policy clip.RetentionPolicy, now time.Time) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	db, err := s.database()
	if err != nil {
		return 0, err
	}
	var removed int
	var referenced map[string]struct{}
	err = db.Update(func(tx *bolt.Tx) error {
		clips := tx.Bucket(bucketClips)
		hashes := tx.Bucket(bucketHashes)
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
			return err
		}
		if policy.MaxItems > 0 && len(unpinned) > policy.MaxItems {
			sort.Slice(unpinned, func(i, j int) bool {
				return clipUpdatedDesc(unpinned[i].UpdatedAt, unpinned[i].ID, unpinned[j].UpdatedAt, unpinned[j].ID)
			})
			for _, rec := range unpinned[policy.MaxItems:] {
				toDelete = append(toDelete, newKeyPair([]byte(rec.ID), rec.Hash))
			}
		}
		for _, kp := range toDelete {
			if err := deleteKeyPair(clips, hashes, kp); err != nil {
				return err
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

func kindSearchKeywords(k clip.Kind) string {
	switch k {
	case clip.KindText:
		return "text txt 文本 纯文本"
	case clip.KindLink:
		return "link url http https 链接 网址"
	case clip.KindImage:
		return "image img png jpg jpeg webp screenshot 图片 截图 图像"
	case clip.KindVideo:
		return "video mp4 mov webm 视频 录屏"
	case clip.KindAudio:
		return "audio mp3 wav m4a flac 音频 录音 音乐"
	case clip.KindFile:
		return "file pdf doc zip 文件 文档"
	default:
		return string(k)
	}
}

func matchesQuery(c clip.Clip, q string) bool {
	return strings.Contains(strings.ToLower(c.Text), q) ||
		strings.Contains(strings.ToLower(c.URL), q) ||
		strings.Contains(strings.ToLower(c.FileName), q) ||
		strings.Contains(strings.ToLower(c.Source), q) ||
		strings.Contains(strings.ToLower(c.OCRText), q) ||
		strings.Contains(kindSearchKeywords(c.Kind), q)
}
