package clip

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

type fakeStore struct {
	items map[string]Clip
}

func newFakeStore() *fakeStore {
	return &fakeStore{items: make(map[string]Clip)}
}

func (f *fakeStore) Save(_ context.Context, c Clip) error {
	f.items[c.ID] = c
	return nil
}

func (f *fakeStore) FindByHash(_ context.Context, hash string) (Clip, bool, error) {
	for _, c := range f.items {
		if c.Hash == hash {
			return c, true, nil
		}
	}
	return Clip{}, false, nil
}

func (f *fakeStore) Get(_ context.Context, id string) (Clip, error) {
	c, ok := f.items[id]
	if !ok {
		return Clip{}, ErrNotFound
	}
	return c, nil
}

func (f *fakeStore) List(_ context.Context, filter Filter) ([]Clip, error) {
	q := strings.ToLower(strings.TrimSpace(filter.Query))
	var out []Clip
	for _, c := range f.items {
		if filter.Kind != "" && c.Kind != filter.Kind {
			continue
		}
		if q != "" && !matches(c, q) {
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

func matches(c Clip, q string) bool {
	return strings.Contains(strings.ToLower(c.Text), q) ||
		strings.Contains(strings.ToLower(c.URL), q) ||
		strings.Contains(strings.ToLower(c.FileName), q) ||
		strings.Contains(strings.ToLower(c.OCRText), q)
}

func (f *fakeStore) Delete(_ context.Context, id string) error {
	delete(f.items, id)
	return nil
}

func (f *fakeStore) ClearUnpinned(_ context.Context) (int, error) {
	var removed int
	for id, c := range f.items {
		if !c.Pinned {
			delete(f.items, id)
			removed++
		}
	}
	return removed, nil
}

func (f *fakeStore) DeleteByRange(_ context.Context, r DeleteRange, now time.Time) (int, error) {
	var removed int
	for id, c := range f.items {
		if MatchesDeleteRange(r, c.Pinned, c.UpdatedAt, now) {
			delete(f.items, id)
			removed++
		}
	}
	return removed, nil
}

func (f *fakeStore) StorageUsage(_ context.Context) (StorageStats, error) {
	var stats StorageStats
	for _, c := range f.items {
		stats.DBBytes += int64(len(c.Text))
		if c.Pinned {
			stats.PinnedCount++
		} else {
			stats.UnpinnedCount++
		}
	}
	stats.TotalBytes = stats.DBBytes + stats.MediaBytes
	return stats, nil
}

func (f *fakeStore) Prune(_ context.Context, policy RetentionPolicy, _ time.Time) (int, error) {
	if policy.MaxBytes <= 0 {
		return 0, nil
	}
	var total int64
	var unpinned []Clip
	for _, c := range f.items {
		total += int64(len(c.Text))
		if !c.Pinned {
			unpinned = append(unpinned, c)
		}
	}
	sort.Slice(unpinned, func(i, j int) bool {
		if !unpinned[i].UpdatedAt.Equal(unpinned[j].UpdatedAt) {
			return unpinned[i].UpdatedAt.Before(unpinned[j].UpdatedAt)
		}
		return unpinned[i].ID > unpinned[j].ID
	})
	var removed int
	for _, c := range unpinned {
		if total <= policy.MaxBytes {
			break
		}
		delete(f.items, c.ID)
		total -= int64(len(c.Text))
		removed++
	}
	return removed, nil
}

func (f *fakeStore) Close() error { return nil }

type fakeClipboard struct {
	text  string
	image []byte
	files []string
}

func (c *fakeClipboard) WriteText(_ context.Context, text string) error {
	c.text = text
	return nil
}

func (c *fakeClipboard) WriteImage(_ context.Context, data []byte) error {
	c.image = append([]byte(nil), data...)
	return nil
}

func (c *fakeClipboard) WriteFiles(_ context.Context, paths []string) error {
	c.files = append([]string(nil), paths...)
	return nil
}

type fakeMediaStore struct {
	blobs map[string][]byte
	saves int
}

func newFakeMediaStore() *fakeMediaStore {
	return &fakeMediaStore{blobs: make(map[string][]byte)}
}

func (m *fakeMediaStore) SaveMedia(hash string, data []byte) (string, error) {
	m.saves++
	path := "media/" + hash + ".png"
	m.blobs[path] = append([]byte(nil), data...)
	return path, nil
}

func (m *fakeMediaStore) ReadMedia(path string) ([]byte, error) {
	data, ok := m.blobs[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	return append([]byte(nil), data...), nil
}

type fakePaster struct {
	calls int
}

func (p *fakePaster) Paste(_ context.Context) error {
	p.calls++
	return nil
}

func TestCaptureSkipsSensitive(t *testing.T) {
	svc := NewService(ServiceOptions{Store: newFakeStore()})
	_, stored, err := svc.Capture(context.Background(), CaptureInput{Text: "secret-password", Sensitive: true})
	if err != nil {
		t.Fatalf("Capture error: %v", err)
	}
	if stored {
		t.Fatal("expected sensitive clip to be skipped")
	}
}

func TestCaptureClassifiesLinkAndText(t *testing.T) {
	store := newFakeStore()
	svc := NewService(ServiceOptions{Store: store})

	link, stored, err := svc.Capture(context.Background(), CaptureInput{Text: "https://example.com/path"})
	if err != nil || !stored {
		t.Fatalf("Capture link failed: stored=%v err=%v", stored, err)
	}
	if link.Kind != KindLink || link.URL != "https://example.com/path" {
		t.Fatalf("got kind=%q url=%q, want link", link.Kind, link.URL)
	}

	txt, stored, err := svc.Capture(context.Background(), CaptureInput{Text: "hello world"})
	if err != nil || !stored {
		t.Fatalf("Capture text failed: stored=%v err=%v", stored, err)
	}
	if txt.Kind != KindText {
		t.Fatalf("got kind=%q, want text", txt.Kind)
	}
}

func TestDuplicateCapturePromotesAndPreservesPinAndOCR(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	store := newFakeStore()
	svc := NewService(ServiceOptions{Store: store, Now: func() time.Time { return now }})

	first, _, err := svc.Capture(context.Background(), CaptureInput{Kind: KindImage, ImageData: []byte("png-bytes")})
	if err != nil {
		t.Fatalf("first capture: %v", err)
	}
	if _, err := svc.TogglePin(context.Background(), first.ID); err != nil {
		t.Fatalf("TogglePin: %v", err)
	}
	if _, err := svc.UpdateOCR(context.Background(), first.ID, "invoice #42"); err != nil {
		t.Fatalf("UpdateOCR: %v", err)
	}

	now = now.Add(5 * time.Minute)
	second, _, err := svc.Capture(context.Background(), CaptureInput{Kind: KindImage, ImageData: []byte("png-bytes")})
	if err != nil {
		t.Fatalf("second capture: %v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("expected promoted clip ID %q, got %q", first.ID, second.ID)
	}
	if !second.Pinned {
		t.Fatal("expected Pinned to be preserved on duplicate capture")
	}
	if second.OCRText != "invoice #42" {
		t.Fatalf("expected OCRText preserved, got %q", second.OCRText)
	}
	if !second.UpdatedAt.Equal(now) {
		t.Fatalf("expected UpdatedAt %v, got %v", now, second.UpdatedAt)
	}
}

func TestClearAndRetentionPreservePinned(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	store := newFakeStore()
	svc := NewService(ServiceOptions{
		Store:     store,
		Policy:    RetentionPolicy{MaxBytes: 16},
		PolicySet: true,
		Now:       func() time.Time { return now },
	})

	pinned, _, _ := svc.Capture(context.Background(), CaptureInput{Text: "keepme!!"})
	_, _ = svc.TogglePin(context.Background(), pinned.ID)

	now = now.Add(time.Minute)
	_, _, _ = svc.Capture(context.Background(), CaptureInput{Text: "one1"})
	now = now.Add(time.Minute)
	_, _, _ = svc.Capture(context.Background(), CaptureInput{Text: "two2"})
	now = now.Add(time.Minute)
	_, _, _ = svc.Capture(context.Background(), CaptureInput{Text: "thr3"})

	items, _ := svc.List(context.Background(), Filter{})
	if len(items) != 3 {
		t.Fatalf("expected 1 pinned + 2 unpinned = 3 items, got %d", len(items))
	}

	removed, err := svc.Clear(context.Background())
	if err != nil {
		t.Fatalf("Clear error: %v", err)
	}
	if removed != 2 {
		t.Fatalf("expected 2 unpinned removed, got %d", removed)
	}
	items, _ = svc.List(context.Background(), Filter{})
	if len(items) != 1 || items[0].ID != pinned.ID {
		t.Fatalf("expected only pinned clip to remain, got %+v", items)
	}
}

func TestSelectModes(t *testing.T) {
	cb := &fakeClipboard{}
	paster := &fakePaster{}
	svc := NewService(ServiceOptions{Store: newFakeStore(), Clipboard: cb, Paster: paster})

	c, _, _ := svc.Capture(context.Background(), CaptureInput{Text: "paste me"})

	if _, err := svc.Select(context.Background(), c.ID, SelectCopyOnly); err != nil {
		t.Fatalf("SelectCopyOnly: %v", err)
	}
	if cb.text != "paste me" || paster.calls != 0 {
		t.Fatalf("SelectCopyOnly wrote %q, paste calls=%d", cb.text, paster.calls)
	}

	if _, err := svc.Select(context.Background(), c.ID, SelectAutoPaste); err != nil {
		t.Fatalf("SelectAutoPaste: %v", err)
	}
	if cb.text != "paste me" || paster.calls != 1 {
		t.Fatalf("SelectAutoPaste wrote %q, paste calls=%d", cb.text, paster.calls)
	}
}

func TestCaptureAndSelectKindAudioWithSource(t *testing.T) {
	store := newFakeStore()
	cb := &fakeClipboard{}
	svc := NewService(ServiceOptions{Store: store, Clipboard: cb})

	first, stored, err := svc.Capture(context.Background(), CaptureInput{
		Kind:     KindAudio,
		FilePath: `C:\Music\memo.m4a`,
		FileName: "memo.m4a",
		FileSize: 2048,
		Source:   "Voice Recorder",
	})
	if err != nil || !stored {
		t.Fatalf("Capture KindAudio failed: stored=%v err=%v", stored, err)
	}
	if first.Kind != KindAudio {
		t.Fatalf("Kind = %q, want %q", first.Kind, KindAudio)
	}
	if first.Source != "Voice Recorder" {
		t.Fatalf("Source = %q, want Voice Recorder", first.Source)
	}
	if first.FilePath != `C:\Music\memo.m4a` || first.FileName != "memo.m4a" || first.FileSize != 2048 {
		t.Fatalf("unexpected audio metadata: %+v", first)
	}

	// Duplicate audio capture should deduplicate by path hash.
	dup, stored, err := svc.Capture(context.Background(), CaptureInput{
		Kind:     KindAudio,
		FilePath: `C:\Music\memo.m4a`,
		FileName: "memo.m4a",
		FileSize: 2048,
	})
	if err != nil || !stored || dup.ID != first.ID {
		t.Fatalf("expected deduplicated audio clip %q, got id=%q stored=%v err=%v", first.ID, dup.ID, stored, err)
	}

	if _, err := svc.Select(context.Background(), first.ID, SelectCopyOnly); err != nil {
		t.Fatalf("Select KindAudio: %v", err)
	}
	if len(cb.files) != 1 || cb.files[0] != `C:\Music\memo.m4a` {
		t.Fatalf("Select KindAudio wrote files=%v, want [C:\\Music\\memo.m4a]", cb.files)
	}
}

func TestDuplicateLinkTrimsSurroundingWhitespace(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	store := newFakeStore()
	cb := &fakeClipboard{}
	svc := NewService(ServiceOptions{
		Store:     store,
		Clipboard: cb,
		Now:       func() time.Time { return now },
	})

	first, stored, err := svc.Capture(context.Background(), CaptureInput{Text: "https://example.com/path"})
	if err != nil || !stored {
		t.Fatalf("first Capture: stored=%v err=%v", stored, err)
	}

	now = now.Add(time.Minute)
	second, stored, err := svc.Capture(context.Background(), CaptureInput{Text: "  https://example.com/path\n"})
	if err != nil || !stored {
		t.Fatalf("second Capture: stored=%v err=%v", stored, err)
	}
	if second.ID != first.ID {
		t.Fatalf("expected trimmed URL to deduplicate to %q, got %q", first.ID, second.ID)
	}
	if second.Kind != KindLink || second.URL != "https://example.com/path" || second.Text != "https://example.com/path" {
		t.Fatalf("unexpected Link clip: %+v", second)
	}

	items, err := svc.List(context.Background(), Filter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 deduplicated clip, got %d: %+v", len(items), items)
	}

	if _, err := svc.Select(context.Background(), second.ID, SelectCopyOnly); err != nil {
		t.Fatalf("Select: %v", err)
	}
	if cb.text != "https://example.com/path" {
		t.Fatalf("expected trimmed URL written to clipboard, got %q", cb.text)
	}
}

func TestClassifyFilePath(t *testing.T) {
	cases := []struct {
		path string
		want Kind
	}{
		{"/tmp/demo.mp4", KindVideo},
		{"C:\\Videos\\CLIP.MOV", KindVideo},
		{"/tmp/movie.mkv", KindVideo},
		{"/tmp/clip.webm", KindVideo},
		{"/tmp/old.avi", KindVideo},
		{"/tmp/show.m4v", KindVideo},
		{"/tmp/song.mp3", KindAudio},
		{"C:\\Audio\\REC.WAV", KindAudio},
		{"/tmp/voice.m4a", KindAudio},
		{"/tmp/lossless.flac", KindAudio},
		{"/tmp/track.aac", KindAudio},
		{"/tmp/note.ogg", KindAudio},
		{"/tmp/call.opus", KindAudio},
		{"/tmp/legacy.wma", KindAudio},
		{"/tmp/photo.png", KindImage},
		{"C:\\Pictures\\SHOT.JPG", KindImage},
		{"/tmp/pic.jpeg", KindImage},
		{"/tmp/anim.GIF", KindImage},
		{"/tmp/modern.webp", KindImage},
		{"/tmp/bitmap.BMP", KindImage},
		{"/tmp/vector.svg", KindImage},
		{"/tmp/apple.HEIC", KindImage},
		{"/tmp/apple.heif", KindImage},
		{"/tmp/next.avif", KindImage},
		{"/tmp/scan.TIFF", KindImage},
		{"/tmp/scan.tif", KindImage},
		{"/tmp/favicon.ICO", KindImage},
		{"/tmp/report.pdf", KindFile},
		{"/tmp/archive.zip", KindFile},
		{"/tmp/noext", KindFile},
	}
	for _, tc := range cases {
		if got := ClassifyFilePath(tc.path); got != tc.want {
			t.Errorf("ClassifyFilePath(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestImageCapturePersistsDeduplicatesAndWritesBack(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC)
	media := newFakeMediaStore()
	cb := &fakeClipboard{}
	svc := NewService(ServiceOptions{
		Store:     newFakeStore(),
		Media:     media,
		Clipboard: cb,
		Now:       func() time.Time { return now },
	})

	img := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3}
	first, stored, err := svc.Capture(ctx, CaptureInput{Kind: KindImage, ImageData: img})
	if err != nil || !stored {
		t.Fatalf("first image Capture: stored=%v err=%v", stored, err)
	}
	if first.MediaPath == "" {
		t.Fatal("expected MediaPath to be populated")
	}
	if media.saves != 1 {
		t.Fatalf("expected 1 media save, got %d", media.saves)
	}

	if _, err := svc.UpdateOCR(ctx, first.ID, "receipt text"); err != nil {
		t.Fatalf("UpdateOCR: %v", err)
	}

	now = now.Add(time.Minute)
	dup, stored, err := svc.Capture(ctx, CaptureInput{Kind: KindImage, ImageData: img})
	if err != nil || !stored {
		t.Fatalf("duplicate image Capture: stored=%v err=%v", stored, err)
	}
	if dup.ID != first.ID || dup.MediaPath != first.MediaPath || dup.OCRText != "receipt text" {
		t.Fatalf("duplicate lost metadata: first=%+v dup=%+v", first, dup)
	}
	if media.saves != 1 {
		t.Fatalf("expected duplicate image not to rewrite media, got %d saves", media.saves)
	}

	if _, err := svc.Select(ctx, dup.ID, SelectCopyOnly); err != nil {
		t.Fatalf("Select image: %v", err)
	}
	if !bytes.Equal(cb.image, img) {
		t.Fatalf("clipboard image mismatch: got %v, want %v", cb.image, img)
	}
}

func TestFileVideoAudioCaptureRefOnlyAndWriteBack(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	videoPath := filepath.Join(dir, "demo.mp4")
	audioPath := filepath.Join(dir, "song.mp3")
	filePath := filepath.Join(dir, "doc.pdf")
	for _, tc := range []struct {
		path string
		data []byte
	}{
		{videoPath, []byte("0123456789")},
		{audioPath, []byte("abcde")},
		{filePath, []byte("pdf")},
	} {
		if err := os.WriteFile(tc.path, tc.data, 0o600); err != nil {
			t.Fatalf("write %s: %v", tc.path, err)
		}
	}

	media := newFakeMediaStore()
	cb := &fakeClipboard{}
	svc := NewService(ServiceOptions{
		Store:     newFakeStore(),
		Media:     media,
		Clipboard: cb,
	})

	cases := []struct {
		kind Kind
		path string
		name string
		size int64
	}{
		{KindVideo, videoPath, "demo.mp4", 10},
		{KindAudio, audioPath, "song.mp3", 5},
		{KindFile, filePath, "doc.pdf", 3},
	}

	for _, tc := range cases {
		c, stored, err := svc.Capture(ctx, CaptureInput{Kind: tc.kind, FilePath: tc.path, FileSize: tc.size})
		if err != nil || !stored {
			t.Fatalf("Capture(%s): stored=%v err=%v", tc.kind, stored, err)
		}
		if c.Kind != tc.kind || c.FilePath != tc.path || c.FileName != tc.name || c.FileSize != tc.size {
			t.Fatalf("Capture(%s) got %+v", tc.kind, c)
		}
		if c.MediaPath != "" {
			t.Fatalf("expected ref-only storage for %s, got MediaPath=%q", tc.kind, c.MediaPath)
		}
		if _, err := svc.Select(ctx, c.ID, SelectCopyOnly); err != nil {
			t.Fatalf("Select(%s): %v", tc.kind, err)
		}
		if len(cb.files) != 1 || cb.files[0] != tc.path {
			t.Fatalf("Select(%s) wrote files %v, want [%q]", tc.kind, cb.files, tc.path)
		}
	}
	if media.saves != 0 {
		t.Fatalf("expected no media saves for file refs, got %d", media.saves)
	}
}

type osTestFileAccess struct{}

func (osTestFileAccess) ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func (osTestFileAccess) StatFile(path string) (int64, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return 0, false
	}
	return info.Size(), true
}

func TestImageFileCaptureRefOnlyReadImageOCRAndWriteBack(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 27, 5, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "poster.png")
	imgBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 9, 8, 7, 6}
	if err := os.WriteFile(imgPath, imgBytes, 0o600); err != nil {
		t.Fatalf("write %s: %v", imgPath, err)
	}

	store := newFakeStore()
	media := newFakeMediaStore()
	files := osTestFileAccess{}
	cb := &fakeClipboard{}
	ocr := &fakeOCR{text: "poster headline"}
	svc := NewService(ServiceOptions{
		Store:     store,
		Media:     media,
		Files:     files,
		Clipboard: cb,
		OCR:       ocr,
		Now:       func() time.Time { return now },
	})

	// Empty ImageData and empty FilePath must still be rejected.
	if _, stored, err := svc.Capture(ctx, CaptureInput{Kind: KindImage}); err != nil || stored {
		t.Fatalf("empty KindImage capture: stored=%v err=%v, want false, nil", stored, err)
	}

	// Historical File clip at the exact same path must remain untouched.
	hist, stored, err := svc.Capture(ctx, CaptureInput{Kind: KindFile, FilePath: imgPath, FileSize: int64(len(imgBytes))})
	if err != nil || !stored || hist.Kind != KindFile {
		t.Fatalf("historical KindFile capture: clip=%+v stored=%v err=%v", hist, stored, err)
	}

	// File-referenced Image capture exceeding 10 MiB stores metadata with no local media copy.
	const bigSize = int64(12 << 20)
	bigImgPath := filepath.Join(dir, "big-poster.png")
	bigFile, err := os.Create(bigImgPath)
	if err != nil {
		t.Fatalf("create %s: %v", bigImgPath, err)
	}
	if _, err := bigFile.Write(imgBytes); err != nil {
		_ = bigFile.Close()
		t.Fatalf("write %s: %v", bigImgPath, err)
	}
	if err := bigFile.Truncate(bigSize); err != nil {
		_ = bigFile.Close()
		t.Fatalf("truncate %s: %v", bigImgPath, err)
	}
	_ = bigFile.Close()
	c, stored, err := svc.Capture(ctx, CaptureInput{
		Kind:     KindImage,
		FilePath: bigImgPath,
		FileSize: bigSize,
	})
	if err != nil || !stored {
		t.Fatalf("file-ref KindImage capture: stored=%v err=%v", stored, err)
	}
	if c.Kind != KindImage || c.FilePath != bigImgPath || c.FileName != "big-poster.png" || c.FileSize != bigSize {
		t.Fatalf("unexpected file-ref Image clip: %+v", c)
	}
	if c.MediaPath != "" {
		t.Fatalf("expected ref-only >10 MiB Image clip (MediaPath empty), got %q", c.MediaPath)
	}
	if media.saves != 0 {
		t.Fatalf("expected 0 media saves for >10 MiB file-ref Image clip, got %d", media.saves)
	}

	// Historical KindFile clip is still intact in store.
	if stillHist, err := store.Get(ctx, hist.ID); err != nil || stillHist.Kind != KindFile {
		t.Fatalf("historical File clip altered or missing: clip=%+v err=%v", stillHist, err)
	}

	// Pin and duplicate-capture by same FilePath: deduplicates and preserves Pin & OCRText without saving media.
	if _, err := svc.TogglePin(ctx, c.ID); err != nil {
		t.Fatalf("TogglePin: %v", err)
	}
	updated, err := svc.RecognizeOCR(ctx, c.ID)
	if err != nil {
		t.Fatalf("RecognizeOCR on file-ref Image: %v", err)
	}
	if ocr.runs != 1 || !bytes.Equal(ocr.got[:len(imgBytes)], imgBytes) {
		t.Fatalf("OCR got runs=%d len=%d, want runs=1 prefix=%v", ocr.runs, len(ocr.got), imgBytes)
	}
	if updated.OCRText != "poster headline" || !updated.Pinned {
		t.Fatalf("unexpected clip after OCR: %+v", updated)
	}

	now = now.Add(time.Minute)
	dup, stored, err := svc.Capture(ctx, CaptureInput{Kind: KindImage, FilePath: bigImgPath, FileSize: bigSize})
	if err != nil || !stored {
		t.Fatalf("duplicate file-ref capture: stored=%v err=%v", stored, err)
	}
	if dup.ID != c.ID || !dup.Pinned || dup.OCRText != "poster headline" || dup.MediaPath != "" {
		t.Fatalf("duplicate file-ref lost metadata: %+v", dup)
	}
	if media.saves != 0 {
		t.Fatalf("expected 0 media saves after duplicate capture, got %d", media.saves)
	}

	// ReadImage works even when Service has nil MediaStore.
	noMediaSvc := NewService(ServiceOptions{Store: store, Files: files})
	gotBytes, err := noMediaSvc.ReadImage(dup)
	if err != nil || int64(len(gotBytes)) != bigSize || !bytes.Equal(gotBytes[:len(imgBytes)], imgBytes) {
		t.Fatalf("ReadImage(no media) got len=%d err=%v", len(gotBytes), err)
	}

	// Select prefers WriteFiles when the local file exists on disk.
	if _, err := svc.Select(ctx, dup.ID, SelectCopyOnly); err != nil {
		t.Fatalf("Select existing file-ref Image: %v", err)
	}
	if len(cb.files) != 1 || cb.files[0] != bigImgPath {
		t.Fatalf("Select wrote files=%v, want [%q]", cb.files, bigImgPath)
	}
	if len(cb.image) != 0 {
		t.Fatalf("expected WriteImage not called when file exists, got %d bytes", len(cb.image))
	}

	// Select falls back to WriteImage from cached MediaPath when the local file is missing.
	cachedBytes := []byte("cached-png-fallback")
	cachedPath, err := media.SaveMedia(dup.Hash, cachedBytes)
	if err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}
	dup.MediaPath = cachedPath
	if err := store.Save(ctx, dup); err != nil {
		t.Fatalf("store.Save: %v", err)
	}
	if err := os.Remove(bigImgPath); err != nil {
		t.Fatalf("remove %s: %v", bigImgPath, err)
	}
	cb.files = nil
	cb.image = nil
	if _, err := svc.Select(ctx, dup.ID, SelectCopyOnly); err != nil {
		t.Fatalf("Select missing file-ref Image with cached media: %v", err)
	}
	if len(cb.files) != 0 {
		t.Fatalf("expected WriteFiles not called when file missing, got %v", cb.files)
	}
	if !bytes.Equal(cb.image, cachedBytes) {
		t.Fatalf("fallback WriteImage got %q, want %q", cb.image, cachedBytes)
	}
}

type fakeOCR struct {
	text string
	err  error
	got  []byte
	runs int
}

func (f *fakeOCR) Recognize(_ context.Context, imageData []byte) (string, error) {
	f.runs++
	f.got = append([]byte(nil), imageData...)
	return f.text, f.err
}

func TestRecognizeOCRPersistsAndPreservesPinAndHandlesErrors(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	media := newFakeMediaStore()
	ocr := &fakeOCR{text: "Hello OCR\nLine 2"}
	svc := NewService(ServiceOptions{
		Store: store,
		Media: media,
		OCR:   ocr,
	})

	imgBytes := []byte("fake-png-bytes")
	c, stored, err := svc.Capture(ctx, CaptureInput{Kind: KindImage, ImageData: imgBytes})
	if err != nil || !stored {
		t.Fatalf("Capture image: stored=%v err=%v", stored, err)
	}
	if _, err := svc.TogglePin(ctx, c.ID); err != nil {
		t.Fatalf("TogglePin: %v", err)
	}

	updated, err := svc.RecognizeOCR(ctx, c.ID)
	if err != nil {
		t.Fatalf("RecognizeOCR: %v", err)
	}
	if ocr.runs != 1 || string(ocr.got) != string(imgBytes) {
		t.Fatalf("OCR received runs=%d bytes=%q, want runs=1 bytes=%q", ocr.runs, ocr.got, imgBytes)
	}
	if updated.OCRText != "Hello OCR\nLine 2" {
		t.Fatalf("updated.OCRText = %q, want %q", updated.OCRText, "Hello OCR\nLine 2")
	}
	if !updated.Pinned {
		t.Fatal("expected Pinned preserved after RecognizeOCR")
	}

	// Failing re-recognition must leave previously persisted OCRText intact.
	ocr.err = errors.New("boom")
	if _, err := svc.RecognizeOCR(ctx, c.ID); err == nil {
		t.Fatal("expected error when OCR fails")
	}
	got, err := store.Get(ctx, c.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if got.OCRText != "Hello OCR\nLine 2" {
		t.Fatalf("OCRText overwritten on failure: got %q", got.OCRText)
	}

	// Deleted clip returns ErrNotFound.
	if err := svc.Delete(ctx, c.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	ocr.err = nil
	if _, err := svc.RecognizeOCR(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RecognizeOCR(deleted) = %v, want ErrNotFound", err)
	}

	// Unconfigured OCR returns ErrNotConfigured.
	unconfigured := NewService(ServiceOptions{Store: store, Media: media})
	c2, _, _ := unconfigured.Capture(ctx, CaptureInput{Kind: KindImage, ImageData: imgBytes})
	if _, err := unconfigured.RecognizeOCR(ctx, c2.ID); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("RecognizeOCR(nil ocr) = %v, want ErrNotConfigured", err)
	}
}

func TestReadImageRejectsNonImageClipWithAccurateMessage(t *testing.T) {
	svc := NewService(ServiceOptions{Store: newFakeStore(), Media: newFakeMediaStore()})
	_, err := svc.ReadImage(Clip{Kind: KindText, Text: "hi"})
	if err == nil {
		t.Fatal("expected error reading non-image clip")
	}
	if strings.Contains(strings.ToUpper(err.Error()), "OCR") {
		t.Fatalf("ReadImage error should not say OCR-only, got %q", err.Error())
	}
}

func TestMergeSnapshotTombstonesPreventResurrectionAndAllowRecapture(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	tDel := t0.Add(time.Minute)
	tRecap := tDel.Add(time.Minute)

	hDeleted := ComputeHash(KindText, []byte("deleted"))
	hRecap := ComputeHash(KindText, []byte("recaptured"))
	hOldTS := ComputeHash(KindText, []byte("ancient"))

	remote := []Clip{
		{ID: "r1", Kind: KindText, Hash: hDeleted, Text: "deleted", CreatedAt: t0, UpdatedAt: t0},
		{ID: "r2", Kind: KindText, Hash: hRecap, Text: "recaptured", CreatedAt: t0, UpdatedAt: t0},
	}
	local := []Clip{
		{ID: "l2", Kind: KindText, Hash: hRecap, Text: "recaptured", CreatedAt: tRecap, UpdatedAt: tRecap},
	}
	localDel := map[string]time.Time{
		hDeleted: tDel,
		hRecap:   tDel,
		hOldTS:   t0.Add(-91 * 24 * time.Hour),
	}

	merged, deleted := MergeSnapshot(local, localDel, remote, nil, tRecap)
	if len(merged) != 1 || merged[0].Hash != hRecap {
		t.Fatalf("expected only recaptured clip to survive merge, got %+v", merged)
	}
	if _, ok := deleted[hDeleted]; !ok {
		t.Fatalf("expected tombstone kept for deleted clip, got %+v", deleted)
	}
	if _, ok := deleted[hRecap]; ok {
		t.Fatalf("expected stale tombstone cleared after recapture, got %+v", deleted)
	}
	if _, ok := deleted[hOldTS]; ok {
		t.Fatalf("expected >90d tombstone pruned, got %+v", deleted)
	}
}

type fakeTombstoneStore struct {
	*fakeStore
	tombstones map[string]time.Time
}

func newFakeTombstoneStore() *fakeTombstoneStore {
	return &fakeTombstoneStore{fakeStore: newFakeStore(), tombstones: make(map[string]time.Time)}
}

func (s *fakeTombstoneStore) ListTombstones(_ context.Context) (map[string]time.Time, error) {
	out := make(map[string]time.Time, len(s.tombstones))
	maps.Copy(out, s.tombstones)
	return out, nil
}

func (s *fakeTombstoneStore) PutTombstones(_ context.Context, ts map[string]time.Time) error {
	for k, v := range ts {
		if prev, ok := s.tombstones[k]; !ok || v.After(prev) {
			s.tombstones[k] = v
		}
	}
	return nil
}

func (s *fakeTombstoneStore) DeleteTombstone(_ context.Context, hash string) error {
	delete(s.tombstones, hash)
	return nil
}

type fakeSnapshotSyncer struct {
	remote        []Clip
	remoteDeleted map[string]time.Time
	pushed        []Clip
	pushedDeleted map[string]time.Time
}

func (f *fakeSnapshotSyncer) PushSnapshot(_ context.Context, clips []Clip) error {
	f.pushed = append([]Clip(nil), clips...)
	return nil
}

func (f *fakeSnapshotSyncer) PullSnapshot(_ context.Context) ([]Clip, error) {
	return append([]Clip(nil), f.remote...), nil
}

func (f *fakeSnapshotSyncer) PushSnapshotWithTombstones(_ context.Context, clips []Clip, deleted map[string]time.Time) error {
	f.pushed = append([]Clip(nil), clips...)
	f.pushedDeleted = deleted
	return nil
}

func (f *fakeSnapshotSyncer) PullSnapshotWithTombstones(_ context.Context) ([]Clip, map[string]time.Time, error) {
	return append([]Clip(nil), f.remote...), f.remoteDeleted, nil
}

func (f *fakeSnapshotSyncer) UploadMedia(_ context.Context, _ Clip, _ int64) error { return nil }

func TestServiceSyncTombstonePreventsResurrection(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	store := newFakeTombstoneStore()
	syncer := &fakeSnapshotSyncer{}
	svc := NewService(ServiceOptions{
		Store:  store,
		Syncer: syncer,
		Now:    func() time.Time { return now },
	})

	c, _, _ := svc.Capture(ctx, CaptureInput{Text: "ephemeral"})
	// Remote still holds the pre-deletion copy.
	syncer.remote = []Clip{c}

	now = now.Add(time.Minute)
	if err := svc.Delete(ctx, c.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := svc.Sync(ctx, true); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	items, _ := svc.List(ctx, Filter{})
	if len(items) != 0 {
		t.Fatalf("deleted clip was resurrected on sync: %+v", items)
	}
	if _, ok := syncer.pushedDeleted[c.Hash]; !ok {
		t.Fatalf("expected deletion tombstone pushed, got %+v", syncer.pushedDeleted)
	}
}

func TestFileBackedImageCaptureCachesUpTo10MiB(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	smallPath := filepath.Join(dir, "small.png")
	smallBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3, 4}
	if err := os.WriteFile(smallPath, smallBytes, 0o600); err != nil {
		t.Fatalf("write small.png: %v", err)
	}

	exactPath := filepath.Join(dir, "exact.png")
	exactBytes := make([]byte, DefaultMaxManualUploadBytes)
	copy(exactBytes, smallBytes)
	if err := os.WriteFile(exactPath, exactBytes, 0o600); err != nil {
		t.Fatalf("write exact.png: %v", err)
	}

	bigPath := filepath.Join(dir, "big.png")
	f, err := os.Create(bigPath)
	if err != nil {
		t.Fatalf("create big.png: %v", err)
	}
	if err := f.Truncate(DefaultMaxManualUploadBytes + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate big.png: %v", err)
	}
	_ = f.Close()

	store := newFakeStore()
	media := newFakeMediaStore()
	svc := NewService(ServiceOptions{
		Store: store,
		Media: media,
		Files: osTestFileAccess{},
	})

	// <= 10 MiB is cached into MediaPath.
	smallClip, stored, err := svc.Capture(ctx, CaptureInput{Kind: KindImage, FilePath: smallPath})
	if err != nil || !stored {
		t.Fatalf("capture small.png: stored=%v err=%v", stored, err)
	}
	if smallClip.MediaPath == "" {
		t.Fatal("expected small file-backed image cached into MediaPath")
	}
	if err := os.Remove(smallPath); err != nil {
		t.Fatalf("remove small.png: %v", err)
	}
	gotSmall, err := svc.ReadImage(smallClip)
	if err != nil || !bytes.Equal(gotSmall, smallBytes) {
		t.Fatalf("ReadImage after removing small.png: len=%d err=%v, want %d bytes", len(gotSmall), err, len(smallBytes))
	}

	// Exact 10 MiB boundary is cached.
	exactClip, stored, err := svc.Capture(ctx, CaptureInput{Kind: KindImage, FilePath: exactPath})
	if err != nil || !stored {
		t.Fatalf("capture exact.png: stored=%v err=%v", stored, err)
	}
	if exactClip.MediaPath == "" {
		t.Fatal("expected exactly 10 MiB file-backed image cached into MediaPath")
	}

	// > 10 MiB skips caching.
	bigClip, stored, err := svc.Capture(ctx, CaptureInput{Kind: KindImage, FilePath: bigPath, FileSize: DefaultMaxManualUploadBytes + 1})
	if err != nil || !stored {
		t.Fatalf("capture big.png: stored=%v err=%v", stored, err)
	}
	if bigClip.MediaPath != "" {
		t.Fatalf("expected >10 MiB file-backed image to skip caching, got MediaPath=%q", bigClip.MediaPath)
	}

	// Deduplicated existing clip missing MediaPath gets backfilled on recapture.
	dupPath := filepath.Join(dir, "dup.png")
	if err := os.WriteFile(dupPath, smallBytes, 0o600); err != nil {
		t.Fatalf("write dup.png: %v", err)
	}
	dupHash := ComputeHash(KindImage, []byte(dupPath))
	if err := store.Save(ctx, Clip{ID: "dup-existing", Kind: KindImage, Hash: dupHash, FilePath: dupPath, FileName: "dup.png"}); err != nil {
		t.Fatalf("seed dup-existing: %v", err)
	}
	dupClip, stored, err := svc.Capture(ctx, CaptureInput{Kind: KindImage, FilePath: dupPath})
	if err != nil || !stored {
		t.Fatalf("recapture dup.png: stored=%v err=%v", stored, err)
	}
	if dupClip.ID != "dup-existing" || dupClip.MediaPath == "" {
		t.Fatalf("expected deduplicated existing clip to backfill MediaPath, got %+v", dupClip)
	}
}

func TestMarkUploadedPreservesUpdatedAt(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tUpload := t0.Add(2 * time.Hour)
	store := newFakeStore()
	svc := NewService(ServiceOptions{Store: store, Now: func() time.Time { return t0 }})

	c, _, err := svc.Capture(ctx, CaptureInput{Kind: KindVideo, FilePath: "/tmp/demo.mp4", FileSize: 1024})
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if !c.UploadedAt.IsZero() {
		t.Fatalf("expected initial UploadedAt zero, got %v", c.UploadedAt)
	}

	updated, err := svc.MarkUploaded(ctx, c.ID, tUpload)
	if err != nil {
		t.Fatalf("MarkUploaded: %v", err)
	}
	if !updated.UploadedAt.Equal(tUpload) {
		t.Fatalf("UploadedAt = %v, want %v", updated.UploadedAt, tUpload)
	}
	if !updated.UpdatedAt.Equal(t0) {
		t.Fatalf("UpdatedAt mutated: got %v, want %v", updated.UpdatedAt, t0)
	}
}

func TestMergeSnapshotPreservesNewerUploadedAt(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	tOld := t0.Add(10 * time.Minute)
	tNew := t0.Add(30 * time.Minute)
	h := ComputeHash(KindVideo, []byte("/tmp/demo.mp4"))

	local := []Clip{{ID: "l1", Kind: KindVideo, Hash: h, FilePath: "/tmp/demo.mp4", CreatedAt: t0, UpdatedAt: t0, UploadedAt: tOld}}
	remote := []Clip{{ID: "r1", Kind: KindVideo, Hash: h, CreatedAt: t0, UpdatedAt: t0.Add(time.Minute), UploadedAt: tNew}}

	merged, _ := MergeSnapshot(local, nil, remote, nil, tNew)
	if len(merged) != 1 || !merged[0].UploadedAt.Equal(tNew) {
		t.Fatalf("expected newer remote UploadedAt %v preserved, got %+v", tNew, merged)
	}

	// Also when local has newer UploadedAt and remote wins UpdatedAt.
	local[0].UploadedAt = tNew
	remote[0].UploadedAt = tOld
	merged2, _ := MergeSnapshot(local, nil, remote, nil, tNew)
	if len(merged2) != 1 || !merged2[0].UploadedAt.Equal(tNew) {
		t.Fatalf("expected newer local UploadedAt %v preserved, got %+v", tNew, merged2)
	}
}
