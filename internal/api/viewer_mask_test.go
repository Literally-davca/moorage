package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"moorage/internal/auth"
	"moorage/internal/config"
	"moorage/internal/engine"
	"moorage/internal/host"
	"moorage/internal/stacksnap"
	"moorage/internal/store"
)

// Patch 9A: a viewer never receives .env values, secret variables or internal
// host addresses through the API; an admin sees the real files as before.

func TestMaskEnvAllShapes(t *testing.T) {
	env := "# the password is hunter2\nDB_PASSWORD=hunter2\nPORT=8080\nexport TZ=Europe/Prague\nQUOTED=\"some value\"\nEMPTY=\nBARE_KEY\nmalformed line with secret\n"
	got := maskEnvAll(env)
	for _, leak := range []string{"hunter2", "8080", "Europe/Prague", "some value", "malformed"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q leaked:\n%s", leak, got)
		}
	}
	for _, want := range []string{"DB_PASSWORD=********", "PORT=********", "export TZ=********", "QUOTED=********", "EMPTY=", "BARE_KEY"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if got := maskEnvAll("A=1\r\nB=2\r\n"); strings.Contains(got, "1") || !strings.Contains(got, "A=********") {
		t.Errorf("CRLF env not masked: %q", got)
	}
	if maskEnvAll("") != "" {
		t.Error("empty env must stay empty")
	}
}

