package clip

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultMaxItems is the default rolling Clip History Clip cap.
	DefaultMaxItems = 200
	// DefaultMaxDays is the default rolling Clip History age limit in days.
	DefaultMaxDays = 30
	// DefaultSyncRepoName is the default private GitHub repository for sync.
	DefaultSyncRepoName = "gopaste-sync"
	// DefaultPreviewWidth is the default Preview Panel width in points.
	DefaultPreviewWidth = 880
	// DefaultPreviewHeight is the default Preview Panel height in points.
	DefaultPreviewHeight = 620
	// MinPreviewWidth is the minimum allowed Preview Panel width in points.
	MinPreviewWidth = 520
	// MinPreviewHeight is the minimum allowed Preview Panel height in points.
	MinPreviewHeight = 400
	// DefaultSidebarWidth is the default sidebar width in points.
	DefaultSidebarWidth = 310
	// MinSidebarWidth is the minimum allowed sidebar width in points.
	MinSidebarWidth = 260
	// MaxSidebarWidth is the maximum allowed sidebar width in points.
	MaxSidebarWidth = 420
)

var (
	// ErrInvalidHotKey indicates a global shortcut string is empty or malformed.
	ErrInvalidHotKey = errors.New("clip: invalid global shortcut")
	// ErrInvalidRetention indicates retention limits are not positive integers.
	ErrInvalidRetention = errors.New("clip: retention limits must be non-negative")
	// ErrInvalidSyncRepoName indicates a custom GitHub sync repository name is invalid.
	ErrInvalidSyncRepoName = errors.New("clip: invalid sync repository name")
)

// Settings stores user-configurable GoPaste preferences.
// PanelWidth/PanelHeight store main panel size in float32 points (0 = default),
// PreviewWidth/PreviewHeight store Preview Panel size in integer points (0 = default),
// and SidebarWidth stores the sidebar width in float32 points (0 = default).
// Existing JSON keys are preserved for backwards compatibility.
type Settings struct {
	HotKey              string  `json:"hot_key"`
	MaxItems            int     `json:"max_items"`
	MaxDays             int     `json:"max_days"`
	RetentionConfigured bool    `json:"retention_configured,omitempty"`
	LaunchAtLogin       bool    `json:"launch_at_login"`
	EncryptionEnabled   *bool   `json:"encryption_enabled,omitempty"`
	SyncRepoName        string  `json:"sync_repo_name,omitempty"`
	PanelWidth          float32 `json:"panel_width,omitempty"`
	PanelHeight         float32 `json:"panel_height,omitempty"`
	PanelX              float32 `json:"panel_x,omitempty"`
	PanelY              float32 `json:"panel_y,omitempty"`
	PanelMoved          bool    `json:"panel_moved,omitempty"`
	PreviewWidth        int     `json:"preview_width,omitempty"`
	PreviewHeight       int     `json:"preview_height,omitempty"`
	SidebarWidth        float32 `json:"sidebar_width,omitempty"`
	PromoteOnApply      bool    `json:"promote_on_apply,omitempty"`
	KeepFocusOnApply    bool    `json:"keep_focus_on_apply,omitempty"`
}

// EffectiveSidebarWidth returns the remembered sidebar width clamped to its
// bounds, falling back to DefaultSidebarWidth when unset.
func (s Settings) EffectiveSidebarWidth() float32 {
	w := s.SidebarWidth
	if w <= 0 {
		return DefaultSidebarWidth
	}
	if w < MinSidebarWidth {
		return MinSidebarWidth
	}
	if w > MaxSidebarWidth {
		return MaxSidebarWidth
	}
	return w
}

// PreviewSize returns the remembered Preview Panel size clamped to minimum
// bounds, falling back to DefaultPreviewWidth x DefaultPreviewHeight when unset.
func (s Settings) PreviewSize() (width, height int) {
	w, h := s.PreviewWidth, s.PreviewHeight
	if w <= 0 || h <= 0 {
		return DefaultPreviewWidth, DefaultPreviewHeight
	}
	if w < MinPreviewWidth {
		w = MinPreviewWidth
	}
	if h < MinPreviewHeight {
		h = MinPreviewHeight
	}
	return w, h
}

// IsEncryptionEnabled returns whether client-side Sync Snapshot encryption is
// active, defaulting to false when unset (see ADR-0002).
func (s Settings) IsEncryptionEnabled() bool {
	if s.EncryptionEnabled == nil {
		return false
	}
	return *s.EncryptionEnabled
}

// SetEncryptionEnabled sets the EncryptionEnabled preference pointer.
func (s *Settings) SetEncryptionEnabled(on bool) {
	v := on
	s.EncryptionEnabled = &v
}

