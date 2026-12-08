package api

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"moorage/internal/auth"
	"moorage/internal/config"
	"moorage/internal/engine"
	"moorage/internal/host"
	"moorage/internal/store"
)

type resticHost struct {
	host.Host
	compose, env, data string
	ups                int
}

func (h *resticHost) HostNet() (string, []engine.HostAddress, string) { return "bridge", nil, h.data }
func (h *resticHost) GetStack(context.Context, string) (engine.Stack, error) {
	return engine.Stack{Compose: h.compose, Env: h.env}, nil
}
func (h *resticHost) Save(_ context.Context, _, compose, env, _ string, _ bool) error {
	h.compose, h.env = compose, env
	return nil
}
func (h *resticHost) RunAction(context.Context, string, string, string) (engine.OpInfo, error) {
	h.ups++
	return engine.OpInfo{}, nil
}

func TestResticSnapshotsSwitch(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a, err := auth.New(db, log)
	if err != nil {
		t.Fatal(err)
	}
	createTestUserSession(t, db, "admin", "admin", "tok-admin")
	h := &resticHost{
		compose: "services:\n  restic:\n    volumes:\n      - ${RESTIC_SNAPSHOTS_DIR:-restic-no-snapshots}:/backup/snapshots:ro\n",
		env:     "RESTIC_PASSWORD=x\n",
		data:    "/srv/moorage/data",
	}
	srv := New(config.Config{}, a, db, host.NewRegistry(h, "box", false, db), nil, nil, log, "test")
	e := &maintEnv{srv: srv, db: db, h: srv.Handler()}
	const path = "/api/hosts/local/addons/restic-snapshots"
	get := func(want string) {
		t.Helper()
		if w := e.req("GET", path, "", "tok-admin"); w.Code != 200 || !strings.Contains(w.Body, want) {
			t.Fatalf("get: %d %s, want %s", w.Code, w.Body, want)
		}
	}
	put := func(on string, code int) string {
		t.Helper()
		w := e.req("PUT", path, `{"on":`+on+`}`, "tok-admin")
		if w.Code != code {
			t.Fatalf("put %s: %d %s", on, w.Code, w.Body)
		}
		return w.Body
	}

	get(`"on":false`)
	put("true", 204)
	if !strings.Contains(h.env, "RESTIC_SNAPSHOTS_DIR=/srv/moorage/data/snapshots") || !strings.Contains(h.env, "RESTIC_PASSWORD=x") || h.ups != 1 {
		t.Fatalf("on: env %q, restarts %d", h.env, h.ups)
	}
	get(`"on":true`)
	put("false", 204)
	if strings.Contains(h.env, "RESTIC_SNAPSHOTS_DIR") || !strings.Contains(h.env, "RESTIC_PASSWORD=x") {
		t.Fatalf("off must leave the empty volume of the template: %q", h.env)
	}

	h.data = "" // Moorage's data is a named volume
	put("true", 409)
	h.data, h.compose = "/srv/moorage/data", "services:\n  restic:\n    image: restic\n" // old add-on
	if body := put("true", 409); !strings.Contains(body, "add it again") {
		t.Fatalf("old template: %s", body)
	}
	if strings.Contains(h.env, "RESTIC_SNAPSHOTS_DIR") || h.ups != 2 {
		t.Fatalf("a refused switch changed something: %q, restarts %d", h.env, h.ups)
	}
}
