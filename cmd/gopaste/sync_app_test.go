package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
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

type testTreeReqEntry struct {
	Path string  `json:"path"`
	Mode string  `json:"mode"`
	Type string  `json:"type"`
	SHA  *string `json:"sha"`
}

// testGitHubServer mocks GitHub fine-grained authorization + REST / Git Data API for headless app tests.
type testGitHubServer struct {
	mu                 sync.Mutex
	server             *httptest.Server
	user               string
	repo               string
	repoExists         bool
	repoPrivate        bool
	multiRepo          bool
	extraUserRepos     []string
	unauthorized       bool
	connectGate        chan struct{}
	uploadCalls        atomic.Int32
	pushCalls          atomic.Int32
	pullCalls          atomic.Int32
	apiCalls           atomic.Int32
	nextSyncStatus     atomic.Int32
	retryAfter         string
	blobs              map[string][]byte
	trees              map[string][]map[string]any
	commits            map[string]map[string]any
	refs               map[string]string
	lastSnapRaw        []byte
	lastSnapPath       string
	lastTreePaths      []string
	lastTreeBase       string
	lastTreeReqEntries []testTreeReqEntry
	lastCommitParents  []string
	lastRefForce       bool
	blobSeq            atomic.Int64
	treeSeq            atomic.Int64
	commitSeq          atomic.Int64
	seedSeq            atomic.Int64
}

func newTestGitHubServer(t *testing.T, user, repo string) *testGitHubServer {
	t.Helper()
	g := &testGitHubServer{
		user:        user,
		repo:        repo,
		repoExists:  true,
		repoPrivate: true,
		blobs:       make(map[string][]byte),
		trees:       make(map[string][]map[string]any),
		commits:     make(map[string]map[string]any),
		refs:        make(map[string]string),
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
	seq := g.seedSeq.Add(1)
	blobID := fmt.Sprintf("seed-snap-sha-%d", seq)
	treeID := fmt.Sprintf("seed-tree-%d", seq)
	commitID := fmt.Sprintf("seed-commit-%d", seq)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.repoExists = true
	g.blobs[blobID] = raw
	g.trees[treeID] = []map[string]any{
		{"path": "snapshot.json", "mode": "100644", "type": "blob", "sha": blobID},
	}
	g.commits[commitID] = map[string]any{"tree": treeID, "parents": []string{}}
	g.refs["main"] = commitID
}

func (g *testGitHubServer) seedEncryptedSnapshot(t *testing.T, snap github.Snapshot, passphrase string) {
	t.Helper()
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal seed snapshot: %v", err)
	}
	enc, err := github.Encrypt(raw, passphrase)
	if err != nil {
		t.Fatalf("encrypt seed snapshot: %v", err)
	}
	seq := g.seedSeq.Add(1)
	blobID := fmt.Sprintf("seed-enc-sha-%d", seq)
	treeID := fmt.Sprintf("seed-enc-tree-%d", seq)
	commitID := fmt.Sprintf("seed-enc-commit-%d", seq)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.repoExists = true
	g.blobs[blobID] = enc
	g.trees[treeID] = []map[string]any{
		{"path": "snapshot.enc", "mode": "100644", "type": "blob", "sha": blobID},
	}
	g.commits[commitID] = map[string]any{"tree": treeID, "parents": []string{}}
	g.refs["main"] = commitID
}

func (g *testGitHubServer) isAncestorLocked(ancestor, descendant string) bool {
	if ancestor == "" || ancestor == descendant {
		return true
	}
	visited := make(map[string]bool)
	queue := []string{descendant}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == "" || visited[cur] {
			continue
		}
		visited[cur] = true
		c, ok := g.commits[cur]
		if !ok {
			continue
		}
		switch parents := c["parents"].(type) {
		case []string:
			for _, p := range parents {
				if p == ancestor {
					return true
				}
				if !visited[p] {
					queue = append(queue, p)
				}
			}
		case []any:
			for _, pv := range parents {
				p, _ := pv.(string)
				if p == ancestor {
					return true
				}
				if !visited[p] {
					queue = append(queue, p)
				}
			}
		}
	}
	return false
}

