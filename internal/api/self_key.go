package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"moorage/internal/engine"
	"moorage/internal/host"
)

// The public key an own Moorage build is signed with (cosign). While it is set, Pull +
// Apply & restart installs only an image with a valid signature.

const selfImageKeySetting = "self_image_key"

type selfImageKey struct {
	PublicKey string `json:"publicKey"`
}

// GET /api/self-image-key (admin)
func (s *Server) getSelfImageKey(w http.ResponseWriter, r *http.Request) {
	key, err := s.store.GetSetting(r.Context(), selfImageKeySetting)
	if err != nil {
		s.engErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, selfImageKey{key})
}

// PUT /api/self-image-key (admin); an empty key turns the check off.
func (s *Server) putSelfImageKey(w http.ResponseWriter, r *http.Request) {
	var req selfImageKey
	if !readJSON(w, r, &req) {
		return
	}
	req.PublicKey = strings.TrimSpace(req.PublicKey)
	if req.PublicKey != "" {
		if len(req.PublicKey) > 4096 {
			writeErr(w, http.StatusBadRequest, "That is too long for a public key.")
			return
		}
		if _, err := engine.ParseSigningKey(req.PublicKey); err != nil {
			writeErr(w, http.StatusBadRequest, "Can't use this key: "+err.Error()+".")
			return
		}
	}
	if err := s.store.SetSetting(r.Context(), selfImageKeySetting, req.PublicKey); err != nil {
		s.engErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// verifiedSelfPull starts the signature-checked pull when name is Moorage's own stack
// with an own build and a key is set; done = false means the plain pull applies.
func (s *Server) verifiedSelfPull(ctx context.Context, h host.Host, name string) (op engine.OpInfo, done bool, err error) {
	key, err := s.store.GetSetting(ctx, selfImageKeySetting)
	if err != nil || key == "" {
		return op, err != nil, err
	}
	st, err := h.GetStack(ctx, name)
	if err != nil || !st.Self {
		return op, false, nil
	}
	proj, err := engine.LoadProject(ctx, name, "", st.Compose, st.Env)
	if err != nil {
		return op, true, err
	}
	if officialMoorage(proj.Services[st.SelfService].Image) {
		return op, false, nil // official releases have their own signed updates
	}
	older := errors.New("update this host's agent: it can't check signatures yet, so nothing was pulled")
	vp, ok := h.(host.VerifiedPuller)
	if !ok {
		return op, true, older
	}
	op, err = vp.PullVerified(ctx, name, key)
	if host.IsUnsupported(err) {
		err = older
	}
	return op, true, err
}

func officialMoorage(ref string) bool {
	reg, repo, _ := engine.ParseImageRef(ref)
	return reg == "ghcr.io" && strings.EqualFold(repo, "literally-davca/moorage")
}
