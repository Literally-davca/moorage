package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/mail"
	"slices"
	"sort"
	"strings"
	"time"

	"moorage/internal/host"
	"moorage/internal/store"
)

// ---- reverse proxy add-on, domain and TLS in one field (M21E) ---------------------------
//
// Per host: a managed Caddy (caddy-docker-proxy) or Traefik in the add-ons stack, or
// External (the user's own proxy: Moorage only writes labels in its style). One managed
// proxy per host, since only one program can hold 80/443. A domain on a service writes
// proxy labels and joins it to the proxy network (diff first, saved as a version).
// Certificates: HTTP-01 by default; DNS-01 (dnsProviders) for Traefik (Caddy's
// common image has no DNS module, so DNS-01 isn't offered there – M21E open question).

const (
	addonReverseProxy = "reverse-proxy"
	proxyNetwork      = "moorage-proxy"
	proxyResolver     = "le"
)

// dnsProviders: the lego environment variables of each DNS-01 provider.
var dnsProviders = map[string]struct {
	required []string
	optional map[string]string // name -> default
}{
	"cloudflare": {required: []string{"CF_DNS_API_TOKEN"}},
	"desec":      {required: []string{"DESEC_TOKEN"}},
	"hetzner":    {required: []string{"HETZNER_API_TOKEN"}},
	"route53": {required: []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"},
		optional: map[string]string{"AWS_REGION": "us-east-1", "AWS_HOSTED_ZONE_ID": ""}},
}

func (c proxyConfig) dnsProvider() string {
	if c.DNSProvider == "" {
		return "cloudflare" // set up before there was a choice
	}
	return c.DNSProvider
}

func envHasValue(env, name string) bool {
	for _, l := range strings.Split(env, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if ok && strings.TrimSpace(k) == name && strings.Trim(strings.TrimSpace(v), `"'`) != "" {
			return true
		}
	}
	return false
}

type proxyConfig struct {
	Kind        string   `json:"kind"`                  // caddy | traefik | external
	Style       string   `json:"style,omitempty"`       // external only: caddy | traefik labels
	Network     string   `json:"network,omitempty"`     // external only: the network the proxy is in
	Email       string   `json:"email,omitempty"`       // ACME account e-mail
	Challenge   string   `json:"challenge"`             // http | dns
	DNSProvider string   `json:"dnsProvider,omitempty"` // dnsProviders, "" = cloudflare
	DNSSet      bool     `json:"dnsTokenSet,omitempty"`
	Tunnel      bool     `json:"tunnel,omitempty"`        // M21F: cloudflared runs on this host
	Public      []string `json:"publicDomains,omitempty"` // M21F: domains the admin marked public via the tunnel
}

func (c proxyConfig) style() string {
	if c.Kind == "external" {
		return c.Style
	}
	return c.Kind
}

func (c proxyConfig) network() string {
	if c.Kind == "external" && c.Network != "" {
		return c.Network
	}
	return proxyNetwork
}

func (c proxyConfig) resolver() string {
	if c.Kind == "traefik" {
		return proxyResolver
	}
	return "" // Caddy picks certificates itself; an external Traefik's resolver isn't known
}

func proxyKey(hostID string) string { return "proxy:" + hostID }

func (s *Server) loadProxy(ctx context.Context, hostID string) (proxyConfig, bool) {
	raw, _ := s.store.GetSetting(ctx, proxyKey(hostID))
	if raw == "" {
		return proxyConfig{}, false
	}
	var c proxyConfig
	return c, json.Unmarshal([]byte(raw), &c) == nil && c.Kind != ""
}

func (s *Server) saveProxy(ctx context.Context, hostID string, c proxyConfig) error {
	b, _ := json.Marshal(c)
	return s.store.SetSetting(ctx, proxyKey(hostID), string(b))
}

