package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo/automation"
	"github.com/nsgo-dev/nsgo/core"

	"gopaste/internal/domain/clip"
)

// registerAutomationTools registers GoPaste's custom tools and resources for
// nsgo mcp. NSGo compiles automation registration into a no-op outside
// -automation and test builds (core/automationtool_off.go).
func (a *App) registerAutomationTools(cx *core.Scope) {
	if a == nil || cx == nil {
		return
	}

	_ = automation.Register(cx, automation.Tool{
		Name:        "show_panel",
		Description: "Show and focus the Main Panel without needing the global hotkey; optionally pin it on top so screenshots do not blur-hide.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"pin":{"type":"boolean","description":"keep Main Panel always on top while inspecting"}}}`),
		Handler: func(_ context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				Pin *bool `json:"pin"`
			}
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &in); err != nil {
					return nil, err
				}
			}
			if in.Pin != nil && a.alwaysOnTop != nil {
				a.alwaysOnTop.Set(*in.Pin)
			}
			a.showMainPanel()
			return map[string]any{
				"visible":     true,
				"alwaysOnTop": a.alwaysOnTop != nil && a.alwaysOnTop.GetUntracked(),
			}, nil
		},
	})

	_ = automation.Register(cx, automation.Tool{
		Name:        "hide_panel",
		Description: "Hide the Main Panel and Preview Panel.",
		InputSchema: json.RawMessage(`{"type":"object"}`),
		Handler: func(_ context.Context, _ json.RawMessage) (any, error) {
			a.hidePanels()
			return map[string]any{"visible": false}, nil
		},
	})

	_ = automation.Register(cx, automation.Tool{
		Name:        "open_settings",
		Description: "Open or focus the single-instance Settings window, or close it when close is true.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"close":{"type":"boolean","description":"close the Settings window instead of opening it"}}}`),
		Handler: func(_ context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				Close bool `json:"close"`
			}
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &in); err != nil {
					return nil, err
				}
			}
			if in.Close {
				if a.settings != nil && a.settings.window != nil && !a.settings.window.Closed() {
					a.settings.window.Close()
				}
			} else {
				a.OpenSettings()
			}
			return map[string]any{"open": a.settingsWindowOpen()}, nil
		},
	})

	_ = automation.Register(cx, automation.Tool{
		Name:        "open_preview",
		Description: "Show the Preview Panel for the selected Clip, or close it when close is true.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"close":{"type":"boolean","description":"close the Preview Panel instead of opening it"}}}`),
		Handler: func(_ context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				Close bool `json:"close"`
			}
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &in); err != nil {
					return nil, err
				}
			}
			if in.Close {
				a.closePreviewPanel()
			} else {
				a.openPreviewPanel()
			}
			return map[string]any{"open": a.previewOpen != nil && a.previewOpen.GetUntracked()}, nil
		},
	})

	_ = automation.Register(cx, automation.Tool{
		Name:        "set_filter",
		Description: "Filter Clip History by Clip Kind (empty string for All) and/or search query.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"kind":{"type":"string","enum":["","text","link","color","image","video","audio","file"]},"query":{"type":"string"}}}`),
		Handler: func(_ context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				Kind  *string `json:"kind"`
				Query *string `json:"query"`
			}
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &in); err != nil {
					return nil, err
				}
			}
			if in.Kind != nil {
				k := clip.Kind(*in.Kind)
				if k != "" && !slices.Contains(allKindOrder, k) {
					return nil, fmt.Errorf("invalid clip kind %q", *in.Kind)
				}
				a.kind.Set(k)
			}
			if in.Query != nil {
				a.query.Set(*in.Query)
			}
			a.refresh(false)
			return map[string]any{
				"kind":       string(a.kind.GetUntracked()),
				"query":      a.query.GetUntracked(),
				"count":      len(a.clips.GetUntracked()),
				"selectedID": a.selectedID.GetUntracked(),
			}, nil
		},
	})

	_ = automation.Register(cx, automation.Tool{
		Name:        "set_mode",
		Description: "Switch Main Panel between standard and minimal modes.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"mode":{"type":"string","enum":["standard","minimal"]}},"required":["mode"]}`),
		Handler: func(_ context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				Mode string `json:"mode"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			switch in.Mode {
			case "standard":
				a.setMinimalMode(false)
			case "minimal":
				a.setMinimalMode(true)
			default:
				return nil, fmt.Errorf("invalid mode %q: expected standard or minimal", in.Mode)
			}
			return map[string]any{
				"minimalMode":  a.isMinimalMode(),
				"panelVisible": a.anyMainPanelVisible(),
			}, nil
		},
	})

	_ = automation.RegisterResource(cx, automation.Resource{
		URI:         "app://state",
		Name:        "state",
		Description: "Current visibility and selection state of GoPaste panels.",
		MIMEType:    "application/json",
		Read: func(_ context.Context) (automation.ResourceContent, error) {
			data, err := json.Marshal(map[string]any{
				"panelVisible": a.anyMainPanelVisible(),
				"minimalMode":  a.isMinimalMode(),
				"alwaysOnTop":  a.alwaysOnTop != nil && a.alwaysOnTop.GetUntracked(),
				"previewOpen":  a.previewOpen != nil && a.previewOpen.GetUntracked(),
				"settingsOpen": a.settingsWindowOpen(),
				"kind":         string(a.kind.GetUntracked()),
				"query":        a.query.GetUntracked(),
				"clipCount":    len(a.clips.GetUntracked()),
				"selectedID":   a.selectedID.GetUntracked(),
			})
			if err != nil {
				return automation.ResourceContent{}, err
			}
			return automation.ResourceContent{Text: string(data)}, nil
		},
	})
}

func (a *App) settingsWindowOpen() bool {
	return a != nil && a.settings != nil && a.settings.window != nil && !a.settings.window.Closed()
}
