package github

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"gopaste/internal/domain/clip"
)

type memSecrets struct {
	mu   sync.Mutex
	data map[string]string
}

func newMemSecrets() *memSecrets {
	return &memSecrets{data: make(map[string]string)}
}

func (m *memSecrets) Get(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.data[key], nil
}

func (m *memSecrets) Set(_ context.Context, key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = value
	return nil
}

func (m *memSecrets) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, key)
	return nil
}

type memMedia struct {
	mu        sync.Mutex
	files     map[string][]byte
	dir       string
	readCalls int
}

func newMemMedia(t *testing.T) *memMedia {
	t.Helper()
	return &memMedia{
		files: make(map[string][]byte),
		dir:   t.TempDir(),
	}
}

func (m *memMedia) ReadCalls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readCalls
}

func (m *memMedia) ResetReadCalls() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.readCalls = 0
}

func (m *memMedia) DeleteMedia(path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.files, path)
	_ = os.Remove(path)
}

func (m *memMedia) SaveMedia(hash string, data []byte) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ext := ".png"
	p := filepath.Join(m.dir, hash+ext)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return "", err
	}
	m.files[p] = append([]byte(nil), data...)
	return p, nil
}

func (m *memMedia) ReadMedia(path string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.readCalls++
	if data, ok := m.files[path]; ok {
		return append([]byte(nil), data...), nil
	}
	return os.ReadFile(path)
}

func (m *memMedia) FindMedia(hash string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := filepath.Join(m.dir, hash+".png")
	if info, err := os.Stat(p); err == nil && !info.IsDir() {
		return p, true
	}
	return "", false
}

// fakeGitHub implements the subset of GitHub REST / Git Data API used by Syncer.
type fakeGitHub struct {
	mu                sync.Mutex
	server            *httptest.Server
	owner             string
	repoName          string
	repoExists        bool
	repoPrivate       bool
	blobs             map[string][]byte
	trees             map[string][]fakeTreeEntry
	commits           map[string]fakeCommit
	refs              map[string]string
	lastTreeReq       fakeTreeRequest
	lastCommitReq     fakeCommit
	lastRefPatch      fakeRefPatch
	uploads           map[string][]byte
	uploadCalls       int
	repoGetCalls      int
	blobCreateCalls   int
	blobGetCalls      int
	treeCreateCalls   int
	commitCreateCalls int
	refPatchCalls     int
	contentGetCalls   int
	enc404Calls       int
	omitLargeBody     bool // simulate GitHub Contents API omitting content > 1 MiB
}

type fakeTreeEntry struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
	SHA  string `json:"sha"`
}

type fakeTreeReqEntry struct {
	Path string  `json:"path"`
	Mode string  `json:"mode"`
	Type string  `json:"type"`
	SHA  *string `json:"sha"`
}

type fakeTreeRequest struct {
	BaseTree string             `json:"base_tree"`
	Tree     []fakeTreeReqEntry `json:"tree"`
}

type fakeCommit struct {
	Message string   `json:"message"`
	Tree    string   `json:"tree"`
	Parents []string `json:"parents"`
}

type fakeRefPatch struct {
	SHA   string `json:"sha"`
	Force bool   `json:"force"`
}

func newFakeGitHub(t *testing.T, owner, repoName string) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{
		owner:       owner,
		repoName:    repoName,
		repoExists:  true,
		repoPrivate: true,
		blobs:       make(map[string][]byte),
		trees:       make(map[string][]fakeTreeEntry),
		commits:     make(map[string]fakeCommit),
		refs:        make(map[string]string),
		uploads:     make(map[string][]byte),
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.serveHTTP))
	t.Cleanup(f.server.Close)
	return f
}

func shaOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:40]
}

func (f *fakeGitHub) currentFilesLocked(branch string) map[string]fakeTreeEntry {
	out := make(map[string]fakeTreeEntry)
	commitSHA := f.refs[branch]
	if commitSHA == "" {
		return out
	}
	c, ok := f.commits[commitSHA]
	if !ok {
		return out
	}
	for _, entry := range f.trees[c.Tree] {
		out[entry.Path] = entry
	}
	return out
}

func (f *fakeGitHub) isAncestorLocked(ancestor, descendant string) bool {
	if ancestor == "" {
		return true
	}
	if ancestor == descendant {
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
		c, ok := f.commits[cur]
		if !ok {
			continue
		}
		for _, p := range c.Parents {
			if p == ancestor {
				return true
			}
			if !visited[p] {
				queue = append(queue, p)
			}
		}
	}
	return false
}

