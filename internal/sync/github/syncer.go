// Package github implements clip.Syncer using incremental Git commits and
// threshold-based orphan snapshot compaction via the GitHub REST / Git Data API
// for a user-selected Sync Repository.
package github

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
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
	DefaultMaxManualUploadBytes int64 = clip.DefaultMaxManualUploadBytes

	// DefaultCompactCommitThreshold triggers an orphan compaction commit once
	// incremental commits since the previous compaction reach this count.
	DefaultCompactCommitThreshold = 50
	// DefaultCompactDeletedMediaThreshold triggers an orphan compaction commit
	// once cumulative deleted media blobs since the previous compaction reach this count.
	DefaultCompactDeletedMediaThreshold = 20

	maxSyncBlobConcurrency = 3

	// DefaultAPIBaseURL is GitHub's REST API host.
	DefaultAPIBaseURL = "https://api.github.com"
	// DefaultRepoName is the suggested repository name for new sync repositories.
	DefaultRepoName = clip.DefaultSyncRepoName
	// DefaultBranch is the branch holding the Sync Snapshot.
	DefaultBranch = "main"

	// SecretTokenKey stores the GitHub Authorization inside clip.Secrets (OS keychain).
	SecretTokenKey = "github.token"
	// SecretPassphraseKey stores the optional AES-256-GCM passphrase inside clip.Secrets.
	SecretPassphraseKey = "github.passphrase"

	snapshotVersion    = 1
	snapshotPlainPath  = "snapshot.json"
	snapshotEncPath    = "snapshot.enc"
	githubAPIVersion   = "2022-11-28"
	githubAcceptHeader = "application/vnd.github+json"
)

// ErrUnauthorized indicates GitHub explicitly rejected the stored token (HTTP 401).
var ErrUnauthorized = clip.ErrSyncUnauthorized

// ErrNotAuthenticated indicates no GitHub Authorization is stored.
var ErrNotAuthenticated = clip.ErrSyncNotAuthenticated

// RateLimitError indicates GitHub throttled a request with HTTP 403 or 429.
type RateLimitError = clip.RateLimitError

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

// Config customizes GitHub REST API endpoints and limits.
type Config struct {
	APIBaseURL                   string
	RepoFullName                 string
	Branch                       string
	HTTPClient                   *http.Client
	MaxAutoImageSize             int64
	CompactCommitThreshold       int
	CompactDeletedMediaThreshold int
}

func (c Config) withDefaults() Config {
	if c.APIBaseURL == "" {
		c.APIBaseURL = DefaultAPIBaseURL
	}
	if c.Branch == "" {
		c.Branch = DefaultBranch
	}
	if c.MaxAutoImageSize <= 0 {
		c.MaxAutoImageSize = DefaultMaxAutoImageBytes
	}
	if c.CompactCommitThreshold <= 0 {
		c.CompactCommitThreshold = DefaultCompactCommitThreshold
	}
	if c.CompactDeletedMediaThreshold <= 0 {
		c.CompactDeletedMediaThreshold = DefaultCompactDeletedMediaThreshold
	}
	return c
}

// RepoInfo summarizes the connected GitHub Sync Repository.
type RepoInfo = clip.SyncRepoInfo

// Snapshot is the JSON document persisted as snapshot.json or snapshot.enc.
type Snapshot struct {
	Version                  int                  `json:"version"`
	UpdatedAt                time.Time            `json:"updated_at"`
	CommitsSinceCompact      int                  `json:"commits_since_compact,omitempty"`
	DeletedMediaSinceCompact int                  `json:"deleted_media_since_compact,omitempty"`
	Clips                    []SnapshotClip       `json:"clips"`
	Deleted                  map[string]time.Time `json:"deleted,omitempty"`
}

// SnapshotClip is the portable, machine-independent representation of a Clip.
type SnapshotClip struct {
	ID         string          `json:"id"`
	Kind       clip.Kind       `json:"kind"`
	Hash       string          `json:"hash"`
	Text       string          `json:"text,omitempty"`
	URL        string          `json:"url,omitempty"`
	FileName   string          `json:"file_name,omitempty"`
	FileSize   int64           `json:"file_size,omitempty"`
	OCRText    string          `json:"ocr_text,omitempty"`
	OCRBlocks  []clip.OCRBlock `json:"ocr_blocks,omitempty"`
	Pinned     bool            `json:"pinned,omitempty"`
	MediaFile  string          `json:"media_file,omitempty"`
	MediaSize  int64           `json:"media_size,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at"`
	UploadedAt time.Time       `json:"uploaded_at,omitempty"`
}

type pullCache struct {
	headSHA  string
	enc      bool
	passHash [32]byte
	clips    []clip.Clip
	deleted  map[string]time.Time
	snap     *Snapshot
}

// Syncer implements clip.Syncer backed by a configured GitHub repository.
type Syncer struct {
	secrets clip.Secrets
	media   clip.MediaStore
	cfg     Config
	client  *http.Client

	mu           sync.RWMutex
	encrypt      bool
	owner        string
	repoFullName string
	cache        pullCache
	cacheGen     uint64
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
		secrets:      secrets,
		media:        media,
		cfg:          resolved,
		client:       client,
		encrypt:      false,
		repoFullName: strings.TrimSpace(resolved.RepoFullName),
	}
}

// Compile-time checks for the clip sync ports implemented by *Syncer.
var (
	_ clip.Syncer         = (*Syncer)(nil)
	_ clip.SyncClient     = (*Syncer)(nil)
	_ clip.SnapshotSyncer = (*Syncer)(nil)
)

// TokenKey returns the OS keychain key used for the GitHub Authorization.
func (s *Syncer) TokenKey() string { return SecretTokenKey }

// PassphraseKey returns the OS keychain key used for the encryption passphrase.
func (s *Syncer) PassphraseKey() string { return SecretPassphraseKey }

// MaxManualUploadBytes returns the manual Video/Audio/File upload size limit.
func (s *Syncer) MaxManualUploadBytes() int64 { return DefaultMaxManualUploadBytes }

// RepoFullName returns the connected Sync Repository full name (owner/repo).
func (s *Syncer) RepoFullName() string {
	s.mu.RLock()
	full := s.repoFullName
	s.mu.RUnlock()
	return full
}

// Config returns the effective Syncer configuration.
func (s *Syncer) Config() Config {
	return s.cfg
}

func (s *Syncer) invalidatePullCacheLocked() {
	s.cacheGen++
	s.cache = pullCache{}
}

func (s *Syncer) invalidatePullCache() {
	s.mu.Lock()
	s.invalidatePullCacheLocked()
	s.mu.Unlock()
}

