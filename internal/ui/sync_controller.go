package ui

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

const (
	defaultSyncDebounce       = 10 * time.Second
	defaultSyncMinInterval    = 60 * time.Second
	defaultSyncManualCooldown = 3 * time.Second
	syncConnectTimeout        = 30 * time.Second
)

type syncSchedule struct {
	debounce       time.Duration
	minInterval    time.Duration
	manualCooldown time.Duration
	configured     bool
}

func (s syncSchedule) resolved() (debounce, minInterval, manualCooldown time.Duration) {
	if !s.configured {
		return defaultSyncDebounce, defaultSyncMinInterval, defaultSyncManualCooldown
	}
	debounce, minInterval, manualCooldown = s.debounce, s.minInterval, s.manualCooldown
	if debounce < 0 {
		debounce = 0
	}
	if minInterval < 0 {
		minInterval = 0
	}
	if manualCooldown < 0 {
		manualCooldown = 0
	}
	return debounce, minInterval, manualCooldown
}

// nextAutoSyncDelay returns how long to wait before starting an automatic sync
// given the minimum push interval and any active rate-limit backoff deadline.
func nextAutoSyncDelay(now, lastAutoSyncAt, rateLimitUntil time.Time, minInterval time.Duration) time.Duration {
	var earliest time.Time
	if minInterval > 0 && !lastAutoSyncAt.IsZero() {
		earliest = lastAutoSyncAt.Add(minInterval)
	}
	if !rateLimitUntil.IsZero() && rateLimitUntil.After(earliest) {
		earliest = rateLimitUntil
	}
	if !earliest.IsZero() && now.Before(earliest) {
		return earliest.Sub(now)
	}
	return 0
}

// WithSyncer attaches the remote SyncClient used for GitHub Authorization, snapshot
// sync, and manual Video/Audio/File uploads.
func WithSyncer(syncer clip.SyncClient) AppOption {
	return func(a *App) {
		a.syncer = syncer
	}
}

// WithSecrets attaches the Secrets store used to persist remote sync tokens and
// optional encryption passphrases (NEVER stored in cx.Storage or bbolt).
func WithSecrets(secrets clip.Secrets) AppOption {
	return func(a *App) {
		a.secrets = secrets
	}
}

// WithSyncSchedule overrides automatic debounce, minimum automatic push interval,
// and manual sync cooldown (useful for deterministic rate-limiting tests).
func WithSyncSchedule(debounce, minInterval, manualCooldown time.Duration) AppOption {
	return func(a *App) {
		a.syncSched = syncSchedule{
			debounce:       debounce,
			minInterval:    minInterval,
			manualCooldown: manualCooldown,
			configured:     true,
		}
	}
}

type syncControllerOptions struct {
	root           *core.Scope
	svc            *clip.Service
	syncer         clip.SyncClient
	secrets        clip.Secrets
	schedule       syncSchedule
	initialEncOn   bool
	initialRepo    string
	initialPrivate bool
	savePrefs      func(mutate func(*clip.Settings)) error
	onSynced       func()
	onOpenSettings func()
	notify         func(core.Notification)
}

// syncController owns remote Sync Snapshot orchestration, GitHub Authorization,
// encryption transitions, rate-limit scheduling, and manual media uploads
// without reaching into *App.
type syncController struct {
	root           *core.Scope
	svc            *clip.Service
	syncer         clip.SyncClient
	secrets        clip.Secrets
	schedule       syncSchedule
	savePrefs      func(mutate func(*clip.Settings)) error
	onSynced       func()
	onOpenSettings func()
	notify         func(core.Notification)

	connected              *core.Signal[bool]
	hasSynced              *core.Signal[bool]
	lastSyncedAt           *core.Signal[time.Time]
	user                   *core.Signal[string]
	repo                   *core.Signal[string]
	repoPrivate            *core.Signal[bool]
	connectOpen            *core.Signal[bool]
	connecting             *core.Signal[bool]
	authDraft              *core.Signal[string]
	authRepoDraft          *core.Signal[string]
	syncing                *core.Signal[bool]
	statusMsg              *core.Signal[string]
	errorMsg               *core.Signal[string]
	encryptionOn           *core.Signal[bool]
	passphraseDraft        *core.Signal[string]
	passphraseSaved        *core.Signal[string]
	passphraseConfigured   *core.Signal[bool]
	decryptFailed          *core.Signal[bool]
	decryptConfirmOpen     *core.Signal[bool]
	resetRemoteConfirmOpen *core.Signal[bool]
	uploading              *core.Signal[bool]
	uploadClipID           *core.Signal[string]
	uploadStatus           *core.Signal[string]
	uploadError            *core.Signal[string]

	passphraseRef        core.Ref
	rootCtx              context.Context
	syncCancel           context.CancelFunc
	connectCancel        context.CancelFunc
	connectGen           uint64
	passphraseGen        uint64
	sessionGen           uint64
	reenteringPassphrase bool
	stopDebounce         func() bool
	stopRateRetry        func() bool
	lastAutoSyncAt       time.Time
	lastManualSyncAt     time.Time
	rateLimitUntil       time.Time
}

