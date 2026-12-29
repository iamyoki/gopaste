package clip

import (
	"context"
	"testing"
	"time"
)

func TestDefaultSettingsAndRetentionPolicy(t *testing.T) {
	s := DefaultSettings("alt+v")
	if s.HotKey != "alt+v" {
		t.Fatalf("HotKey = %q, want alt+v", s.HotKey)
	}
	if got := s.EffectiveSidebarWidth(); got != DefaultSidebarWidth {
		t.Fatalf("EffectiveSidebarWidth default = %v, want %v", got, DefaultSidebarWidth)
	}
	for _, tc := range []struct {
		in, want float32
	}{{0, DefaultSidebarWidth}, {300, 300}, {100, MinSidebarWidth}, {999, MaxSidebarWidth}} {
		s.SidebarWidth = tc.in
		if got := s.EffectiveSidebarWidth(); got != tc.want {
			t.Fatalf("EffectiveSidebarWidth(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
	if s.MaxItems != 200 {
		t.Fatalf("MaxItems = %d, want 200", s.MaxItems)
	}
	if s.MaxDays != 30 {
		t.Fatalf("MaxDays = %d, want 30", s.MaxDays)
	}
	if s.LaunchAtLogin {
		t.Fatal("expected LaunchAtLogin false by default")
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("Validate default settings: %v", err)
	}
	p := s.RetentionPolicy()
	if p.MaxItems != 200 || p.MaxAge != 30*24*time.Hour {
		t.Fatalf("RetentionPolicy = %+v, want {MaxItems:200 MaxAge:720h}", p)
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
		{name: "valid alt+v", s: Settings{HotKey: "alt+v", MaxItems: 50, MaxDays: 7}},
		{name: "valid single-mod normalized", s: Settings{HotKey: "Ctrl+Shift+V", MaxItems: 1, MaxDays: 1}},
		{name: "valid alias", s: Settings{HotKey: "Option+K", MaxItems: 50, MaxDays: 7}},
		{name: "bare key rejected", s: Settings{HotKey: "v", MaxItems: 50, MaxDays: 7}, wantErr: true},
		{name: "two non-modifiers rejected", s: Settings{HotKey: "a+b", MaxItems: 50, MaxDays: 7}, wantErr: true},
		{name: "empty hotkey", s: Settings{HotKey: "   ", MaxItems: 50, MaxDays: 7}, wantErr: true},
		{name: "trailing plus", s: Settings{HotKey: "alt+", MaxItems: 50, MaxDays: 7}, wantErr: true},
		{name: "modifier only", s: Settings{HotKey: "ctrl+alt", MaxItems: 50, MaxDays: 7}, wantErr: true},
		{name: "zero max items", s: Settings{HotKey: "alt+v", MaxItems: 0, MaxDays: 7}, wantErr: true},
		{name: "negative max items", s: Settings{HotKey: "alt+v", MaxItems: -5, MaxDays: 7}, wantErr: true},
		{name: "zero max days", s: Settings{HotKey: "alt+v", MaxItems: 50, MaxDays: 0}, wantErr: true},
		{name: "negative max days", s: Settings{HotKey: "alt+v", MaxItems: 50, MaxDays: -1}, wantErr: true},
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

	pinned, _, _ := svc.Capture(ctx, CaptureInput{Text: "pinned old"})
	_, _ = svc.TogglePin(ctx, pinned.ID)

	now = now.Add(time.Hour)
	_, _, _ = svc.Capture(ctx, CaptureInput{Text: "old unpinned"})

	now = now.Add(5 * 24 * time.Hour)
	_, _, _ = svc.Capture(ctx, CaptureInput{Text: "recent-1"})
	now = now.Add(time.Minute)
	_, _, _ = svc.Capture(ctx, CaptureInput{Text: "recent-2"})
	now = now.Add(time.Minute)
	_, _, _ = svc.Capture(ctx, CaptureInput{Text: "recent-3"})

	// Update policy to MaxItems=2 and MaxAge=2 days:
	// "old unpinned" evicted by age, "recent-1" evicted by count, "pinned old" preserved.
	removed, err := svc.UpdatePolicy(ctx, RetentionPolicy{MaxItems: 2, MaxAge: 2 * 24 * time.Hour})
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
	for _, want := range []string{"pinned old", "recent-2", "recent-3"} {
		if !seen[want] {
			t.Fatalf("expected %q to remain, got %+v", want, items)
		}
	}

	// Subsequent captures must honor the new policy as well.
	now = now.Add(time.Minute)
	_, _, err = svc.Capture(ctx, CaptureInput{Text: "recent-4"})
	if err != nil {
		t.Fatalf("Capture after UpdatePolicy error: %v", err)
	}
	items, _ = svc.List(ctx, Filter{})
	if len(items) != 3 {
		t.Fatalf("after subsequent capture got %d items, want 3", len(items))
	}

	// Negative policy is rejected; zero means unlimited and must be accepted.
	if _, err := svc.UpdatePolicy(ctx, RetentionPolicy{MaxItems: -1, MaxAge: 24 * time.Hour}); err == nil {
		t.Fatal("expected error for negative retention policy")
	}
	if _, err := svc.UpdatePolicy(ctx, RetentionPolicy{MaxItems: 0, MaxAge: 0}); err != nil {
		t.Fatalf("expected unlimited retention policy (0, 0) accepted, got %v", err)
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

func TestSettingsSyncRepoNameDefaultsAndValidation(t *testing.T) {
	var s Settings
	if got := s.EffectiveSyncRepoName(); got != DefaultSyncRepoName {
		t.Fatalf("EffectiveSyncRepoName() = %q, want %q", got, DefaultSyncRepoName)
	}
	def := DefaultSettings("alt+v")
	if def.SyncRepoName != DefaultSyncRepoName {
		t.Fatalf("DefaultSettings SyncRepoName = %q, want %q", def.SyncRepoName, DefaultSyncRepoName)
	}

	for _, tc := range []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "empty uses default", in: "   ", want: DefaultSyncRepoName},
		{name: "simple custom", in: "my-clips", want: "my-clips"},
		{name: "trimmed custom with dots and underscore", in: "  go.paste_sync-2  ", want: "go.paste_sync-2"},
		{name: "slash rejected", in: "alice/repo", wantErr: true},
		{name: "space rejected", in: "my repo", wantErr: true},
		{name: "dot rejected", in: ".", wantErr: true},
		{name: "dotdot rejected", in: "..", wantErr: true},
		{name: "too long rejected", in: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateSyncRepoName(tc.in)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateSyncRepoName(%q) err=%v, wantErr=%v", tc.in, err, tc.wantErr)
			}
			if !tc.wantErr && got != tc.want {
				t.Fatalf("ValidateSyncRepoName(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	bad := DefaultSettings("alt+v")
	bad.SyncRepoName = "owner/bad"
	if err := bad.Validate(); err != ErrInvalidSyncRepoName {
		t.Fatalf("Settings.Validate bad SyncRepoName err=%v, want ErrInvalidSyncRepoName", err)
	}
}

func TestSettingsPreviewSizeDefaultsAndClamps(t *testing.T) {
	var s Settings
	if w, h := s.PreviewSize(); w != DefaultPreviewWidth || h != DefaultPreviewHeight {
		t.Fatalf("unset PreviewSize = (%d, %d), want (%d, %d)", w, h, DefaultPreviewWidth, DefaultPreviewHeight)
	}
	s.PreviewWidth = 1024
	s.PreviewHeight = 768
	if w, h := s.PreviewSize(); w != 1024 || h != 768 {
		t.Fatalf("custom PreviewSize = (%d, %d), want (1024, 768)", w, h)
	}
	s.PreviewWidth = 300
	s.PreviewHeight = 200
	if w, h := s.PreviewSize(); w != MinPreviewWidth || h != MinPreviewHeight {
		t.Fatalf("small PreviewSize = (%d, %d), want (%d, %d)", w, h, MinPreviewWidth, MinPreviewHeight)
	}
}
