package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type blockingAppIcon struct {
	started chan struct{}
	release chan struct{}
	done    chan struct{}
	data    []byte
}

func (b *blockingAppIcon) ExtractIcon(_ context.Context, _ string) ([]byte, error) {
	close(b.started)
	<-b.release
	defer close(b.done)
	return append([]byte(nil), b.data...), nil
}

func TestAppIconsSkipsDiskWriteWhenIncognitoOrStale(t *testing.T) {
	cacheDir := t.TempDir()
	ext := &blockingAppIcon{
		started: make(chan struct{}),
		release: make(chan struct{}),
		done:    make(chan struct{}),
		data:    []byte("\x89PNG\r\n\x1a\nfake-icon"),
	}

	var ic *appIcons
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		ic = newAppIcons(cx, ext)
		ic.cacheDir = filepath.Join(cacheDir, "appicons")
		_ = ic.iconPath("com.example.editor")
	})

	select {
	case <-ext.started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ExtractIcon to start")
	}

	// Switch into Incognito Mode while ExtractIcon is in flight.
	ic.setIncognito(true)
	close(ext.release)

	select {
	case <-ext.done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ExtractIcon goroutine to return")
	}
	app.Advance(50 * time.Millisecond)

	if _, err := os.Stat(ic.cacheDir); !os.IsNotExist(err) {
		t.Fatalf("expected appicons dir not created after entering Incognito Mode, err=%v", err)
	}
}
