package api

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"moorage/internal/store"
)

// navSectionState is the one-line state shown next to a Settings section in the side list
// (M21D). Tone "" is neutral; only "warn" and "bad" are coloured as problems.
type navSectionState struct {
	Note string `json:"note"`
	Tone string `json:"tone,omitempty"`
}

// settingsStates reads only SQLite and memory, like the rest of the nav summary.
// Hosts are left to the UI, which already has their connection state.
func (s *Server) settingsStates(ctx context.Context) map[string]navSectionState {
	out := map[string]navSectionState{}

	pub := s.effectivePublicURL(ctx)
	switch diags := s.buildDiagnostics(ctx, pub); {
	case pub == "":
		out["general"] = navSectionState{"Public URL not set", "warn"}
	case len(diags) == 1:
		out["general"] = navSectionState{diags[0].Title, "warn"}
	case len(diags) > 1:
		out["general"] = navSectionState{fmt.Sprintf("%d warnings", len(diags)), "warn"}
	}

	if st := s.getOIDC().Status(); st.Configured && st.LastError != "" {
		out["users"] = navSectionState{"SSO error", "bad"}
	} else if st.Configured {
		out["users"] = navSectionState{"SSO on", "ok"}
	} else if n, err := s.store.CountActiveUsers(ctx); err == nil && n > 0 {
		out["users"] = navSectionState{fmt.Sprint(n, " ", plural(n, "user", "users")), ""}
	}

	if chans, err := s.store.Channels(ctx); err == nil {
		on := 0
		for _, c := range chans {
			if c.Enabled {
				on++
			}
		}
		if on == 0 {
			// only a problem when checks exist whose alerts would go nowhere
			tone := ""
			if checks, err := s.store.Checks(ctx); err == nil && len(checks) > 0 {
				tone = "warn"
			}
			out["notifications"] = navSectionState{"No channels", tone}
		} else {
			out["notifications"] = navSectionState{fmt.Sprint(on, " ", plural(on, "channel", "channels")), "ok"}
		}
	}

	cfg, _ := s.effectiveRemoteBackup(ctx)
	var last *remoteBackupLastStatus
	if raw, _ := s.store.GetSetting(ctx, store.SettingBackupLastStatus); raw != "" {
		var st remoteBackupLastStatus
		if json.Unmarshal([]byte(raw), &st) == nil {
			last = &st
		}
	}
	out["backups"] = backupState(cfg.Enabled && cfg.Provider != "off", last, time.Now())

	if vars, err := s.store.ListSharedVars(ctx); err == nil && len(vars) > 0 {
		out["shared-vars"] = navSectionState{fmt.Sprint(len(vars)), ""}
	}
	if src, err := s.store.TemplateSources(ctx); err == nil && len(src) > 0 {
		out["templates"] = navSectionState{fmt.Sprint(len(src)), ""}
	}
	return out
}

// backupState: a scheduled remote backup runs daily, so one older than two days means the
// schedule stopped (Moorage was down at the time, or the target refuses it).
func backupState(enabled bool, last *remoteBackupLastStatus, now time.Time) navSectionState {
	if !enabled {
		return navSectionState{"Remote off", ""}
	}
	if last == nil {
		return navSectionState{"Never ran", "warn"}
	}
	if !last.OK {
		return navSectionState{"Last run failed", "bad"}
	}
	age := now.Sub(last.At)
	tone := "ok"
	if age > 48*time.Hour {
		tone = "warn"
	}
	return navSectionState{ago(age), tone}
}

func ago(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%d d ago", int(d.Hours()/24))
	}
}
