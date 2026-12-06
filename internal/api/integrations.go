package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"math"
	"net/http"
	"strings"
	"time"

	"moorage/internal/engine"
	"moorage/internal/hamqtt"
	"moorage/internal/store"
)

// Widgets & external integrations summary (M23 item 17).
// Dedicated Widget token (`mwg_...`, stored as SHA-256 hash) can read ONLY
// GET /api/integrations/summary and has zero access to compose, .env or other API routes.
// The browser extension reads these fields too: add fields, never rename or repurpose them.

const widgetTokenPrefix = "mwg_"

type widgetSummaryTotals struct {
	HostsOnline      int `json:"hostsOnline"`
	HostsTotal       int `json:"hostsTotal"`
	StacksRunning    int `json:"stacksRunning"`
	StacksPartial    int `json:"stacksPartial"`
	StacksStopped    int `json:"stacksStopped"`
	StacksTotal      int `json:"stacksTotal"`
	UpdatesAvailable int `json:"updatesAvailable"`
	ChecksUp         int `json:"checksUp"`
	ChecksDown       int `json:"checksDown"`
	ChecksTotal      int `json:"checksTotal"`
}

type widgetSummaryHost struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	Online           bool    `json:"online"`
	CPUPercent       float64 `json:"cpuPercent"`
	RAMPercent       float64 `json:"ramPercent"`
	DiskPercent      float64 `json:"diskPercent"`
	RunningStacks    int     `json:"runningStacks"`
	UpdatesAvailable int     `json:"updatesAvailable"`
}

type widgetSummaryStack struct {
	HostID          string  `json:"hostId"`
	HostName        string  `json:"hostName"`
	Name            string  `json:"name"`
	State           string  `json:"state"`
	Status          string  `json:"status"` // up | degraded | down | stopped | inactive
	UpdateAvailable bool    `json:"updateAvailable"`
	CPUPercent      float64 `json:"cpuPercent"`
	RAMMB           float64 `json:"ramMb"`
	Self            bool    `json:"self"`
	ReadOnly        bool    `json:"readOnly"`
}

type widgetSummaryCheck struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	HostID   string `json:"hostId,omitempty"`
	HostName string `json:"hostName,omitempty"`
	Stack    string `json:"stack,omitempty"`
	Status   string `json:"status"` // up | down
	// up | down | pending | paused | silenced | maintenance | unknown
	MonitorStatus string `json:"monitorStatus"`
}

type widgetSummaryUpdate struct {
	HostID     string `json:"hostId"`
	Stack      string `json:"stack"`
	Service    string `json:"service"`
	Ref        string `json:"ref"`
	NewerTag   string `json:"newerTag,omitempty"`
	NewerMajor string `json:"newerMajor,omitempty"`
}

type widgetSummaryMetrics struct {
	AvgCPUPercent float64 `json:"avgCpuPercent"`
	AvgRAMPercent float64 `json:"avgRamPercent"`
	MaxDiskPct    float64 `json:"maxDiskPercent"`
}

type widgetSummaryResponse struct {
	GeneratedAt string                `json:"generatedAt"`
	Summary     widgetSummaryTotals   `json:"summary"`
	Hosts       []widgetSummaryHost   `json:"hosts"`
	Stacks      []widgetSummaryStack  `json:"stacks"`
	Checks      []widgetSummaryCheck  `json:"checks"`
	Updates     []widgetSummaryUpdate `json:"updates"`
	Metrics     widgetSummaryMetrics  `json:"metrics"`
}

func hashWidgetToken(plain string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(plain)))
	return hex.EncodeToString(sum[:])
}

func (s *Server) validWidgetToken(ctx context.Context, presented string) bool {
	if s.store == nil {
		return false
	}
	wantHex, err := s.store.GetSetting(ctx, store.SettingWidgetTokenHash)
	if err != nil || len(wantHex) != 64 {
		return false
	}
	gotHex := hashWidgetToken(presented)
	return subtle.ConstantTimeCompare([]byte(gotHex), []byte(wantHex)) == 1
}

// GET /api/settings/widget-token (admin)
func (s *Server) getWidgetToken(w http.ResponseWriter, r *http.Request) {
	hash, err := s.store.GetSetting(r.Context(), store.SettingWidgetTokenHash)
	if err != nil {
		s.engErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"configured": hash != ""})
}

// POST /api/settings/widget-token (admin) – generates or rotates the narrow Widget token.
func (s *Server) generateWidgetToken(w http.ResponseWriter, r *http.Request) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		s.engErr(w, err)
		return
	}
	plain := widgetTokenPrefix + hex.EncodeToString(b)
	if err := s.store.SetSetting(r.Context(), store.SettingWidgetTokenHash, hashWidgetToken(plain)); err != nil {
		s.engErr(w, err)
		return
	}
	setAuditTarget(r, "widget-token")
	writeJSON(w, http.StatusOK, map[string]any{"token": plain, "configured": true})
}

