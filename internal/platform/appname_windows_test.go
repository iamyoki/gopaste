//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveAppName(t *testing.T) {
	if got := ResolveAppName(`C:\Program Files\Google\Chrome\Application\chrome.exe`, "Google Chrome"); got != "Google Chrome" {
		t.Fatalf("expected non-generic fallback unchanged, got %q", got)
	}
	if got := ResolveAppName("Microsoft.WindowsTerminal_8wekyb3d8bbwe!App", "Electron"); got != "Electron" {
		t.Fatalf("expected non-path AUMID unchanged, got %q", got)
	}
	if got := ResolveAppName(`C:\nonexistent\MyCoolApp.exe`, "Electron"); got != "MyCoolApp" {
		t.Fatalf("expected filename fallback for missing exe, got %q", got)
	}

	localAppData := os.Getenv("LOCALAPPDATA")
	ghPath := filepath.Join(localAppData, "GitHubDesktop", "GitHubDesktop.exe")
	if _, err := os.Stat(ghPath); err == nil {
		if got := ResolveAppName(ghPath, "Electron"); got != "GitHub Desktop" {
			t.Fatalf("expected GitHubDesktop.exe to resolve to %q, got %q", "GitHub Desktop", got)
		}
	}
}
