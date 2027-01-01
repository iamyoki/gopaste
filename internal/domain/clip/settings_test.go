package clip

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestDefaultSettingsAndRetentionPolicy(t *testing.T) {
	s := DefaultSettings("alt+v")
	if s.HotKey != "alt+v" {
		t.Fatalf("HotKey = %q, want alt+v", s.HotKey)
	}
	if s.MaxStorageBytes != DefaultMaxStorageBytes {
		t.Fatalf("MaxStorageBytes = %d, want %d", s.MaxStorageBytes, DefaultMaxStorageBytes)
	}
	if !s.StorageCapConfigured {
		t.Fatal("expected StorageCapConfigured true by default")
	}
	if s.LaunchAtLogin {
		t.Fatal("expected LaunchAtLogin false by default")
	}
	if s.ShowAtCaret {
		t.Fatal("expected ShowAtCaret false by default")
	}
	if s.MinimalMode {
		t.Fatal("expected MinimalMode false by default")
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("Validate default settings: %v", err)
	}
	p := s.RetentionPolicy()
	if p.MaxBytes != DefaultMaxStorageBytes {
		t.Fatalf("RetentionPolicy = %+v, want {MaxBytes:%d}", p, DefaultMaxStorageBytes)
	}
}

func TestSettingsShowAtCaretRoundTrip(t *testing.T) {
	s := DefaultSettings("alt+v")
	s.ShowAtCaret = true
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	var got Settings
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal settings: %v", err)
	}
	if !got.ShowAtCaret {
		t.Fatal("expected ShowAtCaret true after JSON round-trip")
	}
}

func TestSettingsMinimalModeRoundTrip(t *testing.T) {
	s := DefaultSettings("alt+v")
	s.MinimalMode = true
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	var got Settings
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal settings: %v", err)
	}
	if !got.MinimalMode {
		t.Fatal("expected MinimalMode true after JSON round-trip")
	}
}

func TestLegacySettingsFallbackToDefaultStorageCap(t *testing.T) {
	raw := `{"hot_key":"alt+v","max_items":50,"max_days":7,"retention_configured":true}`
	var s Settings
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatalf("unmarshal legacy settings: %v", err)
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("Validate legacy settings failed: %v", err)
	}
	if got := s.EffectiveMaxStorageBytes(); got != DefaultMaxStorageBytes {
		t.Fatalf("EffectiveMaxStorageBytes = %d, want %d", got, DefaultMaxStorageBytes)
	}
	if got := s.RetentionPolicy().MaxBytes; got != DefaultMaxStorageBytes {
		t.Fatalf("RetentionPolicy().MaxBytes = %d, want %d", got, DefaultMaxStorageBytes)
	}

	// Explicit unlimited (StorageCapConfigured=true, MaxStorageBytes=0) must resolve to 0.
	rawUnlimited := `{"hot_key":"alt+v","max_storage_bytes":0,"storage_cap_configured":true}`
	var u Settings
	if err := json.Unmarshal([]byte(rawUnlimited), &u); err != nil {
		t.Fatalf("unmarshal unlimited settings: %v", err)
	}
	if err := u.Validate(); err != nil {
		t.Fatalf("Validate unlimited settings failed: %v", err)
	}
	if got := u.EffectiveMaxStorageBytes(); got != 0 {
		t.Fatalf("EffectiveMaxStorageBytes(unlimited) = %d, want 0", got)
	}
	if got := u.RetentionPolicy().MaxBytes; got != 0 {
		t.Fatalf("RetentionPolicy().MaxBytes(unlimited) = %d, want 0", got)
	}
}

func TestSettingsValidateAndNormalizeHotKey(t *testing.T) {
	if got := NormalizeHotKey("  Ctrl + Shift + K  "); got != "ctrl+shift+k" {
		t.Fatalf("NormalizeHotKey = %q, want ctrl+shift+k", got)
	}
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"Control+Option+K", "ctrl+alt+k"},
		{"Shift+Command+Ctrl+V", "ctrl+shift+cmd+v"},
		{"ctrl+control+shift+v", "ctrl+shift+v"},
		{"Option+Command+Space", "alt+cmd+space"},
		{"v+ctrl", "ctrl+v"},
	} {
		if got := NormalizeHotKey(tc.in); got != tc.want {
			t.Fatalf("NormalizeHotKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	cases := []struct {
		name    string
		s       Settings
		wantErr bool
	}{
		{name: "valid alt+v", s: Settings{HotKey: "alt+v", MaxStorageBytes: 50 << 20, StorageCapConfigured: true}},
		{name: "valid single-mod normalized", s: Settings{HotKey: "Ctrl+Shift+V", MaxStorageBytes: 1 << 30, StorageCapConfigured: true}},
		{name: "valid alias", s: Settings{HotKey: "Option+K", MaxStorageBytes: 200 << 20, StorageCapConfigured: true}},
		{name: "valid unlimited", s: Settings{HotKey: "alt+v", MaxStorageBytes: 0, StorageCapConfigured: true}},
		{name: "legacy zero max items and days tolerated", s: Settings{HotKey: "alt+v", MaxItems: 0, MaxDays: 0}},
		{name: "legacy negative max items and days ignored", s: Settings{HotKey: "alt+v", MaxItems: -5, MaxDays: -1}},
		{name: "bare key rejected", s: Settings{HotKey: "v", MaxStorageBytes: 50 << 20, StorageCapConfigured: true}, wantErr: true},
		{name: "two non-modifiers rejected", s: Settings{HotKey: "a+b", MaxStorageBytes: 50 << 20, StorageCapConfigured: true}, wantErr: true},
		{name: "empty hotkey", s: Settings{HotKey: "   ", MaxStorageBytes: 50 << 20, StorageCapConfigured: true}, wantErr: true},
		{name: "trailing plus", s: Settings{HotKey: "alt+", MaxStorageBytes: 50 << 20, StorageCapConfigured: true}, wantErr: true},
		{name: "modifier only", s: Settings{HotKey: "ctrl+alt", MaxStorageBytes: 50 << 20, StorageCapConfigured: true}, wantErr: true},
		{name: "negative max storage bytes", s: Settings{HotKey: "alt+v", MaxStorageBytes: -1, StorageCapConfigured: true}, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.s.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate(%+v) err=%v, wantErr=%v", tc.s, err, tc.wantErr)
			}
		})
	}
}