func TestMaskComposeForViewerShapes(t *testing.T) {
	env := "DB_PASSWORD=envsecret1\nPLAIN=plainvalue\n"
	compose := `services:
  app:
    image: example/app:1.2.3
    environment:
      DB_PASSWORD: inline-secret
      PLAIN: visible-value
      FROM_ENV: ${DB_PASSWORD}
      WITH_DEFAULT: ${API_TOKEN:-fallback-token}
      PASSTHROUGH:
    command: ["serve", "--token", "cmd-token-1"]
    extra_hosts:
      - "nas:192.168.1.50"
    labels:
      - "traefik.http.routers.app.rule=Host(` + "`app.example.com`" + `)"
      - "api_key=label-secret"
  side:
    image: example/side
    environment:
      - LIST_SECRET=list-secret
      - LIST_PLAIN=list-plain
      - JUST_KEY
  flow:
    image: example/flow
    environment: [FLOW_SECRET=flow-secret, FLOW_PLAIN=flow-plain]
  flowmap:
    image: example/flowmap
    environment: {MAP_SECRET: map-secret, MAP_PLAIN: map-plain}
    build:
      args:
        BUILD_TOKEN: build-secret
        VERSION: 2.0.0
    x-config:
      password: nested-secret
      note: the env secret is envsecret1
`
	got := maskComposeForViewer(compose, env)
	for _, leak := range []string{
		"inline-secret", "visible-value", "fallback-token", "cmd-token-1", "192.168.1.50",
		"label-secret", "list-secret", "list-plain", "flow-secret", "flow-plain",
		"map-secret", "map-plain", "build-secret", "nested-secret", "envsecret1",
	} {
		if strings.Contains(got, leak) {
			t.Errorf("%q leaked:\n%s", leak, got)
		}
	}
	for _, want := range []string{
		"DB_PASSWORD: ********", "FROM_ENV: ${DB_PASSWORD}", "PASSTHROUGH:",
		"app.example.com", "JUST_KEY", "VERSION: 2.0.0", "image: example/app:1.2.3",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestViewerAddressClassification(t *testing.T) {
	internal := []string{"192.168.1.10", "10.0.0.5", "172.17.0.2", "100.101.2.3", "127.0.0.1", "fd00::1", "fe80::1", "localhost", "nas.local", "box.lan", "host.tail1234.ts.net", "singlelabel"}
	for _, h := range internal {
		if !isInternalHost(h) {
			t.Errorf("%s should be internal", h)
		}
	}
	public := []string{"8.8.8.8", "app.example.com", "example.com"}
	for _, h := range public {
		if isInternalHost(h) {
			t.Errorf("%s should be public", h)
		}
	}
	if v := viewerURL("http://192.168.1.10:8080/"); v != "" {
		t.Errorf("internal URL kept: %q", v)
	}
	if v := viewerURL("https://app.example.com/"); v != "https://app.example.com/" {
		t.Errorf("public URL dropped: %q", v)
	}
	if v := viewerURL("https://user:pass@app.example.com/x"); strings.Contains(v, "pass") || strings.Contains(v, "user") {
		t.Errorf("credentials kept: %q", v)
	}
	if got := maskPortString("192.168.1.10:8080:80/tcp"); got != "********:8080:80/tcp" {
		t.Errorf("port bind not masked: %q", got)
	}
	if got := maskPortString("127.0.0.1:8080:80/tcp"); got != "127.0.0.1:8080:80/tcp" {
		t.Errorf("loopback bind changed: %q", got)
	}
	if got := maskPortString("[fd00::1]:8080:80/tcp"); got != "[********]:8080:80/tcp" {
		t.Errorf("ipv6 bind not masked: %q", got)
	}
	if got := maskImageRef("192.168.1.10:5000/app:1"); got != "********/app:1" {
		t.Errorf("internal registry not masked: %q", got)
	}
	if got := maskImageRef("ghcr.io/example/app:1"); got != "ghcr.io/example/app:1" {
		t.Errorf("public registry masked: %q", got)
	}
}

func TestMaskViewerTextLogs(t *testing.T) {
	values := secretValuesOf("DB_PASSWORD=logsecret1\nPORT=8080\n", "")
	line := "connected with logsecret1 from 192.168.1.20 via nas.lan, password=hunter2, Bearer abc.def-123, postgres://app:pw1234@db/app, public 8.8.8.8 stays"
	got := maskViewerText(line, values)
	for _, leak := range []string{"logsecret1", "192.168.1.20", "nas.lan", "hunter2", "abc.def-123", "pw1234"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q leaked: %s", leak, got)
		}
	}
	if !strings.Contains(got, "8.8.8.8") {
		t.Errorf("public address masked: %s", got)
	}
}

func TestMaskVersionDetailForViewer(t *testing.T) {
	v := engine.VersionDetail{
		Content: map[string]string{
			"compose.yaml": "services:\n  app:\n    environment:\n      TOKEN: old-token\n",
			".env":         "DB_PASSWORD=old-secret\nPORT=9090\n",
		},
		Diff: []engine.FileDiff{
			{Name: ".env", Hunks: []engine.Hunk{{Lines: []engine.DiffLine{{Op: "-", Text: "DB_PASSWORD=old-secret"}, {Op: "+", Text: "DB_PASSWORD=new-secret"}}}}},
			{Name: "compose.yaml", Hunks: []engine.Hunk{{Lines: []engine.DiffLine{{Op: "+", Text: "      TOKEN: old-token"}}}}},
		},
	}
	maskVersionDetailForViewer(&v)
	blob, _ := json.Marshal(v)
	for _, leak := range []string{"old-secret", "new-secret", "9090", "old-token"} {
		if strings.Contains(string(blob), leak) {
			t.Errorf("%q leaked in version detail: %s", leak, blob)
		}
	}
	if !strings.Contains(v.Content[".env"], "DB_PASSWORD=********") {
		t.Errorf("env keys lost: %q", v.Content[".env"])
	}
}

// viewerHost is a fake local host with secrets and internal addresses everywhere.
type viewerHost struct {
	host.Host
}

const (
	viewerEnv     = "DB_PASSWORD=env-secret-1\nPORT=8080\nTZ=Europe/Prague\n"
	viewerCompose = "services:\n  app:\n    image: example/app\n    environment:\n      API_TOKEN: compose-secret-1\n      PLAIN: compose-plain-1\n    ports:\n      - \"192.168.1.10:8080:80\"\n    volumes:\n      - /srv/appdata:/data\n      - ./local:/local\n"
)

func (viewerHost) Info(context.Context) engine.HostInfo {
	return engine.HostInfo{
		Name: "box", HostIP: "192.168.1.10", BaseDomain: "home.example.com",
		StacksDir:    "/srv/hoststacks",
		StacksDirs:   []engine.StacksDirEntry{{Path: "/srv/hoststacks", Source: "mount"}, {Path: "/mnt/morestacks", Source: "MOORAGE_EXTRA_STACKS_DIRS"}},
		DataHostPath: "/srv/moorage-data",
		Addresses:    []engine.HostAddress{{ID: "a1", Label: "192.168.1.10", Kind: engine.AddrEthernet, Address: "192.168.1.10", IsDefault: true}},
		Resources: &engine.HostResources{Disks: []engine.DiskUse{
			{Label: "Stacks (/srv/hoststacks)", Path: "/srv/hoststacks", Total: 100, Free: 50},
		}},
		MountMismatches: []engine.MountMismatch{{Source: "/srv/hoststacks", Destination: "/stacks"}},
	}
}

func (viewerHost) PrimaryStacksDir() string { return "/srv/hoststacks" }

func (viewerHost) StacksDirsInfo() []engine.StacksDirEntry {
	return []engine.StacksDirEntry{{Path: "/srv/hoststacks", Source: "mount"}, {Path: "/mnt/morestacks", Source: "MOORAGE_EXTRA_STACKS_DIRS"}}
}

func (viewerHost) Network() (string, string) { return "192.168.1.10", "home.example.com" }

func (viewerHost) HostNet() (string, []engine.HostAddress, string) {
	return "host", []engine.HostAddress{{ID: "d1", Label: "eth0", Kind: engine.AddrEthernet, Address: "192.168.1.10", AutoDetected: true}}, "/srv/moorage-data"
}

func (viewerHost) ListStacks(context.Context) ([]engine.StackSummary, error) {
	return []engine.StackSummary{{
		Name: "app", Managed: true, Status: "up", Running: 1, Total: 1,
		Location: "/srv/hoststacks/app",
		URLs:     []string{"http://192.168.1.10:8080", "https://app.example.com"},
		AltURLs:  []engine.AltURL{{Label: "VPN", Kind: engine.AddrVPN, Address: "100.101.2.3", URL: "http://100.101.2.3:8080"}},
	}}, nil
}

func (viewerHost) GetStack(_ context.Context, name string) (engine.Stack, error) {
	return engine.Stack{
		StackSummary: engine.StackSummary{Name: name, Managed: true, Status: "up", Running: 1, Total: 1, Location: "/srv/hoststacks/app"},
		Compose:      viewerCompose,
		Env:          viewerEnv,
		Containers: []engine.Container{{
			Name: "app-1", Service: "app", Image: "example/app", State: "running",
			Ports: []string{"192.168.1.10:8080:80/tcp"},
			URLs:  []string{"http://192.168.1.10:8080"},
		}},
	}, nil
}

func (viewerHost) History(context.Context, string) ([]engine.Version, error) {
	return []engine.Version{{Hash: "abc", Short: "abc", Message: "edit", Files: []string{".env"}}}, nil
}

func (viewerHost) Version(context.Context, string, string) (engine.VersionDetail, error) {
	return engine.VersionDetail{
		Version: engine.Version{Hash: "abc", Short: "abc"},
		Content: map[string]string{".env": viewerEnv, "compose.yaml": viewerCompose},
		Diff: []engine.FileDiff{{Name: ".env", Hunks: []engine.Hunk{{Lines: []engine.DiffLine{
			{Op: "-", Text: "DB_PASSWORD=env-secret-1"},
		}}}}},
	}, nil
}

func (viewerHost) TailLogs(context.Context, string, int) ([]engine.LogLine, error) {
	return []engine.LogLine{{Container: "app-1", Message: "started with env-secret-1 on 192.168.1.10"}}, nil
}

func (viewerHost) QueryLogs(_ context.Context, _ engine.LogOptions, emit func(engine.LogLine)) error {
	emit(engine.LogLine{Container: "app-1", Message: "started with env-secret-1 and compose-secret-1 on 192.168.1.10"})
	return nil
}

func (viewerHost) Validate(context.Context, string, string, string) error { return nil }

func (viewerHost) Containers(context.Context) ([]engine.ContainerInfo, error) {
	return []engine.ContainerInfo{{
		Container:  engine.Container{Name: "app-1", Service: "app", Image: "example/app", State: "exited"},
		Project:    "app",
		WorkingDir: "/srv/hoststacks/app",
	}}, nil
}

func (viewerHost) ContainerAction(context.Context, string, string, string) (engine.OpInfo, error) {
	return engine.OpInfo{}, nil
}
func (viewerHost) ExternalStackAction(context.Context, string, string, string) (engine.OpInfo, error) {
	return engine.OpInfo{}, nil
}

func (viewerHost) ListSnapshots(context.Context, string) ([]stacksnap.Manifest, error) {
	return []stacksnap.Manifest{{
		ID: "snap1", Stack: "app", Kind: "manual", Mode: "full",
		Parts: []stacksnap.Part{
			{Name: "binds/0", Kind: stacksnap.PartBind, Source: "/srv/appdata", Target: "/data"},
			{Name: "volumes/appdata", Kind: stacksnap.PartVolume, Source: "appdata", Target: "/data"},
		},
	}}, nil
}

func (viewerHost) SnapshotPlan(context.Context, string, string) (engine.SnapshotPlan, error) {
	return engine.SnapshotPlan{}, nil
}
func (viewerHost) CreateSnapshot(context.Context, string, engine.SnapshotRequest) (engine.OpInfo, error) {
	return engine.OpInfo{}, nil
}
func (viewerHost) RestoreSnapshot(context.Context, string, string, engine.RestoreRequest) (engine.OpInfo, error) {
	return engine.OpInfo{}, nil
}
func (viewerHost) DeleteSnapshot(context.Context, string, string) error { return nil }
func (viewerHost) PinSnapshot(context.Context, string, string, bool) error {
	return nil
}
func (viewerHost) SnapshotConfig(context.Context, string, string) (string, string, error) {
	return "", "", nil
}
func (viewerHost) DownloadSnapshot(context.Context, string, string, io.Writer) (stacksnap.Manifest, error) {
	return stacksnap.Manifest{}, nil
}
func (viewerHost) ImportSnapshot(context.Context, string, io.Reader) (stacksnap.Manifest, error) {
	return stacksnap.Manifest{}, nil
}

func newViewerEnv(t *testing.T) *auditEnv {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	createTestUserSession(t, db, "admin", "admin", "tok-admin")
	createTestUserSession(t, db, "viewer", "viewer", "tok-viewer")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a, err := auth.New(db, log)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		PUID: -1, PGID: -1,
		Env: map[string]string{"MOORAGE_DEFAULT_TZ": "Europe/Prague", "MOORAGE_ACME_EMAIL": "admin@example.com"},
	}
	reg := host.NewRegistry(viewerHost{}, "box", false, db)
	srv := New(cfg, a, db, reg, nil, nil, log, "test")
	return &auditEnv{db: db, srv: srv, h: srv.Handler()}
}

