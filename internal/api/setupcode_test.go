package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"moorage/internal/auth"
	"moorage/internal/config"
	"moorage/internal/engine"
	"moorage/internal/host"
	"moorage/internal/store"
)

type setupFakeHost struct {
	host.Host
	mu    sync.Mutex
	stack engine.Stack
	logs  []engine.LogLine
	err   error
}

func (f *setupFakeHost) Info(context.Context) engine.HostInfo {
	return engine.HostInfo{Name: "box"}
}

func (f *setupFakeHost) ListStacks(context.Context) ([]engine.StackSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return []engine.StackSummary{f.stack.StackSummary}, nil
}

func (f *setupFakeHost) GetStack(context.Context, string) (engine.Stack, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stack, nil
}

func (f *setupFakeHost) TailLogs(_ context.Context, _ string, n int) ([]engine.LogLine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	if n > 0 && len(f.logs) > n {
		return append([]engine.LogLine(nil), f.logs[len(f.logs)-n:]...), nil
	}
	return append([]engine.LogLine(nil), f.logs...), nil
}

func TestSetupCodeAPI(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestUserSession(t, db, "admin", "admin", "tok-admin")
	createTestUserSession(t, db, "viewer", "viewer", "tok-viewer")

	tplRoot := t.TempDir()
	customDir := filepath.Join(tplRoot, "customapp")
	if err := os.MkdirAll(customDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(customDir, "template.yaml"), []byte(`id: customapp
name: Custom App
description: Test custom app
category: Tools
setup:
  - service: app
    label: Provisioning code
    pattern: "INIT_CODE=([A-Z0-9-]+)"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(customDir, "compose.yaml"), []byte("services:\n  app:\n    image: example/customapp:1.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	a, err := auth.New(db, log)
	if err != nil {
		t.Fatal(err)
	}
	fh := &setupFakeHost{
		stack: engine.Stack{
			StackSummary: engine.StackSummary{Name: "qbit", Status: "up", Managed: true, URLs: []string{"http://localhost:8080"}},
			Containers: []engine.Container{
				{Name: "qbit-qbittorrent-1", Service: "qbittorrent", Image: "lscr.io/linuxserver/qbittorrent:4.6.5", State: "running"},
			},
		},
		logs: []engine.LogLine{
			{Container: "qbit-qbittorrent-1", Message: "A temporary password is provided for this session: FIRST_OLD_PASS"},
			{Container: "qbit-qbittorrent-1", Message: "A temporary password is provided for this session: SECOND_NEW_SECRET_99"},
		},
	}
	reg := host.NewRegistry(fh, "box", false, db)
	srv := New(config.Config{TemplatesDir: tplRoot}, a, db, reg, nil, nil, log, "test")
	h := srv.Handler()

	// 1. Viewer is rejected with 403 and never sees setup codes.
	if w := call(h, "GET", "/api/hosts/local/stacks/qbit/setup-code", "", "tok-viewer", "127.0.0.1:1", nil); w.Code != http.StatusForbidden {
		t.Fatalf("viewer code = %d, want 403 (%s)", w.Code, w.Body.String())
	}

	// 2. Admin sees the LAST match plus resolved service URL.
	w := call(h, "GET", "/api/hosts/local/stacks/qbit/setup-code", "", "tok-admin", "127.0.0.1:1", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("admin setup-code = %d %s", w.Code, w.Body.String())
	}
	var got setupCodeResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Code != "SECOND_NEW_SECRET_99" || got.Service != "qbittorrent" || got.URL != "http://localhost:8080" || got.ImageKey == "" {
		t.Fatalf("unexpected setup code response: %+v", got)
	}

	// 3. Done dismisses for this stack + imageKey.
	doneBody, _ := json.Marshal(map[string]string{"imageKey": got.ImageKey})
	if w := call(h, "POST", "/api/hosts/local/stacks/qbit/setup-code/done", string(doneBody), "tok-admin", "127.0.0.1:1", map[string]string{csrfHeader: "1"}); w.Code != http.StatusNoContent {
		t.Fatalf("done = %d %s", w.Code, w.Body.String())
	}
	w = call(h, "GET", "/api/hosts/local/stacks/qbit/setup-code", "", "tok-admin", "127.0.0.1:1", nil)
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if got.Found {
		t.Fatalf("expected card dismissed after Done, got %+v", got)
	}

	// 4. Updating container image invalidates imageKey and reveals new setup code.
	fh.mu.Lock()
	fh.stack.Containers[0].Image = "lscr.io/linuxserver/qbittorrent:5.0.0"
	fh.logs = []engine.LogLine{{Container: "qbit-qbittorrent-1", Message: "A temporary password is provided for this session: THIRD_SECRET_V5"}}
	fh.mu.Unlock()
	w = call(h, "GET", "/api/hosts/local/stacks/qbit/setup-code", "", "tok-admin", "127.0.0.1:1", nil)
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if !got.Found || got.Code != "THIRD_SECRET_V5" {
		t.Fatalf("expected setup code again on image change, got %+v", got)
	}

	// 5. Stopped container -> found: false; old/failing agent log call -> found: false cleanly.
	fh.mu.Lock()
	fh.stack.Containers[0].State = "exited"
	fh.mu.Unlock()
	w = call(h, "GET", "/api/hosts/local/stacks/qbit/setup-code", "", "tok-admin", "127.0.0.1:1", nil)
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Found {
		t.Fatalf("stopped container should yield found:false cleanly, got %d %+v", w.Code, got)
	}

	fh.mu.Lock()
	fh.stack.Containers[0].State = "running"
	fh.err = errors.New("agent too old")
	fh.mu.Unlock()
	w = call(h, "GET", "/api/hosts/local/stacks/qbit/setup-code", "", "tok-admin", "127.0.0.1:1", nil)
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != http.StatusOK || got.Found {
		t.Fatalf("unsupported agent should yield found:false cleanly, got %d %+v", w.Code, got)
	}

	// 6. Template-defined setup rule + Jenkins multiline rule.
	if err := db.SetStackTemplate(context.Background(), "local", "customstack", "local", "customapp"); err != nil {
		t.Fatal(err)
	}
	fh.mu.Lock()
	fh.err = nil
	fh.stack = engine.Stack{
		StackSummary: engine.StackSummary{Name: "customstack", Status: "up", Managed: true},
		Containers:   []engine.Container{{Name: "cs-app-1", Service: "app", Image: "example/customapp:1.0", State: "running"}},
	}
	fh.logs = []engine.LogLine{{Container: "cs-app-1", Message: "boot ok INIT_CODE=ALPHA-7788-BETA"}}
	fh.mu.Unlock()
	w = call(h, "GET", "/api/hosts/local/stacks/customstack/setup-code", "", "tok-admin", "127.0.0.1:1", nil)
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if !got.Found || got.Code != "ALPHA-7788-BETA" || got.Label != "Provisioning code" {
		t.Fatalf("template setup rule failed: %+v", got)
	}

	fh.mu.Lock()
	fh.stack = engine.Stack{
		StackSummary: engine.StackSummary{Name: "jenk", Status: "up", Managed: true},
		Containers:   []engine.Container{{Name: "jenk-jenkins-1", Service: "jenkins", Image: "jenkins/jenkins:lts", State: "running"}},
	}
	fh.logs = []engine.LogLine{
		{Container: "jenk-jenkins-1", Message: "Please use the following password to proceed to installation:"},
		{Container: "jenk-jenkins-1", Message: ""},
		{Container: "jenk-jenkins-1", Message: "0123456789abcdef0123456789abcdef"},
	}
	fh.mu.Unlock()
	w = call(h, "GET", "/api/hosts/local/stacks/jenk/setup-code", "", "tok-admin", "127.0.0.1:1", nil)
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if !got.Found || got.Code != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("jenkins multiline setup rule failed: %+v", got)
	}

	// 7. Extracted secrets must NEVER appear in hub logs or audit log.
	logText := logBuf.String()
	for _, secret := range []string{"SECOND_NEW_SECRET_99", "THIRD_SECRET_V5", "ALPHA-7788-BETA", "0123456789abcdef0123456789abcdef"} {
		if strings.Contains(logText, secret) {
			t.Fatalf("secret %q leaked into slog", secret)
		}
	}
	rows, err := db.AuditEntries(context.Background(), store.AuditFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	rawAudit, _ := json.Marshal(rows)
	for _, secret := range []string{"SECOND_NEW_SECRET_99", "THIRD_SECRET_V5", "ALPHA-7788-BETA"} {
		if strings.Contains(string(rawAudit), secret) {
			t.Fatalf("secret %q leaked into audit log", secret)
		}
	}
}
