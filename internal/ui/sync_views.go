package ui

import (
	"errors"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

func formatSyncError(cx *core.Scope, err error) string {
	if rlErr, ok := errors.AsType[*clip.RateLimitError](err); ok {
		secs := max(int(rlErr.RetryAfter.Round(time.Second).Seconds()), 1)
		return locales.SyncErrorRateLimited(cx, strconv.Itoa(secs))
	}
	switch {
	case errors.Is(err, clip.ErrSyncPassphraseRequired):
		return locales.SyncPassphraseRequired(cx)
	case errors.Is(err, clip.ErrSyncPublicRepository):
		return locales.SyncErrorPublicRepo(cx)
	case errors.Is(err, clip.ErrSyncDecryptionFailed):
		return locales.SyncErrorDecrypt(cx)
	case errors.Is(err, clip.ErrSyncAccessDenied):
		return locales.SyncErrorAccessDenied(cx)
	case errors.Is(err, clip.ErrSyncExpiredToken):
		return locales.SyncErrorExpired(cx)
	case errors.Is(err, clip.ErrNotConfigured):
		return locales.SyncErrorNotConfigured(cx)
	case errors.Is(err, clip.ErrFileTooLarge):
		return locales.UploadTooLarge(cx)
	default:
		return locales.SyncErrorPrefix(cx, err.Error())
	}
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

	ctrl := newSyncController(syncControllerOptions{
		root:           cx,
		svc:            a.svc,
		syncer:         a.syncer,
		secrets:        a.secrets,
		clipboard:      a.clipboard,
		schedule:       a.syncSched,
		initialEncOn:   encOn,
		initialRepo:    repoName,
		onSynced:       func() { a.refresh(false) },
		onOpenSettings: a.OpenSettings,
		savePrefs: func(mutate func(*clip.Settings)) error {
			if a.settings == nil {
				return nil
			}
			cur := a.settings.prefs.GetUntracked()
			mutate(&cur)
			if err := a.persistSettings(cur); err != nil {
				return err
			}
			a.settings.prefs.Set(cur)
			return nil
		},
	})
	a.sync = ctrl
	// Plug into SettingsSection extension seam with zero edits to settings.go.
	a.settingsSections = append(a.settingsSections, func(cx *core.Scope) core.Node {
		return syncSettingsSectionView(cx, ctrl)
	})
	ctrl.start()
}

// SyncNow triggers a manual pull, hash-merge, and compacted snapshot push when
// connected. Manual sync bypasses the 60s automatic minimum interval and enforces
// only a short cooldown (3s default) against rapid double-clicks. When
// disconnected, it opens the Settings window to guide setup.
func (a *App) SyncNow() {
	if a.sync == nil {
		a.OpenSettings()
		return
	}
	a.sync.syncNow()
}

func (a *App) scheduleSync() {
	if a.sync == nil {
		return
	}
	a.sync.scheduleAutoSync()
}

func (a *App) footerSyncStatusNode(cx *core.Scope) core.Node {
	return footerSyncStatusView(cx, a.sync)
}

func (a *App) footerSyncButtonNode(cx *core.Scope) core.Node {
	return footerSyncButtonView(cx, a.sync, a.onSync, a.SyncNow)
}

func (a *App) uploadSourceFileNode(cx *core.Scope, c clip.Clip) core.Node {
	return uploadSourceFileView(cx, a.sync, c)
}

func (a *App) syncMetaRowNode(cx *core.Scope, c clip.Clip) core.Node {
	return syncMetaRowView(cx, a.sync, c)
}

func footerSyncStatusView(cx *core.Scope, st *syncController) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool {
			if st == nil || !st.connected.Get() {
				return false
			}
			return st.syncing.Get() || st.errorMsg.Get() != "" || st.hasSynced.Get()
		},
		Then: func(cx *core.Scope) core.Node {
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
							if st.hasSynced.Get() {
								return locales.SyncFooterSynced(cx)
							}
							return ""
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

func footerSyncButtonView(cx *core.Scope, st *syncController, onSync, fallbackSync func()) core.Node {
	colors := ui.ColorsOf(cx)
	isDisabled := func() bool {
		if onSync != nil {
			return false
		}
		return st == nil || !st.connected.Get()
	}
	isSyncing := func() bool {
		return st != nil && st.syncing.Get()
	}
	tipText := func() string {
		if isDisabled() {
			return locales.SyncFooterDisconnectedTooltip(cx)
		}
		return locales.SyncFooterSyncTooltip(cx)
	}
	onPress := func(core.PressEvent) {
		if onSync != nil {
			onSync()
			return
		}
		if fallbackSync != nil {
			fallbackSync()
		}
	}

	return core.Show{
		When: func() bool {
			if onSync != nil {
				return true
			}
			return st != nil && st.connected.Get()
		},
		Then: func(cx *core.Scope) core.Node {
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
								iconStyle := core.Style{Width: core.Pt(14), Height: core.Pt(14)}
								if isSyncing() {
									iconStyle.Animation = core.KeyframeAnimation{
										Keyframes: core.KeyframesSpin,
										Duration:  time.Second,
										Easing:    core.Linear,
									}
								}
								return iconStyle
							},
						},
					},
				},
			}
		},
	}
}

