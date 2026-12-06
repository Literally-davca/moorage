package engine

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadMissingImages(t *testing.T) {
	dir := t.TempDir()
	index := []snapImageEntry{
		{File: "0.tar", ID: "sha256:aaa", Refs: []string{"nginx:1"}},
		{File: "1.tar", ID: "sha256:bbb", Refs: []string{"app:latest"}},
		{File: "2.tar", ID: "sha256:ccc", Refs: []string{"db:1"}},
	}
	b, _ := json.Marshal(index)
	if err := os.WriteFile(filepath.Join(dir, "index.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	local := map[string]string{
		"nginx:1":    "sha256:aaa", // same: skipped
		"app:latest": "sha256:zzz", // the tag moved on: loaded again
		// db:1 is gone: loaded
	}
	var loaded []string
	var op bytes.Buffer
	err := loadMissingImages(&op,
		dir,
		func(ref string) (string, bool) { id, ok := local[ref]; return id, ok },
		func(p string) error { loaded = append(loaded, filepath.Base(p)); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(loaded, ",") != "1.tar,2.tar" {
		t.Fatalf("loaded %v\n%s", loaded, op.String())
	}
}

func TestLoadMissingImagesRefusesPathInIndex(t *testing.T) {
	dir := t.TempDir()
	b, _ := json.Marshal([]snapImageEntry{{File: "../evil.tar", ID: "sha256:aaa", Refs: []string{"x:1"}}})
	_ = os.WriteFile(filepath.Join(dir, "index.json"), b, 0o600)
	err := loadMissingImages(&bytes.Buffer{}, dir, func(string) (string, bool) { return "", false }, func(string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "unsafe") {
		t.Fatalf("want unsafe path error, got %v", err)
	}
}
