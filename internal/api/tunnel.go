package api

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"moorage/internal/store"
)

// ---- Cloudflare Tunnel connector (M21F) -------------------------------------------------
//
// cloudflared runs in the add-ons stack, in the proxy network, with the tunnel token as a
// secret in the add-ons .env (never in compose). The tunnel leads to the host's managed
// proxy (M21E), so domains stay in one place: in Cloudflare one public hostname
// *.example.com → https://reverse-proxy:443 (No TLS Verify) is enough. Making a domain
// public is the admin's explicit choice, recorded and audited. Tailscale Funnel stays off.

const (
	addonTunnel   = "cloudflared"
	tunnelImage   = "cloudflare/cloudflared:2024.12.2"
	tunnelEnvName = "TUNNEL_TOKEN"
)

func tunnelFragment() string {
	return `services:
  cloudflared:
    image: ` + tunnelImage + `
    restart: unless-stopped
    command: tunnel --no-autoupdate run
    environment:
      TUNNEL_TOKEN: "${TUNNEL_TOKEN}"
    networks:
      - ` + proxyNetwork + `
networks:
  ` + proxyNetwork + `:
    name: ` + proxyNetwork + `
`
}

// putTunnel: PUT /api/hosts/{host}/tunnel {token} (admin).
func (s *Server) putTunnel(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ctx, hostID, user := r.Context(), r.PathValue("host"), currentUser(r).Username
	c, set := s.loadProxy(ctx, hostID)
	if !set || c.Kind == "external" {
		writeErr(w, http.StatusConflict, "The tunnel leads to Moorage's reverse proxy: set up Caddy or Traefik on this host first.")
		return
	}
	prevEnv := ""
	if cur, err := h.GetStack(ctx, addonsStackName); err == nil {
		prevEnv = cur.Env
	}
	req.Token = strings.TrimSpace(req.Token)
	if req.Token == "" && !strings.Contains(prevEnv, tunnelEnvName+"=") {
		writeErr(w, http.StatusBadRequest, "Paste the tunnel token from Cloudflare (Zero Trust → Networks → Tunnels → your tunnel → Docker).")
		return
	}
	nextEnv := prevEnv
	if req.Token != "" {
		nextEnv = setEnvValues(prevEnv, map[string]string{tunnelEnvName: req.Token})
	}
	if err := s.deploySidecarToHost(ctx, h, hostID, addonTunnel, "Installed the Cloudflare tunnel", []byte(tunnelFragment()), nextEnv, true, user); err != nil {
		s.engErr(w, err)
		return
	}
	_ = s.store.UpsertInstalledAddon(ctx, store.InstalledAddon{ID: addonTunnel, HostID: hostID, Name: "Cloudflare Tunnel",
		Kind: "sidecar", Category: "Networking", Description: "Services without open ports, through the reverse proxy (M21F)",
		StackName: addonsStackName, Enabled: true, InstalledAt: time.Now(), ComposeFragment: tunnelFragment(), Source: "builtin"})
	c.Tunnel = true
	if err := s.saveProxy(ctx, hostID, c); err != nil {
		s.engErr(w, err)
		return
	}
	setAuditTarget(r, hostID)
	w.WriteHeader(http.StatusNoContent)
}

// deleteTunnel: DELETE /api/hosts/{host}/tunnel (admin). The token leaves the .env too.
func (s *Server) deleteTunnel(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	ctx, hostID, user := r.Context(), r.PathValue("host"), currentUser(r).Username
	if cur, err := h.GetStack(ctx, addonsStackName); err == nil {
		next, changed, err := removeAddonFromCompose(cur.Compose, addonTunnel)
		if err != nil {
			s.engErr(w, err)
			return
		}
		if changed {
			if err := h.Save(ctx, addonsStackName, next, dropEnvKey(cur.Env, tunnelEnvName), user, false); err != nil {
				s.engErr(w, err)
				return
			}
			if err := runAndWait(ctx, h, addonsStackName, "up", user); err != nil {
				s.engErr(w, err)
				return
			}
		}
	}
	_ = s.store.DeleteInstalledAddon(ctx, addonTunnel, hostID)
	if c, set := s.loadProxy(ctx, hostID); set {
		c.Tunnel, c.Public = false, nil
		_ = s.saveProxy(ctx, hostID, c)
	}
	setAuditTarget(r, hostID)
	w.WriteHeader(http.StatusNoContent)
}

// setTunnelPublic: POST /api/hosts/{host}/tunnel/public {domain, public, confirm} (admin).
// Marks a domain as reachable from the internet through the tunnel; confirm is the
// admin's answer to the warning.
func (s *Server) setTunnelPublic(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.hostOf(w, r, true); !ok {
		return
	}
	var req struct {
		Domain  string `json:"domain"`
		Public  bool   `json:"public"`
		Confirm bool   `json:"confirm"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ctx, hostID := r.Context(), r.PathValue("host")
	c, set := s.loadProxy(ctx, hostID)
	if !set || !c.Tunnel {
		writeErr(w, http.StatusConflict, "This host has no tunnel.")
		return
	}
	d := strings.ToLower(strings.TrimSpace(req.Domain))
	if !validDomain(d) {
		writeErr(w, http.StatusBadRequest, "Give the service's domain.")
		return
	}
	if req.Public && !req.Confirm {
		writeErr(w, http.StatusPreconditionRequired, d+" will be reachable by anyone on the internet. Confirm to go on.")
		return
	}
	c.Public = slices.DeleteFunc(c.Public, func(x string) bool { return x == d })
	if req.Public {
		c.Public = append(c.Public, d)
	}
	if err := s.saveProxy(ctx, hostID, c); err != nil {
		s.engErr(w, err)
		return
	}
	setAuditTarget(r, d)
	w.WriteHeader(http.StatusNoContent)
}

// dropEnvKey removes a key's line from a .env text.
func dropEnvKey(env, key string) string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(env, "\r\n", "\n"), "\n") {
		if k, _, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.TrimSpace(k) == key {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}