// DELETE /api/settings/widget-token (admin)
func (s *Server) revokeWidgetToken(w http.ResponseWriter, r *http.Request) {
	if err := s.store.SetSetting(r.Context(), store.SettingWidgetTokenHash, ""); err != nil {
		s.engErr(w, err)
		return
	}
	setAuditTarget(r, "widget-token")
	w.WriteHeader(http.StatusNoContent)
}

// handleIntegrationsSummary authenticates with the Bearer Widget token (never accepted
// elsewhere), an admin API token (browser extension) or an admin session (live preview
// in Settings -> Integrations).
func (s *Server) handleIntegrationsSummary(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if authHdr := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(authHdr), "bearer ") {
		tok := strings.TrimSpace(authHdr[len("bearer "):])
		if s.validWidgetToken(r.Context(), tok) {
			s.serveIntegrationsSummary(w, r)
			return
		}
		if strings.HasPrefix(tok, widgetTokenPrefix) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="moorage widget"`)
			writeErr(w, http.StatusUnauthorized, "Invalid or revoked widget token.")
			return
		}
	}
	// s.user, not s.admin: admin routes refuse read and deploy scoped tokens.
	s.user(func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r).Role != "admin" {
			writeErr(w, http.StatusForbidden, "Only admins can do this.")
			return
		}
		s.serveIntegrationsSummary(w, r)
	}).ServeHTTP(w, r)
}

func (s *Server) serveIntegrationsSummary(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	snap, err := s.collectHASnapshot(ctx)
	if err != nil {
		s.engErr(w, err)
		return
	}
	out := widgetSummaryResponse{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Hosts:       make([]widgetSummaryHost, 0, len(snap.Hosts)),
		Stacks:      make([]widgetSummaryStack, 0, len(snap.Stacks)),
		Checks:      make([]widgetSummaryCheck, 0, len(snap.Checks)),
		Updates:     []widgetSummaryUpdate{},
	}

	var cpuSum, ramSum float64
	var onlineCount int
	for _, h := range snap.Hosts {
		out.Summary.HostsTotal++
		if h.Online {
			out.Summary.HostsOnline++
			onlineCount++
			cpuSum += h.CPUPercent
			ramSum += h.RAMPercent
			if h.DiskPercent > out.Metrics.MaxDiskPct {
				out.Metrics.MaxDiskPct = roundPct1(h.DiskPercent)
			}
		}
		out.Hosts = append(out.Hosts, widgetSummaryHost{
			ID:               h.ID,
			Name:             h.Name,
			Online:           h.Online,
			CPUPercent:       roundPct1(h.CPUPercent),
			RAMPercent:       roundPct1(h.RAMPercent),
			DiskPercent:      roundPct1(h.DiskPercent),
			RunningStacks:    h.RunningStacks,
			UpdatesAvailable: h.UpdatesAvailable,
		})
	}
	if onlineCount > 0 {
		out.Metrics.AvgCPUPercent = roundPct1(cpuSum / float64(onlineCount))
		out.Metrics.AvgRAMPercent = roundPct1(ramSum / float64(onlineCount))
	}

	for _, st := range snap.Stacks {
		out.Summary.StacksTotal++
		switch st.State {
		case "running":
			out.Summary.StacksRunning++
		case "partial":
			out.Summary.StacksPartial++
		default:
			out.Summary.StacksStopped++
		}
		out.Stacks = append(out.Stacks, widgetSummaryStack{
			HostID:          st.HostID,
			HostName:        st.HostName,
			Name:            st.Name,
			State:           st.State,
			Status:          st.Status,
			UpdateAvailable: st.UpdateAvailable,
			CPUPercent:      roundPct1(st.CPUPercent),
			RAMMB:           roundPct1(st.RAMMB),
			Self:            st.Self,
			ReadOnly:        st.ReadOnly,
		})
	}

	for _, ch := range snap.Checks {
		out.Summary.ChecksTotal++
		st := "down"
		if ch.Up {
			out.Summary.ChecksUp++
			st = "up"
		} else {
			out.Summary.ChecksDown++
		}
		out.Checks = append(out.Checks, widgetSummaryCheck{
			ID:            ch.ID,
			Name:          ch.Name,
			HostID:        ch.HostID,
			HostName:      ch.HostName,
			Stack:         ch.Stack,
			Status:        st,
			MonitorStatus: ch.Status,
		})
	}

	if s.store != nil {
		if rows, err := s.store.ImageChecks(ctx, "", ""); err == nil {
			for _, u := range rows {
				if u.Status == engine.ImageUpdateAvailable || u.Status == engine.ImagePulledNotApplied {
					out.Updates = append(out.Updates, widgetSummaryUpdate{
						HostID:     u.HostID,
						Stack:      u.Stack,
						Service:    u.Service,
						Ref:        u.Ref,
						NewerTag:   u.NewerTag,
						NewerMajor: u.NewerMajor,
					})
				}
			}
		}
	}
	out.Summary.UpdatesAvailable = len(out.Updates)
	writeJSON(w, http.StatusOK, out)
}

func roundPct1(v float64) float64 {
	return math.Round(v*10) / 10
}

// Keep unused-import guard clean; hamqtt.SanitizeID aligns host/stack identifiers if needed.
var _ = hamqtt.SanitizeID
