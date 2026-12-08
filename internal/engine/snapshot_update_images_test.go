package engine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/moby/moby/client"

	"moorage/internal/config"
	"moorage/internal/stacksnap"
)

// The pre-update snapshot stores the images only when asked, and leaves them out
// (instead of blocking the update) when they don't fit on the disk.
func TestPreUpdateSnapshotImages(t *testing.T) {
	var size int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			io.WriteString(w, `[{"Id":"c1","Names":["/app-web-1"],"Image":"nginx:1","ImageID":"sha256:aaa","State":"running",
				"Labels":{"com.docker.compose.project":"app","com.docker.compose.service":"web"}}]`)
		case strings.HasSuffix(r.URL.Path, "/containers/c1/json"):
			io.WriteString(w, `{"Id":"c1","Mounts":[]}`)
		case strings.HasSuffix(r.URL.Path, "/images/sha256:aaa/json"):
			io.WriteString(w, `{"Id":"sha256:aaa","Size":`+strconv.FormatInt(size, 10)+`}`)
		default: // nothing is really saved or packed: the test reads what the snapshot decided
			http.Error(w, `{"message":"no"}`, http.StatusNotFound)
		}
	}))
	defer srv.Close()
	api, err := client.New(client.WithHost("tcp://"+strings.TrimPrefix(srv.URL, "http://")), client.WithAPIVersion("1.41"))
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	e := &Engine{
		cfg:  config.Config{StacksDir: t.TempDir(), DataDir: t.TempDir(), PUID: -1, PGID: -1},
		log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		api:  api,
		busy: map[string]bool{},
		ops:  newOpRegistry(),
	}
	dir := filepath.Join(e.cfg.StacksDir, "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte("services:\n  web:\n    image: nginx:1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	take := func(kind string, images bool, imageSize int64) (string, error) {
		size = imageSize
		var out bytes.Buffer
		_, err := e.takeSnapshot(context.Background(), &out, "app", SnapshotRequest{Kind: kind, Mode: stacksnap.ModeLive, IncludeImages: images, MinFreePct: 1})
		return out.String(), err
	}
	const saving, leftOut, tooBig = "Saving image nginx:1", "left out of this snapshot", int64(1) << 50

	if out, _ := take(stacksnap.KindAuto, true, 1000); !strings.Contains(out, saving) || strings.Contains(out, leftOut) {
		t.Errorf("option on: images not saved: %q", out)
	}
	if out, _ := take(stacksnap.KindAuto, false, 1000); strings.Contains(out, saving) {
		t.Errorf("option off: images saved: %q", out)
	}
	if runtime.GOOS == "windows" {
		t.Skip("free disk space is not read on Windows")
	}
	if out, err := take(stacksnap.KindAuto, true, tooBig); !strings.Contains(out, leftOut) || strings.Contains(out, saving) || errors.Is(err, ErrSnapshotSpace) {
		t.Errorf("before an update the images must be dropped, not the snapshot: %v %q", err, out)
	}
	if _, err := take(stacksnap.KindManual, true, tooBig); !errors.Is(err, ErrSnapshotSpace) {
		t.Errorf("a manual snapshot must refuse instead, got %v", err)
	}
}

func TestSnapshotKeepsConfig(t *testing.T) {
	e := newHistoryEngine(t)
	dir := filepath.Join(e.cfg.StacksDir, "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"compose.yaml": "services: {}", ".env": "A=1"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := t.TempDir()
	if err := e.writeSnapshotConfig("app", out); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"compose.yaml": "services: {}", ".env": "A=1"} {
		if b, err := os.ReadFile(filepath.Join(out, name)); err != nil || string(b) != want {
			t.Errorf("%s: %q %v", name, b, err)
		}
	}
}

// A restore holds the stack lock while it saves the configuration of the snapshot.
func TestRestoreSnapshotConfig(t *testing.T) {
	// a Docker that is not there: the "up" after the restore just fails
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	e, err := New(context.Background(), config.Config{StacksDir: t.TempDir(), DataDir: t.TempDir(), PUID: -1, PGID: -1}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	dir := filepath.Join(e.cfg.StacksDir, "app")
	cfg := t.TempDir()
	for d, image := range map[string]string{dir: "nginx:2", cfg: "nginx:1"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "compose.yaml"), []byte("services:\n  web:\n    image: "+image+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := stacksnap.Manifest{ID: "x", Stack: "app", Parts: []stacksnap.Part{{Name: "config", Kind: stacksnap.PartConfig}}}
	file := filepath.Join(t.TempDir(), "x.tar.zst")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := stacksnap.Write(f, &m, map[string]string{"config": cfg}); err != nil {
		t.Fatal(err)
	}
	f.Close()

	e.lock("app")
	op := e.ops.add("app", "restore-snapshot")
	err = e.restoreFromSnapshot(context.Background(), op, "app", m, file, RestoreRequest{Scope: "config"})
	if errors.Is(err, ErrBusy) {
		t.Fatal("the restore blocked itself")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "compose.yaml")); !strings.Contains(string(b), "nginx:1") {
		t.Fatalf("compose not restored (%v): %s", err, b)
	}
}