func newSyncController(opts syncControllerOptions) *syncController {
	cx := opts.root
	var rootCtx context.Context
	cx.Run(func() {
		rootCtx = cx.Context()
	})
	opts.syncer.SetEncryptionEnabled(opts.initialEncOn)
	opts.syncer.SetRepoFullName(opts.initialRepo)

	return &syncController{
		root:                   cx,
		svc:                    opts.svc,
		syncer:                 opts.syncer,
		secrets:                opts.secrets,
		schedule:               opts.schedule,
		savePrefs:              opts.savePrefs,
		onSynced:               opts.onSynced,
		onOpenSettings:         opts.onOpenSettings,
		notify:                 opts.notify,
		connected:              core.NewSignal(cx, false),
		hasSynced:              core.NewSignal(cx, false),
		lastSyncedAt:           core.NewSignal(cx, time.Time{}),
		user:                   core.NewSignal(cx, ""),
		repo:                   core.NewSignal(cx, ""),
		repoPrivate:            core.NewSignal(cx, opts.initialPrivate),
		connectOpen:            core.NewSignal(cx, false),
		connecting:             core.NewSignal(cx, false),
		authDraft:              core.NewSignal(cx, ""),
		authRepoDraft:          core.NewSignal(cx, ""),
		syncing:                core.NewSignal(cx, false),
		statusMsg:              core.NewSignal(cx, ""),
		errorMsg:               core.NewSignal(cx, ""),
		encryptionOn:           core.NewSignal(cx, opts.initialEncOn),
		passphraseDraft:        core.NewSignal(cx, ""),
		passphraseSaved:        core.NewSignal(cx, ""),
		passphraseConfigured:   core.NewSignal(cx, false),
		decryptFailed:          core.NewSignal(cx, false),
		decryptConfirmOpen:     core.NewSignal(cx, false),
		resetRemoteConfirmOpen: core.NewSignal(cx, false),
		uploading:              core.NewSignal(cx, false),
		uploadClipID:           core.NewSignal(cx, ""),
		uploadStatus:           core.NewSignal(cx, ""),
		uploadError:            core.NewSignal(cx, ""),
		rootCtx:                rootCtx,
	}
}

func (c *syncController) now() time.Time {
	if c.root != nil {
		return c.root.WallTime()
	}
	return time.Now()
}

func (c *syncController) stopTimers() {
	if c.stopDebounce != nil {
		c.stopDebounce()
		c.stopDebounce = nil
	}
	if c.stopRateRetry != nil {
		c.stopRateRetry()
		c.stopRateRetry = nil
	}
}

func (c *syncController) scheduleAutoRetry(wait time.Duration) {
	c.root.Run(func() {
		c.stopDebounce = c.root.AfterFunc(wait, func() {
			c.stopDebounce = nil
			c.tryAutoSync()
		})
	})
}

func (c *syncController) persistPrefs(mutate func(*clip.Settings)) error {
	if c.savePrefs == nil {
		return nil
	}
	return c.savePrefs(mutate)
}

func (c *syncController) notifySynced() {
	if c.onSynced != nil {
		c.onSynced()
	}
}

// beginSyncOp guards against concurrent sync runs, stops pending timers,
// transitions into syncing state, and registers a cancellable context tied to
// the current session generation.
func (c *syncController) beginSyncOp(reportBusy bool) (context.Context, context.CancelFunc, uint64, bool) {
	if c.syncing.GetUntracked() {
		if reportBusy {
			c.errorMsg.Set(locales.SyncBusy(c.root))
		}
		return nil, nil, 0, false
	}
	c.stopTimers()
	c.syncing.Set(true)
	c.errorMsg.Set("")
	c.statusMsg.Set("")

	sessGen := c.sessionGen
	syncCtx, cancel := context.WithCancel(c.rootCtx)
	c.syncCancel = cancel
	return syncCtx, cancel, sessGen, true
}

func (c *syncController) clearSyncCancel(cancel context.CancelFunc, sessGen uint64) {
	cancel()
	c.root.Post(func() {
		if c.sessionGen == sessGen {
			c.syncCancel = nil
		}
	})
}

