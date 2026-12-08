package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"moorage/internal/engine"
	"moorage/internal/hamqtt"
	"moorage/internal/monitor"
	"moorage/internal/store"
)

const addonHomeAssistant = "home-assistant-mqtt"

func (s *Server) newHomeAssistantPublisher() *hamqtt.Publisher {
	p := &hamqtt.Publisher{
		Load:    s.loadHomeAssistant,
		Collect: s.collectHASnapshot,
		Save: func(ctx context.Context, l hamqtt.Last) {
			if s.store == nil {
				return
			}
			if b, err := json.Marshal(l); err == nil {
				_ = s.store.SetSetting(ctx, store.SettingHomeAssistantLast, string(b))
			}
		},
		Log:     s.log,
		Command: s.haCommand,
	}
	if s.store != nil {
		if raw, _ := s.store.GetSetting(context.Background(), store.SettingHomeAssistantLast); raw != "" {
			var l hamqtt.Last
			if json.Unmarshal([]byte(raw), &l) == nil {
				p.SetLast(l)
			}
		}
	}
	return p
}

// StartHomeAssistant runs the MQTT discovery publisher until ctx ends (never in demo mode).
func (s *Server) StartHomeAssistant(ctx context.Context) {
	if s.cfg.Demo || s.ha == nil || !s.haRunning.CompareAndSwap(false, true) {
		return
	}
	go s.ha.Run(ctx)
}

// KickHomeAssistant triggers an MQTT discovery/state publish cycle soon.
func (s *Server) KickHomeAssistant() {
	if s.ha != nil {
		s.ha.Kick("change")
	}
}

func (s *Server) haRemoveHost(hostID string) {
	if s.ha != nil && strings.TrimSpace(hostID) != "" {
		s.ha.RemoveHost(hostID)
	}
}

func (s *Server) haRemoveStack(hostID, stack string) {
	if s.ha != nil && strings.TrimSpace(hostID) != "" && strings.TrimSpace(stack) != "" {
		s.ha.RemoveStack(hostID, stack)
	}
}

func (s *Server) haRemoveCheck(id int64) {
	if s.ha != nil && id > 0 {
		s.ha.RemoveCheck(id)
	}
}

func (s *Server) savedHomeAssistant(ctx context.Context) (hamqtt.Config, error) {
	var c hamqtt.Config
	if s.store == nil {
		return c, nil
	}
	raw, err := s.store.GetSetting(ctx, store.SettingHomeAssistantJSON)
	if err != nil {
		return c, err
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return c, err
		}
	}
	if c.Prefix == "" {
		c.Prefix = hamqtt.DefaultPrefix
	}
	return c, nil
}

func (s *Server) loadHomeAssistant(ctx context.Context) (hamqtt.Config, bool, error) {
	if s.store == nil {
		return hamqtt.Config{}, false, errors.New("no store")
	}
	c, err := s.savedHomeAssistant(ctx)
	if err != nil {
		return c, false, err
	}
	on, err := s.store.AddonEnabled(ctx, addonHomeAssistant)
	return c, on, err
}

func (s *Server) collectHASnapshot(ctx context.Context) (hamqtt.Snapshot, error) {
	var snap hamqtt.Snapshot
	if s.reg == nil || s.store == nil {
		return snap, nil
	}
	imgRows, _ := s.store.ImageChecks(ctx, "", "")
	updatesByStack := map[string]bool{}
	updatesByHost := map[string]int{}
	for _, r := range imgRows {
		if r.Status == engine.ImageUpdateAvailable || r.Status == engine.ImagePulledNotApplied {
			key := r.HostID + "\x00" + r.Stack
			if !updatesByStack[key] {
				updatesByStack[key] = true
			}
			updatesByHost[r.HostID]++
		}
	}

	entries, _ := s.reg.List(ctx)
	hostNames := make(map[string]string, len(entries))
	for _, ent := range entries {
		hostNames[ent.ID] = ent.Name
		hs := hamqtt.HostSnap{
			ID:               ent.ID,
			Name:             ent.Name,
			Online:           ent.Connected,
			UpdatesAvailable: updatesByHost[ent.ID],
		}
		if ent.Connected {
			hctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			h, _, err := s.reg.Get(hctx, ent.ID)
			if err == nil {
				if info := h.Info(hctx); info.Resources != nil {
					hs.RAMPercent = info.Resources.MemUsedPct
					for _, d := range info.Resources.Disks {
						if d.Path == "/" {
							hs.DiskPercent = d.UsedPct
							break
						}
						if d.UsedPct > hs.DiskPercent {
							hs.DiskPercent = d.UsedPct
						}
					}
				}
				if stacks, err := h.ListStacks(hctx); err == nil {
					sort.Slice(stacks, func(i, j int) bool { return stacks[i].Name < stacks[j].Name })
					for _, sm := range stacks {
						state := stackRunState(sm)
						if state != "stopped" {
							hs.RunningStacks++
						}
						var cpu float64
						var ramBytes uint64
						if state != "stopped" {
							if stats, err := h.Stats(hctx, sm.Name); err == nil {
								for _, st := range stats {
									cpu += st.CPU
									ramBytes += st.MemUsed
								}
							}
						}
						hs.CPUPercent += cpu
						snap.Stacks = append(snap.Stacks, hamqtt.StackSnap{
							HostID:          ent.ID,
							HostName:        ent.Name,
							Name:            sm.Name,
							State:           state,
							Status:          sm.Status,
							UpdateAvailable: updatesByStack[ent.ID+"\x00"+sm.Name],
							CPUPercent:      cpu,
							RAMMB:           float64(ramBytes) / (1024 * 1024),
							Self:            sm.Self,
							ReadOnly:        ent.ReadOnly,
						})
					}
				}
			}
			cancel()
		}
		snap.Hosts = append(snap.Hosts, hs)
	}

	checks, err := s.store.Checks(ctx)
	if err == nil {
		for _, c := range checks {
			status := monitor.StatusUnknown
			if s.mon != nil {
				status = s.mon.State(c.ID).Status
			}
			snap.Checks = append(snap.Checks, hamqtt.CheckSnap{
				ID:       c.ID,
				Name:     c.Name,
				HostID:   c.HostID,
				HostName: hostNames[c.HostID],
				Stack:    c.Stack,
				Up:       status == monitor.StatusUp,
				Status:   status,
			})
		}
	}
	return snap, nil
}

