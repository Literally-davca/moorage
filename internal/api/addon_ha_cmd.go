package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"moorage/internal/store"
)

// haCommand runs a pressed Home Assistant button (Restart or Update images). hamqtt has
// already checked the topic, the secret, the allowlist and the press rate; this adds what
// only the hub knows: the host is writable, the stack isn't Moorage itself and isn't busy.
// Every press lands in the audit log, whatever its outcome.
func (s *Server) haCommand(ctx context.Context, hostID, stack, action string) (err error) {
	defer func() {
		if s.store == nil {
			return
		}
		out := store.AuditOK
		if err != nil {
			out = store.AuditFailed
		}
		_ = s.store.Audit(context.Background(), store.AuditEntry{
			At:      time.Now(),
			Actor:   "mqtt:home-assistant",
			Action:  "mqtt.stack_" + action,
			HostID:  hostID,
			Stack:   stack,
			Target:  stack,
			Outcome: out,
		})
	}()
	if s.reg == nil {
		return errors.New("no hosts")
	}
	h, he, err := s.reg.Get(ctx, hostID)
	if err != nil {
		return err
	}
	if he.ReadOnly {
		return errors.New("the host is read-only")
	}
	st, err := h.GetStack(ctx, stack)
	if err != nil {
		return err
	}
	if st.Self {
		return errors.New("Moorage's own stack can't be controlled from Home Assistant")
	}
	if st.Busy {
		return errors.New("the stack is busy")
	}
	switch action {
	case "restart":
		_, err = h.RunAction(ctx, stack, "restart", "home-assistant")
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
