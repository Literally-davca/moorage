package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"moorage/internal/gitsync"
	"moorage/internal/histbackup"
	"moorage/internal/host"
)

// Opt-in backup of every host's stack history to one Git remote, one branch per host, with
// everything but the compose files encrypted. The age private key never reaches the hub.

const (
	historyBackupKey    = "history_backup"
	historyTokenKey     = "history_backup_token"
	historyStatusKey    = "history_backup_status"
	historyBackupPeriod = 30 * time.Minute
)

type historyBackupConfig struct {
	URL       string `json:"url"`
	PublicKey string `json:"publicKey"`
}

type historyPush struct {
	Host     string    `json:"host"`
	Name     string    `json:"name"`
	At       time.Time `json:"at"`                // last attempt
	PushedAt time.Time `json:"pushedAt,omitzero"` // last success
	Error    string    `json:"error,omitempty"`
}

var historyBackupMu sync.Mutex // one run at a time

func (s *Server) historyBackupConfig(ctx context.Context) (c historyBackupConfig) {
	if v, err := s.store.GetSetting(ctx, historyBackupKey); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &c)
	}
	return c
}

func (s *Server) historyPushes(ctx context.Context) []historyPush {
	out := []historyPush{}
	if v, err := s.store.GetSetting(ctx, historyStatusKey); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &out)
	}
	return out
}

// StartHistoryBackup pushes new versions periodically; a failed push is retried next time.
func (s *Server) StartHistoryBackup(ctx context.Context) {
	go func() {
		t := time.NewTicker(historyBackupPeriod)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.runHistoryBackup(ctx)
			}
		}
	}()
}

func (s *Server) runHistoryBackup(ctx context.Context) []historyPush {
	historyBackupMu.Lock()
	defer historyBackupMu.Unlock()
	cfg := s.historyBackupConfig(ctx)
	if cfg.URL == "" || s.reg == nil {
		return s.historyPushes(ctx)
	}
	token, _ := s.store.GetSetting(ctx, historyTokenKey)
	hosts, err := s.reg.List(ctx)
	if err != nil {
		s.log.Warn("history backup: list hosts", "err", err)
		return s.historyPushes(ctx)
	}
	before := map[string]historyPush{}
	for _, p := range s.historyPushes(ctx) {
		before[p.Host] = p
	}
	out := []historyPush{}
	for _, he := range hosts {
		p := historyPush{Host: he.ID, Name: he.Name, At: time.Now(), PushedAt: before[he.ID].PushedAt}
		if !he.Connected {
			p.Error = "The host is offline; it is pushed when it is back."
		} else if err := s.pushHistory(ctx, he.ID, cfg, token); err != nil {
			p.Error = err.Error()
			s.log.Warn("history backup failed", "host", he.ID, "err", err)
		} else {
			p.PushedAt = p.At
		}
		out = append(out, p)
	}
	if b, err := json.Marshal(out); err == nil {
		_ = s.store.SetSetting(ctx, historyStatusKey, string(b))
	}
	return out
}

func (s *Server) pushHistory(ctx context.Context, hostID string, cfg historyBackupConfig, token string) error {
	h, _, err := s.reg.Get(ctx, hostID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	// the plain copy of the history lives only as long as this call
	tmp, err := os.MkdirTemp(s.cfg.DataDir, "history-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := unpackHistory(ctx, h, tmp); err != nil {
		return err
	}
	mirror := filepath.Join(s.cfg.DataDir, "history-backup", filepath.Base(hostID)+".git")
	repo, err := histbackup.Mirror(tmp, mirror, cfg.PublicKey)
	if err != nil || repo == nil {
		return err
	}
	return gitsync.Push(ctx, repo, cfg.URL, token, "main", "hosts/"+hostID)
}

func unpackHistory(ctx context.Context, h host.Host, dir string) error {
	he, ok := h.(host.HistoryExporter)
	if !ok {
		return errors.New("this host can't export its history (update its agent)")
	}
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(he.ExportHistory(ctx, pw)) }()
	err := histbackup.Unpack(pr, dir)
	pr.CloseWithError(err)
	return err
}

// GET /api/history-backup (admin). The token is never sent back.
func (s *Server) getHistoryBackup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token, _ := s.store.GetSetting(ctx, historyTokenKey)
	writeJSON(w, http.StatusOK, struct {
		historyBackupConfig
		HasToken bool          `json:"hasToken"`
		Hosts    []historyPush `json:"hosts"`
	}{s.historyBackupConfig(ctx), token != "", s.historyPushes(ctx)})
}

// PUT /api/history-backup (admin). An empty URL turns the backup off.
func (s *Server) putHistoryBackup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		historyBackupConfig
		Token string `json:"token"` // empty keeps the stored one
	}
	if !readJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	req.URL, req.PublicKey, req.Token = strings.TrimSpace(req.URL), strings.TrimSpace(req.PublicKey), strings.TrimSpace(req.Token)
	old := s.historyBackupConfig(ctx)
	val, token := "", ""
	if req.URL != "" {
		if err := gitsync.CheckPushURL(req.URL); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := histbackup.ParseRecipient(req.PublicKey); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		token = req.Token
		if token == "" && req.URL == old.URL { // a stored token never follows to another address
			token, _ = s.store.GetSetting(ctx, historyTokenKey)
		}
		if token == "" {
			writeErr(w, http.StatusBadRequest, "Give a token that may write to the repository.")
			return
		}
		b, _ := json.Marshal(req.historyBackupConfig)
		val = string(b)
	}
	for k, v := range map[string]string{historyBackupKey: val, historyTokenKey: token, historyStatusKey: ""} {
		if err := s.store.SetSetting(ctx, k, v); err != nil {
			s.engErr(w, err)
			return
		}
	}
	// another repository starts from a fresh copy
	if req.URL != old.URL {
		if err := os.RemoveAll(filepath.Join(s.cfg.DataDir, "history-backup")); err != nil {
			s.log.Warn("history backup: remove the old copy", "err", err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// POST /api/history-backup/push (admin)
func (s *Server) pushHistoryBackup(w http.ResponseWriter, r *http.Request) {
	if s.historyBackupConfig(r.Context()).URL == "" {
		writeErr(w, http.StatusConflict, "Set the repository first.")
		return
	}
	writeJSON(w, http.StatusOK, s.runHistoryBackup(r.Context()))
}
