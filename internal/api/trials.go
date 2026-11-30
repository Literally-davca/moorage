package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"moorage/internal/engine"
	"moorage/internal/host"
	"moorage/internal/lint"
	"moorage/internal/notify"
	"moorage/internal/store"
)

// ---- trying a stack (M21J) -------------------------------------------------------------
//
// Try creates a stack with a memory and CPU limit (marked lines in compose.yaml) and an end
// time. Home shows what it uses; Keep makes it a normal stack, Remove takes it down with
// its volumes and deletes it. When the time runs out the stack is only stopped and an
// alert goes out: data is never deleted on its own. A trial isn't backed up.

type trialRequest struct {
	MemLimit string `json:"memLimit"` // compose mem_limit, default 1g
	CPUs     string `json:"cpus"`     // default 1
	Hours    int    `json:"hours"`    // default 24
}

var memLimitRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?[kKmMgG]?[bB]?$`)

func (t *trialRequest) defaults() error {
	if t.MemLimit == "" {
		t.MemLimit = "1g"
	}
	if t.CPUs == "" {
		t.CPUs = "1"
	}
	if t.Hours == 0 {
		t.Hours = 24
	}
	if !memLimitRe.MatchString(t.MemLimit) {
		return errors.New("Memory limit: a size like 512m or 2g.")
	}
	if c, err := strconv.ParseFloat(t.CPUs, 64); err != nil || c < 0.1 || c > 256 {
		return errors.New("CPU limit: a number of cores like 0.5 or 2.")
	}
	if t.Hours < 1 || t.Hours > 24*30 {
		return errors.New("Trial time: 1 hour to 30 days.")
	}
	return nil
}

// apply checks the request and writes the limits into compose.
func (t *trialRequest) apply(compose string) (string, error) {
	if err := t.defaults(); err != nil {
		return "", err
	}
	return lint.SetTrialLimits(compose, t.MemLimit, t.CPUs)
}

// startTrial records the trial and starts the new stack.
func (s *Server) startTrial(r *http.Request, h host.Host, name string, t trialRequest) (engine.OpInfo, error) {
	now := time.Now().UTC()
	hostID := r.PathValue("host")
	if err := s.store.SaveTrial(r.Context(), store.Trial{HostID: hostID, Stack: name, StartedAt: now,
		ExpiresAt: now.Add(time.Duration(t.Hours) * time.Hour), MemLimit: t.MemLimit, CPUs: t.CPUs, CreatedBy: currentUser(r).Username}); err != nil {
		return engine.OpInfo{}, err
	}
	op, err := h.RunAction(r.Context(), name, "up", currentUser(r).Username)
	if err != nil {
		return op, err
	}
	s.watchOp(h, hostID, name, "up", op.ID)
	return op, nil
}

// trialSet: the stacks of a host being tried.
func (s *Server) trialSet(ctx context.Context, hostID string) map[string]bool {
	out := map[string]bool{}
	all, _ := s.store.Trials(ctx)
	for _, t := range all {
		if t.HostID == hostID {
			out[t.Stack] = true
		}
	}
	return out
}

type trialDTO struct {
	store.Trial
	HostName string  `json:"hostName"`
	MemNow   int64   `json:"memNow"`
	MemMax   int64   `json:"memMax"`
	CPUMax   float64 `json:"cpuMax"`
}

// listTrials: GET /api/trials – every trial with its use so far (from the 5-minute
// samples, M21I).
func (s *Server) listTrials(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	all, err := s.store.Trials(ctx)
	if err != nil {
		s.engErr(w, err)
		return
	}
	names := map[string]string{}
	if s.reg != nil {
		entries, _ := s.reg.List(ctx)
		for _, e := range entries {
			names[e.ID] = e.Name
		}
	}
	out := []trialDTO{}
	for _, t := range all {
		d := trialDTO{Trial: t, HostName: names[t.HostID]}
		d.MemMax, d.CPUMax, _ = s.store.StackMemoryMax(ctx, t.HostID, t.Stack, t.StartedAt)
		if pts, err := s.store.MetricSeries(ctx, t.HostID, t.Stack, time.Now().Add(-15*time.Minute), time.Minute); err == nil && len(pts) > 0 {
			d.MemNow = pts[len(pts)-1].Mem
		}
		out = append(out, d)
	}
	writeJSON(w, http.StatusOK, out)
}

// keepTrial: POST /api/hosts/{host}/trials/{name}/keep – the limits come out of
// compose.yaml and the stack is redeployed as a normal one.
func (s *Server) keepTrial(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	ctx, name, user := r.Context(), r.PathValue("name"), currentUser(r).Username
	t, found, err := s.store.TrialOf(ctx, r.PathValue("host"), name)
	if err != nil || !found {
		writeErr(w, http.StatusNotFound, "This stack isn't being tried.")
		return
	}
	st, err := h.GetStack(ctx, name)
	if err != nil {
		s.engErr(w, err)
		return
	}
	if err := h.Save(ctx, name, lint.RemoveTrialLimits(st.Compose), st.Env, user, false); err != nil {
		s.engErr(w, err)
		return
	}
	_ = s.store.DeleteTrial(ctx, t.HostID, name)
	s.stackEvent(r, name, "edit", "kept after the trial: limits removed")
	setAuditStack(r, name)
	op, err := h.RunAction(ctx, name, "up", user)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"deployError": err.Error()})
		return
	}
	s.watchOp(h, t.HostID, name, "up", op.ID)
	writeJSON(w, http.StatusOK, map[string]any{"op": op})
}

// removeTrial: POST /api/hosts/{host}/trials/{name}/remove – down with volumes, then the
// stack folder goes (one confirmation in the UI). The version history keeps the files.
func (s *Server) removeTrial(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	ctx, name, user, hostID := r.Context(), r.PathValue("name"), currentUser(r).Username, r.PathValue("host")
	if _, found, err := s.store.TrialOf(ctx, hostID, name); err != nil || !found {
		writeErr(w, http.StatusNotFound, "This stack isn't being tried.")
		return
	}
	op, err := h.RunAction(ctx, name, "down-volumes", user)
	if err != nil {
		s.engErr(w, err)
		return
	}
	setAuditStack(r, name)
	go func() {
		bg, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		var opErr string
		_ = h.FollowOp(bg, op.ID, func(ev host.OpEvent) error {
			if ev.Done {
				opErr = ev.Error
			}
			return nil
		})
		if opErr != "" {
			s.log.Warn("trial remove: down failed, the stack stays", "host", hostID, "stack", name, "err", opErr)
			return
		}
		if err := h.Delete(bg, name, user); err != nil {
			s.log.Warn("trial remove: delete failed", "host", hostID, "stack", name, "err", err)
			return
		}
		_ = s.store.DeleteTrial(bg, hostID, name)
		_ = s.store.DeleteStackMetrics(bg, hostID, name)
		s.haRemoveStack(hostID, name)
		s.log.Info("trial stack removed", "host", hostID, "stack", name, "user", user)
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"op": op})
}

// expireTrials stops trials whose time ran out (runs with the 5-minute sampler).
func (s *Server) expireTrials(ctx context.Context, now time.Time) {
	all, err := s.store.Trials(ctx)
	if err != nil || s.reg == nil {
		return
	}
	for _, t := range all {
		if t.Stopped || now.Before(t.ExpiresAt) {
			continue
		}
		h, e, err := s.reg.Get(ctx, t.HostID)
		if err != nil {
			continue // offline host: tried again in 5 minutes
		}
		if _, err := h.RunAction(ctx, t.Stack, "stop", "moorage"); err != nil && !errors.Is(err, engine.ErrNotFound) {
			s.log.Warn("trial: stop failed", "host", t.HostID, "stack", t.Stack, "err", err)
			continue
		}
		t.Stopped = true
		_ = s.store.SaveTrial(ctx, t)
		s.log.Info("trial time ran out, stack stopped", "host", t.HostID, "stack", t.Stack)
		s.notifyEvent(ctx, notify.EventTrial, notify.Message{
			Status: "down", Event: notify.EventTrial, HostID: t.HostID, Host: e.Name, Stack: t.Stack,
			Title: fmt.Sprintf("Trial of %s ended", t.Stack),
			Text:  "The trial time ran out, so Moorage stopped the stack. Its data stays: Keep it or Remove it on Home.",
			URL:   s.stackLink(t.HostID, t.Stack),
		})
	}
}
