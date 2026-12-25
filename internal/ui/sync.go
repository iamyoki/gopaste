package ui

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/sync/github"
	"gopaste/locales"
)

const (
	defaultSyncDebounce       = 10 * time.Second
	defaultSyncMinInterval    = 60 * time.Second
	defaultSyncManualCooldown = 3 * time.Second
)

// ScopeSecrets adapts NSGo's OS keychain Secrets API to clip.Secrets.
// core.Secrets Get/Set/Delete are safe to invoke from any goroutine.
type ScopeSecrets struct {
	secrets core.Secrets
}

// NewScopeSecrets constructs a ScopeSecrets backed by cx.Secrets().
func NewScopeSecrets(cx *core.Scope) *ScopeSecrets {
	return &ScopeSecrets{secrets: cx.Secrets()}
}

func (s *ScopeSecrets) Get(ctx context.Context, key string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	val, ok, err := s.secrets.Get(key)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", nil
	}
	return val, nil
}

func (s *ScopeSecrets) Set(ctx context.Context, key, value string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.secrets.Set(key, value)
}

func (s *ScopeSecrets) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.secrets.Delete(key)
}

// WithSyncer attaches the GitHub Syncer used for Device Flow auth, snapshot
// sync, and manual Video/Audio/File uploads.
func WithSyncer(syncer *github.Syncer) AppOption {
	return func(a *App) {
		a.syncer = syncer
	}
}

// WithSecrets attaches the Secrets store used to persist GitHub tokens and
// optional encryption passphrases (NEVER stored in cx.Storage or bbolt).
func WithSecrets(secrets clip.Secrets) AppOption {
	return func(a *App) {
		a.secrets = secrets
	}
}

// WithSyncDebounce overrides the background push debounce delay (useful in tests).
func WithSyncDebounce(d time.Duration) AppOption {
	return func(a *App) {
		a.syncDebounce = d
	}
}

// WithSyncSchedule overrides automatic debounce, minimum automatic push interval,
// and manual sync cooldown (useful for deterministic rate-limiting tests).
func WithSyncSchedule(debounce, minInterval, manualCooldown time.Duration) AppOption {
	return func(a *App) {
		a.syncDebounce = debounce
		a.syncMinInterval = minInterval
		a.syncManualCooldown = manualCooldown
		a.syncScheduleSet = true
	}
}

type syncState struct {
	connected              *core.Signal[bool]
	user                   *core.Signal[string]
	repo                   *core.Signal[string]
	repoNameDraft          *core.Signal[string]
	waitingCode            *core.Signal[string]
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

	passphraseRef    core.Ref
	rootCtx          context.Context
	syncCancel       context.CancelFunc
	pollCancel       context.CancelFunc
	pollGen          uint64
	passphraseGen    uint64
	sessionGen       uint64
	stopDebounce     func() bool
	lastAutoSyncAt   time.Time
	lastManualSyncAt time.Time
	rateLimitUntil   time.Time
}