func (f *fakeGitHub) serveHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") || strings.TrimPrefix(auth, "Bearer ") == "" {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"message": "Bad credentials"})
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	repoPrefix := fmt.Sprintf("/repos/%s/%s", f.owner, f.repoName)

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/user":
		_ = json.NewEncoder(w).Encode(map[string]any{"login": f.owner})

	case r.Method == http.MethodGet && r.URL.Path == "/user/repos":
		repos := []map[string]any{}
		if f.repoExists {
			repos = append(repos, map[string]any{
				"name":           f.repoName,
				"full_name":      f.owner + "/" + f.repoName,
				"private":        f.repoPrivate,
				"default_branch": "main",
			})
		}
		_ = json.NewEncoder(w).Encode(repos)

	case r.Method == http.MethodGet && r.URL.Path == repoPrefix:
		f.repoGetCalls++
		if !f.repoExists {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":           f.repoName,
			"full_name":      f.owner + "/" + f.repoName,
			"private":        f.repoPrivate,
			"default_branch": "main",
		})

	case r.Method == http.MethodPost && r.URL.Path == repoPrefix+"/git/blobs":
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
		var raw []byte
		if req.Encoding == "base64" {
			var err error
			raw, err = base64.StdEncoding.DecodeString(*req.Content)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		} else {
			raw = []byte(*req.Content)
		}
		sha := shaOf(raw)
		f.blobs[sha] = raw
		f.blobCreateCalls++
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": sha})

	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, repoPrefix+"/git/blobs/"):
		f.blobGetCalls++
		sha := strings.TrimPrefix(r.URL.Path, repoPrefix+"/git/blobs/")
		raw, ok := f.blobs[sha]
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
		f.treeCreateCalls++
		var req fakeTreeRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.lastTreeReq = req
		merged := make(map[string]fakeTreeEntry)
		if req.BaseTree != "" {
			baseEntries, ok := f.trees[req.BaseTree]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]any{"message": "base_tree not found"})
				return
			}
			for _, e := range baseEntries {
				merged[e.Path] = e
			}
		}
		for _, e := range req.Tree {
			if e.SHA == nil {
				delete(merged, e.Path)
				continue
			}
			mode := e.Mode
			if mode == "" {
				mode = "100644"
			}
			typ := e.Type
			if typ == "" {
				typ = "blob"
			}
			merged[e.Path] = fakeTreeEntry{
				Path: e.Path,
				Mode: mode,
				Type: typ,
				SHA:  *e.SHA,
			}
		}
		paths := make([]string, 0, len(merged))
		for p := range merged {
			paths = append(paths, p)
		}
		// Deterministic tree order so SHAs are stable.
		sort.Strings(paths)
		result := make([]fakeTreeEntry, 0, len(paths))
		for _, p := range paths {
			result = append(result, merged[p])
		}
		buf, _ := json.Marshal(result)
		sha := shaOf(buf)
		f.trees[sha] = result
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": sha})

	case r.Method == http.MethodPost && r.URL.Path == repoPrefix+"/git/commits":
		f.commitCreateCalls++
		var req fakeCommit
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.lastCommitReq = req
		buf, _ := json.Marshal(req)
		sha := shaOf(buf)
		f.commits[sha] = req
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": sha})

	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, repoPrefix+"/git/refs/heads/"):
		branch := strings.TrimPrefix(r.URL.Path, repoPrefix+"/git/refs/heads/")
		sha, ok := f.refs[branch]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ref": "refs/heads/" + branch, "object": map[string]any{"sha": sha}})

	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, repoPrefix+"/git/commits/"):
		sha := strings.TrimPrefix(r.URL.Path, repoPrefix+"/git/commits/")
		c, ok := f.commits[sha]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sha":     sha,
			"message": c.Message,
			"tree":    map[string]any{"sha": c.Tree},
			"parents": c.Parents,
		})

	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, repoPrefix+"/git/trees/"):
		sha := strings.TrimPrefix(r.URL.Path, repoPrefix+"/git/trees/")
		entries, ok := f.trees[sha]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sha":       sha,
			"tree":      entries,
			"truncated": false,
		})

	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, repoPrefix+"/git/refs/heads/"):
		f.refPatchCalls++
		branch := strings.TrimPrefix(r.URL.Path, repoPrefix+"/git/refs/heads/")
		var req fakeRefPatch
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.lastRefPatch = req
		curHead, ok := f.refs[branch]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if !req.Force && !f.isAncestorLocked(curHead, req.SHA) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "Update is not a fast forward"})
			return
		}
		f.refs[branch] = req.SHA
		_ = json.NewEncoder(w).Encode(map[string]any{"ref": "refs/heads/" + branch, "object": map[string]any{"sha": req.SHA}})

	case r.Method == http.MethodPost && r.URL.Path == repoPrefix+"/git/refs":
		var req struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		branch := strings.TrimPrefix(req.Ref, "refs/heads/")
		f.refs[branch] = req.SHA
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"ref": req.Ref, "object": map[string]any{"sha": req.SHA}})

	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, repoPrefix+"/contents/"):
		f.contentGetCalls++
		filePath := strings.TrimPrefix(r.URL.Path, repoPrefix+"/contents/")
		if up, ok := f.uploads[filePath]; ok {
			sha := shaOf(up)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"path":     filePath,
				"sha":      sha,
				"encoding": "base64",
				"content":  base64.StdEncoding.EncodeToString(up),
				"size":     len(up),
			})
			return
		}
		branch := r.URL.Query().Get("ref")
		if branch == "" {
			branch = "main"
		}
		files := f.currentFilesLocked(branch)
		entry, ok := files[filePath]
		if !ok {
			if filePath == "snapshot.enc" {
				f.enc404Calls++
			}
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw := f.blobs[entry.SHA]
		resp := map[string]any{
			"path": entry.Path,
			"sha":  entry.SHA,
			"size": len(raw),
		}
		if !(f.omitLargeBody && len(raw) > 1<<20) {
			resp["encoding"] = "base64"
			resp["content"] = base64.StdEncoding.EncodeToString(raw)
		}
		_ = json.NewEncoder(w).Encode(resp)

	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, repoPrefix+"/contents/"):
		filePath := strings.TrimPrefix(r.URL.Path, repoPrefix+"/contents/")
		f.uploadCalls++
		var req struct {
			Message string `json:"message"`
			Content string `json:"content"`
			Branch  string `json:"branch"`
			SHA     string `json:"sha"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		raw, err := base64.StdEncoding.DecodeString(req.Content)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.uploads[filePath] = raw
		// Also place the uploaded blob into the current HEAD tree, matching GitHub's Contents API.
		upSHA := shaOf(raw)
		f.blobs[upSHA] = raw
		if branch := req.Branch; branch != "" {
			if headSHA := f.refs[branch]; headSHA != "" {
				if headCommit, ok := f.commits[headSHA]; ok {
					entries := append([]fakeTreeEntry(nil), f.trees[headCommit.Tree]...)
					replaced := false
					for i := range entries {
						if entries[i].Path == filePath {
							entries[i].SHA = upSHA
							replaced = true
							break
						}
					}
					if !replaced {
						entries = append(entries, fakeTreeEntry{Path: filePath, Mode: "100644", Type: "blob", SHA: upSHA})
					}
					newTreeSHA := shaOf([]byte(headCommit.Tree + ":" + filePath + ":" + upSHA))
					f.trees[newTreeSHA] = entries
					newCommitSHA := shaOf([]byte("commit:" + newTreeSHA))
					f.commits[newCommitSHA] = fakeCommit{Message: req.Message, Tree: newTreeSHA, Parents: []string{headSHA}}
					f.refs[branch] = newCommitSHA
				}
			}
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": map[string]any{"path": filePath, "sha": shaOf(raw)},
		})

	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestSyncerValidateAuthorizationWriteProbe(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	fg.repoExists = true
	fg.repoPrivate = true
	s := NewSyncerWithConfig(nil, nil, Config{APIBaseURL: fg.server.URL})

	repo, err := s.ValidateAuthorization(context.Background(), "gho_tok")
	if err != nil {
		t.Fatalf("ValidateAuthorization single repo: %v", err)
	}
	if repo.FullName != "alice/gopaste-sync" || !repo.Private {
		t.Fatalf("unexpected repo info: %+v", repo)
	}
	if fg.blobCreateCalls != 0 {
		t.Fatalf("ValidateAuthorization created %d blobs, want 0", fg.blobCreateCalls)
	}

	// /user/repos lists many metadata-visible repos; read-only repos
	// (permissions.push=false) are skipped without probing, and only the single
	// writable repository passes the side-effect-free 422 dry-run probe.
	var probedReadOnly bool
	regression := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/user/repos":
			if got := r.URL.Query().Get("visibility"); got != "private" {
				t.Errorf("expected visibility=private query param, got %q", got)
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"name": "a", "full_name": "alice/a", "private": true, "permissions": map[string]any{"push": false}},
				{"name": "pub", "full_name": "alice/pub", "private": false, "permissions": map[string]any{"push": true}},
				{"name": "b", "full_name": "alice/b", "private": true, "permissions": map[string]any{"push": true}},
				{"name": "c", "full_name": "alice/c", "private": true},
			})
		case r.Method == http.MethodPost && (r.URL.Path == "/repos/alice/a/git/blobs" || r.URL.Path == "/repos/alice/pub/git/blobs"):
			probedReadOnly = true
			w.WriteHeader(http.StatusForbidden)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/alice/b/git/blobs":
			var req struct {
				Content *string `json:"content"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Content != nil {
				t.Errorf("expected dry-run empty JSON body without content, got %q", *req.Content)
				w.WriteHeader(http.StatusCreated)
				return
			}
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "Validation Failed"})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/alice/b/contents":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"name": "README.md"}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer regression.Close()
	rs := NewSyncerWithConfig(nil, nil, Config{APIBaseURL: regression.URL})
	got, err := rs.ValidateAuthorization(context.Background(), "github_pat_single")
	if err != nil {
		t.Fatalf("ValidateAuthorization metadata-visible repos: %v", err)
	}
	if got.FullName != "alice/b" {
		t.Fatalf("ValidateAuthorization picked %q, want alice/b", got.FullName)
	}
	if probedReadOnly {
		t.Fatal("expected permissions.push=false repo to be skipped without probing")
	}

	// Two writable repositories are rejected.
	multiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/user/repos":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"name": "a", "full_name": "alice/a", "private": true},
				{"name": "b", "full_name": "alice/b", "private": true},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/git/blobs"):
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "Invalid encoding"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer multiSrv.Close()
	ms := NewSyncerWithConfig(nil, nil, Config{APIBaseURL: multiSrv.URL})
	if _, err := ms.ValidateAuthorization(context.Background(), "gho_tok"); !errors.Is(err, clip.ErrSyncMultiRepo) {
		t.Fatalf("multi-repo err = %v, want ErrSyncMultiRepo", err)
	}

	// No writable repository (or an empty repo list) is rejected.
	emptySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{})
	}))
	defer emptySrv.Close()
	es := NewSyncerWithConfig(nil, nil, Config{APIBaseURL: emptySrv.URL})
	if _, err := es.ValidateAuthorization(context.Background(), "gho_tok"); !errors.Is(err, clip.ErrSyncNoRepo) {
		t.Fatalf("no-repo err = %v, want ErrSyncNoRepo", err)
	}

	// Non-empty HTTP 409 conflicts must not be misclassified as empty repos.
	conflictSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/user/repos":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"name": "busy", "full_name": "alice/busy", "private": true},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/alice/busy/git/blobs":
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "Resource conflict."})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer conflictSrv.Close()
	cs := NewSyncerWithConfig(nil, nil, Config{APIBaseURL: conflictSrv.URL})
	if _, err := cs.ValidateAuthorization(context.Background(), "gho_tok"); !errors.Is(err, clip.ErrSyncNoRepo) {
		t.Fatalf("non-empty 409 err = %v, want ErrSyncNoRepo", err)
	}

	// An empty repository answers 409 on Git Data blob creation; the first
	// commit is bootstrapped through the Contents API instead.
	var initialized bool
	emptyRepo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/user/repos":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"name": "gopaste-sync", "full_name": "alice/gopaste-sync", "private": true, "default_branch": "main"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/alice/gopaste-sync/git/blobs":
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "Git Repository is empty."})
		case r.Method == http.MethodPut && r.URL.Path == "/repos/alice/gopaste-sync/contents/README.md":
			initialized = true
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"content": map[string]any{"path": "README.md"}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer emptyRepo.Close()
	er := NewSyncerWithConfig(nil, nil, Config{APIBaseURL: emptyRepo.URL})
	repo, err = er.ValidateAuthorization(context.Background(), "gho_tok")
	if err != nil {
		t.Fatalf("ValidateAuthorization empty repo: %v", err)
	}
	if !initialized || repo.FullName != "alice/gopaste-sync" {
		t.Fatalf("initialized=%v repo=%+v", initialized, repo)
	}

	// An empty repository returning 422 on the dry-run probe is detected via
	// read-only GET /contents and bootstrapped through the Contents API.
	var initialized422 bool
	emptyRepo422 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/user/repos":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"name": "gopaste-sync", "full_name": "alice/gopaste-sync", "private": true, "default_branch": "main"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/alice/gopaste-sync/git/blobs":
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "Invalid encoding"})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/alice/gopaste-sync/contents":
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "This repository is empty."})
		case r.Method == http.MethodPut && r.URL.Path == "/repos/alice/gopaste-sync/contents/README.md":
			initialized422 = true
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"content": map[string]any{"path": "README.md"}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer emptyRepo422.Close()
	er422 := NewSyncerWithConfig(nil, nil, Config{APIBaseURL: emptyRepo422.URL})
	repo, err = er422.ValidateAuthorization(context.Background(), "gho_tok")
	if err != nil {
		t.Fatalf("ValidateAuthorization 422 empty repo: %v", err)
	}
	if !initialized422 || repo.FullName != "alice/gopaste-sync" {
		t.Fatalf("initialized422=%v repo=%+v", initialized422, repo)
	}

	// Exceeding the 100-page repository listing cap fails explicitly instead of
	// silently truncating and risking a false single-repo pass.
	pageBatch := make([]map[string]any, visibleRepoPageSize)
	for i := range pageBatch {
		pageBatch[i] = map[string]any{"name": fmt.Sprintf("r-%d", i), "full_name": fmt.Sprintf("alice/r-%d", i), "private": true}
	}
	truncSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(pageBatch)
	}))
	defer truncSrv.Close()
	ts := NewSyncerWithConfig(nil, nil, Config{APIBaseURL: truncSrv.URL})
	if _, err := ts.ValidateAuthorization(context.Background(), "gho_tok"); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("truncated repo list err = %v, want explicit exceeds error", err)
	}
}
func TestSyncerEncryptedAndPlaintextRoundTrip(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-image-payload")

	t.Run("encryption OFF is default and explicit ON hides payload", func(t *testing.T) {
		fg := newFakeGitHub(t, "alice", "gopaste-sync")
		fg.omitLargeBody = true
		secA := newMemSecrets()
		_ = secA.Set(context.Background(), SecretTokenKey, "tok-a")
		_ = secA.Set(context.Background(), SecretPassphraseKey, "super-secret")
		mediaA := newMemMedia(t)

		sA := NewSyncerWithConfig(secA, mediaA, Config{APIBaseURL: fg.server.URL, RepoFullName: fg.owner + "/" + fg.repoName})
		if sA.EncryptionEnabled() {
			t.Fatal("expected encryption disabled by default")
		}
		sA.SetEncryptionEnabled(true)
		imgPath, err := mediaA.SaveMedia(clip.ComputeHash(clip.KindImage, pngBytes), pngBytes)
		if err != nil {
			t.Fatalf("SaveMedia: %v", err)
		}

		uploadedAt := now.Add(-10 * time.Minute)
		clips := []clip.Clip{
			{ID: "1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("secret-note")), Text: "secret-note", CreatedAt: now, UpdatedAt: now, UploadedAt: uploadedAt},
			{ID: "2", Kind: clip.KindLink, Hash: clip.ComputeHash(clip.KindLink, []byte("https://example.com")), URL: "https://example.com", Text: "https://example.com", CreatedAt: now, UpdatedAt: now},
			{ID: "3", Kind: clip.KindImage, Hash: clip.ComputeHash(clip.KindImage, pngBytes), MediaPath: imgPath, OCRText: "invoice 42", Pinned: true, CreatedAt: now, UpdatedAt: now, UploadedAt: uploadedAt},
		}

		if err := sA.PushSnapshot(context.Background(), clips); err != nil {
			t.Fatalf("PushSnapshot: %v", err)
		}

		// Verify snapshot.enc is stored encrypted and plaintext is NOT leaked.
		fg.mu.Lock()
		files := fg.currentFilesLocked("main")
		snapEntry, hasEnc := files["snapshot.enc"]
		_, hasPlain := files["snapshot.json"]
		snapRaw := fg.blobs[snapEntry.SHA]
		fg.mu.Unlock()
		if !hasEnc || hasPlain {
			t.Fatalf("expected snapshot.enc only, got hasEnc=%v hasPlain=%v", hasEnc, hasPlain)
		}
		if bytes.Contains(snapRaw, []byte("secret-note")) || !IsEncryptedEnvelope(snapRaw) {
			t.Fatal("expected encrypted snapshot envelope hiding plaintext")
		}

		// Pull on device B with matching passphrase.
		secB := newMemSecrets()
		_ = secB.Set(context.Background(), SecretTokenKey, "tok-b")
		_ = secB.Set(context.Background(), SecretPassphraseKey, "super-secret")
		mediaB := newMemMedia(t)
		sB := NewSyncerWithConfig(secB, mediaB, Config{APIBaseURL: fg.server.URL, RepoFullName: fg.owner + "/" + fg.repoName})

		pulled, err := sB.PullSnapshot(context.Background())
		if err != nil {
			t.Fatalf("PullSnapshot: %v", err)
		}
		if len(pulled) != 3 {
			t.Fatalf("pulled %d clips, want 3", len(pulled))
		}
		var gotImg, gotText clip.Clip
		for _, c := range pulled {
			if c.Kind == clip.KindImage {
				gotImg = c
			}
			if c.Kind == clip.KindText {
				gotText = c
			}
		}
		if gotImg.OCRText != "invoice 42" || !gotImg.Pinned || gotImg.MediaPath == "" {
			t.Fatalf("unexpected pulled image clip: %+v", gotImg)
		}
		if !gotImg.UploadedAt.Equal(uploadedAt) {
			t.Fatalf("pulled image UploadedAt = %v, want %v", gotImg.UploadedAt, uploadedAt)
		}
		if !gotText.UploadedAt.Equal(uploadedAt) {
			t.Fatalf("pulled text UploadedAt = %v, want %v", gotText.UploadedAt, uploadedAt)
		}
		gotBytes, err := mediaB.ReadMedia(gotImg.MediaPath)
		if err != nil || !bytes.Equal(gotBytes, pngBytes) {
			t.Fatalf("pulled image bytes mismatch: len=%d err=%v", len(gotBytes), err)
		}

		// Wrong passphrase fails clearly.
		_ = secB.Set(context.Background(), SecretPassphraseKey, "wrong-pass")
		if _, err := sB.PullSnapshot(context.Background()); !errors.Is(err, ErrDecryptionFailed) {
			t.Fatalf("PullSnapshot with wrong passphrase err = %v, want ErrDecryptionFailed", err)
		}
	})

	t.Run("plaintext mode round-trips snapshot.json", func(t *testing.T) {
		fg := newFakeGitHub(t, "alice", "gopaste-sync")
		sec := newMemSecrets()
		_ = sec.Set(context.Background(), SecretTokenKey, "tok")
		media := newMemMedia(t)

		s := NewSyncerWithConfig(sec, media, Config{APIBaseURL: fg.server.URL, RepoFullName: fg.owner + "/" + fg.repoName})
		s.SetEncryptionEnabled(false)

		clips := []clip.Clip{
			{ID: "1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("plain text")), Text: "plain text", CreatedAt: now, UpdatedAt: now},
		}
		if err := s.PushSnapshot(context.Background(), clips); err != nil {
			t.Fatalf("PushSnapshot plaintext: %v", err)
		}
		fg.mu.Lock()
		files := fg.currentFilesLocked("main")
		_, hasPlain := files["snapshot.json"]
		_, hasEnc := files["snapshot.enc"]
		fg.mu.Unlock()
		if !hasPlain || hasEnc {
			t.Fatalf("expected snapshot.json only in plaintext mode, got plain=%v enc=%v", hasPlain, hasEnc)
		}

		pulled, err := s.PullSnapshot(context.Background())
		if err != nil {
			t.Fatalf("PullSnapshot plaintext: %v", err)
		}
		if len(pulled) != 1 || pulled[0].Text != "plain text" {
			t.Fatalf("unexpected plaintext pull: %+v", pulled)
		}
	})
}

func TestSyncerSingleCommitCompactionDropsDeletedImagesAndOversizedMedia(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "tok")
	media := newMemMedia(t)

	s := NewSyncerWithConfig(sec, media, Config{
		APIBaseURL:       fg.server.URL,
		RepoFullName:     fg.owner + "/" + fg.repoName,
		MaxAutoImageSize: 10 << 20, // 10 MiB
	})
	s.SetEncryptionEnabled(false)

	now := time.Now().UTC()
	smallPNG := []byte("\x89PNG\r\n\x1a\nsmall")
	smallHash := clip.ComputeHash(clip.KindImage, smallPNG)
	smallPath, err := media.SaveMedia(smallHash, smallPNG)
	if err != nil {
		t.Fatalf("SaveMedia small: %v", err)
	}

	bigPNG := make([]byte, (10<<20)+1)
	copy(bigPNG, []byte("\x89PNG\r\n\x1a\n"))
	bigHash := clip.ComputeHash(clip.KindImage, bigPNG)
	bigPath, err := media.SaveMedia(bigHash, bigPNG)
	if err != nil {
		t.Fatalf("SaveMedia big: %v", err)
	}

	// Push small image, oversized image (>10 MiB), and video/audio/file refs.
	initial := []clip.Clip{
		{ID: "img-small", Kind: clip.KindImage, Hash: smallHash, MediaPath: smallPath, CreatedAt: now, UpdatedAt: now},
		{ID: "img-big", Kind: clip.KindImage, Hash: bigHash, MediaPath: bigPath, CreatedAt: now, UpdatedAt: now},
		{ID: "vid", Kind: clip.KindVideo, Hash: clip.ComputeHash(clip.KindVideo, []byte("/tmp/a.mp4")), FilePath: "/tmp/a.mp4", FileName: "a.mp4", FileSize: 1024, CreatedAt: now, UpdatedAt: now},
		{ID: "aud", Kind: clip.KindAudio, Hash: clip.ComputeHash(clip.KindAudio, []byte("/tmp/a.mp3")), FilePath: "/tmp/a.mp3", FileName: "a.mp3", FileSize: 1024, CreatedAt: now, UpdatedAt: now},
		{ID: "doc", Kind: clip.KindFile, Hash: clip.ComputeHash(clip.KindFile, []byte("/tmp/a.pdf")), FilePath: "/tmp/a.pdf", FileName: "a.pdf", FileSize: 1024, CreatedAt: now, UpdatedAt: now},
		{ID: "txt", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("keep")), Text: "keep", CreatedAt: now, UpdatedAt: now},
	}
	if err := s.PushSnapshot(context.Background(), initial); err != nil {
		t.Fatalf("initial PushSnapshot: %v", err)
	}

	fg.mu.Lock()
	firstCommitSHA := fg.refs["main"]
	firstTreeSHA := fg.commits[firstCommitSHA].Tree
	firstFiles := fg.currentFilesLocked("main")
	fg.mu.Unlock()
	if _, ok := firstFiles["media/"+smallHash+".png"]; !ok {
		t.Fatalf("expected small image blob in tree, got keys: %v", firstFiles)
	}
	if _, ok := firstFiles["media/"+bigHash+".png"]; ok {
		t.Fatal("expected >10 MiB image skipped from auto-sync")
	}
	if len(firstFiles) != 2 { // snapshot.json + small image only
		t.Fatalf("expected only snapshot.json and small image in tree (no video/audio/file/big image), got %d files: %v", len(firstFiles), firstFiles)
	}

	// Second push dropping small image must use an incremental commit:
	// base_tree == firstTreeSHA, parents == [firstCommitSHA], force == false,
	// explicit sha:null deletion entry for the removed image, and resulting tree excludes it.
	next := []clip.Clip{
		{ID: "txt", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("keep")), Text: "keep", CreatedAt: now, UpdatedAt: now.Add(time.Second)},
	}
	if err := s.PushSnapshot(context.Background(), next); err != nil {
		t.Fatalf("incremental delete PushSnapshot: %v", err)
	}

	fg.mu.Lock()
	treeReq := fg.lastTreeReq
	commitReq := fg.lastCommitReq
	refPatch := fg.lastRefPatch
	afterFiles := fg.currentFilesLocked("main")
	fg.mu.Unlock()

	if treeReq.BaseTree != firstTreeSHA {
		t.Fatalf("expected incremental base_tree=%q, got %q", firstTreeSHA, treeReq.BaseTree)
	}
	if len(commitReq.Parents) != 1 || commitReq.Parents[0] != firstCommitSHA {
		t.Fatalf("expected incremental parents=[%q], got %v", firstCommitSHA, commitReq.Parents)
	}
	if refPatch.Force {
		t.Fatal("expected force=false ref update for incremental commit")
	}
	var sawDeletion bool
	for _, entry := range treeReq.Tree {
		if entry.Path == "media/"+smallHash+".png" && entry.SHA == nil {
			sawDeletion = true
		}
	}
	if !sawDeletion {
		t.Fatalf("expected explicit sha:null deletion entry for media/%s.png, got treeReq=%+v", smallHash, treeReq.Tree)
	}
	if _, ok := afterFiles["media/"+smallHash+".png"]; ok {
		t.Fatal("expected deleted image blob excluded from resulting tree")
	}
	if len(afterFiles) != 1 {
		t.Fatalf("expected only snapshot.json after deletion, got %v", afterFiles)
	}
}

func TestMergeClipsPreservesPinnedAndOCRText(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Minute)
	hShared := clip.ComputeHash(clip.KindImage, []byte("shared"))
	hLocal := clip.ComputeHash(clip.KindText, []byte("local-only"))
	hRemote := clip.ComputeHash(clip.KindText, []byte("remote-only"))

	local := []clip.Clip{
		{ID: "loc-shared", Kind: clip.KindImage, Hash: hShared, MediaPath: "/local/shared.png", Pinned: true, OCRText: "", CreatedAt: t0, UpdatedAt: t0},
		{ID: "loc-1", Kind: clip.KindText, Hash: hLocal, Text: "local-only", CreatedAt: t0, UpdatedAt: t0},
	}
	remote := []clip.Clip{
		{ID: "rem-shared", Kind: clip.KindImage, Hash: hShared, MediaPath: "/remote/shared.png", Pinned: false, OCRText: "receipt total $19", CreatedAt: t0, UpdatedAt: t1},
		{ID: "rem-1", Kind: clip.KindText, Hash: hRemote, Text: "remote-only", CreatedAt: t1, UpdatedAt: t1},
	}

	merged := MergeClips(local, remote)
	if len(merged) != 3 {
		t.Fatalf("merged %d clips, want 3", len(merged))
	}
	var shared clip.Clip
	for _, c := range merged {
		if c.Hash == hShared {
			shared = c
		}
	}
	if shared.ID != "loc-shared" {
		t.Fatalf("expected local ID preserved, got %q", shared.ID)
	}
	if !shared.Pinned {
		t.Fatal("expected Pinned preserved via OR")
	}
	if shared.OCRText != "receipt total $19" {
		t.Fatalf("expected non-empty OCRText preserved, got %q", shared.OCRText)
	}
	if shared.MediaPath != "/local/shared.png" {
		t.Fatalf("expected local MediaPath preferred, got %q", shared.MediaPath)
	}
	if !shared.UpdatedAt.Equal(t1) {
		t.Fatalf("expected newest UpdatedAt=%v, got %v", t1, shared.UpdatedAt)
	}
}