// SetRepoFullName sets the connected Sync Repository full name (owner/repo).
func (s *Syncer) SetRepoFullName(fullName string) {
	trimmed := strings.TrimSpace(fullName)
	s.mu.Lock()
	if s.repoFullName != trimmed {
		s.invalidatePullCacheLocked()
	}
	s.repoFullName = trimmed
	s.mu.Unlock()
}

func (s *Syncer) repoParts() (string, string, error) {
	owner, name, ok := clip.SplitSyncRepoFullName(s.RepoFullName())
	if !ok {
		return "", "", clip.ErrNotConfigured
	}
	return owner, name, nil
}

func (s *Syncer) repoBasePath(owner, name string) string {
	return fmt.Sprintf("/repos/%s/%s", url.PathEscape(owner), url.PathEscape(name))
}

// SetMediaStore attaches or replaces the MediaStore used for Image Clip blobs.
func (s *Syncer) SetMediaStore(media clip.MediaStore) {
	s.mu.Lock()
	s.media = media
	s.mu.Unlock()
}

// WithEncryption attaches a per-call encryption mode and candidate passphrase
// override to ctx so Syncer operations can validate transitions or retry
// decryption without mutating the OS keychain or Syncer state before success.
func WithEncryption(ctx context.Context, enc bool, passphrase string) context.Context {
	return clip.WithSyncEncryption(ctx, enc, passphrase)
}

func encryptionOverrideFrom(ctx context.Context) (clip.SyncEncryptionOverride, bool) {
	return clip.SyncEncryptionFromContext(ctx)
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
		return ov.Enabled
	}
	return s.EncryptionEnabled()
}

// SetEncryptionEnabled toggles client-side AES-256-GCM encryption.
func (s *Syncer) SetEncryptionEnabled(on bool) {
	s.mu.Lock()
	if s.encrypt != on {
		s.invalidatePullCacheLocked()
	}
	s.encrypt = on
	s.mu.Unlock()
}

// ResetSession clears cached account state (for example on Disconnect).
func (s *Syncer) ResetSession() {
	s.mu.Lock()
	s.owner = ""
	s.invalidatePullCacheLocked()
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
		if ov.Passphrase == "" {
			return "", ErrPassphraseRequired
		}
		return ov.Passphrase, nil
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
	if resp.StatusCode == http.StatusUnauthorized {
		return resp.StatusCode, raw, fmt.Errorf("%w: HTTP %d: %s", ErrUnauthorized, resp.StatusCode, strings.TrimSpace(string(raw)))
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

// ValidateAuthorization verifies that token grants Contents write access to
// exactly one private repository (the user-selected Sync Repository) and
// returns its metadata. GitHub filters /user/repos?visibility=private down to
// only the private repositories granted to the fine-grained token, so public
// repositories are never listed or probed. Each candidate that allows pushing
// is dry-run probed via POST /git/blobs with an empty JSON body ({}): GitHub
// enforces Contents: write (403) and repo visibility (404) before payload
// validation, so writable repositories return 422 (missing required content)
// without creating any Git objects. An empty repository may return 409 on the
// probe (or 422 followed by a read-only GET /contents emptiness check); once
// selected as the single repository, its first commit is bootstrapped through
// the Contents API.
func (s *Syncer) ValidateAuthorization(ctx context.Context, token string) (RepoInfo, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return RepoInfo{}, ErrNotAuthenticated
	}
	repos, err := s.listVisibleRepos(ctx, token)
	if err != nil {
		return RepoInfo{}, err
	}
	if len(repos) == 0 {
		return RepoInfo{}, clip.ErrSyncNoRepo
	}

	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type probeResult struct {
		repo       RepoInfo
		accessible bool
		empty      bool
		err        error
	}
	jobs := make(chan RepoInfo)
	results := make(chan probeResult)
	workers := min(4, len(repos))
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for repo := range jobs {
				if probeCtx.Err() != nil {
					return
				}
				ok, empty, probeErr := s.probeRepoWriteAccess(probeCtx, token, repo)
				select {
				case results <- probeResult{repo: repo, accessible: ok, empty: empty, err: probeErr}:
				case <-probeCtx.Done():
					return
				}
				if probeCtx.Err() != nil {
					return
				}
			}
		}()
	}
	go func() {
		wg.Wait()
		close(results)
	}()
	go func() {
		defer close(jobs)
		for _, repo := range repos {
			select {
			case jobs <- repo:
			case <-probeCtx.Done():
				return
			}
		}
	}()

	var accessible []RepoInfo
	accessibleEmpty := false
	var firstErr error
	for res := range results {
		if res.err != nil {
			if firstErr == nil && !errors.Is(res.err, context.Canceled) {
				firstErr = res.err
				cancel()
			}
			continue
		}
		if res.accessible {
			accessible = append(accessible, res.repo)
			if len(accessible) == 1 {
				accessibleEmpty = res.empty
			}
			if len(accessible) >= 2 {
				cancel()
			}
		}
	}
	if firstErr != nil {
		return RepoInfo{}, firstErr
	}
	switch len(accessible) {
	case 0:
		return RepoInfo{}, clip.ErrSyncNoRepo
	case 1:
		empty := accessibleEmpty
		if !empty {
			var checkErr error
			empty, checkErr = s.isRepoEmpty(ctx, token, accessible[0])
			if checkErr != nil {
				return RepoInfo{}, checkErr
			}
		}
		if empty {
			if err := s.initializeEmptyRepo(ctx, token, accessible[0]); err != nil {
				return RepoInfo{}, err
			}
		}
		return accessible[0], nil
	default:
		return RepoInfo{}, clip.ErrSyncMultiRepo
	}
}

const (
	visibleRepoPageSize = 100
	maxVisibleRepoPages = 100
)

func (s *Syncer) listVisibleRepos(ctx context.Context, token string) ([]RepoInfo, error) {
	type repoWithPerms struct {
		RepoInfo
		Permissions *struct {
			Push bool `json:"push"`
		} `json:"permissions"`
	}
	var all []RepoInfo
	for page := 1; page <= maxVisibleRepoPages; page++ {
		path := fmt.Sprintf("/user/repos?visibility=private&per_page=%d&affiliation=owner,collaborator,organization_member&page=%d", visibleRepoPageSize, page)
		status, raw, err := s.apiRequest(ctx, http.MethodGet, path, token, nil)
		if err != nil {
			return nil, fmt.Errorf("github sync: list visible repos: %w", err)
		}
		if status != http.StatusOK {
			return nil, fmt.Errorf("github sync: list visible repos HTTP %d: %s", status, strings.TrimSpace(string(raw)))
		}
		var repos []repoWithPerms
		if err := json.Unmarshal(raw, &repos); err != nil {
			return nil, fmt.Errorf("github sync: parse visible repos: %w", err)
		}
		for _, r := range repos {
			// Only private repositories are eligible for sync; also skip repos
			// where the user lacks push role entirely (when permissions is omitted
			// we still probe so we never miss a valid repository).
			if !r.Private || (r.Permissions != nil && !r.Permissions.Push) {
				continue
			}
			all = append(all, r.RepoInfo)
		}
		if len(repos) < visibleRepoPageSize {
			return all, nil
		}
	}
	return nil, fmt.Errorf("github sync: repository list exceeds %d repositories", maxVisibleRepoPages*visibleRepoPageSize)
}