func (a *App) syncSchedule() (debounce, minInterval, manualCooldown time.Duration) {
	if a.syncScheduleSet {
		debounce = a.syncDebounce
		minInterval = a.syncMinInterval
		manualCooldown = a.syncManualCooldown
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
	debounce = a.syncDebounce
	if debounce <= 0 {
		debounce = defaultSyncDebounce
	}
	return debounce, defaultSyncMinInterval, defaultSyncManualCooldown
}

func (a *App) syncNowTime() time.Time {
	if a.root != nil {
		return a.root.WallTime()
	}
	return time.Now()
}

func (a *App) initSync(cx *core.Scope) {
	if a.syncer == nil {
		return
	}
	if a.secrets == nil {
		a.secrets = NewScopeSecrets(cx)
	}
	// Default encryption mode is OFF (opt-in per ADR-0002); read persisted prefs from bbolt.
	encOn := false
	repoName := clip.DefaultSyncRepoName
	if a.settings != nil {
		prefs := a.settings.prefs.GetUntracked()
		encOn = prefs.IsEncryptionEnabled()
		repoName = prefs.EffectiveSyncRepoName()
	}
	a.syncer.SetEncryptionEnabled(encOn)
	a.syncer.SetRepoName(repoName)

	var rootCtx context.Context
	cx.Run(func() {
		rootCtx = cx.Context()
	})

	st := &syncState{
		connected:              core.NewSignal(cx, false),
		user:                   core.NewSignal(cx, ""),
		repo:                   core.NewSignal(cx, ""),
		repoNameDraft:          core.NewSignal(cx, repoName),
		waitingCode:            core.NewSignal(cx, ""),
		syncing:                core.NewSignal(cx, false),
		statusMsg:              core.NewSignal(cx, ""),
		errorMsg:               core.NewSignal(cx, ""),
		encryptionOn:           core.NewSignal(cx, encOn),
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
	a.sync = st
	// Plug into SettingsSection extension seam with zero edits to settings.go.
	a.settingsSections = append(a.settingsSections, a.syncSettingsSection)

	// Probe existing credentials off the UI thread; if a token exists, mark
	// connected immediately so offline/transient failures can still retry Sync.
	root := cx
	bgCtx := st.rootCtx
	gen := st.sessionGen
	syncer := a.syncer
	secrets := a.secrets
	go func() {
		if bgCtx.Err() != nil {
			return
		}
		if pass, passErr := secrets.Get(bgCtx, github.SecretPassphraseKey); passErr == nil && pass != "" {
			if bgCtx.Err() == nil {
				root.Post(func() {
					if st.passphraseGen == 0 {
						st.passphraseConfigured.Set(true)
					}
				})
			}
		}
		tok, err := secrets.Get(bgCtx, github.SecretTokenKey)
		if err != nil || strings.TrimSpace(tok) == "" || bgCtx.Err() != nil {
			return
		}
		root.Post(func() {
			if st.sessionGen != gen || bgCtx.Err() != nil {
				return
			}
			st.connected.Set(true)
		})
		login, err := syncer.AuthenticatedUser(bgCtx)
		if bgCtx.Err() != nil {
			return
		}
		if err != nil {
			root.Post(func() {
				if st.sessionGen != gen || bgCtx.Err() != nil {
					return
				}
				a.handleSyncError(root, err)
			})
			return
		}
		fullRepo := login + "/" + syncer.Config().RepoName
		root.Post(func() {
			if st.sessionGen != gen || bgCtx.Err() != nil {
				return
			}
			st.connected.Set(true)
			st.user.Set(login)
			st.repo.Set(fullRepo)
			a.runSync(false, false)
		})
	}()
}

// SyncNow triggers a manual pull, hash-merge, and compacted snapshot push when
// connected. Manual sync bypasses the 60s automatic minimum interval and enforces
// only a short cooldown (3s default) against rapid double-clicks. When
// disconnected, it opens the Settings window to guide setup.
func (a *App) SyncNow() {
	if a.sync == nil || a.syncer == nil || !a.sync.connected.GetUntracked() {
		a.OpenSettings()
		return
	}
	st := a.sync
	if st.syncing.GetUntracked() {
		return
	}
	_, _, manualCooldown := a.syncSchedule()
	now := a.syncNowTime()
	if manualCooldown > 0 && !st.lastManualSyncAt.IsZero() && now.Sub(st.lastManualSyncAt) < manualCooldown {
		return
	}
	if st.stopDebounce != nil {
		st.stopDebounce()
		st.stopDebounce = nil
	}
	st.lastManualSyncAt = now
	st.lastAutoSyncAt = now
	a.runSync(true, true)
}

func (a *App) scheduleSync() {
	if a.sync == nil || a.syncer == nil || a.root == nil {
		return
	}
	if !a.sync.connected.GetUntracked() {
		return
	}
	if a.sync.stopDebounce != nil {
		a.sync.stopDebounce()
		a.sync.stopDebounce = nil
	}
	debounce, _, _ := a.syncSchedule()
	root := a.root
	st := a.sync
	root.Run(func() {
		st.stopDebounce = root.AfterFunc(debounce, func() {
			st.stopDebounce = nil
			a.tryAutoSync()
		})
	})
}

func (a *App) tryAutoSync() {
	if a.sync == nil || a.syncer == nil || a.root == nil {
		return
	}
	st := a.sync
	if !st.connected.GetUntracked() {
		return
	}
	_, minInterval, _ := a.syncSchedule()
	now := a.syncNowTime()

	var earliest time.Time
	if minInterval > 0 && !st.lastAutoSyncAt.IsZero() {
		earliest = st.lastAutoSyncAt.Add(minInterval)
	}
	if !st.rateLimitUntil.IsZero() && st.rateLimitUntil.After(earliest) {
		earliest = st.rateLimitUntil
	}
	if !earliest.IsZero() && now.Before(earliest) {
		wait := earliest.Sub(now)
		root := a.root
		root.Run(func() {
			st.stopDebounce = root.AfterFunc(wait, func() {
				st.stopDebounce = nil
				a.tryAutoSync()
			})
		})
		return
	}
	if st.syncing.GetUntracked() {
		// Retry shortly once the current sync finishes.
		wait := minInterval
		if wait <= 0 {
			wait = 50 * time.Millisecond
		}
		root := a.root
		root.Run(func() {
			st.stopDebounce = root.AfterFunc(wait, func() {
				st.stopDebounce = nil
				a.tryAutoSync()
			})
		})
		return
	}
	st.lastAutoSyncAt = now
	a.runSync(true, false)
}

func (a *App) handleSyncError(root *core.Scope, err error) {
	if a.sync == nil || err == nil {
		return
	}
	st := a.sync
	if errors.Is(err, github.ErrUnauthorized) {
		st.connected.Set(false)
		st.user.Set("")
		st.repo.Set("")
	}
	if errors.Is(err, github.ErrDecryptionFailed) {
		st.decryptFailed.Set(true)
	}
	var rlErr *github.RateLimitError
	if errors.As(err, &rlErr) {
		backoff := rlErr.RetryAfter
		if backoff <= 0 {
			backoff = 60 * time.Second
		}
		st.rateLimitUntil = a.syncNowTime().Add(backoff)
	}
	st.errorMsg.Set(a.formatSyncError(root, err))
}

func (a *App) runSync(pushAfterMerge, _ bool) {
	if a.sync == nil || a.syncer == nil || a.svc == nil || a.root == nil {
		return
	}
	st := a.sync
	if st.syncing.GetUntracked() {
		return
	}
	st.syncing.Set(true)
	st.errorMsg.Set("")
	st.statusMsg.Set("")

	root := a.root
	gen := st.sessionGen
	syncCtx, cancel := context.WithCancel(st.rootCtx)
	st.syncCancel = cancel
	svc := a.svc

	go func() {
		defer func() {
			cancel()
			root.Post(func() {
				if st.sessionGen == gen {
					st.syncCancel = nil
				}
			})
		}()

		err := svc.Sync(syncCtx, pushAfterMerge)
		if syncCtx.Err() != nil || errors.Is(err, context.Canceled) {
			root.Post(func() {
				if st.sessionGen == gen {
					st.syncing.Set(false)
				}
			})
			return
		}
		if err != nil {
			root.Post(func() {
				if st.sessionGen != gen {
					return
				}
				st.syncing.Set(false)
				a.handleSyncError(root, err)
				a.refresh(false)
			})
			return
		}

		root.Post(func() {
			if st.sessionGen != gen {
				return
			}
			st.syncing.Set(false)
			st.errorMsg.Set("")
			st.decryptFailed.Set(false)
			st.statusMsg.Set(locales.SyncLastSynced(root))
			a.refresh(false)
		})
	}()
}

func (a *App) connectGitHub() {
	if a.sync == nil || a.syncer == nil || a.root == nil {
		return
	}
	st := a.sync
	root := a.root

	repoName, err := clip.ValidateSyncRepoName(st.repoNameDraft.GetUntracked())
	if err != nil {
		st.errorMsg.Set(locales.SyncRepoNameInvalid(root))
		return
	}
	if a.settings != nil {
		cur := a.settings.prefs.GetUntracked()
		cur.SyncRepoName = repoName
		if err := a.persistSettings(cur); err != nil {
			st.errorMsg.Set(err.Error())
			return
		}
		a.settings.prefs.Set(cur)
	}
	st.repoNameDraft.Set(repoName)
	a.syncer.SetRepoName(repoName)

	if st.pollCancel != nil {
		st.pollCancel()
		st.pollCancel = nil
	}
	st.errorMsg.Set("")
	st.statusMsg.Set("")
	st.waitingCode.Set("")

	pollCtx, cancel := context.WithCancel(st.rootCtx)
	st.pollGen++
	gen := st.pollGen
	st.pollCancel = cancel
	syncer := a.syncer
	secrets := a.secrets
	cb := a.clipboard

	go func() {
		defer func() {
			cancel()
			root.Post(func() {
				if st.pollGen == gen {
					st.pollCancel = nil
				}
			})
		}()

		code, err := syncer.StartDeviceFlow(pollCtx)
		if err != nil {
			if errors.Is(err, context.Canceled) || pollCtx.Err() != nil {
				return
			}
			root.Post(func() {
				if st.pollGen != gen || st.rootCtx.Err() != nil {
					return
				}
				st.waitingCode.Set("")
				st.errorMsg.Set(a.formatSyncError(root, err))
			})
			return
		}

		if pollCtx.Err() != nil {
			return
		}
		root.Post(func() {
			if st.pollGen != gen || st.rootCtx.Err() != nil {
				return
			}
			st.waitingCode.Set(code.UserCode)
			st.statusMsg.Set(locales.SyncStatusWaiting(root, code.UserCode))
			if cb != nil {
				_ = cb.WriteText(context.Background(), code.UserCode)
			} else {
				root.SetClipboard(code.UserCode)
			}
			if code.VerificationURI != "" {
				root.OpenURL(code.VerificationURI, nil)
			}
		})

		tok, err := syncer.PollDeviceToken(pollCtx, code, nil)
		if err != nil {
			if errors.Is(err, context.Canceled) || pollCtx.Err() != nil {
				return
			}
			root.Post(func() {
				if st.pollGen != gen || st.rootCtx.Err() != nil {
					return
				}
				st.waitingCode.Set("")
				st.errorMsg.Set(a.formatSyncError(root, err))
			})
			return
		}

		if pollCtx.Err() != nil {
			return
		}
		if err := secrets.Set(pollCtx, github.SecretTokenKey, tok); err != nil {
			if errors.Is(err, context.Canceled) || pollCtx.Err() != nil {
				return
			}
			root.Post(func() {
				if st.pollGen != gen || st.rootCtx.Err() != nil {
					return
				}
				st.waitingCode.Set("")
				st.errorMsg.Set(a.formatSyncError(root, err))
			})
			return
		}
		if pollCtx.Err() != nil {
			return
		}
		syncer.ResetSession()
		login, err := syncer.AuthenticatedUser(pollCtx)
		if err != nil {
			if errors.Is(err, context.Canceled) || pollCtx.Err() != nil {
				return
			}
			root.Post(func() {
				if st.pollGen != gen || st.rootCtx.Err() != nil {
					return
				}
				st.waitingCode.Set("")
				a.handleSyncError(root, err)
			})
			return
		}
		if pollCtx.Err() != nil {
			return
		}
		repoInfo, err := syncer.EnsurePrivateRepo(pollCtx, login)
		if err != nil {
			if errors.Is(err, context.Canceled) || pollCtx.Err() != nil {
				return
			}
			root.Post(func() {
				if st.pollGen != gen || st.rootCtx.Err() != nil {
					return
				}
				st.waitingCode.Set("")
				a.handleSyncError(root, err)
			})
			return
		}

		if pollCtx.Err() != nil {
			return
		}
		root.Post(func() {
			if st.pollGen != gen || st.rootCtx.Err() != nil {
				return
			}
			st.sessionGen++
			st.waitingCode.Set("")
			st.connected.Set(true)
			st.user.Set(login)
			st.repo.Set(repoInfo.FullName)
			st.errorMsg.Set("")
			st.statusMsg.Set("")
			a.runSync(false, false)
		})
	}()
}

func (a *App) disconnectGitHub() {
	if a.sync == nil || a.root == nil {
		return
	}
	st := a.sync
	st.pollGen++
	st.passphraseGen++
	st.sessionGen++
	if st.pollCancel != nil {
		st.pollCancel()
		st.pollCancel = nil
	}
	if st.syncCancel != nil {
		st.syncCancel()
		st.syncCancel = nil
	}
	if st.stopDebounce != nil {
		st.stopDebounce()
		st.stopDebounce = nil
	}
	if a.syncer != nil {
		a.syncer.ResetSession()
	}
	secrets := a.secrets
	bgCtx := st.rootCtx
	if secrets != nil {
		go func() {
			_ = secrets.Delete(bgCtx, github.SecretTokenKey)
		}()
	}
	st.connected.Set(false)
	st.user.Set("")
	st.repo.Set("")
	st.waitingCode.Set("")
	st.syncing.Set(false)
	st.statusMsg.Set("")
	st.errorMsg.Set("")
	st.passphraseSaved.Set("")
	st.passphraseDraft.Set("")
	st.passphraseConfigured.Set(false)
	st.decryptFailed.Set(false)
	st.decryptConfirmOpen.Set(false)
	st.resetRemoteConfirmOpen.Set(false)
	st.lastAutoSyncAt = time.Time{}
	st.lastManualSyncAt = time.Time{}
	st.rateLimitUntil = time.Time{}
}

func (a *App) setEncryptionEnabled(_ *core.Scope, on bool) {
	if a.sync == nil || a.syncer == nil {
		return
	}
	st := a.sync
	if on {
		// Plaintext -> Encrypted: reveal passphrase input; persistence and forced
		// snapshot.enc rewrite happen when a non-empty passphrase is saved.
		st.encryptionOn.Set(true)
		st.errorMsg.Set("")
		st.passphraseSaved.Set("")
		return
	}

	// Encrypted -> Plaintext: require secondary confirmation when connected or
	// when a passphrase is stored in the keychain.
	if st.connected.GetUntracked() || st.passphraseConfigured.GetUntracked() {
		st.decryptConfirmOpen.Set(true)
		return
	}

	if a.settings != nil {
		cur := a.settings.prefs.GetUntracked()
		cur.SetEncryptionEnabled(false)
		if err := a.persistSettings(cur); err != nil {
			st.errorMsg.Set(err.Error())
			return
		}
		a.settings.prefs.Set(cur)
	}
	a.syncer.SetEncryptionEnabled(false)
	st.encryptionOn.Set(false)
	st.errorMsg.Set("")
}

func (a *App) confirmDisableEncryption() {
	if a.sync == nil || a.syncer == nil || a.root == nil {
		return
	}
	st := a.sync
	st.decryptConfirmOpen.Set(false)
	root := a.root
	connected := st.connected.GetUntracked()

	if !connected {
		if a.settings != nil {
			cur := a.settings.prefs.GetUntracked()
			cur.SetEncryptionEnabled(false)
			if err := a.persistSettings(cur); err != nil {
				st.errorMsg.Set(err.Error())
				return
			}
			a.settings.prefs.Set(cur)
		}
		a.syncer.SetEncryptionEnabled(false)
		st.encryptionOn.Set(false)
		st.passphraseDraft.Set("")
		st.passphraseConfigured.Set(false)
		st.passphraseSaved.Set("")
		st.decryptFailed.Set(false)
		st.errorMsg.Set("")
		if secrets := a.secrets; secrets != nil {
			bgCtx := st.rootCtx
			go func() { _ = secrets.Delete(bgCtx, github.SecretPassphraseKey) }()
		}
		return
	}

	if st.syncing.GetUntracked() {
		return
	}
	st.syncing.Set(true)
	st.errorMsg.Set("")
	st.statusMsg.Set("")

	gen := st.sessionGen
	syncCtx, cancel := context.WithCancel(st.rootCtx)
	st.syncCancel = cancel
	svc := a.svc
	syncer := a.syncer
	secrets := a.secrets
	prevEnc := syncer.EncryptionEnabled()
	syncer.SetEncryptionEnabled(false)

	go func() {
		defer func() {
			cancel()
			root.Post(func() {
				if st.sessionGen == gen {
					st.syncCancel = nil
				}
			})
		}()

		err := svc.ForcePushSnapshot(syncCtx)
		if syncCtx.Err() != nil || errors.Is(err, context.Canceled) {
			syncer.SetEncryptionEnabled(prevEnc)
			root.Post(func() {
				if st.sessionGen == gen {
					st.syncing.Set(false)
				}
			})
			return
		}
		if err != nil {
			syncer.SetEncryptionEnabled(prevEnc)
			root.Post(func() {
				if st.sessionGen != gen {
					return
				}
				st.syncing.Set(false)
				a.handleSyncError(root, err)
			})
			return
		}

		if secrets != nil {
			_ = secrets.Delete(syncCtx, github.SecretPassphraseKey)
		}

		root.Post(func() {
			if st.sessionGen != gen {
				return
			}
			if a.settings != nil {
				cur := a.settings.prefs.GetUntracked()
				cur.SetEncryptionEnabled(false)
				_ = a.persistSettings(cur)
				a.settings.prefs.Set(cur)
			}
			st.syncing.Set(false)
			st.encryptionOn.Set(false)
			st.passphraseDraft.Set("")
			st.passphraseConfigured.Set(false)
			st.passphraseSaved.Set("")
			st.decryptFailed.Set(false)
			st.errorMsg.Set("")
			st.statusMsg.Set(locales.SyncEncryptionDisabledRewritten(root))
			st.lastAutoSyncAt = a.syncNowTime()
			a.refresh(false)
		})
	}()
}

func (a *App) saveSyncPassphrase(_ *core.Scope) {
	if a.sync == nil || a.secrets == nil || a.root == nil {
		return
	}
	st := a.sync
	root := a.root
	pass := st.passphraseDraft.GetUntracked()
	if pass == "" {
		st.errorMsg.Set(locales.SyncPassphraseRequired(root))
		st.passphraseSaved.Set("")
		return
	}

	secrets := a.secrets
	syncer := a.syncer
	svc := a.svc
	bgCtx := st.rootCtx
	connected := st.connected.GetUntracked()
	st.passphraseGen++
	passGen := st.passphraseGen
	sessGen := st.sessionGen

	if connected && syncer != nil && svc != nil {
		st.syncing.Set(true)
		st.errorMsg.Set("")
		st.statusMsg.Set("")
	}

	go func() {
		if bgCtx.Err() != nil {
			return
		}
		if err := secrets.Set(bgCtx, github.SecretPassphraseKey, pass); err != nil {
			if bgCtx.Err() != nil {
				return
			}
			root.Post(func() {
				if st.passphraseGen != passGen || bgCtx.Err() != nil {
					return
				}
				st.syncing.Set(false)
				st.errorMsg.Set(a.formatSyncError(root, err))
				st.passphraseSaved.Set("")
			})
			return
		}

		// Plaintext -> Encrypted: when connected, force-rewrite remote snapshot.enc
		// and drop old plaintext snapshot.json / media/* blobs immediately.
		var rewriteErr error
		if connected && syncer != nil && svc != nil {
			prevEnc := syncer.EncryptionEnabled()
			syncer.SetEncryptionEnabled(true)
			rewriteErr = svc.ForcePushSnapshot(bgCtx)
			if rewriteErr != nil {
				syncer.SetEncryptionEnabled(prevEnc)
			}
		}

		if bgCtx.Err() != nil {
			return
		}
		root.Post(func() {
			if st.passphraseGen != passGen || bgCtx.Err() != nil {
				return
			}
			if rewriteErr != nil {
				if st.sessionGen == sessGen {
					st.syncing.Set(false)
				}
				a.handleSyncError(root, rewriteErr)
				st.passphraseSaved.Set("")
				return
			}
			if a.settings != nil {
				cur := a.settings.prefs.GetUntracked()
				cur.SetEncryptionEnabled(true)
				if err := a.persistSettings(cur); err != nil {
					st.syncing.Set(false)
					st.errorMsg.Set(err.Error())
					return
				}
				a.settings.prefs.Set(cur)
			}
			if syncer != nil {
				syncer.SetEncryptionEnabled(true)
			}
			st.syncing.Set(false)
			st.encryptionOn.Set(true)
			st.errorMsg.Set("")
			st.decryptFailed.Set(false)
			st.passphraseConfigured.Set(true)
			if connected {
				st.statusMsg.Set(locales.SyncEncryptionEnabledRewritten(root))
				st.passphraseSaved.Set(locales.SyncPassphraseSaved(root))
				st.lastAutoSyncAt = a.syncNowTime()
				a.refresh(false)
			} else {
				st.passphraseSaved.Set(locales.SyncPassphraseSaved(root))
			}
		})
	}()
}

func (a *App) retryPassphrase() {
	if a.sync == nil {
		return
	}
	st := a.sync
	st.decryptFailed.Set(false)
	st.errorMsg.Set("")
	st.encryptionOn.Set(true)
	if a.root != nil {
		a.root.Run(func() {
			a.root.AfterFunc(0, func() { st.passphraseRef.Focus() })
		})
	}
}

func (a *App) confirmResetRemoteWithLocal() {
	if a.sync == nil || a.syncer == nil || a.svc == nil || a.root == nil {
		return
	}
	st := a.sync
	st.resetRemoteConfirmOpen.Set(false)
	if st.syncing.GetUntracked() {
		return
	}
	pass := st.passphraseDraft.GetUntracked()
	useEnc := pass != ""

	st.syncing.Set(true)
	st.errorMsg.Set("")
	st.statusMsg.Set("")

	root := a.root
	gen := st.sessionGen
	syncCtx, cancel := context.WithCancel(st.rootCtx)
	st.syncCancel = cancel
	svc := a.svc
	syncer := a.syncer
	secrets := a.secrets
	prevEnc := syncer.EncryptionEnabled()

	go func() {
		defer func() {
			cancel()
			root.Post(func() {
				if st.sessionGen == gen {
					st.syncCancel = nil
				}
			})
		}()

		if secrets != nil {
			if useEnc {
				if err := secrets.Set(syncCtx, github.SecretPassphraseKey, pass); err != nil {
					root.Post(func() {
						if st.sessionGen == gen {
							st.syncing.Set(false)
							a.handleSyncError(root, err)
						}
					})
					return
				}
			} else {
				_ = secrets.Delete(syncCtx, github.SecretPassphraseKey)
			}
		}

		syncer.SetEncryptionEnabled(useEnc)
		err := svc.ForcePushSnapshot(syncCtx)
		if err != nil {
			syncer.SetEncryptionEnabled(prevEnc)
			if syncCtx.Err() != nil || errors.Is(err, context.Canceled) {
				root.Post(func() {
					if st.sessionGen == gen {
						st.syncing.Set(false)
					}
				})
				return
			}
			root.Post(func() {
				if st.sessionGen == gen {
					st.syncing.Set(false)
					a.handleSyncError(root, err)
				}
			})
			return
		}

		root.Post(func() {
			if st.sessionGen != gen {
				return
			}
			if a.settings != nil {
				cur := a.settings.prefs.GetUntracked()
				cur.SetEncryptionEnabled(useEnc)
				_ = a.persistSettings(cur)
				a.settings.prefs.Set(cur)
			}
			st.syncing.Set(false)
			st.encryptionOn.Set(useEnc)
			st.passphraseConfigured.Set(useEnc)
			if !useEnc {
				st.passphraseDraft.Set("")
				st.passphraseSaved.Set("")
			}
			st.decryptFailed.Set(false)
			st.errorMsg.Set("")
			st.statusMsg.Set(locales.SyncRemoteResetDone(root))
			st.lastAutoSyncAt = a.syncNowTime()
			a.refresh(false)
		})
	}()
}

func (a *App) formatSyncError(cx *core.Scope, err error) string {
	var rlErr *github.RateLimitError
	if errors.As(err, &rlErr) {
		secs := int(rlErr.RetryAfter.Round(time.Second).Seconds())
		if secs < 1 {
			secs = 1
		}
		return locales.SyncErrorRateLimited(cx, strconv.Itoa(secs))
	}
	switch {
	case errors.Is(err, github.ErrPassphraseRequired):
		return locales.SyncPassphraseRequired(cx)
	case errors.Is(err, github.ErrPublicRepository):
		return locales.SyncErrorPublicRepo(cx)
	case errors.Is(err, github.ErrDecryptionFailed):
		return locales.SyncErrorDecrypt(cx)
	case errors.Is(err, github.ErrAccessDenied):
		return locales.SyncErrorAccessDenied(cx)
	case errors.Is(err, github.ErrExpiredToken):
		return locales.SyncErrorExpired(cx)
	case errors.Is(err, clip.ErrNotConfigured):
		return locales.SyncErrorNotConfigured(cx)
	case errors.Is(err, clip.ErrFileTooLarge):
		return locales.UploadTooLarge(cx)
	default:
		return locales.SyncErrorPrefix(cx, err.Error())
	}
}

func (a *App) footerSyncStatusNode(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return a.sync != nil && a.sync.connected.Get() },
		Then: func(cx *core.Scope) core.Node {
			st := a.sync
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3},
				Children: []core.Node{
					core.Text{
						TestID: "footer-sync-status",
						ContentFunc: func() string {
							if st.syncing.Get() {
								return locales.SyncFooterSyncing(cx)
							}
							if st.errorMsg.Get() != "" {
								return locales.SyncFooterFailed(cx)
							}
							return locales.SyncFooterSynced(cx)
						},
						Style: ui.TypeCaption,
						StyleFunc: func() core.Style {
							if st.syncing.Get() {
								return core.Style{Color: colors.Accent()}
							}
							if st.errorMsg.Get() != "" {
								return core.Style{Color: colors.Down()}
							}
							return core.Style{Color: colors.Muted()}
						},
					},
					core.Show{
						When: func() bool { return !st.syncing.Get() && st.errorMsg.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return ui.Tooltip{
								Placement: core.PlaceTop,
								TextFunc:  st.errorMsg.Get,
								Trigger: core.View{
									TestID:    "footer-sync-error-info",
									Focusable: func() bool { return true },
									LabelFunc: st.errorMsg.Get,
									Style:     core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
									StyleFunc: func() core.Style { return core.Style{Color: colors.Down()} },
									Children: []core.Node{
										core.Icon{SVG: lucide.Info(), Style: core.Style{Width: core.Pt(12), Height: core.Pt(12)}},
									},
								},
							}
						},
					},
				},
			}
		},
	}
}