func TestSyncerManualUploadValidationAndSuccess(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "tok")
	s := NewSyncerWithConfig(sec, newMemMedia(t), Config{APIBaseURL: fg.server.URL, RepoFullName: fg.owner + "/" + fg.repoName})
	s.SetEncryptionEnabled(false)

	dir := t.TempDir()
	smallFile := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(smallFile, []byte("pdf-bytes"), 0o600); err != nil {
		t.Fatalf("write smallFile: %v", err)
	}

	// Oversized by FileSize metadata -> rejected with ZERO upload HTTP requests.
	oversized := clip.Clip{
		Kind:     clip.KindFile,
		Hash:     clip.ComputeHash(clip.KindFile, []byte(smallFile)),
		FilePath: smallFile,
		FileName: "huge.mp4",
		FileSize: DefaultMaxManualUploadBytes + 1,
	}
	if err := s.UploadMedia(context.Background(), oversized, DefaultMaxManualUploadBytes); !errors.Is(err, clip.ErrFileTooLarge) {
		t.Fatalf("oversized UploadMedia err = %v, want ErrFileTooLarge", err)
	}
	fg.mu.Lock()
	calls := fg.uploadCalls
	fg.mu.Unlock()
	if calls != 0 {
		t.Fatalf("expected 0 HTTP uploads for oversized file, got %d", calls)
	}

	// Oversized on disk (even if FileSize metadata is stale/zero) -> rejected with ZERO upload requests.
	hugeDisk := filepath.Join(dir, "huge.bin")
	hf, err := os.Create(hugeDisk)
	if err != nil {
		t.Fatalf("create hugeDisk: %v", err)
	}
	if err := hf.Truncate(DefaultMaxManualUploadBytes + 1); err != nil {
		_ = hf.Close()
		t.Fatalf("truncate hugeDisk: %v", err)
	}
	_ = hf.Close()
	if err := s.UploadMedia(context.Background(), clip.Clip{Kind: clip.KindVideo, FilePath: hugeDisk, FileName: "huge.bin"}, 0); !errors.Is(err, clip.ErrFileTooLarge) {
		t.Fatalf("oversized disk UploadMedia err = %v, want ErrFileTooLarge", err)
	}
	fg.mu.Lock()
	calls = fg.uploadCalls
	fg.mu.Unlock()
	if calls != 0 {
		t.Fatalf("expected 0 HTTP uploads for oversized disk file, got %d", calls)
	}

	// Valid small file succeeds and lands under uploads/.
	validClip := clip.Clip{
		Kind:     clip.KindFile,
		Hash:     clip.ComputeHash(clip.KindFile, []byte(smallFile)),
		FilePath: smallFile,
		FileName: "report.pdf",
		FileSize: int64(len("pdf-bytes")),
	}
	if err := s.UploadMedia(context.Background(), validClip, DefaultMaxManualUploadBytes); err != nil {
		t.Fatalf("valid UploadMedia: %v", err)
	}
	fg.mu.Lock()
	defer fg.mu.Unlock()
	if fg.uploadCalls != 1 {
		t.Fatalf("expected 1 HTTP upload for valid file, got %d", fg.uploadCalls)
	}
	found := false
	for p, body := range fg.uploads {
		if strings.HasPrefix(p, "uploads/") && strings.HasSuffix(p, "report.pdf") && string(body) == "pdf-bytes" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected uploaded report.pdf under uploads/, got %v", fg.uploads)
	}
}

func TestSyncerPushSnapshotPreservesUploads(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "tok")
	media := newMemMedia(t)
	s := NewSyncerWithConfig(sec, media, Config{APIBaseURL: fg.server.URL, RepoFullName: fg.owner + "/" + fg.repoName})
	s.SetEncryptionEnabled(false)

	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	imgBytes := []byte("\x89PNG\r\n\x1a\nimg")
	imgHash := clip.ComputeHash(clip.KindImage, imgBytes)
	imgPath, err := media.SaveMedia(imgHash, imgBytes)
	if err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}

	// Push initial snapshot with an image and text clip.
	if err := s.PushSnapshot(context.Background(), []clip.Clip{
		{ID: "img1", Kind: clip.KindImage, Hash: imgHash, MediaPath: imgPath, CreatedAt: now, UpdatedAt: now},
		{ID: "txt1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("keep")), Text: "keep", CreatedAt: now, UpdatedAt: now},
	}); err != nil {
		t.Fatalf("initial PushSnapshot: %v", err)
	}

	// Upload a manual file under uploads/.
	dir := t.TempDir()
	docPath := filepath.Join(dir, "manual.pdf")
	if err := os.WriteFile(docPath, []byte("manual-doc"), 0o600); err != nil {
		t.Fatalf("write manual.pdf: %v", err)
	}
	if err := s.UploadMedia(context.Background(), clip.Clip{
		Kind:     clip.KindFile,
		Hash:     clip.ComputeHash(clip.KindFile, []byte(docPath)),
		FilePath: docPath,
		FileName: "manual.pdf",
		FileSize: int64(len("manual-doc")),
	}, DefaultMaxManualUploadBytes); err != nil {
		t.Fatalf("UploadMedia: %v", err)
	}

	// Compact snapshot dropping the image clip: uploads/* MUST survive while media/* is dropped.
	if err := s.PushSnapshot(context.Background(), []clip.Clip{
		{ID: "txt1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("keep")), Text: "keep", CreatedAt: now, UpdatedAt: now.Add(time.Second)},
	}); err != nil {
		t.Fatalf("compact PushSnapshot: %v", err)
	}

	fg.mu.Lock()
	files := fg.currentFilesLocked("main")
	fg.mu.Unlock()

	if _, ok := files["media/"+imgHash+".png"]; ok {
		t.Fatalf("expected removed image blob dropped from compacted tree, got %v", files)
	}
	var keptUpload bool
	for p := range files {
		if strings.HasPrefix(p, "uploads/") && strings.HasSuffix(p, "manual.pdf") {
			keptUpload = true
		}
	}
	if !keptUpload {
		t.Fatalf("expected uploads/* entry preserved across PushSnapshot compaction, got %v", files)
	}
}

func TestSyncerUploadMediaErrorsOnMissingFileAndDir(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "tok")
	s := NewSyncerWithConfig(sec, newMemMedia(t), Config{APIBaseURL: fg.server.URL, RepoFullName: fg.owner + "/" + fg.repoName})
	s.SetEncryptionEnabled(false)

	missing := filepath.Join(t.TempDir(), "does-not-exist.pdf")
	if err := s.UploadMedia(context.Background(), clip.Clip{Kind: clip.KindFile, FilePath: missing}, 1024); err == nil {
		t.Fatal("expected error for missing upload file")
	}
	dirPath := t.TempDir()
	if err := s.UploadMedia(context.Background(), clip.Clip{Kind: clip.KindFile, FilePath: dirPath}, 1024); err == nil {
		t.Fatal("expected error for directory upload path")
	}
	fg.mu.Lock()
	calls := fg.uploadCalls
	fg.mu.Unlock()
	if calls != 0 {
		t.Fatalf("expected 0 uploads on stat errors, got %d", calls)
	}
}

func TestSyncerAuthenticatedUserErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		wantAuth bool
	}{
		{name: "401 returns ErrUnauthorized", status: http.StatusUnauthorized, wantAuth: true},
		{name: "503 is transient not ErrUnauthorized", status: http.StatusServiceUnavailable, wantAuth: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()

			sec := newMemSecrets()
			_ = sec.Set(context.Background(), SecretTokenKey, "bad")
			s := NewSyncerWithConfig(sec, nil, Config{APIBaseURL: srv.URL})
			_, err := s.AuthenticatedUser(context.Background())
			if err == nil {
				t.Fatal("expected error")
			}
			if got := errors.Is(err, ErrUnauthorized); got != tc.wantAuth {
				t.Fatalf("errors.Is(ErrUnauthorized) = %v, want %v (err=%v)", got, tc.wantAuth, err)
			}
		})
	}
}

func TestSyncerRepoFullName(t *testing.T) {
	s := NewSyncerWithConfig(nil, nil, Config{})
	s.SetRepoFullName("  alice/my-custom-clips  ")
	if got := s.RepoFullName(); got != "alice/my-custom-clips" {
		t.Fatalf("RepoFullName() = %q, want alice/my-custom-clips", got)
	}
}
func TestSyncerRateLimitErrorParsing(t *testing.T) {
	resetUnix := fmt.Sprintf("%d", time.Now().Add(45*time.Second).Unix())
	httpDate := time.Now().Add(20 * time.Second).UTC().Format(http.TimeFormat)

	cases := []struct {
		name     string
		status   int
		headers  map[string]string
		body     string
		wantRL   bool
		minRetry time.Duration
		maxRetry time.Duration
	}{
		{
			name:     "429 Retry-After seconds",
			status:   http.StatusTooManyRequests,
			headers:  map[string]string{"Retry-After": "12"},
			body:     `{"message":"rate limit exceeded"}`,
			wantRL:   true,
			minRetry: 12 * time.Second,
			maxRetry: 12 * time.Second,
		},
		{
			name:     "429 Retry-After HTTP date",
			status:   http.StatusTooManyRequests,
			headers:  map[string]string{"Retry-After": httpDate},
			body:     `{"message":"slow down"}`,
			wantRL:   true,
			minRetry: 10 * time.Second,
			maxRetry: 25 * time.Second,
		},
		{
			name:     "403 secondary rate limit with Retry-After",
			status:   http.StatusForbidden,
			headers:  map[string]string{"Retry-After": "30"},
			body:     `{"message":"You have exceeded a secondary rate limit."}`,
			wantRL:   true,
			minRetry: 30 * time.Second,
			maxRetry: 30 * time.Second,
		},
		{
			name:     "403 primary rate limit remaining 0 with X-RateLimit-Reset",
			status:   http.StatusForbidden,
			headers:  map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": resetUnix},
			body:     `{"message":"API rate limit exceeded"}`,
			wantRL:   true,
			minRetry: 30 * time.Second,
			maxRetry: 50 * time.Second,
		},
		{
			name:     "403 rate limit message without headers uses default backoff",
			status:   http.StatusForbidden,
			body:     `{"message":"You have exceeded a secondary rate limit."}`,
			wantRL:   true,
			minRetry: 60 * time.Second,
			maxRetry: 60 * time.Second,
		},
		{
			name:   "403 permission denied is NOT RateLimitError",
			status: http.StatusForbidden,
			body:   `{"message":"Resource not accessible by integration"}`,
			wantRL: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tc.headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			sec := newMemSecrets()
			_ = sec.Set(context.Background(), SecretTokenKey, "tok")
			s := NewSyncerWithConfig(sec, nil, Config{APIBaseURL: srv.URL})
			_, err := s.AuthenticatedUser(context.Background())
			if err == nil {
				t.Fatal("expected error")
			}
			var rlErr *RateLimitError
			gotRL := errors.As(err, &rlErr)
			if gotRL != tc.wantRL {
				t.Fatalf("errors.As(RateLimitError) = %v, want %v (err=%v)", gotRL, tc.wantRL, err)
			}
			if tc.wantRL {
				if rlErr.StatusCode != tc.status {
					t.Fatalf("StatusCode = %d, want %d", rlErr.StatusCode, tc.status)
				}
				if rlErr.RetryAfter < tc.minRetry || rlErr.RetryAfter > tc.maxRetry {
					t.Fatalf("RetryAfter = %v, want in [%v, %v]", rlErr.RetryAfter, tc.minRetry, tc.maxRetry)
				}
			}
		})
	}
}

