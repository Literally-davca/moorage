package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"moorage/internal/stacksnap"
)

func TestPrepareBinds(t *testing.T) {
	dir := t.TempDir()
	cf := filepath.Join(dir, "compose.yaml")
	compose := "services:\n  app:\n    image: alpine\n    volumes:\n      - ./conf:/conf\n      - ./etc/app.ini:/app.ini\n"
	if err := os.WriteFile(cf, []byte(compose), 0o644); err != nil {
		t.Fatal(err)
	}
	parts := []stacksnap.Part{
		{Kind: stacksnap.PartBind, Service: "app", Target: "/conf"},
		{Kind: stacksnap.PartBind, Service: "app", Target: "/app.ini", File: true},
	}
	if err := prepareBinds(context.Background(), "app", dir, cf, parts); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "conf")); err != nil || !fi.IsDir() {
		t.Errorf("conf is not a folder: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "etc", "app.ini")); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("app.ini is not a file: %v", err)
	}
}
