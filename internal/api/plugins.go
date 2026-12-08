package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"moorage/internal/monitor"
	"moorage/internal/notify"
	"moorage/internal/store"
	"moorage/internal/wasmplug"
)

// ---- WASM plugins ----------------------------------------------------------

var pluginNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// pluginSource hands the sandbox an enabled module.
func (s *Server) pluginSource(ctx context.Context, name string) (wasmplug.Module, error) {
	p, wasm, err := s.store.PluginCode(ctx, name)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return wasmplug.Module{}, errors.New("the plugin " + name + " doesn't exist")
	case err != nil:
		return wasmplug.Module{}, err
	case !p.Enabled:
		return wasmplug.Module{}, errors.New("the plugin " + name + " is turned off")
	}
	return wasmplug.Module{Wasm: wasm, Allow: p.Allow}, nil
}

// pluginUsers names the channels and checks that run the plugin.
func (s *Server) pluginUsers(ctx context.Context, name string) []string {
	out := []string{}
	channels, _ := s.store.Channels(ctx)
	for _, c := range channels {
		var cfg notify.Config
		if c.Kind == "plugin" && json.Unmarshal([]byte(c.Config), &cfg) == nil && cfg.Plugin == name {
			out = append(out, "channel "+c.Name)
		}
	}
	checks, _ := s.store.Checks(ctx)
	for _, c := range checks {
		if c.Kind == monitor.KindPlugin && monitor.ParseSettings(c.Settings).Plugin == name {
			out = append(out, "check "+c.Name)
		}
	}
	return out
}

func (s *Server) pluginExists(ctx context.Context, name string) bool {
	list, _ := s.store.Plugins(ctx)
	return slices.ContainsFunc(list, func(p store.Plugin) bool { return p.Name == name })
}

func cleanAllow(in []string) ([]string, error) {
	out := []string{}
	for _, a := range in {
		if a = strings.ToLower(strings.TrimSpace(a)); a == "" || slices.Contains(out, a) {
			continue
		}
		if len(a) > 260 || strings.ContainsAny(a, "/ *?#@") {
			return nil, errors.New("Allowed addresses are host names or host:port, for example api.example.com.")
		}
		out = append(out, a)
	}
	if len(out) > 20 {
		return nil, errors.New("At most 20 allowed addresses.")
	}
	return out, nil
}

// signedIn: a person with a session, not an API token or the CLI socket.
func signedIn(w http.ResponseWriter, r *http.Request) bool {
	if _, err := r.Cookie(cookieName); err == nil && r.Header.Get("Authorization") == "" {
		return true
	}
	writeErr(w, http.StatusForbidden, "Plugins can only be changed from the web interface.")
	return false
}

func (s *Server) listPlugins(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.Plugins(r.Context())
	if err != nil {
		s.engErr(w, err)
		return
	}
	type dto struct {
		store.Plugin
		UsedBy []string `json:"usedBy"`
	}
	out := []dto{}
	for _, p := range list {
		out = append(out, dto{p, s.pluginUsers(r.Context(), p.Name)})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) uploadPlugin(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	var in struct {
		Name  string   `json:"name"`
		Wasm  []byte   `json:"wasm"` // base64
		Allow []string `json:"allow"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, wasmplug.MaxModule*3/2)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "The module couldn't be read. It can have at most 10 MB.")
		return
	}
	if !pluginNameRe.MatchString(in.Name) {
		writeErr(w, http.StatusBadRequest, "Name the plugin with up to 40 lowercase letters, digits and dashes.")
		return
	}
	allow, err := cleanAllow(in.Allow)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := wasmplug.Check(r.Context(), in.Wasm); err != nil {
		writeErr(w, http.StatusBadRequest, sentence(err))
		return
	}
	sum := sha256.Sum256(in.Wasm)
	if err := s.store.SavePlugin(r.Context(), in.Name, hex.EncodeToString(sum[:]), in.Wasm, allow, currentUser(r).Username); err != nil {
		s.engErr(w, err)
		return
	}
	s.log.Warn("plugin uploaded", "plugin", in.Name, "sha256", hex.EncodeToString(sum[:]), "user", currentUser(r).Username)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) savePlugin(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	var in struct {
		Enabled bool     `json:"enabled"`
		Allow   []string `json:"allow"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	allow, err := cleanAllow(in.Allow)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.SetPlugin(r.Context(), r.PathValue("name"), in.Enabled, allow); err != nil {
		s.engErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deletePlugin(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if users := s.pluginUsers(r.Context(), name); len(users) > 0 {
		writeErr(w, http.StatusConflict, "Still used by "+strings.Join(users, ", ")+".")
		return
	}
	if err := s.store.DeletePlugin(r.Context(), name); err != nil {
		s.engErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
