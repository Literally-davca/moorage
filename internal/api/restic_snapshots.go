package api

import (
	"context"
	"net/http"
	"path"
	"strings"
)

// "Also back up stack snapshots" of the restic-backup add-on: the snapshot folder of the
// host is mounted into the sidecar. Off by default; the template mounts an empty volume.

const resticSnapshotsVar = "RESTIC_SNAPSHOTS_DIR"

type resticSnapshots struct {
	On  bool   `json:"on"`
	Why string `json:"why,omitempty"` // set when the switch can't be used
}

// resticSnapshotDir is the host's snapshot folder as Docker sees it, with why not.
func (s *Server) resticSnapshotDir(ctx context.Context, hostID, compose string) (string, string) {
	if !strings.Contains(compose, resticSnapshotsVar) {
		return "", "This version of the add-on can't do it yet: uninstall Restic here and add it again."
	}
	_, meta, err := s.reg.Get(ctx, hostID)
	if err != nil {
		return "", "The host isn't connected."
	}
	if meta.DataHostPath == "" {
		return "", "Moorage's data on this host isn't a bind mount, so the snapshot folder can't be mounted."
	}
	return path.Join(meta.DataHostPath, "snapshots"), ""
}

// GET /api/hosts/{host}/addons/restic-snapshots (admin)
func (s *Server) getResticSnapshots(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, false)
	if !ok {
		return
	}
	st, err := h.GetStack(r.Context(), addonsStackName)
	if err != nil {
		s.engErr(w, err)
		return
	}
	_, why := s.resticSnapshotDir(r.Context(), r.PathValue("host"), st.Compose)
	writeJSON(w, http.StatusOK, resticSnapshots{On: parseEnvLinesMap(st.Env)[resticSnapshotsVar] != "", Why: why})
}

// PUT /api/hosts/{host}/addons/restic-snapshots (admin)
func (s *Server) putResticSnapshots(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	var req resticSnapshots
	if !readJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	st, err := h.GetStack(ctx, addonsStackName)
	if err != nil {
		s.engErr(w, err)
		return
	}
	env := removeEnvKeys(st.Env, []string{resticSnapshotsVar})
	if req.On {
		dir, why := s.resticSnapshotDir(ctx, r.PathValue("host"), st.Compose)
		if why != "" {
			writeErr(w, http.StatusConflict, why)
			return
		}
		env = setEnvValues(env, map[string]string{resticSnapshotsVar: dir})
	}
	user := currentUser(r).Username
	if err := h.Save(ctx, addonsStackName, st.Compose, env, user, false); err != nil {
		s.engErr(w, err)
		return
	}
	if err := runAndWait(ctx, h, addonsStackName, "up", user); err != nil {
		writeErr(w, http.StatusBadGateway, "Saved, but restarting the add-on failed: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
