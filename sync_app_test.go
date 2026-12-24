package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"gopaste/internal/domain/clip"
	"gopaste/internal/storage/bbolt"
	"gopaste/internal/sync/github"
	"gopaste/internal/ui"
)

// testGitHubServer mocks GitHub OAuth Device Flow + REST / Git Data API for headless app tests.
type testGitHubServer struct {
	mu           sync.Mutex
	server       *httptest.Server
	user         string
	repo         string
	repoExists   bool
	tokenCalls   atomic.Int32
	uploadCalls  atomic.Int32
	blobs        map[string][]byte
	trees        map[string][]map[string]any
	commits      map[string]map[string]any
	refs         map[string]string
	lastSnapRaw  []byte
	lastSnapPath string
}

func newTestGitHubServer(t *testing.T, user, repo string) *testGitHubServer {
	t.Helper()
	g := &testGitHubServer{
		user:    user,
		repo:    repo,
		blobs:   make(map[string][]byte),
		trees:   make(map[string][]map[string]any),
		commits: make(map[string]map[string]any),
		refs:    make(map[string]string),
	}
	g.server = httptest.NewServer(http.HandlerFunc(g.serveHTTP))
	t.Cleanup(g.server.Close)
	return g
}

func (g *testGitHubServer) seedSnapshot(t *testing.T, snap github.Snapshot) {
	t.Helper()
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal seed snapshot: %v", err)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.repoExists = true
	g.blobs["seed-snap-sha"] = raw
	g.trees["seed-tree"] = []map[string]any{
		{"path": "snapshot.json", "mode": "100644", "type": "blob", "sha": "seed-snap-sha"},
	}
	g.commits["seed-commit"] = map[string]any{"tree": "seed-tree", "parents": []string{}}
	g.refs["main"] = "seed-commit"
}