var viewerLeaks = []string{
	"env-secret-1", "compose-secret-1", "compose-plain-1", "192.168.1.10",
	"100.101.2.3", "home.example.com", "Europe/Prague", "admin@example.com",
	"shared-secret-1", "shared-plain-1",
	"/srv/hoststacks", "/mnt/morestacks", "/srv/moorage-data", "/srv/appdata", "/srv/extra-bind",
}

func assertNoLeaks(t *testing.T, what, body string) {
	t.Helper()
	for _, leak := range viewerLeaks {
		if strings.Contains(body, leak) {
			t.Errorf("%s leaked %q:\n%s", what, leak, body)
		}
	}
}

func TestViewerMaskingAPI(t *testing.T) {
	e := newViewerEnv(t)
	ctx := context.Background()
	if _, err := e.db.UpsertSharedVar(ctx, store.SharedVar{Key: "SHARED_SECRET", Value: "shared-secret-1", Secret: true}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.UpsertSharedVar(ctx, store.SharedVar{Key: "SHARED_PLAIN", Value: "shared-plain-1"}, true); err != nil {
		t.Fatal(err)
	}
	if err := e.db.SetSetting(ctx, stackSnapKey("local", "app"),
		`{"beforeUpdates":true,"extraBinds":["/srv/extra-bind"]}`); err != nil {
		t.Fatal(err)
	}
	if err := e.db.SetSetting(ctx, store.HostAddressesKey("local"),
		`[{"id":"m1","label":"192.168.1.10","kind":"ethernet","address":"192.168.1.10","isDefault":true}]`); err != nil {
		t.Fatal(err)
	}

	paths := []string{
		"/api/hosts",
		"/api/hosts/local/info",
		"/api/hosts/local/stacks",
		"/api/hosts/local/stacks/app",
		"/api/hosts/local/stacks/app/history/abc",
		"/api/hosts/local/addresses",
		"/api/settings/shared-vars",
		"/api/hosts/local/logs/history?stack=app",
		"/api/hosts/local/logs/download?stack=app",
		"/api/hosts/local/service-links",
		"/api/hosts/local/containers",
		"/api/hosts/local/stacks/app/snapshots",
	}
	for _, path := range paths {
		w := e.req("GET", path, "", "tok-viewer")
		if w.Code != http.StatusOK {
			t.Fatalf("viewer GET %s: %d %s", path, w.Code, w.Body)
		}
		assertNoLeaks(t, "viewer GET "+path, w.Body.String())
	}

	// The stack detail keeps keys and the mask, so the UI can show the shape.
	w := e.req("GET", "/api/hosts/local/stacks/app", "", "tok-viewer")
	for _, want := range []string{"DB_PASSWORD=********", "PORT=********", "API_TOKEN: ********"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("viewer stack detail missing %q:\n%s", want, w.Body)
		}
	}
	for _, want := range []string{`"location":"app"`, "./local:/local"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("viewer stack detail missing %q:\n%s", want, w.Body)
		}
	}
	// Public service links stay.
	w = e.req("GET", "/api/hosts/local/stacks", "", "tok-viewer")
	if !strings.Contains(w.Body.String(), "https://app.example.com") {
		t.Errorf("viewer lost the public link:\n%s", w.Body)
	}

	// Admin responses are unchanged.
	w = e.req("GET", "/api/hosts/local/stacks/app", "", "tok-admin")
	for _, want := range []string{"env-secret-1", "compose-secret-1", "192.168.1.10"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("admin stack detail lost %q:\n%s", want, w.Body)
		}
	}
	w = e.req("GET", "/api/hosts", "", "tok-admin")
	for _, want := range []string{"/srv/hoststacks", "/mnt/morestacks", "/srv/moorage-data"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("admin hosts lost %q:\n%s", want, w.Body)
		}
	}
	w = e.req("GET", "/api/hosts/local/stacks/app/snapshots", "", "tok-admin")
	if !strings.Contains(w.Body.String(), "/srv/appdata") || !strings.Contains(w.Body.String(), "/srv/extra-bind") {
		t.Errorf("admin snapshots lost paths:\n%s", w.Body)
	}
	w = e.req("GET", "/api/settings/shared-vars", "", "tok-admin")
	if !strings.Contains(w.Body.String(), "shared-plain-1") || strings.Contains(w.Body.String(), "shared-secret-1") {
		t.Errorf("admin shared vars changed:\n%s", w.Body)
	}
	w = e.req("GET", "/api/hosts/local/logs/history?stack=app", "", "tok-admin")
	if !strings.Contains(w.Body.String(), "env-secret-1") {
		t.Errorf("admin logs masked:\n%s", w.Body)
	}

	// Masked values can never be saved back by a viewer: every save is admin-only.
	saves := []struct{ method, path, body string }{
		{"PUT", "/api/hosts/local/stacks/app", `{"compose":"x","env":"DB_PASSWORD=********"}`},
		{"POST", "/api/hosts/local/stacks", `{"name":"new","compose":"x","env":""}`},
		{"POST", "/api/settings/shared-vars", `{"key":"SHARED_PLAIN","value":"********"}`},
		{"PUT", "/api/hosts/local/addresses", `{"addresses":[]}`},
		{"POST", "/api/hosts/local/stacks/app/restore", `{"hash":"abc"}`},
		{"PATCH", "/api/hosts/local", `{"defaultStacksDir":"********"}`},
		{"PUT", "/api/hosts/local/stacks/app/snapshots/settings", `{"extraBinds":["********"]}`},
	}
	for _, sv := range saves {
		if w := e.req(sv.method, sv.path, sv.body, "tok-viewer"); w.Code != http.StatusForbidden {
			t.Errorf("viewer %s %s: %d, want 403", sv.method, sv.path, w.Code)
		}
	}
}

