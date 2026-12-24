package clip

import (
	"context"
	"errors"
	"strings"
	"time"
)

const (
	// DefaultMaxItems is the default rolling Clip History item cap.
	DefaultMaxItems = 200
	// DefaultMaxDays is the default rolling Clip History age limit in days.
	DefaultMaxDays = 30
)

var (
	// ErrInvalidHotKey indicates a global shortcut string is empty or malformed.
	ErrInvalidHotKey = errors.New("clip: invalid global shortcut")
	// ErrInvalidRetention indicates retention limits are not positive integers.
	ErrInvalidRetention = errors.New("clip: retention limits must be positive")
)

// Settings stores user-configurable GoPaste preferences.
type Settings struct {
	HotKey        string `json:"hot_key"`
	MaxItems      int    `json:"max_items"`
	MaxDays       int    `json:"max_days"`
	LaunchAtLogin bool   `json:"launch_at_login"`
}

// SettingsStore persists user Settings locally.
type SettingsStore interface {
	LoadSettings(ctx context.Context) (Settings, bool, error)
	SaveSettings(ctx context.Context, s Settings) error
}

// DefaultSettings returns GoPaste's default preferences for defaultHotKey.
func DefaultSettings(defaultHotKey string) Settings {
	return Settings{
		HotKey:        NormalizeHotKey(defaultHotKey),
		MaxItems:      DefaultMaxItems,
		MaxDays:       DefaultMaxDays,
		LaunchAtLogin: false,
	}
}

// RetentionPolicy converts MaxItems and MaxDays into a RetentionPolicy.
func (s Settings) RetentionPolicy() RetentionPolicy {
	return RetentionPolicy{
		MaxItems: s.MaxItems,
		MaxAge:   time.Duration(s.MaxDays) * 24 * time.Hour,
	}
}

// NormalizeHotKey trims whitespace, lowercases, and normalizes spacing around '+'.
func NormalizeHotKey(raw string) string {
	trimmed := strings.TrimSpace(strings.ToLower(raw))
	if trimmed == "" {
		return ""
	}
	parts := strings.Split(trimmed, "+")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return strings.Join(parts, "+")
}

// Validate checks that HotKey is well-formed and retention limits are positive.
func (s Settings) Validate() error {
	hk := NormalizeHotKey(s.HotKey)
	if !isValidHotKey(hk) {
		return ErrInvalidHotKey
	}
	if s.MaxItems <= 0 || s.MaxDays <= 0 {
		return ErrInvalidRetention
	}
	return nil
}

func isValidHotKey(key string) bool {
	if key == "" {
		return false
	}
	parts := strings.Split(key, "+")
	for _, p := range parts {
		if p == "" {
			return false
		}
	}
	last := parts[len(parts)-1]
	return !isModifierToken(last)
}

func isModifierToken(tok string) bool {
	switch tok {
	case "ctrl", "control", "alt", "option", "shift", "cmd", "command", "meta", "super", "win", "mod":
		return true
	default:
		return false
	}
}
