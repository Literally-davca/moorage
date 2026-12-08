package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"moorage/internal/hamqtt"
	"moorage/internal/host"
	"moorage/internal/notify"
	"moorage/internal/store"
)

const (
	haActor       = "mqtt:home-assistant"
	haApprovalTTL = 15 * time.Minute
)

func (s *Server) haAudit(actor, action, hostID, stack string, err error) {
	if s.store == nil {
		return
	}
	out := store.AuditOK
	if err != nil {
		out = store.AuditFailed
	}
	_ = s.store.Audit(context.Background(), store.AuditEntry{
		At: time.Now(), Actor: actor, Action: action, HostID: hostID, Stack: stack, Target: stack, Outcome: out,
	})
}

// haCommand handles a pressed Home Assistant button or switch. hamqtt has already checked
// the topic, the secret, the allowlist and the press rate; this adds what only the hub
// knows, and queues the command when it needs an admin.
func (s *Server) haCommand(ctx context.Context, hostID, stack, action string) error {
	var cfg hamqtt.Config
	if s.store != nil {
		var err error
		if cfg, err = s.savedHomeAssistant(ctx); err != nil {
			return err
		}
	}
	if _, approval := cfg.Rule(hostID+"/"+stack, action); !approval {
		err := s.runHACommand(ctx, hostID, stack, action)
		s.haAudit(haActor, "mqtt.stack_"+action, hostID, stack, err)
		return err
	}
	if _, err := s.haTarget(ctx, hostID, stack); err != nil {
		s.haAudit(haActor, "mqtt.stack_"+action, hostID, stack, err)
		return err
	}
	s.expireHAApprovals(ctx)
	now := time.Now()
	created, err := s.store.QueueHAApproval(ctx, store.HAApproval{HostID: hostID, Stack: stack, Action: action, Created: now, Expires: now.Add(haApprovalTTL)})
	if err != nil {
		return err
	}
	if created {
		s.haAudit(haActor, "mqtt.command_queued", hostID, stack, nil)
		url := s.effectivePublicURL(ctx)
		if url != "" {
			url += "/#/settings/addons"
		}
		msg := notify.Message{Status: "warn", HostID: hostID, Stack: stack, URL: url,
			Title: fmt.Sprintf("Home Assistant asks to %s %s", action, stack),
			Text:  "Approve or reject it within 15 minutes in Settings > Add-ons > Home Assistant."}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			s.notifyEvent(ctx, notify.EventChecks, msg)
		}()
	}
	return hamqtt.ErrPendingApproval
}

// haTarget is the host of a stack Home Assistant may control right now.
func (s *Server) haTarget(ctx context.Context, hostID, stack string) (host.Host, error) {
	if s.reg == nil {
		return nil, errors.New("no hosts")
	}
	h, he, err := s.reg.Get(ctx, hostID)
	if err != nil {
		return nil, err
	}
	if he.ReadOnly {
		return nil, errors.New("the host is read-only")
	}
	st, err := h.GetStack(ctx, stack)
	if err != nil {
		return nil, err
	}
	if st.Self {
		return nil, errors.New("Moorage's own stack can't be controlled from Home Assistant")
	}
	if st.Busy {
		return nil, errors.New("the stack is busy")
	}
	return h, nil
}

func (s *Server) runHACommand(ctx context.Context, hostID, stack, action string) error {
	h, err := s.haTarget(ctx, hostID, stack)
	if err != nil {
		return err
	}
	switch action {
	case "restart", "stop":
		_, err = h.RunAction(ctx, stack, action, "home-assistant")
		return err
	case "start":
		_, err = h.RunAction(ctx, stack, "up", "home-assistant") // as Start in the web UI
		return err
	case "update":
		if s.upd == nil {
			return errors.New("updates are not available")
		}
		rec, err := s.upd.RunUpdate(ctx, hostID, stack, "home-assistant")
		if err != nil {
			return err
		}
		if rec.Result != store.UpdateOK {
			return fmt.Errorf("update finished with %s", rec.Result)
		}
		return nil
	}
	return fmt.Errorf("unknown action %q", action)
}

