package bbolt

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	bolt "go.etcd.io/bbolt"
)

const (
	mediaDirName  = "media"
	mediaTempPref = ".tmp-"
)

func (s *Store) mediaDir() string {
	return filepath.Join(s.dataDir, mediaDirName)
}

func mediaExtension(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return ".png"
	case bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		return ".jpg"
	case bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")):
		return ".gif"
	case len(data) >= 12 && bytes.Equal(data[0:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return ".webp"
	default:
		return ".png"
	}
}

func validateMediaHash(hash string) error {
	if hash == "" {
		return errors.New("bbolt: media hash is empty")
	}
	for i := 0; i < len(hash); i++ {
		c := hash[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return fmt.Errorf("bbolt: invalid media hash %q", hash)
		}
	}
	return nil
}

func normMediaPath(p string) string {
	cleaned := filepath.Clean(p)
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	if runtime.GOOS == "windows" {
		cleaned = strings.ToLower(cleaned)
	}
	return cleaned
}

func (s *Store) isInsideMediaDir(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	dir := normMediaPath(s.mediaDir())
	target := normMediaPath(path)
	rel, err := filepath.Rel(dir, target)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// SaveMedia persists media bytes under <dataDir>/media/<hash>.<ext>,
// deduplicating if the target file already exists.
func (s *Store) SaveMedia(hash string, data []byte) (string, error) {
	if err := validateMediaHash(hash); err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", errors.New("bbolt: media data is empty")
	}
	dir := s.mediaDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("bbolt: create media dir: %w", err)
	}
	target := filepath.Join(dir, strings.ToLower(hash)+mediaExtension(data))
	if abs, err := filepath.Abs(target); err == nil {
		target = abs
	}
	if info, err := os.Stat(target); err == nil && !info.IsDir() {
		return target, nil
	}

	tmp, err := os.CreateTemp(dir, mediaTempPref+"*")
	if err != nil {
		return "", fmt.Errorf("bbolt: create temp media file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanupTmp := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanupTmp()
		return "", fmt.Errorf("bbolt: write temp media file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("bbolt: close temp media file: %w", err)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		// If another writer placed the same content-addressed file, reuse it.
		if info, statErr := os.Stat(target); statErr == nil && !info.IsDir() {
			return target, nil
		}
		return "", fmt.Errorf("bbolt: commit media file: %w", err)
	}
	return target, nil
}

// ReadMedia reads a media file previously stored under <dataDir>/media/.
func (s *Store) ReadMedia(path string) ([]byte, error) {
	if !s.isInsideMediaDir(path) {
		return nil, fmt.Errorf("bbolt: media path %q escapes media directory", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("bbolt: read media file: %w", err)
	}
	return data, nil
}

func collectReferencedMedia(clips *bolt.Bucket) (map[string]struct{}, error) {
	refs := make(map[string]struct{})
	err := clips.ForEach(func(_, v []byte) error {
		var rec clipRecord
		if err := json.Unmarshal(v, &rec); err != nil {
			return fmt.Errorf("bbolt: unmarshal clip: %w", err)
		}
		if rec.MediaPath != "" {
			refs[normMediaPath(rec.MediaPath)] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return refs, nil
}

func (s *Store) gcOrphanMedia(referenced map[string]struct{}) error {
	dir := s.mediaDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("bbolt: read media dir for gc: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), mediaTempPref) {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		if _, keep := referenced[normMediaPath(full)]; keep {
			continue
		}
		if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("bbolt: remove orphan media %s: %w", entry.Name(), err)
		}
	}
	return nil
}