func (g *testGitHubServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	g.mu.Lock()
	repo := g.repo
	retryAfter := g.retryAfter
	unauthorized := g.unauthorized
	gate := g.connectGate
	g.mu.Unlock()
	if gate != nil && (r.URL.Path == "/user/repos" || strings.HasSuffix(r.URL.Path, "/git/blobs")) {
		<-gate
	}
	if unauthorized {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"message": "Bad credentials"})
		return
	}
	repoPrefix := "/repos/" + g.user + "/" + repo

	if r.URL.Path != "/user" && r.URL.Path != "/user/repos" {
		g.apiCalls.Add(1)
		if code := g.nextSyncStatus.Swap(0); code != 0 {
			if retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			w.WriteHeader(int(code))
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "API rate limit exceeded"})
			return
		}
	}

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/user":
		_ = json.NewEncoder(w).Encode(map[string]any{"login": g.user})
	case r.Method == http.MethodGet && r.URL.Path == "/user/repos":
		g.mu.Lock()
		exists := g.repoExists
		private := g.repoPrivate
		multi := g.multiRepo
		extras := append([]string(nil), g.extraUserRepos...)
		g.mu.Unlock()
		repos := []map[string]any{}
		onlyPrivate := r.URL.Query().Get("visibility") == "private"
		if exists && (!onlyPrivate || private) {
			repos = append(repos, map[string]any{
				"name":           repo,
				"full_name":      g.user + "/" + repo,
				"private":        private,
				"default_branch": "main",
			})
		}
		if multi {
			repos = append(repos, map[string]any{
				"name":           "other-repo",
				"full_name":      g.user + "/other-repo",
				"private":        true,
				"default_branch": "main",
			})
		}
		for _, extra := range extras {
			repos = append(repos, map[string]any{
				"name":           extra,
				"full_name":      g.user + "/" + extra,
				"private":        true,
				"default_branch": "main",
			})
		}
		_ = json.NewEncoder(w).Encode(repos)
	case r.Method == http.MethodGet && r.URL.Path == repoPrefix:
		g.mu.Lock()
		exists := g.repoExists
		g.mu.Unlock()
		if !exists {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":           repo,
			"full_name":      g.user + "/" + repo,
			"private":        g.repoPrivate,
			"default_branch": "main",
		})
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/repos/") && strings.HasSuffix(r.URL.Path, "/git/blobs"):
		g.mu.Lock()
		exists := g.repoExists
		multi := g.multiRepo
		g.mu.Unlock()
		mainPath := repoPrefix + "/git/blobs"
		otherPath := "/repos/" + g.user + "/other-repo/git/blobs"
		if !((exists && r.URL.Path == mainPath) || (multi && r.URL.Path == otherPath)) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var req struct {
			Content  *string `json:"content"`
			Encoding string  `json:"encoding"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Content == nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "Validation Failed"})
			return
		}
		raw, _ := base64.StdEncoding.DecodeString(*req.Content)
		sha := "blob-" + time.Now().Format("150405.000000000") + "-" + string(rune('a'+(g.blobSeq.Add(1)%26)))
		g.mu.Lock()
		g.blobs[sha] = raw
		g.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": sha})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, repoPrefix+"/git/blobs/"):
		sha := strings.TrimPrefix(r.URL.Path, repoPrefix+"/git/blobs/")
		g.mu.Lock()
		raw, ok := g.blobs[sha]
		g.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sha":      sha,
			"encoding": "base64",
			"content":  base64.StdEncoding.EncodeToString(raw),
			"size":     len(raw),
		})
	case r.Method == http.MethodPost && r.URL.Path == repoPrefix+"/git/trees":
		var req struct {
			BaseTree string             `json:"base_tree"`
			Tree     []testTreeReqEntry `json:"tree"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		sha := fmt.Sprintf("tree-%d", g.treeSeq.Add(1))
		g.mu.Lock()
		merged := make(map[string]map[string]any)
		if req.BaseTree != "" {
			baseEntries, ok := g.trees[req.BaseTree]
			if !ok {
				g.mu.Unlock()
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]any{"message": "base_tree not found"})
				return
			}
			for _, e := range baseEntries {
				p, _ := e["path"].(string)
				merged[p] = e
			}
		}
		for _, entry := range req.Tree {
			if entry.SHA == nil {
				delete(merged, entry.Path)
				continue
			}
			mode := entry.Mode
			if mode == "" {
				mode = "100644"
			}
			typ := entry.Type
			if typ == "" {
				typ = "blob"
			}
			merged[entry.Path] = map[string]any{
				"path": entry.Path,
				"mode": mode,
				"type": typ,
				"sha":  *entry.SHA,
			}
			if entry.Path == "snapshot.json" || entry.Path == "snapshot.enc" {
				g.lastSnapPath = entry.Path
				g.lastSnapRaw = append([]byte(nil), g.blobs[*entry.SHA]...)
			}
		}
		resolved := make([]map[string]any, 0, len(merged))
		paths := make([]string, 0, len(merged))
		for p, e := range merged {
			paths = append(paths, p)
			resolved = append(resolved, e)
		}
		g.trees[sha] = resolved
		g.lastTreePaths = paths
		g.lastTreeBase = req.BaseTree
		g.lastTreeReqEntries = append([]testTreeReqEntry(nil), req.Tree...)
		g.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": sha})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, repoPrefix+"/git/trees/"):
		sha := strings.TrimPrefix(r.URL.Path, repoPrefix+"/git/trees/")
		g.mu.Lock()
		entries, ok := g.trees[sha]
		g.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sha":       sha,
			"tree":      entries,
			"truncated": false,
		})
	case r.Method == http.MethodPost && r.URL.Path == repoPrefix+"/git/commits":
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		sha := fmt.Sprintf("commit-%d", g.commitSeq.Add(1))
		var parents []string
		if rawParents, ok := req["parents"].([]any); ok {
			for _, pv := range rawParents {
				if p, ok := pv.(string); ok {
					parents = append(parents, p)
				}
			}
		}
		g.mu.Lock()
		g.commits[sha] = req
		g.lastCommitParents = parents
		g.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": sha})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, repoPrefix+"/git/commits/"):
		sha := strings.TrimPrefix(r.URL.Path, repoPrefix+"/git/commits/")
		g.mu.Lock()
		c, ok := g.commits[sha]
		g.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		treeID, _ := c["tree"].(string)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sha":     sha,
			"tree":    map[string]any{"sha": treeID},
			"parents": c["parents"],
		})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, repoPrefix+"/git/refs/heads/"):
		g.pullCalls.Add(1)
		branch := strings.TrimPrefix(r.URL.Path, repoPrefix+"/git/refs/heads/")
		g.mu.Lock()
		sha, ok := g.refs[branch]
		g.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ref": "refs/heads/" + branch, "object": map[string]any{"sha": sha}})
	case r.Method == http.MethodPost && r.URL.Path == repoPrefix+"/git/refs":
		var req struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		branch := strings.TrimPrefix(req.Ref, "refs/heads/")
		g.mu.Lock()
		g.refs[branch] = req.SHA
		g.mu.Unlock()
		g.pushCalls.Add(1)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"ref": req.Ref, "object": map[string]any{"sha": req.SHA}})
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, repoPrefix+"/git/refs/heads/"):
		branch := strings.TrimPrefix(r.URL.Path, repoPrefix+"/git/refs/heads/")
		var req struct {
			SHA   string `json:"sha"`
			Force bool   `json:"force"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		g.mu.Lock()
		curHead, exists := g.refs[branch]
		g.lastRefForce = req.Force
		if exists && !req.Force && !g.isAncestorLocked(curHead, req.SHA) {
			g.mu.Unlock()
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "Update is not a fast forward"})
			return
		}
		if exists {
			g.refs[branch] = req.SHA
		}
		g.mu.Unlock()
		if !exists {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		g.pushCalls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"object": map[string]any{"sha": req.SHA}})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, repoPrefix+"/contents/"):
		g.pullCalls.Add(1)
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

func makeSyncTestApp(dataDir string, gh *testGitHubServer, outApp **ui.App, extraOpts ...ui.AppOption) func(*core.Scope) {
	return func(cx *core.Scope) {
		store, err := bbolt.Open(dataDir)
		if err != nil {
			panic(err)
		}
		cx.Cleanup(func() { _ = store.Close() })
		cb := ui.NewClipboard(cx)
		sec := ui.NewScopeSecrets(cx)
		syncer := github.NewSyncerWithConfig(sec, store, github.Config{
			APIBaseURL:   gh.server.URL,
			RepoFullName: gh.user + "/" + gh.repo,
		})
		svc := clip.NewService(clip.ServiceOptions{
			Store:     store,
			Clipboard: cb,
			Syncer:    syncer,
			Now:       cx.WallTime,
		})
		opts := []ui.AppOption{
			ui.WithDataDir(dataDir),
			ui.WithClipboard(cb),
			ui.WithDragExportDir(filepath.Join(dataDir, "drag-export")),
			ui.WithSettingsStore(store),
			ui.WithSecrets(sec),
			ui.WithSyncer(syncer),
			ui.WithSyncSchedule(30*time.Millisecond, 0, 0),
		}
		opts = append(opts, extraOpts...)
		a := ui.NewApp(svc, opts...)
		if outApp != nil {
			*outApp = a
		}
		a.Mount(cx)
	}
}

func TestSyncPATConnectSuccessDisconnectAndExpandedUI(t *testing.T) {
	skipIfUnsupportedTarget(t)

	gh := newTestGitHubServer(t, "alice", "gopaste-sync")
	// The user may own many repositories while the fine-grained token only
	// reaches one; validation must still connect to that single repository.
	gh.extraUserRepos = []string{"notes", "dotfiles"}
	dataDir := t.TempDir()
	app := nsgotest.StartApp(t, makeSyncTestApp(dataDir, gh, nil), desktopEnv(core.OSWindows))
	var openedURLs []string
	app.OpenURL = func(u string) bool {
		openedURLs = append(openedURLs, u)
		return true
	}

	win := openSettingsFromTray(t, app)
	// Disconnected: only one row with Connect button; repo/encryption hidden.
	if !win.Exists("id:settings-sync-connect") {
		t.Fatal("expected Connect GitHub button when disconnected")
	}
	if win.Exists("id:settings-sync-encryption") || win.Exists("id:settings-sync-repo") || win.Exists("id:settings-sync-auth") {
		t.Fatal("expected repo/encryption/token hidden before expanding connect flow")
	}

	win.Press("id:settings-sync-connect")
	app.Settle()
	if !win.Exists("id:settings-sync-connect-panel") {
		t.Fatal("expected expanded connect panel after pressing Connect GitHub")
	}
	if !win.Exists("id:settings-sync-auth") {
		t.Fatal("expected token field in expanded panel")
	}
	if win.Exists("id:settings-sync-row") {
		t.Fatal("expected first screen row replaced by the setup screen")
	}
	for _, id := range []string{"settings-sync-step-1", "settings-sync-step-2", "settings-sync-step-3"} {
		if !win.Exists("id:" + id) {
			t.Fatalf("expected %s in setup screen", id)
		}
	}
	if !win.Find("id:settings-sync-submit").Props.Disabled {
		t.Fatal("expected Connect button disabled while token field is empty")
	}

	win.Press("id:settings-sync-new-repo")
	win.Press("id:settings-sync-authorize")
	app.Settle()
	if len(openedURLs) != 2 {
		t.Fatalf("openedURLs = %v, want new repo + fine-grained PAT pages", openedURLs)
	}
	if !strings.Contains(openedURLs[0], "https://github.com/new?name=gopaste-sync") ||
		!strings.Contains(openedURLs[0], "visibility=private") {
		t.Fatalf("new repo URL = %q, want private repository preselected", openedURLs[0])
	}
	if !strings.Contains(openedURLs[1], "https://github.com/settings/personal-access-tokens/new?") ||
		!strings.Contains(openedURLs[1], "contents=write") ||
		!strings.Contains(openedURLs[1], "expires_in=none") {
		t.Fatalf("authorization URL = %q", openedURLs[1])
	}

	replaceField(win, "id:settings-sync-auth", "github_pat_fine_grained")
	app.Settle()
	if win.Find("id:settings-sync-submit").Props.Disabled {
		t.Fatal("expected Connect button enabled after entering token")
	}
	win.Press("id:settings-sync-submit")
	waitForCondition(t, app, 3*time.Second, func() bool {
		return win.Exists("id:settings-sync-disconnect")
	}, "GitHub PAT connection")

	if win.Exists("id:settings-sync-connect-panel") {
		t.Fatal("expected expanded panel collapsed after connection")
	}
	if !win.Exists("id:settings-sync-repo-link") || !win.Exists("text:alice/gopaste-sync") {
		t.Fatal("expected repo link showing alice/gopaste-sync")
	}
	if !win.Exists("text:Private repository") {
		t.Fatal("expected Private repository row title")
	}
	if win.Exists("id:settings-sync-repo-visibility") {
		t.Fatal("expected visibility chip removed")
	}
	if !win.Exists("id:settings-sync-encryption") {
		t.Fatal("expected encryption row after connection")
	}
	if tok, ok := secretValue(app, github.SecretTokenKey); !ok || tok != "github_pat_fine_grained" {
		t.Fatalf("expected token in Secrets, got tok=%q ok=%v", tok, ok)
	}
	beforeOpen := len(openedURLs)
	win.Press("id:settings-sync-repo-link")
	app.Settle()
	if len(openedURLs) != beforeOpen+1 || openedURLs[len(openedURLs)-1] != "https://github.com/alice/gopaste-sync" {
		t.Fatalf("repo link opened %v, want https://github.com/alice/gopaste-sync", openedURLs)
	}
	waitForCondition(t, app, 3*time.Second, func() bool {
		gh.mu.Lock()
		pushed := gh.pushCalls.Load() >= 1 && gh.lastSnapPath == "snapshot.json"
		gh.mu.Unlock()
		return pushed &&
			win.Exists("text:Synced") &&
			win.Exists("id:settings-sync-disable-row") &&
			win.Exists("text:Turn Off") &&
			!win.Exists("text:@alice")
	}, "initial sync push, status detail, and close-sync row")

	foundSuccess := false
	for _, n := range app.Notifications {
		if strings.Contains(n.Title, "GitHub connected") && strings.Contains(n.Body, "alice/gopaste-sync") {
			foundSuccess = true
			break
		}
	}
	if !foundSuccess {
		t.Fatalf("expected success notification, got %+v", app.Notifications)
	}

	// Toggle encryption ON to type draft passphrase, then disconnect clears everything.
	win.Press("id:settings-sync-encryption")
	app.Settle()
	if !win.Exists("id:settings-sync-passphrase") {
		t.Fatal("expected passphrase field after enabling encryption")
	}
	win.Type("id:settings-sync-passphrase", "draft-secret")
	win.Press("id:settings-sync-disconnect")
	waitForCondition(t, app, 2*time.Second, func() bool {
		_, stillThere := secretValue(app, github.SecretTokenKey)
		return !stillThere && win.Exists("id:settings-sync-connect")
	}, "GitHub disconnect")
}

func TestSyncConnectValidationFailureAndCancel(t *testing.T) {
	skipIfUnsupportedTarget(t)

	t.Run("multi-repo authorization rejected with notification", func(t *testing.T) {
		gh := newTestGitHubServer(t, "alice", "gopaste-sync")
		gh.multiRepo = true
		dataDir := t.TempDir()
		app := nsgotest.StartApp(t, makeSyncTestApp(dataDir, gh, nil), desktopEnv(core.OSWindows))
		win := openSettingsFromTray(t, app)
		win.Press("id:settings-sync-connect")
		app.Settle()
		replaceField(win, "id:settings-sync-auth", "github_pat_too_broad")
		win.Press("id:settings-sync-submit")
		waitForCondition(t, app, 3*time.Second, func() bool {
			return len(app.Notifications) > 0
		}, "connect failure notification")
		if win.Exists("id:settings-sync-disconnect") {
			t.Fatal("expected multi-repo authorization NOT to connect")
		}
		if !win.Exists("id:settings-sync-auth") {
			t.Fatal("expected expanded panel kept open for retry")
		}
		found := false
		for _, n := range app.Notifications {
			if strings.Contains(n.Title, "GitHub connection failed") && strings.Contains(n.Body, "multiple repositories") {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected friendly multi-repo notification, got %+v", app.Notifications)
		}
		if _, ok := secretValue(app, github.SecretTokenKey); ok {
			t.Fatal("expected rejected authorization not stored in Secrets")
		}
	})

	t.Run("public-only repository is rejected", func(t *testing.T) {
		gh := newTestGitHubServer(t, "alice", "gopaste-sync")
		gh.repoPrivate = false
		dataDir := t.TempDir()
		app := nsgotest.StartApp(t, makeSyncTestApp(dataDir, gh, nil), desktopEnv(core.OSWindows))
		win := openSettingsFromTray(t, app)
		win.Press("id:settings-sync-connect")
		app.Settle()
		replaceField(win, "id:settings-sync-auth", "github_pat_public_repo")
		win.Press("id:settings-sync-submit")
		waitForCondition(t, app, 3*time.Second, func() bool {
			for _, n := range app.Notifications {
				if strings.Contains(n.Body, "private repository") {
					return true
				}
			}
			return false
		}, "public-only repo rejection notification")
		if win.Exists("id:settings-sync-disconnect") {
			t.Fatal("expected public-only authorization to be rejected")
		}
		if _, ok := secretValue(app, github.SecretTokenKey); ok {
			t.Fatal("expected rejected authorization not stored in Secrets")
		}
	})

	t.Run("cancel collapses without notification", func(t *testing.T) {
		gh := newTestGitHubServer(t, "alice", "gopaste-sync")
		dataDir := t.TempDir()
		app := nsgotest.StartApp(t, makeSyncTestApp(dataDir, gh, nil), desktopEnv(core.OSWindows))
		win := openSettingsFromTray(t, app)
		win.Press("id:settings-sync-connect")
		app.Settle()
		win.Press("id:settings-sync-cancel")
		app.Settle()
		if win.Exists("id:settings-sync-connect-panel") {
			t.Fatal("expected connect panel collapsed after cancel")
		}
		if len(app.Notifications) != 0 {
			t.Fatalf("expected no notification on cancel, got %+v", app.Notifications)
		}
		if _, ok := secretValue(app, github.SecretTokenKey); ok {
			t.Fatal("expected no stored authorization after cancel")
		}
	})
}
func TestSyncEncryptionBoundaryTransitions(t *testing.T) {
	skipIfUnsupportedTarget(t)

	gh := newTestGitHubServer(t, "alice", "gopaste-sync")
	remoteTime := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	gh.seedSnapshot(t, github.Snapshot{
		Version:   1,
		UpdatedAt: remoteTime,
		Clips: []github.SnapshotClip{
			{
				ID:        "remote-1",
				Kind:      clip.KindText,
				Hash:      clip.ComputeHash(clip.KindText, []byte("from-other-device")),
				Text:      "from-other-device",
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

	// Wait for startup pull merge.
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	waitForCondition(t, app, 3*time.Second, func() bool {
		return panel.Exists("id:clip-row-0 >> text:from-other-device")
	}, "remote clip merged on startup")

	win := openSettingsFromTray(t, app)
	// Transition 1: Plaintext -> Encrypted.
	if win.Find("id:settings-sync-encryption").Props.Checked {
		t.Fatal("expected encryption switch initially OFF")
	}
	win.Press("id:settings-sync-encryption")
	app.Settle()
	if !win.Exists("id:settings-sync-passphrase") {
		t.Fatal("expected passphrase input shown after toggling encryption ON")
	}
	// Saving empty passphrase is rejected.
	win.Press("id:settings-sync-passphrase-save")
	app.Settle()
	if !win.Exists("id:settings-sync-error") {
		t.Fatal("expected error when saving empty passphrase")
	}

	// Saving non-empty passphrase persists in Secrets and force-rewrites remote to snapshot.enc.
	win.Type("id:settings-sync-passphrase", "my-pass-123")
	win.Press("id:settings-sync-passphrase-save")
	waitForCondition(t, app, 3*time.Second, func() bool {
		gh.mu.Lock()
		snapOK := gh.lastSnapPath == "snapshot.enc" && github.IsEncryptedEnvelope(gh.lastSnapRaw)
		gh.mu.Unlock()
		return snapOK && win.Exists("id:settings-sync-passphrase-display") && win.Exists("id:settings-sync-passphrase-reset") && !win.Exists("id:settings-sync-passphrase")
	}, "force-rewrite to snapshot.enc")

	gh.mu.Lock()
	paths := append([]string(nil), gh.lastTreePaths...)
	gh.mu.Unlock()
	for _, p := range paths {
		if p == "snapshot.json" {
			t.Fatalf("expected snapshot.json dropped after enabling encryption, tree=%v", paths)
		}
	}
	if pass, ok := secretValue(app, github.SecretPassphraseKey); !ok || pass != "my-pass-123" {
		t.Fatalf("expected passphrase in Secrets, got %q ok=%v", pass, ok)
	}

	// Transition 2: Encrypted -> Plaintext requires secondary confirm AlertDialog.
	win.Press("id:settings-sync-encryption")
	app.Settle()
	if !win.Exists("id:decrypt-confirm-dialog") {
		t.Fatal("expected decrypt-confirm-dialog when turning encryption OFF")
	}
	// Cancel keeps encryption ON and passphrase intact.
	win.Press("id:decrypt-cancel-btn")
	app.Settle()
	if !win.Find("id:settings-sync-encryption").Props.Checked {
		t.Fatal("expected encryption switch to stay ON after cancel")
	}
	if pass, ok := secretValue(app, github.SecretPassphraseKey); !ok || pass != "my-pass-123" {
		t.Fatalf("expected passphrase preserved after cancel, got %q ok=%v", pass, ok)
	}

	// Confirm rewrites remote to snapshot.json and clears passphrase from Secrets.
	win.Press("id:settings-sync-encryption")
	app.Settle()
	win.Press("id:decrypt-confirm-btn")
	waitForCondition(t, app, 3*time.Second, func() bool {
		gh.mu.Lock()
		path := gh.lastSnapPath
		raw := gh.lastSnapRaw
		gh.mu.Unlock()
		_, passLeft := secretValue(app, github.SecretPassphraseKey)
		return path == "snapshot.json" &&
			bytes.Contains(raw, []byte("from-other-device")) &&
			!passLeft &&
			!win.Find("id:settings-sync-encryption").Props.Checked
	}, "force-rewrite to plaintext snapshot.json and clear passphrase")
}

func TestSyncForgottenPassphraseBannerAndOverwriteReset(t *testing.T) {
	skipIfUnsupportedTarget(t)

	gh := newTestGitHubServer(t, "alice", "gopaste-sync")
	remoteTime := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	gh.seedEncryptedSnapshot(t, github.Snapshot{
		Version:   1,
		UpdatedAt: remoteTime,
		Clips: []github.SnapshotClip{
			{ID: "r1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("unreadable")), Text: "unreadable", CreatedAt: remoteTime, UpdatedAt: remoteTime},
		},
	}, "forgotten-pass")

	dataDir := t.TempDir()
	// Pre-seed settings with EncryptionEnabled=true and wrong passphrase.
	store, err := bbolt.Open(dataDir)
	if err != nil {
		t.Fatalf("open bbolt: %v", err)
	}
	s := clip.DefaultSettings("alt+v")
	s.SetEncryptionEnabled(true)
	if err := store.SaveSettings(t.Context(), s); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	if err := store.Save(t.Context(), clip.Clip{
		ID:        "local-keep",
		Kind:      clip.KindText,
		Hash:      clip.ComputeHash(clip.KindText, []byte("local-recovery-data")),
		Text:      "local-recovery-data",
		CreatedAt: remoteTime,
		UpdatedAt: remoteTime,
	}); err != nil {
		t.Fatalf("save local clip: %v", err)
	}
	_ = store.Close()

	app := nsgotest.StartApp(
		t,
		makeSyncTestApp(dataDir, gh, nil),
		desktopEnv(core.OSWindows),
		nsgotest.Secrets(map[string]string{
			github.SecretTokenKey:      "gho_preseeded",
			github.SecretPassphraseKey: "wrong-pass",
		}),
	)

	win := openSettingsFromTray(t, app)
	waitForCondition(t, app, 3*time.Second, func() bool {
		return win.Exists("id:settings-sync-decrypt-banner")
	}, "forgotten passphrase banner after ErrDecryptionFailed")

	// Option 1: Re-enter passphrase focuses passphrase input and PULLS/DECRYPTS
	// without overwriting remote snapshot (pushCalls must stay 0).
	win.Press("id:settings-sync-retry-passphrase")
	app.Settle()
	if win.Exists("id:settings-sync-decrypt-banner") {
		t.Fatal("expected decrypt banner cleared when clicking Re-enter Passphrase")
	}
	// Wrong passphrase leaves previous keychain secret intact and re-shows decrypt banner.
	win.Type("id:settings-sync-passphrase", "still-wrong")
	win.Press("id:settings-sync-passphrase-save")
	waitForCondition(t, app, 3*time.Second, func() bool {
		return win.Exists("id:settings-sync-decrypt-banner")
	}, "decrypt banner restored after wrong re-entered passphrase")
	if gotPass, _ := secretValue(app, github.SecretPassphraseKey); gotPass != "wrong-pass" {
		t.Fatalf("expected keychain passphrase unchanged after failed re-entry, got %q", gotPass)
	}
	if gh.pushCalls.Load() != 0 {
		t.Fatalf("expected 0 pushes after failed passphrase re-entry, got %d", gh.pushCalls.Load())
	}

	// Correct passphrase pulls and merges remote clip WITHOUT force-overwriting remote!
	win.Press("id:settings-sync-retry-passphrase")
	app.Settle()
	replaceField(win, "id:settings-sync-passphrase", "forgotten-pass")
	win.Press("id:settings-sync-passphrase-save")
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	waitForCondition(t, app, 3*time.Second, func() bool {
		return win.Exists("id:settings-sync-passphrase-display") && panel.Exists("text:unreadable") && !win.Exists("id:settings-sync-decrypt-banner")
	}, "remote clip pulled and decrypted after entering correct passphrase")
	if gh.pushCalls.Load() != 0 {
		t.Fatalf("CRITICAL: Re-enter Passphrase MUST NOT force-overwrite remote snapshot, got %d pushes", gh.pushCalls.Load())
	}
	if gotPass, _ := secretValue(app, github.SecretPassphraseKey); gotPass != "forgotten-pass" {
		t.Fatalf("expected verified passphrase persisted in keychain, got %q", gotPass)
	}

	// Now re-seed remote with a new unknown passphrase so we can also test Option 2 (overwrite reset).
	gh.seedEncryptedSnapshot(t, github.Snapshot{
		Version:   1,
		UpdatedAt: remoteTime.Add(time.Minute),
		Clips: []github.SnapshotClip{
			{ID: "r2", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("lost-again")), Text: "lost-again", CreatedAt: remoteTime.Add(time.Minute), UpdatedAt: remoteTime.Add(time.Minute)},
		},
	}, "lost-forever")
	win.Press("id:settings-sync-now")
	waitForCondition(t, app, 3*time.Second, func() bool {
		return win.Exists("id:settings-sync-decrypt-banner")
	}, "decrypt banner shown again")

	// Option 2: Reset remote with local data opens secondary confirm AlertDialog.
	win.Press("id:settings-sync-reset-remote")
	app.Settle()
	if !win.Exists("id:reset-remote-confirm-dialog") {
		t.Fatal("expected reset-remote-confirm-dialog")
	}
	// Cancel does not overwrite remote.
	win.Press("id:reset-remote-cancel-btn")
	app.Settle()
	if gh.pushCalls.Load() != 0 {
		t.Fatalf("expected 0 pushes on cancel, got %d", gh.pushCalls.Load())
	}

	// Enter new passphrase and confirm overwrite reset.
	win.Press("id:settings-sync-passphrase-reset")
	app.Settle()
	replaceField(win, "id:settings-sync-passphrase", "brand-new-pass")
	win.Press("id:settings-sync-reset-remote")
	app.Settle()
	win.Press("id:reset-remote-confirm-btn")

	waitForCondition(t, app, 3*time.Second, func() bool {
		return gh.pushCalls.Load() >= 1 && !win.Exists("id:settings-sync-decrypt-banner")
	}, "remote overwritten with local data using new passphrase")

	gh.mu.Lock()
	snapPath := gh.lastSnapPath
	snapRaw := gh.lastSnapRaw
	gh.mu.Unlock()
	if snapPath != "snapshot.enc" {
		t.Fatalf("expected snapshot.enc after reset with new passphrase, got %q", snapPath)
	}
	plain, err := github.Decrypt(snapRaw, "brand-new-pass")
	if err != nil {
		t.Fatalf("decrypt reset snapshot with new passphrase: %v", err)
	}
	if !bytes.Contains(plain, []byte("local-recovery-data")) {
		t.Fatalf("expected local-recovery-data in reset snapshot, got %s", string(plain))
	}
}

func TestFooterSyncButtonAndStatusStates(t *testing.T) {
	skipIfUnsupportedTarget(t)

	gh := newTestGitHubServer(t, "alice", "gopaste-sync")
	dataDir := t.TempDir()

	// Disconnected state: footer-sync-btn hidden, no sync status suffix beside clip-count.
	t.Run("disconnected", func(t *testing.T) {
		app := nsgotest.StartApp(t, makeSyncTestApp(dataDir, gh, nil), desktopEnv(core.OSWindows))
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")

		if panel.Exists("id:footer-sync-btn") {
			t.Fatal("expected footer-sync-btn hidden when disconnected")
		}
		if panel.Exists("id:footer-sync-status") {
			t.Fatal("expected no footer-sync-status suffix when disconnected")
		}
		// ... menu must NOT contain menu-sync.
		panel.Press("id:more-menu-btn")
		if panel.Exists("id:menu-sync") {
			t.Fatal("expected menu-sync removed from ... menu")
		}
	})

	// Connected state: sync icon button stays visible with no footer sync text.
	t.Run("connected without footer status text", func(t *testing.T) {
		app := nsgotest.StartApp(
			t,
			makeSyncTestApp(dataDir, gh, nil),
			desktopEnv(core.OSWindows),
			nsgotest.Secrets(map[string]string{github.SecretTokenKey: "gho_preseeded"}),
		)
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")

		waitForCondition(t, app, 3*time.Second, func() bool {
			return !panel.Find("id:footer-sync-btn").Props.Disabled &&
				!panel.Exists("id:footer-sync-status") &&
				!panel.Exists("id:footer-sync-error-info")
		}, "connected footer sync button enabled without text")

		// Trigger a 429 rate-limited sync: the icon button remains and no footer text appears.
		gh.mu.Lock()
		gh.retryAfter = "7"
		gh.mu.Unlock()
		gh.nextSyncStatus.Store(http.StatusTooManyRequests)
		before := gh.apiCalls.Load()
		waitForCondition(t, app, 3*time.Second, func() bool {
			if gh.apiCalls.Load() <= before {
				panel.Press("id:footer-sync-btn")
			}
			return gh.apiCalls.Load() > before
		}, "sync request completed")
		app.Settle()
		if panel.Exists("id:footer-sync-status") || panel.Exists("id:footer-sync-error-info") {
			t.Fatal("expected no footer sync text or error icon")
		}
	})
}
func TestSyncRateLimitingAndManualBypass(t *testing.T) {
	skipIfUnsupportedTarget(t)

	gh := newTestGitHubServer(t, "alice", "gopaste-sync")
	dataDir := t.TempDir()
	app := nsgotest.StartApp(
		t,
		makeSyncTestApp(dataDir, gh, nil, ui.WithSyncSchedule(1*time.Second, 5*time.Second, 2*time.Second)),
		desktopEnv(core.OSWindows),
		nsgotest.Secrets(map[string]string{github.SecretTokenKey: "gho_preseeded"}),
	)
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")

	waitForCondition(t, app, 3*time.Second, func() bool {
		return !panel.Find("id:footer-sync-btn").Props.Disabled && !panel.Exists("id:footer-sync-status")
	}, "initial connect & pull complete")

	// 1. Debounce (1s) coalesces rapid copies (each simulateCopy advances 300ms) into a single push.
	simulateCopy(app, "burst-1")
	app.Advance(200 * time.Millisecond) // 500ms after burst-1 (< 1s)
	simulateCopy(app, "burst-2")        // resets debounce to 1s; advances 300ms
	app.Advance(400 * time.Millisecond) // 700ms after burst-2 (< 1s), 1.2s after burst-1
	if got := gh.pushCalls.Load(); got != 0 {
		t.Fatalf("expected debounce to hold push, got %d pushes", got)
	}
	app.Advance(400 * time.Millisecond) // 1.1s after burst-2 (>= 1s)
	waitForCondition(t, app, 3*time.Second, func() bool {
		return gh.pushCalls.Load() == 1
	}, "first debounced push")

	// 2. Minimum interval (5s) throttles a second automatic push.
	simulateCopy(app, "throttled-3")
	app.Advance(1500 * time.Millisecond) // past 1s debounce, still inside 5s minInterval
	app.Settle()
	if got := gh.pushCalls.Load(); got != 1 {
		t.Fatalf("expected auto push throttled by minInterval, got %d pushes", got)
	}

	// 3. Manual sync button bypasses 5s minInterval immediately.
	panel.Press("id:footer-sync-btn")
	waitForCondition(t, app, 3*time.Second, func() bool {
		return gh.pushCalls.Load() == 2
	}, "manual sync bypasses minInterval")

	// 4. Rapid second manual click within 2s cooldown is ignored.
	panel.Press("id:footer-sync-btn")
	app.Advance(300 * time.Millisecond)
	app.Settle()
	if got := gh.pushCalls.Load(); got != 2 {
		t.Fatalf("expected manual cooldown to block rapid second click, got %d pushes", got)
	}

	// After cooldown elapses, manual sync runs again.
	app.Advance(2 * time.Second)
	simulateCopy(app, "after-cooldown")
	panel.Press("id:footer-sync-btn")
	waitForCondition(t, app, 3*time.Second, func() bool {
		return gh.pushCalls.Load() == 3
	}, "manual sync after cooldown")

	// 5. Server 429 Retry-After backs off automatic sync until Retry-After elapses.
	gh.mu.Lock()
	gh.retryAfter = "8"
	gh.mu.Unlock()
	gh.nextSyncStatus.Store(http.StatusTooManyRequests)
	app.Advance(2500 * time.Millisecond)
	before429 := gh.apiCalls.Load()
	panel.Press("id:footer-sync-btn")
	waitForCondition(t, app, 3*time.Second, func() bool {
		return gh.apiCalls.Load() > before429
	}, "429 rate limit error recorded")

	pushesBefore := gh.pushCalls.Load()
	simulateCopy(app, "during-backoff")
	app.Advance(5500 * time.Millisecond) // past minInterval (5s), still inside 8s Retry-After backoff
	app.Settle()
	if got := gh.pushCalls.Load(); got != pushesBefore {
		t.Fatalf("expected auto push held by Retry-After backoff, got %d > %d", got, pushesBefore)
	}
	app.Advance(3500 * time.Millisecond) // past 8s Retry-After backoff
	waitForCondition(t, app, 3*time.Second, func() bool {
		return gh.pushCalls.Load() == pushesBefore+1
	}, "auto push resumes after Retry-After backoff")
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

	t.Run("connected SyncNow pulls remote clips in default plaintext mode", func(t *testing.T) {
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

		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		waitForCondition(t, app, 3*time.Second, func() bool {
			return panel.Exists("id:clip-row-0 >> text:from-other-mac")
		}, "remote clip merged on startup")

		simulateCopy(app, "local-note")
		app.ClickTray("index:0", core.MouseButtonRight)
		app.ChoosePopup("Sync")
		waitForCondition(t, app, 3*time.Second, func() bool {
			gh.mu.Lock()
			defer gh.mu.Unlock()
			return gh.lastSnapPath == "snapshot.json" &&
				bytes.Contains(gh.lastSnapRaw, []byte("from-other-mac")) &&
				bytes.Contains(gh.lastSnapRaw, []byte("local-note"))
		}, "plaintext snapshot.json pushed on manual Sync")
	})
}

func TestManualUploadRejectsFileOver10MiB(t *testing.T) {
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

	panel.Key("down")
	panel.Key("up")
	panel.Key("space")
	preview := app.Surface("id:preview-panel")
	if preview.Exists("id:action-upload-source") {
		t.Fatal("expected Upload Source File button removed from preview panel")
	}
	preview.Key("escape")
	app.Settle()

	if !panel.Exists("id:action-upload-source") {
		t.Fatal("expected Upload Source File action in main panel detail metadata row")
	}
	panel.Press("id:action-upload-source")
	app.Settle()

	if !panel.Exists("id:upload-error") {
		t.Fatal("expected clear rejection message for >10 MiB file")
	}
	if msg := panel.Find("id:upload-error").Text; !strings.Contains(msg, "10 MiB") {
		t.Fatalf("unexpected upload rejection message: %q", msg)
	}
	if got := gh.uploadCalls.Load(); got != 0 {
		t.Fatalf("expected 0 HTTP upload requests for >10 MiB file, got %d", got)
	}
}

func TestSyncOfflineStartupStaysConnectedAndPassphraseIndicator(t *testing.T) {
	skipIfUnsupportedTarget(t)

	offlineSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer offlineSrv.Close()

	dataDir := t.TempDir()
	store, err := bbolt.Open(dataDir)
	if err != nil {
		t.Fatalf("open bbolt: %v", err)
	}
	s := clip.DefaultSettings("alt+v")
	s.SetEncryptionEnabled(true)
	if err := store.SaveSettings(t.Context(), s); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	_ = store.Close()

	makeOfflineApp := func(cx *core.Scope) {
		store, err := bbolt.Open(dataDir)
		if err != nil {
			panic(err)
		}
		cx.Cleanup(func() { _ = store.Close() })
		cb := ui.NewClipboard(cx)
		sec := ui.NewScopeSecrets(cx)
		syncer := github.NewSyncerWithConfig(sec, store, github.Config{
			APIBaseURL:   offlineSrv.URL,
			RepoFullName: "alice/gopaste-sync",
		})
		svc := clip.NewService(clip.ServiceOptions{Store: store, Clipboard: cb, Syncer: syncer, Now: cx.WallTime})
		ui.NewApp(svc, ui.WithClipboard(cb), ui.WithDragExportDir(filepath.Join(dataDir, "drag-export")), ui.WithSettingsStore(store), ui.WithSecrets(sec), ui.WithSyncer(syncer)).Mount(cx)
	}

	app := nsgotest.StartApp(t, makeOfflineApp, desktopEnv(core.OSWindows), nsgotest.Secrets(map[string]string{
		github.SecretTokenKey:      "gho_offline",
		github.SecretPassphraseKey: "saved-pass",
	}))

	win := openSettingsFromTray(t, app)
	waitForCondition(t, app, 2*time.Second, func() bool {
		return win.Exists("id:settings-sync-disconnect") && win.Exists("id:settings-sync-passphrase-display") && win.Exists("id:settings-sync-passphrase-reset")
	}, "offline startup stays connected with passphrase indicator")
}

func TestSyncRetentionShrinkTriggersSyncAndEncryptionPersistsInBbolt(t *testing.T) {
	skipIfUnsupportedTarget(t)

	gh := newTestGitHubServer(t, "alice", "gopaste-sync")
	dataDir := t.TempDir()

	t.Run("retention shrink pushes compacted snapshot and enables encryption", func(t *testing.T) {
		now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
		st, err := bbolt.Open(dataDir)
		if err != nil {
			t.Fatalf("bbolt.Open: %v", err)
		}
		oldAt := now.Add(-35 * 24 * time.Hour)
		if err := st.Save(context.Background(), clip.Clip{
			ID:        "old-1ns-id",
			Kind:      clip.KindText,
			Hash:      clip.ComputeHash(clip.KindText, []byte("old-1ns")),
			Text:      "old-1ns",
			CreatedAt: oldAt,
			UpdatedAt: oldAt,
		}); err != nil {
			_ = st.Close()
			t.Fatalf("seed old-1ns: %v", err)
		}
		_ = st.Close()

		app := nsgotest.StartApp(
			t,
			makeSyncTestApp(dataDir, gh, nil),
			desktopEnv(core.OSWindows),
			nsgotest.WallTime(now),
			nsgotest.Secrets(map[string]string{github.SecretTokenKey: "gho_preseeded"}),
		)
		waitForCondition(t, app, 2*time.Second, func() bool {
			return openSettingsFromTray(t, app).Exists("id:settings-sync-disconnect")
		}, "connected")

		simulateCopy(app, "keep-latest")

		win := openSettingsFromTray(t, app)
		// Delete older than 30 days -> must trigger background sync excluding old-1ns.
		win.Press("id:settings-delete-menu-btn")
		win.Press("id:delete-range-30d")
		win.Press("id:delete-confirm-btn")

		waitForCondition(t, app, 8*time.Second, func() bool {
			// Advance the test clock so scheduleSync's debounce and any in-flight retry fire.
			app.Advance(60 * time.Millisecond)
			app.Settle()
			gh.mu.Lock()
			snapOK := gh.lastSnapPath == "snapshot.json" &&
				bytes.Contains(gh.lastSnapRaw, []byte("keep-latest")) &&
				!bytes.Contains(gh.lastSnapRaw, []byte(`"old-1ns"`))
			gh.mu.Unlock()
			return snapOK && !win.Find("id:settings-sync-now").Props.Disabled
		}, "compacted snapshot pushed after retention shrink")

		// Drain any lingering debounce timer so sync is idle before encryption transition.
		app.Advance(100 * time.Millisecond)
		waitForCondition(t, app, 3*time.Second, func() bool {
			return !win.Find("id:settings-sync-now").Props.Disabled
		}, "sync idle before encryption transition")

		// Enable encryption and save passphrase so persistence in bbolt is verified on restart.
		win.Press("id:settings-sync-encryption")
		app.Settle()
		win.Type("id:settings-sync-passphrase", "persist-pass")
		win.Press("id:settings-sync-passphrase-save")
		waitForCondition(t, app, 8*time.Second, func() bool {
			gh.mu.Lock()
			defer gh.mu.Unlock()
			return gh.lastSnapPath == "snapshot.enc" && win.Exists("id:settings-sync-passphrase-display") && win.Exists("id:settings-sync-passphrase-reset")
		}, "snapshot.enc persisted")
	})

	t.Run("encryption toggle persists in bbolt across restart", func(t *testing.T) {
		app := nsgotest.StartApp(
			t,
			makeSyncTestApp(dataDir, gh, nil),
			desktopEnv(core.OSWindows),
			nsgotest.Secrets(map[string]string{github.SecretTokenKey: "gho_preseeded"}),
		)
		win := openSettingsFromTray(t, app)
		waitForCondition(t, app, 2*time.Second, func() bool {
			return win.Exists("id:settings-sync-encryption")
		}, "connected settings after restart")
		if !win.Find("id:settings-sync-encryption").Props.Checked {
			t.Fatal("expected encryption ON persisted in bbolt across restart")
		}
	})
}

func TestSyncConnectButtonBusyStateBlocksRepeatedPress(t *testing.T) {
	skipIfUnsupportedTarget(t)

	gh := newTestGitHubServer(t, "alice", "gopaste-sync")
	gate := make(chan struct{})
	gh.mu.Lock()
	gh.connectGate = gate
	gh.mu.Unlock()
	dataDir := t.TempDir()
	app := nsgotest.StartApp(t, makeSyncTestApp(dataDir, gh, nil), desktopEnv(core.OSWindows))
	win := openSettingsFromTray(t, app)
	win.Press("id:settings-sync-connect")
	app.Settle()
	replaceField(win, "id:settings-sync-auth", "github_pat_busy")
	win.Press("id:settings-sync-submit")
	waitForCondition(t, app, 2*time.Second, func() bool {
		return win.Find("id:settings-sync-submit").Props.Busy
	}, "Connect button enters busy state")
	if !win.Find("id:settings-sync-auth").Props.Disabled {
		t.Fatal("expected token field disabled while connecting")
	}
	// Pressing the busy button must not start a second connection.
	win.Press("id:settings-sync-submit")
	app.Settle()
	close(gate)
	waitForCondition(t, app, 3*time.Second, func() bool {
		return win.Exists("id:settings-sync-disconnect")
	}, "connection completes after gate release")
}

func TestManualUploadTimestampPerClipAndTooltip(t *testing.T) {
	skipIfUnsupportedTarget(t)

	gh := newTestGitHubServer(t, "alice", "gopaste-sync")
	dataDir := t.TempDir()
	srcDir := t.TempDir()
	videoPath := filepath.Join(srcDir, "demo.mp4")
	if err := os.WriteFile(videoPath, []byte("small-mp4-bytes"), 0o600); err != nil {
		t.Fatalf("write demo.mp4: %v", err)
	}

	t.Run("unuploaded video shows not synced yet and upload persists timestamp", func(t *testing.T) {
		app := nsgotest.StartApp(
			t,
			makeSyncTestApp(dataDir, gh, nil),
			desktopEnv(core.OSWindows),
			nsgotest.Secrets(map[string]string{
				github.SecretTokenKey: "gho_preseeded",
			}),
		)

		// Wait for initial global sync to complete so st.lastSyncedAt is populated.
		app.HotKey("alt+v")
		panel := app.Surface("id:main-panel")
		simulateCopy(app, "synced text note")
		app.Advance(2 * time.Second)
		panel.Press("id:footer-sync-btn")
		waitForCondition(t, app, 3*time.Second, func() bool {
			return gh.pushCalls.Load() >= 1
		}, "initial global snapshot sync")

		// Capture a Video clip — must NOT inherit global lastSyncedAt.
		simulateFilesCopy(app, []string{videoPath})
		app.HotKey("alt+v")
		panel = app.Surface("id:main-panel")
		if !panel.Exists("id:clip-row-0 >> text:demo.mp4") {
			t.Fatal("expected demo.mp4 at clip-row-0")
		}
		waitForCondition(t, app, 2*time.Second, func() bool {
			return panel.Exists("id:detail-meta-sync-value")
		}, "detail-meta-sync-value rendered")
		if got := panel.Find("id:detail-meta-sync-value").Text; got != "Not synced yet" {
			t.Fatalf("unuploaded video sync meta = %q, want %q", got, "Not synced yet")
		}

		// Trigger manual upload -> real per-clip UploadedAt is persisted and displayed.
		panel.Press("id:action-upload-source")
		waitForCondition(t, app, 3*time.Second, func() bool {
			return panel.Exists("id:upload-status") &&
				panel.Find("id:detail-meta-sync-value").Text == "Just now" &&
				panel.Exists("id:action-upload-source") &&
				!panel.Find("id:action-upload-source").Props.Disabled
		}, "manual upload persists UploadedAt, updates detail-meta-sync-value, and re-enables button")

		// Verify tooltip text on upload button (retry hover if an async commit replaces the button).
		tooltipQuery := `text:"Sync once; only text and images sync automatically"`
		waitForCondition(t, app, 2*time.Second, func() bool {
			if panel.Exists(tooltipQuery) {
				return true
			}
			panel.Hover("id:action-upload-source")
			app.Advance(600 * time.Millisecond)
			app.Settle()
			return panel.Exists(tooltipQuery)
		}, "upload tooltip text")
		panel.HoverOut()

		// Auto-sync text clip still shows global lastSyncedAt.
		panel.Press("id:clip-row-1")
		if got := panel.Find("id:detail-meta-sync-value").Text; got != "Just now" {
			t.Fatalf("text clip sync meta = %q, want %q", got, "Just now")
		}
	})

	// Reopen and verify persisted UploadedAt survives restart (even before any new global sync).
	t.Run("uploaded timestamp persists across restart", func(t *testing.T) {
		restarted := nsgotest.StartApp(
			t,
			makeSyncTestApp(dataDir, gh, nil),
			desktopEnv(core.OSWindows),
			nsgotest.Secrets(map[string]string{
				github.SecretTokenKey: "gho_preseeded",
			}),
		)
		restarted.HotKey("alt+v")
		rPanel := restarted.Surface("id:main-panel")
		waitForCondition(t, restarted, 2*time.Second, func() bool {
			return rPanel.Exists("id:detail-meta-sync-value")
		}, "restarted detail-meta-sync-value")
		if got := rPanel.Find("id:detail-meta-sync-value").Text; got != "Just now" {
			t.Fatalf("after restart uploaded video sync meta = %q, want %q", got, "Just now")
		}
	})
}

func TestSyncAppIncrementalCommitsNoOpSkipAndEncryptionCompaction(t *testing.T) {
	skipIfUnsupportedTarget(t)

	gh := newTestGitHubServer(t, "alice", "gopaste-sync")
	dataDir := t.TempDir()
	app := nsgotest.StartApp(
		t,
		makeSyncTestApp(dataDir, gh, nil, ui.WithSyncSchedule(200*time.Millisecond, 0, 0)),
		desktopEnv(core.OSWindows),
		nsgotest.Secrets(map[string]string{
			github.SecretTokenKey: "gho_e2e_inc",
		}),
	)

	// 1. Wait for initial connect & pull, then copy a note to trigger the initial
	// orphan compaction commit on the empty branch.
	app.HotKey("alt+v")
	panel := app.Surface("id:main-panel")
	waitForCondition(t, app, 3*time.Second, func() bool {
		return !panel.Find("id:footer-sync-btn").Props.Disabled
	}, "initial connect & pull complete")
	simulateCopy(app, "initial-note")
	app.Advance(300 * time.Millisecond)
	waitForCondition(t, app, 3*time.Second, func() bool {
		return gh.pushCalls.Load() >= 1
	}, "initial orphan snapshot push")
	gh.mu.Lock()
	if gh.lastTreeBase != "" || len(gh.lastCommitParents) != 0 || !gh.lastRefForce {
		gh.mu.Unlock()
		t.Fatalf("initial push must be orphan compact, got base_tree=%q parents=%v force=%v",
			gh.lastTreeBase, gh.lastCommitParents, gh.lastRefForce)
	}
	gh.mu.Unlock()

	// 2. Copy an image -> incremental commit (non-empty base_tree, 1 parent, force=false).
	pngBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R', 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xde}
	imgHash := clip.ComputeHash(clip.KindImage, pngBytes)
	pushesBeforeAdd := gh.pushCalls.Load()
	simulateImageCopy(app, pngBytes)
	app.Advance(300 * time.Millisecond)
	waitForCondition(t, app, 3*time.Second, func() bool {
		return gh.pushCalls.Load() == pushesBeforeAdd+1
	}, "incremental image add push")
	gh.mu.Lock()
	addBase := gh.lastTreeBase
	addParents := append([]string(nil), gh.lastCommitParents...)
	addForce := gh.lastRefForce
	gh.mu.Unlock()
	if addBase == "" || len(addParents) != 1 || addForce {
		t.Fatalf("image add expected incremental commit, got base_tree=%q parents=%v force=%v", addBase, addParents, addForce)
	}

	// 3. Consecutive no-op manual sync MUST skip push.
	panel = app.Surface("id:main-panel")
	pushesBeforeNoOp := gh.pushCalls.Load()
	pullsBeforeNoOp := gh.pullCalls.Load()
	panel.Press("id:footer-sync-btn")
	waitForCondition(t, app, 3*time.Second, func() bool {
		return gh.pullCalls.Load() > pullsBeforeNoOp && !panel.Find("id:footer-sync-btn").Props.Disabled
	}, "no-op manual sync completes")
	app.Settle()
	if got := gh.pushCalls.Load(); got != pushesBeforeNoOp {
		t.Fatalf("expected no-op sync to skip push, got pushCalls=%d want=%d", got, pushesBeforeNoOp)
	}

	// 4. Delete the image clip -> incremental delete commit with sha:null entry.
	pushesBeforeDel := gh.pushCalls.Load()
	panel.Press("id:clip-row-0")
	app.Settle()
	panel.Press("id:delete-btn")
	app.Advance(300 * time.Millisecond)
	waitForCondition(t, app, 3*time.Second, func() bool {
		return gh.pushCalls.Load() == pushesBeforeDel+1
	}, "incremental image delete push")
	gh.mu.Lock()
	delBase := gh.lastTreeBase
	delParents := append([]string(nil), gh.lastCommitParents...)
	delForce := gh.lastRefForce
	delEntries := append([]testTreeReqEntry(nil), gh.lastTreeReqEntries...)
	delPaths := append([]string(nil), gh.lastTreePaths...)
	gh.mu.Unlock()
	if delBase == "" || len(delParents) != 1 || delForce {
		t.Fatalf("image delete expected incremental commit, got base_tree=%q parents=%v force=%v", delBase, delParents, delForce)
	}
	var sawNullDel bool
	for _, e := range delEntries {
		if strings.HasPrefix(e.Path, "media/"+imgHash) && e.SHA == nil {
			sawNullDel = true
		}
	}
	if !sawNullDel {
		t.Fatalf("expected sha:null deletion entry for media/%s*, got entries=%+v", imgHash, delEntries)
	}
	for _, p := range delPaths {
		if strings.HasPrefix(p, "media/"+imgHash) {
			t.Fatalf("expected deleted image removed from resulting tree, got paths=%v", delPaths)
		}
	}

	// 5. Toggle encryption ON and save passphrase -> immediate orphan compaction commit.
	// Drain any lingering 200ms debounce timer from deleteClip before starting the transition.
	app.Advance(250 * time.Millisecond)
	win := openSettingsFromTray(t, app)
	waitForCondition(t, app, 3*time.Second, func() bool {
		return !win.Find("id:settings-sync-now").Props.Disabled && !win.Find("id:settings-sync-encryption").Props.Disabled
	}, "sync idle before toggling encryption")
	win.Press("id:settings-sync-encryption")
	app.Settle()
	win.Type("id:settings-sync-passphrase", "compact-pass-99")
	win.Press("id:settings-sync-passphrase-save")
	waitForCondition(t, app, 3*time.Second, func() bool {
		gh.mu.Lock()
		defer gh.mu.Unlock()
		return gh.lastSnapPath == "snapshot.enc" && github.IsEncryptedEnvelope(gh.lastSnapRaw)
	}, "encryption toggle orphan compaction push")
	gh.mu.Lock()
	encBase := gh.lastTreeBase
	encParents := append([]string(nil), gh.lastCommitParents...)
	encForce := gh.lastRefForce
	gh.mu.Unlock()
	if encBase != "" || len(encParents) != 0 || !encForce {
		t.Fatalf("encryption toggle expected orphan compaction, got base_tree=%q parents=%v force=%v", encBase, encParents, encForce)
	}
}