func (a *App) footerSyncButtonNode(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	isDisabled := func() bool {
		if a.onSync != nil {
			return false
		}
		return a.sync == nil || !a.sync.connected.Get()
	}
	isSyncing := func() bool {
		return a.sync != nil && a.sync.syncing.Get()
	}
	tipText := func() string {
		if isDisabled() {
			return locales.SyncFooterDisconnectedTooltip(cx)
		}
		return locales.SyncFooterSyncTooltip(cx)
	}
	onPress := func(core.PressEvent) {
		if a.onSync != nil {
			a.onSync()
			return
		}
		a.SyncNow()
	}

	return ui.Tooltip{
		Placement: core.PlaceTop,
		TextFunc:  tipText,
		Trigger: base.Button{
			TestID:    "footer-sync-btn",
			LabelFunc: tipText,
			Disabled:  isDisabled,
			OnPress:   onPress,
			Desktop:   core.DesktopViewProps{WindowDrag: core.WindowDragOff},
			Style: core.Style{
				Width:          core.Pt(26),
				Height:         core.Pt(26),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				CornerRadius:   6,
			},
			StyleFunc: func() core.Style {
				if isDisabled() {
					return core.Style{
						Color:   colors.Muted(),
						Opacity: core.Alpha(0.45),
					}
				}
				if isSyncing() {
					return core.Style{
						Background: colors.Accent().Faded(0.16),
						Color:      colors.Accent(),
					}
				}
				return core.Style{
					Color: colors.Muted(),
					Hover: &core.Style{
						Background: colors.Text().Faded(0.08),
						Color:      colors.Text(),
					},
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG: lucide.RefreshCw(),
					StyleFunc: func() core.Style {
						st := core.Style{Width: core.Pt(14), Height: core.Pt(14)}
						if isSyncing() {
							st.Animation = core.KeyframeAnimation{
								Keyframes: core.KeyframesSpin,
								Duration:  time.Second,
								Easing:    core.Linear,
							}
						}
						return st
					},
				},
			},
		},
	}
}

