package ui

import "github.com/nsgo-dev/nsgo/core"

// accessibilitySettingsURL opens macOS Privacy & Security → Accessibility settings.
const accessibilitySettingsURL = "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"

// notificationSettingsURL opens macOS System Settings → Notifications.
const notificationSettingsURL = "x-apple.systempreferences:com.apple.Notifications-Settings.extension"

// defaultHotKey returns GoPaste's default global hotkey for the given OS.
func defaultHotKey(os core.OS) string {
	if os == core.OSMacOS {
		return "ctrl+v"
	}
	return "alt+v"
}
