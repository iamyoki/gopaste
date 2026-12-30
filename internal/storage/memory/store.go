// Package memory implements an in-memory, zero-disk clip.Store, clip.MediaStore,
// clip.MediaLookup, and clip.TombstoneStore for Incognito Mode.
package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"gopaste/internal/domain/clip"
)

const memURIPrefix = "mem://"

var errStoreClosed = errors.New("memory: store is closed")

var (
	_ clip.Store          = (*Store)(nil)
	_ clip.MediaStore     = (*Store)(nil)
	_ clip.MediaLookup    = (*Store)(nil)
	_ clip.TombstoneStore = (*Store)(nil)
)

// Store keeps Clip History, content-addressed media blobs, and deletion
// tombstones solely in memory guarded by a sync.RWMutex.
type Store struct {
	mu         sync.RWMutex
	closed     bool
	matcher    clip.Matcher
	clips      map[string]clip.Clip
	hashes     map[string]string
	media      map[string][]byte
	tombstones map[string]time.Time
}

// NewStore returns an empty in-memory Store.
func NewStore() *Store {
	return &Store{
		clips:      make(map[string]clip.Clip),
		hashes:     make(map[string]string),
		media:      make(map[string][]byte),
		tombstones: make(map[string]time.Time),
	}
}

// SetMatcher replaces the clip.Matcher used by List. Passing nil restores clip.DefaultMatcher.
func (s *Store) SetMatcher(m clip.Matcher) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.matcher = m
}

func cloneClip(c clip.Clip) clip.Clip {
	cp := c
	if len(c.OCRBlocks) > 0 {
		cp.OCRBlocks = append([]clip.OCRBlock(nil), c.OCRBlocks...)
	}
	if !c.CreatedAt.IsZero() {
		cp.CreatedAt = c.CreatedAt.UTC()
	}
	if !c.UpdatedAt.IsZero() {
		cp.UpdatedAt = c.UpdatedAt.UTC()
	}
	if !c.UploadedAt.IsZero() {
		cp.UploadedAt = c.UploadedAt.UTC()
	}
	return cp
}

func clipEstimatedBytes(c clip.Clip) int64 {
	raw, err := json.Marshal(c)
	if err != nil {
		return int64(len(c.Text) + len(c.URL) + len(c.FilePath) + len(c.FileName) + len(c.OCRText))
	}
	return int64(len(raw))
}

func validateMediaHash(hash string) error {
	if hash == "" {
		return errors.New("memory: media hash is empty")
	}
	for i := 0; i < len(hash); i++ {
		c := hash[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return fmt.Errorf("memory: invalid media hash %q", hash)
		}
	}
	return nil
}

func (s *Store) gcOrphanMediaLocked() {
	if len(s.media) == 0 {
		return
	}
	referenced := make(map[string]struct{}, len(s.clips))
	for _, c := range s.clips {
		if c.MediaPath != "" {
			referenced[c.MediaPath] = struct{}{}
		}
	}
	for key := range s.media {
		if _, keep := referenced[key]; !keep {
			delete(s.media, key)
		}
	}
}

func (s *Store) deleteIDLocked(id string, deletedAt time.Time) bool {
	c, ok := s.clips[id]
	if !ok {
		return false
	}
	if c.Hash != "" && s.hashes[c.Hash] == id {
		delete(s.hashes, c.Hash)
	}
	delete(s.clips, id)
	if c.Hash != "" && !deletedAt.IsZero() {
		ts := deletedAt.UTC()
		if prev, exists := s.tombstones[c.Hash]; !exists || !prev.After(ts) {
			s.tombstones[c.Hash] = ts
		}
	}
	return true
}

func (s *Store) Save(ctx context.Context, c clip.Clip) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errStoreClosed
	}
	cp := cloneClip(c)
	if prev, ok := s.clips[cp.ID]; ok {
		if prev.Hash != "" && prev.Hash != cp.Hash && s.hashes[prev.Hash] == cp.ID {
			delete(s.hashes, prev.Hash)
		}
	}
	s.clips[cp.ID] = cp
	if cp.Hash != "" {
		s.hashes[cp.Hash] = cp.ID
		if delAt, ok := s.tombstones[cp.Hash]; ok && !delAt.After(cp.UpdatedAt) {
			delete(s.tombstones, cp.Hash)
		}
	}
	return nil
}