func (a *App) syncSettingsSection(cx *core.Scope) core.Node {
	if a.sync == nil {
		return nil
	}
	colors := ui.ColorsOf(cx)
	st := a.sync

	statusText := func() string {
		if st.syncing.Get() {
			return locales.SyncStatusSyncing(cx)
		}
		if code := st.waitingCode.Get(); code != "" {
			return locales.SyncStatusWaiting(cx, code)
		}
		if st.connected.Get() {
			return locales.SyncStatusConnected(cx, st.user.Get())
		}
		return locales.SyncStatusDisconnected(cx)
	}

	section := ui.FormSection{
		TitleFunc:  func() string { return locales.SyncSectionTitle(cx) },
		FooterFunc: func() string { return locales.SyncSectionFooter(cx) },
		Children: []core.Node{
			ui.FormRow{
				TitleFunc:  func() string { return locales.SyncStatusLabel(cx) },
				DetailFunc: statusText,
				TestID:     "settings-sync-status-row",
				Control: core.Show{
					When: st.connected.Get,
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Direction: core.Row, Gap: 6},
							Children: []core.Node{
								ui.Button{
									TestID:   "settings-sync-now",
									TextFunc: func() string { return locales.SyncNowButton(cx) },
									Variant:  ui.ButtonOutline,
									Size:     ui.SizeSmall,
									Disabled: st.syncing.Get,
									OnPress:  a.SyncNow,
								},
								ui.Button{
									TestID:   "settings-sync-disconnect",
									TextFunc: func() string { return locales.SyncDisconnectButton(cx) },
									Variant:  ui.ButtonGhost,
									Size:     ui.SizeSmall,
									OnPress:  a.disconnectGitHub,
								},
							},
						}
					},
					Else: func(cx *core.Scope) core.Node {
						return ui.Button{
							TestID:   "settings-sync-connect",
							TextFunc: func() string { return locales.SyncConnectButton(cx) },
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							OnPress:  a.connectGitHub,
						}
					},
				},
			},
			core.Show{
				When: func() bool { return !st.connected.Get() },
				Then: func(cx *core.Scope) core.Node {
					return ui.FormRow{
						TitleFunc: func() string { return locales.SyncRepoNameLabel(cx) },
						Control: ui.Field{
							TestID:          "settings-sync-repo-input",
							Value:           st.repoNameDraft.Get,
							PlaceholderFunc: func() string { return locales.SyncRepoNamePlaceholder(cx) },
							Style:           core.Style{Width: core.Pt(180), Padding: core.Symmetric(6, 8)},
							OnChange:        st.repoNameDraft.Set,
						},
					}
				},
			},
			core.Show{
				When: func() bool { return st.connected.Get() && st.repo.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return ui.FormRow{
						TitleFunc:  func() string { return locales.SyncRepoLabel(cx) },
						DetailFunc: st.repo.Get,
						TestID:     "settings-sync-repo",
					}
				},
			},
			ui.FormRow{
				TitleFunc:  func() string { return locales.SyncEncryptionLabel(cx) },
				DetailFunc: func() string { return locales.SyncEncryptionDetail(cx) },
				Control: ui.Switch{
					TestID:    "settings-sync-encryption",
					LabelFunc: func() string { return locales.SyncEncryptionLabel(cx) },
					Checked:   st.encryptionOn.Get,
					OnChange:  func(on bool) { a.setEncryptionEnabled(cx, on) },
				},
			},
			core.Show{
				When: st.encryptionOn.Get,
				Then: func(cx *core.Scope) core.Node {
					return ui.FormRow{
						TitleFunc: func() string { return locales.SyncPassphraseLabel(cx) },
						Control: core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
							Children: []core.Node{
								ui.Field{
									TestID:          "settings-sync-passphrase",
									Ref:             &st.passphraseRef,
									Value:           st.passphraseDraft.Get,
									Masked:          true,
									PlaceholderFunc: func() string { return locales.SyncPassphrasePlaceholder(cx) },
									Style:           core.Style{Width: core.Pt(160), Padding: core.Symmetric(6, 8)},
									OnChange:        st.passphraseDraft.Set,
								},
								ui.Button{
									TestID:   "settings-sync-passphrase-save",
									TextFunc: func() string { return locales.SyncPassphraseSave(cx) },
									Variant:  ui.ButtonOutline,
									Size:     ui.SizeSmall,
									OnPress:  func() { a.saveSyncPassphrase(cx) },
								},
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return st.passphraseSaved.Get() != "" && st.errorMsg.Get() == "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.Symmetric(4, 12)},
						Children: []core.Node{
							core.Text{
								TestID:      "settings-sync-passphrase-status",
								ContentFunc: st.passphraseSaved.Get,
								Style:       core.Style{FontSize: 12},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Up()} },
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool {
					return st.encryptionOn.Get() && st.passphraseConfigured.Get() && st.passphraseSaved.Get() == ""
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.Symmetric(4, 12)},
						Children: []core.Node{
							core.Text{
								TestID:      "settings-sync-passphrase-configured",
								ContentFunc: func() string { return locales.SyncPassphraseConfigured(cx) },
								Style:       core.Style{FontSize: 12},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							},
						},
					}
				},
			},
			core.Show{
				When: st.decryptFailed.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "settings-sync-decrypt-banner",
						Style:  core.Style{Padding: core.All(12), Gap: 8},
						StyleFunc: func() core.Style {
							return core.Style{
								Background: colors.Down().Faded(0.10),
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.SyncDecryptBannerTitle(cx) },
								Style:       core.Style{FontSize: 12},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Down()} },
							},
							core.View{
								Style: core.Style{Direction: core.Row, Gap: 8},
								Children: []core.Node{
									ui.Button{
										TestID:   "settings-sync-retry-passphrase",
										TextFunc: func() string { return locales.SyncDecryptRetryPassphrase(cx) },
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										OnPress:  a.retryPassphrase,
									},
									ui.Button{
										TestID:   "settings-sync-reset-remote",
										TextFunc: func() string { return locales.SyncDecryptResetRemote(cx) },
										Variant:  ui.ButtonDanger,
										Size:     ui.SizeSmall,
										OnPress:  func() { st.resetRemoteConfirmOpen.Set(true) },
									},
								},
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return st.errorMsg.Get() != "" && !st.decryptFailed.Get() },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.Symmetric(6, 12)},
						Children: []core.Node{
							core.Text{
								TestID:      "settings-sync-error",
								ContentFunc: st.errorMsg.Get,
								Style:       core.Style{FontSize: 12},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Down()} },
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return st.errorMsg.Get() == "" && st.statusMsg.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.Symmetric(6, 12)},
						Children: []core.Node{
							core.Text{
								TestID:      "settings-sync-message",
								ContentFunc: st.statusMsg.Get,
								Style:       core.Style{FontSize: 12},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							},
						},
					}
				},
			},
		},
	}

	decryptDialog := ui.AlertDialog{
		TestID:          "decrypt-confirm-dialog",
		Open:            st.decryptConfirmOpen.Get,
		OnOpenChange:    func(open bool, _ base.Reason) { st.decryptConfirmOpen.Set(open) },
		TitleFunc:       func() string { return locales.SyncDecryptConfirmTitle(cx) },
		DescriptionFunc: func() string { return locales.SyncDecryptConfirmDesc(cx) },
		Actions: []ui.AlertAction{
			{
				TestID:   "decrypt-cancel-btn",
				TextFunc: func() string { return locales.Cancel(cx) },
				Variant:  ui.ButtonOutline,
				Role:     core.AlertCancel,
			},
			{
				TestID:   "decrypt-confirm-btn",
				TextFunc: func() string { return locales.SyncDecryptConfirmAction(cx) },
				Variant:  ui.ButtonDanger,
				Role:     core.AlertDestructive,
				OnPress:  a.confirmDisableEncryption,
			},
		},
	}

	resetDialog := ui.AlertDialog{
		TestID:          "reset-remote-confirm-dialog",
		Open:            st.resetRemoteConfirmOpen.Get,
		OnOpenChange:    func(open bool, _ base.Reason) { st.resetRemoteConfirmOpen.Set(open) },
		TitleFunc:       func() string { return locales.SyncResetRemoteConfirmTitle(cx) },
		DescriptionFunc: func() string { return locales.SyncResetRemoteConfirmDesc(cx) },
		Actions: []ui.AlertAction{
			{
				TestID:   "reset-remote-cancel-btn",
				TextFunc: func() string { return locales.Cancel(cx) },
				Variant:  ui.ButtonOutline,
				Role:     core.AlertCancel,
			},
			{
				TestID:   "reset-remote-confirm-btn",
				TextFunc: func() string { return locales.SyncResetRemoteConfirmAction(cx) },
				Variant:  ui.ButtonDanger,
				Role:     core.AlertDestructive,
				OnPress:  a.confirmResetRemoteWithLocal,
			},
		},
	}

	return core.View{
		Style:    core.Style{Gap: 12},
		Children: []core.Node{section, decryptDialog, resetDialog},
	}
}