func TestServiceUpdatePolicyImmediatelyPrunesUnpinned(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	store := newFakeStore()
	svc := NewService(ServiceOptions{
		Store: store,
		Now:   func() time.Time { return now },
	})

	pinned, _, _ := svc.Capture(ctx, CaptureInput{Text: "pinned-old-12345"})
	_, _ = svc.TogglePin(ctx, pinned.ID)

	now = now.Add(time.Hour)
	_, _, _ = svc.Capture(ctx, CaptureInput{Text: "oldest-unpinned!"})

	now = now.Add(5 * 24 * time.Hour)
	_, _, _ = svc.Capture(ctx, CaptureInput{Text: "recent-1-padding"})
	now = now.Add(time.Minute)
	_, _, _ = svc.Capture(ctx, CaptureInput{Text: "recent-2-padding"})
	now = now.Add(time.Minute)
	_, _, _ = svc.Capture(ctx, CaptureInput{Text: "recent-3-padding"})

	// Cap to 3 * 16 = 48 bytes of text payload: pinned (16) + recent-2 (16) + recent-3 (16).
	removed, err := svc.UpdatePolicy(ctx, RetentionPolicy{MaxBytes: 48})
	if err != nil {
		t.Fatalf("UpdatePolicy error: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2", removed)
	}

	items, err := svc.List(ctx, Filter{})
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("got %d items, want 3 (1 pinned + 2 recent): %+v", len(items), items)
	}

	seen := map[string]bool{}
	for _, it := range items {
		seen[it.Text] = true
	}
	for _, want := range []string{"pinned-old-12345", "recent-2-padding", "recent-3-padding"} {
		if !seen[want] {
			t.Fatalf("expected %q to remain, got %+v", want, items)
		}
	}

	// Subsequent captures must honor the new storage-cap policy as well.
	now = now.Add(time.Minute)
	_, _, err = svc.Capture(ctx, CaptureInput{Text: "recent-4-padding"})
	if err != nil {
		t.Fatalf("Capture after UpdatePolicy error: %v", err)
	}
	items, _ = svc.List(ctx, Filter{})
	if len(items) != 3 {
		t.Fatalf("after subsequent capture got %d items, want 3", len(items))
	}

	// Negative policy is rejected; zero means unlimited and must be accepted.
	if _, err := svc.UpdatePolicy(ctx, RetentionPolicy{MaxBytes: -1}); err != ErrInvalidRetention {
		t.Fatalf("expected ErrInvalidRetention for negative MaxBytes, got %v", err)
	}
	if _, err := svc.UpdatePolicy(ctx, RetentionPolicy{MaxBytes: 0}); err != nil {
		t.Fatalf("expected unlimited retention policy (0) accepted, got %v", err)
	}
}

