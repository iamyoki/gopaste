package clip

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
)

const (
	// DefaultSyncRepoName is the suggested GitHub repository name offered when
	// users create a new repository for sync.
	DefaultSyncRepoName = "gopaste-sync"
	// WinVShortcut is the Windows-reserved clipboard history shortcut whose
	// normalized key binding GoPaste can take over when TakeOverWinV is on.
	WinVShortcut = "meta+v"
)

var (
	// ErrInvalidHotKey indicates a global shortcut string is empty or malformed.
	ErrInvalidHotKey = errors.New("clip: invalid global shortcut")
	// ErrInvalidRetention indicates retention limits are negative.
	ErrInvalidRetention = errors.New("clip: retention limits must be non-negative")
	// ErrInvalidSyncRepoFullName indicates a persisted Sync Repository full name is malformed.
	ErrInvalidSyncRepoFullName = errors.New("clip: invalid sync repository full name")
)

// Settings stores user-configurable GoPaste preferences.
// Window geometry (Main Panel and Preview Panel size/position), sidebar width,
// and sidebar open state are kept in memory only and reset to defaults on every
// launch. Legacy MaxItems/MaxDays/RetentionConfigured JSON keys are kept only
// for backwards-compatible deserialization and no longer drive eviction.
type Settings struct {
	HotKey                      string `json:"hot_key"`
	MaxStorageBytes             int64  `json:"max_storage_bytes,omitempty"`
	StorageCapConfigured        bool   `json:"storage_cap_configured,omitempty"`
	MaxItems                    int    `json:"max_items,omitempty"`
	MaxDays                     int    `json:"max_days,omitempty"`
	RetentionConfigured         bool   `json:"retention_configured,omitempty"`
	LaunchAtLogin               bool   `json:"launch_at_login"`
	EncryptionEnabled           *bool  `json:"encryption_enabled,omitempty"`
	SyncRepoFullName            string `json:"sync_repo_full_name,omitempty"`
	SyncRepoPrivate             *bool  `json:"sync_repo_private,omitempty"`
	NotificationsEnabled        *bool  `json:"notifications_enabled,omitempty"`
	NotificationPermissionAsked bool   `json:"notification_permission_asked,omitempty"`
	PromoteOnApply              bool   `json:"promote_on_apply,omitempty"`
	KeepFocusOnApply            bool   `json:"keep_focus_on_apply,omitempty"`
	ShowAtCaret                 bool   `json:"show_at_caret,omitempty"`
	TakeOverWinV                bool   `json:"take_over_winv,omitempty"`
	MinimalMode                 bool   `json:"minimal_mode,omitempty"`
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

// IsSyncRepoPrivate returns whether the connected Sync Repository is private,
// defaulting to true when unset.
func (s Settings) IsSyncRepoPrivate() bool {
	if s.SyncRepoPrivate == nil {
		return true
	}
	return *s.SyncRepoPrivate
}

// SetSyncRepoPrivate sets the SyncRepoPrivate preference pointer.
func (s *Settings) SetSyncRepoPrivate(private bool) {
	v := private
	s.SyncRepoPrivate = &v
}

// IsNotificationsEnabled returns whether GoPaste may show System Notifications,
// defaulting to true when unset.
func (s Settings) IsNotificationsEnabled() bool {
	if s.NotificationsEnabled == nil {
		return true
	}
	return *s.NotificationsEnabled
}

// SetNotificationsEnabled sets the NotificationsEnabled preference pointer.
func (s *Settings) SetNotificationsEnabled(on bool) {
	v := on
	s.NotificationsEnabled = &v
}

// SettingsStore persists user Settings locally.
type SettingsStore interface {
	LoadSettings(ctx context.Context) (Settings, bool, error)
	SaveSettings(ctx context.Context, s Settings) error
}

// DefaultSettings returns GoPaste's default preferences for defaultHotKey.
func DefaultSettings(defaultHotKey string) Settings {
	encOn := false
	notifOn := true
	return Settings{
		HotKey:               NormalizeHotKey(defaultHotKey),
		MaxStorageBytes:      DefaultMaxStorageBytes,
		StorageCapConfigured: true,
		LaunchAtLogin:        false,
		EncryptionEnabled:    &encOn,
		NotificationsEnabled: &notifOn,
	}
}

// EffectiveMaxStorageBytes resolves the configured storage cap in bytes.
// Legacy settings without StorageCapConfigured and zero MaxStorageBytes fall
// back to DefaultMaxStorageBytes; explicitly configured zero means unlimited.
func (s Settings) EffectiveMaxStorageBytes() int64 {
	if !s.StorageCapConfigured && s.MaxStorageBytes == 0 {
		return DefaultMaxStorageBytes
	}
	return s.MaxStorageBytes
}

// RetentionPolicy converts MaxStorageBytes into a RetentionPolicy.
func (s Settings) RetentionPolicy() RetentionPolicy {
	return RetentionPolicy{
		MaxBytes: s.EffectiveMaxStorageBytes(),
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
// non-modifier trigger key) and MaxStorageBytes is non-negative.
func (s Settings) Validate() error {
	hk := NormalizeHotKey(s.HotKey)
	if !isValidHotKey(hk) {
		return ErrInvalidHotKey
	}
	if s.MaxStorageBytes < 0 {
		return ErrInvalidRetention
	}
	if full := strings.TrimSpace(s.SyncRepoFullName); full != "" {
		if _, _, ok := SplitSyncRepoFullName(full); !ok {
			return ErrInvalidSyncRepoFullName
		}
	}
	return nil
}

// SplitSyncRepoFullName validates and splits an "owner/repo" full name into
// trimmed owner and repository name components.
func SplitSyncRepoFullName(fullName string) (owner, name string, ok bool) {
	fullName = strings.TrimSpace(fullName)
	owner, name, found := strings.Cut(fullName, "/")
	if !found || strings.TrimSpace(owner) == "" || strings.TrimSpace(name) == "" || strings.Contains(name, "/") {
		return "", "", false
	}
	return strings.TrimSpace(owner), strings.TrimSpace(name), true
}

func isValidHotKey(key string) bool {
	if key == "" {
		return false
	}
	parts := strings.Split(key, "+")
	if len(parts) < 2 {
		return false
	}
	if slices.Contains(parts, "") {
		return false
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
