package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenCorruptedDBError(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "moorage.db")
	if err := os.WriteFile(dbPath, []byte("not a sqlite file"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Open(dir)
	if err == nil {
		t.Fatal("expected error opening corrupted database")
	}
	msg := err.Error()
	if !strings.Contains(msg, dbPath) || !strings.Contains(msg, "restore from a backup") {
		t.Fatalf("expected path and backup guidance in error, got: %q", msg)
	}
}