// start probes existing credentials off the UI thread; if a token exists, it
// marks connected immediately so offline/transient failures can still retry Sync.
func (c *syncController) start() {
	root := c.root
	bgCtx := c.rootCtx
	gen := c.sessionGen
	syncer := c.syncer
	secrets := c.secrets
	go func() {
		if bgCtx.Err() != nil {
			return
		}
		if secrets != nil {
			if pass, passErr := secrets.Get(bgCtx, syncer.PassphraseKey()); passErr == nil && pass != "" {
				if bgCtx.Err() == nil {
					root.Post(func() {
						if c.passphraseGen == 0 {
							c.passphraseConfigured.Set(true)
						}
					})
				}
			}
		}
		if syncer.RepoFullName() == "" {
			return
		}
		tok, err := secrets.Get(bgCtx, syncer.TokenKey())
		if err != nil || strings.TrimSpace(tok) == "" || bgCtx.Err() != nil {
			return
		}
		root.Post(func() {
			if c.sessionGen != gen || bgCtx.Err() != nil {
				return
			}
			c.connected.Set(true)
			c.repo.Set(syncer.RepoFullName())
		})
		login, err := syncer.AuthenticatedUser(bgCtx)
		if bgCtx.Err() != nil {
			return
		}
		if err != nil {
			root.Post(func() {
				if c.sessionGen != gen || bgCtx.Err() != nil {
					return
				}
				c.handleSyncError(err, false)
			})
			return
		}
		root.Post(func() {
			if c.sessionGen != gen || bgCtx.Err() != nil {
				return
			}
			c.connected.Set(true)
			c.user.Set(login)
			c.repo.Set(syncer.RepoFullName())
			c.runSync(false, true)
		})
	}()
}

func (c *syncController) syncNow() {
	if !c.connected.GetUntracked() {
		if c.onOpenSettings != nil {
			c.onOpenSettings()
		}
		return
	}
	if c.syncing.GetUntracked() {
		return
	}
	_, _, manualCooldown := c.schedule.resolved()
	now := c.now()
	if manualCooldown > 0 && !c.lastManualSyncAt.IsZero() && now.Sub(c.lastManualSyncAt) < manualCooldown {
		return
	}
	c.stopTimers()
	c.lastManualSyncAt = now
	c.lastAutoSyncAt = now
	c.runSync(true, false)
}

func (c *syncController) scheduleAutoSync() {
	if c.root == nil || !c.connected.GetUntracked() {
		return
	}
	c.stopTimers()
	debounce, _, _ := c.schedule.resolved()
	c.scheduleAutoRetry(debounce)
}

func (c *syncController) tryAutoSync() {
	if c.root == nil || !c.connected.GetUntracked() {
		return
	}
	_, minInterval, _ := c.schedule.resolved()
	now := c.now()
	if wait := nextAutoSyncDelay(now, c.lastAutoSyncAt, c.rateLimitUntil, minInterval); wait > 0 {
		c.scheduleAutoRetry(wait)
		return
	}
	if c.syncing.GetUntracked() {
		wait := minInterval
		if wait <= 0 {
			wait = 50 * time.Millisecond
		}
		c.scheduleAutoRetry(wait)
		return
	}
	c.lastAutoSyncAt = now
	c.runSync(true, true)
}

func (c *syncController) handleSyncError(err error, fromAutoSync bool) {
	if err == nil {
		return
	}
	if errors.Is(err, clip.ErrSyncUnauthorized) {
		wasConnected := c.connected.GetUntracked()
		c.connected.Set(false)
		c.hasSynced.Set(false)
		c.lastSyncedAt.Set(time.Time{})
		c.user.Set("")
		c.repo.Set("")
		c.repoPrivate.Set(true)
		_ = c.persistPrefs(func(p *clip.Settings) {
			p.SyncRepoFullName = ""
			p.SetSyncRepoPrivate(true)
		})
		if c.syncer != nil {
			c.syncer.SetRepoFullName("")
			c.syncer.ResetSession()
		}
		if c.secrets != nil && c.syncer != nil {
			tokenKey := c.syncer.TokenKey()
			secrets := c.secrets
			bgCtx := c.rootCtx
			go func() {
				_ = secrets.Delete(bgCtx, tokenKey)
			}()
		}
		if wasConnected && c.notify != nil {
			c.notify(syncAuthExpiredNotification(c.root))
		}
	}
	if errors.Is(err, clip.ErrSyncDecryptionFailed) {
		c.decryptFailed.Set(true)
	}
	if rlErr, ok := errors.AsType[*clip.RateLimitError](err); ok {
		backoff := rlErr.RetryAfter
		if backoff <= 0 {
			backoff = 60 * time.Second
		}
		c.rateLimitUntil = c.now().Add(backoff)
		if fromAutoSync && c.root != nil && c.connected.GetUntracked() {
			if c.stopRateRetry != nil {
				c.stopRateRetry()
				c.stopRateRetry = nil
			}
			gen := c.sessionGen
			c.root.Run(func() {
				c.stopRateRetry = c.root.AfterFunc(backoff, func() {
					c.stopRateRetry = nil
					if c.sessionGen == gen && c.connected.GetUntracked() {
						c.tryAutoSync()
					}
				})
			})
		}
	}
	c.errorMsg.Set(formatSyncError(c.root, err))
}