func TestSyncerEncryptionTransitionsForceRewrite(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	pngBytes := []byte("\x89PNG\r\n\x1a\ntransition-img")
	imgHash := clip.ComputeHash(clip.KindImage, pngBytes)

	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "tok")
	media := newMemMedia(t)
	imgPath, err := media.SaveMedia(imgHash, pngBytes)
	if err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}

	colorText := "#ff6600"
	colorHash := clip.ComputeHash(clip.KindColor, []byte(colorText))
	clips := []clip.Clip{
		{ID: "1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("hello")), Text: "hello", CreatedAt: now, UpdatedAt: now},
		{ID: "2", Kind: clip.KindImage, Hash: imgHash, MediaPath: imgPath, CreatedAt: now, UpdatedAt: now},
		{ID: "3", Kind: clip.KindColor, Hash: colorHash, Text: colorText, CreatedAt: now, UpdatedAt: now},
	}

	assertHasColor := func(label string, pulled []clip.Clip) {
		t.Helper()
		for _, c := range pulled {
			if c.Kind == clip.KindColor && c.Text == colorText && c.Hash == colorHash {
				return
			}
		}
		t.Fatalf("%s: expected KindColor clip %q in pulled snapshot, got %+v", label, colorText, pulled)
	}

	s := NewSyncerWithConfig(sec, media, Config{APIBaseURL: fg.server.URL, RepoFullName: fg.owner + "/" + fg.repoName})

	// 1. Start plaintext (default).
	if err := s.PushSnapshot(context.Background(), clips); err != nil {
		t.Fatalf("initial plaintext PushSnapshot: %v", err)
	}
	fg.mu.Lock()
	files := fg.currentFilesLocked("main")
	fg.mu.Unlock()
	if _, ok := files["snapshot.json"]; !ok {
		t.Fatalf("expected snapshot.json in plaintext state, got %v", files)
	}
	if _, ok := files["media/"+imgHash+".png"]; !ok {
		t.Fatalf("expected plaintext media blob, got %v", files)
	}
	plainPulled, err := s.PullSnapshot(context.Background())
	if err != nil {
		t.Fatalf("initial plaintext PullSnapshot: %v", err)
	}
	assertHasColor("plaintext", plainPulled)

	// 2. Plaintext -> Encrypted force-rewrite via WithEncryption (without mutating keychain/mode).
	if err := s.ForceRewriteSnapshot(WithEncryption(context.Background(), true, "pass-1"), clips, nil); err != nil {
		t.Fatalf("ForceRewriteSnapshot encrypt: %v", err)
	}
	if s.EncryptionEnabled() {
		t.Fatal("expected WithEncryption not to mutate Syncer.EncryptionEnabled()")
	}
	if storedPass, _ := sec.Get(context.Background(), SecretPassphraseKey); storedPass != "" {
		t.Fatalf("expected WithEncryption not to mutate keychain, got %q", storedPass)
	}
	_ = sec.Set(context.Background(), SecretPassphraseKey, "pass-1")
	s.SetEncryptionEnabled(true)
	fg.mu.Lock()
	files = fg.currentFilesLocked("main")
	commit := fg.lastCommitReq
	patch := fg.lastRefPatch
	fg.mu.Unlock()
	if _, hasPlain := files["snapshot.json"]; hasPlain {
		t.Fatalf("expected snapshot.json dropped after enabling encryption, got %v", files)
	}
	if _, hasPlainMedia := files["media/"+imgHash+".png"]; hasPlainMedia {
		t.Fatalf("expected plaintext media dropped after enabling encryption, got %v", files)
	}
	if _, hasEnc := files["snapshot.enc"]; !hasEnc {
		t.Fatalf("expected snapshot.enc after enabling encryption, got %v", files)
	}
	if _, hasEncMedia := files["media/"+imgHash+".png.enc"]; !hasEncMedia {
		t.Fatalf("expected encrypted media blob after enabling encryption, got %v", files)
	}
	if len(commit.Parents) != 0 || !patch.Force {
		t.Fatalf("expected orphan single commit force update, parents=%v force=%v", commit.Parents, patch.Force)
	}
	encPulled, err := s.PullSnapshot(context.Background())
	if err != nil {
		t.Fatalf("encrypted PullSnapshot: %v", err)
	}
	assertHasColor("encrypted", encPulled)

	// 3. Encrypted -> Plaintext force-rewrite drops snapshot.enc and encrypted media/*.
	s.SetEncryptionEnabled(false)
	if err := s.ForceRewriteSnapshot(context.Background(), clips, nil); err != nil {
		t.Fatalf("ForceRewriteSnapshot decrypt: %v", err)
	}
	fg.mu.Lock()
	files = fg.currentFilesLocked("main")
	fg.mu.Unlock()
	if _, hasEnc := files["snapshot.enc"]; hasEnc {
		t.Fatalf("expected snapshot.enc dropped after disabling encryption, got %v", files)
	}
	if _, hasEncMedia := files["media/"+imgHash+".png.enc"]; hasEncMedia {
		t.Fatalf("expected encrypted media dropped after disabling encryption, got %v", files)
	}
	if _, hasPlain := files["snapshot.json"]; !hasPlain {
		t.Fatalf("expected snapshot.json after disabling encryption, got %v", files)
	}
	rePlainPulled, err := s.PullSnapshot(context.Background())
	if err != nil {
		t.Fatalf("re-plaintext PullSnapshot: %v", err)
	}
	assertHasColor("re-plaintext", rePlainPulled)

	// 4. Forgotten-passphrase overwrite reset: remote has unreadable snapshot.enc,
	// ForceRewriteSnapshot overwrites it with local history using new passphrase.
	_ = sec.Set(context.Background(), SecretPassphraseKey, "old-lost-pass")
	s.SetEncryptionEnabled(true)
	if err := s.ForceRewriteSnapshot(context.Background(), clips, nil); err != nil {
		t.Fatalf("seed lost-pass snapshot: %v", err)
	}
	_ = sec.Set(context.Background(), SecretPassphraseKey, "new-pass")
	if _, err := s.PullSnapshot(context.Background()); !errors.Is(err, ErrDecryptionFailed) {
		t.Fatalf("expected ErrDecryptionFailed with wrong pass, got %v", err)
	}
	localOnly := []clip.Clip{
		{ID: "9", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("recovered")), Text: "recovered", CreatedAt: now, UpdatedAt: now},
	}
	if err := s.ForceRewriteSnapshot(context.Background(), localOnly, nil); err != nil {
		t.Fatalf("ForceRewriteSnapshot reset: %v", err)
	}
	pulled, err := s.PullSnapshot(context.Background())
	if err != nil {
		t.Fatalf("PullSnapshot after reset: %v", err)
	}
	if len(pulled) != 1 || pulled[0].Text != "recovered" {
		t.Fatalf("expected recovered clip after overwrite reset, got %+v", pulled)
	}
}

func TestUnifiedSizeCaps10MiB(t *testing.T) {
	if DefaultMaxAutoImageBytes != 10<<20 {
		t.Fatalf("DefaultMaxAutoImageBytes = %d, want %d", DefaultMaxAutoImageBytes, 10<<20)
	}
	if DefaultMaxManualUploadBytes != 10<<20 {
		t.Fatalf("DefaultMaxManualUploadBytes = %d, want %d", DefaultMaxManualUploadBytes, 10<<20)
	}
}

func TestIncrementalPushReusesRemoteMediaBlobs(t *testing.T) {
	for _, tc := range []struct {
		name string
		enc  bool
	}{
		{name: "plaintext", enc: false},
		{name: "encrypted", enc: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fg := newFakeGitHub(t, "alice", "gopaste-sync")
			fg.repoExists = true
			fg.repoPrivate = true

			sec := newMemSecrets()
			_ = sec.Set(context.Background(), SecretTokenKey, "gho_inc")
			if tc.enc {
				_ = sec.Set(context.Background(), SecretPassphraseKey, "inc-pass")
			}
			media := newMemMedia(t)
			s := NewSyncerWithConfig(sec, media, Config{
				APIBaseURL:   fg.server.URL,
				RepoFullName: fg.owner + "/" + fg.repoName,
			})
			s.SetEncryptionEnabled(tc.enc)

			img1 := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("image-one")...)
			img2 := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("image-two")...)
			img3 := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("image-three")...)
			h1 := clip.ComputeHash(clip.KindImage, img1)
			h2 := clip.ComputeHash(clip.KindImage, img2)
			h3 := clip.ComputeHash(clip.KindImage, img3)
			p1, _ := media.SaveMedia(h1, img1)
			p2, _ := media.SaveMedia(h2, img2)
			p3, _ := media.SaveMedia(h3, img3)
			now := time.Now().UTC().Truncate(time.Second)

			clips := []clip.Clip{
				{ID: "i1", Kind: clip.KindImage, Hash: h1, MediaPath: p1, CreatedAt: now, UpdatedAt: now},
				{ID: "i2", Kind: clip.KindImage, Hash: h2, MediaPath: p2, CreatedAt: now, UpdatedAt: now},
			}
			if err := s.PushSnapshot(context.Background(), clips); err != nil {
				t.Fatalf("first push: %v", err)
			}
			fg.mu.Lock()
			afterFirst := fg.blobCreateCalls
			fg.mu.Unlock()
			if afterFirst != 3 {
				t.Fatalf("first push blobCreateCalls = %d, want 3 (2 images + 1 snapshot)", afterFirst)
			}

			// Push again adding only a text clip -> MUST upload only the new snapshot blob (1).
			clips = append(clips, clip.Clip{
				ID: "t1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("note")),
				Text: "note", CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second),
			})
			if err := s.PushSnapshot(context.Background(), clips); err != nil {
				t.Fatalf("second push: %v", err)
			}
			fg.mu.Lock()
			afterSecond := fg.blobCreateCalls
			fg.mu.Unlock()
			if delta := afterSecond - afterFirst; delta != 1 {
				t.Fatalf("second push blobCreateCalls delta = %d, want 1 (snapshot only)", delta)
			}

			// Push adding 1 new image -> MUST upload only 1 new image + 1 snapshot (2).
			clips = append(clips, clip.Clip{
				ID: "i3", Kind: clip.KindImage, Hash: h3, MediaPath: p3, CreatedAt: now.Add(2 * time.Second), UpdatedAt: now.Add(2 * time.Second),
			})
			if err := s.PushSnapshot(context.Background(), clips); err != nil {
				t.Fatalf("third push: %v", err)
			}
			fg.mu.Lock()
			afterThird := fg.blobCreateCalls
			fg.mu.Unlock()
			if delta := afterThird - afterSecond; delta != 2 {
				t.Fatalf("third push blobCreateCalls delta = %d, want 2 (1 new image + 1 snapshot)", delta)
			}

			// ForceRewriteSnapshot MUST bypass remote blob reuse and re-upload all 3 images + snapshot (4).
			if err := s.ForceRewriteSnapshot(context.Background(), clips, nil); err != nil {
				t.Fatalf("force rewrite: %v", err)
			}
			fg.mu.Lock()
			afterForce := fg.blobCreateCalls
			fg.mu.Unlock()
			if delta := afterForce - afterThird; delta != 4 {
				t.Fatalf("force rewrite blobCreateCalls delta = %d, want 4 (3 images + 1 snapshot)", delta)
			}
		})
	}
}

func TestIncrementalPullSkipsLocallyCachedImagesAndUnchangedHead(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	fg.repoExists = true
	fg.repoPrivate = true

	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "gho_pull_inc")

	// Device A pushes 2 images.
	mediaA := newMemMedia(t)
	syncerA := NewSyncerWithConfig(sec, mediaA, Config{
		APIBaseURL:   fg.server.URL,
		RepoFullName: fg.owner + "/" + fg.repoName,
	})
	img1 := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("cached-one")...)
	img2 := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("remote-two")...)
	h1 := clip.ComputeHash(clip.KindImage, img1)
	h2 := clip.ComputeHash(clip.KindImage, img2)
	pA1, _ := mediaA.SaveMedia(h1, img1)
	pA2, _ := mediaA.SaveMedia(h2, img2)
	now := time.Now().UTC().Truncate(time.Second)

	clips := []clip.Clip{
		{ID: "i1", Kind: clip.KindImage, Hash: h1, MediaPath: pA1, CreatedAt: now, UpdatedAt: now},
		{ID: "i2", Kind: clip.KindImage, Hash: h2, MediaPath: pA2, CreatedAt: now, UpdatedAt: now},
	}
	if err := syncerA.PushSnapshot(context.Background(), clips); err != nil {
		t.Fatalf("device A push: %v", err)
	}

	// Device B already has img1 cached locally; Pull must only fetch img2 (not img1).
	mediaB := newMemMedia(t)
	cachedP1, _ := mediaB.SaveMedia(h1, img1)
	syncerB := NewSyncerWithConfig(sec, mediaB, Config{
		APIBaseURL:   fg.server.URL,
		RepoFullName: fg.owner + "/" + fg.repoName,
	})
	fg.mu.Lock()
	fg.contentGetCalls = 0
	fg.repoGetCalls = 0
	fg.enc404Calls = 0
	fg.blobGetCalls = 0
	fg.mu.Unlock()

	pulled, err := syncerB.PullSnapshot(context.Background())
	if err != nil {
		t.Fatalf("device B first pull: %v", err)
	}
	if len(pulled) != 2 {
		t.Fatalf("len(pulled) = %d, want 2", len(pulled))
	}
	for _, c := range pulled {
		if c.Hash == h1 && c.MediaPath != cachedP1 {
			t.Fatalf("expected img1 to reuse local cached path %q, got %q", cachedP1, c.MediaPath)
		}
		if c.Hash == h2 && c.MediaPath == "" {
			t.Fatal("expected img2 downloaded into mediaB")
		}
	}
	fg.mu.Lock()
	firstPullContentGets := fg.contentGetCalls
	firstPullRepoGets := fg.repoGetCalls
	firstPullEnc404 := fg.enc404Calls
	firstPullBlobGets := fg.blobGetCalls
	fg.mu.Unlock()
	if firstPullContentGets != 0 {
		t.Fatalf("first pull contentGetCalls = %d, want 0 (tree-based blob fetch)", firstPullContentGets)
	}
	if firstPullRepoGets != 0 {
		t.Fatalf("first pull repoGetCalls = %d, want 0", firstPullRepoGets)
	}
	if firstPullEnc404 != 0 {
		t.Fatalf("first pull enc404Calls = %d, want 0", firstPullEnc404)
	}
	// 1 snapshot.json blob + 1 media img2 blob = 2; img1 skipped!
	if firstPullBlobGets != 2 {
		t.Fatalf("first pull blobGetCalls = %d, want 2 (snapshot.json + img2 only)", firstPullBlobGets)
	}

	// Second pull with unchanged remote HEAD SHA -> 0 blob GET calls!
	pulled2, err := syncerB.PullSnapshot(context.Background())
	if err != nil {
		t.Fatalf("device B second pull: %v", err)
	}
	if len(pulled2) != 2 {
		t.Fatalf("len(pulled2) = %d, want 2", len(pulled2))
	}
	fg.mu.Lock()
	secondPullBlobGets := fg.blobGetCalls - firstPullBlobGets
	secondPullContentGets := fg.contentGetCalls
	fg.mu.Unlock()
	if secondPullBlobGets != 0 || secondPullContentGets != 0 {
		t.Fatalf("second pull on unchanged HEAD made blobGet=%d contentGet=%d, want 0", secondPullBlobGets, secondPullContentGets)
	}

	// Remote adds a text clip -> HEAD changes; Pull fetches snapshot only (0 image downloads!).
	clips = append(clips, clip.Clip{
		ID: "t2", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("hello")),
		Text: "hello", CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second),
	})
	if err := syncerA.PushSnapshot(context.Background(), clips); err != nil {
		t.Fatalf("device A push text update: %v", err)
	}
	fg.mu.Lock()
	beforeThird := fg.blobGetCalls
	fg.mu.Unlock()

	pulled3, err := syncerB.PullSnapshot(context.Background())
	if err != nil {
		t.Fatalf("device B third pull: %v", err)
	}
	if len(pulled3) != 3 {
		t.Fatalf("len(pulled3) = %d, want 3", len(pulled3))
	}
	fg.mu.Lock()
	thirdBlobGets := fg.blobGetCalls - beforeThird
	thirdContentGets := fg.contentGetCalls
	thirdEnc404 := fg.enc404Calls
	thirdRepoGets := fg.repoGetCalls
	fg.mu.Unlock()
	// snapshot.json blob only = 1; both images hit local cache!
	if thirdBlobGets != 1 || thirdContentGets != 0 || thirdEnc404 != 0 || thirdRepoGets != 0 {
		t.Fatalf("third pull blobGet=%d contentGet=%d enc404=%d repoGet=%d, want 1/0/0/0", thirdBlobGets, thirdContentGets, thirdEnc404, thirdRepoGets)
	}
}

func TestPushSnapshotReadsImageFilePathFallbackAndEnforcesSizeLimit(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	fg.repoExists = true
	fg.repoPrivate = true

	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "gho_file_img")
	media := newMemMedia(t)
	s := NewSyncerWithConfig(sec, media, Config{
		APIBaseURL:   fg.server.URL,
		RepoFullName: fg.owner + "/" + fg.repoName,
	})

	dir := t.TempDir()
	smallImg := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("from-file-path")...)
	smallPath := filepath.Join(dir, "small.png")
	if err := os.WriteFile(smallPath, smallImg, 0o600); err != nil {
		t.Fatalf("write small.png: %v", err)
	}

	oversizedImg := make([]byte, DefaultMaxAutoImageBytes+1)
	copy(oversizedImg, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	oversizedPath := filepath.Join(dir, "huge.png")
	if err := os.WriteFile(oversizedPath, oversizedImg, 0o600); err != nil {
		t.Fatalf("write huge.png: %v", err)
	}

	missingPath := filepath.Join(dir, "gone.png")
	now := time.Now().UTC().Truncate(time.Second)

	hSmall := clip.ComputeHash(clip.KindImage, []byte(smallPath))
	hHuge := clip.ComputeHash(clip.KindImage, []byte(oversizedPath))
	hMissing := clip.ComputeHash(clip.KindImage, []byte(missingPath))

	clips := []clip.Clip{
		{ID: "i-small", Kind: clip.KindImage, Hash: hSmall, FilePath: smallPath, FileName: "small.png", FileSize: int64(len(smallImg)), CreatedAt: now, UpdatedAt: now},
		{ID: "i-huge", Kind: clip.KindImage, Hash: hHuge, FilePath: oversizedPath, FileName: "huge.png", FileSize: int64(len(oversizedImg)), CreatedAt: now, UpdatedAt: now},
		{ID: "i-missing", Kind: clip.KindImage, Hash: hMissing, FilePath: missingPath, FileName: "gone.png", FileSize: 123, CreatedAt: now, UpdatedAt: now},
	}

	if err := s.PushSnapshot(context.Background(), clips); err != nil {
		t.Fatalf("PushSnapshot: %v", err)
	}

	mediaB := newMemMedia(t)
	syncerB := NewSyncerWithConfig(sec, mediaB, Config{
		APIBaseURL:   fg.server.URL,
		RepoFullName: fg.owner + "/" + fg.repoName,
	})
	pulled, err := syncerB.PullSnapshot(context.Background())
	if err != nil {
		t.Fatalf("PullSnapshot: %v", err)
	}
	if len(pulled) != 1 {
		t.Fatalf("expected only small file-referenced image synced (oversized & missing skipped), got %d: %+v", len(pulled), pulled)
	}
	if pulled[0].Hash != hSmall || pulled[0].MediaPath == "" {
		t.Fatalf("unexpected synced clip: %+v", pulled[0])
	}
	gotBytes, err := mediaB.ReadMedia(pulled[0].MediaPath)
	if err != nil || !bytes.Equal(gotBytes, smallImg) {
		t.Fatalf("synced image bytes mismatch: err=%v len=%d want=%d", err, len(gotBytes), len(smallImg))
	}
}

