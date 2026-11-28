package engine

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"moorage/internal/stacksnap"
)

// M21K: a snapshot made on another host is stored with its own manifest and is pinned.
func TestImportSnapshot(t *testing.T) {
	e := newTestEngine(t)
	e.cfg.DataDir = t.TempDir() // snapshots live in <data>/snapshots
	data := t.TempDir()
	os.WriteFile(filepath.Join(data, "db.sqlite"), []byte("rows"), 0o644)
	m := &stacksnap.Manifest{ID: "20261128-120000", Stack: "shop", Kind: "manual", Mode: "stop", Time: time.Now(),
		Parts: []stacksnap.Part{{Name: "volume-data", Kind: "volume", Source: "shop_data"}}}
	var buf bytes.Buffer
	if err := stacksnap.Write(&buf, m, map[string]string{"volume-data": data}); err != nil {
		t.Fatal(err)
	}
	got, err := e.ImportSnapshot("shop", &buf)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != m.ID || !got.Pinned || got.Size == 0 {
		t.Fatalf("manifest %+v", got)
	}
	list, err := e.ListSnapshots("shop")
	if err != nil || len(list) != 1 || list[0].ID != m.ID {
		t.Fatalf("list %+v, %v", list, err)
	}
	if _, err := e.ImportSnapshot("shop", bytes.NewReader([]byte("not a snapshot"))); err == nil {
		t.Fatal("garbage was imported")
	}
}
