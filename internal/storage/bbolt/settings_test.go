package bbolt

import (
	"context"
	"testing"

	"gopaste/internal/domain/clip"
)

func TestStoreSettingsRoundTripAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Missing settings should return found=false without error.
	if _, found, err := store.LoadSettings(ctx); err != nil {
		t.Fatalf("LoadSettings (empty): %v", err)
	} else if found {
		t.Fatal("expected found=false when no settings have been saved")
	}

	encOff := false
	want := clip.Settings{
		HotKey:            "ctrl+shift+k",
		MaxItems:          50,
		MaxDays:           14,
		LaunchAtLogin:     true,
		EncryptionEnabled: &encOff,
		PanelWidth:        940,
		PanelHeight:       640,
		PreviewWidth:      1040,
		PreviewHeight:     720,
	}
	if err := store.SaveSettings(ctx, want); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dataDir)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	got, found, err := reopened.LoadSettings(ctx)
	if err != nil {
		t.Fatalf("LoadSettings (after reopen): %v", err)
	}
	if !found {
		t.Fatal("expected found=true after SaveSettings and reopen")
	}
	if got.HotKey != want.HotKey ||
		got.MaxItems != want.MaxItems ||
		got.MaxDays != want.MaxDays ||
		got.LaunchAtLogin != want.LaunchAtLogin ||
		got.IsEncryptionEnabled() != want.IsEncryptionEnabled() ||
		got.PanelWidth != want.PanelWidth ||
		got.PanelHeight != want.PanelHeight ||
		got.PreviewWidth != want.PreviewWidth ||
		got.PreviewHeight != want.PreviewHeight {
		t.Fatalf("got settings %+v, want %+v", got, want)
	}

	// Invalid settings should be rejected without overwriting previously saved values.
	if err := reopened.SaveSettings(ctx, clip.Settings{HotKey: "", MaxItems: 0, MaxDays: 0}); err == nil {
		t.Fatal("expected error saving invalid settings")
	}
	gotAfterErr, found, err := reopened.LoadSettings(ctx)
	if err != nil || !found ||
		gotAfterErr.HotKey != want.HotKey ||
		gotAfterErr.PanelWidth != want.PanelWidth ||
		gotAfterErr.PanelHeight != want.PanelHeight ||
		gotAfterErr.PreviewWidth != want.PreviewWidth ||
		gotAfterErr.PreviewHeight != want.PreviewHeight ||
		gotAfterErr.IsEncryptionEnabled() != want.IsEncryptionEnabled() {
		t.Fatalf("expected settings unchanged after failed save, got %+v found=%v err=%v", gotAfterErr, found, err)
	}
}
