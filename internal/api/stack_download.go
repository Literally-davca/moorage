package api

import (
	"archive/zip"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"moorage/internal/engine"
)

// maxDownloadBytes caps what one download reads through the hub (text files only, so a
// stack's data folders never end up in memory or on the wire).
const maxDownloadBytes = 32 << 20

// downloadStackZip streams the text files of a stack folder (compose.yaml, .env and the
// config files of the Files tab) as a ZIP. Admin only: .env may hold secrets. Binary files,
// files over 512 KB and anything past the size cap are listed in MOORAGE-SKIPPED.txt.
func (s *Server) downloadStackZip(w http.ResponseWriter, r *http.Request) {
	sf, ok := s.stackFiler(w, r, false)
	if !ok {
		return
	}
	name := r.PathValue("name")
	files, err := sf.ListStackFiles(r.Context(), name)
	if err != nil {
		s.filesErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, name))
	zw := zip.NewWriter(w)
	var skipped []string
	var total int64
	for _, f := range files {
		if f.Dir {
			continue
		}
		if f.Symlink {
			skipped = append(skipped, f.Path+" (symbolic link)")
			continue
		}
		if total+f.Size > maxDownloadBytes {
			skipped = append(skipped, f.Path+" (size limit of this download)")
			continue
		}
		content, err := sf.ReadStackFile(r.Context(), name, f.Path)
		if err != nil {
			reason := "unreadable"
			if errors.Is(err, engine.ErrNotText) {
				reason = "binary or over 512 KB"
			}
			skipped = append(skipped, f.Path+" ("+reason+")")
			continue
		}
		fw, err := zw.Create(f.Path)
		if err != nil {
			return // the client is gone; the ZIP is already cut
		}
		if _, err := fw.Write([]byte(content)); err != nil {
			return
		}
		total += int64(len(content))
	}
	if len(skipped) > 0 {
		if fw, err := zw.Create("MOORAGE-SKIPPED.txt"); err == nil {
			_, _ = fw.Write([]byte("Not in this ZIP (only text files up to 512 KB are downloaded):\n" + strings.Join(skipped, "\n") + "\n"))
		}
	}
	_ = zw.Close()
}