// proxyFragment is the add-on's part of the add-ons stack.
func proxyFragment(c proxyConfig) string {
	if c.Kind == "caddy" {
		email := ""
		if c.Email != "" {
			email = "\n    labels:\n      caddy.email: \"${PROXY_ACME_EMAIL}\""
		}
		return `services:
  reverse-proxy:
    image: lucaslorentz/caddy-docker-proxy:2.9
    restart: unless-stopped
    ports:
      - "80:80"
      - "443:443"
      - "443:443/udp"
    environment:
      CADDY_INGRESS_NETWORKS: ` + proxyNetwork + `
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - caddy-data:/data
    networks:
      - ` + proxyNetwork + email + `
networks:
  ` + proxyNetwork + `:
    name: ` + proxyNetwork + `
volumes:
  caddy-data:
`
	}
	challenge := "      - --certificatesresolvers.le.acme.httpchallenge.entrypoint=web\n"
	env := ""
	if c.Challenge == "dns" {
		p := dnsProviders[c.dnsProvider()]
		challenge = "      - --certificatesresolvers.le.acme.dnschallenge.provider=" + c.dnsProvider() + "\n"
		env = "    environment:\n"
		for _, v := range p.required {
			env += "      " + v + ": \"${" + v + "}\"\n"
		}
		for _, v := range slices.Sorted(maps.Keys(p.optional)) {
			env += "      " + v + ": \"${" + v + ":-" + p.optional[v] + "}\"\n"
		}
	}
	// before 3.6 Traefik speaks Docker API 1.24, which Docker Engine 29 refuses
	return `services:
  reverse-proxy:
    image: traefik:v3.6
    restart: unless-stopped
    command:
      - --providers.docker=true
      - --providers.docker.exposedbydefault=false
      - --providers.docker.network=` + proxyNetwork + `
      - --entrypoints.web.address=:80
      - --entrypoints.web.http.redirections.entrypoint.to=websecure
      - --entrypoints.websecure.address=:443
      - --certificatesresolvers.le.acme.email=${PROXY_ACME_EMAIL}
      - --certificatesresolvers.le.acme.storage=/letsencrypt/acme.json
` + challenge + env + `    ports:
      - "80:80"
      - "443:443"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - traefik-acme:/letsencrypt
    networks:
      - ` + proxyNetwork + `
networks:
  ` + proxyNetwork + `:
    name: ` + proxyNetwork + `
volumes:
  traefik-acme:
`
}

