package bbolt

import (
	"context"
	"encoding/json"
	"fmt"

	bolt "go.etcd.io/bbolt"

	"gopaste/internal/domain/clip"
)

var metaSettingsKey = []byte("settings")

var _ clip.SettingsStore = (*Store)(nil)

// LoadSettings reads persisted user settings from the meta bucket.
// It returns found=false when no settings have been saved yet.
func (s *Store) LoadSettings(ctx context.Context) (clip.Settings, bool, error) {
	if err := ctx.Err(); err != nil {
		return clip.Settings{}, false, err
	}
	db, err := s.database()
	if err != nil {
		return clip.Settings{}, false, err
	}
	var loaded clip.Settings
	var found bool
	err = db.View(func(tx *bolt.Tx) error {
		meta := tx.Bucket(bucketMeta)
		if meta == nil {
			return nil
		}
		raw := meta.Get(metaSettingsKey)
		if raw == nil {
			return nil
		}
		if err := json.Unmarshal(raw, &loaded); err != nil {
			return fmt.Errorf("bbolt: unmarshal settings: %w", err)
		}
		found = true
		return nil
	})
	if err != nil {
		return clip.Settings{}, false, err
	}
	return loaded, found, nil
}

// SaveSettings validates and persists user settings in the meta bucket.
func (s *Store) SaveSettings(ctx context.Context, settings clip.Settings) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	settings.HotKey = clip.NormalizeHotKey(settings.HotKey)
	if err := settings.Validate(); err != nil {
		return err
	}
	db, err := s.database()
	if err != nil {
		return err
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("bbolt: marshal settings: %w", err)
	}
	return db.Update(func(tx *bolt.Tx) error {
		meta, err := tx.CreateBucketIfNotExists(bucketMeta)
		if err != nil {
			return err
		}
		return meta.Put(metaSettingsKey, data)
	})
}
