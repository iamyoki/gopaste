package bbolt

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopaste/internal/domain/clip"
)

var (
	samplePNG  = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 1}
	samplePNG2 = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 2}
	samplePNG3 = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 3}
	sampleJPEG = []byte{0xff, 0xd8, 0xff, 0xe0, 0, 1, 2, 3}
)

func TestMediaSaveReadDedupAndExtensions(t *testing.T) {
	dataDir := t.TempDir()
	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	pngHash := clip.ComputeHash(clip.KindImage, samplePNG)
	path1, err := store.SaveMedia(pngHash, samplePNG)
	if err != nil {
		t.Fatalf("SaveMedia png: %v", err)
	}
	if !strings.HasSuffix(path1, ".png") {
		t.Fatalf("expected .png extension, got %q", path1)
	}
	if filepath.Dir(path1) != filepath.Join(dataDir, "media") {
		t.Fatalf("expected media under %s, got %s", filepath.Join(dataDir, "media"), path1)
	}

	path2, err := store.SaveMedia(pngHash, samplePNG)
	if err != nil {
		t.Fatalf("SaveMedia duplicate png: %v", err)
	}
	if path2 != path1 {
		t.Fatalf("expected deduplicated path %q, got %q", path1, path2)
	}

	got, err := store.ReadMedia(path1)
	if err != nil {
		t.Fatalf("ReadMedia: %v", err)
	}
	if !bytes.Equal(got, samplePNG) {
		t.Fatalf("ReadMedia bytes mismatch")
	}

	jpgHash := clip.ComputeHash(clip.KindImage, sampleJPEG)
	jpgPath, err := store.SaveMedia(jpgHash, sampleJPEG)
	if err != nil {
		t.Fatalf("SaveMedia jpeg: %v", err)
	}
	if !strings.HasSuffix(jpgPath, ".jpg") {
		t.Fatalf("expected .jpg extension, got %q", jpgPath)
	}

	// Path traversal outside media/ must be rejected.
	if _, err := store.ReadMedia(filepath.Join(dataDir, "gopaste.db")); err == nil {
		t.Fatal("expected ReadMedia outside media/ to fail")
	}
	if _, err := store.SaveMedia("../escape", samplePNG); err == nil {
		t.Fatal("expected SaveMedia with traversal hash to fail")
	}
}

func TestOrphanMediaGCOnDeleteClearAndPrune(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	svc := clip.NewService(clip.ServiceOptions{
		Store:  store,
		Policy: clip.RetentionPolicy{MaxItems: 2, MaxAge: 24 * time.Hour},
		Now:    func() time.Time { return now },
	})

	// 1. Delete removes unreferenced media file, preserves shared reference.
	imgA, _, err := svc.Capture(ctx, clip.CaptureInput{Kind: clip.KindImage, ImageData: samplePNG})
	if err != nil {
		t.Fatalf("capture imgA: %v", err)
	}
	if _, err := os.Stat(imgA.MediaPath); err != nil {
		t.Fatalf("expected media file for imgA on disk: %v", err)
	}
	// Simulate another clip sharing the same MediaPath.
	shared := imgA
	shared.ID = "shared-clip"
	shared.Hash = clip.ComputeHash(clip.KindImage, []byte("shared-alias"))
	shared.Pinned = true
	if err := store.Save(ctx, shared); err != nil {
		t.Fatalf("save shared clip: %v", err)
	}
	if err := store.Delete(ctx, imgA.ID); err != nil {
		t.Fatalf("delete imgA: %v", err)
	}
	if _, err := os.Stat(imgA.MediaPath); err != nil {
		t.Fatalf("expected shared media file kept after deleting one referencing clip: %v", err)
	}
	if err := store.Delete(ctx, shared.ID); err != nil {
		t.Fatalf("delete shared: %v", err)
	}
	if _, err := os.Stat(imgA.MediaPath); !os.IsNotExist(err) {
		t.Fatalf("expected orphan media file removed after last reference deleted, err=%v", err)
	}

	// 2. ClearUnpinned removes unpinned media while keeping pinned media.
	pinnedImg, _, err := svc.Capture(ctx, clip.CaptureInput{Kind: clip.KindImage, ImageData: samplePNG})
	if err != nil {
		t.Fatalf("capture pinnedImg: %v", err)
	}
	if _, err := svc.TogglePin(ctx, pinnedImg.ID); err != nil {
		t.Fatalf("TogglePin: %v", err)
	}
	now = now.Add(time.Minute)
	tempImg, _, err := svc.Capture(ctx, clip.CaptureInput{Kind: clip.KindImage, ImageData: samplePNG2})
	if err != nil {
		t.Fatalf("capture tempImg: %v", err)
	}
	if _, err := store.ClearUnpinned(ctx); err != nil {
		t.Fatalf("ClearUnpinned: %v", err)
	}
	if _, err := os.Stat(pinnedImg.MediaPath); err != nil {
		t.Fatalf("expected pinned media kept after ClearUnpinned: %v", err)
	}
	if _, err := os.Stat(tempImg.MediaPath); !os.IsNotExist(err) {
		t.Fatalf("expected unpinned media removed after ClearUnpinned, err=%v", err)
	}

	// 3. Prune removes evicted media while keeping retained and pinned media.
	now = now.Add(time.Minute)
	oldImg, _, err := svc.Capture(ctx, clip.CaptureInput{Kind: clip.KindImage, ImageData: samplePNG2})
	if err != nil {
		t.Fatalf("capture oldImg: %v", err)
	}
	now = now.Add(time.Minute)
	midImg, _, err := svc.Capture(ctx, clip.CaptureInput{Kind: clip.KindImage, ImageData: samplePNG3})
	if err != nil {
		t.Fatalf("capture midImg: %v", err)
	}
	now = now.Add(time.Minute)
	freshImg, _, err := svc.Capture(ctx, clip.CaptureInput{Kind: clip.KindImage, ImageData: sampleJPEG})
	if err != nil {
		t.Fatalf("capture freshImg: %v", err)
	}
	if _, err := os.Stat(oldImg.MediaPath); !os.IsNotExist(err) {
		t.Fatalf("expected pruned oldImg media removed, err=%v", err)
	}
	if _, err := os.Stat(midImg.MediaPath); err != nil {
		t.Fatalf("expected retained midImg media kept: %v", err)
	}
	if _, err := os.Stat(freshImg.MediaPath); err != nil {
		t.Fatalf("expected retained freshImg media kept: %v", err)
	}
	if _, err := os.Stat(pinnedImg.MediaPath); err != nil {
		t.Fatalf("expected pinnedImg media kept after Prune: %v", err)
	}
}