// EffectiveSyncRepoName returns the trimmed custom sync repository name, or
// DefaultSyncRepoName when empty.
func (s Settings) EffectiveSyncRepoName() string {
	trimmed := strings.TrimSpace(s.SyncRepoName)
	if trimmed == "" {
		return DefaultSyncRepoName
	}
	return trimmed
}

// ValidateSyncRepoName trims raw and validates it as a GitHub repository name.
// Empty strings resolve to DefaultSyncRepoName.
func ValidateSyncRepoName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return DefaultSyncRepoName, nil
	}
	if len(name) > 100 || name == "." || name == ".." {
		return "", ErrInvalidSyncRepoName
	}
	for i := 0; i < len(name); i++ {
		ch := name[i]
		valid := (ch >= 'a' && ch <= 'z') ||
			(ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') ||
			ch == '-' || ch == '_' || ch == '.'
		if !valid {
			return "", ErrInvalidSyncRepoName
		}
	}
	return name, nil
}

// SettingsStore persists user Settings locally.
type SettingsStore interface {
	LoadSettings(ctx context.Context) (Settings, bool, error)
	SaveSettings(ctx context.Context, s Settings) error
}

// DefaultSettings returns GoPaste's default preferences for defaultHotKey.
func DefaultSettings(defaultHotKey string) Settings {
	encOn := false
	return Settings{
		HotKey:              NormalizeHotKey(defaultHotKey),
		MaxItems:            DefaultMaxItems,
		MaxDays:             DefaultMaxDays,
		RetentionConfigured: true,
		LaunchAtLogin:       false,
		EncryptionEnabled:   &encOn,
		SyncRepoName:        DefaultSyncRepoName,
	}
}

// RetentionPolicy converts MaxItems and MaxDays into a RetentionPolicy.
func (s Settings) RetentionPolicy() RetentionPolicy {
	return RetentionPolicy{
		MaxItems: s.MaxItems,
		MaxAge:   time.Duration(s.MaxDays) * 24 * time.Hour,
	}
}

func canonicalModifier(tok string) (string, int, bool) {
	switch tok {
	case "ctrl", "control":
		return "ctrl", 0, true
	case "alt", "option":
		return "alt", 1, true
	case "shift":
		return "shift", 2, true
	case "cmd", "command":
		return "cmd", 3, true
	case "meta":
		return "meta", 4, true
	case "super":
		return "super", 5, true
	case "win":
		return "win", 6, true
	case "mod":
		return "mod", 7, true
	default:
		return tok, 0, false
	}
}

// NormalizeHotKey trims whitespace, lowercases, canonicalizes modifier aliases
// (control->ctrl, command->cmd, option->alt), deduplicates modifiers, and sorts
// modifiers deterministically ahead of the trigger key.
func NormalizeHotKey(raw string) string {
	trimmed := strings.TrimSpace(strings.ToLower(raw))
	if trimmed == "" {
		return ""
	}
	parts := strings.Split(trimmed, "+")
	type modEntry struct {
		name  string
		order int
	}
	var mods []modEntry
	seenMods := make(map[string]bool)
	var keys []string

	for _, p := range parts {
		tok := strings.TrimSpace(p)
		if tok == "" {
			// Preserve empty tokens so Validate catches malformed inputs like "alt+".
			keys = append(keys, "")
			continue
		}
		canon, order, isMod := canonicalModifier(tok)
		if isMod {
			if !seenMods[canon] {
				seenMods[canon] = true
				mods = append(mods, modEntry{name: canon, order: order})
			}
			continue
		}
		keys = append(keys, tok)
	}

	sort.Slice(mods, func(i, j int) bool {
		return mods[i].order < mods[j].order
	})

	out := make([]string, 0, len(mods)+len(keys))
	for _, m := range mods {
		out = append(out, m.name)
	}
	out = append(out, keys...)
	return strings.Join(out, "+")
}

// Validate checks that HotKey is well-formed (at least one modifier + one
// non-modifier trigger key) and retention limits are positive.
func (s Settings) Validate() error {
	hk := NormalizeHotKey(s.HotKey)
	if !isValidHotKey(hk) {
		return ErrInvalidHotKey
	}
	if s.MaxItems < 0 || s.MaxDays < 0 {
		return ErrInvalidRetention
	}
	if !s.RetentionConfigured && (s.MaxItems == 0 || s.MaxDays == 0) {
		return ErrInvalidRetention
	}
	if _, err := ValidateSyncRepoName(s.SyncRepoName); err != nil {
		return err
	}
	return nil
}

func isValidHotKey(key string) bool {
	if key == "" {
		return false
	}
	parts := strings.Split(key, "+")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
	}
	// All leading tokens must be modifiers and the final token must be a trigger key.
	for _, p := range parts[:len(parts)-1] {
		if _, _, isMod := canonicalModifier(p); !isMod {
			return false
		}
	}
	_, _, lastIsMod := canonicalModifier(parts[len(parts)-1])
	return !lastIsMod
}
