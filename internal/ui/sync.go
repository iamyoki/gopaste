package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/sync/github"
	"gopaste/locales"
)

const (
	syncDebounceDelay = 2 * time.Second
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

type syncState struct {
	connected            *core.Signal[bool]
	user                 *core.Signal[string]
	repo                 *core.Signal[string]
	waitingCode          *core.Signal[string]
	syncing              *core.Signal[bool]
	statusMsg            *core.Signal[string]
	errorMsg             *core.Signal[string]
	encryptionOn         *core.Signal[bool]
	passphraseDraft      *core.Signal[string]
	passphraseSaved      *core.Signal[string]
	passphraseConfigured *core.Signal[bool]
	uploading            *core.Signal[bool]
	uploadClipID         *core.Signal[string]
	uploadStatus         *core.Signal[string]
	uploadError          *core.Signal[string]

	rootCtx       context.Context
	syncCancel    context.CancelFunc
	pollCancel    context.CancelFunc
	pollGen       uint64
	passphraseGen uint64
	sessionGen    uint64
	stopDebounce  func() bool
}

func (a *App) initSync(cx *core.Scope) {
	if a.syncer == nil {
		return
	}
	if a.secrets == nil {
		a.secrets = NewScopeSecrets(cx)
	}
	// Default encryption mode is ON; read persisted preference from bbolt settings store.
	encOn := true
	if a.settings != nil {
		encOn = a.settings.prefs.GetUntracked().IsEncryptionEnabled()
	}
	a.syncer.SetEncryptionEnabled(encOn)

	var rootCtx context.Context
	cx.Run(func() {
		rootCtx = cx.Context()
	})

	st := &syncState{
		connected:            core.NewSignal(cx, false),
		user:                 core.NewSignal(cx, ""),
		repo:                 core.NewSignal(cx, ""),
		waitingCode:          core.NewSignal(cx, ""),
		syncing:              core.NewSignal(cx, false),
		statusMsg:            core.NewSignal(cx, ""),
		errorMsg:             core.NewSignal(cx, ""),
		encryptionOn:         core.NewSignal(cx, encOn),
		passphraseDraft:      core.NewSignal(cx, ""),
		passphraseSaved:      core.NewSignal(cx, ""),
		passphraseConfigured: core.NewSignal(cx, false),
		uploading:            core.NewSignal(cx, false),
		uploadClipID:         core.NewSignal(cx, ""),
		uploadStatus:         core.NewSignal(cx, ""),
		uploadError:          core.NewSignal(cx, ""),
		rootCtx:              rootCtx,
	}
	a.sync = st
	// Plug into #6's SettingsSection extension seam with zero edits to settings.go.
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
				if errors.Is(err, github.ErrUnauthorized) {
					st.connected.Set(false)
					st.user.Set("")
					st.repo.Set("")
				}
				st.errorMsg.Set(a.formatSyncError(root, err))
			})
			return
		}
		repoName := login + "/" + syncer.Config().RepoName
		root.Post(func() {
			if st.sessionGen != gen || bgCtx.Err() != nil {
				return
			}
			st.connected.Set(true)
			st.user.Set(login)
			st.repo.Set(repoName)
			a.runSync(false)
		})
	}()
}

// SyncNow triggers a manual pull, hash-merge, and compacted snapshot push when
// connected. When disconnected, it opens the Settings window to guide setup.
func (a *App) SyncNow() {
	if a.sync == nil || a.syncer == nil || !a.sync.connected.GetUntracked() {
		a.OpenSettings()
		return
	}
	a.runSync(true)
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
	delay := a.syncDebounce
	if delay <= 0 {
		delay = syncDebounceDelay
	}
	root := a.root
	st := a.sync
	root.Run(func() {
		st.stopDebounce = root.AfterFunc(delay, func() {
			st.stopDebounce = nil
			a.runSync(true)
		})
	})
}

func (a *App) runSync(pushAfterMerge bool) {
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
				if errors.Is(err, github.ErrUnauthorized) {
					st.connected.Set(false)
					st.user.Set("")
					st.repo.Set("")
				}
				st.errorMsg.Set(a.formatSyncError(root, err))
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
	if st.pollCancel != nil {
		st.pollCancel()
		st.pollCancel = nil
	}
	st.errorMsg.Set("")
	st.statusMsg.Set("")
	st.waitingCode.Set("")

	root := a.root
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
				st.errorMsg.Set(a.formatSyncError(root, err))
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
			st.sessionGen++
			st.waitingCode.Set("")
			st.connected.Set(true)
			st.user.Set(login)
			st.repo.Set(repoInfo.FullName)
			st.errorMsg.Set("")
			st.statusMsg.Set("")
			a.runSync(false)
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
}

func (a *App) setEncryptionEnabled(_ *core.Scope, on bool) {
	if a.sync == nil || a.syncer == nil {
		return
	}
	if a.settings != nil {
		cur := a.settings.prefs.GetUntracked()
		cur.SetEncryptionEnabled(on)
		if err := a.persistSettings(cur); err != nil {
			a.sync.errorMsg.Set(err.Error())
			return
		}
		a.settings.prefs.Set(cur)
	}
	a.syncer.SetEncryptionEnabled(on)
	a.sync.encryptionOn.Set(on)
	a.sync.errorMsg.Set("")
}

func (a *App) saveSyncPassphrase(_ *core.Scope) {
	if a.sync == nil || a.secrets == nil {
		return
	}
	pass := a.sync.passphraseDraft.GetUntracked()
	secrets := a.secrets
	root := a.root
	st := a.sync
	bgCtx := st.rootCtx
	st.passphraseGen++
	gen := st.passphraseGen
	go func() {
		if bgCtx.Err() != nil {
			return
		}
		var err error
		if pass == "" {
			err = secrets.Delete(bgCtx, github.SecretPassphraseKey)
		} else {
			err = secrets.Set(bgCtx, github.SecretPassphraseKey, pass)
		}
		if bgCtx.Err() != nil {
			return
		}
		root.Post(func() {
			if st.passphraseGen != gen || bgCtx.Err() != nil {
				return
			}
			if err != nil {
				st.errorMsg.Set(a.formatSyncError(root, err))
				st.passphraseSaved.Set("")
				return
			}
			st.errorMsg.Set("")
			st.passphraseConfigured.Set(pass != "")
			st.passphraseSaved.Set(locales.SyncPassphraseSaved(root))
		})
	}()
}

func (a *App) formatSyncError(cx *core.Scope, err error) string {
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

	return ui.FormSection{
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
				When: func() bool { return st.repo.Get() != "" },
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
				When: func() bool { return st.errorMsg.Get() != "" },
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