func (g *testGitHubServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	repoPrefix := "/repos/" + g.user + "/" + g.repo

	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/login/device/code":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"device_code":      "dev-code-1",
			"user_code":        "WXYZ-5678",
			"verification_uri": "https://github.com/login/device",
			"expires_in":       900,
			"interval":         1,
		})
	case r.Method == http.MethodPost && r.URL.Path == "/login/oauth/access_token":
		if g.tokenCalls.Add(1) == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "authorization_pending"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "gho_app_test_token", "token_type": "bearer"})
	case r.Method == http.MethodGet && r.URL.Path == "/user":
		_ = json.NewEncoder(w).Encode(map[string]any{"login": g.user})
	case r.Method == http.MethodGet && r.URL.Path == repoPrefix:
		g.mu.Lock()
		exists := g.repoExists
		g.mu.Unlock()
		if !exists {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":           g.repo,
			"full_name":      g.user + "/" + g.repo,
			"private":        true,
			"default_branch": "main",
		})
	case r.Method == http.MethodPost && r.URL.Path == "/user/repos":
		g.mu.Lock()
		g.repoExists = true
		g.refs["main"] = "init-commit"
		g.commits["init-commit"] = map[string]any{"tree": "empty", "parents": []string{}}
		g.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":           g.repo,
			"full_name":      g.user + "/" + g.repo,
			"private":        true,
			"default_branch": "main",
		})
	case r.Method == http.MethodPost && r.URL.Path == repoPrefix+"/git/blobs":
		var req struct {
			Content  string `json:"content"`
			Encoding string `json:"encoding"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		raw, _ := base64.StdEncoding.DecodeString(req.Content)
		sha := "blob-" + time.Now().Format("150405.000000000")
		g.mu.Lock()
		g.blobs[sha] = raw
		g.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": sha})
	case r.Method == http.MethodPost && r.URL.Path == repoPrefix+"/git/trees":
		var req struct {
			Tree []map[string]any `json:"tree"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		sha := "tree-latest"
		g.mu.Lock()
		g.trees[sha] = req.Tree
		for _, entry := range req.Tree {
			p, _ := entry["path"].(string)
			bsha, _ := entry["sha"].(string)
			if p == "snapshot.json" || p == "snapshot.enc" {
				g.lastSnapPath = p
				g.lastSnapRaw = append([]byte(nil), g.blobs[bsha]...)
			}
		}
		g.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": sha})
	case r.Method == http.MethodPost && r.URL.Path == repoPrefix+"/git/commits":
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		sha := "commit-latest"
		g.mu.Lock()
		g.commits[sha] = req
		g.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": sha})
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, repoPrefix+"/git/refs/heads/"):
		var req struct {
			SHA   string `json:"sha"`
			Force bool   `json:"force"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		g.mu.Lock()
		g.refs["main"] = req.SHA
		g.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"object": map[string]any{"sha": req.SHA}})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, repoPrefix+"/contents/"):
		filePath := strings.TrimPrefix(r.URL.Path, repoPrefix+"/contents/")
		g.mu.Lock()
		c := g.commits[g.refs["main"]]
		var foundSHA string
		if c != nil {
			if treeID, ok := c["tree"].(string); ok {
				for _, entry := range g.trees[treeID] {
					if entry["path"] == filePath {
						foundSHA, _ = entry["sha"].(string)
					}
				}
			}
		}
		var data []byte
		if foundSHA != "" {
			data = g.blobs[foundSHA]
		}
		g.mu.Unlock()
		if foundSHA == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"path":     filePath,
			"sha":      foundSHA,
			"encoding": "base64",
			"content":  base64.StdEncoding.EncodeToString(data),
		})
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, repoPrefix+"/contents/"):
		g.uploadCalls.Add(1)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"content": map[string]any{"path": "ok"}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func secretValue(app *nsgotest.App, account string) (string, bool) {
	for item, val := range app.Secrets.Items() {
		if item.Account == account {
			return val, true
		}
	}
	return "", false
}

func waitForCondition(t *testing.T, app *nsgotest.App, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		app.Settle()
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func makeSyncTestApp(dataDir string, gh *testGitHubServer, outApp **ui.App) func(*core.Scope) {
	return func(cx *core.Scope) {
		store, err := bbolt.Open(dataDir)
		if err != nil {
			panic(err)
		}
		cx.Cleanup(func() { _ = store.Close() })
		cb := ui.NewClipboard(cx)
		sec := ui.NewScopeSecrets(cx)
		syncer := github.NewSyncerWithConfig(sec, store, github.Config{
			OAuthBaseURL: gh.server.URL,
			APIBaseURL:   gh.server.URL,
			ClientID:     "test-client-id",
			RepoName:     gh.repo,
			PollInterval: 5 * time.Millisecond,
		})
		svc := clip.NewService(clip.ServiceOptions{
			Store:     store,
			Clipboard: cb,
			Syncer:    syncer,
			Now:       cx.WallTime,
		})
		a := ui.NewApp(svc,
			ui.WithClipboard(cb),
			ui.WithSettingsStore(store),
			ui.WithSecrets(sec),
			ui.WithSyncer(syncer),
			ui.WithSyncDebounce(30*time.Millisecond),
		)
		if outApp != nil {
			*outApp = a
		}
		a.Mount(cx)
	}
}

func TestSyncSettingsDeviceFlowCopiesCodeOpensBrowserStoresSecretAndDisconnects(t *testing.T) {
	skipIfUnsupportedTarget(t)

	gh := newTestGitHubServer(t, "alice", "gopaste-sync")
	dataDir := t.TempDir()

	app := nsgotest.StartApp(t, makeSyncTestApp(dataDir, gh, nil), desktopEnv(core.OSWindows))
	var openedURLs []string
	app.OpenURL = func(u string) bool {
		openedURLs = append(openedURLs, u)
		return true
	}

	win := openSettingsFromTray(t, app)
	if !win.Find("id:settings-sync-encryption").Props.Checked {
		t.Fatal("expected encryption switch ON by default")
	}

	// Start Device Flow connect.
	win.Press("id:settings-sync-connect")
	waitForCondition(t, app, 3*time.Second, func() bool {
		return win.Exists("id:settings-sync-disconnect")
	}, "GitHub Device Flow connection")

	if app.Clipboard != "WXYZ-5678" {
		t.Fatalf("expected 8-char user_code auto-copied to clipboard, got %q", app.Clipboard)
	}
	if len(openedURLs) != 1 || openedURLs[0] != "https://github.com/login/device" {
		t.Fatalf("expected browser opened to verification URI, got %v", openedURLs)
	}

	// Self-write echo suppression: the copied device code must NOT appear in Clip History.
	app.Advance(400 * time.Millisecond)
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	if panel.Exists("id:clip-row-0 >> text:WXYZ-5678") {
		t.Fatal("expected auto-copied device code excluded from Clip History")
	}

	// Token must live in Secrets (keychain), never in Storage.
	tok, ok := secretValue(app, github.SecretTokenKey)
	if !ok || tok != "gho_app_test_token" {
		t.Fatalf("expected token in Secrets, got tok=%q ok=%v items=%+v", tok, ok, app.Secrets.Items())
	}
	if !win.Exists("text:alice/gopaste-sync") {
		t.Fatal("expected repo row showing alice/gopaste-sync")
	}
	// Triggering connect initiates initial sync; wait until @alice is rendered.
	waitForCondition(t, app, 3*time.Second, func() bool {
		return win.Exists("text:@alice")
	}, "connected status mentioning @alice")

	// Disconnect clears secret, resets passphrase draft, and restores Connect button.
	win.Type("id:settings-sync-passphrase", "draft-secret")
	win.Press("id:settings-sync-disconnect")
	waitForCondition(t, app, 2*time.Second, func() bool {
		_, stillThere := secretValue(app, github.SecretTokenKey)
		return !stillThere && win.Exists("id:settings-sync-connect")
	}, "GitHub disconnect")
	if got := win.Find("id:settings-sync-passphrase").Text; got != "" {
		t.Fatalf("expected passphrase draft cleared on disconnect, got %q", got)
	}
}

func TestSyncNowDisconnectedOpensSettingsAndConnectedMergesRemote(t *testing.T) {
	skipIfUnsupportedTarget(t)

	t.Run("disconnected tray Sync opens Settings", func(t *testing.T) {
		gh := newTestGitHubServer(t, "alice", "gopaste-sync")
		dataDir := t.TempDir()
		app := nsgotest.StartApp(t, makeSyncTestApp(dataDir, gh, nil), desktopEnv(core.OSWindows))

		app.ClickTray("index:0", core.MouseButtonRight)
		app.ChoosePopup("Sync")
		app.Settle()

		win := app.Surface("id:settings-window")
		if !win.Exists("id:settings-sync-connect") {
			t.Fatal("expected disconnected Sync menu item to open Settings sync section")
		}
	})

	t.Run("connected SyncNow pulls remote clips and toggles plaintext mode", func(t *testing.T) {
		gh := newTestGitHubServer(t, "alice", "gopaste-sync")
		remoteTime := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
		gh.seedSnapshot(t, github.Snapshot{
			Version:   1,
			UpdatedAt: remoteTime,
			Clips: []github.SnapshotClip{
				{
					ID:        "remote-1",
					Kind:      clip.KindText,
					Hash:      clip.ComputeHash(clip.KindText, []byte("from-other-mac")),
					Text:      "from-other-mac",
					CreatedAt: remoteTime,
					UpdatedAt: remoteTime,
				},
			},
		})

		dataDir := t.TempDir()
		app := nsgotest.StartApp(
			t,
			makeSyncTestApp(dataDir, gh, nil),
			desktopEnv(core.OSWindows),
			nsgotest.Secrets(map[string]string{
				github.SecretTokenKey: "gho_preseeded",
			}),
		)

		// Wait for startup probe + pull merge to bring remote clip into local list.
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		waitForCondition(t, app, 3*time.Second, func() bool {
			return panel.Exists("id:clip-row-0 >> text:from-other-mac")
		}, "remote clip merged on startup")

		// Toggle encryption OFF in Settings and trigger manual Sync via tray menu.
		win := openSettingsFromTray(t, app)
		win.Press("id:settings-sync-encryption")
		app.Settle()
		if win.Find("id:settings-sync-encryption").Props.Checked {
			t.Fatal("expected encryption switch toggled OFF")
		}
		if win.Exists("id:settings-sync-passphrase") {
			t.Fatal("expected passphrase input hidden when encryption is OFF")
		}

		app.ClickTray("index:0", core.MouseButtonRight)
		app.ChoosePopup("Sync")
		waitForCondition(t, app, 3*time.Second, func() bool {
			gh.mu.Lock()
			defer gh.mu.Unlock()
			return gh.lastSnapPath == "snapshot.json" && bytes.Contains(gh.lastSnapRaw, []byte("from-other-mac"))
		}, "plaintext snapshot.json pushed on manual Sync")
	})
}

func TestManualUploadRejectsFileOver25MiB(t *testing.T) {
	skipIfUnsupportedTarget(t)

	gh := newTestGitHubServer(t, "alice", "gopaste-sync")
	dataDir := t.TempDir()
	srcDir := t.TempDir()
	bigPath := filepath.Join(srcDir, "huge.mp4")
	f, err := os.Create(bigPath)
	if err != nil {
		t.Fatalf("create huge.mp4: %v", err)
	}
	if err := f.Truncate(github.DefaultMaxManualUploadBytes + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate huge.mp4: %v", err)
	}
	_ = f.Close()

	app := nsgotest.StartApp(
		t,
		makeSyncTestApp(dataDir, gh, nil),
		desktopEnv(core.OSWindows),
		nsgotest.Secrets(map[string]string{
			github.SecretTokenKey: "gho_preseeded",
		}),
	)

	simulateFilesCopy(app, []string{bigPath})
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	if !panel.Exists("id:clip-row-0 >> text:huge.mp4") {
		t.Fatal("expected huge.mp4 captured as ref-only clip")
	}

	panel.Key("space")
	preview := app.Surface("id:preview-panel")
	if !preview.Exists("id:action-upload-source") {
		t.Fatal("expected Upload Source File button in preview panel for video clip")
	}
	preview.Press("id:action-upload-source")
	app.Settle()

	if !preview.Exists("id:upload-error") {
		t.Fatal("expected clear rejection message for >25 MiB file")
	}
	if msg := preview.Find("id:upload-error").Text; !strings.Contains(msg, "25 MiB") {
		t.Fatalf("unexpected upload rejection message: %q", msg)
	}
	if got := gh.uploadCalls.Load(); got != 0 {
		t.Fatalf("expected 0 HTTP upload requests for >25 MiB file, got %d", got)
	}
}

func TestSyncOfflineStartupStaysConnectedAndPassphraseIndicator(t *testing.T) {
	skipIfUnsupportedTarget(t)

	// HTTP 503 during startup probe is transient -> stay connected so Sync retries.
	offlineSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer offlineSrv.Close()

	var appInstance *ui.App
	dataDir := t.TempDir()
	makeOfflineApp := func(cx *core.Scope) {
		store, err := bbolt.Open(dataDir)
		if err != nil {
			panic(err)
		}
		cx.Cleanup(func() { _ = store.Close() })
		cb := ui.NewClipboard(cx)
		sec := ui.NewScopeSecrets(cx)
		syncer := github.NewSyncerWithConfig(sec, store, github.Config{
			OAuthBaseURL: offlineSrv.URL,
			APIBaseURL:   offlineSrv.URL,
			ClientID:     "test-client-id",
			RepoName:     "gopaste-sync",
		})
		svc := clip.NewService(clip.ServiceOptions{Store: store, Clipboard: cb, Syncer: syncer, Now: cx.WallTime})
		appInstance = ui.NewApp(svc, ui.WithClipboard(cb), ui.WithSettingsStore(store), ui.WithSecrets(sec), ui.WithSyncer(syncer))
		appInstance.Mount(cx)
	}

	app := nsgotest.StartApp(t, makeOfflineApp, desktopEnv(core.OSWindows), nsgotest.Secrets(map[string]string{
		github.SecretTokenKey:      "gho_offline",
		github.SecretPassphraseKey: "saved-pass",
	}))
	_ = appInstance

	win := openSettingsFromTray(t, app)
	waitForCondition(t, app, 2*time.Second, func() bool {
		return win.Exists("id:settings-sync-disconnect") && win.Exists("id:settings-sync-passphrase-configured")
	}, "offline startup stays connected with passphrase indicator")
}

func TestSyncUnconfiguredClientIDShowsClearError(t *testing.T) {
	skipIfUnsupportedTarget(t)

	dataDir := t.TempDir()
	makeUnconfigured := func(cx *core.Scope) {
		store, err := bbolt.Open(dataDir)
		if err != nil {
			panic(err)
		}
		cx.Cleanup(func() { _ = store.Close() })
		cb := ui.NewClipboard(cx)
		sec := ui.NewScopeSecrets(cx)
		syncer := github.NewSyncerWithConfig(sec, store, github.Config{}) // empty ClientID
		svc := clip.NewService(clip.ServiceOptions{Store: store, Clipboard: cb, Syncer: syncer, Now: cx.WallTime})
		ui.NewApp(svc, ui.WithClipboard(cb), ui.WithSettingsStore(store), ui.WithSecrets(sec), ui.WithSyncer(syncer)).Mount(cx)
	}

	app := nsgotest.StartApp(t, makeUnconfigured, desktopEnv(core.OSWindows))
	win := openSettingsFromTray(t, app)
	win.Press("id:settings-sync-connect")
	waitForCondition(t, app, 2*time.Second, func() bool {
		return win.Exists("id:settings-sync-error")
	}, "unconfigured ClientID error")
	if msg := win.Find("id:settings-sync-error").Text; !strings.Contains(msg, "GOPASTE_GITHUB_CLIENT_ID") {
		t.Fatalf("expected clear error mentioning GOPASTE_GITHUB_CLIENT_ID, got %q", msg)
	}
}

func TestSyncRetentionShrinkTriggersSyncAndEncryptionPersistsInBbolt(t *testing.T) {
	skipIfUnsupportedTarget(t)

	gh := newTestGitHubServer(t, "alice", "gopaste-sync")
	dataDir := t.TempDir()

	// Seed 3 clips in bbolt and save encryption=false, verifying persistence across restart.
	t.Run("retention shrink pushes compacted snapshot", func(t *testing.T) {
		app := nsgotest.StartApp(
			t,
			makeSyncTestApp(dataDir, gh, nil),
			desktopEnv(core.OSWindows),
			nsgotest.Secrets(map[string]string{github.SecretTokenKey: "gho_preseeded"}),
		)
		waitForCondition(t, app, 2*time.Second, func() bool {
			return openSettingsFromTray(t, app).Exists("id:settings-sync-disconnect")
		}, "connected")

		win := openSettingsFromTray(t, app)
		// Turn encryption OFF so snapshot.json is inspectable and persisted in bbolt.
		win.Press("id:settings-sync-encryption")
		app.Settle()

		for _, txt := range []string{"old-1", "old-2", "keep-3"} {
			simulateCopy(app, txt)
			app.Advance(time.Second)
		}

		// Shrink retention to MaxItems=1 -> must trigger background sync excluding old-1 and old-2.
		replaceField(win, "id:settings-max-items", "1")
		replaceField(win, "id:settings-max-days", "7")
		win.Press("id:settings-retention-save")

		waitForCondition(t, app, 3*time.Second, func() bool {
			gh.mu.Lock()
			defer gh.mu.Unlock()
			return gh.lastSnapPath == "snapshot.json" &&
				bytes.Contains(gh.lastSnapRaw, []byte("keep-3")) &&
				!bytes.Contains(gh.lastSnapRaw, []byte("old-1"))
		}, "compacted snapshot pushed after retention shrink")
	})

	t.Run("encryption toggle persists in bbolt across restart", func(t *testing.T) {
		app := nsgotest.StartApp(t, makeSyncTestApp(dataDir, gh, nil), desktopEnv(core.OSWindows))
		win := openSettingsFromTray(t, app)
		if win.Find("id:settings-sync-encryption").Props.Checked {
			t.Fatal("expected encryption OFF persisted in bbolt across restart")
		}
	})
}
