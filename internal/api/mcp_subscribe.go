package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"moorage/internal/engine"
	"moorage/internal/store"
)

// ---- resources/subscribe ----------------------------------------------------------------
//
// Streamable HTTP: initialize hands out Mcp-Session-Id, resources/subscribe remembers
// URIs in the session and GET /mcp streams notifications/resources/updated. The hub
// looks at the subscribed resources while a stream is open; nothing is pushed otherwise.

const (
	mcpMaxStreams  = 3  // per token
	mcpMaxSessions = 10 // per token, the oldest goes first
	mcpMaxSubs     = 50 // per session
	mcpSessionIdle = time.Hour
	mcpHeartbeat   = 25 * time.Second
	mcpQuiet       = 30 * time.Second // at most one notification per resource in this time
)

// mcpPoll is a variable for tests.
var mcpPoll = 10 * time.Second

type mcpSession struct {
	token   int64
	subs    map[string]bool
	used    time.Time
	streams int
}

type mcpSessions struct {
	mu   sync.Mutex
	m    map[string]*mcpSession
	stop chan struct{} // closed on shutdown
	once sync.Once
}

func newMCPSessions() *mcpSessions {
	return &mcpSessions{m: map[string]*mcpSession{}, stop: make(chan struct{})}
}

// CloseStreams ends the open MCP event streams so that the server can shut down.
func (s *Server) CloseStreams() { s.mcpSubs.once.Do(func() { close(s.mcpSubs.stop) }) }

func (ss *mcpSessions) open(token int64) string {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	var mine []string
	for id, v := range ss.m {
		switch {
		case v.streams == 0 && time.Since(v.used) > mcpSessionIdle:
			delete(ss.m, id)
		case v.token == token:
			mine = append(mine, id)
		}
	}
	slices.SortFunc(mine, func(a, b string) int { return ss.m[a].used.Compare(ss.m[b].used) })
	for len(mine) >= mcpMaxSessions {
		delete(ss.m, mine[0])
		mine = mine[1:]
	}
	id := rand.Text()
	ss.m[id] = &mcpSession{token: token, subs: map[string]bool{}, used: time.Now()}
	return id
}

// end forgets a session of this token; its stream closes on the next round.
func (ss *mcpSessions) end(id string, token int64) bool {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if ss.get(id, token) == nil {
		return false
	}
	delete(ss.m, id)
	return true
}

// get returns the session of this token; the caller holds mu.
func (ss *mcpSessions) get(id string, token int64) *mcpSession {
	if v := ss.m[id]; v != nil && v.token == token {
		v.used = time.Now()
		return v
	}
	return nil
}