func TestPushSnapshotPreservesNonSniffedImageExtensions(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	fg.repoExists = true
	fg.repoPrivate = true

	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "gho_ext_img")
	media := newMemMedia(t)
	s := NewSyncerWithConfig(sec, media, Config{
		APIBaseURL:   fg.server.URL,
		RepoFullName: fg.owner + "/" + fg.repoName,
	})

	dir := t.TempDir()
	svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"></svg>`)
	svgPath := filepath.Join(dir, "vector.SVG")
	if err := os.WriteFile(svgPath, svgBytes, 0o600); err != nil {
		t.Fatalf("write vector.SVG: %v", err)
	}
	bmpBytes := []byte{'B', 'M', 0x36, 0, 0, 0, 0, 0, 0, 0}
	bmpPath := filepath.Join(dir, "bitmap.bmp")
	if err := os.WriteFile(bmpPath, bmpBytes, 0o600); err != nil {
		t.Fatalf("write bitmap.bmp: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	hSVG := clip.ComputeHash(clip.KindImage, []byte(svgPath))
	hBMP := clip.ComputeHash(clip.KindImage, []byte(bmpPath))

	clips := []clip.Clip{
		{ID: "i-svg", Kind: clip.KindImage, Hash: hSVG, FilePath: svgPath, FileName: "vector.SVG", FileSize: int64(len(svgBytes)), CreatedAt: now, UpdatedAt: now},
		{ID: "i-bmp", Kind: clip.KindImage, Hash: hBMP, FilePath: bmpPath, FileName: "bitmap.bmp", FileSize: int64(len(bmpBytes)), CreatedAt: now, UpdatedAt: now},
	}

	if err := s.PushSnapshot(context.Background(), clips); err != nil {
		t.Fatalf("PushSnapshot: %v", err)
	}

	fg.mu.Lock()
	files := fg.currentFilesLocked("main")
	fg.mu.Unlock()

	if _, ok := files["media/"+hSVG+".svg"]; !ok {
		t.Fatalf("expected SVG uploaded as media/%s.svg, got files: %v", hSVG, files)
	}
	if _, ok := files["media/"+hBMP+".bmp"]; !ok {
		t.Fatalf("expected BMP uploaded as media/%s.bmp, got files: %v", hBMP, files)
	}
	if _, ok := files["media/"+hSVG+".png"]; ok {
		t.Fatalf("did not expect SVG uploaded with .png extension")
	}
	if _, ok := files["media/"+hBMP+".png"]; ok {
		t.Fatalf("did not expect BMP uploaded with .png extension")
	}
}

func TestHashFirstMediaReuseZeroReadsAndMissingLocalFile(t *testing.T) {
	for _, tc := range []struct {
		name string
		enc  bool
	}{
		{name: "plaintext", enc: false},
		{name: "encrypted", enc: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fg := newFakeGitHub(t, "alice", "gopaste-sync")
			sec := newMemSecrets()
			_ = sec.Set(context.Background(), SecretTokenKey, "gho_hashfirst")
			if tc.enc {
				_ = sec.Set(context.Background(), SecretPassphraseKey, "hash-pass")
			}
			media := newMemMedia(t)
			s := NewSyncerWithConfig(sec, media, Config{
				APIBaseURL:   fg.server.URL,
				RepoFullName: fg.owner + "/" + fg.repoName,
			})
			s.SetEncryptionEnabled(tc.enc)

			img1 := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("hf-one")...)
			img2 := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("hf-two")...)
			h1 := clip.ComputeHash(clip.KindImage, img1)
			h2 := clip.ComputeHash(clip.KindImage, img2)
			p1, err := media.SaveMedia(h1, img1)
			if err != nil {
				t.Fatalf("SaveMedia 1: %v", err)
			}
			p2, err := media.SaveMedia(h2, img2)
			if err != nil {
				t.Fatalf("SaveMedia 2: %v", err)
			}
			now := time.Now().UTC().Truncate(time.Second)

			clips := []clip.Clip{
				{ID: "i1", Kind: clip.KindImage, Hash: h1, MediaPath: p1, CreatedAt: now, UpdatedAt: now},
				{ID: "i2", Kind: clip.KindImage, Hash: h2, MediaPath: p2, CreatedAt: now, UpdatedAt: now},
			}
			if err := s.PushSnapshot(context.Background(), clips); err != nil {
				t.Fatalf("initial push: %v", err)
			}

			// Second push adds a text clip -> 0 ReadMedia calls, only snapshot blob uploaded.
			media.ResetReadCalls()
			fg.mu.Lock()
			fg.blobCreateCalls = 0
			fg.mu.Unlock()

			clips = append(clips, clip.Clip{
				ID: "t1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("delta")),
				Text: "delta", CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second),
			})
			if err := s.PushSnapshot(context.Background(), clips); err != nil {
				t.Fatalf("second push: %v", err)
			}
			if got := media.ReadCalls(); got != 0 {
				t.Fatalf("second push ReadMedia calls = %d, want 0", got)
			}
			fg.mu.Lock()
			secondBlobs := fg.blobCreateCalls
			fg.mu.Unlock()
			if secondBlobs != 1 {
				t.Fatalf("second push blobCreateCalls = %d, want 1 (snapshot only)", secondBlobs)
			}

			// Delete local file for img1 while remote blob still exists; push must keep img1
			// and preserve its MediaSize from cached snapshot without calling ReadMedia.
			media.DeleteMedia(p1)
			media.ResetReadCalls()
			fg.mu.Lock()
			fg.blobCreateCalls = 0
			fg.mu.Unlock()

			clips = append(clips, clip.Clip{
				ID: "t2", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("after-delete")),
				Text: "after-delete", CreatedAt: now.Add(2 * time.Second), UpdatedAt: now.Add(2 * time.Second),
			})
			if err := s.PushSnapshot(context.Background(), clips); err != nil {
				t.Fatalf("third push with missing local image: %v", err)
			}
			if got := media.ReadCalls(); got != 0 {
				t.Fatalf("third push ReadMedia calls = %d, want 0", got)
			}
			fg.mu.Lock()
			thirdBlobs := fg.blobCreateCalls
			files := fg.currentFilesLocked("main")
			snapName := snapshotPlainPath
			if tc.enc {
				snapName = snapshotEncPath
			}
			snapRaw := fg.blobs[files[snapName].SHA]
			fg.mu.Unlock()
			if thirdBlobs != 1 {
				t.Fatalf("third push blobCreateCalls = %d, want 1 (snapshot only)", thirdBlobs)
			}
			wantMediaPath := "media/" + h1 + ".png"
			if tc.enc {
				wantMediaPath += ".enc"
			}
			if _, ok := files[wantMediaPath]; !ok {
				t.Fatalf("expected remote media entry %q preserved when local file missing, got %v", wantMediaPath, files)
			}
			if tc.enc {
				var decErr error
				snapRaw, decErr = Decrypt(snapRaw, "hash-pass")
				if decErr != nil {
					t.Fatalf("decrypt snapshot: %v", decErr)
				}
			}
			var snap Snapshot
			if err := json.Unmarshal(snapRaw, &snap); err != nil {
				t.Fatalf("unmarshal snapshot: %v", err)
			}
			var foundImg1 *SnapshotClip
			for i := range snap.Clips {
				if snap.Clips[i].Hash == h1 {
					foundImg1 = &snap.Clips[i]
					break
				}
			}
			if foundImg1 == nil {
				t.Fatalf("expected img1 preserved in snapshot even though local file is missing")
			}
			if foundImg1.MediaSize != int64(len(img1)) {
				t.Fatalf("img1 MediaSize = %d, want %d (from cached snapshot)", foundImg1.MediaSize, len(img1))
			}

			// ForceRewriteSnapshot bypasses reuse and re-reads/re-uploads existing local img2.
			media.ResetReadCalls()
			fg.mu.Lock()
			fg.blobCreateCalls = 0
			fg.mu.Unlock()
			if err := s.ForceRewriteSnapshot(context.Background(), clips, nil); err != nil {
				t.Fatalf("force rewrite: %v", err)
			}
			if media.ReadCalls() == 0 {
				t.Fatal("expected ForceRewriteSnapshot to read local image bytes")
			}
			fg.mu.Lock()
			forceBlobs := fg.blobCreateCalls
			fg.mu.Unlock()
			// img1 is missing locally so skipped; img2 + snapshot = 2.
			if forceBlobs != 2 {
				t.Fatalf("force rewrite blobCreateCalls = %d, want 2 (img2 + snapshot)", forceBlobs)
			}
		})
	}
}

func TestNoOpPushSkip(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "gho_noop")
	media := newMemMedia(t)
	s := NewSyncerWithConfig(sec, media, Config{
		APIBaseURL:   fg.server.URL,
		RepoFullName: fg.owner + "/" + fg.repoName,
	})

	img := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("noop-img")...)
	hImg := clip.ComputeHash(clip.KindImage, img)
	pImg, _ := media.SaveMedia(hImg, img)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	cText := clip.Clip{ID: "t1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("hello")), Text: "hello", CreatedAt: now, UpdatedAt: now}
	cImg := clip.Clip{ID: "i1", Kind: clip.KindImage, Hash: hImg, MediaPath: pImg, OCRBlocks: []clip.OCRBlock{}, CreatedAt: now, UpdatedAt: now}
	deleted := map[string]time.Time{"gone-hash": now.Add(-time.Minute)}

	if err := s.PushSnapshotWithTombstones(context.Background(), []clip.Clip{cText, cImg}, deleted); err != nil {
		t.Fatalf("initial push: %v", err)
	}

	resetCounters := func() {
		media.ResetReadCalls()
		fg.mu.Lock()
		fg.blobCreateCalls = 0
		fg.treeCreateCalls = 0
		fg.commitCreateCalls = 0
		fg.refPatchCalls = 0
		fg.mu.Unlock()
	}

	// Reordered clips, nil OCRBlocks (equivalent to empty), identical tombstone -> MUST skip!
	resetCounters()
	cImgNilBlocks := cImg
	cImgNilBlocks.OCRBlocks = nil
	if err := s.PushSnapshotWithTombstones(context.Background(), []clip.Clip{cImgNilBlocks, cText}, map[string]time.Time{"gone-hash": now.Add(-time.Minute)}); err != nil {
		t.Fatalf("no-op push: %v", err)
	}
	fg.mu.Lock()
	if fg.blobCreateCalls != 0 || fg.treeCreateCalls != 0 || fg.commitCreateCalls != 0 || fg.refPatchCalls != 0 {
		fg.mu.Unlock()
		t.Fatalf("expected no-op push skipped, got blobs=%d trees=%d commits=%d refPatches=%d",
			fg.blobCreateCalls, fg.treeCreateCalls, fg.commitCreateCalls, fg.refPatchCalls)
	}
	fg.mu.Unlock()
	if media.ReadCalls() != 0 {
		t.Fatalf("expected 0 ReadMedia calls on no-op push, got %d", media.ReadCalls())
	}

	// Changed field (Pinned) -> MUST push!
	resetCounters()
	cTextPinned := cText
	cTextPinned.Pinned = true
	if err := s.PushSnapshotWithTombstones(context.Background(), []clip.Clip{cTextPinned, cImg}, deleted); err != nil {
		t.Fatalf("pinned push: %v", err)
	}
	fg.mu.Lock()
	if fg.blobCreateCalls != 1 || fg.treeCreateCalls != 1 || fg.commitCreateCalls != 1 || fg.refPatchCalls != 1 {
		fg.mu.Unlock()
		t.Fatalf("expected changed push to upload snapshot and commit, got blobs=%d trees=%d commits=%d refPatches=%d",
			fg.blobCreateCalls, fg.treeCreateCalls, fg.commitCreateCalls, fg.refPatchCalls)
	}
	fg.mu.Unlock()

	// Changed tombstone -> MUST push!
	resetCounters()
	deleted2 := map[string]time.Time{"gone-hash": now}
	if err := s.PushSnapshotWithTombstones(context.Background(), []clip.Clip{cTextPinned, cImg}, deleted2); err != nil {
		t.Fatalf("tombstone change push: %v", err)
	}
	fg.mu.Lock()
	if fg.blobCreateCalls != 1 || fg.commitCreateCalls != 1 || fg.refPatchCalls != 1 {
		fg.mu.Unlock()
		t.Fatalf("expected tombstone change to push, got blobs=%d commits=%d refPatches=%d",
			fg.blobCreateCalls, fg.commitCreateCalls, fg.refPatchCalls)
	}
	fg.mu.Unlock()
}

func TestPushThroughPullCacheHitAndInvalidation(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "gho_pushthrough")
	media := newMemMedia(t)
	s := NewSyncerWithConfig(sec, media, Config{
		APIBaseURL:   fg.server.URL,
		RepoFullName: fg.owner + "/" + fg.repoName,
	})

	img := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("pt-img")...)
	hImg := clip.ComputeHash(clip.KindImage, img)
	pImg, _ := media.SaveMedia(hImg, img)
	now := time.Now().UTC().Truncate(time.Second)
	clips := []clip.Clip{
		{ID: "i1", Kind: clip.KindImage, Hash: hImg, MediaPath: pImg, CreatedAt: now, UpdatedAt: now},
		{ID: "t1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("pt-text")), Text: "pt-text", CreatedAt: now, UpdatedAt: now},
	}

	if err := s.PushSnapshot(context.Background(), clips); err != nil {
		t.Fatalf("plaintext push: %v", err)
	}
	fg.mu.Lock()
	fg.blobGetCalls = 0
	fg.repoGetCalls = 0
	fg.enc404Calls = 0
	fg.mu.Unlock()

	pulled, err := s.PullSnapshot(context.Background())
	if err != nil {
		t.Fatalf("immediate pull after push: %v", err)
	}
	if len(pulled) != 2 {
		t.Fatalf("len(pulled) = %d, want 2", len(pulled))
	}
	fg.mu.Lock()
	if fg.blobGetCalls != 0 || fg.repoGetCalls != 0 || fg.enc404Calls != 0 {
		fg.mu.Unlock()
		t.Fatalf("expected push-through pull cache hit with 0 blobGet/repoGet/enc404, got %d/%d/%d",
			fg.blobGetCalls, fg.repoGetCalls, fg.enc404Calls)
	}
	fg.mu.Unlock()

	// Deleting local cached media invalidates the pull cache and re-downloads snapshot + image.
	media.DeleteMedia(pImg)
	pulled2, err := s.PullSnapshot(context.Background())
	if err != nil {
		t.Fatalf("pull after local media deleted: %v", err)
	}
	if len(pulled2) != 2 {
		t.Fatalf("len(pulled2) = %d, want 2", len(pulled2))
	}
	fg.mu.Lock()
	afterDelGets := fg.blobGetCalls
	fg.mu.Unlock()
	if afterDelGets != 2 {
		t.Fatalf("expected 2 blobGets (snapshot + deleted image) after local media removal, got %d", afterDelGets)
	}

	// Encrypted push populates pull cache with passphrase hash.
	_ = sec.Set(context.Background(), SecretPassphraseKey, "pass-1")
	s.SetEncryptionEnabled(true)
	if err := s.ForceRewriteSnapshot(context.Background(), clips, nil); err != nil {
		t.Fatalf("encrypted force push: %v", err)
	}
	fg.mu.Lock()
	fg.blobGetCalls = 0
	fg.mu.Unlock()

	if _, err := s.PullSnapshot(context.Background()); err != nil {
		t.Fatalf("immediate encrypted pull after push: %v", err)
	}
	fg.mu.Lock()
	if fg.blobGetCalls != 0 {
		fg.mu.Unlock()
		t.Fatalf("expected 0 blobGets after encrypted push, got %d", fg.blobGetCalls)
	}
	fg.mu.Unlock()

	// Changing passphrase invalidates the pull cache and fails decryption.
	_ = sec.Set(context.Background(), SecretPassphraseKey, "wrong-pass")
	if _, err := s.PullSnapshot(context.Background()); !errors.Is(err, ErrDecryptionFailed) {
		t.Fatalf("expected ErrDecryptionFailed after passphrase change, got %v", err)
	}
}