func (s *Syncer) probeRepoWriteAccess(ctx context.Context, token string, repo RepoInfo) (accessible, empty bool, err error) {
	owner, name, ok := clip.SplitSyncRepoFullName(repo.FullName)
	if !ok || repo.Name == "" {
		return false, false, nil
	}
	// Send an empty JSON object ({}) so GitHub checks auth/visibility
	// (401/403/404) before validating required content (422) without creating
	// any blob. (Note: GitHub treats unknown encoding values as utf-8 and
	// still returns 201 if content is supplied.)
	status, raw, err := s.apiRequest(ctx, http.MethodPost, s.repoBasePath(owner, name)+"/git/blobs", token, map[string]any{})
	if err != nil {
		return false, false, err
	}
	switch status {
	case http.StatusUnprocessableEntity:
		return true, false, nil
	case http.StatusConflict:
		if strings.Contains(strings.ToLower(string(raw)), "empty") {
			return true, true, nil
		}
		return false, false, nil
	default:
		return false, false, nil
	}
}

func (s *Syncer) isRepoEmpty(ctx context.Context, token string, repo RepoInfo) (bool, error) {
	owner, name, ok := clip.SplitSyncRepoFullName(repo.FullName)
	if !ok {
		return false, fmt.Errorf("github sync: invalid repository %q", repo.FullName)
	}
	status, raw, err := s.apiRequest(ctx, http.MethodGet, s.repoBasePath(owner, name)+"/contents", token, nil)
	if err != nil {
		return false, fmt.Errorf("github sync: check empty repository: %w", err)
	}
	if status == http.StatusNotFound && strings.Contains(strings.ToLower(string(raw)), "empty") {
		return true, nil
	}
	return false, nil
}

func (s *Syncer) initializeEmptyRepo(ctx context.Context, token string, repo RepoInfo) error {
	owner, name, ok := clip.SplitSyncRepoFullName(repo.FullName)
	if !ok {
		return fmt.Errorf("github sync: invalid repository %q", repo.FullName)
	}
	payload := map[string]any{
		"message": "chore: initialize GoPaste sync repository",
		"content": base64.StdEncoding.EncodeToString([]byte("GoPaste sync repository\n")),
		"branch":  s.cfg.Branch,
	}
	status, raw, err := s.apiRequest(ctx, http.MethodPut, s.repoBasePath(owner, name)+"/contents/README.md", token, payload)
	if err != nil {
		return fmt.Errorf("github sync: initialize empty repository: %w", err)
	}
	if status == http.StatusCreated || status == http.StatusOK {
		return nil
	}
	return fmt.Errorf("github sync: initialize empty repository HTTP %d: %s", status, strings.TrimSpace(string(raw)))
}

type gitTreeEntry struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
	SHA  string `json:"sha"`
}

// gitTreeCreateEntry omits omitempty on SHA so nil marshals as "sha": null
// for GitHub Git Trees API deletions when using base_tree.
type gitTreeCreateEntry struct {
	Path string  `json:"path"`
	Mode string  `json:"mode"`
	Type string  `json:"type"`
	SHA  *string `json:"sha"`
}