func (s *Server) mcpSubscribe(ctx context.Context, tok store.MCPToken, session, uri string, on bool) error {
	ss := s.mcpSubs
	noSession := errors.New("no session: send the Mcp-Session-Id that initialize returned")
	ss.mu.Lock()
	known := ss.get(session, tok.ID) != nil
	ss.mu.Unlock()
	if !known {
		return noSession
	}
	if on {
		if _, err := s.mcpFingerprint(ctx, tok, uri); err != nil { // exists and is readable
			return err
		}
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	v := ss.get(session, tok.ID)
	if v == nil {
		return noSession
	}
	if !on {
		delete(v.subs, uri)
		return nil
	}
	if len(v.subs) >= mcpMaxSubs && !v.subs[uri] {
		return errors.New("too many subscriptions in this session")
	}
	v.subs[uri] = true
	return nil
}

// mcpFingerprint is what a subscriber is told about: the status of the stacks, their open
// incidents and the image updates on offer.
func (s *Server) mcpFingerprint(ctx context.Context, tok store.MCPToken, uri string) (string, error) {
	rest, ok := strings.CutPrefix(uri, "moorage://hosts/")
	if !ok {
		return "", errors.New("unknown resource")
	}
	hostID, stack, hasStack := strings.Cut(rest, "/stacks/")
	if !mcpAllowed(tok, hostID, stack, "read") {
		return "", errors.New("forbidden by MCP token ACL")
	}
	h, _, err := s.reg.Get(ctx, hostID)
	if err != nil {
		return "", err
	}
	list, err := h.ListStacks(ctx)
	if err != nil {
		return "", err
	}
	want := func(name string) bool {
		return (!hasStack || name == stack) && mcpAllowed(tok, hostID, name, "read")
	}
	var parts []string
	for _, st := range list {
		if want(st.Name) {
			parts = append(parts, "stack "+st.Name+" "+st.Status)
		}
	}
	if hasStack && len(parts) == 0 {
		return "", errors.New("unknown stack")
	}
	incidents, updates := s.mcpStackNews(ctx, hostID, want)
	for _, in := range incidents {
		parts = append(parts, fmt.Sprintf("incident %d", in.ID))
	}
	for _, u := range updates {
		parts = append(parts, "update "+u.Stack+" "+u.Service+" "+u.RemoteDigest+" "+u.NewerTag)
	}
	slices.Sort(parts)
	return strings.Join(parts, "\n"), nil
}

type mcpIncident struct {
	ID      int64     `json:"id"`
	Check   string    `json:"check"`
	Stack   string    `json:"stack"`
	Started time.Time `json:"startedAt"`
	Cause   string    `json:"cause"`
}

// mcpStackNews are the open incidents and available image updates of the wanted stacks.
func (s *Server) mcpStackNews(ctx context.Context, hostID string, want func(string) bool) ([]mcpIncident, []store.ImageCheckRow) {
	incidents := []mcpIncident{}
	if open, err := s.store.OpenIncidents(ctx); err == nil && len(open) > 0 {
		checks, _ := s.store.Checks(ctx)
		for _, c := range checks {
			if in, ok := open[c.ID]; ok && c.HostID == hostID && c.Stack != "" && want(c.Stack) {
				incidents = append(incidents, mcpIncident{ID: in.ID, Check: c.Name, Stack: c.Stack, Started: in.StartedAt, Cause: in.Cause})
			}
		}
	}
	updates := []store.ImageCheckRow{}
	if rows, err := s.store.ImageChecks(ctx, hostID, ""); err == nil {
		for _, r := range rows {
			if r.Status == engine.ImageUpdateAvailable && want(r.Stack) {
				updates = append(updates, r)
			}
		}
	}
	return incidents, updates
}

// mcpStream: GET /mcp. It re-checks the token on every round, so a revoked or expired
// one loses its stream.
func (s *Server) mcpStream(w http.ResponseWriter, r *http.Request, tok store.MCPToken, hash string) {
	ss, id := s.mcpSubs, r.Header.Get("Mcp-Session-Id")
	ss.mu.Lock()
	session := ss.get(id, tok.ID)
	streams := 0
	for _, v := range ss.m {
		if v.token == tok.ID {
			streams += v.streams
		}
	}
	if session != nil && streams < mcpMaxStreams {
		session.streams++
	}
	ss.mu.Unlock()
	switch {
	case session == nil:
		writeErr(w, http.StatusNotFound, "Unknown MCP session.")
		return
	case streams >= mcpMaxStreams:
		writeErr(w, http.StatusTooManyRequests, "Too many open streams for this token.")
		return
	}
	defer func() {
		ss.mu.Lock()
		session.streams--
		session.used = time.Now()
		ss.mu.Unlock()
	}()
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "Streaming is not supported.")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fl.Flush()

	ctx := r.Context()
	type seen struct {
		told, last string
		at         time.Time
	}
	known := map[string]*seen{}
	look := func() bool {
		cur, err := s.store.MCPTokenByHash(ctx, hash)
		on, _ := s.store.AddonEnabled(ctx, addonMCPServer)
		if err != nil || !on || (!cur.ExpiresAt.IsZero() && time.Now().After(cur.ExpiresAt)) {
			return false
		}
		ss.mu.Lock()
		subs := slices.Sorted(maps.Keys(session.subs))
		_, alive := ss.m[id]
		ss.mu.Unlock()
		for uri := range known {
			if !slices.Contains(subs, uri) {
				delete(known, uri)
			}
		}
		for _, uri := range subs {
			fp, err := s.mcpFingerprint(ctx, cur, uri)
			if err != nil {
				continue // the host is away: nothing to compare
			}
			k := known[uri]
			if k == nil {
				known[uri] = &seen{told: fp, last: fp}
				continue
			}
			// a new state has to hold for two rounds: flapping stays quiet
			stable := fp == k.last
			k.last = fp
			if !stable || fp == k.told || time.Since(k.at) < mcpQuiet {
				continue
			}
			k.told, k.at = fp, time.Now()
			b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/resources/updated", "params": map[string]string{"uri": uri}})
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", b)
			fl.Flush()
		}
		return alive
	}
	poll, beat := time.NewTicker(mcpPoll), time.NewTicker(mcpHeartbeat)
	defer poll.Stop()
	defer beat.Stop()
	for look() {
		for waiting := true; waiting; {
			select {
			case <-ctx.Done():
				return
			case <-ss.stop:
				return
			case <-beat.C:
				fmt.Fprint(w, ": keep-alive\n\n")
				fl.Flush()
			case <-poll.C:
				waiting = false
			}
		}
	}
}
