package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"moorage/internal/monitor"
	"moorage/internal/notify"
	"moorage/internal/store"
)

// A module uploaded by an admin sends notifications and answers checks once enabled.
func TestPluginUploadNotifyAndCheck(t *testing.T) {
	ctx := context.Background()
	out := filepath.Join(t.TempDir(), "p.wasm")
	cmd := exec.Command("go", "build", "-o", out, "../../examples/wasm-plugin")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, b)
	}
	wasm, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Method }))
	defer target.Close()
	host := strings.TrimPrefix(target.URL, "http://")

	e := newMaintEnv(t)
	body, _ := json.Marshal(map[string]any{"name": "example", "wasm": base64.StdEncoding.EncodeToString(wasm), "allow": []string{host}})
	if r := e.req("POST", "/api/plugins", string(body), "tok-viewer"); r.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d %s", r.Code, r.Body)
	}
	if r := e.req("POST", "/api/plugins", `{"name":"bad","wasm":"aGVsbG8="}`, "tok-admin"); r.Code != http.StatusBadRequest {
		t.Fatalf("garbage: %d %s", r.Code, r.Body)
	}
	if r := e.req("POST", "/api/plugins", string(body), "tok-admin"); r.Code != http.StatusNoContent {
		t.Fatalf("upload: %d %s", r.Code, r.Body)
	}
	cfg := notify.Config{Plugin: "example", URL: target.URL}
	msg := notify.Message{Status: "test", Title: "Hello"}
	if err := notify.Send(ctx, "plugin", cfg, msg); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Fatalf("a new plugin must be off: %v", err)
	}
	check := store.Check{Kind: monitor.KindPlugin, Target: target.URL, Timeout: 30, Settings: `{"plugin":"example"}`}
	if o := monitor.Probe(ctx, check, nil); !o.Unknown || o.OK {
		t.Fatalf("a plugin that can't run is unknown, not down: %+v", o)
	}
	if r := e.req("PUT", "/api/plugins/example", `{"enabled":true,"allow":["`+host+`"]}`, "tok-admin"); r.Code != http.StatusNoContent {
		t.Fatalf("enable: %d %s", r.Code, r.Body)
	}
	if err := notify.Send(ctx, "plugin", cfg, msg); err != nil || got != "POST" {
		t.Fatalf("notify: %v %q", err, got)
	}
	if o := monitor.Probe(ctx, check, nil); !o.OK || o.Unknown {
		t.Fatalf("check: %+v", o)
	}
	// the API accepts the kind (saving would need a started monitor, so only try it)
	r := e.req("POST", "/api/checks/test", `{"name":"p","kind":"plugin","target":"`+target.URL+`","interval":60,"timeout":30,"retries":1,"settings":{"plugin":"example"}}`, "tok-admin")
	if r.Code != http.StatusOK || !strings.Contains(r.Body, `"ok":true`) {
		t.Fatalf("check test: %d %s", r.Code, r.Body)
	}
	check.Name, check.Interval, check.Retries = "p", 60, 1
	if _, err := e.db.SaveCheck(ctx, check); err != nil {
		t.Fatal(err)
	}
	if r := e.req("DELETE", "/api/plugins/example", "", "tok-admin"); r.Code != http.StatusConflict || !strings.Contains(r.Body, "check p") {
		t.Fatalf("delete while used: %d %s", r.Code, r.Body)
	}
}