func (c *syncController) runSync(pushAfterMerge, fromAutoSync bool) {
	if c.svc == nil || c.root == nil {
		return
	}
	if c.syncing.GetUntracked() {
		return
	}
	c.syncing.Set(true)
	c.errorMsg.Set("")
	c.statusMsg.Set("")

	root := c.root
	gen := c.sessionGen
	syncCtx, cancel := context.WithCancel(c.rootCtx)
	c.syncCancel = cancel
	svc := c.svc

	go func() {
		defer c.clearSyncCancel(cancel, gen)

		err := svc.Sync(syncCtx, pushAfterMerge)
		if syncCtx.Err() != nil || errors.Is(err, context.Canceled) {
			root.Post(func() {
				if c.sessionGen == gen {
					c.syncing.Set(false)
				}
			})
			return
		}
		if err != nil {
			root.Post(func() {
				if c.sessionGen != gen {
					return
				}
				c.syncing.Set(false)
				c.handleSyncError(err, fromAutoSync)
				c.notifySynced()
			})
			return
		}

		root.Post(func() {
			if c.sessionGen != gen {
				return
			}
			c.syncing.Set(false)
			c.hasSynced.Set(true)
			c.lastSyncedAt.Set(c.now())
			c.errorMsg.Set("")
			c.decryptFailed.Set(false)
			c.reenteringPassphrase = false
			c.statusMsg.Set(locales.SyncLastSynced(root))
			c.notifySynced()
		})
	}()
}

func (c *syncController) openConnectFlow() {
	if c.root == nil {
		return
	}
	if c.connected.GetUntracked() {
		return
	}
	c.connectOpen.Set(true)
	c.authDraft.Set("")
	c.errorMsg.Set("")
	c.statusMsg.Set("")
}

func (c *syncController) cancelConnectFlow() {
	if c.root == nil {
		return
	}
	c.connectGen++
	if c.connectCancel != nil {
		c.connectCancel()
		c.connectCancel = nil
	}
	c.connecting.Set(false)
	c.connectOpen.Set(false)
	c.authDraft.Set("")
	if c.syncer != nil {
		c.syncer.SetRepoFullName("")
		c.syncer.ResetSession()
	}
}

func (c *syncController) openURL(u string) {
	if c.root != nil && u != "" {
		c.root.OpenURL(u, nil)
	}
}

func (c *syncController) openNewRepoPage() {
	c.openURL("https://github.com/new?name=" + url.QueryEscape(clip.DefaultSyncRepoName) + "&visibility=private")
}

func (c *syncController) openAuthorizationPage() {
	q := url.Values{}
	q.Set("name", "GoPaste Sync")
	q.Set("description", "GoPaste clipboard sync (single repository)")
	q.Set("expires_in", "none")
	q.Set("contents", "write")
	if owner, _, ok := parseSyncRepoInput(c.authRepoDraft.GetUntracked()); ok {
		q.Set("target_name", owner)
	}
	c.openURL("https://github.com/settings/personal-access-tokens/new?" + q.Encode())
}

func parseSyncRepoInput(raw string) (owner, name string, ok bool) {
	full := strings.TrimSpace(raw)
	owner, name, found := strings.Cut(full, "/")
	owner = strings.TrimSpace(owner)
	name = strings.TrimSpace(name)
	if !found || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", "", false
	}
	return owner, name, true
}

func (c *syncController) repoDraftValid() bool {
	_, _, ok := parseSyncRepoInput(c.authRepoDraft.Get())
	return ok
}

func (c *syncController) openRepoPage(fullName string) {
	if strings.TrimSpace(fullName) == "" {
		return
	}
	c.openURL("https://github.com/" + fullName)
}

