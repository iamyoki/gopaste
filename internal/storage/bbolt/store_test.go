package bbolt

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gopaste/internal/domain/clip"
)

func TestStorePersistsClipsAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	textClip := clip.Clip{
		ID:        "clip-text",
		Kind:      clip.KindText,
		Hash:      clip.ComputeHash(clip.KindText, []byte("hello world")),
		Text:      "hello world",
		CreatedAt: base,
		UpdatedAt: base,
	}
	linkClip := clip.Clip{
		ID:        "clip-link",
		Kind:      clip.KindLink,
		Hash:      clip.ComputeHash(clip.KindLink, []byte("https://example.com")),
		Text:      "https://example.com",
		URL:       "https://example.com",
		CreatedAt: base.Add(time.Minute),
		UpdatedAt: base.Add(time.Minute),
	}
	pinnedClip := clip.Clip{
		ID:        "clip-pinned",
		Kind:      clip.KindText,
		Hash:      clip.ComputeHash(clip.KindText, []byte("pinned note")),
		Text:      "pinned note",
		Pinned:    true,
		CreatedAt: base.Add(-time.Hour),
		UpdatedAt: base.Add(-time.Hour),
	}

	for _, c := range []clip.Clip{textClip, linkClip, pinnedClip} {
		if err := store.Save(ctx, c); err != nil {
			t.Fatalf("Save(%s): %v", c.ID, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dataDir, "gopaste.db")); err != nil {
		t.Fatalf("expected gopaste.db on disk: %v", err)
	}

	reopened, err := Open(dataDir)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	gotLink, err := reopened.Get(ctx, linkClip.ID)
	if err != nil {
		t.Fatalf("Get(link): %v", err)
	}
	if gotLink.Kind != clip.KindLink || gotLink.URL != linkClip.URL || !gotLink.UpdatedAt.Equal(linkClip.UpdatedAt) {
		t.Fatalf("got link %+v, want %+v", gotLink, linkClip)
	}

	items, err := reopened.List(ctx, clip.Filter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	wantIDs := []string{"clip-pinned", "clip-link", "clip-text"}
	if len(items) != len(wantIDs) {
		t.Fatalf("got %d items, want %d: %+v", len(items), len(wantIDs), items)
	}
	for i, wantID := range wantIDs {
		if items[i].ID != wantID {
			t.Fatalf("item[%d].ID = %q, want %q", i, items[i].ID, wantID)
		}
	}
}

func TestServiceDeduplicationPreservesMetadataAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	svc := clip.NewService(clip.ServiceOptions{
		Store: store,
		Now:   func() time.Time { return now },
	})

	first, stored, err := svc.Capture(ctx, clip.CaptureInput{Text: "repeated note"})
	if err != nil || !stored {
		t.Fatalf("first Capture: stored=%v err=%v", stored, err)
	}
	if _, err := svc.TogglePin(ctx, first.ID); err != nil {
		t.Fatalf("TogglePin: %v", err)
	}
	if _, err := svc.UpdateOCR(ctx, first.ID, "receipt #7"); err != nil {
		t.Fatalf("UpdateOCR: %v", err)
	}

	now = now.Add(time.Minute)
	_, _, err = svc.Capture(ctx, clip.CaptureInput{Text: "other note"})
	if err != nil {
		t.Fatalf("other Capture: %v", err)
	}

	now = now.Add(5 * time.Minute)
	dup, stored, err := svc.Capture(ctx, clip.CaptureInput{Text: "repeated note"})
	if err != nil || !stored {
		t.Fatalf("duplicate Capture: stored=%v err=%v", stored, err)
	}
	if dup.ID != first.ID {
		t.Fatalf("expected duplicate to reuse ID %q, got %q", first.ID, dup.ID)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dataDir)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	items, err := reopened.List(ctx, clip.Filter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items without duplicates, got %d: %+v", len(items), items)
	}
	got := items[0]
	if got.ID != first.ID {
		t.Fatalf("expected promoted clip %q at index 0, got %q", first.ID, got.ID)
	}
	if !got.Pinned {
		t.Fatal("expected Pinned preserved across dedup and reopen")
	}
	if got.OCRText != "receipt #7" {
		t.Fatalf("expected OCRText preserved, got %q", got.OCRText)
	}
	if !got.UpdatedAt.Equal(now) {
		t.Fatalf("expected UpdatedAt %v, got %v", now, got.UpdatedAt)
	}
}

