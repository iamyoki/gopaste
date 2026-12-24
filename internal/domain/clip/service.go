package clip

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ServiceOptions configures a Service via dependency inversion.
type ServiceOptions struct {
	Store     Store
	Media     MediaStore
	Clipboard Clipboard
	Paster    Paster
	OCR       OCR
	Syncer    Syncer
	Policy    RetentionPolicy
	Now       func() time.Time
}

// Service implements GoPaste's core clipboard use cases.
type Service struct {
	store     Store
	media     MediaStore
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
	if policy.MaxItems <= 0 {
		policy.MaxItems = DefaultRetentionPolicy().MaxItems
	}
	if policy.MaxAge <= 0 {
		policy.MaxAge = DefaultRetentionPolicy().MaxAge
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
	case "", KindText, KindLink:
		if strings.TrimSpace(in.Text) == "" {
			return Clip{}, false, nil
		}
		text = in.Text
		kind = ClassifyText(text)
		if kind == KindLink {
			rawURL = strings.TrimSpace(text)
			text = rawURL
		}
		hashData = []byte(text)
	case KindImage:
		if len(in.ImageData) == 0 {
			return Clip{}, false, nil
		}
		hashData = in.ImageData
	case KindVideo, KindAudio, KindFile:
		filePath = strings.TrimSpace(in.FilePath)
		if filePath == "" {
			return Clip{}, false, nil
		}
		fileName = in.FileName
		if fileName == "" {
			fileName = filepath.Base(filePath)
		}
		if fileSize <= 0 {
			if info, err := os.Stat(filePath); err == nil && !info.IsDir() {
				fileSize = info.Size()
			}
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
			mediaPath, err := s.media.SaveMedia(hash, in.ImageData)
			if err != nil {
				return Clip{}, false, err
			}
			existing.MediaPath = mediaPath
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
		return existing, true, nil
	}

	var mediaPath string
	if kind == KindImage && s.media != nil {
		var err error
		mediaPath, err = s.media.SaveMedia(hash, in.ImageData)
		if err != nil {
			return Clip{}, false, err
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
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.store.Save(ctx, c); err != nil {
		return Clip{}, false, err
	}
	if _, err := s.store.Prune(ctx, s.currentPolicy(), now); err != nil {
		return c, true, err
	}
	return c, true, nil
}

func (s *Service) currentPolicy() RetentionPolicy {
	s.mu.RLock()
	p := s.policy
	s.mu.RUnlock()
	return p
}

// UpdatePolicy replaces the active rolling retention policy and immediately
// prunes excess non-pinned Clips.
func (s *Service) UpdatePolicy(ctx context.Context, policy RetentionPolicy) (int, error) {
	if s.store == nil {
		return 0, errors.New("clip: store is nil")
	}
	if policy.MaxItems <= 0 || policy.MaxAge <= 0 {
		return 0, ErrInvalidRetention
	}
	s.mu.Lock()
	s.policy = policy
	s.mu.Unlock()
	return s.store.Prune(ctx, policy, s.now())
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

// Delete removes a single Clip by ID.
func (s *Service) Delete(ctx context.Context, id string) error {
	return s.store.Delete(ctx, id)
}

// Clear deletes all non-pinned Clips while keeping Pinned Clips intact.
func (s *Service) Clear(ctx context.Context) (int, error) {
	return s.store.ClearUnpinned(ctx)
}

// UpdateOCR stores recognized OCRText for an existing Clip.
func (s *Service) UpdateOCR(ctx context.Context, id, text string) (Clip, error) {
	c, err := s.store.Get(ctx, id)
	if err != nil {
		return Clip{}, err
	}
	c.OCRText = text
	if err := s.store.Save(ctx, c); err != nil {
		return Clip{}, err
	}
	return c, nil
}

// ReadImage returns the persisted image bytes for an Image Clip.
func (s *Service) ReadImage(c Clip) ([]byte, error) {
	if s.media == nil {
		return nil, ErrNotConfigured
	}
	if c.Kind != KindImage {
		return nil, fmt.Errorf("clip: OCR requires image clip, got %q", c.Kind)
	}
	if c.MediaPath == "" {
		return nil, errors.New("clip: image clip has no media path")
	}
	return s.media.ReadMedia(c.MediaPath)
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
	if s.store == nil {
		return Clip{}, errors.New("clip: store is nil")
	}
	if s.ocr == nil {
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
	text, err := s.ocr.Recognize(ctx, data)
	if err != nil {
		return Clip{}, err
	}
	return s.UpdateOCR(ctx, id, strings.TrimSpace(text))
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
		case KindText, KindLink:
			err = s.clipboard.WriteText(ctx, c.Text)
		case KindVideo, KindAudio, KindFile:
			if c.FilePath != "" {
				err = s.clipboard.WriteFiles(ctx, []string{c.FilePath})
			}
		case KindImage:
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
