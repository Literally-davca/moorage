package api

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"moorage/internal/backupcrypt"
	"moorage/internal/host"
	"moorage/internal/tunnel"
)

// WriteStandbyCopy writes what a standby hub needs to take over: the database, the CA and
// the stacks of the hub's own host, as an ordinary backup archive. Agents keep their own
// stacks.
func (s *Server) WriteStandbyCopy(ctx context.Context, w io.Writer, password string) error {
	tmpDir, err := os.MkdirTemp(s.cfg.DataDir, "export-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)
	dbPath := filepath.Join(tmpDir, "moorage.db")
	if err := s.store.BackupTo(ctx, dbPath); err != nil {
		return err
	}
	enc, err := backupcrypt.NewWriter(w, password)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(enc)
	tw := tar.NewWriter(gz)
	if err := s.writeBackup(ctx, tw, tmpDir, dbPath, host.LocalID); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	return enc.Close()
}

// standbyStale: copies run every minute.
const standbyStale = 5 * time.Minute

func (s *Server) getStandby(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := struct {
		Available bool       `json:"available"` // the agent port is on
		Name      string     `json:"name,omitempty"`
		PairedAt  *time.Time `json:"pairedAt,omitempty"`
		LastCopy  *time.Time `json:"lastCopy,omitempty"`
		Version   string     `json:"version,omitempty"`
		Stale     bool       `json:"stale"`
		Solo      []string   `json:"soloAgents"` // agents that don't know a second address
	}{Available: s.hub != nil, Solo: []string{}}
	if p, ok := tunnel.ReadStandbyPeer(ctx, s.store); ok {
		out.Name, out.PairedAt, out.Stale = p.Name, &p.PairedAt, true
		var c tunnel.StandbyCopy
		if v, err := s.store.GetSetting(ctx, tunnel.SettingStandbyJob); err == nil && json.Unmarshal([]byte(v), &c) == nil && !c.At.IsZero() {
			out.LastCopy, out.Version, out.Stale = &c.At, c.Version, time.Since(c.At) > standbyStale
		}
		agents, _ := s.store.Agents(ctx)
		for _, a := range agents {
			if v, _ := s.store.GetSetting(ctx, tunnel.SettingOneAddress+a.ID); v != "no" {
				out.Solo = append(out.Solo, a.Name)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) newStandbyCode(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) { // the standby gets every secret of the hub
		return
	}
	if s.hub == nil {
		writeErr(w, http.StatusConflict, "Turn on the agent port (MOORAGE_AGENT_LISTEN) first.")
		return
	}
	code, exp, err := s.hub.NewStandbyCode(r.Context())
	if err != nil {
		s.engErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "expiresAt": exp})
}

func (s *Server) removeStandby(w http.ResponseWriter, r *http.Request) {
	if err := s.store.SetSetting(r.Context(), tunnel.SettingStandby, ""); err != nil {
		s.engErr(w, err)
		return
	}
	_ = s.store.SetSetting(r.Context(), tunnel.SettingStandbyJob, "")
	w.WriteHeader(http.StatusNoContent)
}
