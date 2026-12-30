package bbolt

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"gopaste/internal/domain/clip"
)

func TestStoreLegacySettingsJSONLoadsDefaultCap(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	legacyJSON := `{"hot_key":"alt+v","max_items":10,"max_days":1,"retention_configured":true}`
	if err := store.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketMeta).Put(metaSettingsKey, []byte(legacyJSON))
	}); err != nil {
		t.Fatalf("seed legacy settings: %v", err)
	}

	got, found, err := store.LoadSettings(ctx)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if !found {
		t.Fatal("expected found=true")
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("Validate legacy settings: %v", err)
	}
	if capBytes := got.RetentionPolicy().MaxBytes; capBytes != clip.DefaultMaxStorageBytes {
		t.Fatalf("legacy RetentionPolicy().MaxBytes = %d, want %d", capBytes, clip.DefaultMaxStorageBytes)
	}
}

func TestStoreStorageUsageAndDeleteByRange(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	imgBytes := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, make([]byte, 2048)...)
	imgHash := clip.ComputeHash(clip.KindImage, imgBytes)
	mediaPath, err := store.SaveMedia(imgHash, imgBytes)
	if err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}

	seeds := []clip.Clip{
		{ID: "pinned-1h", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("p1")), Text: "p1", Pinned: true, CreatedAt: now.Add(-15 * time.Minute), UpdatedAt: now.Add(-15 * time.Minute)},
		{ID: "pinned-40d", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("p2")), Text: "p2", Pinned: true, CreatedAt: now.Add(-40 * 24 * time.Hour), UpdatedAt: now.Add(-40 * 24 * time.Hour)},
		{ID: "u-30m", Kind: clip.KindImage, Hash: imgHash, MediaPath: mediaPath, CreatedAt: now.Add(-30 * time.Minute), UpdatedAt: now.Add(-30 * time.Minute)},
		{ID: "u-12h", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("u2")), Text: "u2", CreatedAt: now.Add(-12 * time.Hour), UpdatedAt: now.Add(-12 * time.Hour)},
		{ID: "u-3d", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("u3")), Text: "u3", CreatedAt: now.Add(-3 * 24 * time.Hour), UpdatedAt: now.Add(-3 * 24 * time.Hour)},
		{ID: "u-15d", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("u4")), Text: "u4", CreatedAt: now.Add(-15 * 24 * time.Hour), UpdatedAt: now.Add(-15 * 24 * time.Hour)},
		{ID: "u-35d", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("u5")), Text: "u5", CreatedAt: now.Add(-35 * 24 * time.Hour), UpdatedAt: now.Add(-35 * 24 * time.Hour)},
	}
	for _, c := range seeds {
		if err := store.Save(ctx, c); err != nil {
			t.Fatalf("Save(%s): %v", c.ID, err)
		}
	}

	stats, err := store.StorageUsage(ctx)
	if err != nil {
		t.Fatalf("StorageUsage: %v", err)
	}
	dbInfo, err := os.Stat(filepath.Join(dataDir, dbFileName))
	if err != nil {
		t.Fatalf("stat db: %v", err)
	}
	if stats.DBBytes != dbInfo.Size() {
		t.Fatalf("DBBytes = %d, want %d", stats.DBBytes, dbInfo.Size())
	}
	if stats.MediaBytes != int64(len(imgBytes)) {
		t.Fatalf("MediaBytes = %d, want %d", stats.MediaBytes, len(imgBytes))
	}
	if stats.TotalBytes != stats.DBBytes+stats.MediaBytes {
		t.Fatalf("TotalBytes = %d, want %d", stats.TotalBytes, stats.DBBytes+stats.MediaBytes)
	}
	if stats.PinnedCount != 2 || stats.UnpinnedCount != 5 {
		t.Fatalf("counts = %+v, want pinned=2 unpinned=5", stats)
	}

	// Delete last hour -> deletes u-30m, GC's its media, keeps pinned-1h, writes tombstone.
	removed, err := store.DeleteByRange(ctx, clip.DeleteRangeLastHour, now)
	if err != nil || removed != 1 {
		t.Fatalf("DeleteByRange(LastHour) = %d, %v; want 1, nil", removed, err)
	}
	if _, err := os.Stat(mediaPath); !os.IsNotExist(err) {
		t.Fatalf("expected u-30m orphan media deleted, err=%v", err)
	}
	if _, err := store.Get(ctx, "pinned-1h"); err != nil {
		t.Fatalf("expected pinned-1h kept: %v", err)
	}
	ts, err := store.ListTombstones(ctx)
	if err != nil {
		t.Fatalf("ListTombstones: %v", err)
	}
	if got, ok := ts[imgHash]; !ok || !got.Equal(now) {
		t.Fatalf("expected tombstone for u-30m at %v, got %v ok=%v", now, got, ok)
	}

	// Delete last day -> deletes u-12h only.
	removed, err = store.DeleteByRange(ctx, clip.DeleteRangeLastDay, now)
	if err != nil || removed != 1 {
		t.Fatalf("DeleteByRange(LastDay) = %d, %v; want 1, nil", removed, err)
	}
	// Delete last 7 days -> deletes u-3d only.
	removed, err = store.DeleteByRange(ctx, clip.DeleteRangeLast7Days, now)
	if err != nil || removed != 1 {
		t.Fatalf("DeleteByRange(Last7Days) = %d, %v; want 1, nil", removed, err)
	}
	// Delete older than 30 days -> deletes u-35d only, keeps pinned-40d.
	removed, err = store.DeleteByRange(ctx, clip.DeleteRangeOlderThan30Days, now)
	if err != nil || removed != 1 {
		t.Fatalf("DeleteByRange(OlderThan30Days) = %d, %v; want 1, nil", removed, err)
	}
	if _, err := store.Get(ctx, "pinned-40d"); err != nil {
		t.Fatalf("expected pinned-40d kept: %v", err)
	}
	// Delete all -> removes pinned-1h, pinned-40d, u-15d.
	removed, err = store.DeleteByRange(ctx, clip.DeleteRangeAll, now)
	if err != nil || removed != 3 {
		t.Fatalf("DeleteByRange(All) = %d, %v; want 3, nil", removed, err)
	}
	left, _ := store.List(ctx, clip.Filter{})
	if len(left) != 0 {
		t.Fatalf("expected 0 clips after DeleteRangeAll, got %d", len(left))
	}
	statsAfter, err := store.StorageUsage(ctx)
	if err != nil {
		t.Fatalf("StorageUsage after delete all: %v", err)
	}
	if statsAfter.PinnedCount != 0 || statsAfter.UnpinnedCount != 0 || statsAfter.MediaBytes != 0 {
		t.Fatalf("unexpected stats after delete all: %+v", statsAfter)
	}
}

