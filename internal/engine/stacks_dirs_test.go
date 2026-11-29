package engine

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/moby/moby/client"

	"moorage/internal/config"
)

func newMockDockerClient(t *testing.T) client.APIClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	}))
	t.Cleanup(srv.Close)
	cli, err := client.New(client.WithHost("tcp://"+strings.TrimPrefix(srv.URL, "http://")), client.WithAPIVersion("1.41"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cli.Close() })
	return cli
}

func TestExtraStacksDirsManagedWithoutManageExternal(t *testing.T) {
	primary := t.TempDir()
	extra := t.TempDir()
	other := t.TempDir()

	e := &Engine{
		cfg: config.Config{
			StacksDir:       primary,
			ExtraStacksDirs: []string{extra},
			ManageExternal:  false, // M23: explicit/mount dirs stay managed even when MOORAGE_MANAGE_EXTERNAL=false
			PUID:            -1,
			PGID:            -1,
		},
		log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		api:  newMockDockerClient(t),
		busy: map[string]bool{},
		ops:  newOpRegistry(),
	}

	ctx := context.Background()
	compose := "services:\n  app:\n    image: nginx:1.27\n"

	// Create stack in extra dir explicitly.
	if err := e.SaveStackInDir(ctx, "alpha", extra, compose, "", "alice", true, ""); err != nil {
		t.Fatalf("SaveStackInDir in extra: %v", err)
	}
	// Stack must be listed as managed even with ManageExternal=false.
	list, err := e.ListStacks(ctx)
	if err != nil {
		t.Fatalf("ListStacks: %v", err)
	}
	if len(list) != 1 || list[0].Name != "alpha" || !list[0].Managed || list[0].Location != filepath.Join(extra, "alpha") {
		t.Fatalf("unexpected stack summary: %+v", list)
	}

	// Creating another stack with the same name in primary must fail (names unique across folders).
	err = e.SaveStackInDir(ctx, "alpha", primary, compose, "", "alice", true, "")
	if !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate name across dirs should return ErrExists, got %v", err)
	}

	// Creating in an unconfigured folder must fail.
	err = e.SaveStackInDir(ctx, "beta", other, compose, "", "alice", true, "")
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("unconfigured dir should be rejected, got %v", err)
	}

	// Editing and deleting stack in extra dir works without ManageExternal.
	if err := e.SaveStack(ctx, "alpha", compose+"    restart: unless-stopped\n", "", "alice", false); err != nil {
		t.Fatalf("edit in extra dir: %v", err)
	}
	if err := e.DeleteStack(ctx, "alpha", "alice"); err != nil {
		t.Fatalf("delete in extra dir: %v", err)
	}
}

func TestDuplicateStacksDetection(t *testing.T) {
	primary := t.TempDir()
	extra := t.TempDir()
	for _, root := range []string{primary, extra} {
		dir := filepath.Join(root, "dup")
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte("services:\n  web:\n    image: nginx:1.27\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e := &Engine{
		cfg:  config.Config{StacksDir: primary, ExtraStacksDirs: []string{extra}, PUID: -1, PGID: -1},
		log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		busy: map[string]bool{},
		ops:  newOpRegistry(),
	}
	dups := e.DuplicateStacks()
	if len(dups) != 1 || dups[0].Name != "dup" || len(dups[0].Dirs) != 2 {
		t.Fatalf("DuplicateStacks = %+v, want 1 collision", dups)
	}
	// First dir wins in stackDir.
	gotDir, err := e.stackDir("dup")
	if err != nil || gotDir != filepath.Join(primary, "dup") {
		t.Fatalf("stackDir = %q err=%v, want primary dir", gotDir, err)
	}
}
