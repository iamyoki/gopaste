// Package github implements clip.Syncer using GitHub OAuth Device Flow and
// single-commit snapshot updates via the GitHub REST / Git Data API (see ADR-0002).
package github

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopaste/internal/domain/clip"
)

const (
	// DefaultMaxAutoImageBytes caps images included in automatic background sync.
	DefaultMaxAutoImageBytes int64 = 10 << 20
	// DefaultMaxManualUploadBytes caps Video/Audio/File Clips uploaded manually.
	DefaultMaxManualUploadBytes int64 = 25 << 20

	// DefaultOAuthBaseURL is GitHub's OAuth host.
	DefaultOAuthBaseURL = "https://github.com"
	// DefaultAPIBaseURL is GitHub's REST API host.
	DefaultAPIBaseURL = "https://api.github.com"
	// DefaultRepoName is the private repository created for GoPaste sync.
	DefaultRepoName = "gopaste-sync"
	// DefaultBranch is the branch holding the single-commit Sync Snapshot.
	DefaultBranch = "main"

	// SecretTokenKey stores the GitHub OAuth token inside clip.Secrets (OS keychain).
	SecretTokenKey = "github.token"
	// SecretPassphraseKey stores the optional AES-256-GCM passphrase inside clip.Secrets.
	SecretPassphraseKey = "github.passphrase"

	snapshotVersion    = 1
	snapshotPlainPath  = "snapshot.json"
	snapshotEncPath    = "snapshot.enc"
	githubAPIVersion   = "2022-11-28"
	githubAcceptHeader = "application/vnd.github+json"
)

// ErrPublicRepository is returned when the configured sync repository exists
// on GitHub but is public, preventing accidental exposure of Clip History.
var ErrPublicRepository = errors.New("github sync: sync repository must be private")

// ErrUnauthorized indicates GitHub explicitly rejected the stored token (HTTP 401).
var ErrUnauthorized = errors.New("github sync: unauthorized")

// RateLimitError indicates GitHub throttled a request with HTTP 403 or 429.
type RateLimitError struct {
	RetryAfter time.Duration
	StatusCode int
	Message    string
}

func (e *RateLimitError) Error() string {
	if e == nil {
		return "github sync: rate limited"
	}
	secs := int(e.RetryAfter.Round(time.Second).Seconds())
	if secs < 1 {
		secs = 1
	}
	if e.Message != "" {
		return fmt.Sprintf("github sync: rate limited (HTTP %d, retry after %ds): %s", e.StatusCode, secs, e.Message)
	}
	return fmt.Sprintf("github sync: rate limited (HTTP %d, retry after %ds)", e.StatusCode, secs)
}

const defaultRateLimitBackoff = 60 * time.Second

func parseRateLimitError(status int, header http.Header, raw []byte) *RateLimitError {
	if status != http.StatusTooManyRequests && status != http.StatusForbidden {
		return nil
	}
	retryHeader := strings.TrimSpace(header.Get("Retry-After"))
	remaining := strings.TrimSpace(header.Get("X-RateLimit-Remaining"))
	resetHeader := strings.TrimSpace(header.Get("X-RateLimit-Reset"))
	bodyText := strings.TrimSpace(string(raw))
	lowerBody := strings.ToLower(bodyText)

	if status == http.StatusForbidden && retryHeader == "" && remaining != "0" && !strings.Contains(lowerBody, "rate limit") {
		return nil
	}

	retryAfter := defaultRateLimitBackoff
	if retryHeader != "" {
		if secs, err := strconv.Atoi(retryHeader); err == nil && secs > 0 {
			retryAfter = time.Duration(secs) * time.Second
		} else if when, err := http.ParseTime(retryHeader); err == nil {
			if d := time.Until(when); d > 0 {
				retryAfter = d
			} else {
				retryAfter = time.Second
			}
		}
	} else if resetHeader != "" {
		if unixSec, err := strconv.ParseInt(resetHeader, 10, 64); err == nil {
			if d := time.Until(time.Unix(unixSec, 0)); d > 0 {
				retryAfter = d
			} else {
				retryAfter = time.Second
			}
		}
	}

	msg := bodyText
	var apiErr struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &apiErr) == nil && strings.TrimSpace(apiErr.Message) != "" {
		msg = strings.TrimSpace(apiErr.Message)
	}
	return &RateLimitError{
		RetryAfter: retryAfter,
		StatusCode: status,
		Message:    msg,
	}
}