func TestStorePruneTieBreakAndSharedMedia(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	sharedData := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, make([]byte, 1024)...)
	sharedHash := clip.ComputeHash(clip.KindImage, sharedData)
	sharedPath, err := store.SaveMedia(sharedHash, sharedData)
	if err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}

	// Same UpdatedAt: ID descending means "id-b" is evicted before "id-a".
	a := clip.Clip{ID: "id-a", Kind: clip.KindImage, Hash: clip.ComputeHash(clip.KindImage, []byte("a")), MediaPath: sharedPath, CreatedAt: now, UpdatedAt: now}
	b := clip.Clip{ID: "id-b", Kind: clip.KindImage, Hash: clip.ComputeHash(clip.KindImage, []byte("b")), MediaPath: sharedPath, CreatedAt: now, UpdatedAt: now}
	if err := store.Save(ctx, a); err != nil {
		t.Fatalf("Save a: %v", err)
	}
	if err := store.Save(ctx, b); err != nil {
		t.Fatalf("Save b: %v", err)
	}

	var oneJSON int64
	_ = store.db.View(func(tx *bolt.Tx) error {
		oneJSON = int64(len(tx.Bucket(bucketClips).Get([]byte("id-a"))))
		return nil
	})
	// Cap fits exactly one JSON record + the shared media file -> evicts id-b, keeps id-a and shared media.
	removed, err := store.Prune(ctx, clip.RetentionPolicy{MaxBytes: oneJSON + int64(len(sharedData))}, now)
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := store.Get(ctx, "id-a"); err != nil {
		t.Fatalf("expected id-a kept (tie-break ID desc evicts id-b first): %v", err)
	}
	if _, err := os.Stat(sharedPath); err != nil {
		t.Fatalf("expected shared media kept while id-a references it: %v", err)
	}
}

