package engine

import (
	"os"
	"path/filepath"

	"moorage/internal/stackzip"
)

// WriteStackArchive writes the files of an uploaded ZIP (checked by stackzip.Read) into
// a stack folder, creating subfolders. compose.yaml and .env go through Save, never here.
func (e *Engine) WriteStackArchive(stack string, files []stackzip.File) error {
	if !e.lock(stack) {
		return ErrBusy
	}
	defer e.unlock(stack)
	for _, f := range files {
		p, clean, err := e.stackFilePath(stack, f.Path)
		if err != nil {
			return err
		}
		if isManagedFile(clean) {
			return ValidationError{clean + " belongs in the stack editor."}
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		// re-check after creating folders: nothing on the way may be a link
		if _, _, err := e.stackFilePath(stack, f.Path); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if f.Exec {
			mode = 0o755
		}
		if err := os.WriteFile(p, f.Data, mode); err != nil {
			return err
		}
	}
	return nil
}