// Config customizes GitHub OAuth and REST API endpoints and limits.
type Config struct {
	OAuthBaseURL     string
	APIBaseURL       string
	ClientID         string
	RepoName         string
	Branch           string
	HTTPClient       *http.Client
	MaxAutoImageSize int64
	PollInterval     time.Duration
}

func (c Config) withDefaults() Config {
	if c.OAuthBaseURL == "" {
		c.OAuthBaseURL = DefaultOAuthBaseURL
	}
	if c.APIBaseURL == "" {
		c.APIBaseURL = DefaultAPIBaseURL
	}
	if c.RepoName == "" {
		c.RepoName = DefaultRepoName
	}
	if c.Branch == "" {
		c.Branch = DefaultBranch
	}
	if c.MaxAutoImageSize <= 0 {
		c.MaxAutoImageSize = DefaultMaxAutoImageBytes
	}
	return c
}

// RepoInfo summarizes the remote private GitHub sync repository.
type RepoInfo struct {
	Name          string `json:"name"`
	FullName      string `json:"full_name"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"default_branch"`
}

// Snapshot is the JSON document persisted as snapshot.json or snapshot.enc.
type Snapshot struct {
	Version   int                  `json:"version"`
	UpdatedAt time.Time            `json:"updated_at"`
	Clips     []SnapshotClip       `json:"clips"`
	Deleted   map[string]time.Time `json:"deleted,omitempty"`
}

