//go:build !windows

package ui

import "github.com/nsgo-dev/nsgo/desktop"

func configurePreviewPanelWindow(_, _ *desktop.Window) bool { return false }

func afterPreviewPanelShow(_, _ *desktop.Window, _ bool) {}
