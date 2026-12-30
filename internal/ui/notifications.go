package ui

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/nsgo-dev/nsgo/core"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

const (
	notifIDPasteElevated        = "paste:elevated"
	notifIDPasteFocusRestore    = "paste:focus-restore"
	notifIDPasteFailed          = "paste:failed"
	notifIDAccessibilityMissing = "accessibility:missing"
	notifIDSyncConnected        = "sync:connected"
	notifIDSyncFailed           = "sync:failed"
	notifIDSyncAuthExpired      = "sync:auth-expired"
	notifIDFileActionFailed     = "file:action-failed"

	notifActionOpenSettings = "open-settings"
)

// initNotifications registers system notification permission, press, and action
// handlers, and asks for notification permission on first launch.
func (a *App) initNotifications(cx *core.Scope) {
	a.notificationPerm = core.NewSignal(cx, core.NotificationsNotAsked)
	cx.Effect(func() {
		cx.OnNotificationPress(func(id string) {
			switch {
			case strings.HasPrefix(id, "sync:"):
				a.OpenSettings()
			case id == notifIDAccessibilityMissing:
				a.OpenSettings()
			}
		})
		cx.OnNotificationAction(func(r core.NotificationResponse) {
			if r.NotificationID == notifIDAccessibilityMissing && r.ActionID == notifActionOpenSettings {
				a.openAccessibilityPermissionSettings(cx)
			}
		})
		askedAlready := false
		if a.settings != nil {
			cur := a.settings.prefs.GetUntracked()
			if cur.NotificationPermissionAsked {
				askedAlready = true
			} else {
				cur.NotificationPermissionAsked = true
				if err := a.persistSettings(cur); err == nil {
					a.settings.prefs.Set(cur)
				}
			}
		}
		if askedAlready {
			a.refreshNotificationPermission(cx)
		} else {
			cx.RequestNotificationPermission(func(p core.NotificationPermission) {
				a.notificationPerm.Set(p)
			})
		}
		a.refreshAccessibilityPermission(cx)
	})
}

func (a *App) refreshNotificationPermission(cx *core.Scope) {
	if cx == nil || a.notificationPerm == nil {
		return
	}
	cx.NotificationPermission(func(p core.NotificationPermission) {
		a.notificationPerm.Set(p)
	})
}

func (a *App) showNotification(n core.Notification) {
	if a.root == nil || n.ID == "" || n.Title == "" {
		return
	}
	if a.settings != nil && !a.settings.prefs.GetUntracked().IsNotificationsEnabled() {
		return
	}
	_ = a.root.ShowNotification(n, nil)
}

func (a *App) setNotificationsEnabled(cx *core.Scope, on bool) {
	if a.settings == nil {
		return
	}
	cur := a.settings.prefs.GetUntracked()
	cur.SetNotificationsEnabled(on)
	if err := a.persistSettings(cur); err != nil {
		return
	}
	a.settings.prefs.Set(cur)
	if !on {
		cx.CloseNotifications()
		return
	}
	cx.RequestNotificationPermission(func(p core.NotificationPermission) {
		if a.notificationPerm != nil {
			a.notificationPerm.Set(p)
		}
	})
}

func (a *App) openNotificationPermissionSettings(cx *core.Scope) {
	cx.OpenPermissionSettings(core.PermissionNotifications, func(opened bool) {
		if !opened {
			switch cx.Env().OS() {
			case core.OSWindows:
				cx.OpenURL("ms-settings:notifications", nil)
			case core.OSMacOS:
				cx.OpenURL(notificationSettingsURL, nil)
			}
		}
		cx.NotificationPermission(func(p core.NotificationPermission) {
			if a.notificationPerm != nil {
				a.notificationPerm.Set(p)
			}
		})
	})
}

func (a *App) openAccessibilityPermissionSettings(cx *core.Scope) {
	cx.OpenPermissionSettings(core.PermissionAccessibility, func(opened bool) {
		if !opened {
			cx.OpenURL(accessibilitySettingsURL, nil)
			return
		}
		a.refreshAccessibilityPermission(cx)
	})
}

func (a *App) refreshAccessibilityPermission(cx *core.Scope) {
	if cx == nil || cx.Env().OS() != core.OSMacOS || a.accessibilityDenied == nil {
		return
	}
	cx.PermissionStatus(core.PermissionAccessibility, func(s core.PermissionStatus) {
		a.accessibilityDenied.Set(!s.Allowed())
	})
}

func (a *App) notifyPasteElevated(cx *core.Scope) {
	a.showNotification(core.Notification{
		ID:    notifIDPasteElevated,
		Title: locales.NotificationPasteCopiedTitle(cx),
		Body:  locales.NotificationPasteElevatedBody(cx),
	})
}

func (a *App) notifyPasteFocusRestore(cx *core.Scope) {
	a.showNotification(core.Notification{
		ID:    notifIDPasteFocusRestore,
		Title: locales.NotificationPasteCopiedTitle(cx),
		Body:  locales.NotificationPasteFocusRestoreBody(cx),
	})
}

func (a *App) notifyPasteFailed(cx *core.Scope) {
	a.showNotification(core.Notification{
		ID:    notifIDPasteFailed,
		Title: locales.NotificationPasteFailedTitle(cx),
		Body:  locales.NotificationPasteFailedBody(cx),
	})
}

func (a *App) notifyAccessibilityMissing(cx *core.Scope) {
	if a.accessibilityDenied != nil {
		a.accessibilityDenied.Set(true)
	}
	a.showNotification(core.Notification{
		ID:    notifIDAccessibilityMissing,
		Title: locales.NotificationAccessibilityTitle(cx),
		Body:  locales.NotificationAccessibilityBody(cx),
		Actions: []core.NotificationAction{
			{ID: notifActionOpenSettings, Title: locales.NotificationActionOpenSettings(cx)},
		},
	})
}

func syncConnectFailureNotification(cx *core.Scope, err error) core.Notification {
	return core.Notification{
		ID:    notifIDSyncFailed,
		Title: locales.NotificationSyncFailedTitle(cx),
		Body:  syncConnectFailureBody(cx, err),
	}
}

func syncConnectFailureBody(cx *core.Scope, err error) string {
	var urlErr *url.Error
	var rlErr *clip.RateLimitError
	switch {
	case errors.Is(err, clip.ErrSyncMultiRepo):
		return locales.NotificationSyncFailedMultiRepo(cx)
	case errors.Is(err, clip.ErrSyncNoRepo):
		return locales.NotificationSyncFailedNoRepo(cx)
	case errors.Is(err, clip.ErrSyncUnauthorized):
		return locales.NotificationSyncFailedInvalidAuth(cx)
	case errors.As(err, &rlErr):
		return formatSyncError(cx, err)
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), errors.As(err, &urlErr):
		return locales.NotificationSyncFailedBody(cx)
	default:
		return locales.NotificationSyncFailedAccess(cx)
	}
}

func syncConnectedNotification(cx *core.Scope, repo string) core.Notification {
	return core.Notification{
		ID:    notifIDSyncConnected,
		Title: locales.NotificationSyncConnectedTitle(cx),
		Body:  locales.NotificationSyncConnectedBody(cx, repo),
	}
}

func syncAuthExpiredNotification(cx *core.Scope) core.Notification {
	return core.Notification{
		ID:    notifIDSyncAuthExpired,
		Title: locales.NotificationSyncAuthExpiredTitle(cx),
		Body:  locales.NotificationSyncAuthExpiredBody(cx),
	}
}
