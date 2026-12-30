package clip

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ServiceOptions configures a Service via dependency inversion.
type ServiceOptions struct {
	Store     Store
	Media     MediaStore
	Files     FileAccess
	Clipboard Clipboard
	Paster    Paster
	OCR       OCR
	Syncer    Syncer
	Policy    RetentionPolicy
	PolicySet bool
	Now       func() time.Time
}

// Service implements GoPaste's core clipboard use cases.
type Service struct {
	store     Store
	media     MediaStore
	files     FileAccess
	clipboard Clipboard
	paster    Paster
	ocr       OCR
	syncer    Syncer
	mu        sync.RWMutex
	policy    RetentionPolicy
	now       func() time.Time
}

// NewService constructs a Service with sensible defaults for Policy and Now.
func NewService(opts ServiceOptions) *Service {
	policy := opts.Policy
	if !opts.PolicySet && policy.MaxBytes <= 0 {
		policy.MaxBytes = DefaultRetentionPolicy().MaxBytes
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	media := opts.Media
	if media == nil {
		if ms, ok := opts.Store.(MediaStore); ok {
			media = ms
		}
	}
	return &Service{
		store:     opts.Store,
		media:     media,
		files:     opts.Files,
		clipboard: opts.Clipboard,
		paster:    opts.Paster,
		ocr:       opts.OCR,
		syncer:    opts.Syncer,
		policy:    policy,
		now:       nowFn,
	}
}

// Capture records non-sensitive clipboard content, deduplicates by promoting
// existing Clips (preserving Pinned and OCRText), and applies rolling retention.
// It returns stored=false when the input is sensitive or empty.
func (s *Service) Capture(ctx context.Context, in CaptureInput) (Clip, bool, error) {
	if s.store == nil {
		return Clip{}, false, errors.New("clip: store is nil")
	}
	if in.Sensitive {
		return Clip{}, false, nil
	}

	kind := in.Kind
	var hashData []byte
	var text, rawURL, filePath, fileName string
	fileSize := in.FileSize

	switch kind {
	case "", KindText, KindLink, KindColor:
		if strings.TrimSpace(in.Text) == "" {
			return Clip{}, false, nil
		}
		text = in.Text
		kind = ClassifyText(text)
		switch kind {
		case KindColor:
			trimmed := strings.TrimSpace(text)
			cv, _ := ParseCSSColor(trimmed)
			text = trimmed
			key := cv.NormalizedKey()
			hashData = key[:]
		case KindLink:
			rawURL = strings.TrimSpace(text)
			text = rawURL
			hashData = []byte(text)
		default:
			hashData = []byte(text)
		}
	case KindImage:
		if len(in.ImageData) > 0 {
			hashData = in.ImageData
		} else {
			filePath = strings.TrimSpace(in.FilePath)
			if filePath == "" {
				return Clip{}, false, nil
			}
			fileName = in.FileName
			if fileName == "" {
				fileName = filepath.Base(filePath)
			}
			hashData = []byte(filePath)
		}
	case KindVideo, KindAudio, KindFile:
		filePath = strings.TrimSpace(in.FilePath)
		if filePath == "" {
			return Clip{}, false, nil
		}
		fileName = in.FileName
		if fileName == "" {
			fileName = filepath.Base(filePath)
		}
		hashData = []byte(filePath)
	default:
		return Clip{}, false, fmt.Errorf("clip: unsupported kind %q", kind)
	}

	hash := ComputeHash(kind, hashData)
	now := s.now()

	if existing, ok, err := s.store.FindByHash(ctx, hash); err != nil {
		return Clip{}, false, err
	} else if ok {
		if kind == KindImage && existing.MediaPath == "" && s.media != nil {
			if len(in.ImageData) > 0 {
				mediaPath, err := s.media.SaveMedia(hash, in.ImageData)
				if err != nil {
					return Clip{}, false, err
				}
				existing.MediaPath = mediaPath
			} else if filePath != "" {
				if mp := s.cacheFileBackedImage(hash, filePath); mp != "" {
					existing.MediaPath = mp
				}
			}
		}
		if kind == KindColor {
			existing.Text = text
			if in.Source != "" {
				existing.Source = in.Source
			}
			if in.SourceID != "" {
				existing.SourceID = in.SourceID
			}
		} else if existing.SourceID == "" && in.SourceID != "" {
			existing.SourceID = in.SourceID
			if existing.Source == "" && in.Source != "" {
				existing.Source = in.Source
			}
		}
		if fileName != "" && existing.FileName == "" {
			existing.FileName = fileName
		}
		if fileSize > 0 && existing.FileSize <= 0 {
			existing.FileSize = fileSize
		}
		existing.UpdatedAt = now
		if err := s.store.Save(ctx, existing); err != nil {
			return Clip{}, false, err
		}
		if ts, ok := s.store.(TombstoneStore); ok {
			_ = ts.DeleteTombstone(ctx, hash)
		}
		return existing, true, nil
	}

	var mediaPath string
	if kind == KindImage && s.media != nil {
		if len(in.ImageData) > 0 {
			var err error
			mediaPath, err = s.media.SaveMedia(hash, in.ImageData)
			if err != nil {
				return Clip{}, false, err
			}
		} else if filePath != "" {
			mediaPath = s.cacheFileBackedImage(hash, filePath)
		}
	}

	id, err := newID()
	if err != nil {
		return Clip{}, false, err
	}
	c := Clip{
		ID:        id,
		Kind:      kind,
		Hash:      hash,
		Text:      text,
		URL:       rawURL,
		FilePath:  filePath,
		FileName:  fileName,
		FileSize:  fileSize,
		MediaPath: mediaPath,
		Source:    in.Source,
		SourceID:  in.SourceID,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.store.Save(ctx, c); err != nil {
		return Clip{}, false, err
	}
	if ts, ok := s.store.(TombstoneStore); ok {
		_ = ts.DeleteTombstone(ctx, hash)
	}
	if _, err := s.store.Prune(ctx, s.currentPolicy(), now); err != nil {
		return c, true, err
	}
	return c, true, nil
}

func (s *Service) cacheFileBackedImage(hash, filePath string) string {
	if s.files == nil || s.media == nil || filePath == "" {
		return ""
	}
	size, exists := s.files.StatFile(filePath)
	if !exists || size <= 0 || size > DefaultMaxManualUploadBytes {
		return ""
	}
	data, err := s.files.ReadFile(filePath)
	if err != nil || len(data) == 0 || int64(len(data)) > DefaultMaxManualUploadBytes {
		return ""
	}
	mediaPath, err := s.media.SaveMedia(hash, data)
	if err != nil {
		return ""
	}
	return mediaPath
}

func (s *Service) currentPolicy() RetentionPolicy {
	s.mu.RLock()
	p := s.policy
	s.mu.RUnlock()
	return p
}

// UpdatePolicy replaces the active rolling retention policy and immediately
// prunes excess non-pinned Clips. Zero MaxBytes means unlimited.
func (s *Service) UpdatePolicy(ctx context.Context, policy RetentionPolicy) (int, error) {
	if s.store == nil {
		return 0, errors.New("clip: store is nil")
	}
	if policy.MaxBytes < 0 {
		return 0, ErrInvalidRetention
	}
	s.mu.Lock()
	s.policy = policy
	s.mu.Unlock()
	return s.store.Prune(ctx, policy, s.now())
}

// DeleteByRange removes Clips matching r relative to s.now(), recording
// deletion tombstones when supported by the Store. Pinned Clips are preserved
// for all time-range options and removed only on DeleteRangeAll.
func (s *Service) DeleteByRange(ctx context.Context, r DeleteRange) (int, error) {
	if s.store == nil {
		return 0, errors.New("clip: store is nil")
	}
	if !IsValidDeleteRange(r) {
		return 0, fmt.Errorf("clip: invalid delete range %d", r)
	}
	return s.store.DeleteByRange(ctx, r, s.now().UTC())
}

// CountByRange returns the number of Clips matching r relative to s.now(),
// using the exact same predicate as DeleteByRange.
func (s *Service) CountByRange(ctx context.Context, r DeleteRange) (int, error) {
	if s.store == nil {
		return 0, errors.New("clip: store is nil")
	}
	if !IsValidDeleteRange(r) {
		return 0, fmt.Errorf("clip: invalid delete range %d", r)
	}
	items, err := s.store.List(ctx, Filter{})
	if err != nil {
		return 0, err
	}
	now := s.now().UTC()
	count := 0
	for _, c := range items {
		if MatchesDeleteRange(r, c.Pinned, c.UpdatedAt, now) {
			count++
		}
	}
	return count, nil
}

// StorageUsage returns local storage size and clip counts from the Store.
func (s *Service) StorageUsage(ctx context.Context) (StorageStats, error) {
	if s.store == nil {
		return StorageStats{}, errors.New("clip: store is nil")
	}
	return s.store.StorageUsage(ctx)
}

// List returns Clips matching filter.
func (s *Service) List(ctx context.Context, filter Filter) ([]Clip, error) {
	if s.store == nil {
		return nil, errors.New("clip: store is nil")
	}
	return s.store.List(ctx, filter)
}

// TogglePin flips a Clip's Pinned state.
func (s *Service) TogglePin(ctx context.Context, id string) (Clip, error) {
	c, err := s.store.Get(ctx, id)
	if err != nil {
		return Clip{}, err
	}
	c.Pinned = !c.Pinned
	if err := s.store.Save(ctx, c); err != nil {
		return Clip{}, err
	}
	return c, nil
}

type timedDeleter interface {
	DeleteAt(ctx context.Context, id string, deletedAt time.Time) error
}

type timedClearer interface {
	ClearUnpinnedAt(ctx context.Context, deletedAt time.Time) (int, error)
}

type timedClearAller interface {
	ClearAllAt(ctx context.Context, deletedAt time.Time) (int, error)
}

// Delete removes a single Clip by ID and records a deletion tombstone when
// supported by the underlying Store.
func (s *Service) Delete(ctx context.Context, id string) error {
	now := s.now().UTC()
	if td, ok := s.store.(timedDeleter); ok {
		return td.DeleteAt(ctx, id, now)
	}
	var hash string
	if _, ok := s.store.(TombstoneStore); ok {
		if c, err := s.store.Get(ctx, id); err == nil {
			hash = c.Hash
		}
	}
	if err := s.store.Delete(ctx, id); err != nil {
		return err
	}
	if hash != "" {
		if ts, ok := s.store.(TombstoneStore); ok {
			return ts.PutTombstones(ctx, map[string]time.Time{hash: now})
		}
	}
	return nil
}

// Clear deletes all non-pinned Clips while keeping Pinned Clips intact.
func (s *Service) Clear(ctx context.Context) (int, error) {
	now := s.now().UTC()
	if tc, ok := s.store.(timedClearer); ok {
		return tc.ClearUnpinnedAt(ctx, now)
	}
	var hashes []string
	if _, ok := s.store.(TombstoneStore); ok {
		if list, err := s.store.List(ctx, Filter{}); err == nil {
			for _, c := range list {
				if !c.Pinned && c.Hash != "" {
					hashes = append(hashes, c.Hash)
				}
			}
		}
	}
	removed, err := s.store.ClearUnpinned(ctx)
	if err != nil {
		return removed, err
	}
	if len(hashes) > 0 {
		if ts, ok := s.store.(TombstoneStore); ok {
			batch := make(map[string]time.Time, len(hashes))
			for _, h := range hashes {
				batch[h] = now
			}
			_ = ts.PutTombstones(ctx, batch)
		}
	}
	return removed, nil
}

// ClearAll deletes ALL Clips (including Pinned Clips) and records deletion tombstones.
func (s *Service) ClearAll(ctx context.Context) (int, error) {
	if s.store == nil {
		return 0, errors.New("clip: store is nil")
	}
	now := s.now().UTC()
	if ca, ok := s.store.(timedClearAller); ok {
		return ca.ClearAllAt(ctx, now)
	}
	list, err := s.store.List(ctx, Filter{})
	if err != nil {
		return 0, err
	}
	batch := make(map[string]time.Time, len(list))
	removed := 0
	for _, c := range list {
		if err := s.store.Delete(ctx, c.ID); err != nil {
			return removed, err
		}
		if c.Hash != "" {
			batch[c.Hash] = now
		}
		removed++
	}
	if len(batch) > 0 {
		if ts, ok := s.store.(TombstoneStore); ok {
			_ = ts.PutTombstones(ctx, batch)
		}
	}
	return removed, nil
}

// Touch promotes an existing Clip by refreshing its UpdatedAt timestamp.
func (s *Service) Touch(ctx context.Context, id string) (Clip, error) {
	if s.store == nil {
		return Clip{}, errors.New("clip: store is nil")
	}
	c, err := s.store.Get(ctx, id)
	if err != nil {
		return Clip{}, err
	}
	c.UpdatedAt = s.now()
	if err := s.store.Save(ctx, c); err != nil {
		return Clip{}, err
	}
	return c, nil
}

// MarkUploaded records the manual upload completion timestamp for a Clip
// without mutating UpdatedAt (preserving Clip History sort order).
func (s *Service) MarkUploaded(ctx context.Context, id string, at time.Time) (Clip, error) {
	if s.store == nil {
		return Clip{}, errors.New("clip: store is nil")
	}
	c, err := s.store.Get(ctx, id)
	if err != nil {
		return Clip{}, err
	}
	c.UploadedAt = at.UTC()
	if err := s.store.Save(ctx, c); err != nil {
		return Clip{}, err
	}
	return c, nil
}

// UpdateOCR stores normalized OCRText for an existing Clip.
func (s *Service) UpdateOCR(ctx context.Context, id, text string) (Clip, error) {
	c, err := s.store.Get(ctx, id)
	if err != nil {
		return Clip{}, err
	}
	c.OCRText = NormalizeOCRText(text)
	if err := s.store.Save(ctx, c); err != nil {
		return Clip{}, err
	}
	return c, nil
}

// UpdateOCRResult stores normalized OCRText and positioned OCRBlocks for an
// existing Clip. If Text is empty and Blocks are present, Text is derived by
// joining block texts with newlines.
func (s *Service) UpdateOCRResult(ctx context.Context, id string, res OCRResult) (Clip, error) {
	c, err := s.store.Get(ctx, id)
	if err != nil {
		return Clip{}, err
	}
	blocks := NormalizeOCRBlocks(res.Blocks)
	text := NormalizeOCRText(res.Text)
	if text == "" && len(blocks) > 0 {
		parts := make([]string, len(blocks))
		for i, b := range blocks {
			parts[i] = b.Text
		}
		text = NormalizeOCRText(strings.Join(parts, "\n"))
	}
	c.OCRText = text
	c.OCRBlocks = blocks
	if err := s.store.Save(ctx, c); err != nil {
		return Clip{}, err
	}
	return c, nil
}

// ReadImage returns the persisted image bytes for an Image Clip, falling back
// to the original FilePath when no cached MediaPath is present.
func (s *Service) ReadImage(c Clip) ([]byte, error) {
	return ReadImageBytes(c, s.media, s.files, 0)
}

// HasOCR reports whether an OCR adapter is configured on the Service.
func (s *Service) HasOCR() bool {
	return s != nil && s.ocr != nil
}

// HasStructuredOCR reports whether the configured OCR adapter implements StructuredOCR.
func (s *Service) HasStructuredOCR() bool {
	if s == nil || s.ocr == nil {
		return false
	}
	_, ok := s.ocr.(StructuredOCR)
	return ok
}

// Get retrieves a single Clip by ID.
func (s *Service) Get(ctx context.Context, id string) (Clip, error) {
	if s.store == nil {
		return Clip{}, errors.New("clip: store is nil")
	}
	return s.store.Get(ctx, id)
}

// RecognizeOCR reads the stored image bytes for an Image Clip, invokes the
// configured OCR adapter, and persists the recognized OCRText. It preserves
// existing OCRText when recognition fails and returns ErrNotFound if the Clip
// was deleted concurrently.
func (s *Service) RecognizeOCR(ctx context.Context, id string) (Clip, error) {
	return s.RecognizeOCRWith(ctx, id, s.ocr)
}

// RecognizeOCRWith performs offline OCR using the provided adapter (falling
// back to the Service's default adapter when ocr is nil).
func (s *Service) RecognizeOCRWith(ctx context.Context, id string, ocr OCR) (Clip, error) {
	if s.store == nil {
		return Clip{}, errors.New("clip: store is nil")
	}
	if ocr == nil {
		ocr = s.ocr
	}
	if ocr == nil {
		return Clip{}, ErrNotConfigured
	}
	c, err := s.store.Get(ctx, id)
	if err != nil {
		return Clip{}, err
	}
	data, err := s.ReadImage(c)
	if err != nil {
		return Clip{}, err
	}
	if structured, ok := ocr.(StructuredOCR); ok {
		res, err := structured.RecognizeStructured(ctx, data)
		if err != nil {
			return Clip{}, err
		}
		return s.UpdateOCRResult(ctx, id, res)
	}
	text, err := ocr.Recognize(ctx, data)
	if err != nil {
		return Clip{}, err
	}
	return s.UpdateOCR(ctx, id, text)
}

// SaveMerged persists a synchronized Clip record into local storage, ensuring
// it has a non-empty ID, and leaves retention pruning to Prune.
func (s *Service) SaveMerged(ctx context.Context, c Clip) error {
	if s.store == nil {
		return errors.New("clip: store is nil")
	}
	if c.ID == "" {
		id, err := newID()
		if err != nil {
			return err
		}
		c.ID = id
	}
	return s.store.Save(ctx, c)
}

// Prune enforces the active rolling retention policy on unpinned Clips.
func (s *Service) Prune(ctx context.Context) (int, error) {
	if s.store == nil {
		return 0, errors.New("clip: store is nil")
	}
	return s.store.Prune(ctx, s.currentPolicy(), s.now())
}

// Select writes the Clip back to the System Clipboard and, for SelectAutoPaste,
// triggers the Paster port. It returns the Clip alongside any paste error so UI
// layers can degrade gracefully (for example when macOS Accessibility is denied).
func (s *Service) Select(ctx context.Context, id string, mode SelectMode) (Clip, error) {
	c, err := s.store.Get(ctx, id)
	if err != nil {
		return Clip{}, err
	}
	if s.clipboard != nil {
		switch c.Kind {
		case KindText, KindLink, KindColor:
			err = s.clipboard.WriteText(ctx, c.Text)
		case KindVideo, KindAudio, KindFile:
			if c.FilePath != "" {
				err = s.clipboard.WriteFiles(ctx, []string{c.FilePath})
			}
		case KindImage:
			if c.FilePath != "" && s.files != nil {
				if _, exists := s.files.StatFile(c.FilePath); exists {
					err = s.clipboard.WriteFiles(ctx, []string{c.FilePath})
					break
				}
			}
			if c.MediaPath != "" && s.media != nil {
				var data []byte
				data, err = s.media.ReadMedia(c.MediaPath)
				if err == nil {
					err = s.clipboard.WriteImage(ctx, data)
				}
			}
		}
		if err != nil {
			return c, err
		}
	}
	if mode == SelectAutoPaste && s.paster != nil {
		if err := s.paster.Paste(ctx); err != nil {
			return c, err
		}
	}
	return c, nil
}

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