// SnapshotClip is the portable, machine-independent representation of a Clip.
type SnapshotClip struct {
	ID        string    `json:"id"`
	Kind      clip.Kind `json:"kind"`
	Hash      string    `json:"hash"`
	Text      string    `json:"text,omitempty"`
	URL       string    `json:"url,omitempty"`
	FileName  string    `json:"file_name,omitempty"`
	FileSize  int64     `json:"file_size,omitempty"`
	OCRText   string    `json:"ocr_text,omitempty"`
	Pinned    bool      `json:"pinned,omitempty"`
	MediaFile string    `json:"media_file,omitempty"`
	MediaSize int64     `json:"media_size,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Syncer implements clip.Syncer backed by a private GitHub repository.
type Syncer struct {
	secrets clip.Secrets
	media   clip.MediaStore
	cfg     Config
	client  *http.Client

	mu       sync.RWMutex
	encrypt  bool
	owner    string
	repo     string
}

// NewSyncer constructs a Syncer backed by the provided Secrets port using
// default GitHub endpoints and client-side encryption disabled (opt-in).
func NewSyncer(secrets clip.Secrets) *Syncer {
	return NewSyncerWithConfig(secrets, nil, Config{})
}

// NewSyncerWithConfig constructs a Syncer with explicit MediaStore and Config.
// Client-side AES-256-GCM encryption defaults to OFF (opt-in per ADR-0002).
func NewSyncerWithConfig(secrets clip.Secrets, media clip.MediaStore, cfg Config) *Syncer {
	resolved := cfg.withDefaults()
	client := resolved.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	return &Syncer{
		secrets: secrets,
		media:   media,
		cfg:     resolved,
		client:  client,
		encrypt: false,
		repo:    resolved.RepoName,
	}
}

// Config returns the effective Syncer configuration.
func (s *Syncer) Config() Config {
	cfg := s.cfg
	cfg.RepoName = s.repoName()
	return cfg
}

// SetRepoName updates the target private GitHub repository name. An empty
// name reverts to DefaultRepoName.
func (s *Syncer) SetRepoName(name string) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		trimmed = DefaultRepoName
	}
	s.mu.Lock()
	s.repo = trimmed
	s.mu.Unlock()
}

func (s *Syncer) repoName() string {
	s.mu.RLock()
	name := s.repo
	s.mu.RUnlock()
	if strings.TrimSpace(name) == "" {
		return DefaultRepoName
	}
	return name
}

// SetMediaStore attaches or replaces the MediaStore used for Image Clip blobs.
func (s *Syncer) SetMediaStore(media clip.MediaStore) {
	s.mu.Lock()
	s.media = media
	s.mu.Unlock()
}

type encryptionOverrideKey struct{}

type encryptionOverride struct {
	enc        bool
	passphrase string
}

// WithEncryption attaches a per-call encryption mode and candidate passphrase
// override to ctx so Syncer operations can validate transitions or retry
// decryption without mutating the OS keychain or Syncer state before success.
func WithEncryption(ctx context.Context, enc bool, passphrase string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, encryptionOverrideKey{}, encryptionOverride{
		enc:        enc,
		passphrase: passphrase,
	})
}

func encryptionOverrideFrom(ctx context.Context) (encryptionOverride, bool) {
	if ctx == nil {
		return encryptionOverride{}, false
	}
	ov, ok := ctx.Value(encryptionOverrideKey{}).(encryptionOverride)
	return ov, ok
}

// EncryptionEnabled reports whether client-side AES-256-GCM encryption is active.
func (s *Syncer) EncryptionEnabled() bool {
	s.mu.RLock()
	on := s.encrypt
	s.mu.RUnlock()
	return on
}

func (s *Syncer) encryptionEnabled(ctx context.Context) bool {
	if ov, ok := encryptionOverrideFrom(ctx); ok {
		return ov.enc
	}
	return s.EncryptionEnabled()
}

// SetEncryptionEnabled toggles client-side AES-256-GCM encryption.
func (s *Syncer) SetEncryptionEnabled(on bool) {
	s.mu.Lock()
	s.encrypt = on
	s.mu.Unlock()
}

// ResetSession clears cached account state (for example on Disconnect).
func (s *Syncer) ResetSession() {
	s.mu.Lock()
	s.owner = ""
	s.mu.Unlock()
}

func (s *Syncer) httpClient() *http.Client {
	return s.client
}

func (s *Syncer) mediaStore() clip.MediaStore {
	s.mu.RLock()
	m := s.media
	s.mu.RUnlock()
	return m
}

func (s *Syncer) token(ctx context.Context) (string, error) {
	if s.secrets == nil {
		return "", ErrNotAuthenticated
	}
	tok, err := s.secrets.Get(ctx, SecretTokenKey)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(tok) == "" {
		return "", ErrNotAuthenticated
	}
	return tok, nil
}

func (s *Syncer) passphrase(ctx context.Context) (string, error) {
	if ov, ok := encryptionOverrideFrom(ctx); ok {
		if ov.passphrase == "" {
			return "", ErrPassphraseRequired
		}
		return ov.passphrase, nil
	}
	if s.secrets == nil {
		return "", ErrPassphraseRequired
	}
	pass, err := s.secrets.Get(ctx, SecretPassphraseKey)
	if err != nil {
		return "", err
	}
	if pass == "" {
		return "", ErrPassphraseRequired
	}
	return pass, nil
}

func (s *Syncer) apiRequest(ctx context.Context, method, path, tok string, payload any) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		buf, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(buf)
	}
	endpoint := strings.TrimRight(s.cfg.APIBaseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", githubAcceptHeader)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("X-GitHub-Api-Version", githubAPIVersion)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	// Allow generous headroom for base64-encoded 25 MiB blobs.
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if rlErr := parseRateLimitError(resp.StatusCode, resp.Header, raw); rlErr != nil {
		return resp.StatusCode, raw, rlErr
	}
	return resp.StatusCode, raw, nil
}

// AuthenticatedUser returns the GitHub login for the token stored in Secrets.
func (s *Syncer) AuthenticatedUser(ctx context.Context) (string, error) {
	tok, err := s.token(ctx)
	if err != nil {
		return "", err
	}
	return s.fetchUser(ctx, tok)
}

func (s *Syncer) fetchUser(ctx context.Context, tok string) (string, error) {
	s.mu.RLock()
	cached := s.owner
	s.mu.RUnlock()
	if cached != "" {
		return cached, nil
	}
	status, raw, err := s.apiRequest(ctx, http.MethodGet, "/user", tok, nil)
	if err != nil {
		return "", fmt.Errorf("github sync: get user: %w", err)
	}
	if status == http.StatusUnauthorized {
		return "", fmt.Errorf("%w: HTTP %d: %s", ErrUnauthorized, status, strings.TrimSpace(string(raw)))
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("github sync: get user HTTP %d: %s", status, strings.TrimSpace(string(raw)))
	}
	var user struct {
		Login string `json:"login"`
	}
	if err := json.Unmarshal(raw, &user); err != nil {
		return "", fmt.Errorf("github sync: parse user: %w", err)
	}
	if user.Login == "" {
		return "", errors.New("github sync: empty GitHub login")
	}
	s.mu.Lock()
	s.owner = user.Login
	s.mu.Unlock()
	return user.Login, nil
}

// EnsurePrivateRepo verifies that the sync repository exists and is private,
// creating a private auto-initialized repository if it does not yet exist.
func (s *Syncer) EnsurePrivateRepo(ctx context.Context, owner string) (RepoInfo, error) {
	tok, err := s.token(ctx)
	if err != nil {
		return RepoInfo{}, err
	}
	return s.ensurePrivateRepoWithToken(ctx, tok, owner)
}

func (s *Syncer) ensurePrivateRepoWithToken(ctx context.Context, tok, owner string) (RepoInfo, error) {
	repoName := s.repoName()
	path := fmt.Sprintf("/repos/%s/%s", url.PathEscape(owner), url.PathEscape(repoName))
	status, raw, err := s.apiRequest(ctx, http.MethodGet, path, tok, nil)
	if err != nil {
		return RepoInfo{}, fmt.Errorf("github sync: check repo: %w", err)
	}
	if status == http.StatusOK {
		var repo RepoInfo
		if err := json.Unmarshal(raw, &repo); err != nil {
			return RepoInfo{}, fmt.Errorf("github sync: parse repo: %w", err)
		}
		if !repo.Private {
			return RepoInfo{}, ErrPublicRepository
		}
		return repo, nil
	}
	if status != http.StatusNotFound {
		return RepoInfo{}, fmt.Errorf("github sync: check repo HTTP %d: %s", status, strings.TrimSpace(string(raw)))
	}

	status, raw, err = s.apiRequest(ctx, http.MethodPost, "/user/repos", tok, map[string]any{
		"name":        repoName,
		"private":     true,
		"auto_init":   true,
		"description": "GoPaste private clipboard sync repository",
	})
	if err != nil {
		return RepoInfo{}, fmt.Errorf("github sync: create private repo: %w", err)
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return RepoInfo{}, fmt.Errorf("github sync: create repo HTTP %d: %s", status, strings.TrimSpace(string(raw)))
	}
	var repo RepoInfo
	if err := json.Unmarshal(raw, &repo); err != nil {
		return RepoInfo{}, fmt.Errorf("github sync: parse created repo: %w", err)
	}
	if !repo.Private {
		return RepoInfo{}, ErrPublicRepository
	}
	return repo, nil
}

type gitTreeEntry struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
	SHA  string `json:"sha"`
}

func (s *Syncer) createBlob(ctx context.Context, tok, owner string, data []byte) (string, error) {
	path := fmt.Sprintf("/repos/%s/%s/git/blobs", url.PathEscape(owner), url.PathEscape(s.repoName()))
	status, raw, err := s.apiRequest(ctx, http.MethodPost, path, tok, map[string]any{
		"content":  base64.StdEncoding.EncodeToString(data),
		"encoding": "base64",
	})
	if err != nil {
		return "", fmt.Errorf("github sync: create blob: %w", err)
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return "", fmt.Errorf("github sync: create blob HTTP %d: %s", status, strings.TrimSpace(string(raw)))
	}
	var res struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || res.SHA == "" {
		return "", errors.New("github sync: invalid blob response")
	}
	return res.SHA, nil
}

func (s *Syncer) getBlob(ctx context.Context, tok, owner, sha string) ([]byte, error) {
	path := fmt.Sprintf("/repos/%s/%s/git/blobs/%s", url.PathEscape(owner), url.PathEscape(s.repoName()), url.PathEscape(sha))
	status, raw, err := s.apiRequest(ctx, http.MethodGet, path, tok, nil)
	if err != nil {
		return nil, fmt.Errorf("github sync: get blob: %w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("github sync: get blob HTTP %d: %s", status, strings.TrimSpace(string(raw)))
	}
	var res struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("github sync: parse blob: %w", err)
	}
	return decodeGitHubBase64(res.Content)
}

func (s *Syncer) getContentBytes(ctx context.Context, tok, owner, filePath string) ([]byte, bool, error) {
	escapedPath := escapeRepoPath(filePath)
	path := fmt.Sprintf("/repos/%s/%s/contents/%s?ref=%s",
		url.PathEscape(owner),
		url.PathEscape(s.repoName()),
		escapedPath,
		url.QueryEscape(s.cfg.Branch),
	)
	status, raw, err := s.apiRequest(ctx, http.MethodGet, path, tok, nil)
	if err != nil {
		return nil, false, fmt.Errorf("github sync: get content %s: %w", filePath, err)
	}
	if status == http.StatusNotFound {
		return nil, false, nil
	}
	if status != http.StatusOK {
		return nil, false, fmt.Errorf("github sync: get content %s HTTP %d: %s", filePath, status, strings.TrimSpace(string(raw)))
	}
	var res struct {
		SHA      string `json:"sha"`
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, false, fmt.Errorf("github sync: parse content %s: %w", filePath, err)
	}
	if res.Content == "" && res.SHA != "" {
		data, err := s.getBlob(ctx, tok, owner, res.SHA)
		if err != nil {
			return nil, false, err
		}
		return data, true, nil
	}
	data, err := decodeGitHubBase64(res.Content)
	if err != nil {
		return nil, false, fmt.Errorf("github sync: decode content %s: %w", filePath, err)
	}
	return data, true, nil
}

func (s *Syncer) existingUploadEntries(ctx context.Context, tok, owner string) []gitTreeEntry {
	repoBase := fmt.Sprintf("/repos/%s/%s", url.PathEscape(owner), url.PathEscape(s.repoName()))
	refPath := repoBase + "/git/refs/heads/" + url.PathEscape(s.cfg.Branch)
	status, raw, err := s.apiRequest(ctx, http.MethodGet, refPath, tok, nil)
	if err != nil || status != http.StatusOK {
		return nil
	}
	var refRes struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if json.Unmarshal(raw, &refRes) != nil || refRes.Object.SHA == "" {
		return nil
	}

	status, raw, err = s.apiRequest(ctx, http.MethodGet, repoBase+"/git/commits/"+url.PathEscape(refRes.Object.SHA), tok, nil)
	if err != nil || status != http.StatusOK {
		return nil
	}
	var commitRes struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if json.Unmarshal(raw, &commitRes) != nil || commitRes.Tree.SHA == "" {
		return nil
	}

	status, raw, err = s.apiRequest(ctx, http.MethodGet, repoBase+"/git/trees/"+url.PathEscape(commitRes.Tree.SHA)+"?recursive=1", tok, nil)
	if err != nil || status != http.StatusOK {
		return nil
	}
	var treeRes struct {
		Tree []gitTreeEntry `json:"tree"`
	}
	if json.Unmarshal(raw, &treeRes) != nil {
		return nil
	}
	var kept []gitTreeEntry
	for _, entry := range treeRes.Tree {
		if entry.Type == "blob" && strings.HasPrefix(entry.Path, "uploads/") && entry.SHA != "" {
			mode := entry.Mode
			if mode == "" {
				mode = "100644"
			}
			kept = append(kept, gitTreeEntry{
				Path: entry.Path,
				Mode: mode,
				Type: "blob",
				SHA:  entry.SHA,
			})
		}
	}
	return kept
}

// PushSnapshot writes Text, Link, and Image Clips (<= MaxAutoImageSize) as a
// compacted single-commit Sync Snapshot (no base_tree, empty parents, force ref update).
// Video, Audio, and File Clips are excluded from automatic background sync.
func (s *Syncer) PushSnapshot(ctx context.Context, clips []clip.Clip) error {
	return s.PushSnapshotWithTombstones(ctx, clips, nil)
}

// ForceRewriteSnapshot force-pushes a fresh orphan single-commit Sync Snapshot
// using the current encryption mode (dropping any prior snapshot.json/snapshot.enc
// and old-format media/* blobs). Used for encryption boundary transitions and
// forgotten-passphrase overwrite resets (see ADR-0002).
func (s *Syncer) ForceRewriteSnapshot(ctx context.Context, clips []clip.Clip, deleted map[string]time.Time) error {
	return s.PushSnapshotWithTombstones(ctx, clips, deleted)
}

// PushSnapshotWithTombstones writes Text, Link, and Image Clips along with
// deletion tombstones as a compacted single-commit Sync Snapshot, preserving
// existing uploads/* blobs from the current branch HEAD tree.
func (s *Syncer) PushSnapshotWithTombstones(ctx context.Context, clips []clip.Clip, deleted map[string]time.Time) error {
	tok, err := s.token(ctx)
	if err != nil {
		return err
	}
	enc := s.encryptionEnabled(ctx)
	var pass string
	if enc {
		pass, err = s.passphrase(ctx)
		if err != nil {
			return err
		}
	}
	owner, err := s.fetchUser(ctx, tok)
	if err != nil {
		return err
	}
	if _, err := s.ensurePrivateRepoWithToken(ctx, tok, owner); err != nil {
		return err
	}

	media := s.mediaStore()
	snapClips := make([]SnapshotClip, 0, len(clips))
	treeEntries := make([]gitTreeEntry, 0, len(clips)+1)
	seenBlobs := make(map[string]struct{})

	for _, c := range clips {
		switch c.Kind {
		case clip.KindText, clip.KindLink, clip.KindColor:
			snapClips = append(snapClips, SnapshotClip{
				ID:        c.ID,
				Kind:      c.Kind,
				Hash:      c.Hash,
				Text:      c.Text,
				URL:       c.URL,
				OCRText:   c.OCRText,
				Pinned:    c.Pinned,
				CreatedAt: c.CreatedAt,
				UpdatedAt: c.UpdatedAt,
			})
		case clip.KindImage:
			if c.MediaPath == "" || media == nil {
				continue
			}
			imgBytes, err := media.ReadMedia(c.MediaPath)
			if err != nil {
				continue
			}
			if int64(len(imgBytes)) > s.cfg.MaxAutoImageSize {
				// Skip oversized images (> 10 MiB default) from auto background sync.
				continue
			}
			mediaPath := "media/" + c.Hash + clip.SniffImageExtension(imgBytes)
			blobBytes := imgBytes
			if enc {
				mediaPath += ".enc"
				blobBytes, err = Encrypt(imgBytes, pass)
				if err != nil {
					return err
				}
			}
			if _, dup := seenBlobs[mediaPath]; !dup {
				sha, err := s.createBlob(ctx, tok, owner, blobBytes)
				if err != nil {
					return err
				}
				treeEntries = append(treeEntries, gitTreeEntry{
					Path: mediaPath,
					Mode: "100644",
					Type: "blob",
					SHA:  sha,
				})
				seenBlobs[mediaPath] = struct{}{}
			}
			snapClips = append(snapClips, SnapshotClip{
				ID:        c.ID,
				Kind:      c.Kind,
				Hash:      c.Hash,
				OCRText:   c.OCRText,
				Pinned:    c.Pinned,
				MediaFile: mediaPath,
				MediaSize: int64(len(imgBytes)),
				CreatedAt: c.CreatedAt,
				UpdatedAt: c.UpdatedAt,
			})
		case clip.KindVideo, clip.KindAudio, clip.KindFile:
			// Never auto-sync Video, Audio, or File source bytes; they use UploadMedia.
			continue
		}
	}

	var deletedCopy map[string]time.Time
	if len(deleted) > 0 {
		deletedCopy = make(map[string]time.Time, len(deleted))
		for h, ts := range deleted {
			if h != "" && !ts.IsZero() {
				deletedCopy[h] = ts.UTC()
			}
		}
	}

	snap := Snapshot{
		Version:   snapshotVersion,
		UpdatedAt: time.Now().UTC(),
		Clips:     snapClips,
		Deleted:   deletedCopy,
	}
	snapBytes, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	snapPath := snapshotPlainPath
	if enc {
		snapPath = snapshotEncPath
		snapBytes, err = Encrypt(snapBytes, pass)
		if err != nil {
			return err
		}
	}
	snapSHA, err := s.createBlob(ctx, tok, owner, snapBytes)
	if err != nil {
		return err
	}
	treeEntries = append(treeEntries, gitTreeEntry{
		Path: snapPath,
		Mode: "100644",
		Type: "blob",
		SHA:  snapSHA,
	})

	// Preserve manually uploaded files under uploads/* while dropping removed media/* blobs.
	for _, entry := range s.existingUploadEntries(ctx, tok, owner) {
		if _, dup := seenBlobs[entry.Path]; !dup {
			treeEntries = append(treeEntries, entry)
			seenBlobs[entry.Path] = struct{}{}
		}
	}

	// Build a fresh tree with NO base_tree so deleted images are excluded.
	repoBase := fmt.Sprintf("/repos/%s/%s", url.PathEscape(owner), url.PathEscape(s.repoName()))
	status, raw, err := s.apiRequest(ctx, http.MethodPost, repoBase+"/git/trees", tok, map[string]any{
		"tree": treeEntries,
	})
	if err != nil {
		return fmt.Errorf("github sync: create tree: %w", err)
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return fmt.Errorf("github sync: create tree HTTP %d: %s", status, strings.TrimSpace(string(raw)))
	}
	var treeRes struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(raw, &treeRes); err != nil || treeRes.SHA == "" {
		return errors.New("github sync: invalid tree response")
	}

	// Single-commit compaction: empty parents squashes remote history to 1 commit.
	status, raw, err = s.apiRequest(ctx, http.MethodPost, repoBase+"/git/commits", tok, map[string]any{
		"message": "chore: sync snapshot",
		"tree":    treeRes.SHA,
		"parents": []string{},
	})
	if err != nil {
		return fmt.Errorf("github sync: create commit: %w", err)
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return fmt.Errorf("github sync: create commit HTTP %d: %s", status, strings.TrimSpace(string(raw)))
	}
	var commitRes struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(raw, &commitRes); err != nil || commitRes.SHA == "" {
		return errors.New("github sync: invalid commit response")
	}

	refPath := repoBase + "/git/refs/heads/" + url.PathEscape(s.cfg.Branch)
	status, raw, err = s.apiRequest(ctx, http.MethodPatch, refPath, tok, map[string]any{
		"sha":   commitRes.SHA,
		"force": true,
	})
	if err != nil {
		return fmt.Errorf("github sync: update ref: %w", err)
	}
	if status == http.StatusNotFound || status == http.StatusUnprocessableEntity {
		status, raw, err = s.apiRequest(ctx, http.MethodPost, repoBase+"/git/refs", tok, map[string]any{
			"ref": "refs/heads/" + s.cfg.Branch,
			"sha": commitRes.SHA,
		})
		if err != nil {
			return fmt.Errorf("github sync: create ref: %w", err)
		}
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return fmt.Errorf("github sync: update ref HTTP %d: %s", status, strings.TrimSpace(string(raw)))
	}
	return nil
}

// PullSnapshot fetches the remote Sync Snapshot, decrypts it when encrypted,
// downloads referenced Image blobs into the local MediaStore, and returns Clips.
func (s *Syncer) PullSnapshot(ctx context.Context) ([]clip.Clip, error) {
	clips, _, err := s.PullSnapshotWithTombstones(ctx)
	return clips, err
}

// PullSnapshotWithTombstones fetches the remote Sync Snapshot along with its
// deletion tombstones.
func (s *Syncer) PullSnapshotWithTombstones(ctx context.Context) ([]clip.Clip, map[string]time.Time, error) {
	tok, err := s.token(ctx)
	if err != nil {
		return nil, nil, err
	}
	owner, err := s.fetchUser(ctx, tok)
	if err != nil {
		return nil, nil, err
	}
	repoPath := fmt.Sprintf("/repos/%s/%s", url.PathEscape(owner), url.PathEscape(s.repoName()))
	status, raw, err := s.apiRequest(ctx, http.MethodGet, repoPath, tok, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("github sync: check repo: %w", err)
	}
	if status == http.StatusNotFound {
		return nil, nil, nil
	}
	if status != http.StatusOK {
		return nil, nil, fmt.Errorf("github sync: check repo HTTP %d: %s", status, strings.TrimSpace(string(raw)))
	}
	var repo RepoInfo
	if err := json.Unmarshal(raw, &repo); err != nil {
		return nil, nil, err
	}
	if !repo.Private {
		return nil, nil, ErrPublicRepository
	}

	snapBytes, found, err := s.getContentBytes(ctx, tok, owner, snapshotEncPath)
	if err != nil {
		return nil, nil, err
	}
	var pass string
	if found {
		pass, err = s.passphrase(ctx)
		if err != nil {
			return nil, nil, err
		}
		snapBytes, err = Decrypt(snapBytes, pass)
		if err != nil {
			return nil, nil, err
		}
	} else {
		snapBytes, found, err = s.getContentBytes(ctx, tok, owner, snapshotPlainPath)
		if err != nil {
			return nil, nil, err
		}
		if !found {
			return nil, nil, nil
		}
	}

	var snap Snapshot
	if err := json.Unmarshal(snapBytes, &snap); err != nil {
		return nil, nil, fmt.Errorf("github sync: parse snapshot: %w", err)
	}

	media := s.mediaStore()
	out := make([]clip.Clip, 0, len(snap.Clips))
	for _, sc := range snap.Clips {
		c := clip.Clip{
			ID:        sc.ID,
			Kind:      sc.Kind,
			Hash:      sc.Hash,
			Text:      sc.Text,
			URL:       sc.URL,
			FileName:  sc.FileName,
			FileSize:  sc.FileSize,
			OCRText:   sc.OCRText,
			Pinned:    sc.Pinned,
			CreatedAt: sc.CreatedAt,
			UpdatedAt: sc.UpdatedAt,
		}
		if sc.Kind == clip.KindImage && sc.MediaFile != "" && media != nil {
			blob, ok, err := s.getContentBytes(ctx, tok, owner, sc.MediaFile)
			if err != nil {
				return nil, nil, err
			}
			if ok {
				if strings.HasSuffix(sc.MediaFile, ".enc") {
					if pass == "" {
						pass, err = s.passphrase(ctx)
						if err != nil {
							return nil, nil, err
						}
					}
					blob, err = Decrypt(blob, pass)
					if err != nil {
						return nil, nil, err
					}
				}
				mediaPath, err := media.SaveMedia(sc.Hash, blob)
				if err != nil {
					return nil, nil, err
				}
				c.MediaPath = mediaPath
			}
		}
		out = append(out, c)
	}
	return out, snap.Deleted, nil
}

// MergeClips merges local and remote Clips by content hash.
func MergeClips(local, remote []clip.Clip) []clip.Clip {
	return clip.MergeClips(local, remote)
}

// UploadMedia validates the pre-upload size cap before sending Video, Audio, or
// File source content on demand to uploads/<hash>-<filename>[.enc] in the
// private repository.
func (s *Syncer) UploadMedia(ctx context.Context, c clip.Clip, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxManualUploadBytes
	}
	if c.FileSize > maxBytes {
		return clip.ErrFileTooLarge
	}
	if c.FilePath == "" {
		return errors.New("github sync: file path is empty")
	}
	info, err := os.Stat(c.FilePath)
	if err != nil {
		return fmt.Errorf("github sync: stat upload file: %w", err)
	}
	if info.IsDir() {
		return errors.New("github sync: upload path is a directory")
	}
	if info.Size() > maxBytes {
		return clip.ErrFileTooLarge
	}

	tok, err := s.token(ctx)
	if err != nil {
		return err
	}
	enc := s.encryptionEnabled(ctx)
	var pass string
	if enc {
		pass, err = s.passphrase(ctx)
		if err != nil {
			return err
		}
	}

	f, err := os.Open(c.FilePath)
	if err != nil {
		return fmt.Errorf("github sync: open upload file: %w", err)
	}
	data, readErr := io.ReadAll(io.LimitReader(f, maxBytes+1))
	_ = f.Close()
	if readErr != nil {
		return fmt.Errorf("github sync: read upload file: %w", readErr)
	}
	if int64(len(data)) > maxBytes {
		return clip.ErrFileTooLarge
	}

	owner, err := s.fetchUser(ctx, tok)
	if err != nil {
		return err
	}
	if _, err := s.ensurePrivateRepoWithToken(ctx, tok, owner); err != nil {
		return err
	}

	name := sanitizeUploadName(c.FileName)
	if name == "" {
		name = sanitizeUploadName(filepath.Base(c.FilePath))
	}
	hashPrefix := c.Hash
	if len(hashPrefix) > 12 {
		hashPrefix = hashPrefix[:12]
	}
	if hashPrefix == "" {
		hashPrefix = clip.ComputeHash(c.Kind, []byte(name))[:12]
	}
	uploadPath := "uploads/" + hashPrefix + "-" + name
	payload := data
	if enc {
		uploadPath += ".enc"
		payload, err = Encrypt(data, pass)
		if err != nil {
			return err
		}
	}

	reqBody := map[string]any{
		"message": "chore: upload " + name,
		"content": base64.StdEncoding.EncodeToString(payload),
		"branch":  s.cfg.Branch,
	}
	escaped := escapeRepoPath(uploadPath)
	contentEndpoint := fmt.Sprintf("/repos/%s/%s/contents/%s", url.PathEscape(owner), url.PathEscape(s.repoName()), escaped)
	// Include existing SHA when replacing an already-uploaded file.
	if getStatus, getRaw, getErr := s.apiRequest(ctx, http.MethodGet, contentEndpoint+"?ref="+url.QueryEscape(s.cfg.Branch), tok, nil); getErr == nil && getStatus == http.StatusOK {
		var existing struct {
			SHA string `json:"sha"`
		}
		if json.Unmarshal(getRaw, &existing) == nil && existing.SHA != "" {
			reqBody["sha"] = existing.SHA
		}
	}

	status, raw, err := s.apiRequest(ctx, http.MethodPut, contentEndpoint, tok, reqBody)
	if err != nil {
		return fmt.Errorf("github sync: upload media: %w", err)
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return fmt.Errorf("github sync: upload media HTTP %d: %s", status, strings.TrimSpace(string(raw)))
	}
	return nil
}

func decodeGitHubBase64(s string) ([]byte, error) {
	cleaned := strings.NewReplacer("\n", "", "\r", "", " ", "").Replace(s)
	return base64.StdEncoding.DecodeString(cleaned)
}

func escapeRepoPath(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func sanitizeUploadName(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "." || base == ".." || base == "" || base == string(filepath.Separator) {
		return ""
	}
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "\x00", "")
	return replacer.Replace(base)
}