func (s *Syncer) createBlob(ctx context.Context, tok, repoBase string, data []byte) (string, error) {
	status, raw, err := s.apiRequest(ctx, http.MethodPost, repoBase+"/git/blobs", tok, map[string]any{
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

func (s *Syncer) getBlob(ctx context.Context, tok, repoBase, sha string) ([]byte, error) {
	status, raw, err := s.apiRequest(ctx, http.MethodGet, repoBase+"/git/blobs/"+url.PathEscape(sha), tok, nil)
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

func (s *Syncer) getContentBytes(ctx context.Context, tok, repoBase, filePath string) ([]byte, bool, error) {
	escapedPath := escapeRepoPath(filePath)
	path := fmt.Sprintf("%s/contents/%s?ref=%s",
		repoBase,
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
		data, err := s.getBlob(ctx, tok, repoBase, res.SHA)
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

func (s *Syncer) remoteHeadSHA(ctx context.Context, tok, repoBase string) (string, bool, error) {
	refPath := repoBase + "/git/refs/heads/" + url.PathEscape(s.cfg.Branch)
	status, raw, err := s.apiRequest(ctx, http.MethodGet, refPath, tok, nil)
	if err != nil {
		return "", false, err
	}
	if status == http.StatusNotFound || status == http.StatusConflict {
		return "", false, nil
	}
	if status != http.StatusOK {
		return "", false, fmt.Errorf("github sync: get head ref HTTP %d: %s", status, strings.TrimSpace(string(raw)))
	}
	var refRes struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := json.Unmarshal(raw, &refRes); err != nil {
		return "", false, fmt.Errorf("github sync: parse head ref: %w", err)
	}
	if refRes.Object.SHA == "" {
		return "", false, errors.New("github sync: empty head ref sha")
	}
	return refRes.Object.SHA, true, nil
}

type remoteTree struct {
	commitSHA string
	treeSHA   string
	entries   map[string]gitTreeEntry
	ok        bool
	truncated bool
}

func (s *Syncer) remoteTreeForCommit(ctx context.Context, tok, repoBase, commitSHA string) (remoteTree, error) {
	status, raw, err := s.apiRequest(ctx, http.MethodGet, repoBase+"/git/commits/"+url.PathEscape(commitSHA), tok, nil)
	if err != nil {
		return remoteTree{}, err
	}
	if status == http.StatusNotFound || status == http.StatusConflict {
		return remoteTree{}, nil
	}
	if status != http.StatusOK {
		return remoteTree{}, fmt.Errorf("github sync: get commit HTTP %d: %s", status, strings.TrimSpace(string(raw)))
	}
	var commitRes struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(raw, &commitRes); err != nil {
		return remoteTree{}, fmt.Errorf("github sync: parse commit: %w", err)
	}
	if commitRes.Tree.SHA == "" {
		return remoteTree{}, errors.New("github sync: empty commit tree sha")
	}

	status, raw, err = s.apiRequest(ctx, http.MethodGet, repoBase+"/git/trees/"+url.PathEscape(commitRes.Tree.SHA)+"?recursive=1", tok, nil)
	if err != nil {
		return remoteTree{}, err
	}
	if status == http.StatusNotFound || status == http.StatusConflict {
		return remoteTree{}, nil
	}
	if status != http.StatusOK {
		return remoteTree{}, fmt.Errorf("github sync: get tree HTTP %d: %s", status, strings.TrimSpace(string(raw)))
	}
	var treeRes struct {
		Tree      []gitTreeEntry `json:"tree"`
		Truncated bool           `json:"truncated"`
	}
	if err := json.Unmarshal(raw, &treeRes); err != nil {
		return remoteTree{}, fmt.Errorf("github sync: parse tree: %w", err)
	}
	entries := make(map[string]gitTreeEntry, len(treeRes.Tree))
	for _, entry := range treeRes.Tree {
		if entry.Type == "blob" && entry.Path != "" && entry.SHA != "" {
			mode := entry.Mode
			if mode == "" {
				mode = "100644"
			}
			entries[entry.Path] = gitTreeEntry{
				Path: entry.Path,
				Mode: mode,
				Type: "blob",
				SHA:  entry.SHA,
			}
		}
	}
	return remoteTree{
		commitSHA: commitSHA,
		treeSHA:   commitRes.Tree.SHA,
		entries:   entries,
		ok:        true,
		truncated: treeRes.Truncated,
	}, nil
}

func (s *Syncer) remoteHeadTree(ctx context.Context, tok, repoBase string) (remoteTree, error) {
	commitSHA, ok, err := s.remoteHeadSHA(ctx, tok, repoBase)
	if err != nil || !ok {
		return remoteTree{}, err
	}
	return s.remoteTreeForCommit(ctx, tok, repoBase, commitSHA)
}

func toTreeCreateEntries(entries []gitTreeEntry) []gitTreeCreateEntry {
	out := make([]gitTreeCreateEntry, 0, len(entries))
	for _, e := range entries {
		sha := e.SHA
		out = append(out, gitTreeCreateEntry{
			Path: e.Path,
			Mode: e.Mode,
			Type: e.Type,
			SHA:  &sha,
		})
	}
	return out
}

func snapshotClipToClip(sc SnapshotClip, localPath string, lookup clip.MediaLookup) clip.Clip {
	var blocks []clip.OCRBlock
	if len(sc.OCRBlocks) > 0 {
		blocks = append([]clip.OCRBlock(nil), sc.OCRBlocks...)
	}
	c := clip.Clip{
		ID:         sc.ID,
		Kind:       sc.Kind,
		Hash:       sc.Hash,
		Text:       sc.Text,
		URL:        sc.URL,
		FileName:   sc.FileName,
		FileSize:   sc.FileSize,
		OCRText:    sc.OCRText,
		OCRBlocks:  blocks,
		Pinned:     sc.Pinned,
		MediaPath:  localPath,
		CreatedAt:  sc.CreatedAt,
		UpdatedAt:  sc.UpdatedAt,
		UploadedAt: sc.UploadedAt,
	}
	if c.Kind == clip.KindImage && c.MediaPath == "" && lookup != nil {
		if found, ok := lookup.FindMedia(sc.Hash); ok {
			c.MediaPath = found
		}
	}
	return c
}

func cloneClipsSlice(src []clip.Clip) []clip.Clip {
	if len(src) == 0 {
		return nil
	}
	out := make([]clip.Clip, len(src))
	for i, c := range src {
		if len(c.OCRBlocks) > 0 {
			c.OCRBlocks = append([]clip.OCRBlock(nil), c.OCRBlocks...)
		}
		out[i] = c
	}
	return out
}

func cloneDeletedMap(src map[string]time.Time) map[string]time.Time {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]time.Time, len(src))
	maps.Copy(out, src)
	return out
}

func canonicalizeDeleted(src map[string]time.Time) map[string]time.Time {
	if len(src) == 0 {
		return nil
	}
	var out map[string]time.Time
	for h, ts := range src {
		if h == "" || ts.IsZero() {
			continue
		}
		if out == nil {
			out = make(map[string]time.Time, len(src))
		}
		out[h] = ts.UTC()
	}
	return out
}

func cloneSnapshot(src *Snapshot) *Snapshot {
	if src == nil {
		return nil
	}
	dst := &Snapshot{
		Version:                  src.Version,
		UpdatedAt:                src.UpdatedAt,
		CommitsSinceCompact:      src.CommitsSinceCompact,
		DeletedMediaSinceCompact: src.DeletedMediaSinceCompact,
		Deleted:                  cloneDeletedMap(src.Deleted),
	}
	if len(src.Clips) > 0 {
		dst.Clips = make([]SnapshotClip, len(src.Clips))
		for i, sc := range src.Clips {
			if len(sc.OCRBlocks) > 0 {
				sc.OCRBlocks = append([]clip.OCRBlock(nil), sc.OCRBlocks...)
			}
			dst.Clips[i] = sc
		}
	}
	return dst
}

func passphraseHash(enc bool, pass string) [32]byte {
	if !enc {
		return [32]byte{}
	}
	return sha256.Sum256([]byte(pass))
}

func indexRemoteMediaByHash(remoteEntries map[string]gitTreeEntry, enc bool) map[string]gitTreeEntry {
	if len(remoteEntries) == 0 {
		return nil
	}
	paths := make([]string, 0, len(remoteEntries))
	for p := range remoteEntries {
		if strings.HasPrefix(p, "media/") {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	sort.Strings(paths)
	out := make(map[string]gitTreeEntry, len(paths))
	for _, p := range paths {
		rest := strings.TrimPrefix(p, "media/")
		if rest == "" || strings.Contains(rest, "/") {
			continue
		}
		if enc {
			if !strings.HasSuffix(rest, ".enc") {
				continue
			}
			rest = strings.TrimSuffix(rest, ".enc")
		} else {
			if strings.HasSuffix(rest, ".enc") {
				continue
			}
		}
		hash, ext, ok := strings.Cut(rest, ".")
		if !ok || hash == "" || ext == "" || strings.Contains(ext, ".") {
			continue
		}
		if _, exists := out[hash]; !exists {
			out[hash] = remoteEntries[p]
		}
	}
	return out
}

func statMediaSize(c clip.Clip, cachedMediaSizes map[string]int64) int64 {
	if c.MediaPath != "" {
		if info, err := os.Stat(c.MediaPath); err == nil && !info.IsDir() {
			return info.Size()
		}
	}
	if c.FilePath != "" {
		if info, err := os.Stat(c.FilePath); err == nil && !info.IsDir() {
			return info.Size()
		}
	}
	if sz := cachedMediaSizes[c.Hash]; sz > 0 {
		return sz
	}
	return c.FileSize
}

func compareSnapshotClip(a, b SnapshotClip) int {
	if c := cmp.Compare(a.Hash, b.Hash); c != 0 {
		return c
	}
	if c := cmp.Compare(a.ID, b.ID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Kind, b.Kind); c != 0 {
		return c
	}
	if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
		return c
	}
	if c := a.UpdatedAt.Compare(b.UpdatedAt); c != 0 {
		return c
	}
	if c := cmp.Compare(a.MediaFile, b.MediaFile); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Text, b.Text); c != 0 {
		return c
	}
	if c := cmp.Compare(a.URL, b.URL); c != 0 {
		return c
	}
	if c := cmp.Compare(a.FileName, b.FileName); c != 0 {
		return c
	}
	if c := cmp.Compare(a.FileSize, b.FileSize); c != 0 {
		return c
	}
	if c := cmp.Compare(a.MediaSize, b.MediaSize); c != 0 {
		return c
	}
	if a.Pinned != b.Pinned {
		if a.Pinned {
			return 1
		}
		return -1
	}
	if c := a.UploadedAt.Compare(b.UploadedAt); c != 0 {
		return c
	}
	if c := cmp.Compare(a.OCRText, b.OCRText); c != 0 {
		return c
	}
	return cmp.Compare(len(a.OCRBlocks), len(b.OCRBlocks))
}

func snapshotClipsEqual(a, b SnapshotClip) bool {
	return a.ID == b.ID &&
		a.Kind == b.Kind &&
		a.Hash == b.Hash &&
		a.Text == b.Text &&
		a.URL == b.URL &&
		a.FileName == b.FileName &&
		a.FileSize == b.FileSize &&
		a.OCRText == b.OCRText &&
		slices.Equal(a.OCRBlocks, b.OCRBlocks) &&
		a.Pinned == b.Pinned &&
		a.MediaFile == b.MediaFile &&
		a.MediaSize == b.MediaSize &&
		a.CreatedAt.Equal(b.CreatedAt) &&
		a.UpdatedAt.Equal(b.UpdatedAt) &&
		a.UploadedAt.Equal(b.UploadedAt)
}

func snapshotsEqualCanonical(a, b *Snapshot) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Version != b.Version {
		return false
	}
	if len(a.Clips) != len(b.Clips) {
		return false
	}
	if len(a.Deleted) != len(b.Deleted) {
		return false
	}
	for k, ta := range a.Deleted {
		tb, ok := b.Deleted[k]
		if !ok || !ta.Equal(tb) {
			return false
		}
	}
	ac := append([]SnapshotClip(nil), a.Clips...)
	bc := append([]SnapshotClip(nil), b.Clips...)
	slices.SortFunc(ac, compareSnapshotClip)
	slices.SortFunc(bc, compareSnapshotClip)
	for i := range ac {
		if !snapshotClipsEqual(ac[i], bc[i]) {
			return false
		}
	}
	return true
}

func mediaSetsEqual(active map[string]struct{}, remoteEntries map[string]gitTreeEntry) bool {
	activeCount := 0
	for p := range active {
		if !strings.HasPrefix(p, "media/") {
			continue
		}
		if _, ok := remoteEntries[p]; !ok {
			return false
		}
		activeCount++
	}
	remoteCount := 0
	for p := range remoteEntries {
		if !strings.HasPrefix(p, "media/") {
			continue
		}
		if _, ok := active[p]; !ok {
			return false
		}
		remoteCount++
	}
	return activeCount == remoteCount
}

// PushSnapshot writes Text, Link, Color, and Image Clips (<= MaxAutoImageSize)
// to the remote Sync Snapshot using incremental Git commits (base_tree + parent)
// or periodic orphan compaction when thresholds are reached.
// Video, Audio, and File Clips are excluded from automatic background sync.
func (s *Syncer) PushSnapshot(ctx context.Context, clips []clip.Clip) error {
	return s.PushSnapshotWithTombstones(ctx, clips, nil)
}

// ForceRewriteSnapshot force-pushes a fresh orphan single-commit Sync Snapshot
// using the current encryption mode (dropping any prior snapshot.json/snapshot.enc
// and old-format media/* blobs). Used for encryption boundary transitions and
// forgotten-passphrase overwrite resets (see ADR-0002, ADR-0009).
func (s *Syncer) ForceRewriteSnapshot(ctx context.Context, clips []clip.Clip, deleted map[string]time.Time) error {
	s.invalidatePullCache()
	return s.pushSnapshotInternal(ctx, clips, deleted, false)
}

// PushSnapshotWithTombstones writes Text, Link, Color, and Image Clips along
// with deletion tombstones, reusing unchanged media/* blob SHAs from the
// current branch HEAD tree and pushing incrementally unless compaction triggers.
func (s *Syncer) PushSnapshotWithTombstones(ctx context.Context, clips []clip.Clip, deleted map[string]time.Time) error {
	return s.pushSnapshotInternal(ctx, clips, deleted, true)
}

type osFileAccess struct{}

var _ clip.FileAccess = osFileAccess{}

func (osFileAccess) ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func (osFileAccess) StatFile(path string) (int64, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return 0, false
	}
	return info.Size(), true
}

func (s *Syncer) pushSnapshotInternal(ctx context.Context, clips []clip.Clip, deleted map[string]time.Time, allowIncremental bool) error {
	s.mu.RLock()
	gen := s.cacheGen
	s.mu.RUnlock()

	tok, err := s.token(ctx)
	if err != nil {
		return err
	}
	_, isOverride := encryptionOverrideFrom(ctx)
	enc := s.encryptionEnabled(ctx)
	var pass string
	if enc {
		pass, err = s.passphrase(ctx)
		if err != nil {
			return err
		}
	}
	passHash := passphraseHash(enc, pass)
	owner, repoName, err := s.repoParts()
	if err != nil {
		return err
	}
	repoBase := s.repoBasePath(owner, repoName)

	remote, err := s.remoteHeadTree(ctx, tok, repoBase)
	if err != nil {
		return err
	}

	snapPath := snapshotPlainPath
	otherSnapPath := snapshotEncPath
	if enc {
		snapPath = snapshotEncPath
		otherSnapPath = snapshotPlainPath
	}
	_, hasOtherSnap := remote.entries[otherSnapPath]

	remoteMediaByHash := indexRemoteMediaByHash(remote.entries, enc)
	var (
		cachedMediaSizes map[string]int64
		prevCommits      int
		prevDeletedMedia int
		baselineSnap     *Snapshot
		baselineHeadSHA  string
		baselineEnc      bool
		baselinePassHash [32]byte
	)
	s.mu.RLock()
	needRemoteSnap := allowIncremental && remote.ok && remote.commitSHA != "" && !hasOtherSnap &&
		(s.cache.snap == nil || s.cache.headSHA != remote.commitSHA || s.cache.enc != enc || s.cache.passHash != passHash)
	if s.cache.snap != nil {
		if s.cache.headSHA == remote.commitSHA && s.cache.enc == enc && s.cache.passHash == passHash {
			prevCommits = s.cache.snap.CommitsSinceCompact
			prevDeletedMedia = s.cache.snap.DeletedMediaSinceCompact
			baselineSnap = cloneSnapshot(s.cache.snap)
			baselineHeadSHA = s.cache.headSHA
			baselineEnc = s.cache.enc
			baselinePassHash = s.cache.passHash
		}
		cachedMediaSizes = make(map[string]int64, len(s.cache.snap.Clips))
		for _, sc := range s.cache.snap.Clips {
			if sc.Kind == clip.KindImage && sc.Hash != "" && sc.MediaSize > 0 {
				cachedMediaSizes[sc.Hash] = sc.MediaSize
			}
		}
	}
	s.mu.RUnlock()

	if needRemoteSnap {
		if snapEntry, ok := remote.entries[snapPath]; ok {
			snapData, getErr := s.getBlob(ctx, tok, repoBase, snapEntry.SHA)
			if getErr != nil {
				return getErr
			}
			if enc {
				snapData, getErr = Decrypt(snapData, pass)
				if getErr != nil {
					if errors.Is(getErr, ErrDecryptionFailed) {
						return getErr
					}
					snapData = nil
				}
			}
			if snapData != nil {
				var remoteSnap Snapshot
				if json.Unmarshal(snapData, &remoteSnap) == nil {
					remoteSnap.Deleted = canonicalizeDeleted(remoteSnap.Deleted)
					prevCommits = remoteSnap.CommitsSinceCompact
					prevDeletedMedia = remoteSnap.DeletedMediaSinceCompact
					baselineSnap = &remoteSnap
					baselineHeadSHA = remote.commitSHA
					baselineEnc = enc
					baselinePassHash = passHash
					if cachedMediaSizes == nil {
						cachedMediaSizes = make(map[string]int64, len(remoteSnap.Clips))
					}
					for _, sc := range remoteSnap.Clips {
						if sc.Kind == clip.KindImage && sc.Hash != "" && sc.MediaSize > 0 {
							if _, exists := cachedMediaSizes[sc.Hash]; !exists {
								cachedMediaSizes[sc.Hash] = sc.MediaSize
							}
						}
					}
				}
			}
		}
	}

	type pendingBlob struct {
		mediaPath string
		imgBytes  []byte
	}
	media := s.mediaStore()
	snapClips := make([]SnapshotClip, 0, len(clips))
	localMediaPaths := make([]string, 0, len(clips))
	treeEntries := make([]gitTreeEntry, 0, len(clips)+1)
	seenBlobs := make(map[string]struct{})
	var pending []pendingBlob

	for _, c := range clips {
		switch c.Kind {
		case clip.KindText, clip.KindLink, clip.KindColor:
			snapClips = append(snapClips, SnapshotClip{
				ID:         c.ID,
				Kind:       c.Kind,
				Hash:       c.Hash,
				Text:       c.Text,
				URL:        c.URL,
				OCRText:    c.OCRText,
				Pinned:     c.Pinned,
				CreatedAt:  c.CreatedAt,
				UpdatedAt:  c.UpdatedAt,
				UploadedAt: c.UploadedAt,
			})
			localMediaPaths = append(localMediaPaths, "")
		case clip.KindImage:
			var mediaPath string
			var mediaSize int64
			if existing, ok := remoteMediaByHash[c.Hash]; allowIncremental && c.Hash != "" && ok {
				mediaPath = existing.Path
				if _, dup := seenBlobs[mediaPath]; !dup {
					seenBlobs[mediaPath] = struct{}{}
					treeEntries = append(treeEntries, existing)
				}
				mediaSize = statMediaSize(c, cachedMediaSizes)
			} else {
				imgBytes, readErr := clip.ReadImageBytes(c, media, osFileAccess{}, s.cfg.MaxAutoImageSize)
				if readErr != nil {
					continue
				}
				fallbackPath := c.FilePath
				if fallbackPath == "" {
					fallbackPath = c.MediaPath
				}
				mediaPath = "media/" + c.Hash + clip.ImageExtension(imgBytes, fallbackPath)
				if enc {
					mediaPath += ".enc"
				}
				if _, dup := seenBlobs[mediaPath]; !dup {
					seenBlobs[mediaPath] = struct{}{}
					pending = append(pending, pendingBlob{mediaPath: mediaPath, imgBytes: imgBytes})
				}
				mediaSize = int64(len(imgBytes))
			}
			var blocks []clip.OCRBlock
			if len(c.OCRBlocks) > 0 {
				blocks = append([]clip.OCRBlock(nil), c.OCRBlocks...)
			}
			snapClips = append(snapClips, SnapshotClip{
				ID:         c.ID,
				Kind:       c.Kind,
				Hash:       c.Hash,
				OCRText:    c.OCRText,
				OCRBlocks:  blocks,
				Pinned:     c.Pinned,
				MediaFile:  mediaPath,
				MediaSize:  mediaSize,
				CreatedAt:  c.CreatedAt,
				UpdatedAt:  c.UpdatedAt,
				UploadedAt: c.UploadedAt,
			})
			localMediaPaths = append(localMediaPaths, c.MediaPath)
		case clip.KindVideo, clip.KindAudio, clip.KindFile:
			// Never auto-sync Video, Audio, or File source bytes; they use UploadMedia.
			continue
		}
	}

	deletedCopy := canonicalizeDeleted(deleted)
	snap := Snapshot{
		Version:   snapshotVersion,
		UpdatedAt: time.Now().UTC(),
		Clips:     snapClips,
		Deleted:   deletedCopy,
	}

	if allowIncremental && remote.ok && remote.commitSHA != "" && !remote.truncated && len(pending) == 0 {
		_, hasSnap := remote.entries[snapPath]
		if hasSnap && !hasOtherSnap && mediaSetsEqual(seenBlobs, remote.entries) {
			if baselineSnap != nil &&
				baselineHeadSHA == remote.commitSHA &&
				baselineEnc == enc &&
				baselinePassHash == passHash &&
				snapshotsEqualCanonical(baselineSnap, &snap) {
				return nil
			}
		}
	}

	var removedMediaPaths []string
	for p := range remote.entries {
		if strings.HasPrefix(p, "media/") {
			if _, active := seenBlobs[p]; !active {
				removedMediaPaths = append(removedMediaPaths, p)
			}
		}
	}
	sort.Strings(removedMediaPaths)

	canIncremental := allowIncremental && remote.ok && remote.commitSHA != "" && remote.treeSHA != ""
	compact := !canIncremental ||
		hasOtherSnap ||
		prevCommits+1 >= s.cfg.CompactCommitThreshold ||
		prevDeletedMedia+len(removedMediaPaths) >= s.cfg.CompactDeletedMediaThreshold
	if remote.truncated && compact {
		if !canIncremental || hasOtherSnap {
			return errors.New("github sync: remote repository tree is truncated; refusing orphan compaction that could drop unseen uploads/*")
		}
		compact = false
	}

	if compact {
		snap.CommitsSinceCompact = 0
		snap.DeletedMediaSinceCompact = 0
	} else {
		snap.CommitsSinceCompact = prevCommits + 1
		snap.DeletedMediaSinceCompact = prevDeletedMedia + len(removedMediaPaths)
	}

	var uploaded []gitTreeEntry
	if len(pending) > 0 {
		uploaded = make([]gitTreeEntry, len(pending))
		uploadCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		sem := make(chan struct{}, maxSyncBlobConcurrency)
		var wg sync.WaitGroup
		var errMu sync.Mutex
		var firstErr error
		setErr := func(e error) {
			errMu.Lock()
			if firstErr == nil {
				firstErr = e
				cancel()
			}
			errMu.Unlock()
		}

		for i, job := range pending {
			wg.Add(1)
			go func(idx int, pb pendingBlob) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-uploadCtx.Done():
					return
				}
				defer func() { <-sem }()

				blobBytes := pb.imgBytes
				if enc {
					var encErr error
					blobBytes, encErr = Encrypt(pb.imgBytes, pass)
					if encErr != nil {
						setErr(encErr)
						return
					}
				}
				sha, blobErr := s.createBlob(uploadCtx, tok, repoBase, blobBytes)
				if blobErr != nil {
					setErr(blobErr)
					return
				}
				uploaded[idx] = gitTreeEntry{
					Path: pb.mediaPath,
					Mode: "100644",
					Type: "blob",
					SHA:  sha,
				}
			}(i, job)
		}
		wg.Wait()
		if firstErr != nil {
			return firstErr
		}
		treeEntries = append(treeEntries, uploaded...)
	}

	snapBytes, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	if enc {
		snapBytes, err = Encrypt(snapBytes, pass)
		if err != nil {
			return err
		}
	}
	snapSHA, err := s.createBlob(ctx, tok, repoBase, snapBytes)
	if err != nil {
		return err
	}
	snapEntry := gitTreeEntry{
		Path: snapPath,
		Mode: "100644",
		Type: "blob",
		SHA:  snapSHA,
	}

	treePayload := make(map[string]any, 2)
	var commitParents []string
	var forceRef bool
	if compact {
		treeEntries = append(treeEntries, snapEntry)
		// Preserve manually uploaded files under uploads/* while dropping removed media/* blobs.
		var uploadPaths []string
		for p := range remote.entries {
			if strings.HasPrefix(p, "uploads/") {
				uploadPaths = append(uploadPaths, p)
			}
		}
		sort.Strings(uploadPaths)
		for _, p := range uploadPaths {
			if _, dup := seenBlobs[p]; !dup {
				treeEntries = append(treeEntries, remote.entries[p])
				seenBlobs[p] = struct{}{}
			}
		}
		treePayload["tree"] = toTreeCreateEntries(treeEntries)
		commitParents = []string{}
		forceRef = true
	} else {
		reqEntries := toTreeCreateEntries(uploaded)
		reqEntries = append(reqEntries, gitTreeCreateEntry{
			Path: snapEntry.Path,
			Mode: snapEntry.Mode,
			Type: snapEntry.Type,
			SHA:  &snapSHA,
		})
		for _, p := range removedMediaPaths {
			reqEntries = append(reqEntries, gitTreeCreateEntry{
				Path: p,
				Mode: "100644",
				Type: "blob",
				SHA:  nil,
			})
		}
		treePayload["base_tree"] = remote.treeSHA
		treePayload["tree"] = reqEntries
		commitParents = []string{remote.commitSHA}
		forceRef = false
	}

	status, raw, err := s.apiRequest(ctx, http.MethodPost, repoBase+"/git/trees", tok, treePayload)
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

	status, raw, err = s.apiRequest(ctx, http.MethodPost, repoBase+"/git/commits", tok, map[string]any{
		"message": "chore: sync snapshot",
		"tree":    treeRes.SHA,
		"parents": commitParents,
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
		"force": forceRef,
	})
	if err != nil {
		s.invalidatePullCache()
		return fmt.Errorf("github sync: update ref: %w", err)
	}
	if compact && (status == http.StatusNotFound || (status == http.StatusUnprocessableEntity && !remote.ok)) {
		status, raw, err = s.apiRequest(ctx, http.MethodPost, repoBase+"/git/refs", tok, map[string]any{
			"ref": "refs/heads/" + s.cfg.Branch,
			"sha": commitRes.SHA,
		})
		if err != nil {
			s.invalidatePullCache()
			return fmt.Errorf("github sync: create ref: %w", err)
		}
	}
	if status != http.StatusOK && status != http.StatusCreated {
		if !compact {
			s.invalidatePullCache()
		}
		return fmt.Errorf("github sync: update ref HTTP %d: %s", status, strings.TrimSpace(string(raw)))
	}

	if !isOverride {
		lookup, _ := media.(clip.MediaLookup)
		cachedClips := make([]clip.Clip, len(snapClips))
		for i, sc := range snapClips {
			cachedClips[i] = snapshotClipToClip(sc, localMediaPaths[i], lookup)
		}
		s.mu.Lock()
		if s.cacheGen == gen {
			s.cache = pullCache{
				headSHA:  commitRes.SHA,
				enc:      enc,
				passHash: passHash,
				clips:    cachedClips,
				deleted:  cloneDeletedMap(deletedCopy),
				snap:     cloneSnapshot(&snap),
			}
		}
		s.mu.Unlock()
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
	owner, name, err := s.repoParts()
	if err != nil {
		return nil, nil, err
	}
	repoBase := s.repoBasePath(owner, name)

	media := s.mediaStore()
	_, isOverride := encryptionOverrideFrom(ctx)
	s.mu.RLock()
	gen := s.cacheGen
	s.mu.RUnlock()

	headSHA, headOK, err := s.remoteHeadSHA(ctx, tok, repoBase)
	if err != nil {
		return nil, nil, err
	}
	if !headOK || headSHA == "" {
		s.invalidatePullCache()
		return nil, nil, nil
	}

	var passHash [32]byte
	var pass string
	if !isOverride {
		s.mu.RLock()
		cachedHead := s.cache.headSHA
		cachedEnc := s.cache.enc
		cachedPassHash := s.cache.passHash
		s.mu.RUnlock()
		if cachedHead == headSHA {
			var passOK bool
			if !cachedEnc {
				passOK = true
			} else if curPass, pErr := s.passphrase(ctx); pErr == nil {
				passOK = passphraseHash(true, curPass) == cachedPassHash
			}
			if passOK {
				s.mu.RLock()
				cacheHit := s.cache.headSHA == headSHA && s.cache.enc == cachedEnc && s.cache.passHash == cachedPassHash
				var cachedClips []clip.Clip
				var cachedDeleted map[string]time.Time
				var cachedSnap *Snapshot
				if cacheHit {
					cachedClips = cloneClipsSlice(s.cache.clips)
					cachedDeleted = cloneDeletedMap(s.cache.deleted)
					cachedSnap = cloneSnapshot(s.cache.snap)
				}
				s.mu.RUnlock()
				if cacheHit && cachedMediaIntact(media, cachedClips, cachedSnap) {
					return cachedClips, cachedDeleted, nil
				}
			}
		}
	}

	remote, err := s.remoteTreeForCommit(ctx, tok, repoBase, headSHA)
	if err != nil {
		return nil, nil, err
	}
	if !remote.ok {
		return nil, nil, nil
	}
	entries := remote.entries
	truncated := remote.truncated

	var (
		snapBytes     []byte
		snapEncrypted bool
		found         bool
	)
	if entry, ok := entries[snapshotEncPath]; ok {
		snapBytes, err = s.getBlob(ctx, tok, repoBase, entry.SHA)
		if err != nil {
			return nil, nil, err
		}
		snapEncrypted = true
		found = true
	} else if entry, ok := entries[snapshotPlainPath]; ok {
		snapBytes, err = s.getBlob(ctx, tok, repoBase, entry.SHA)
		if err != nil {
			return nil, nil, err
		}
		found = true
	} else if truncated {
		snapBytes, found, err = s.getContentBytes(ctx, tok, repoBase, snapshotEncPath)
		if err != nil {
			return nil, nil, err
		}
		if found {
			snapEncrypted = true
		} else {
			snapBytes, found, err = s.getContentBytes(ctx, tok, repoBase, snapshotPlainPath)
			if err != nil {
				return nil, nil, err
			}
		}
	}
	if !found {
		return nil, nil, nil
	}
	if snapEncrypted {
		if pass == "" {
			pass, err = s.passphrase(ctx)
			if err != nil {
				return nil, nil, err
			}
		}
		passHash = passphraseHash(true, pass)
		snapBytes, err = Decrypt(snapBytes, pass)
		if err != nil {
			return nil, nil, err
		}
	}

	var snap Snapshot
	if err := json.Unmarshal(snapBytes, &snap); err != nil {
		return nil, nil, fmt.Errorf("github sync: parse snapshot: %w", err)
	}

	lookup, _ := media.(clip.MediaLookup)
	out := make([]clip.Clip, 0, len(snap.Clips))
	var needDownload []int
	var needPass bool
	for _, sc := range snap.Clips {
		var l clip.MediaLookup
		if sc.MediaFile != "" && media != nil {
			l = lookup
		}
		c := snapshotClipToClip(sc, "", l)
		idx := len(out)
		if sc.Kind == clip.KindImage && sc.MediaFile != "" && media != nil && c.MediaPath == "" {
			if strings.HasSuffix(sc.MediaFile, ".enc") {
				needPass = true
			}
			needDownload = append(needDownload, idx)
		}
		out = append(out, c)
	}

	if len(needDownload) > 0 {
		if needPass && pass == "" {
			pass, err = s.passphrase(ctx)
			if err != nil {
				return nil, nil, err
			}
		}
		dlCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		sem := make(chan struct{}, maxSyncBlobConcurrency)
		var wg sync.WaitGroup
		var errMu sync.Mutex
		var firstErr error
		setErr := func(e error) {
			errMu.Lock()
			if firstErr == nil {
				firstErr = e
				cancel()
			}
			errMu.Unlock()
		}

		for _, idx := range needDownload {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-dlCtx.Done():
					return
				}
				defer func() { <-sem }()

				sc := snap.Clips[i]
				var (
					blob  []byte
					dlErr error
				)
				if entry, ok := entries[sc.MediaFile]; ok && entry.SHA != "" {
					blob, dlErr = s.getBlob(dlCtx, tok, repoBase, entry.SHA)
					if dlErr != nil {
						setErr(dlErr)
						return
					}
				} else if truncated {
					var ok bool
					blob, ok, dlErr = s.getContentBytes(dlCtx, tok, repoBase, sc.MediaFile)
					if dlErr != nil {
						setErr(dlErr)
						return
					}
					if !ok {
						return
					}
				} else {
					return
				}
				if strings.HasSuffix(sc.MediaFile, ".enc") {
					blob, dlErr = Decrypt(blob, pass)
					if dlErr != nil {
						setErr(dlErr)
						return
					}
				}
				mediaPath, saveErr := media.SaveMedia(sc.Hash, blob)
				if saveErr != nil {
					setErr(saveErr)
					return
				}
				out[i].MediaPath = mediaPath
			}(idx)
		}
		wg.Wait()
		if firstErr != nil {
			return nil, nil, firstErr
		}
	}

	if !isOverride && headOK && headSHA != "" {
		cachedSnap := cloneSnapshot(&snap)
		cachedSnap.Deleted = canonicalizeDeleted(cachedSnap.Deleted)
		s.mu.Lock()
		if s.cacheGen == gen {
			s.cache = pullCache{
				headSHA:  headSHA,
				enc:      snapEncrypted,
				passHash: passHash,
				clips:    cloneClipsSlice(out),
				deleted:  cloneDeletedMap(snap.Deleted),
				snap:     cachedSnap,
			}
		}
		s.mu.Unlock()
	}
	return out, snap.Deleted, nil
}

