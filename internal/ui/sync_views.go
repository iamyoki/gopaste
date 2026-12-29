package ui

import (
	_ "embed"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

//go:embed sync_repo_access_guide.png
var syncRepoAccessGuidePNG []byte

var syncScreenEnterKeyframes = core.CustomKeyframes(
	core.KeyframeStep{Offset: 0, Opacity: core.Alpha(0), TranslateY: 6, Easing: core.EaseOut},
	core.KeyframeStep{Offset: 1, Opacity: core.Alpha(1)},
)

func syncAnimateLayout(cx *core.Scope) {
	if cx == nil || cx.Env().ReduceMotion() {
		return
	}
	cx.AnimateLayout(core.LayoutAnimation{
		Update: &core.LayoutTransition{Curve: core.LayoutEaseInEaseOut, Duration: 220 * time.Millisecond},
	})
}

func syncScreenEnterStyle(cx *core.Scope) core.Style {
	if cx == nil || cx.Env().ReduceMotion() {
		return core.Style{}
	}
	return core.Style{Animation: core.KeyframeAnimation{
		Keyframes: syncScreenEnterKeyframes,
		Duration:  220 * time.Millisecond,
		Fill:      core.FillBoth,
	}}
}

func syncStepHeading(cx *core.Scope, number int, title func(*core.Scope) string) core.Node {
	return core.View{
		TestID: "settings-sync-step-" + strconv.Itoa(number),
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: spaceXS},
		Children: []core.Node{
			core.Text{
				Content: strconv.Itoa(number) + ".",
				Style:   typeLabel.Merge(core.Style{Color: core.ColorAccent}),
			},
			core.Text{
				ContentFunc: func() string { return title(cx) },
				Style:       typeLabel.Merge(core.Style{Color: core.ColorText}),
			},
		},
	}
}

