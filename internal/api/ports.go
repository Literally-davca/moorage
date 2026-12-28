package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"moorage/internal/engine"
	"moorage/internal/host"
	"moorage/internal/lint"
)

// ---- port map (M17B): GET /api/hosts/{host}/ports and the linter's port-taken check ----

// portCacheTTL keeps live validation cheap while typing: one collection per host and
// a few seconds, read on request only (no background loop).
const portCacheTTL = 5 * time.Second

type portCache struct {
	mu sync.Mutex
	m  map[string]cachedPorts
}

type cachedPorts struct {
	at  time.Time
	rep engine.PortReport
}

var hostPortCache = &portCache{m: map[string]cachedPorts{}}

// hostPorts collects (or reuses) the port map of a host.
func (s *Server) hostPorts(ctx context.Context, hostID string, h host.Host, fresh bool) (engine.PortReport, error) {
	if !fresh {
		hostPortCache.mu.Lock()
		c, ok := hostPortCache.m[hostID]
		hostPortCache.mu.Unlock()
		if ok && time.Since(c.at) < portCacheTTL {
			return c.rep, nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var rep engine.PortReport
	var err error
	if pl, ok := h.(host.PortLister); ok {
		rep, err = pl.Ports(ctx)
	} else {
		rep, err = host.FallbackPorts(ctx, h)
	}
	if err != nil {
		return engine.PortReport{}, err
	}
	hostPortCache.mu.Lock()
	hostPortCache.m[hostID] = cachedPorts{at: time.Now(), rep: rep}
	hostPortCache.mu.Unlock()
	return rep, nil
}

func (s *Server) listHostPorts(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, false)
	if !ok {
		return
	}
	rep, err := s.hostPorts(r.Context(), r.PathValue("host"), h, r.URL.Query().Get("fresh") == "1")
	if err != nil {
		s.engErr(w, err)
		return
	}
	ctx, hostID := r.Context(), r.PathValue("host")
	out := struct {
		engine.PortReport
		Hidden  []string `json:"hidden"`  // "8080/tcp": no public-port warning
		Fixable []string `json:"fixable"` // stacks whose ports Moorage may change
		VPN     string   `json:"vpn,omitempty"`
	}{PortReport: rep, Hidden: []string{}, Fixable: []string{}, VPN: s.vpnAddress(ctx, hostID)}
	for k := range s.hiddenPorts(ctx, hostID) {
		out.Hidden = append(out.Hidden, k)
	}
	if viewerReq(r) {
		out.VPN = maskAddressField(out.VPN)
		ports := append([]engine.PortEntry(nil), out.Ports...)
		for i := range ports {
			if ip := ports[i].IP; ip != "" && ip != "127.0.0.1" && ip != "::1" && ip != "0.0.0.0" && ip != "::" {
				ports[i].IP = viewerMask
			}
			ports[i].Note = maskViewerText(ports[i].Note, nil)
		}
		out.Ports = ports
	}
	sort.Strings(out.Hidden)
	if stacks, err := h.ListStacks(ctx); err == nil {
		for _, st := range stacks {
			if st.Managed && !st.Self {
				out.Fixable = append(out.Fixable, st.Name)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) hiddenPorts(ctx context.Context, hostID string) map[string]bool {
	out := map[string]bool{}
	raw, err := s.store.GetSetting(ctx, "public_ports_hidden:"+hostID)
	var list []string
	if err == nil && raw != "" && json.Unmarshal([]byte(raw), &list) == nil {
		for _, k := range list {
			out[k] = true
		}
	}
	return out
}

// hidePort: PUT /api/hosts/{host}/ports/hidden (admin) turns the public-port warning of
// one port and protocol off or on.
func (s *Server) hidePort(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.hostOf(w, r, false); !ok {
		return
	}
	var req struct {
		Port   int    `json:"port"`
		Proto  string `json:"proto"`
		Hidden bool   `json:"hidden"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Port < 1 || req.Port > 65535 || (req.Proto != "tcp" && req.Proto != "udp") {
		writeErr(w, http.StatusBadRequest, "Give a port and tcp or udp.")
		return
	}
	ctx, hostID := r.Context(), r.PathValue("host")
	m := s.hiddenPorts(ctx, hostID)
	if key := strconv.Itoa(req.Port) + "/" + req.Proto; req.Hidden {
		m[key] = true
	} else {
		delete(m, key)
	}
	list := make([]string, 0, len(m))
	for k := range m {
		list = append(list, k)
	}
	sort.Strings(list)
	val := ""
	if len(list) > 0 {
		b, _ := json.Marshal(list)
		val = string(b)
	}
	if err := s.store.SetSetting(ctx, "public_ports_hidden:"+hostID, val); err != nil {
		s.engErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// portUses turns a port map into the linter's input, leaving out the linted stack itself.
func portUses(rep engine.PortReport, except string) []lint.PortUse {
	var out []lint.PortUse
	for _, p := range rep.Ports {
		if p.Stack != "" && p.Stack == except {
			continue
		}
		if p.Source != engine.PortSourceHost && p.Source != engine.PortSourceCompose && p.State != engine.PortStateRunning {
			continue
		}
		out = append(out, lint.PortUse{IP: p.IP, Port: p.Port, Proto: p.Proto, Owner: p.Owner(), Reserved: p.State == engine.PortStateReserved})
	}
	return out
}