func TestStreamlinedTreeBasedPullPlaintextEncryptedAndErrors(t *testing.T) {
	t.Run("plaintext and encrypted pulls resolve snapshot from HEAD tree", func(t *testing.T) {
		fg := newFakeGitHub(t, "alice", "gopaste-sync")
		secA := newMemSecrets()
		_ = secA.Set(context.Background(), SecretTokenKey, "tok-a")
		mediaA := newMemMedia(t)
		sA := NewSyncerWithConfig(secA, mediaA, Config{APIBaseURL: fg.server.URL, RepoFullName: fg.owner + "/" + fg.repoName})
		now := time.Now().UTC().Truncate(time.Second)

		if err := sA.PushSnapshot(context.Background(), []clip.Clip{
			{ID: "t1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("plain")), Text: "plain", CreatedAt: now, UpdatedAt: now},
		}); err != nil {
			t.Fatalf("push plaintext: %v", err)
		}

		secB := newMemSecrets()
		_ = secB.Set(context.Background(), SecretTokenKey, "tok-b")
		sB := NewSyncerWithConfig(secB, newMemMedia(t), Config{APIBaseURL: fg.server.URL, RepoFullName: fg.owner + "/" + fg.repoName})
		fg.mu.Lock()
		fg.repoGetCalls = 0
		fg.enc404Calls = 0
		fg.contentGetCalls = 0
		fg.blobGetCalls = 0
		fg.mu.Unlock()

		got, err := sB.PullSnapshot(context.Background())
		if err != nil || len(got) != 1 || got[0].Text != "plain" {
			t.Fatalf("plaintext pull got=%+v err=%v", got, err)
		}
		fg.mu.Lock()
		if fg.repoGetCalls != 0 || fg.enc404Calls != 0 || fg.contentGetCalls != 0 || fg.blobGetCalls != 1 {
			fg.mu.Unlock()
			t.Fatalf("plaintext pull counters repoGet=%d enc404=%d contentGet=%d blobGet=%d, want 0/0/0/1",
				fg.repoGetCalls, fg.enc404Calls, fg.contentGetCalls, fg.blobGetCalls)
		}
		fg.mu.Unlock()

		// Switch remote to encrypted.
		_ = secA.Set(context.Background(), SecretPassphraseKey, "secret-123")
		sA.SetEncryptionEnabled(true)
		if err := sA.ForceRewriteSnapshot(context.Background(), []clip.Clip{
			{ID: "t2", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("enc")), Text: "enc", CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second)},
		}, nil); err != nil {
			t.Fatalf("push encrypted: %v", err)
		}

		_ = secB.Set(context.Background(), SecretPassphraseKey, "secret-123")
		fg.mu.Lock()
		fg.repoGetCalls = 0
		fg.contentGetCalls = 0
		fg.blobGetCalls = 0
		fg.mu.Unlock()

		got, err = sB.PullSnapshot(context.Background())
		if err != nil || len(got) != 1 || got[0].Text != "enc" {
			t.Fatalf("encrypted pull got=%+v err=%v", got, err)
		}
		fg.mu.Lock()
		if fg.repoGetCalls != 0 || fg.contentGetCalls != 0 || fg.blobGetCalls != 1 {
			fg.mu.Unlock()
			t.Fatalf("encrypted pull counters repoGet=%d contentGet=%d blobGet=%d, want 0/0/1",
				fg.repoGetCalls, fg.contentGetCalls, fg.blobGetCalls)
		}
		fg.mu.Unlock()
	})

	t.Run("missing repo or empty branch returns empty without error", func(t *testing.T) {
		for _, code := range []int{http.StatusNotFound, http.StatusConflict} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(code)
			}))
			sec := newMemSecrets()
			_ = sec.Set(context.Background(), SecretTokenKey, "tok")
			s := NewSyncerWithConfig(sec, newMemMedia(t), Config{APIBaseURL: srv.URL, RepoFullName: "alice/gopaste-sync"})
			clips, deleted, err := s.PullSnapshotWithTombstones(context.Background())
			srv.Close()
			if err != nil || len(clips) != 0 || len(deleted) != 0 {
				t.Fatalf("status %d: got clips=%v deleted=%v err=%v, want empty/nil", code, clips, deleted, err)
			}
		}
	})

	t.Run("real head ref errors propagate", func(t *testing.T) {
		for _, tc := range []struct {
			status  int
			wantErr func(error) bool
		}{
			{status: http.StatusUnauthorized, wantErr: func(e error) bool { return errors.Is(e, ErrUnauthorized) }},
			{status: http.StatusTooManyRequests, wantErr: func(e error) bool { var rl *RateLimitError; return errors.As(e, &rl) }},
			{status: http.StatusInternalServerError, wantErr: func(e error) bool { return e != nil }},
		} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
			}))
			sec := newMemSecrets()
			_ = sec.Set(context.Background(), SecretTokenKey, "tok")
			s := NewSyncerWithConfig(sec, newMemMedia(t), Config{APIBaseURL: srv.URL, RepoFullName: "alice/gopaste-sync"})
			_, _, err := s.PullSnapshotWithTombstones(context.Background())
			srv.Close()
			if !tc.wantErr(err) {
				t.Fatalf("status %d: unexpected err=%v", tc.status, err)
			}
		}
	})
}

func readFakeSnapshot(t *testing.T, fg *fakeGitHub, path string) Snapshot {
	t.Helper()
	fg.mu.Lock()
	defer fg.mu.Unlock()
	files := fg.currentFilesLocked("main")
	entry, ok := files[path]
	if !ok {
		t.Fatalf("snapshot %q not found in remote tree: %v", path, files)
	}
	var snap Snapshot
	if err := json.Unmarshal(fg.blobs[entry.SHA], &snap); err != nil {
		t.Fatalf("unmarshal snapshot %q: %v", path, err)
	}
	return snap
}

func TestIncrementalAddAndDeleteMinimalTreeEntries(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "gho_inc_tree")
	media := newMemMedia(t)
	s := NewSyncerWithConfig(sec, media, Config{
		APIBaseURL:   fg.server.URL,
		RepoFullName: fg.owner + "/" + fg.repoName,
	})

	img1 := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("inc-one")...)
	img2 := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("inc-two")...)
	h1 := clip.ComputeHash(clip.KindImage, img1)
	h2 := clip.ComputeHash(clip.KindImage, img2)
	p1, _ := media.SaveMedia(h1, img1)
	p2, _ := media.SaveMedia(h2, img2)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	// 1. Initial push on empty branch -> orphan compaction, counters = 0.
	c1 := clip.Clip{ID: "i1", Kind: clip.KindImage, Hash: h1, MediaPath: p1, CreatedAt: now, UpdatedAt: now}
	if err := s.PushSnapshot(context.Background(), []clip.Clip{c1}); err != nil {
		t.Fatalf("initial push: %v", err)
	}
	fg.mu.Lock()
	head1 := fg.refs["main"]
	tree1 := fg.commits[head1].Tree
	if fg.lastTreeReq.BaseTree != "" || len(fg.lastCommitReq.Parents) != 0 || !fg.lastRefPatch.Force {
		fg.mu.Unlock()
		t.Fatalf("initial push must be orphan compact: base_tree=%q parents=%v force=%v",
			fg.lastTreeReq.BaseTree, fg.lastCommitReq.Parents, fg.lastRefPatch.Force)
	}
	fg.mu.Unlock()
	snap1 := readFakeSnapshot(t, fg, snapshotPlainPath)
	if snap1.CommitsSinceCompact != 0 || snap1.DeletedMediaSinceCompact != 0 {
		t.Fatalf("initial snapshot counters = (%d, %d), want (0, 0)", snap1.CommitsSinceCompact, snap1.DeletedMediaSinceCompact)
	}

	// Add a manual upload under uploads/ (must remain untouched by incremental pushes).
	dir := t.TempDir()
	docPath := filepath.Join(dir, "keep.pdf")
	if err := os.WriteFile(docPath, []byte("keep-pdf"), 0o600); err != nil {
		t.Fatalf("write keep.pdf: %v", err)
	}
	if err := s.UploadMedia(context.Background(), clip.Clip{
		Kind:     clip.KindFile,
		Hash:     clip.ComputeHash(clip.KindFile, []byte("keep-pdf")),
		FilePath: docPath,
		FileName: "keep.pdf",
		FileSize: int64(len("keep-pdf")),
	}, DefaultMaxManualUploadBytes); err != nil {
		t.Fatalf("UploadMedia: %v", err)
	}
	fg.mu.Lock()
	headAfterUp := fg.refs["main"]
	treeAfterUp := fg.commits[headAfterUp].Tree
	fg.mu.Unlock()
	if _, err := s.PullSnapshot(context.Background()); err != nil {
		t.Fatalf("pull after upload: %v", err)
	}

	// 2. Incremental add (keep img1, add img2) -> treeReq MUST contain ONLY img2 + snapshot.json (NO img1, NO uploads/*).
	c2 := clip.Clip{ID: "i2", Kind: clip.KindImage, Hash: h2, MediaPath: p2, CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second)}
	if err := s.PushSnapshot(context.Background(), []clip.Clip{c1, c2}); err != nil {
		t.Fatalf("incremental add push: %v", err)
	}
	fg.mu.Lock()
	head2 := fg.refs["main"]
	tree2 := fg.commits[head2].Tree
	req2 := fg.lastTreeReq
	commit2 := fg.lastCommitReq
	patch2 := fg.lastRefPatch
	files2 := fg.currentFilesLocked("main")
	fg.mu.Unlock()
	if head1 == head2 || tree1 == tree2 {
		t.Fatal("expected new commit and tree after incremental add")
	}
	if req2.BaseTree != treeAfterUp {
		t.Fatalf("incremental add base_tree=%q, want %q", req2.BaseTree, treeAfterUp)
	}
	if len(commit2.Parents) != 1 || commit2.Parents[0] != headAfterUp {
		t.Fatalf("incremental add parents=%v, want [%q]", commit2.Parents, headAfterUp)
	}
	if patch2.Force {
		t.Fatal("incremental add must use force=false")
	}
	if len(req2.Tree) != 2 {
		t.Fatalf("incremental add tree entries len=%d, want 2 (img2 + snapshot.json), got %+v", len(req2.Tree), req2.Tree)
	}
	for _, e := range req2.Tree {
		if e.Path == "media/"+h1+".png" || strings.HasPrefix(e.Path, "uploads/") {
			t.Fatalf("incremental add must not resend unchanged entry %q", e.Path)
		}
		if e.SHA == nil {
			t.Fatalf("incremental add unexpected null SHA on %q", e.Path)
		}
	}
	if _, ok := files2["media/"+h1+".png"]; !ok {
		t.Fatal("expected img1 preserved via base_tree")
	}
	if _, ok := files2["media/"+h2+".png"]; !ok {
		t.Fatal("expected img2 present in tree")
	}
	var keptUpload bool
	for p := range files2 {
		if strings.HasPrefix(p, "uploads/") {
			keptUpload = true
		}
	}
	if !keptUpload {
		t.Fatal("expected uploads/* preserved via base_tree")
	}
	snap2 := readFakeSnapshot(t, fg, snapshotPlainPath)
	if snap2.CommitsSinceCompact != 1 || snap2.DeletedMediaSinceCompact != 0 {
		t.Fatalf("after incremental add counters = (%d, %d), want (1, 0)", snap2.CommitsSinceCompact, snap2.DeletedMediaSinceCompact)
	}

	// 3. Incremental delete (drop img1, keep img2) -> treeReq MUST contain ONLY snapshot.json + sha:null for img1.
	if err := s.PushSnapshot(context.Background(), []clip.Clip{c2}); err != nil {
		t.Fatalf("incremental delete push: %v", err)
	}
	fg.mu.Lock()
	req3 := fg.lastTreeReq
	commit3 := fg.lastCommitReq
	patch3 := fg.lastRefPatch
	files3 := fg.currentFilesLocked("main")
	fg.mu.Unlock()
	if req3.BaseTree != tree2 {
		t.Fatalf("incremental delete base_tree=%q, want %q", req3.BaseTree, tree2)
	}
	if len(commit3.Parents) != 1 || commit3.Parents[0] != head2 {
		t.Fatalf("incremental delete parents=%v, want [%q]", commit3.Parents, head2)
	}
	if patch3.Force {
		t.Fatal("incremental delete must use force=false")
	}
	if len(req3.Tree) != 2 {
		t.Fatalf("incremental delete tree entries len=%d, want 2 (snapshot.json + null img1), got %+v", len(req3.Tree), req3.Tree)
	}
	var sawNullImg1, sawSnap bool
	for _, e := range req3.Tree {
		if e.Path == "media/"+h1+".png" && e.SHA == nil {
			sawNullImg1 = true
		} else if e.Path == snapshotPlainPath && e.SHA != nil {
			sawSnap = true
		} else {
			t.Fatalf("unexpected delta entry in incremental delete: %+v", e)
		}
	}
	if !sawNullImg1 || !sawSnap {
		t.Fatalf("expected snapshot.json + sha:null img1, got sawSnap=%v sawNullImg1=%v", sawSnap, sawNullImg1)
	}
	if _, ok := files3["media/"+h1+".png"]; ok {
		t.Fatal("expected img1 deleted from resulting tree")
	}
	if _, ok := files3["media/"+h2+".png"]; !ok {
		t.Fatal("expected img2 preserved")
	}
	snap3 := readFakeSnapshot(t, fg, snapshotPlainPath)
	if snap3.CommitsSinceCompact != 2 || snap3.DeletedMediaSinceCompact != 1 {
		t.Fatalf("after incremental delete counters = (%d, %d), want (2, 1)", snap3.CommitsSinceCompact, snap3.DeletedMediaSinceCompact)
	}
}

