//go:build !windows

package ui

import "github.com/nsgo-dev/nsgo/desktop"

// TODO(nsgo#6653): Temporary no-op counterpart to backdrop_windows.go.
// Delete together with backdrop_windows.go and its call site in preview.go
// once GoPaste upgrades to an NSGo release containing PR #6653.
func refreshMainPanelBackdrop(_ *desktop.Window) {}

func focusMainPanelInPlace(_ *desktop.Window) bool { return false }
