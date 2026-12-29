//go:build !windows

package ui

import "github.com/nsgo-dev/nsgo/desktop"

// TODO(nsgo#6653): Verified still required on NSGo v0.8.0. Temporary no-op
// counterpart to backdrop_windows.go. Delete together with backdrop_windows.go
// and its call sites once an NSGo release contains PR #6653 and fixes
// panelPixels().
func isWin32Window(_ *desktop.Window) bool { return false }

func configureMainPanelWindow(_ *desktop.Window) {}

func refreshMainPanelBackdrop(_ *desktop.Window) {}

func focusMainPanelInPlace(_ *desktop.Window) bool { return false }

func raiseMainPanelTopmost(_ *desktop.Window) {}
