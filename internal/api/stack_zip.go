package api

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"sort"
	"sync"
	"time"

	"moorage/internal/host"
	"moorage/internal/stackzip"
)

// New stack from an uploaded ZIP (M24). The upload is checked and kept in memory for a
// short time; the preview shows compose.yaml, .env and the files, and Create goes through
// the normal createStack with the archive id, so every check of a new stack still runs.

const (
	zipUploadTTL = 15 * time.Minute
	zipUploadMax = 4 // uploads kept at once (each up to 20 MB)
)

type zipUpload struct {
	user, host string
	data       []byte
	at         time.Time
}

var (
	zipUploadsMu sync.Mutex
	zipUploads   = map[string]zipUpload{}
)

type zipFileDTO struct {
	Path string `json:"path"`
	Size int    `json:"size"`
}

// uploadStackZip: POST /api/hosts/{host}/stacks/zip (admin, body = the ZIP).
func (s *Server) uploadStackZip(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	if _, ok := h.(host.StackArchiver); !ok {
		writeErr(w, http.StatusNotImplemented, "This host can't unpack an archive into a stack.")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, stackzip.MaxArchive))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Choose a ZIP file up to 20 MB.")
		return
	}
	a, err := stackzip.Read(data)
	if err != nil {
		writeErr(w, http.StatusBadRequest, capitalize(err.Error())+".")
		return
	}
	id := newZipID()
	now := time.Now()
	zipUploadsMu.Lock()
	for k, u := range zipUploads {
		if now.Sub(u.at) > zipUploadTTL {
			delete(zipUploads, k)
		}
	}
	for len(zipUploads) >= zipUploadMax {
		oldest := ""
		for k, u := range zipUploads {
			if oldest == "" || u.at.Before(zipUploads[oldest].at) {
				oldest = k
			}
		}
		delete(zipUploads, oldest)
	}
	zipUploads[id] = zipUpload{user: currentUser(r).Username, host: r.PathValue("host"), data: data, at: now}
	zipUploadsMu.Unlock()

	files := make([]zipFileDTO, 0, len(a.Files))
	for _, f := range a.Files {
		files = append(files, zipFileDTO{Path: f.Path, Size: len(f.Data)})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "compose": a.Compose, "env": a.Env, "files": files, "top": a.Top, "total": a.Total})
}

// takeZipUpload returns an upload of this user and host; it stays until the stack exists.
func takeZipUpload(id, user, hostID string) ([]byte, bool) {
	zipUploadsMu.Lock()
	defer zipUploadsMu.Unlock()
	u, ok := zipUploads[id]
	if !ok || u.user != user || u.host != hostID || time.Since(u.at) > zipUploadTTL {
		return nil, false
	}
	return u.data, true
}

func dropZipUpload(id string) {
	zipUploadsMu.Lock()
	delete(zipUploads, id)
	zipUploadsMu.Unlock()
}

func newZipID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