// ---- approvals ---------------------------------------------------------------

func (s *Server) expireHAApprovals(ctx context.Context) {
	expired, err := s.store.ExpireHAApprovals(ctx, time.Now())
	if err != nil {
		s.log.Warn("expire approvals", "err", err)
	}
	for _, a := range expired {
		s.haAudit(haActor, "mqtt.command_expired", a.HostID, a.Stack, nil)
	}
}

func (s *Server) pendingHAApprovals(ctx context.Context) ([]store.HAApproval, error) {
	s.expireHAApprovals(ctx)
	return s.store.PendingHAApprovals(ctx, time.Now())
}

func (s *Server) listHAApprovals(w http.ResponseWriter, r *http.Request) {
	list, err := s.pendingHAApprovals(r.Context())
	if err != nil {
		s.engErr(w, err)
		return
	}
	if list == nil {
		list = []store.HAApproval{} // the UI reads .length, so never null
	}
	writeJSON(w, http.StatusOK, list)
}

// rejectStaleHAApprovals drops requests the current settings would no longer ask about.
func (s *Server) rejectStaleHAApprovals(ctx context.Context, cfg hamqtt.Config, by string) {
	list, err := s.pendingHAApprovals(ctx)
	if err != nil {
		return
	}
	for _, a := range list {
		if allowed, approval := cfg.Rule(a.HostID+"/"+a.Stack, a.Action); !allowed || !approval {
			if _, ok, _ := s.store.DecideHAApproval(ctx, a.ID, "rejected", by, time.Now()); ok {
				s.publishHAResult(cfg, a, errors.New("rejected: the settings changed"))
			}
		}
	}
}

func (s *Server) publishHAResult(cfg hamqtt.Config, a store.HAApproval, err error) {
	if s.ha != nil {
		s.ha.PublishResult(cfg.Prefix, a.HostID, a.Stack, a.Action, err)
	}
}

func (s *Server) decideHAApproval(w http.ResponseWriter, r *http.Request) {
	approve := strings.HasSuffix(r.URL.Path, "/approve")
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Bad request.")
		return
	}
	ctx := r.Context()
	cfg, on, err := s.loadHomeAssistant(ctx)
	if err != nil {
		s.engErr(w, err)
		return
	}
	s.expireHAApprovals(ctx)
	status := map[bool]string{true: "approved", false: "rejected"}[approve]
	user := currentUser(r).Username
	a, ok, err := s.store.DecideHAApproval(ctx, id, status, user, time.Now())
	if err != nil {
		s.engErr(w, err)
		return
	}
	if !ok {
		writeErr(w, http.StatusConflict, "That request expired or was already decided.")
		return
	}
	setAuditTarget(r, a.Stack+" "+a.Action)
	if !approve {
		s.publishHAResult(cfg, a, errors.New("rejected"))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if allowed, _ := cfg.Rule(a.HostID+"/"+a.Stack, a.Action); !on || !allowed {
		err = errors.New("Home Assistant may no longer do that to this stack")
	} else {
		_, err = s.haTarget(ctx, a.HostID, a.Stack)
	}
	if err != nil {
		s.haAudit(user, "mqtt.stack_"+a.Action, a.HostID, a.Stack, err)
		s.publishHAResult(cfg, a, err)
		writeErr(w, http.StatusConflict, "Not run: "+err.Error()+".")
		return
	}
	go func() { // an update can take minutes
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		err := s.runHACommand(ctx, a.HostID, a.Stack, a.Action)
		s.haAudit(user, "mqtt.stack_"+a.Action, a.HostID, a.Stack, err)
		s.publishHAResult(cfg, a, err)
		s.KickHomeAssistant()
	}()
	w.WriteHeader(http.StatusAccepted)
}