func (c *syncController) connect() {
	if c.syncer == nil || c.root == nil || c.connecting.GetUntracked() {
		return
	}
	tok := strings.TrimSpace(c.authDraft.GetUntracked())
	if tok == "" {
		return
	}
	repoInput := strings.TrimSpace(c.authRepoDraft.GetUntracked())
	if _, _, ok := parseSyncRepoInput(repoInput); !ok {
		return
	}
	root := c.root
	if c.connectCancel != nil {
		c.connectCancel()
		c.connectCancel = nil
	}
	c.errorMsg.Set("")
	c.statusMsg.Set("")

	connectCtx, cancel := context.WithCancel(c.rootCtx)
	c.connectGen++
	gen := c.connectGen
	c.connectCancel = cancel
	c.connecting.Set(true)
	syncer := c.syncer
	secrets := c.secrets
	go func() {
		defer func() {
			cancel()
			root.Post(func() {
				if c.connectGen == gen {
					c.connectCancel = nil
				}
			})
		}()

		ctx, cancelTimeout := context.WithTimeout(connectCtx, syncConnectTimeout)
		defer cancelTimeout()

		stored := false
		cleanupToken := func() {
			if stored && secrets != nil {
				if cur, err := secrets.Get(context.Background(), syncer.TokenKey()); err == nil && cur == tok {
					_ = secrets.Delete(context.Background(), syncer.TokenKey())
				}
			}
		}
		fail := func(err error) {
			cleanupToken()
			if connectCtx.Err() != nil {
				return
			}
			root.Post(func() {
				if c.connectGen != gen || c.rootCtx.Err() != nil {
					return
				}
				c.connecting.Set(false)
				c.connectOpen.Set(true)
				c.authDraft.Set("")
				syncer.SetRepoFullName("")
				syncer.ResetSession()
				if c.notify != nil {
					c.notify(syncConnectFailureNotification(root, err))
				}
			})
		}

		repoInfo, err := syncer.ValidateAuthorization(ctx, tok, repoInput)
		if err != nil {
			fail(err)
			return
		}
		if secrets == nil {
			fail(clip.ErrNotConfigured)
			return
		}
		if err := secrets.Set(ctx, syncer.TokenKey(), tok); err != nil {
			fail(err)
			return
		}
		stored = true
		syncer.SetRepoFullName(repoInfo.FullName)
		login, err := syncer.AuthenticatedUser(ctx)
		if err != nil {
			fail(err)
			return
		}
		if connectCtx.Err() != nil {
			cleanupToken()
			return
		}

		root.Post(func() {
			if c.connectGen != gen || c.rootCtx.Err() != nil {
				cleanupToken()
				return
			}
			if err := c.persistPrefs(func(p *clip.Settings) {
				p.SyncRepoFullName = repoInfo.FullName
				p.SetSyncRepoPrivate(repoInfo.Private)
			}); err != nil {
				cleanupToken()
				c.connecting.Set(false)
				c.connectOpen.Set(true)
				c.authDraft.Set("")
				syncer.SetRepoFullName("")
				syncer.ResetSession()
				if c.notify != nil {
					c.notify(syncConnectFailureNotification(root, err))
				}
				return
			}
			c.sessionGen++
			c.connecting.Set(false)
			c.connectOpen.Set(false)
			c.authDraft.Set("")
			c.connected.Set(true)
			c.hasSynced.Set(true)
			c.lastSyncedAt.Set(c.now())
			c.user.Set(login)
			c.repo.Set(repoInfo.FullName)
			c.repoPrivate.Set(repoInfo.Private)
			c.connectOpen.Set(false)
			c.errorMsg.Set("")
			c.statusMsg.Set("")
			if c.notify != nil {
				c.notify(syncConnectedNotification(root, repoInfo.FullName))
			}
			c.runSync(false, true)
		})
	}()
}

func (c *syncController) disconnect() {
	if c.root == nil {
		return
	}
	c.connectGen++
	c.passphraseGen++
	c.sessionGen++
	if c.connectCancel != nil {
		c.connectCancel()
		c.connectCancel = nil
	}
	if c.syncCancel != nil {
		c.syncCancel()
		c.syncCancel = nil
	}
	c.stopTimers()
	if c.syncer != nil {
		c.syncer.ResetSession()
		c.syncer.SetRepoFullName("")
	}
	if c.secrets != nil && c.syncer != nil {
		tokenKey := c.syncer.TokenKey()
		secrets := c.secrets
		bgCtx := c.rootCtx
		go func() {
			_ = secrets.Delete(bgCtx, tokenKey)
		}()
	}
	_ = c.persistPrefs(func(p *clip.Settings) {
		p.SyncRepoFullName = ""
		p.SetSyncRepoPrivate(true)
	})
	c.connected.Set(false)
	c.hasSynced.Set(false)
	c.lastSyncedAt.Set(time.Time{})
	c.reenteringPassphrase = false
	c.user.Set("")
	c.repo.Set("")
	c.repoPrivate.Set(true)
	c.connectOpen.Set(false)
	c.connecting.Set(false)
	c.authDraft.Set("")
	c.syncing.Set(false)
	c.statusMsg.Set("")
	c.errorMsg.Set("")
	c.passphraseSaved.Set("")
	c.passphraseDraft.Set("")
	c.passphraseConfigured.Set(false)
	c.decryptFailed.Set(false)
	c.decryptConfirmOpen.Set(false)
	c.resetRemoteConfirmOpen.Set(false)
	c.lastAutoSyncAt = time.Time{}
	c.lastManualSyncAt = time.Time{}
	c.rateLimitUntil = time.Time{}
}