func (s *Store) FindByHash(ctx context.Context, hash string) (clip.Clip, bool, error) {
	if err := ctx.Err(); err != nil {
		return clip.Clip{}, false, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return clip.Clip{}, false, errStoreClosed
	}
	id, ok := s.hashes[hash]
	if !ok {
		return clip.Clip{}, false, nil
	}
	c, ok := s.clips[id]
	if !ok {
		return clip.Clip{}, false, nil
	}
	return cloneClip(c), true, nil
}

func (s *Store) Get(ctx context.Context, id string) (clip.Clip, error) {
	if err := ctx.Err(); err != nil {
		return clip.Clip{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return clip.Clip{}, errStoreClosed
	}
	c, ok := s.clips[id]
	if !ok {
		return clip.Clip{}, clip.ErrNotFound
	}
	return cloneClip(c), nil
}

func (s *Store) List(ctx context.Context, filter clip.Filter) ([]clip.Clip, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return nil, errStoreClosed
	}
	out := make([]clip.Clip, 0, len(s.clips))
	for _, c := range s.clips {
		if filter.Kind != "" && c.Kind != filter.Kind {
			continue
		}
		out = append(out, cloneClip(c))
	}
	matcher := s.matcher
	s.mu.RUnlock()

	if matcher == nil {
		matcher = clip.DefaultMatcher
	}
	return matcher.FilterAndSort(out, filter.Query), nil
}

func (s *Store) Delete(ctx context.Context, id string) error {
	return s.DeleteAt(ctx, id, time.Now().UTC())
}

// DeleteAt removes a single Clip by ID and records its deletion tombstone at deletedAt.
func (s *Store) DeleteAt(ctx context.Context, id string, deletedAt time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errStoreClosed
	}
	if s.deleteIDLocked(id, deletedAt) {
		s.gcOrphanMediaLocked()
	}
	return nil
}

func (s *Store) ClearUnpinned(ctx context.Context) (int, error) {
	return s.ClearUnpinnedAt(ctx, time.Now().UTC())
}

// ClearUnpinnedAt removes all unpinned Clips and records deletion tombstones at deletedAt.
func (s *Store) ClearUnpinnedAt(ctx context.Context, deletedAt time.Time) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, errStoreClosed
	}
	var ids []string
	for id, c := range s.clips {
		if !c.Pinned {
			ids = append(ids, id)
		}
	}
	removed := 0
	for _, id := range ids {
		if s.deleteIDLocked(id, deletedAt) {
			removed++
		}
	}
	if removed > 0 {
		s.gcOrphanMediaLocked()
	}
	return removed, nil
}

// ClearAllAt removes every Clip (including Pinned Clips) and records deletion tombstones at deletedAt.
func (s *Store) ClearAllAt(ctx context.Context, deletedAt time.Time) (int, error) {
	return s.DeleteByRange(ctx, clip.DeleteRangeAll, deletedAt)
}

func (s *Store) DeleteByRange(ctx context.Context, r clip.DeleteRange, now time.Time) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if !clip.IsValidDeleteRange(r) {
		return 0, fmt.Errorf("memory: invalid delete range %d", r)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, errStoreClosed
	}
	var ids []string
	for id, c := range s.clips {
		if clip.MatchesDeleteRange(r, c.Pinned, c.UpdatedAt, now) {
			ids = append(ids, id)
		}
	}
	removed := 0
	ts := now.UTC()
	for _, id := range ids {
		if s.deleteIDLocked(id, ts) {
			removed++
		}
	}
	if removed > 0 {
		s.gcOrphanMediaLocked()
	}
	return removed, nil
}