func stackRunState(sm engine.StackSummary) string {
	switch {
	case sm.Running > 0 && sm.Total > 0 && sm.Running >= sm.Total:
		return "running"
	case sm.Status == "up" && sm.Total > 0:
		return "running"
	case sm.Running > 0:
		return "partial"
	default:
		return "stopped"
	}
}

type homeAssistantDTO struct {
	Enabled     bool   `json:"enabled"`
	Running     bool   `json:"running"`
	BrokerURL   string `json:"brokerUrl"`
	Username    string `json:"username"`
	PasswordSet bool   `json:"passwordSet"`
	Prefix      string `json:"prefix"`
	// Command buttons (opt-in). The secret topic segment is never sent.
	Commands        bool                         `json:"commands"`
	CommandStacks   []string                     `json:"commandStacks"`
	CommandActions  []string                     `json:"commandActions"`
	CommandApproval bool                         `json:"commandRequireApproval"`
	CommandSwitch   bool                         `json:"commandSwitch"`
	CommandRules    map[string]map[string]string `json:"commandRules"`
	Broker          string                       `json:"broker,omitempty"`
	Last            *hamqtt.Last                 `json:"last,omitempty"`
}

func (s *Server) getHomeAssistant(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, on, err := s.loadHomeAssistant(ctx)
	if err != nil {
		s.engErr(w, err)
		return
	}
	dto := homeAssistantDTO{
		Enabled:     on,
		Running:     s.haRunning.Load() && on && c.Configured(),
		BrokerURL:   c.BrokerURL,
		Username:    c.Username,
		PasswordSet: c.Password != "",
		Prefix:      c.Prefix,
		Broker:      c.Describe(),

		Commands:        c.Commands,
		CommandStacks:   append([]string{}, c.CommandStacks...),
		CommandActions:  c.CommandActions,
		CommandApproval: c.CommandApproval,
		CommandSwitch:   c.CommandSwitch,
		CommandRules:    c.CommandRules,
	}
	if dto.CommandActions == nil {
		dto.CommandActions = []string{"restart", "update"}
	}
	if dto.Prefix == "" {
		dto.Prefix = hamqtt.DefaultPrefix
	}
	if s.ha != nil {
		if l := s.ha.Last(); !l.At.IsZero() {
			dto.Last = &l
		}
	}
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) homeAssistantInput(w http.ResponseWriter, r *http.Request) (hamqtt.Config, bool) {
	var in hamqtt.Config
	if !readJSON(w, r, &in) {
		return in, false
	}
	saved, err := s.savedHomeAssistant(r.Context())
	if err != nil {
		s.engErr(w, err)
		return in, false
	}
	in.Merge(saved)
	in.CommandSecret = saved.CommandSecret // the secret is never taken from the client
	if err := in.Normalize(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return in, false
	}
	return in, true
}

func (s *Server) putHomeAssistant(w http.ResponseWriter, r *http.Request) {
	c, ok := s.homeAssistantInput(w, r)
	if !ok {
		return
	}
	if err := c.EnsureSecret(); err != nil {
		s.engErr(w, err)
		return
	}
	b, err := json.Marshal(c)
	if err != nil {
		s.engErr(w, err)
		return
	}
	if err := s.store.SetSetting(r.Context(), store.SettingHomeAssistantJSON, string(b)); err != nil {
		s.engErr(w, err)
		return
	}
	setAuditTarget(r, c.Describe())
	s.rejectStaleHAApprovals(r.Context(), c, currentUser(r).Username)
	s.KickHomeAssistant()
	s.getHomeAssistant(w, r)
}

func (s *Server) testHomeAssistant(w http.ResponseWriter, r *http.Request) {
	c, ok := s.homeAssistantInput(w, r)
	if !ok {
		return
	}
	setAuditTarget(r, c.Describe())
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := hamqtt.TestConnection(ctx, c); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "broker": c.Describe()})
}

func (s *Server) publishHomeAssistant(w http.ResponseWriter, r *http.Request) {
	c, on, err := s.loadHomeAssistant(r.Context())
	if err != nil {
		s.engErr(w, err)
		return
	}
	if !on || !c.Configured() {
		writeErr(w, http.StatusBadRequest, "Enable Home Assistant MQTT discovery and save a broker URL first.")
		return
	}
	setAuditTarget(r, c.Describe())
	l := s.ha.PublishNow(r.Context())
	if !l.OK {
		msg := l.Error
		if msg == "" {
			msg = "Failed to publish to MQTT broker."
		}
		writeErr(w, http.StatusBadGateway, fmt.Sprintf("%s", msg))
		return
	}
	writeJSON(w, http.StatusOK, l)
}