func formatSyncError(cx *core.Scope, err error) string {
	if rlErr, ok := errors.AsType[*clip.RateLimitError](err); ok {
		secs := max(int(rlErr.RetryAfter.Round(time.Second).Seconds()), 1)
		return locales.SyncErrorRateLimited(cx, strconv.Itoa(secs))
	}
	switch {
	case errors.Is(err, clip.ErrSyncPassphraseRequired):
		return locales.SyncPassphraseRequired(cx)
	case errors.Is(err, clip.ErrSyncDecryptionFailed):
		return locales.SyncErrorDecrypt(cx)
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
	repoFullName := ""
	repoPrivate := true
	if a.settings != nil {
		prefs := a.settings.prefs.GetUntracked()
		encOn = prefs.IsEncryptionEnabled()
		repoFullName = prefs.SyncRepoFullName
		repoPrivate = prefs.IsSyncRepoPrivate()
	}
	if repoFullName == "" {
		repoFullName = a.syncer.RepoFullName()
	}

	ctrl := newSyncController(syncControllerOptions{
		root:           cx,
		svc:            a.svc,
		syncer:         a.syncer,
		secrets:        a.secrets,
		clipboard:      a.clipboard,
		schedule:       a.syncSched,
		initialEncOn:   encOn,
		initialRepo:    repoFullName,
		initialPrivate: repoPrivate,
		onSynced:       func() { a.refresh(false) },
		onOpenSettings: a.OpenSettings,
		notify:         a.showNotification,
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
	return core.Show{
		When: func() bool {
			if st == nil || !st.connected.Get() {
				return false
			}
			return st.syncing.Get() || st.errorMsg.Get() != "" || st.hasSynced.Get()
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: spaceMicro},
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
						Style: typeCaption,
						StyleFunc: func() core.Style {
							if st.syncing.Get() {
								return core.Style{Color: core.ColorAccent}
							}
							if st.errorMsg.Get() != "" {
								return core.Style{Color: ui.ColorDown}
							}
							return core.Style{Color: core.ColorTextMuted}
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
									Style:     core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Color: ui.ColorDown},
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
						CornerRadius:   radiusControl,
					},
					StyleFunc: func() core.Style {
						if isDisabled() {
							return core.Style{
								Color:   core.ColorTextMuted,
								Opacity: core.Alpha(0.45),
							}
						}
						if isSyncing() {
							return core.Style{
								Background: core.ColorAccent.Faded(0.16),
								Color:      core.ColorAccent,
							}
						}
						return core.Style{
							Color: core.ColorTextMuted,
							Hover: &core.Style{
								Background: core.ColorText.Faded(0.08),
								Color:      core.ColorText,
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

	statusText := func() string {
		if st.syncing.Get() {
			return locales.SyncStatusSyncing(cx)
		}
		return locales.SyncStatusConnected(cx, st.user.Get())
	}

	connectExpanded := core.View{
		TestID: "settings-sync-connect-panel",
		Style:  core.Style{Gap: spaceLG, Padding: core.All(spaceMD)}.Merge(syncScreenEnterStyle(cx)),
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: spaceSM},
				Children: []core.Node{
					syncStepHeading(cx, 1, locales.SyncStepCreateRepo),
					ui.Button{
						TestID:   "settings-sync-new-repo",
						TextFunc: func() string { return locales.SyncCreateRepoButton(cx) },
						Variant:  ui.ButtonOutline,
						OnPress:  st.openNewRepoPage,
					},
				},
			},
			core.View{
				Style: core.Style{Gap: spaceSM},
				Children: []core.Node{
					syncStepHeading(cx, 2, locales.SyncStepAuthorizeRepo),
					ui.Button{
						TestID:   "settings-sync-authorize",
						TextFunc: func() string { return locales.SyncAuthorizeButton(cx) },
						Variant:  ui.ButtonOutline,
						OnPress:  st.openAuthorizationPage,
					},
					core.Image{
						TestID:     "settings-sync-authorize-guide",
						Source:     core.ImageSource{Data: syncRepoAccessGuidePNG},
						ResizeMode: core.Contain,
						Style: core.Style{
							Width:        core.Pct(100),
							Height:       core.Pt(210),
							CornerRadius: radiusControl,
							BorderWidth:  1,
							BorderColor:  ui.ColorLine,
							FlexShrink:   core.NoShrink,
						},
					},
					core.Text{
						ContentFunc: func() string { return locales.SyncAuthorizeGuideDetail(cx) },
						Style:       typeCaption.Merge(core.Style{Color: core.ColorTextMuted}),
					},
				},
			},
			core.View{
				Style: core.Style{Gap: spaceSM},
				Children: []core.Node{
					syncStepHeading(cx, 3, locales.SyncStepPasteToken),
					ui.Field{
						TestID:          "settings-sync-token",
						Value:           st.tokenDraft.Get,
						Masked:          true,
						Disabled:        st.connecting.Get,
						PlaceholderFunc: func() string { return locales.SyncTokenPlaceholder(cx) },
						Style:           core.Style{Padding: core.Symmetric(spaceXS, spaceSM)},
						OnChange:        st.tokenDraft.Set,
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Gap: spaceXS},
						Children: []core.Node{
							ui.Button{
								TestID:   "settings-sync-cancel",
								TextFunc: func() string { return locales.Cancel(cx) },
								Variant:  ui.ButtonGhost,
								OnPress: func() {
									syncAnimateLayout(cx)
									st.cancelConnectFlow()
								},
							},
							ui.Button{
								TestID:        "settings-sync-submit",
								TextFunc:      func() string { return locales.SyncConnectButton(cx) },
								Variant:       ui.ButtonPrimary,
								Disabled:      func() bool { return strings.TrimSpace(st.tokenDraft.Get()) == "" },
								Busy:          st.connecting.Get,
								BusyLabelFunc: func() string { return locales.SyncConnecting(cx) },
								OnPress:       st.connect,
							},
						},
					},
				},
			},
		},
	}
	connectedRows := core.View{
		Style: core.Style{Gap: 0},
		Children: []core.Node{
			ui.FormRow{
				TitleFunc:  func() string { return locales.SyncStatusLabel(cx) },
				DetailFunc: statusText,
				TestID:     "settings-sync-status-row",
				Control: core.View{
					Style: core.Style{Direction: core.Row, Gap: spaceXS},
					Children: []core.Node{
						ui.Button{
							TestID:   "settings-sync-now",
							TextFunc: func() string { return locales.SyncNowButton(cx) },
							Variant:  ui.ButtonOutline,
							Disabled: st.syncing.Get,
							OnPress:  st.syncNow,
						},
						ui.Button{
							TestID:   "settings-sync-disconnect",
							TextFunc: func() string { return locales.SyncDisconnectButton(cx) },
							Variant:  ui.ButtonGhost,
							OnPress:  st.disconnect,
						},
					},
				},
			},
			ui.FormRow{
				TitleFunc: func() string { return locales.SyncRepoLabel(cx) },
				TestID:    "settings-sync-repo",
				Control: core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: spaceXS},
					Children: []core.Node{
						ui.Link{
							TestID:    "settings-sync-repo-link",
							TextFunc:  st.repo.Get,
							LabelFunc: st.repo.Get,
							OnPress: func(core.PressEvent) {
								st.openRepoPage(st.repo.Get())
							},
						},
						ui.Badge{
							TestID: "settings-sync-repo-visibility",
							TextFunc: func() string {
								if st.repoPrivate.Get() {
									return locales.SyncRepoPrivateChip(cx)
								}
								return locales.SyncRepoPublicChip(cx)
							},
							VariantFunc: func() ui.BadgeVariant {
								if st.repoPrivate.Get() {
									return ui.BadgeNeutral
								}
								return ui.BadgeWarn
							},
						},
					},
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
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: spaceXS},
							Children: []core.Node{
								ui.Field{
									TestID:          "settings-sync-passphrase",
									Ref:             &st.passphraseRef,
									Value:           st.passphraseDraft.Get,
									Masked:          true,
									PlaceholderFunc: func() string { return locales.SyncPassphrasePlaceholder(cx) },
									Style:           core.Style{Width: core.Pt(settingsControlWidth), Padding: core.Symmetric(spaceXS, spaceSM)},
									OnChange:        st.passphraseDraft.Set,
								},
								ui.Button{
									TestID:   "settings-sync-passphrase-save",
									TextFunc: func() string { return locales.SyncPassphraseSave(cx) },
									Variant:  ui.ButtonOutline,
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
						Style: core.Style{Padding: core.Symmetric(spaceXS, spaceMD)},
						Children: []core.Node{
							core.Text{
								TestID:      "settings-sync-passphrase-status",
								ContentFunc: st.passphraseSaved.Get,
								Style:       typeCaption.Merge(core.Style{Color: core.ColorSuccess}),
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
						Style: core.Style{Padding: core.Symmetric(spaceXS, spaceMD)},
						Children: []core.Node{
							core.Text{
								TestID:      "settings-sync-passphrase-configured",
								ContentFunc: func() string { return locales.SyncPassphraseConfigured(cx) },
								Style:       typeCaption.Merge(core.Style{Color: core.ColorTextMuted}),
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
						Style:  core.Style{Padding: core.All(spaceMD), Gap: spaceSM, Background: ui.ColorDown.Faded(0.10)},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.SyncDecryptBannerTitle(cx) },
								Style:       typeCaption.Merge(core.Style{Color: ui.ColorDown}),
							},
							core.View{
								Style: core.Style{Direction: core.Row, Gap: spaceSM},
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
						Style: core.Style{Padding: core.Symmetric(spaceXS, spaceMD)},
						Children: []core.Node{
							core.Text{
								TestID:      "settings-sync-error",
								ContentFunc: st.errorMsg.Get,
								Style:       typeCaption.Merge(core.Style{Color: ui.ColorDown}),
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return st.errorMsg.Get() == "" && st.statusMsg.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.Symmetric(spaceXS, spaceMD)},
						Children: []core.Node{
							core.Text{
								TestID:      "settings-sync-message",
								ContentFunc: st.statusMsg.Get,
								Style:       typeCaption.Merge(core.Style{Color: core.ColorTextMuted}),
							},
						},
					}
				},
			},
		},
	}

	section := ui.FormSection{
		TitleFunc: func() string { return locales.SyncSectionTitle(cx) },
		Children: []core.Node{
			core.Show{
				When: func() bool { return !st.connected.Get() && !st.connectOpen.Get() },
				Then: func(cx *core.Scope) core.Node {
					return ui.FormRow{
						TitleFunc:  func() string { return locales.SyncDisconnectedTitle(cx) },
						DetailFunc: func() string { return locales.SyncDisconnectedDetail(cx) },
						TestID:     "settings-sync-row",
						Control: ui.Button{
							TestID:   "settings-sync-connect",
							TextFunc: func() string { return locales.SyncConnectButton(cx) },
							Variant:  ui.ButtonPrimary,
							OnPress: func() {
								syncAnimateLayout(cx)
								st.openConnectFlow()
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return !st.connected.Get() && st.connectOpen.Get() },
				Then: func(cx *core.Scope) core.Node { return connectExpanded },
			},
			core.Show{
				When: st.connected.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{Style: syncScreenEnterStyle(cx), Children: []core.Node{connectedRows}}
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
		Style:    core.Style{Gap: spaceXL},
		Children: []core.Node{section, decryptDialog, resetDialog},
	}
}
func syncMetaRowView(cx *core.Scope, st *syncController, c clip.Clip) core.Node {
	if st == nil {
		return nil
	}
	clipCopy := c
	return core.Show{
		When: st.connected.Get,
		Then: func(cx *core.Scope) core.Node {
			valChildren := []core.Node{
				metaValueText(core.Text{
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
				}),
			}
			if isFileLikeKind(clipCopy.Kind) && clipCopy.FilePath != "" {
				valChildren = append(valChildren, ui.IconButton{
					TestID:    "action-upload-source",
					Icon:      lucide.CloudUpload,
					LabelFunc: func() string { return locales.ActionUploadSource(cx) },
					Tooltip:   func() string { return locales.ActionUploadSource(cx) },
					Variant:   ui.IconButtonGhost,
					Size:      16,
					IconSize:  12,
					Disabled:  st.uploading.Get,
					OnPress:   func() { st.uploadClipSource(clipCopy) },
				})
			}
			return core.View{
				TestID: "detail-meta-sync",
				Style:  core.Style{Gap: spaceXS},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Gap:            spaceMD,
							Padding:        core.Symmetric(spaceSM, 0),
							Borders:        core.Edges{Top: 1},
							BorderColor:    ui.ColorLine,
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.MetaSync(cx) },
								Style:       typeCaption.Merge(core.Style{FlexShrink: core.NoShrink, Color: core.ColorTextMuted}),
							},
							core.View{
								Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Gap: spaceXS},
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
								Style:       typeCaption.Merge(core.Style{TextAlign: core.TextAlignRight, Color: ui.ColorDown}),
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
								Style:       typeCaption.Merge(core.Style{TextAlign: core.TextAlignRight, Color: core.ColorSuccess}),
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
	clipCopy := c
	return core.Show{
		When: st.connected.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Gap: spaceXS},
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
								Style:       typeCaption.Merge(core.Style{Color: ui.ColorDown}),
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
								Style:       typeCaption.Merge(core.Style{Color: core.ColorSuccess}),
							}
						},
					},
				},
			}
		},
	}
}