func cachedMediaIntact(media clip.MediaStore, clips []clip.Clip, snap *Snapshot) bool {
	if media == nil {
		return true
	}
	var snapMedia map[string]string
	if snap != nil {
		for _, sc := range snap.Clips {
			if sc.Kind == clip.KindImage && sc.Hash != "" && sc.MediaFile != "" {
				if snapMedia == nil {
					snapMedia = make(map[string]string)
				}
				snapMedia[sc.Hash] = sc.MediaFile
			}
		}
	}
	lookup, hasLookup := media.(clip.MediaLookup)
	for i := range clips {
		c := &clips[i]
		if c.Kind != clip.KindImage {
			continue
		}
		if c.MediaPath == "" {
			if snapMedia[c.Hash] == "" {
				continue
			}
			if hasLookup {
				if localPath, ok := lookup.FindMedia(c.Hash); ok {
					c.MediaPath = localPath
					continue
				}
			}
			return false
		}
		if info, err := os.Stat(c.MediaPath); err == nil && !info.IsDir() {
			continue
		}
		if hasLookup {
			if localPath, ok := lookup.FindMedia(c.Hash); ok {
				c.MediaPath = localPath
				continue
			}
		}
		return false
	}
	return true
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

	owner, repoName, err := s.repoParts()
	if err != nil {
		return err
	}
	repoBase := s.repoBasePath(owner, repoName)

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
	contentEndpoint := fmt.Sprintf("%s/contents/%s", repoBase, escaped)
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