func (a *App) uploadClipSource(c clip.Clip) {
	if a.sync == nil || a.root == nil {
		return
	}
	st := a.sync
	st.uploadClipID.Set(c.ID)
	st.uploadStatus.Set("")
	st.uploadError.Set("")

	// Fail fast before checking network/auth when metadata already exceeds 25 MiB.
	if c.FileSize > github.DefaultMaxManualUploadBytes {
		st.uploadError.Set(locales.UploadTooLarge(a.root))
		return
	}
	if a.syncer == nil || !st.connected.GetUntracked() {
		st.uploadError.Set(locales.UploadNotConnected(a.root))
		return
	}

	st.uploading.Set(true)
	root := a.root
	bgCtx := st.rootCtx
	syncer := a.syncer
	go func() {
		err := syncer.UploadMedia(bgCtx, c, github.DefaultMaxManualUploadBytes)
		root.Post(func() {
			st.uploading.Set(false)
			if err != nil {
				switch {
				case errors.Is(err, clip.ErrFileTooLarge):
					st.uploadError.Set(locales.UploadTooLarge(root))
				case errors.Is(err, github.ErrNotAuthenticated):
					st.uploadError.Set(locales.UploadNotConnected(root))
				default:
					st.uploadError.Set(locales.UploadFailed(root, a.formatSyncError(root, err)))
				}
				return
			}
			st.uploadStatus.Set(locales.UploadSucceeded(root))
		})
	}()
}