func TestServiceRollingRetentionPreservesPinnedAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	svc := clip.NewService(clip.ServiceOptions{
		Store:  store,
		Policy: clip.RetentionPolicy{MaxItems: 2, MaxAge: 24 * time.Hour},
		Now:    func() time.Time { return now },
	})

	pinned, _, err := svc.Capture(ctx, clip.CaptureInput{Text: "keep pinned"})
	if err != nil {
		t.Fatalf("capture pinned: %v", err)
	}
	if _, err := svc.TogglePin(ctx, pinned.ID); err != nil {
		t.Fatalf("TogglePin: %v", err)
	}

	now = now.Add(time.Minute)
	expired, _, _ := svc.Capture(ctx, clip.CaptureInput{Text: "expired item"})
	now = now.Add(time.Minute)
	_, _, _ = svc.Capture(ctx, clip.CaptureInput{Text: "second"})
	now = now.Add(time.Minute)
	_, _, _ = svc.Capture(ctx, clip.CaptureInput{Text: "third"})

	// Advance past MaxAge to verify age-based eviction while preserving Pinned.
	now = now.Add(48 * time.Hour)
	newest, _, err := svc.Capture(ctx, clip.CaptureInput{Text: "fresh"})
	if err != nil {
		t.Fatalf("capture fresh: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dataDir)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	items, err := reopened.List(ctx, clip.Filter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected pinned + fresh = 2 items, got %d: %+v", len(items), items)
	}
	if items[0].ID != pinned.ID || items[1].ID != newest.ID {
		t.Fatalf("got IDs [%q, %q], want [%q, %q]", items[0].ID, items[1].ID, pinned.ID, newest.ID)
	}
	if _, ok, err := reopened.FindByHash(ctx, expired.Hash); err != nil || ok {
		t.Fatalf("expected evicted clip hash cleared, ok=%v err=%v", ok, err)
	}
}

func TestStoreDeleteAndClearUnpinnedCleanHashIndex(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	svc := clip.NewService(clip.ServiceOptions{
		Store: store,
		Now:   func() time.Time { return now },
	})

	pinned, _, _ := svc.Capture(ctx, clip.CaptureInput{Text: "stay pinned"})
	_, _ = svc.TogglePin(ctx, pinned.ID)
	one, _, _ := svc.Capture(ctx, clip.CaptureInput{Text: "delete me"})
	two, _, _ := svc.Capture(ctx, clip.CaptureInput{Text: "clear me"})

	if err := store.Delete(ctx, one.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok, err := store.FindByHash(ctx, one.Hash); err != nil || ok {
		t.Fatalf("expected deleted clip hash removed, ok=%v err=%v", ok, err)
	}

	removed, err := store.ClearUnpinned(ctx)
	if err != nil {
		t.Fatalf("ClearUnpinned: %v", err)
	}
	if removed != 1 {
		t.Fatalf("expected 1 unpinned clip removed, got %d", removed)
	}
	if _, ok, err := store.FindByHash(ctx, two.Hash); err != nil || ok {
		t.Fatalf("expected cleared clip hash removed, ok=%v err=%v", ok, err)
	}

	recaptured, _, err := svc.Capture(ctx, clip.CaptureInput{Text: "delete me"})
	if err != nil {
		t.Fatalf("recapture: %v", err)
	}
	if recaptured.ID == one.ID {
		t.Fatalf("expected fresh ID after delete, got same ID %q", recaptured.ID)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dataDir)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	items, err := reopened.List(ctx, clip.Filter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 2 || items[0].ID != pinned.ID || items[1].ID != recaptured.ID {
		t.Fatalf("unexpected items after reopen: %+v", items)
	}
}
