package api

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"moorage/internal/monitor"
	"moorage/internal/store"
)

// Heartbeat URLs are public: the secret in the path is the only credential. They are served
// before the session, CSRF and access-log layers, so the token is never logged.

var pushIPRate = &mcpLimiter{hits: map[string][]time.Time{}}

const pushBodyLimit = 1 << 20

// pushPath splits /api/push/push_…[/action]; the other /api/push/ paths are Web Push.
func pushPath(path string) (token, action string, ok bool) {
	rest, found := strings.CutPrefix(path, "/api/push/")
	if !found || !strings.HasPrefix(rest, "push_") {
		return "", "", false
	}
	token, action, _ = strings.Cut(rest, "/")
	return token, action, true
}

func (s *Server) handlePushPing(w http.ResponseWriter, r *http.Request, token, action string) {
	w.Header().Set("Cache-Control", "no-store")
	if s.cfg.Demo {
		writeErr(w, http.StatusForbidden, demoRefusal)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost && r.Method != http.MethodHead {
		writeErr(w, http.StatusMethodNotAllowed, "Use GET or POST.")
		return
	}
	if !pushIPRate.allow(clientIP(r), 300) {
		writeErr(w, http.StatusTooManyRequests, "Too many requests.")
		return
	}
	c, err := s.store.CheckByPushToken(r.Context(), token)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusServiceUnavailable, "Try again later.")
		return
	}
	if err != nil || !c.Enabled {
		writeErr(w, http.StatusNotFound, "Unknown push URL.")
		return
	}
	ping, ok := readPing(w, r, action)
	if !ok {
		writeErr(w, http.StatusNotFound, "Unknown push URL.")
		return
	}
	if err := s.mon.Ping(r.Context(), c, ping, time.Now()); errors.Is(err, monitor.ErrPingRate) {
		writeErr(w, http.StatusTooManyRequests, "Too many requests.")
		return
	} else if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "Try again later.")
		return
	}
	s.status.Invalidate()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// readPing understands Uptime Kuma's status/msg/ping parameters and the /start, /fail and
// /<exit code> suffixes. Any other POST body is kept as the job's output.
func readPing(w http.ResponseWriter, r *http.Request, action string) (monitor.Ping, bool) {
	var p monitor.Ping
	params := r.URL.Query()
	if r.Method == http.MethodPost {
		raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, pushBodyLimit)) // an oversized body is cut
		ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		fields := url.Values{}
		switch ct {
		case "application/x-www-form-urlencoded":
			fields, _ = url.ParseQuery(string(raw))
		case "application/json":
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil {
				for k, v := range m {
					switch v := v.(type) {
					case string:
						fields.Set(k, v)
					case float64:
						fields.Set(k, strconv.FormatFloat(v, 'f', -1, 64))
					}
				}
			}
		}
		if fields.Has("status") || fields.Has("msg") || fields.Has("ping") {
			for k := range fields {
				params.Set(k, fields.Get(k))
			}
		} else {
			p.Body = string(raw)
		}
	}
	p.Msg = params.Get("msg")
	p.Down = strings.EqualFold(params.Get("status"), "down")
	if n, err := strconv.Atoi(params.Get("ping")); err == nil && n > 0 {
		p.PingMS = min(n, 3_600_000)
	}
	switch action {
	case "":
	case "start":
		p.Start = true
	case "fail":
		p.Down = true
	default:
		code, err := strconv.Atoi(action)
		if err != nil || code < 0 || code > 255 {
			return p, false
		}
		p.Down = code != 0
		if p.Msg == "" && p.Down {
			p.Msg = "Exit code " + action + "."
		}
	}
	return p, true
}

// pushDTO is shown to admins only: it holds the secret and the job's output.
type pushDTO struct {
	URL      string    `json:"url"`
	LastPing time.Time `json:"lastPing,omitzero"`
	Output   string    `json:"output,omitempty"`
}

func (s *Server) pushInfo(r *http.Request, c store.Check) *pushDTO {
	// Signed-in admins only: an API token that may merely read must not learn how to fake pings.
	if c.Kind != monitor.KindPush || currentUser(r).Role != "admin" || r.Header.Get("Authorization") != "" {
		return nil
	}
	p, err := s.store.PushState(r.Context(), c.ID)
	if err != nil {
		return nil
	}
	// without a configured public URL the UI prefixes its own origin
	return &pushDTO{URL: s.effectivePublicURL(r.Context()) + "/api/push/" + p.Token, LastPing: p.Last, Output: p.Body}
}

// rotatePushToken: the old URL stops working at once.
func (s *Server) rotatePushToken(w http.ResponseWriter, r *http.Request) {
	id := checkID(r)
	if err := s.store.SetPushToken(r.Context(), id, store.NewPushToken()); err != nil {
		writeErr(w, http.StatusNotFound, "Check not found.")
		return
	}
	s.log.Info("push token rotated", "check", id, "user", currentUser(r).Username)
	c, err := s.store.CheckByID(r.Context(), id)
	if err != nil {
		s.engErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.pushInfo(r, c))
}