func TestStoreCompactionAfterBulkDelete(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	// Insert ~3 MiB of text Clips so gopaste.db grows substantially above 1 MiB.
	chunk := strings.Repeat("A", 32<<10)
	for i := range 96 {
		text := fmt.Sprintf("bulk-%03d-%s", i, chunk)
		c := clip.Clip{
			ID:        fmt.Sprintf("bulk-%03d", i),
			Kind:      clip.KindText,
			Hash:      clip.ComputeHash(clip.KindText, []byte(text)),
			Text:      text,
			CreatedAt: now.Add(time.Duration(i) * time.Second),
			UpdatedAt: now.Add(time.Duration(i) * time.Second),
		}
		if err := store.Save(ctx, c); err != nil {
			t.Fatalf("Save(%d): %v", i, err)
		}
	}
	// Save one pinned Clip that must survive compaction intact.
	pinned := clip.Clip{
		ID:        "survive-pin",
		Kind:      clip.KindText,
		Hash:      clip.ComputeHash(clip.KindText, []byte("keep-after-compact")),
		Text:      "keep-after-compact",
		Pinned:    true,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.Save(ctx, pinned); err != nil {
		t.Fatalf("Save pinned: %v", err)
	}

	before, err := store.StorageUsage(ctx)
	if err != nil {
		t.Fatalf("StorageUsage before: %v", err)
	}
	if before.DBBytes < 2<<20 {
		t.Fatalf("expected DB grown >= 2 MiB before bulk delete, got %d", before.DBBytes)
	}

	removed, err := store.DeleteByRange(ctx, clip.DeleteRangeLastHour, now.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("DeleteByRange: %v", err)
	}
	if removed != 96 {
		t.Fatalf("removed = %d, want 96", removed)
	}

	after, err := store.StorageUsage(ctx)
	if err != nil {
		t.Fatalf("StorageUsage after: %v", err)
	}
	if after.DBBytes >= before.DBBytes/2 {
		t.Fatalf("expected DB compacted well below half of %d bytes, got %d", before.DBBytes, after.DBBytes)
	}
	got, err := store.Get(ctx, pinned.ID)
	if err != nil || got.Text != pinned.Text {
		t.Fatalf("expected pinned clip intact after compaction, got %+v err=%v", got, err)
	}

	// Verify no leftover .compact / .bak files remain.
	for _, leftover := range []string{dbFileName + ".compact", dbFileName + ".bak"} {
		if _, err := os.Stat(filepath.Join(dataDir, leftover)); !os.IsNotExist(err) {
			t.Fatalf("expected no leftover %s after compaction, err=%v", leftover, err)
		}
	}

	// Verify reopened store stays healthy.
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reopened, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	defer func() { _ = reopened.Close() }()
	got, err = reopened.Get(ctx, pinned.ID)
	if err != nil || got.Text != pinned.Text {
		t.Fatalf("expected pinned clip after reopen, got %+v err=%v", got, err)
	}
}

func TestStorePruneCompactsSlackWhenRemovedZero(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	chunk := strings.Repeat("S", 32<<10)
	for i := range 96 {
		text := fmt.Sprintf("slack-%03d-%s", i, chunk)
		c := clip.Clip{
			ID:        fmt.Sprintf("slack-%03d", i),
			Kind:      clip.KindText,
			Hash:      clip.ComputeHash(clip.KindText, []byte(text)),
			Text:      text,
			CreatedAt: now.Add(time.Duration(i) * time.Second),
			UpdatedAt: now.Add(time.Duration(i) * time.Second),
		}
		if err := store.Save(ctx, c); err != nil {
			t.Fatalf("Save(%d): %v", i, err)
		}
	}
	pinned := clip.Clip{
		ID:        "slack-keep",
		Kind:      clip.KindText,
		Hash:      clip.ComputeHash(clip.KindText, []byte("keep")),
		Text:      "keep",
		Pinned:    true,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.Save(ctx, pinned); err != nil {
		t.Fatalf("Save pinned: %v", err)
	}

	// Remove rows directly via bbolt so the file keeps reclaimable slack.
	if err := store.db.Update(func(tx *bolt.Tx) error {
		clips := tx.Bucket(bucketClips)
		hashes := tx.Bucket(bucketHashes)
		for i := range 96 {
			id := []byte(fmt.Sprintf("slack-%03d", i))
			if raw := clips.Get(id); raw != nil {
				_ = clips.Delete(id)
			}
			text := fmt.Sprintf("slack-%03d-%s", i, chunk)
			_ = hashes.Delete([]byte(clip.ComputeHash(clip.KindText, []byte(text))))
		}
		return nil
	}); err != nil {
		t.Fatalf("raw delete: %v", err)
	}

	before, err := store.StorageUsage(ctx)
	if err != nil {
		t.Fatalf("StorageUsage before: %v", err)
	}
	if before.DBBytes < 2<<20 {
		t.Fatalf("expected uncompacted DB >= 2 MiB, got %d", before.DBBytes)
	}

	removed, err := store.Prune(ctx, clip.RetentionPolicy{MaxBytes: 512 << 10}, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if removed != 0 {
		t.Fatalf("removed = %d, want 0", removed)
	}

	after, err := store.StorageUsage(ctx)
	if err != nil {
		t.Fatalf("StorageUsage after: %v", err)
	}
	if after.DBBytes >= before.DBBytes/2 {
		t.Fatalf("expected Prune to compact slack when removed==0: before=%d after=%d", before.DBBytes, after.DBBytes)
	}
	if got, err := store.Get(ctx, pinned.ID); err != nil || got.Text != pinned.Text {
		t.Fatalf("expected pinned clip intact, got %+v err=%v", got, err)
	}
}

func TestStoreConcurrentReadWriteWithCompaction(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	store, err := Open(dataDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	keepText := "concurrent-keep"
	keepHash := clip.ComputeHash(clip.KindText, []byte(keepText))
	if err := store.Save(ctx, clip.Clip{
		ID:        "keep",
		Kind:      clip.KindText,
		Hash:      keepHash,
		Text:      keepText,
		Pinned:    true,
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		t.Fatalf("Save keep: %v", err)
	}
	if err := store.SaveSettings(ctx, clip.DefaultSettings("alt+v")); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	done := make(chan struct{})
	errCh := make(chan error, 16)
	var wg sync.WaitGroup

	// Concurrent readers + settings writer while compaction swaps s.db.
	wg.Add(3)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
				if _, err := store.Get(ctx, "keep"); err != nil {
					errCh <- fmt.Errorf("Get: %w", err)
					return
				}
				if _, ok, err := store.FindByHash(ctx, keepHash); err != nil || !ok {
					errCh <- fmt.Errorf("FindByHash: ok=%v err=%w", ok, err)
					return
				}
				if _, err := store.List(ctx, clip.Filter{}); err != nil {
					errCh <- fmt.Errorf("List: %w", err)
					return
				}
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-done:
				return
			default:
				id := fmt.Sprintf("writer-%d", i%8)
				text := fmt.Sprintf("w-%d", i)
				if err := store.Save(ctx, clip.Clip{
					ID:        id,
					Kind:      clip.KindText,
					Hash:      clip.ComputeHash(clip.KindText, []byte(text)),
					Text:      text,
					Pinned:    true,
					CreatedAt: now,
					UpdatedAt: now,
				}); err != nil {
					errCh <- fmt.Errorf("Save: %w", err)
					return
				}
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-done:
				return
			default:
				if _, _, err := store.LoadSettings(ctx); err != nil {
					errCh <- fmt.Errorf("LoadSettings: %w", err)
					return
				}
				s := clip.DefaultSettings("alt+v")
				s.PromoteOnApply = i%2 == 0
				if err := store.SaveSettings(ctx, s); err != nil {
					errCh <- fmt.Errorf("SaveSettings: %w", err)
					return
				}
			}
		}
	}()

	chunk := strings.Repeat("C", 32<<10)
	for round := range 2 {
		for i := range 64 {
			text := fmt.Sprintf("r%d-%03d-%s", round, i, chunk)
			if err := store.Save(ctx, clip.Clip{
				ID:        fmt.Sprintf("r%d-%03d", round, i),
				Kind:      clip.KindText,
				Hash:      clip.ComputeHash(clip.KindText, []byte(text)),
				Text:      text,
				CreatedAt: now.Add(time.Duration(i) * time.Second),
				UpdatedAt: now.Add(time.Duration(i) * time.Second),
			}); err != nil {
				close(done)
				wg.Wait()
				t.Fatalf("bulk Save: %v", err)
			}
		}
		if _, err := store.DeleteByRange(ctx, clip.DeleteRangeLastHour, now.Add(5*time.Minute)); err != nil {
			close(done)
			wg.Wait()
			t.Fatalf("DeleteByRange: %v", err)
		}
	}

	close(done)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}