func (c *syncController) setEncryptionEnabled(on bool) {
	if c.syncer == nil {
		return
	}
	if on {
		// Plaintext -> Encrypted: reveal passphrase input; persistence and forced
		// snapshot.enc rewrite happen when a non-empty passphrase is saved.
		c.encryptionOn.Set(true)
		c.errorMsg.Set("")
		c.passphraseSaved.Set("")
		return
	}
	// Encrypted -> Plaintext: require secondary confirmation when connected or
	// when a passphrase is stored in the keychain.
	if c.connected.GetUntracked() || c.passphraseConfigured.GetUntracked() {
		c.decryptConfirmOpen.Set(true)
		return
	}
	if err := c.persistPrefs(func(p *clip.Settings) { p.SetEncryptionEnabled(false) }); err != nil {
		c.errorMsg.Set(err.Error())
		return
	}
	c.syncer.SetEncryptionEnabled(false)
	c.encryptionOn.Set(false)
	c.reenteringPassphrase = false
	c.errorMsg.Set("")
}

type forcedTransitionOpts struct {
	targetEnc    bool
	passphrase   string
	checkPassGen bool
	successMsg   func(*core.Scope) string
	clearDraft   bool
	savedMsg     func(*core.Scope) string
}

// runForcedEncryptionTransition executes a single cancellable ForcePushSnapshot
// using the candidate encryption mode/passphrase in context memory, mutating
// Secrets, SyncClient mode, and persisted settings ONLY after the remote rewrite
// succeeds.
func (c *syncController) runForcedEncryptionTransition(opts forcedTransitionOpts) {
	if c.syncer == nil || c.svc == nil || c.root == nil {
		return
	}
	passGen := c.passphraseGen
	syncCtx, cancel, sessGen, ok := c.beginSyncOp(true)
	if !ok {
		return
	}
	root := c.root
	svc := c.svc
	syncer := c.syncer
	secrets := c.secrets
	stillCurrent := func() bool {
		return c.rootCtx.Err() == nil && c.sessionGen == sessGen && (!opts.checkPassGen || c.passphraseGen == passGen)
	}
	failOp := func(err error) {
		if syncCtx.Err() != nil || errors.Is(err, context.Canceled) {
			root.Post(func() {
				if c.sessionGen == sessGen {
					c.syncing.Set(false)
				}
			})
			return
		}
		root.Post(func() {
			if c.sessionGen == sessGen && (!opts.checkPassGen || c.passphraseGen == passGen) {
				c.syncing.Set(false)
				c.handleSyncError(err, false)
				if opts.savedMsg != nil {
					c.passphraseSaved.Set("")
				}
			}
		})
	}

	go func() {
		defer c.clearSyncCancel(cancel, sessGen)

		if err := svc.ForcePushSnapshot(clip.WithSyncEncryption(syncCtx, opts.targetEnc, opts.passphrase)); err != nil {
			failOp(err)
			return
		}
		if !stillCurrent() || syncCtx.Err() != nil {
			root.Post(func() {
				if c.sessionGen == sessGen {
					c.syncing.Set(false)
				}
			})
			return
		}
		if secrets != nil {
			var secErr error
			if opts.targetEnc {
				secErr = secrets.Set(syncCtx, syncer.PassphraseKey(), opts.passphrase)
			} else {
				secErr = secrets.Delete(syncCtx, syncer.PassphraseKey())
			}
			if secErr != nil {
				failOp(secErr)
				return
			}
		}

		root.Post(func() {
			if !stillCurrent() {
				if c.sessionGen == sessGen {
					c.syncing.Set(false)
				}
				return
			}
			if err := c.persistPrefs(func(p *clip.Settings) { p.SetEncryptionEnabled(opts.targetEnc) }); err != nil {
				c.syncing.Set(false)
				c.errorMsg.Set(err.Error())
				if opts.savedMsg != nil {
					c.passphraseSaved.Set("")
				}
				return
			}
			syncer.SetEncryptionEnabled(opts.targetEnc)
			c.syncing.Set(false)
			c.hasSynced.Set(true)
			c.lastSyncedAt.Set(c.now())
			c.encryptionOn.Set(opts.targetEnc)
			c.passphraseConfigured.Set(opts.targetEnc)
			if opts.clearDraft {
				c.passphraseDraft.Set("")
				c.passphraseSaved.Set("")
			} else if opts.savedMsg != nil {
				c.passphraseSaved.Set(opts.savedMsg(root))
			}
			c.decryptFailed.Set(false)
			c.reenteringPassphrase = false
			c.errorMsg.Set("")
			if opts.successMsg != nil {
				c.statusMsg.Set(opts.successMsg(root))
			}
			c.lastAutoSyncAt = c.now()
			c.notifySynced()
		})
	}()
}

