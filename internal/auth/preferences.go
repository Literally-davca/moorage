package auth

import (
	"encoding/json"
	"strings"
)

// StackOverviewLayout stores the user's customized Stack Overview section placement (M22).
type StackOverviewLayout struct {
	Left   []string `json:"left"`
	Right  []string `json:"right"`
	Hidden []string `json:"hidden"`
}

// UserPreferences stores per-user UX mode, editor defaults, and manual add-on overrides.
type UserPreferences struct {
	Mode            string          `json:"mode,omitempty"` // "" | "beginner" | "advanced" | "custom"
	OnboardingDone  bool            `json:"onboardingDone"`
	ComposeView     string          `json:"composeView,omitempty"` // "form" | "yaml-comments" | "yaml-clean"
	EnvView         string          `json:"envView,omitempty"`     // "vars" | "raw"
	LinterShowTips  bool            `json:"linterShowTips"`
	NewStackDefault string          `json:"newStackDefault,omitempty"` // "templates" | "blank"
	GuidesMode      string          `json:"guidesMode,omitempty"`      // "extended" | "compact"
	ConfirmActions  string          `json:"confirmActions,omitempty"`  // "all" | "destructive"
	ManualOverrides map[string]bool `json:"manualOverrides,omitempty"`
	// M19F: dependency graph view, "compact" (default), "detailed" or "list" (text chains).
	DepsView string `json:"depsView,omitempty"`
	// M21D: stacks on Home as "tiles" (default) or "list".
	HomeView string `json:"homeView,omitempty"`
	// M22: customized Stack Overview column layout.
	StackOverview *StackOverviewLayout `json:"stackOverview,omitempty"`
}

// PresetPreferences returns the built-in defaults for "beginner" or "advanced".
func PresetPreferences(mode string) UserPreferences {
	if mode == "beginner" {
		return UserPreferences{
			Mode:            "beginner",
			OnboardingDone:  true,
			ComposeView:     "form",
			EnvView:         "vars",
			LinterShowTips:  true,
			NewStackDefault: "templates",
			GuidesMode:      "extended",
			ConfirmActions:  "all",
		}
	}
	return UserPreferences{
		Mode:            "advanced",
		OnboardingDone:  true,
		ComposeView:     "yaml-comments",
		EnvView:         "raw",
		LinterShowTips:  false,
		NewStackDefault: "blank",
		GuidesMode:      "compact",
		ConfirmActions:  "destructive",
	}
}

// ParsePreferences decodes stored JSON; empty string yields OnboardingDone=false with advanced-compatible defaults.
func ParsePreferences(raw string) *UserPreferences {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return &UserPreferences{OnboardingDone: false}
	}
	var p UserPreferences
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return &UserPreferences{OnboardingDone: false}
	}
	n := p.Normalize()
	return &n
}

// Normalize validates enum fields and automatically detects "custom" when fields diverge from the named preset.
func (p UserPreferences) Normalize() UserPreferences {
	switch p.Mode {
	case "beginner", "advanced", "custom":
	default:
		p.Mode = ""
	}
	if p.Mode == "beginner" || p.Mode == "advanced" {
		// If none of the individual fields are set, fill them from the preset.
		if p.ComposeView == "" && p.EnvView == "" && p.NewStackDefault == "" && p.GuidesMode == "" && p.ConfirmActions == "" {
			preset := PresetPreferences(p.Mode)
			preset.OnboardingDone = p.OnboardingDone
			preset.ManualOverrides = cleanOverrides(p.ManualOverrides)
			preset.DepsView = p.DepsView
			if p.HomeView == "list" {
				preset.HomeView = p.HomeView
			}
			preset.StackOverview = cleanStackOverview(p.StackOverview)
			return preset
		}
	}
	switch p.ComposeView {
	case "form", "yaml-comments", "yaml-clean":
	default:
		p.ComposeView = "yaml-comments"
	}
	switch p.EnvView {
	case "vars", "raw":
	default:
		p.EnvView = "vars"
	}
	switch p.NewStackDefault {
	case "templates", "blank":
	default:
		p.NewStackDefault = "templates"
	}
	switch p.GuidesMode {
	case "extended", "compact":
	default:
		p.GuidesMode = "extended"
	}
	switch p.ConfirmActions {
	case "all", "destructive":
	default:
		p.ConfirmActions = "destructive"
	}
	if p.DepsView != "compact" && p.DepsView != "detailed" && p.DepsView != "list" {
		p.DepsView = ""
	}
	if p.HomeView != "list" {
		p.HomeView = ""
	}
	p.ManualOverrides = cleanOverrides(p.ManualOverrides)
	p.StackOverview = cleanStackOverview(p.StackOverview)
	if p.Mode == "" && p.OnboardingDone {
		p.Mode = "custom"
	}
	return p
}

var (
	defaultOverviewLeft   = []string{"attention", "services", "activity"}
	defaultOverviewRight  = []string{"resources", "checks", "setup"}
	defaultOverviewHidden = []string{"data", "deps"}
	overviewDefaultCol    = map[string]string{
		"attention": "left",
		"services":  "left",
		"activity":  "left",
		"resources": "right",
		"checks":    "right",
		"setup":     "right",
		"data":      "hidden",
		"deps":      "hidden",
	}
)

func cleanStackOverview(in *StackOverviewLayout) *StackOverviewLayout {
	if in == nil {
		return nil
	}
	out := &StackOverviewLayout{
		Left:   []string{},
		Right:  []string{},
		Hidden: []string{},
	}
	seen := map[string]bool{}
	filter := func(src []string, dst *[]string) {
		for _, id := range src {
			if _, ok := overviewDefaultCol[id]; !ok || seen[id] {
				continue
			}
			seen[id] = true
			*dst = append(*dst, id)
		}
	}
	filter(in.Left, &out.Left)
	filter(in.Right, &out.Right)
	filter(in.Hidden, &out.Hidden)

	all := make([]string, 0, len(defaultOverviewLeft)+len(defaultOverviewRight)+len(defaultOverviewHidden))
	all = append(all, defaultOverviewLeft...)
	all = append(all, defaultOverviewRight...)
	all = append(all, defaultOverviewHidden...)

	if in.Hidden == nil {
		for _, id := range all {
			if !seen[id] {
				seen[id] = true
				out.Hidden = append(out.Hidden, id)
			}
		}
	} else {
		for _, id := range all {
			if seen[id] {
				continue
			}
			seen[id] = true
			switch overviewDefaultCol[id] {
			case "left":
				out.Left = append(out.Left, id)
			case "right":
				out.Right = append(out.Right, id)
			default:
				out.Hidden = append(out.Hidden, id)
			}
		}
	}
	return out
}

func cleanOverrides(in map[string]bool) map[string]bool {
	if len(in) == 0 {
		return nil
	}
	out := map[string]bool{}
	for k, v := range in {
		k = strings.TrimSpace(k)
		if k != "" && v {
			out[k] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