func syncSettingsSectionView(cx *core.Scope, st *syncController) core.Node {
	if st == nil {
		return nil
	}
	colors := ui.ColorsOf(cx)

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
		TitleFunc: func() string { return locales.SyncSectionTitle(cx) },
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
									OnPress:  st.syncNow,
								},
								ui.Button{
									TestID:   "settings-sync-disconnect",
									TextFunc: func() string { return locales.SyncDisconnectButton(cx) },
									Variant:  ui.ButtonGhost,
									Size:     ui.SizeSmall,
									OnPress:  st.disconnect,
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
							OnPress:  st.connect,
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
					OnChange:  st.setEncryptionEnabled,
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
									OnPress:  st.savePassphrase,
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
										OnPress:  st.retryPassphrase,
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
				OnPress:  st.confirmDisableEncryption,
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
				OnPress:  st.confirmResetRemoteWithLocal,
			},
		},
	}

	return core.View{
		Style:    core.Style{Gap: 20},
		Children: []core.Node{section, decryptDialog, resetDialog},
	}
}

func syncMetaRowView(cx *core.Scope, st *syncController, c clip.Clip) core.Node {
	if st == nil {
		return nil
	}
	colors := ui.ColorsOf(cx)
	clipCopy := c
	return core.Show{
		When: st.connected.Get,
		Then: func(cx *core.Scope) core.Node {
			valChildren := []core.Node{
				selectableMetaValue(core.Text{
					TestID: "detail-meta-sync-value",
					ContentFunc: func() string {
						if st.syncing.Get() {
							return locales.SyncStatusSyncing(cx)
						}
						if ts := st.lastSyncedAt.Get(); !ts.IsZero() {
							return formatRelativeTime(cx, ts)
						}
						return locales.SyncMetaNotYet(cx)
					},
					Selectable: core.SelectableOn,
					Style:      ui.TypeCaption.Merge(core.Style{TextAlign: core.TextAlignRight}),
					StyleFunc:  ui.Colored(colors.Text),
				}),
			}
			if isFileLikeKind(clipCopy.Kind) && clipCopy.FilePath != "" {
				valChildren = append(valChildren, ui.IconButton{
					TestID:    "action-upload-source",
					Icon:      lucide.CloudUpload,
					LabelFunc: func() string { return locales.ActionUploadSource(cx) },
					Tooltip:   func() string { return locales.ActionUploadSource(cx) },
					Variant:   ui.IconButtonGhost,
					Size:      22,
					IconSize:  13,
					Disabled:  st.uploading.Get,
					OnPress:   func() { st.uploadClipSource(clipCopy) },
				})
			}
			return core.View{
				TestID: "detail-meta-sync",
				Style:  core.Style{Gap: 4},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Gap:            12,
							Padding:        core.Symmetric(6, 0),
							Borders:        core.Edges{Top: 1},
						},
						StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Line()} },
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.MetaSync(cx) },
								Style:       ui.TypeCaption.Merge(core.Style{FlexShrink: core.NoShrink}),
								StyleFunc:   ui.Colored(colors.Muted),
							},
							core.View{
								Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Gap: 6},
								Children: valChildren,
							},
						},
					},
					core.Show{
						When: func() bool { return st.uploadClipID.Get() == clipCopy.ID && st.uploadError.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "upload-error",
								ContentFunc: st.uploadError.Get,
								Style:       ui.TypeCaption.Merge(core.Style{TextAlign: core.TextAlignRight}),
								StyleFunc:   ui.Colored(colors.Down),
							}
						},
					},
					core.Show{
						When: func() bool {
							return st.uploadClipID.Get() == clipCopy.ID && st.uploadError.Get() == "" && st.uploadStatus.Get() != ""
						},
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "upload-status",
								ContentFunc: st.uploadStatus.Get,
								Style:       ui.TypeCaption.Merge(core.Style{TextAlign: core.TextAlignRight}),
								StyleFunc:   ui.Colored(colors.Up),
							}
						},
					},
				},
			}
		},
	}
}

func uploadSourceFileView(cx *core.Scope, st *syncController, c clip.Clip) core.Node {
	if st == nil || !isFileLikeKind(c.Kind) || c.FilePath == "" {
		return nil
	}
	colors := ui.ColorsOf(cx)
	clipCopy := c
	return core.Show{
		When: st.connected.Get,
		Then: func(cx *core.Scope) core.Node {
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
						OnPress:  func() { st.uploadClipSource(clipCopy) },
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
						When: func() bool {
							return st.uploadClipID.Get() == clipCopy.ID && st.uploadError.Get() == "" && st.uploadStatus.Get() != ""
						},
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
		},
	}
}