func TestPeriodicOrphanCompactionThresholds(t *testing.T) {
	t.Run("commit count threshold triggers orphan compaction and preserves uploads", func(t *testing.T) {
		fg := newFakeGitHub(t, "alice", "gopaste-sync")
		sec := newMemSecrets()
		_ = sec.Set(context.Background(), SecretTokenKey, "gho_cmp_commit")
		media := newMemMedia(t)
		s := NewSyncerWithConfig(sec, media, Config{
			APIBaseURL:             fg.server.URL,
			RepoFullName:           fg.owner + "/" + fg.repoName,
			CompactCommitThreshold: 3,
		})
		if s.Config().CompactDeletedMediaThreshold != DefaultCompactDeletedMediaThreshold {
			t.Fatalf("default CompactDeletedMediaThreshold = %d, want %d", s.Config().CompactDeletedMediaThreshold, DefaultCompactDeletedMediaThreshold)
		}

		now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
		clips := []clip.Clip{{ID: "0", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("0")), Text: "0", CreatedAt: now, UpdatedAt: now}}
		// Push #1: initial orphan (counter = 0).
		if err := s.PushSnapshot(context.Background(), clips); err != nil {
			t.Fatalf("push 1: %v", err)
		}
		dir := t.TempDir()
		docPath := filepath.Join(dir, "keep.txt")
		_ = os.WriteFile(docPath, []byte("keep"), 0o600)
		if err := s.UploadMedia(context.Background(), clip.Clip{
			Kind: clip.KindFile, Hash: clip.ComputeHash(clip.KindFile, []byte("keep")),
			FilePath: docPath, FileName: "keep.txt", FileSize: 4,
		}, DefaultMaxManualUploadBytes); err != nil {
			t.Fatalf("UploadMedia: %v", err)
		}
		if _, err := s.PullSnapshot(context.Background()); err != nil {
			t.Fatalf("pull after upload: %v", err)
		}

		// Push #2 (0+1=1 < 3) and Push #3 (1+1=2 < 3) -> incremental.
		for i := 1; i <= 2; i++ {
			txt := fmt.Sprintf("%d", i)
			clips = append(clips, clip.Clip{ID: txt, Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte(txt)), Text: txt, CreatedAt: now.Add(time.Duration(i) * time.Second), UpdatedAt: now.Add(time.Duration(i) * time.Second)})
			if err := s.PushSnapshot(context.Background(), clips); err != nil {
				t.Fatalf("push %d: %v", i+1, err)
			}
			fg.mu.Lock()
			if fg.lastTreeReq.BaseTree == "" || len(fg.lastCommitReq.Parents) != 1 || fg.lastRefPatch.Force {
				fg.mu.Unlock()
				t.Fatalf("push %d expected incremental, got base_tree=%q parents=%v force=%v", i+1, fg.lastTreeReq.BaseTree, fg.lastCommitReq.Parents, fg.lastRefPatch.Force)
			}
			fg.mu.Unlock()
			snap := readFakeSnapshot(t, fg, snapshotPlainPath)
			if snap.CommitsSinceCompact != i {
				t.Fatalf("push %d CommitsSinceCompact=%d, want %d", i+1, snap.CommitsSinceCompact, i)
			}
		}

		// Push #4 (2+1=3 >= 3) -> orphan compaction! Counters reset to 0, uploads/* preserved.
		clips = append(clips, clip.Clip{ID: "3", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("3")), Text: "3", CreatedAt: now.Add(3 * time.Second), UpdatedAt: now.Add(3 * time.Second)})
		if err := s.PushSnapshot(context.Background(), clips); err != nil {
			t.Fatalf("push 4 (compact): %v", err)
		}
		fg.mu.Lock()
		if fg.lastTreeReq.BaseTree != "" || len(fg.lastCommitReq.Parents) != 0 || !fg.lastRefPatch.Force {
			fg.mu.Unlock()
			t.Fatalf("push 4 expected orphan compaction, got base_tree=%q parents=%v force=%v", fg.lastTreeReq.BaseTree, fg.lastCommitReq.Parents, fg.lastRefPatch.Force)
		}
		files := fg.currentFilesLocked("main")
		fg.mu.Unlock()
		var keptUpload bool
		for p := range files {
			if strings.HasPrefix(p, "uploads/") {
				keptUpload = true
			}
		}
		if !keptUpload {
			t.Fatalf("expected uploads/* preserved after periodic compaction, got %v", files)
		}
		snap := readFakeSnapshot(t, fg, snapshotPlainPath)
		if snap.CommitsSinceCompact != 0 || snap.DeletedMediaSinceCompact != 0 {
			t.Fatalf("after compaction counters = (%d, %d), want (0, 0)", snap.CommitsSinceCompact, snap.DeletedMediaSinceCompact)
		}
	})

	t.Run("deleted media threshold triggers orphan compaction and resets counters", func(t *testing.T) {
		fg := newFakeGitHub(t, "alice", "gopaste-sync")
		sec := newMemSecrets()
		_ = sec.Set(context.Background(), SecretTokenKey, "gho_cmp_del")
		media := newMemMedia(t)
		s := NewSyncerWithConfig(sec, media, Config{
			APIBaseURL:                   fg.server.URL,
			RepoFullName:                 fg.owner + "/" + fg.repoName,
			CompactCommitThreshold:       50,
			CompactDeletedMediaThreshold: 2,
		})

		now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
		imgA := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("del-a")...)
		imgB := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("del-b")...)
		hA := clip.ComputeHash(clip.KindImage, imgA)
		hB := clip.ComputeHash(clip.KindImage, imgB)
		pA, _ := media.SaveMedia(hA, imgA)
		pB, _ := media.SaveMedia(hB, imgB)
		cA := clip.Clip{ID: "a", Kind: clip.KindImage, Hash: hA, MediaPath: pA, CreatedAt: now, UpdatedAt: now}
		cB := clip.Clip{ID: "b", Kind: clip.KindImage, Hash: hB, MediaPath: pB, CreatedAt: now, UpdatedAt: now}

		// Push #1: initial with 2 images (orphan, counters = 0).
		if err := s.PushSnapshot(context.Background(), []clip.Clip{cA, cB}); err != nil {
			t.Fatalf("push 1: %v", err)
		}
		// Push #2: delete 1 image (0+1=1 < 2) -> incremental.
		if err := s.PushSnapshot(context.Background(), []clip.Clip{cB}); err != nil {
			t.Fatalf("push 2: %v", err)
		}
		fg.mu.Lock()
		if fg.lastTreeReq.BaseTree == "" || len(fg.lastCommitReq.Parents) != 1 || fg.lastRefPatch.Force {
			fg.mu.Unlock()
			t.Fatalf("push 2 expected incremental, got base_tree=%q parents=%v force=%v", fg.lastTreeReq.BaseTree, fg.lastCommitReq.Parents, fg.lastRefPatch.Force)
		}
		fg.mu.Unlock()
		snap2 := readFakeSnapshot(t, fg, snapshotPlainPath)
		if snap2.CommitsSinceCompact != 1 || snap2.DeletedMediaSinceCompact != 1 {
			t.Fatalf("push 2 counters = (%d, %d), want (1, 1)", snap2.CommitsSinceCompact, snap2.DeletedMediaSinceCompact)
		}

		// Push #3: delete 2nd image (1+1=2 >= 2) -> orphan compaction!
		if err := s.PushSnapshot(context.Background(), nil); err != nil {
			t.Fatalf("push 3 (compact): %v", err)
		}
		fg.mu.Lock()
		if fg.lastTreeReq.BaseTree != "" || len(fg.lastCommitReq.Parents) != 0 || !fg.lastRefPatch.Force {
			fg.mu.Unlock()
			t.Fatalf("push 3 expected orphan compaction, got base_tree=%q parents=%v force=%v", fg.lastTreeReq.BaseTree, fg.lastCommitReq.Parents, fg.lastRefPatch.Force)
		}
		files := fg.currentFilesLocked("main")
		fg.mu.Unlock()
		if len(files) != 1 {
			t.Fatalf("expected only snapshot.json after compaction, got %v", files)
		}
		snap3 := readFakeSnapshot(t, fg, snapshotPlainPath)
		if snap3.CommitsSinceCompact != 0 || snap3.DeletedMediaSinceCompact != 0 {
			t.Fatalf("push 3 counters = (%d, %d), want (0, 0)", snap3.CommitsSinceCompact, snap3.DeletedMediaSinceCompact)
		}
	})

	t.Run("defaults are 50 and 20", func(t *testing.T) {
		if DefaultCompactCommitThreshold != 50 || DefaultCompactDeletedMediaThreshold != 20 {
			t.Fatalf("defaults = (%d, %d), want (50, 20)", DefaultCompactCommitThreshold, DefaultCompactDeletedMediaThreshold)
		}
		s := NewSyncerWithConfig(nil, nil, Config{})
		if s.Config().CompactCommitThreshold != 50 || s.Config().CompactDeletedMediaThreshold != 20 {
			t.Fatalf("effective defaults = (%d, %d), want (50, 20)", s.Config().CompactCommitThreshold, s.Config().CompactDeletedMediaThreshold)
		}
	})
}

func TestNonFastForwardRejectionInvalidatesCacheAndMergesSafely(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "gho_nff")
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	syncA := NewSyncerWithConfig(sec, newMemMedia(t), Config{
		APIBaseURL:   fg.server.URL,
		RepoFullName: fg.owner + "/" + fg.repoName,
	})
	syncB := NewSyncerWithConfig(sec, newMemMedia(t), Config{
		APIBaseURL:   fg.server.URL,
		RepoFullName: fg.owner + "/" + fg.repoName,
	})

	baseClip := clip.Clip{ID: "base", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("base")), Text: "base", CreatedAt: now, UpdatedAt: now}
	if err := syncA.PushSnapshot(context.Background(), []clip.Clip{baseClip}); err != nil {
		t.Fatalf("initial push by A: %v", err)
	}
	if _, err := syncB.PullSnapshot(context.Background()); err != nil {
		t.Fatalf("initial pull by B: %v", err)
	}

	// Device B pushes concurrently, advancing remote HEAD.
	clipB := clip.Clip{ID: "b", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("from-b")), Text: "from-b", CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second)}
	if err := syncB.PushSnapshot(context.Background(), []clip.Clip{baseClip, clipB}); err != nil {
		t.Fatalf("concurrent push by B: %v", err)
	}
	fg.mu.Lock()
	headB := fg.refs["main"]
	fg.mu.Unlock()

	// To simulate the TOCTOU race between A's GET /refs and A's PATCH /refs,
	// inject B's ref advance right after A creates its commit (just before A's PATCH /refs).
	var injected bool
	raceSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !injected && r.Method == http.MethodPatch && strings.Contains(r.URL.Path, "/git/refs/heads/") {
			injected = true
			// Advance remote ref to a sibling commit so A's PATCH is non-fast-forward.
			fg.mu.Lock()
			raceCommit := fakeCommit{Message: "race", Tree: fg.commits[headB].Tree, Parents: []string{headB}}
			raceBuf, _ := json.Marshal(raceCommit)
			raceSHA := shaOf(raceBuf)
			fg.commits[raceSHA] = raceCommit
			fg.refs["main"] = raceSHA
			fg.mu.Unlock()
		}
		fg.serveHTTP(w, r)
	}))
	defer raceSrv.Close()

	syncA.cfg.APIBaseURL = raceSrv.URL
	clipA := clip.Clip{ID: "a", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("from-a")), Text: "from-a", CreatedAt: now.Add(2 * time.Second), UpdatedAt: now.Add(2 * time.Second)}
	err := syncA.PushSnapshot(context.Background(), []clip.Clip{baseClip, clipA})
	if err == nil {
		t.Fatal("expected non-fast-forward error on concurrent push, got nil")
	}
	fg.mu.Lock()
	headAfterFail := fg.refs["main"]
	forceAttempted := fg.lastRefPatch.Force
	fg.mu.Unlock()
	if forceAttempted {
		t.Fatal("expected incremental push NOT to force-overwrite remote ref")
	}
	if headAfterFail == headB {
		t.Fatal("expected concurrent race commit to remain HEAD")
	}
	// Verify pull cache was invalidated: next pull fetches remote snapshot and sees clipB.
	syncA.cfg.APIBaseURL = fg.server.URL
	pulled, err := syncA.PullSnapshot(context.Background())
	if err != nil {
		t.Fatalf("pull after NFF failure: %v", err)
	}
	merged := MergeClips(pulled, []clip.Clip{clipA})
	if len(merged) != 3 {
		t.Fatalf("expected 3 merged clips (base, from-a, from-b), got %+v", merged)
	}
	if err := syncA.PushSnapshot(context.Background(), merged); err != nil {
		t.Fatalf("retry push after pull+merge: %v", err)
	}
	finalPulled, err := syncB.PullSnapshot(context.Background())
	if err != nil {
		t.Fatalf("final pull by B: %v", err)
	}
	if len(finalPulled) != 3 {
		t.Fatalf("expected 3 clips synced across A and B, got %+v", finalPulled)
	}
}

func TestLegacySnapshotWithoutCountersTransitionsIncrementally(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "gho_legacy")
	media := newMemMedia(t)
	s := NewSyncerWithConfig(sec, media, Config{
		APIBaseURL:   fg.server.URL,
		RepoFullName: fg.owner + "/" + fg.repoName,
	})

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	legacyJSON := fmt.Sprintf(`{"version":1,"updated_at":%q,"clips":[{"id":"old","kind":"text","hash":%q,"text":"legacy","created_at":%q,"updated_at":%q}]}`,
		now.Format(time.RFC3339), clip.ComputeHash(clip.KindText, []byte("legacy")), now.Format(time.RFC3339), now.Format(time.RFC3339))
	blobSHA := shaOf([]byte(legacyJSON))
	treeEntries := []fakeTreeEntry{{Path: snapshotPlainPath, Mode: "100644", Type: "blob", SHA: blobSHA}}
	treeBuf, _ := json.Marshal(treeEntries)
	treeSHA := shaOf(treeBuf)
	commit := fakeCommit{Message: "legacy single commit", Tree: treeSHA, Parents: []string{}}
	commitBuf, _ := json.Marshal(commit)
	commitSHA := shaOf(commitBuf)
	fg.mu.Lock()
	fg.blobs[blobSHA] = []byte(legacyJSON)
	fg.trees[treeSHA] = treeEntries
	fg.commits[commitSHA] = commit
	fg.refs["main"] = commitSHA
	fg.mu.Unlock()

	pulled, err := s.PullSnapshot(context.Background())
	if err != nil || len(pulled) != 1 || pulled[0].Text != "legacy" {
		t.Fatalf("pull legacy snapshot: pulled=%+v err=%v", pulled, err)
	}
	next := append(pulled, clip.Clip{ID: "new", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("next")), Text: "next", CreatedAt: now.Add(time.Minute), UpdatedAt: now.Add(time.Minute)})
	if err := s.PushSnapshot(context.Background(), next); err != nil {
		t.Fatalf("push after legacy snapshot: %v", err)
	}
	fg.mu.Lock()
	treeReq := fg.lastTreeReq
	commitReq := fg.lastCommitReq
	patchReq := fg.lastRefPatch
	fg.mu.Unlock()
	if treeReq.BaseTree != treeSHA {
		t.Fatalf("expected incremental base_tree=%q after legacy snapshot, got %q", treeSHA, treeReq.BaseTree)
	}
	if len(commitReq.Parents) != 1 || commitReq.Parents[0] != commitSHA {
		t.Fatalf("expected parents=[%q] after legacy snapshot, got %v", commitSHA, commitReq.Parents)
	}
	if patchReq.Force {
		t.Fatal("expected force=false after legacy snapshot")
	}
	snap := readFakeSnapshot(t, fg, snapshotPlainPath)
	if snap.CommitsSinceCompact != 1 || snap.DeletedMediaSinceCompact != 0 {
		t.Fatalf("after legacy transition counters = (%d, %d), want (1, 0)", snap.CommitsSinceCompact, snap.DeletedMediaSinceCompact)
	}
}