func (s *Store) StorageUsage(ctx context.Context) (clip.StorageStats, error) {
	if err := ctx.Err(); err != nil {
		return clip.StorageStats{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return clip.StorageStats{}, errStoreClosed
	}
	var stats clip.StorageStats
	for _, c := range s.clips {
		stats.DBBytes += clipEstimatedBytes(c)
		if c.Pinned {
			stats.PinnedCount++
		} else {
			stats.UnpinnedCount++
		}
	}
	for _, blob := range s.media {
		stats.MediaBytes += int64(len(blob))
	}
	stats.TotalBytes = stats.DBBytes + stats.MediaBytes
	return stats, nil
}

func (s *Store) Prune(ctx context.Context, policy clip.RetentionPolicy, now time.Time) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if policy.MaxBytes <= 0 {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, errStoreClosed
	}

	type candidate struct {
		c         clip.Clip
		metaBytes int64
	}
	var unpinned []candidate
	var estimated int64
	mediaRefCount := make(map[string]int)
	mediaSize := make(map[string]int64)

	for _, c := range s.clips {
		mb := clipEstimatedBytes(c)
		estimated += mb
		if c.MediaPath != "" {
			if _, seen := mediaSize[c.MediaPath]; !seen {
				mediaSize[c.MediaPath] = int64(len(s.media[c.MediaPath]))
				estimated += mediaSize[c.MediaPath]
			}
			mediaRefCount[c.MediaPath]++
		}
		if !c.Pinned {
			unpinned = append(unpinned, candidate{c: c, metaBytes: mb})
		}
	}

	if estimated <= policy.MaxBytes || len(unpinned) == 0 {
		return 0, nil
	}

	// Evict oldest unpinned first (UpdatedAt ascending, tie-break ID descending).
	sort.Slice(unpinned, func(i, j int) bool {
		if !unpinned[i].c.UpdatedAt.Equal(unpinned[j].c.UpdatedAt) {
			return unpinned[i].c.UpdatedAt.Before(unpinned[j].c.UpdatedAt)
		}
		return unpinned[i].c.ID > unpinned[j].c.ID
	})

	removed := 0
	ts := now.UTC()
	for _, item := range unpinned {
		if estimated <= policy.MaxBytes {
			break
		}
		if s.deleteIDLocked(item.c.ID, ts) {
			removed++
			estimated -= item.metaBytes
			if item.c.MediaPath != "" {
				mediaRefCount[item.c.MediaPath]--
				if mediaRefCount[item.c.MediaPath] == 0 {
					estimated -= mediaSize[item.c.MediaPath]
				}
			}
		}
	}
	if removed > 0 {
		s.gcOrphanMediaLocked()
	}
	return removed, nil
}

// SaveMedia stores a defensive copy of data keyed by "mem://<hash><ext>".
func (s *Store) SaveMedia(hash string, data []byte) (string, error) {
	if err := validateMediaHash(hash); err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", errors.New("memory: media data is empty")
	}
	key := memURIPrefix + strings.ToLower(hash) + clip.SniffImageExtension(data)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", errStoreClosed
	}
	if _, exists := s.media[key]; exists {
		return key, nil
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	s.media[key] = cp
	return key, nil
}

// ReadMedia returns a defensive copy of the stored in-memory media bytes.
func (s *Store) ReadMedia(path string) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, errStoreClosed
	}
	data, ok := s.media[path]
	if !ok {
		return nil, fmt.Errorf("memory: media %q not found", path)
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	return cp, nil
}

// FindMedia locates an existing in-memory media key by hash.
func (s *Store) FindMedia(hash string) (string, bool) {
	if err := validateMediaHash(hash); err != nil {
		return "", false
	}
	lower := strings.ToLower(hash)
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return "", false
	}
	for _, ext := range []string{".png", ".jpg", ".gif", ".webp"} {
		key := memURIPrefix + lower + ext
		if _, ok := s.media[key]; ok {
			return key, true
		}
	}
	return "", false
}

// ListTombstones returns a copy of in-memory deletion tombstones.
func (s *Store) ListTombstones(ctx context.Context) (map[string]time.Time, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, errStoreClosed
	}
	out := make(map[string]time.Time, len(s.tombstones))
	for h, ts := range s.tombstones {
		out[h] = ts.UTC()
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
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errStoreClosed
	}
	for h, ts := range tombstones {
		if h == "" || ts.IsZero() {
			continue
		}
		next := ts.UTC()
		if prev, ok := s.tombstones[h]; ok && prev.After(next) {
			continue
		}
		s.tombstones[h] = next
	}
	return nil
}

// DeleteTombstone removes a single tombstone by hash.
func (s *Store) DeleteTombstone(ctx context.Context, hash string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if hash == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errStoreClosed
	}
	delete(s.tombstones, hash)
	return nil
}

// Close clears all internal maps to release memory immediately.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	clear(s.clips)
	clear(s.hashes)
	clear(s.media)
	clear(s.tombstones)
	s.clips = nil
	s.hashes = nil
	s.media = nil
	s.tombstones = nil
	return nil
}
