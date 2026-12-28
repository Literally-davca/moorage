package api

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"moorage/internal/certcheck"
	"moorage/internal/engine"
	"moorage/internal/host"
)

// Certificate state of a proxy domain: ACME errors from the managed proxy's log plus a
// TLS handshake from the hub. Read-only; no proxy admin API, no new port.

type certState struct {
	Domain    string     `json:"domain"`
	State     string     `json:"state"` // ok | warn | error | unknown
	Issuer    string     `json:"issuer,omitempty"`
	NotAfter  *time.Time `json:"notAfter,omitempty"`
	Message   string     `json:"message,omitempty"`  // what the TLS check found
	LogError  string     `json:"logError,omitempty"` // newest ACME error line for the domain
	LogAt     string     `json:"logAt,omitempty"`
	CheckedAt time.Time  `json:"checkedAt"`
}

const (
	certCacheTTL  = 10 * time.Minute
	certLogTail   = 2000
	certLogMaxLen = 300
)

var (
	certCacheMu sync.Mutex
	certCache   = map[string]certState{}
)

// getProxyCert: GET /api/hosts/{host}/proxy/cert?domain=…[&fresh=1] – only domains the
// host's stacks use, so the hub never dials an address a viewer typed.
func (s *Server) getProxyCert(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, false)
	if !ok {
		return
	}
	ctx, hostID := r.Context(), r.PathValue("host")
	domain := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("domain")))
	known := false
	for _, d := range s.proxyDomains(ctx, h) {
		if strings.EqualFold(d.Domain, domain) {
			known = true
			break
		}
	}
	if !known {
		writeErr(w, http.StatusNotFound, "No service on this host uses that domain.")
		return
	}
	key := hostID + "|" + domain
	fresh := r.URL.Query().Get("fresh") == "1" && currentUser(r).Role == "admin"
	certCacheMu.Lock()
	c, hit := certCache[key]
	certCacheMu.Unlock()
	if hit && !fresh && time.Since(c.CheckedAt) < certCacheTTL {
		if viewerReq(r) {
			c.LogError = maskViewerText(c.LogError, nil)
			c.Message = maskViewerText(c.Message, nil)
		}
		writeJSON(w, http.StatusOK, c)
		return
	}
	cfg, set := s.loadProxy(ctx, hostID)
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res := certcheck.Check(cctx, domain, net.JoinHostPort(domain, "443"))
	c = certState{Domain: domain, State: res.State, Issuer: res.Issuer, NotAfter: res.NotAfter, Message: res.Message, CheckedAt: time.Now()}
	if set && cfg.Kind != "external" {
		if lq, ok := h.(host.LogQuerier); ok {
			msg, at := proxyLogError(cctx, lq, domain)
			c = mergeLogError(c, msg, at)
		}
	}
	certCacheMu.Lock()
	certCache[key] = c
	certCacheMu.Unlock()
	if viewerReq(r) {
		c.LogError = maskViewerText(c.LogError, nil)
		c.Message = maskViewerText(c.Message, nil)
	}
	writeJSON(w, http.StatusOK, c)
}

// proxyLogError returns the newest ACME/certificate error the managed proxy logged for domain.
func proxyLogError(ctx context.Context, lq host.LogQuerier, domain string) (string, string) {
	var msg, at string
	_ = lq.QueryLogs(ctx, engine.LogOptions{Stack: addonsStackName, Container: addonReverseProxy, Tail: certLogTail}, func(l engine.LogLine) {
		if isACMEError(l.Message, domain) {
			msg, at = l.Message, l.Time
		}
	})
	if len(msg) > certLogMaxLen {
		msg = msg[:certLogMaxLen] + "…"
	}
	return msg, at
}

// isACMEError: a Caddy or Traefik log line about failing to get a certificate for domain.
func isACMEError(line, domain string) bool {
	l := strings.ToLower(line)
	if !strings.Contains(l, strings.ToLower(domain)) && !strings.Contains(l, "*."+parentDomain(strings.ToLower(domain))) {
		return false
	}
	topic := strings.Contains(l, "acme") || strings.Contains(l, "certificate") || strings.Contains(l, "challenge")
	bad := strings.Contains(l, "error") || strings.Contains(l, "unable") || strings.Contains(l, "fail")
	return topic && bad
}

func parentDomain(d string) string {
	if i := strings.IndexByte(d, '.'); i > 0 {
		return d[i+1:]
	}
	return d
}

// mergeLogError adds a log error unless a valid certificate is served (a retry that later
// succeeded, or an old line).
func mergeLogError(c certState, msg, at string) certState {
	if msg == "" || c.State == "ok" {
		return c
	}
	c.LogError, c.LogAt = msg, at
	c.State = "error"
	return c
}
