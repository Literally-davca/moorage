//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An empty folder on the socket path (left by an old compose mount) is replaced by the
// socket; a folder with files is refused with a hint about the mount.
func TestListenLocalSocketFolder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "moorage.sock")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	ln, cleanup, err := listenLocalSocket(path)
	if err != nil {
		t.Fatalf("empty folder: %v", err)
	}
	ln.Close()
	cleanup()

	if err := os.MkdirAll(filepath.Join(path, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := listenLocalSocket(path); err == nil || !strings.Contains(err.Error(), "MOORAGE_SOCKET") {
		t.Fatalf("full folder: %v", err)
	}
}
