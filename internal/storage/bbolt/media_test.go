package bbolt

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

func TestStoreConcurrentSaveMediaAndGC(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	svc := clip.NewService(clip.ServiceOptions{
		Store:  store,
		Policy: clip.RetentionPolicy{MaxItems: 50, MaxAge: 24 * time.Hour},
	})

	pinned, _, err := svc.Capture(ctx, clip.CaptureInput{Kind: clip.KindImage, ImageData: samplePNG})
	if err != nil {
		t.Fatalf("capture pinned: %v", err)
	}
	if _, err := svc.TogglePin(ctx, pinned.ID); err != nil {
		t.Fatalf("toggle pin: %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 16)

	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			payload := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, byte(i), byte(i>>8))
			if _, _, err := svc.Capture(ctx, clip.CaptureInput{Kind: clip.KindImage, ImageData: payload}); err != nil {
				errCh <- err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			if _, err := store.ClearUnpinned(ctx); err != nil {
				errCh <- err
				return
			}
			if _, err := store.Prune(ctx, clip.RetentionPolicy{MaxItems: 5, MaxAge: time.Hour}, time.Now()); err != nil {
				errCh <- err
				return
			}
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent SaveMedia/GC error: %v", err)
	}
	if _, err := os.Stat(pinned.MediaPath); err != nil {
		t.Fatalf("pinned media file lost during concurrent GC: %v", err)
	}
}

func TestStoreTombstonesPersistAndClearOnNewerSave(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	t0 := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Minute)
	t2 := t1.Add(time.Minute)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	hash := clip.ComputeHash(clip.KindText, []byte("gone"))
	if err := store.Save(ctx, clip.Clip{ID: "c1", Kind: clip.KindText, Hash: hash, Text: "gone", CreatedAt: t0, UpdatedAt: t0}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := store.DeleteAt(ctx, "c1", t1); err != nil {
		t.Fatalf("DeleteAt: %v", err)
	}
	_ = store.Close()

	reopened, err := Open(dataDir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	ts, err := reopened.ListTombstones(ctx)
	if err != nil {
		t.Fatalf("ListTombstones: %v", err)
	}
	if got, ok := ts[hash]; !ok || !got.Equal(t1) {
		t.Fatalf("tombstone[%s] = %v ok=%v, want %v", hash, got, ok, t1)
	}

	if err := reopened.Save(ctx, clip.Clip{ID: "c2", Kind: clip.KindText, Hash: hash, Text: "gone", CreatedAt: t2, UpdatedAt: t2}); err != nil {
		t.Fatalf("Save newer: %v", err)
	}
	ts, err = reopened.ListTombstones(ctx)
	if err != nil {
		t.Fatalf("ListTombstones after recapture: %v", err)
	}
	if _, ok := ts[hash]; ok {
		t.Fatalf("expected tombstone cleared after saving newer Clip, got %+v", ts)
	}
}