func TestServiceDeleteAndCountByRange(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	store := newFakeStore()
	svc := NewService(ServiceOptions{
		Store:     store,
		Policy:    RetentionPolicy{MaxBytes: 0},
		PolicySet: true,
		Now:       func() time.Time { return now },
	})

	seed := []struct {
		id     string
		text   string
		at     time.Time
		pinned bool
	}{
		{"pinned-1h", "p1", now.Add(-15 * time.Minute), true},
		{"pinned-40d", "p2", now.Add(-40 * 24 * time.Hour), true},
		{"u-30m", "u1", now.Add(-30 * time.Minute), false},
		{"u-12h", "u2", now.Add(-12 * time.Hour), false},
		{"u-3d", "u3", now.Add(-3 * 24 * time.Hour), false},
		{"u-15d", "u4", now.Add(-15 * 24 * time.Hour), false},
		{"u-35d", "u5", now.Add(-35 * 24 * time.Hour), false},
	}
	for _, tc := range seed {
		_ = store.Save(ctx, Clip{
			ID:        tc.id,
			Kind:      KindText,
			Hash:      ComputeHash(KindText, []byte(tc.text)),
			Text:      tc.text,
			Pinned:    tc.pinned,
			CreatedAt: tc.at,
			UpdatedAt: tc.at,
		})
	}

	checks := []struct {
		r    DeleteRange
		want int
	}{
		{DeleteRangeLastHour, 1},
		{DeleteRangeLastDay, 2},
		{DeleteRangeLast7Days, 3},
		{DeleteRangeOlderThan30Days, 1},
		{DeleteRangeAll, 7},
	}
	for _, ch := range checks {
		got, err := svc.CountByRange(ctx, ch.r)
		if err != nil {
			t.Fatalf("CountByRange(%d) err=%v", ch.r, err)
		}
		if got != ch.want {
			t.Fatalf("CountByRange(%d) = %d, want %d", ch.r, got, ch.want)
		}
	}

	// Delete last hour -> removes u-30m only, preserves pinned-1h.
	removed, err := svc.DeleteByRange(ctx, DeleteRangeLastHour)
	if err != nil || removed != 1 {
		t.Fatalf("DeleteByRange(1h) = %d, %v; want 1, nil", removed, err)
	}
	if _, err := svc.Get(ctx, "pinned-1h"); err != nil {
		t.Fatalf("expected pinned-1h preserved: %v", err)
	}

	// Delete older than 30 days -> removes u-35d only, preserves pinned-40d.
	removed, err = svc.DeleteByRange(ctx, DeleteRangeOlderThan30Days)
	if err != nil || removed != 1 {
		t.Fatalf("DeleteByRange(30d+) = %d, %v; want 1, nil", removed, err)
	}
	if _, err := svc.Get(ctx, "pinned-40d"); err != nil {
		t.Fatalf("expected pinned-40d preserved: %v", err)
	}

	// StorageUsage reflects pinned & unpinned counts.
	stats, err := svc.StorageUsage(ctx)
	if err != nil {
		t.Fatalf("StorageUsage err=%v", err)
	}
	if stats.PinnedCount != 2 || stats.UnpinnedCount != 3 {
		t.Fatalf("StorageUsage counts = %+v, want pinned=2 unpinned=3", stats)
	}

	// Delete all -> removes remaining 5 including pinned.
	removed, err = svc.DeleteByRange(ctx, DeleteRangeAll)
	if err != nil || removed != 5 {
		t.Fatalf("DeleteByRange(All) = %d, %v; want 5, nil", removed, err)
	}
	left, _ := svc.List(ctx, Filter{})
	if len(left) != 0 {
		t.Fatalf("expected 0 clips after DeleteRangeAll, got %d", len(left))
	}
}

func TestSettingsEncryptionEnabledDefaultsFalse(t *testing.T) {
	var s Settings
	if s.IsEncryptionEnabled() {
		t.Fatal("expected unset EncryptionEnabled to default to false")
	}
	def := DefaultSettings("alt+v")
	if def.IsEncryptionEnabled() {
		t.Fatal("expected DefaultSettings EncryptionEnabled to be false")
	}
	s.SetEncryptionEnabled(true)
	if !s.IsEncryptionEnabled() {
		t.Fatal("expected explicit true EncryptionEnabled to return true")
	}
	s.SetEncryptionEnabled(false)
	if s.IsEncryptionEnabled() {
		t.Fatal("expected explicit false EncryptionEnabled to return false")
	}
}

func TestSettingsNotificationsAndSyncRepoDefaults(t *testing.T) {
	var s Settings
	if !s.IsNotificationsEnabled() {
		t.Fatal("expected unset NotificationsEnabled to default to true")
	}
	if !s.IsSyncRepoPrivate() {
		t.Fatal("expected unset SyncRepoPrivate to default to true")
	}
	def := DefaultSettings("alt+v")
	if !def.IsNotificationsEnabled() {
		t.Fatal("expected DefaultSettings NotificationsEnabled to be true")
	}
	s.SetNotificationsEnabled(false)
	if s.IsNotificationsEnabled() {
		t.Fatal("expected explicit false NotificationsEnabled to return false")
	}
	s.SetSyncRepoPrivate(false)
	if s.IsSyncRepoPrivate() {
		t.Fatal("expected explicit false SyncRepoPrivate to return false")
	}
	s = DefaultSettings("alt+v")
	s.SyncRepoFullName = "alice/clips"
	if err := s.Validate(); err != nil {
		t.Fatalf("Settings with repo full name should validate, got %v", err)
	}
	for _, badRepo := range []string{"alice", "alice/", "/clips", "a/b/c"} {
		s.SyncRepoFullName = badRepo
		if err := s.Validate(); err != ErrInvalidSyncRepoFullName {
			t.Fatalf("Settings.Validate SyncRepoFullName=%q err=%v, want ErrInvalidSyncRepoFullName", badRepo, err)
		}
	}
}