func (c *syncController) confirmDisableEncryption() {
	if c.syncer == nil || c.root == nil {
		return
	}
	c.decryptConfirmOpen.Set(false)
	if !c.connected.GetUntracked() {
		if err := c.persistPrefs(func(p *clip.Settings) { p.SetEncryptionEnabled(false) }); err != nil {
			c.errorMsg.Set(err.Error())
			return
		}
		c.syncer.SetEncryptionEnabled(false)
		c.encryptionOn.Set(false)
		c.passphraseDraft.Set("")
		c.passphraseConfigured.Set(false)
		c.passphraseSaved.Set("")
		c.decryptFailed.Set(false)
		c.reenteringPassphrase = false
		c.errorMsg.Set("")
		if c.secrets != nil {
			passKey := c.syncer.PassphraseKey()
			secrets := c.secrets
			bgCtx := c.rootCtx
			go func() { _ = secrets.Delete(bgCtx, passKey) }()
		}
		return
	}
	c.runForcedEncryptionTransition(forcedTransitionOpts{
		targetEnc:  false,
		successMsg: locales.SyncEncryptionDisabledRewritten,
		clearDraft: true,
	})
}

func (c *syncController) savePassphrase() {
	if c.secrets == nil || c.root == nil {
		return
	}
	root := c.root
	pass := c.passphraseDraft.GetUntracked()
	if pass == "" {
		c.errorMsg.Set(locales.SyncPassphraseRequired(root))
		c.passphraseSaved.Set("")
		return
	}

	connected := c.connected.GetUntracked()
	reentering := c.reenteringPassphrase || c.decryptFailed.GetUntracked()

	// When recovering from ErrSyncDecryptionFailed ("Re-enter Passphrase"), pull
	// and decrypt using the candidate passphrase — NEVER force-overwrite remote!
	if connected && reentering && c.syncer != nil && c.svc != nil {
		c.passphraseGen++
		c.retryDecryptWithPassphrase(pass, c.passphraseGen)
		return
	}
	// Plaintext -> Encrypted while connected: force-rewrite remote snapshot.enc
	// using the candidate passphrase in memory, persisting keychain only on success.
	if connected && c.syncer != nil && c.svc != nil {
		c.passphraseGen++
		c.runForcedEncryptionTransition(forcedTransitionOpts{
			targetEnc:    true,
			passphrase:   pass,
			checkPassGen: true,
			successMsg:   locales.SyncEncryptionEnabledRewritten,
			savedMsg:     locales.SyncPassphraseSaved,
		})
		return
	}

	secrets := c.secrets
	syncer := c.syncer
	bgCtx := c.rootCtx
	c.passphraseGen++
	passGen := c.passphraseGen

	go func() {
		if bgCtx.Err() != nil {
			return
		}
		if syncer != nil {
			if err := secrets.Set(bgCtx, syncer.PassphraseKey(), pass); err != nil {
				if bgCtx.Err() != nil {
					return
				}
				root.Post(func() {
					if c.passphraseGen != passGen || bgCtx.Err() != nil {
						return
					}
					c.errorMsg.Set(formatSyncError(root, err))
					c.passphraseSaved.Set("")
				})
				return
			}
		}
		if bgCtx.Err() != nil {
			return
		}
		root.Post(func() {
			if c.passphraseGen != passGen || bgCtx.Err() != nil {
				return
			}
			if err := c.persistPrefs(func(p *clip.Settings) { p.SetEncryptionEnabled(true) }); err != nil {
				c.errorMsg.Set(err.Error())
				return
			}
			if syncer != nil {
				syncer.SetEncryptionEnabled(true)
			}
			c.encryptionOn.Set(true)
			c.errorMsg.Set("")
			c.decryptFailed.Set(false)
			c.reenteringPassphrase = false
			c.passphraseConfigured.Set(true)
			c.passphraseSaved.Set(locales.SyncPassphraseSaved(root))
		})
	}()
}