func (a *App) uploadSourceFileNode(cx *core.Scope, c clip.Clip) core.Node {
	if a.sync == nil || !isFileLikeKind(c.Kind) || c.FilePath == "" {
		return nil
	}
	colors := ui.ColorsOf(cx)
	st := a.sync
	clipCopy := c
	return core.View{
		Style: core.Style{Gap: 6},
		Children: []core.Node{
			ui.Button{
				TestID:   "action-upload-source",
				TextFunc: func() string { return locales.ActionUploadSource(cx) },
				Icon:     lucide.CloudUpload,
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				Disabled: st.uploading.Get,
				OnPress:  func() { a.uploadClipSource(clipCopy) },
			},
			core.Show{
				When: func() bool { return st.uploadClipID.Get() == clipCopy.ID && st.uploadError.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						TestID:      "upload-error",
						ContentFunc: st.uploadError.Get,
						Style:       core.Style{FontSize: 12},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Down()} },
					}
				},
			},
			core.Show{
				When: func() bool { return st.uploadClipID.Get() == clipCopy.ID && st.uploadError.Get() == "" && st.uploadStatus.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						TestID:      "upload-status",
						ContentFunc: st.uploadStatus.Get,
						Style:       core.Style{FontSize: 12},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Up()} },
					}
				},
			},
		},
	}
}