// setEnvValues sets keys in a .env text, replacing their lines or appending them.
func setEnvValues(env string, kv map[string]string) string {
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(env, "\r\n", "\n"), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	done := map[string]bool{}
	for i, l := range lines {
		k, _, ok := strings.Cut(strings.TrimSpace(l), "=")
		if v, want := kv[strings.TrimSpace(k)]; ok && want {
			lines[i] = formatEnvAssignment(strings.TrimSpace(k), v)
			done[strings.TrimSpace(k)] = true
		}
	}
	keys := make([]string, 0, len(kv))
	for k := range kv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !done[k] {
			lines = append(lines, formatEnvAssignment(k, kv[k]))
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

type proxyDomain struct {
	Stack   string `json:"stack"`
	Service string `json:"service"`
	Domain  string `json:"domain"`
	Public  bool   `json:"public,omitempty"`
}

// proxyDomains lists the services with a Moorage domain on a host.
func (s *Server) proxyDomains(ctx context.Context, h host.Host) []proxyDomain {
	out := []proxyDomain{}
	stacks, err := h.ListStacks(ctx)
	if err != nil {
		return out
	}
	for _, st := range stacks {
		if !st.Managed {
			continue
		}
		full, err := h.GetStack(ctx, st.Name)
		if err != nil || !strings.Contains(full.Compose, domainLabel) {
			continue
		}
		for svc, d := range composeDomains(full.Compose) {
			out = append(out, proxyDomain{Stack: st.Name, Service: svc, Domain: d})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Domain < out[j].Domain })
	return out
}

// getProxy: GET /api/hosts/{host}/proxy – the host's proxy, whether 80/443 are free and
// the domains in use.
func (s *Server) getProxy(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, false)
	if !ok {
		return
	}
	ctx, hostID := r.Context(), r.PathValue("host")
	c, set := s.loadProxy(ctx, hostID)
	taken := []string{}
	if !set || c.Kind == "external" {
		for _, p := range s.runningPorts(ctx, hostID, h, addonsStackName) {
			if (p.Port == 80 || p.Port == 443) && p.Proto != "udp" && !p.Reserved {
				taken = append(taken, fmt.Sprintf("%d (%s)", p.Port, p.Owner))
			}
		}
	}
	for i := range c.Public {
		c.Public[i] = strings.ToLower(c.Public[i])
	}
	doms := s.proxyDomains(ctx, h)
	for i := range doms {
		for _, p := range c.Public {
			if p == doms[i].Domain {
				doms[i].Public = true
			}
		}
	}
	if viewerReq(r) {
		c.Email = maskAddressField(c.Email)
		for i := range doms {
			if isInternalHost(doms[i].Domain) {
				doms[i].Domain = viewerMask
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"configured": set, "config": c, "portsTaken": taken, "domains": doms})
}

type putProxyReq struct {
	proxyConfig
	DNS map[string]string `json:"dns,omitempty"` // variable name -> value, empty keeps the stored one
}

// putProxy: PUT /api/hosts/{host}/proxy (admin) – install or change the proxy.
func (s *Server) putProxy(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	var req putProxyReq
	if !readJSON(w, r, &req) {
		return
	}
	ctx, hostID, user := r.Context(), r.PathValue("host"), currentUser(r).Username
	c := req.proxyConfig
	prev, had := s.loadProxy(ctx, hostID)
	c.Tunnel, c.Public = prev.Tunnel, prev.Public // set by the tunnel endpoints only
	switch c.Kind {
	case "caddy", "traefik":
	case "external":
		if c.Style != "caddy" && c.Style != "traefik" {
			writeErr(w, http.StatusBadRequest, "Pick the label style of your proxy: Caddy or Traefik.")
			return
		}
		if c.Network == "" || !dockerNameRe.MatchString(c.Network) {
			writeErr(w, http.StatusBadRequest, "Name the Docker network your proxy is in.")
			return
		}
	default:
		writeErr(w, http.StatusBadRequest, "Pick Caddy, Traefik or External.")
		return
	}
	if c.Challenge == "" {
		c.Challenge = "http"
	}
	if c.Challenge == "dns" && c.Kind != "traefik" {
		writeErr(w, http.StatusBadRequest, "DNS challenge works with the managed Traefik (Caddy's image has no DNS module).")
		return
	}
	if c.Email != "" {
		if _, err := mail.ParseAddress(c.Email); err != nil {
			writeErr(w, http.StatusBadRequest, "The ACME e-mail isn't valid.")
			return
		}
	}
	if c.Kind == "external" {
		if had && prev.Kind != "external" {
			if err := s.removeProxyAddon(ctx, h, hostID, user); err != nil {
				s.engErr(w, err)
				return
			}
		}
		if err := s.saveProxy(ctx, hostID, c); err != nil {
			s.engErr(w, err)
			return
		}
		setAuditTarget(r, hostID)
		writeJSON(w, http.StatusOK, map[string]any{"config": c})
		return
	}
	// a managed proxy needs 80 and 443 (its own, when changing, don't count)
	for _, p := range s.runningPorts(ctx, hostID, h, addonsStackName) {
		if (p.Port == 80 || p.Port == 443) && p.Proto != "udp" && !p.Reserved {
			writeErr(w, http.StatusConflict, fmt.Sprintf("Port %d is in use by %s. Stop it, or pick External to keep your own proxy.", p.Port, p.Owner))
			return
		}
	}
	prevEnv := ""
	if cur, err := h.GetStack(ctx, addonsStackName); err == nil {
		prevEnv = cur.Env
	}
	kv := map[string]string{"PROXY_ACME_EMAIL": c.Email}
	if c.Challenge == "dns" {
		prov, ok := dnsProviders[c.dnsProvider()]
		if !ok {
			writeErr(w, http.StatusBadRequest, "Unknown DNS provider.")
			return
		}
		// only the provider's own variables reach .env
		for _, name := range append(slices.Collect(maps.Keys(prov.optional)), prov.required...) {
			v := strings.TrimSpace(req.DNS[name])
			if strings.ContainsAny(v, "\r\n") {
				writeErr(w, http.StatusBadRequest, name+" must be one line.")
				return
			}
			if v != "" {
				kv[name] = v
			}
		}
		for _, name := range prov.required {
			if kv[name] == "" && !envHasValue(prevEnv, name) {
				writeErr(w, http.StatusBadRequest, "The DNS challenge needs "+name+".")
				return
			}
		}
		c.DNSSet = true
	}
	nextEnv := setEnvValues(prevEnv, kv)
	if err := s.deploySidecarToHost(ctx, h, hostID, addonReverseProxy, "Installed the reverse proxy ("+c.Kind+")",
		[]byte(proxyFragment(c)), nextEnv, true, user); err != nil {
		s.engErr(w, err)
		return
	}
	_ = s.store.UpsertInstalledAddon(ctx, store.InstalledAddon{ID: addonReverseProxy, HostID: hostID, Name: "Reverse proxy (" + c.Kind + ")",
		Kind: "sidecar", Category: "Networking", Description: "Domains and TLS for services (M21E)", StackName: addonsStackName,
		Enabled: true, InstalledAt: time.Now(), ComposeFragment: proxyFragment(c), Source: "builtin"})
	if err := s.saveProxy(ctx, hostID, c); err != nil {
		s.engErr(w, err)
		return
	}
	setAuditTarget(r, hostID)
	writeJSON(w, http.StatusOK, map[string]any{"config": c})
}

// deleteProxy: DELETE /api/hosts/{host}/proxy (admin). Labels in the stacks stay; the UI
// lists the domains that stop working first.
func (s *Server) deleteProxy(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	ctx, hostID := r.Context(), r.PathValue("host")
	c, set := s.loadProxy(ctx, hostID)
	if !set {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if c.Tunnel {
		writeErr(w, http.StatusConflict, "Remove the tunnel first: it leads to this proxy.")
		return
	}
	if c.Kind != "external" {
		if err := s.removeProxyAddon(ctx, h, hostID, currentUser(r).Username); err != nil {
			s.engErr(w, err)
			return
		}
	}
	_ = s.store.SetSetting(ctx, proxyKey(hostID), "")
	setAuditTarget(r, hostID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) removeProxyAddon(ctx context.Context, h host.Host, hostID, user string) error {
	cur, err := h.GetStack(ctx, addonsStackName)
	if err != nil {
		return nil
	}
	next, changed, err := removeAddonFromCompose(cur.Compose, addonReverseProxy)
	if err != nil || !changed {
		return err
	}
	if err := h.Save(ctx, addonsStackName, next, cur.Env, user, false); err != nil {
		return err
	}
	_ = s.store.DeleteInstalledAddon(ctx, addonReverseProxy, hostID)
	return runAndWait(ctx, h, addonsStackName, "up", user)
}

type domainReq struct {
	Service string `json:"service"`
	Domain  string `json:"domain"` // "" removes it
	Port    int    `json:"port,omitempty"`
	Confirm bool   `json:"confirm"`
}

// setStackDomain: POST /api/hosts/{host}/stacks/{name}/domain (admin). Without confirm it
// returns the diff; with confirm it saves a version, runs up and makes the domain the
// service's primary link.
func (s *Server) setStackDomain(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	var req domainReq
	if !readJSON(w, r, &req) {
		return
	}
	ctx, hostID, name := r.Context(), r.PathValue("host"), r.PathValue("name")
	c, set := s.loadProxy(ctx, hostID)
	if !set {
		writeErr(w, http.StatusConflict, "This host has no reverse proxy yet: set it up in Settings → Network & integrations → Domains & tunnel.")
		return
	}
	req.Domain = strings.ToLower(strings.TrimSpace(req.Domain))
	if req.Domain != "" && !validDomain(req.Domain) {
		writeErr(w, http.StatusBadRequest, "Give a domain like jellyfin.example.com.")
		return
	}
	if req.Port < 0 || req.Port > 65535 {
		writeErr(w, http.StatusBadRequest, "The port is 1–65535.")
		return
	}
	st, err := h.GetStack(ctx, name)
	if err != nil {
		s.engErr(w, err)
		return
	}
	if !st.Managed || st.Self {
		writeErr(w, http.StatusConflict, "Moorage adds domains only to stacks it manages (not its own).")
		return
	}
	if req.Domain != "" {
		for _, d := range s.proxyDomains(ctx, h) {
			if d.Domain == req.Domain && (d.Stack != name || d.Service != req.Service) {
				writeErr(w, http.StatusConflict, fmt.Sprintf("%s is already used by %s/%s.", req.Domain, d.Stack, d.Service))
				return
			}
		}
	}
	compose, port, err := editDomain(st.Compose, name, req.Service, req.Domain, req.Port, c.style(), c.resolver(), c.network())
	var pu *portUnknownError
	if errors.As(err, &pu) {
		writeJSON(w, http.StatusOK, map[string]any{"needPort": true, "message": err.Error()})
		return
	}
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	diff := lineDiff(st.Compose, compose)
	if !req.Confirm {
		writeJSON(w, http.StatusOK, map[string]any{"diff": diff, "port": port, "local": localDomain(req.Domain)})
		return
	}
	user := currentUser(r).Username
	if err := h.Save(ctx, name, compose, st.Env, user, false); err != nil {
		s.engErr(w, err)
		return
	}
	// the domain becomes the primary link; removing it drops that link
	m := s.manualLinks(ctx, hostID)
	key := name + "/" + req.Service
	links := withoutURL(m[key], "https://"+serviceDomainOf(st.Compose, req.Service))
	if req.Domain != "" {
		links = append([]string{"https://" + req.Domain}, links...)
	}
	if len(links) == 0 {
		delete(m, key)
	} else {
		m[key] = links
	}
	b, _ := json.Marshal(m)
	_ = s.store.SetSetting(ctx, "service_links:"+hostID, string(b))
	op, err := h.RunAction(ctx, name, "up", user)
	if err != nil {
		s.engErr(w, err)
		return
	}
	s.watchOp(h, hostID, name, "up", op.ID)
	what := "Domain " + req.Domain + " on " + req.Service
	if req.Domain == "" {
		what = "Removed the domain of " + req.Service
	}
	s.stackEvent(r, name, "edit", what)
	setAuditStack(r, name)
	writeJSON(w, http.StatusOK, map[string]any{"diff": diff, "op": op})
}

func withoutURL(list []string, drop string) []string {
	var out []string
	for _, u := range list {
		if u != drop {
			out = append(out, u)
		}
	}
	return out
}