// retryDecryptWithPassphrase pulls and decrypts the remote Sync Snapshot using
// pass in memory. On failure, keychain and settings remain untouched.
func (c *syncController) retryDecryptWithPassphrase(pass string, passGen uint64) {
	syncCtx, cancel, sessGen, ok := c.beginSyncOp(true)
	if !ok {
		return
	}
	root := c.root
	svc := c.svc
	syncer := c.syncer
	secrets := c.secrets
	stillCurrent := func() bool {
		return c.rootCtx.Err() == nil && c.sessionGen == sessGen && c.passphraseGen == passGen
	}
	failOp := func(err error) {
		if syncCtx.Err() != nil || errors.Is(err, context.Canceled) {
			root.Post(func() {
				if c.sessionGen == sessGen {
					c.syncing.Set(false)
				}
			})
			return
		}
		root.Post(func() {
			if c.sessionGen == sessGen && c.passphraseGen == passGen {
				c.syncing.Set(false)
				c.reenteringPassphrase = true
				c.passphraseSaved.Set("")
				c.handleSyncError(err, false)
			}
		})
	}

	go func() {
		defer c.clearSyncCancel(cancel, sessGen)

		if err := svc.Sync(clip.WithSyncEncryption(syncCtx, true, pass), false); err != nil {
			failOp(err)
			return
		}
		if !stillCurrent() || syncCtx.Err() != nil {
			root.Post(func() {
				if c.sessionGen == sessGen {
					c.syncing.Set(false)
				}
			})
			return
		}
		if secrets != nil {
			if err := secrets.Set(syncCtx, syncer.PassphraseKey(), pass); err != nil {
				failOp(err)
				return
			}
		}

		root.Post(func() {
			if !stillCurrent() {
				if c.sessionGen == sessGen {
					c.syncing.Set(false)
				}
				return
			}
			if err := c.persistPrefs(func(p *clip.Settings) { p.SetEncryptionEnabled(true) }); err != nil {
				c.syncing.Set(false)
				c.errorMsg.Set(err.Error())
				c.passphraseSaved.Set("")
				return
			}
			if syncer != nil {
				syncer.SetEncryptionEnabled(true)
			}
			c.syncing.Set(false)
			c.hasSynced.Set(true)
			c.lastSyncedAt.Set(c.now())
			c.encryptionOn.Set(true)
			c.passphraseConfigured.Set(true)
			c.decryptFailed.Set(false)
			c.reenteringPassphrase = false
			c.errorMsg.Set("")
			c.passphraseSaved.Set(locales.SyncPassphraseSaved(root))
			c.statusMsg.Set(locales.SyncLastSynced(root))
			c.notifySynced()
		})
	}()
}

func (c *syncController) retryPassphrase() {
	c.reenteringPassphrase = true
	c.decryptFailed.Set(false)
	c.errorMsg.Set("")
	c.encryptionOn.Set(true)
	if c.root != nil {
		c.root.Run(func() {
			c.root.AfterFunc(0, func() { c.passphraseRef.Focus() })
		})
	}
}

func (c *syncController) confirmResetRemoteWithLocal() {
	if c.syncer == nil || c.svc == nil || c.root == nil {
		return
	}
	c.resetRemoteConfirmOpen.Set(false)
	pass := c.passphraseDraft.GetUntracked()
	useEnc := pass != ""
	c.runForcedEncryptionTransition(forcedTransitionOpts{
		targetEnc:  useEnc,
		passphrase: pass,
		successMsg: locales.SyncRemoteResetDone,
		clearDraft: !useEnc,
	})
}

func (c *syncController) uploadClipSource(it clip.Clip) {
	if c.root == nil {
		return
	}
	c.uploadClipID.Set(it.ID)
	c.uploadStatus.Set("")
	c.uploadError.Set("")

	maxBytes := clip.DefaultMaxManualUploadBytes
	if c.syncer != nil {
		if m := c.syncer.MaxManualUploadBytes(); m > 0 {
			maxBytes = m
		}
	}
	// Fail fast before checking network/auth when metadata already exceeds the upload cap.
	if it.FileSize > maxBytes {
		c.uploadError.Set(locales.UploadTooLarge(c.root))
		return
	}
	if c.syncer == nil || !c.connected.GetUntracked() {
		c.uploadError.Set(locales.UploadNotConnected(c.root))
		return
	}

	c.uploading.Set(true)
	root := c.root
	bgCtx := c.rootCtx
	syncer := c.syncer
	go func() {
		err := syncer.UploadMedia(bgCtx, it, maxBytes)
		root.Post(func() {
			c.uploading.Set(false)
			if err != nil {
				switch {
				case errors.Is(err, clip.ErrFileTooLarge):
					c.uploadError.Set(locales.UploadTooLarge(root))
				case errors.Is(err, clip.ErrSyncNotAuthenticated):
					c.uploadError.Set(locales.UploadNotConnected(root))
				default:
					c.uploadError.Set(locales.UploadFailed(root, formatSyncError(root, err)))
				}
				return
			}
			c.uploadStatus.Set(locales.UploadSucceeded(root))
		})
	}()
}