func TestPushThroughCacheHealsMissingLocalImageWithEmptyMediaPath(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "gho_heal_empty")
	media := newMemMedia(t)
	s := NewSyncerWithConfig(sec, media, Config{
		APIBaseURL:   fg.server.URL,
		RepoFullName: fg.owner + "/" + fg.repoName,
	})

	img := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, []byte("heal-me")...)
	hImg := clip.ComputeHash(clip.KindImage, img)
	pImg, err := media.SaveMedia(hImg, img)
	if err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)

	// Push #1 uploads the image.
	if err := s.PushSnapshot(context.Background(), []clip.Clip{
		{ID: "i1", Kind: clip.KindImage, Hash: hImg, MediaPath: pImg, CreatedAt: now, UpdatedAt: now},
	}); err != nil {
		t.Fatalf("initial push: %v", err)
	}

	// Delete the local image and push with MediaPath="" (reused hash-first on remote).
	media.DeleteMedia(pImg)
	if err := s.PushSnapshot(context.Background(), []clip.Clip{
		{ID: "i1", Kind: clip.KindImage, Hash: hImg, MediaPath: "", CreatedAt: now, UpdatedAt: now},
		{ID: "t1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("note")), Text: "note", CreatedAt: now, UpdatedAt: now},
	}); err != nil {
		t.Fatalf("hash-first push with empty MediaPath: %v", err)
	}

	fg.mu.Lock()
	fg.blobGetCalls = 0
	fg.mu.Unlock()

	// Next pull MUST NOT short-circuit on push-through cache; it must re-download the image.
	pulled, err := s.PullSnapshot(context.Background())
	if err != nil {
		t.Fatalf("pull after missing local image: %v", err)
	}
	fg.mu.Lock()
	gets := fg.blobGetCalls
	fg.mu.Unlock()
	if gets != 2 {
		t.Fatalf("expected 2 blobGets (snapshot + missing image), got %d", gets)
	}
	var healedPath string
	for _, c := range pulled {
		if c.Hash == hImg {
			healedPath = c.MediaPath
		}
	}
	if healedPath == "" {
		t.Fatal("expected pulled image to have healed MediaPath")
	}
	if _, statErr := os.Stat(healedPath); statErr != nil {
		t.Fatalf("expected healed image file on disk: %v", statErr)
	}
}

func TestDirectPushAfterUploadMediaPreservesCompactionCounters(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "gho_upload_cnt")
	media := newMemMedia(t)
	s := NewSyncerWithConfig(sec, media, Config{
		APIBaseURL:             fg.server.URL,
		RepoFullName:           fg.owner + "/" + fg.repoName,
		CompactCommitThreshold: 3,
	})

	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	clips := []clip.Clip{{ID: "0", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("0")), Text: "0", CreatedAt: now, UpdatedAt: now}}
	// Push #1: initial orphan (counter = 0).
	if err := s.PushSnapshot(context.Background(), clips); err != nil {
		t.Fatalf("push 1: %v", err)
	}
	// Push #2: incremental (counter = 1).
	clips = append(clips, clip.Clip{ID: "1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("1")), Text: "1", CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second)})
	if err := s.PushSnapshot(context.Background(), clips); err != nil {
		t.Fatalf("push 2: %v", err)
	}

	// UploadMedia advances remote HEAD without updating s.cache.headSHA.
	dir := t.TempDir()
	docPath := filepath.Join(dir, "keep.txt")
	if err := os.WriteFile(docPath, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write keep.txt: %v", err)
	}
	if err := s.UploadMedia(context.Background(), clip.Clip{
		Kind: clip.KindFile, Hash: clip.ComputeHash(clip.KindFile, []byte("keep")),
		FilePath: docPath, FileName: "keep.txt", FileSize: 4,
	}, DefaultMaxManualUploadBytes); err != nil {
		t.Fatalf("UploadMedia: %v", err)
	}

	// Direct PushSnapshot #3 with NO intervening PullSnapshot:
	// must read counter=1 from remote snapshot blob -> 1+1=2 < 3 (incremental, counter=2).
	clips = append(clips, clip.Clip{ID: "2", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("2")), Text: "2", CreatedAt: now.Add(2 * time.Second), UpdatedAt: now.Add(2 * time.Second)})
	if err := s.PushSnapshot(context.Background(), clips); err != nil {
		t.Fatalf("push 3: %v", err)
	}
	fg.mu.Lock()
	if fg.lastTreeReq.BaseTree == "" || len(fg.lastCommitReq.Parents) != 1 || fg.lastRefPatch.Force {
		fg.mu.Unlock()
		t.Fatalf("push 3 expected incremental, got base_tree=%q parents=%v force=%v", fg.lastTreeReq.BaseTree, fg.lastCommitReq.Parents, fg.lastRefPatch.Force)
	}
	fg.mu.Unlock()
	if snap := readFakeSnapshot(t, fg, snapshotPlainPath); snap.CommitsSinceCompact != 2 {
		t.Fatalf("push 3 CommitsSinceCompact = %d, want 2", snap.CommitsSinceCompact)
	}

	// Direct PushSnapshot #4 after another UploadMedia -> 2+1=3 >= 3 triggers compaction!
	docPath2 := filepath.Join(dir, "keep2.txt")
	if err := os.WriteFile(docPath2, []byte("keep2"), 0o600); err != nil {
		t.Fatalf("write keep2.txt: %v", err)
	}
	if err := s.UploadMedia(context.Background(), clip.Clip{
		Kind: clip.KindFile, Hash: clip.ComputeHash(clip.KindFile, []byte("keep2")),
		FilePath: docPath2, FileName: "keep2.txt", FileSize: 5,
	}, DefaultMaxManualUploadBytes); err != nil {
		t.Fatalf("UploadMedia 2: %v", err)
	}
	clips = append(clips, clip.Clip{ID: "3", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("3")), Text: "3", CreatedAt: now.Add(3 * time.Second), UpdatedAt: now.Add(3 * time.Second)})
	if err := s.PushSnapshot(context.Background(), clips); err != nil {
		t.Fatalf("push 4 (compact): %v", err)
	}
	fg.mu.Lock()
	if fg.lastTreeReq.BaseTree != "" || len(fg.lastCommitReq.Parents) != 0 || !fg.lastRefPatch.Force {
		fg.mu.Unlock()
		t.Fatalf("push 4 expected orphan compaction, got base_tree=%q parents=%v force=%v", fg.lastTreeReq.BaseTree, fg.lastCommitReq.Parents, fg.lastRefPatch.Force)
	}
	files := fg.currentFilesLocked("main")
	fg.mu.Unlock()
	if snap := readFakeSnapshot(t, fg, snapshotPlainPath); snap.CommitsSinceCompact != 0 {
		t.Fatalf("push 4 CommitsSinceCompact = %d, want 0", snap.CommitsSinceCompact)
	}
	uploadCount := 0
	for p := range files {
		if strings.HasPrefix(p, "uploads/") {
			uploadCount++
		}
	}
	if uploadCount != 2 {
		t.Fatalf("expected 2 uploads/* preserved after compaction, got files=%v", files)
	}
}

func TestConcurrentInvalidationPreventsStaleCacheOverwrite(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	c1 := clip.Clip{ID: "c1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("hello")), Text: "hello", CreatedAt: now, UpdatedAt: now}

	t.Run("in-flight pull does not overwrite SetEncryptionEnabled", func(t *testing.T) {
		fg := newFakeGitHub(t, "alice", "gopaste-sync")
		sec := newMemSecrets()
		_ = sec.Set(context.Background(), SecretTokenKey, "gho_race_pull")
		seedSyncer := NewSyncerWithConfig(sec, newMemMedia(t), Config{
			APIBaseURL:   fg.server.URL,
			RepoFullName: fg.owner + "/" + fg.repoName,
		})
		if err := seedSyncer.PushSnapshot(context.Background(), []clip.Clip{c1}); err != nil {
			t.Fatalf("seed push: %v", err)
		}

		entered := make(chan struct{}, 1)
		release := make(chan struct{})
		gateSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/git/blobs/") {
				select {
				case entered <- struct{}{}:
				default:
				}
				<-release
			}
			fg.serveHTTP(w, r)
		}))
		defer gateSrv.Close()

		s := NewSyncerWithConfig(sec, newMemMedia(t), Config{
			APIBaseURL:   gateSrv.URL,
			RepoFullName: fg.owner + "/" + fg.repoName,
		})
		errCh := make(chan error, 1)
		go func() {
			_, err := s.PullSnapshot(context.Background())
			errCh <- err
		}()
		<-entered
		s.SetEncryptionEnabled(true)
		close(release)
		if err := <-errCh; err != nil {
			t.Fatalf("pull: %v", err)
		}
		s.mu.RLock()
		head := s.cache.headSHA
		s.mu.RUnlock()
		if head != "" {
			t.Fatalf("expected stale pull cache write discarded after SetEncryptionEnabled, got headSHA=%q", head)
		}
	})

	t.Run("in-flight push does not overwrite ResetSession", func(t *testing.T) {
		fg := newFakeGitHub(t, "alice", "gopaste-sync")
		sec := newMemSecrets()
		_ = sec.Set(context.Background(), SecretTokenKey, "gho_race_push")

		entered := make(chan struct{}, 1)
		release := make(chan struct{})
		gateSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPatch && strings.Contains(r.URL.Path, "/git/refs/heads/") {
				select {
				case entered <- struct{}{}:
				default:
				}
				<-release
			}
			fg.serveHTTP(w, r)
		}))
		defer gateSrv.Close()

		s := NewSyncerWithConfig(sec, newMemMedia(t), Config{
			APIBaseURL:   gateSrv.URL,
			RepoFullName: fg.owner + "/" + fg.repoName,
		})
		// Seed initial commit so push uses PATCH /git/refs/heads/main.
		fgSeed := NewSyncerWithConfig(sec, newMemMedia(t), Config{
			APIBaseURL:   fg.server.URL,
			RepoFullName: fg.owner + "/" + fg.repoName,
		})
		if err := fgSeed.PushSnapshot(context.Background(), []clip.Clip{c1}); err != nil {
			t.Fatalf("seed push: %v", err)
		}

		c2 := clip.Clip{ID: "c2", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("world")), Text: "world", CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second)}
		errCh := make(chan error, 1)
		go func() {
			errCh <- s.PushSnapshot(context.Background(), []clip.Clip{c1, c2})
		}()
		<-entered
		s.ResetSession()
		close(release)
		if err := <-errCh; err != nil {
			t.Fatalf("push: %v", err)
		}
		s.mu.RLock()
		head := s.cache.headSHA
		s.mu.RUnlock()
		if head != "" {
			t.Fatalf("expected stale push cache write discarded after ResetSession, got headSHA=%q", head)
		}
	})
}

func TestTruncatedTreePreventsDestructiveOrphanCompaction(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "gho_trunc")
	_ = sec.Set(context.Background(), SecretPassphraseKey, "trunc-pass")
	media := newMemMedia(t)

	// Wrap fakeGitHub so GET /git/trees/* hides uploads/* and reports truncated=true.
	truncSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/git/trees/") {
			sha := strings.TrimPrefix(r.URL.Path, fmt.Sprintf("/repos/%s/%s/git/trees/", fg.owner, fg.repoName))
			fg.mu.Lock()
			entries, ok := fg.trees[sha]
			fg.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			var filtered []fakeTreeEntry
			for _, e := range entries {
				if !strings.HasPrefix(e.Path, "uploads/") {
					filtered = append(filtered, e)
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sha":       sha,
				"tree":      filtered,
				"truncated": true,
			})
			return
		}
		fg.serveHTTP(w, r)
	}))
	defer truncSrv.Close()

	// Seed repo with snapshot.json + uploads/keep.bin via non-truncated endpoint.
	seeder := NewSyncerWithConfig(sec, media, Config{
		APIBaseURL:             fg.server.URL,
		RepoFullName:           fg.owner + "/" + fg.repoName,
		CompactCommitThreshold: 2,
	})
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	c1 := clip.Clip{ID: "c1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("one")), Text: "one", CreatedAt: now, UpdatedAt: now}
	if err := seeder.PushSnapshot(context.Background(), []clip.Clip{c1}); err != nil {
		t.Fatalf("seed push: %v", err)
	}
	dir := t.TempDir()
	docPath := filepath.Join(dir, "keep.bin")
	if err := os.WriteFile(docPath, []byte("binary"), 0o600); err != nil {
		t.Fatalf("write keep.bin: %v", err)
	}
	if err := seeder.UploadMedia(context.Background(), clip.Clip{
		Kind: clip.KindFile, Hash: clip.ComputeHash(clip.KindFile, []byte("binary")),
		FilePath: docPath, FileName: "keep.bin", FileSize: 6,
	}, DefaultMaxManualUploadBytes); err != nil {
		t.Fatalf("UploadMedia: %v", err)
	}
	// Advance commits_since_compact to 1 so the next push reaches threshold=2.
	c2 := clip.Clip{ID: "c2", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("two")), Text: "two", CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second)}
	if err := seeder.PushSnapshot(context.Background(), []clip.Clip{c1, c2}); err != nil {
		t.Fatalf("push 2: %v", err)
	}

	s := NewSyncerWithConfig(sec, media, Config{
		APIBaseURL:             truncSrv.URL,
		RepoFullName:           fg.owner + "/" + fg.repoName,
		CompactCommitThreshold: 2,
	})

	// 1. Periodic compaction on truncated tree MUST stay incremental and preserve uploads/*.
	c3 := clip.Clip{ID: "c3", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("three")), Text: "three", CreatedAt: now.Add(2 * time.Second), UpdatedAt: now.Add(2 * time.Second)}
	if err := s.PushSnapshot(context.Background(), []clip.Clip{c1, c2, c3}); err != nil {
		t.Fatalf("incremental push on truncated tree: %v", err)
	}
	fg.mu.Lock()
	if fg.lastTreeReq.BaseTree == "" || len(fg.lastCommitReq.Parents) != 1 || fg.lastRefPatch.Force {
		fg.mu.Unlock()
		t.Fatalf("expected periodic compaction skipped on truncated tree, got base_tree=%q parents=%v force=%v",
			fg.lastTreeReq.BaseTree, fg.lastCommitReq.Parents, fg.lastRefPatch.Force)
	}
	files := fg.currentFilesLocked("main")
	fg.mu.Unlock()
	var keptUpload bool
	for p := range files {
		if strings.HasPrefix(p, "uploads/") {
			keptUpload = true
		}
	}
	if !keptUpload {
		t.Fatalf("expected unseen uploads/* preserved on truncated tree, got files=%v", files)
	}

	// 2. Forced orphan compaction on truncated tree MUST return an error.
	if err := s.ForceRewriteSnapshot(context.Background(), []clip.Clip{c1, c2, c3}, nil); err == nil {
		t.Fatal("expected ForceRewriteSnapshot to fail on truncated tree")
	}

	// 3. Encryption format switch (hasOtherSnap) on truncated tree MUST return an error.
	s.SetEncryptionEnabled(true)
	if err := s.PushSnapshot(context.Background(), []clip.Clip{c1, c2, c3}); err == nil {
		t.Fatal("expected PushSnapshot format switch to fail on truncated tree")
	}
}

func TestPullMissingRepoOrEmptyBranchClearsStaleCache(t *testing.T) {
	fg := newFakeGitHub(t, "alice", "gopaste-sync")
	sec := newMemSecrets()
	_ = sec.Set(context.Background(), SecretTokenKey, "gho_clear_cache")
	s := NewSyncerWithConfig(sec, newMemMedia(t), Config{
		APIBaseURL:   fg.server.URL,
		RepoFullName: fg.owner + "/" + fg.repoName,
	})

	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	c1 := clip.Clip{ID: "c1", Kind: clip.KindText, Hash: clip.ComputeHash(clip.KindText, []byte("cached")), Text: "cached", CreatedAt: now, UpdatedAt: now}
	if err := s.PushSnapshot(context.Background(), []clip.Clip{c1}); err != nil {
		t.Fatalf("push: %v", err)
	}
	s.mu.RLock()
	before := s.cache.headSHA
	s.mu.RUnlock()
	if before == "" {
		t.Fatal("expected populated cache after push")
	}

	// Delete the branch ref so remote HEAD returns 404.
	fg.mu.Lock()
	delete(fg.refs, "main")
	fg.mu.Unlock()

	pulled, _, err := s.PullSnapshotWithTombstones(context.Background())
	if err != nil {
		t.Fatalf("pull on missing branch: %v", err)
	}
	if pulled != nil {
		t.Fatalf("expected nil clips on missing branch, got %+v", pulled)
	}
	s.mu.RLock()
	after := s.cache.headSHA
	s.mu.RUnlock()
	if after != "" {
		t.Fatalf("expected cache cleared when remote branch missing, got headSHA=%q", after)
	}
}