func TestViewerDraftEndpointsMasked(t *testing.T) {
	e := newViewerEnv(t)
	draft, _ := json.Marshal(map[string]any{
		"compose": "services:\n  app:\n    image: example/app\n    environment:\n      API_TOKEN: draft-secret\n      PLAIN: draft-plain\n",
		"env":     "DB_PASSWORD=draft-env-secret\n",
	})
	for _, path := range []string{"/api/hosts/local/stacks/app/env/extract", "/api/hosts/local/stacks/app/validate"} {
		w := e.req("POST", path, string(draft), "tok-viewer")
		if w.Code != http.StatusOK {
			t.Fatalf("viewer POST %s: %d %s", path, w.Code, w.Body)
		}
		for _, leak := range []string{"draft-secret", "draft-plain", "draft-env-secret"} {
			if strings.Contains(w.Body.String(), leak) {
				t.Errorf("viewer POST %s leaked %q:\n%s", path, leak, w.Body)
			}
		}
	}
	w := e.req("POST", "/api/hosts/local/stacks/app/env/extract", string(draft), "tok-admin")
	if !strings.Contains(w.Body.String(), "draft-secret") {
		t.Errorf("admin extract changed:\n%s", w.Body)
	}
}

func TestViewerAssistantToolsMasked(t *testing.T) {
	e := newViewerEnv(t)
	req := httptest.NewRequest("POST", "/api/assistant/chat", nil)
	ctx := context.WithValue(req.Context(), ctxKey{}, auth.User{ID: 2, Username: "viewer", Role: "viewer", Source: "local"})
	tools := e.srv.assistantTools(req.WithContext(ctx), assistantSettings{}, assistantChatReq{})

	stack := tools["get_stack"]
	out, err := stack.Run(context.Background(), json.RawMessage(`{"hostId":"local","stack":"app"}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertNoLeaks(t, "assistant get_stack", out)
	if !strings.Contains(out, "DB_PASSWORD=********") || !strings.Contains(out, "PORT=********") {
		t.Errorf("assistant get_stack lost keys:\n%s", out)
	}

	hosts := tools["list_hosts"]
	out, err = hosts.Run(context.Background(), json.RawMessage(`{}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertNoLeaks(t, "assistant list_hosts", out)
}

// ---- host disk paths ---------------------------------------------------------------

func TestMaskHostPathShapes(t *testing.T) {
	abs := []string{
		"/srv/stacks", "/data", `C:\stacks\app`, "C:/stacks/app", `\\nas\share\app`,
		"~/stacks", "~david/stacks", "file:///srv/stacks",
	}
	for _, p := range abs {
		if got := maskHostPath(p); got != viewerMask {
			t.Errorf("maskHostPath(%q) = %q, want mask", p, got)
		}
	}
	keep := []string{"", "stacks", "./data", "../data", "appdata", "compose.yaml"}
	for _, p := range keep {
		if got := maskHostPath(p); got != p {
			t.Errorf("maskHostPath(%q) = %q, want unchanged", p, got)
		}
	}
	locations := map[string]string{
		"/srv/stacks/app":    "app",
		"/srv/stacks/app/":   "app",
		`C:\stacks\app`:      "app",
		`\\nas\share\app`:    "app",
		"/":                  viewerMask,
		"app":                "app",
		"./app":              "./app",
		"":                   "",
		"/srv/stacks/my-app": "my-app",
	}
	for in, want := range locations {
		if got := maskStackLocation(in); got != want {
			t.Errorf("maskStackLocation(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMaskPathsInTextShapes(t *testing.T) {
	leaks := []string{
		"/srv/appdata", "/home/david/data", `C:\data`, `C:/data`, `\\nas\share`,
		"~/data", "~david/data", "//nas/share", "file:///srv/data", "/data:",
	}
	text := "binds /srv/appdata:/data and /data:/data and C:\\data:/win and C:/data:/win2 " +
		"and \\\\nas\\share:/unc and ~/data:/home and ~david/data:/home2 and //nas/share:/unc2 " +
		"see file:///srv/data and /home/david/data/file.txt failed"
	got := maskPathsInText(text)
	for _, leak := range leaks {
		if strings.Contains(got, leak) {
			t.Errorf("%q leaked: %s", leak, got)
		}
	}
	keep := []string{
		"https://app.example.com/some/path",
		"./local:/local",
		"appdata:/data",
		"example/app:1.2.3",
		"2026/12/28",
		"text/html",
		"${DATA_DIR}/data",
	}
	for _, k := range keep {
		if got := maskPathsInText("x " + k + " y"); !strings.Contains(got, k) {
			t.Errorf("%q changed: %s", k, got)
		}
	}
	if got := maskPathsInText(""); got != "" {
		t.Errorf("empty text changed: %q", got)
	}
}

func TestMaskComposePathsForViewer(t *testing.T) {
	compose := `services:
  app:
    image: example/app
    build:
      context: /srv/build/app
      dockerfile: /srv/build/Dockerfile
    env_file:
      - /srv/secrets/app.env
    volumes:
      - /srv/appdata:/data
      - /data:/single
      - ./local:/local
      - appdata:/named
      - type: bind
        source: /mnt/media
        target: /media
`
	got := maskComposeForViewer(compose, "")
	for _, leak := range []string{"/srv/build", "/srv/secrets", "/srv/appdata", "/mnt/media", "/data:/single"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q leaked:\n%s", leak, got)
		}
	}
	for _, want := range []string{"./local:/local", "appdata:/named", "image: example/app"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
}

func TestMaskStacksDirFieldsDistinct(t *testing.T) {
	dirs := []engine.StacksDirEntry{
		{Path: "/srv/stacks", Source: "mount"},
		{Path: "/mnt/more", Source: "MOORAGE_EXTRA_STACKS_DIRS"},
		{Path: "relative", Source: "default"},
	}
	out, primary, def := maskStacksDirFields(dirs, "/srv/stacks", "/mnt/more")
	if out[0].Path != viewerMask || out[1].Path != viewerMask+" (2)" || out[2].Path != "relative" {
		t.Errorf("masked dirs = %+v", out)
	}
	if primary != out[0].Path || def != out[1].Path {
		t.Errorf("primary/default %q/%q don't match entries %q/%q", primary, def, out[0].Path, out[1].Path)
	}
	if dirs[0].Path != "/srv/stacks" {
		t.Error("input slice mutated (admin cache would be poisoned)")
	}
	out, primary, def = maskStacksDirFields(nil, "", "")
	if out != nil || primary != "" || def != "" {
		t.Errorf("empty fields changed: %v %q %q", out, primary, def)
	}
}

func TestViewerErrorBodyMasked(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusBadGateway, "Docker returned an error: bind source path does not exist: /srv/hoststacks/app")
	}
	rec := httptest.NewRecorder()
	serveAsRole(handler, rec, httptest.NewRequest("GET", "/api/hosts/local/stacks/app", nil), "viewer")
	if rec.Code != http.StatusBadGateway {
		t.Errorf("viewer error status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "/srv/hoststacks") {
		t.Errorf("viewer error leaked path: %s", rec.Body)
	}
	rec = httptest.NewRecorder()
	serveAsRole(handler, rec, httptest.NewRequest("GET", "/api/hosts/local/stacks/app", nil), "admin")
	if !strings.Contains(rec.Body.String(), "/srv/hoststacks/app") {
		t.Errorf("admin error changed: %s", rec.Body)
	}
	// Success responses pass through untouched.
	ok := func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"location": "app"})
	}
	rec = httptest.NewRecorder()
	serveAsRole(ok, rec, httptest.NewRequest("GET", "/api/hosts", nil), "viewer")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"location":"app"`) {
		t.Errorf("viewer success changed: %d %s", rec.Code, rec.Body)
	}
}
