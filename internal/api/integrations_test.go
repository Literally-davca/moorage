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
	"moorage/internal/store"
)

type widgetFakeHost struct {
	host.Host
	list []engine.StackSummary
}

func (f widgetFakeHost) Info(context.Context) engine.HostInfo {
	return engine.HostInfo{
		Name: "pi5",
		Resources: &engine.HostResources{
			MemUsedPct: 40.0,
			Disks:      []engine.DiskUse{{Path: "/", UsedPct: 55.0}},
		},
	}
}

func (f widgetFakeHost) ListStacks(context.Context) ([]engine.StackSummary, error) {
	return f.list, nil
}

func (f widgetFakeHost) Stats(context.Context, string) ([]engine.Stat, error) {
	return []engine.Stat{{ID: "web-1", CPU: 3.5, MemUsed: 64 * 1024 * 1024}}, nil
}

func TestWidgetTokenSummaryAndStatusBadge(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	createTestUserSession(t, db, "admin", "admin", "tok-admin")
	createTestUserSession(t, db, "viewer", "viewer", "tok-viewer")

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a, err := auth.New(db, log)
	if err != nil {
		t.Fatal(err)
	}
	fh := widgetFakeHost{list: []engine.StackSummary{
		{Name: "web", Status: "up", Running: 1, Total: 1, Managed: true},
	}}
	reg := host.NewRegistry(fh, "pi5", false, db)
	srv := New(config.Config{}, a, db, reg, nil, nil, log, "test")
	h := srv.Handler()

	// 1. Viewer cannot mint widget tokens or read /api/integrations/summary.
	if w := call(h, "POST", "/api/settings/widget-token", "", "tok-viewer", "127.0.0.1:1", map[string]string{csrfHeader: "1"}); w.Code != http.StatusForbidden {
		t.Fatalf("viewer create widget token = %d, want 403", w.Code)
	}
	if w := call(h, "GET", "/api/integrations/summary", "", "tok-viewer", "127.0.0.1:1", nil); w.Code != http.StatusForbidden {
		t.Fatalf("viewer summary = %d, want 403", w.Code)
	}

	// 2. Admin can preview summary and mint a widget token.
	if w := call(h, "GET", "/api/integrations/summary", "", "tok-admin", "127.0.0.1:1", nil); w.Code != http.StatusOK {
		t.Fatalf("admin preview summary = %d %s", w.Code, w.Body.String())
	}
	w := call(h, "POST", "/api/settings/widget-token", "", "tok-admin", "127.0.0.1:1", map[string]string{csrfHeader: "1"})
	if w.Code != http.StatusOK {
		t.Fatalf("create widget token = %d %s", w.Code, w.Body.String())
	}
	var tokResp struct {
		Token      string `json:"token"`
		Configured bool   `json:"configured"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &tokResp); err != nil {
		t.Fatal(err)
	}
	if !tokResp.Configured || !strings.HasPrefix(tokResp.Token, "mwg_") {
		t.Fatalf("unexpected token response: %+v", tokResp)
	}
	// Stored value in DB must be SHA-256 hash, never plaintext.
	stored, err := db.GetSetting(context.Background(), store.SettingWidgetTokenHash)
	if err != nil || stored == "" || stored == tokResp.Token {
		t.Fatalf("expected hashed widget token in DB, got %q (%v)", stored, err)
	}

	// 3. Bearer widget token reads /api/integrations/summary cleanly without session cookie.
	bearerHdr := map[string]string{"Authorization": "Bearer " + tokResp.Token}
	w = call(h, "GET", "/api/integrations/summary", "", "", "127.0.0.1:1", bearerHdr)
	if w.Code != http.StatusOK {
		t.Fatalf("bearer summary = %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	var sum widgetSummaryResponse
	if err := json.Unmarshal(w.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.Summary.HostsTotal != 1 || sum.Summary.StacksRunning != 1 {
		t.Fatalf("unexpected summary totals: %+v", sum.Summary)
	}
	if strings.Contains(body, tokResp.Token) || strings.Contains(body, "SECRET") || strings.Contains(body, "services:") {
		t.Fatalf("unexpected sensitive data in summary: %s", body)
	}

	// 4. Widget token MUST be rejected on every other API endpoint (narrow scope).
	if w := call(h, "GET", "/api/hosts", "", "", "127.0.0.1:1", bearerHdr); w.Code != http.StatusUnauthorized {
		t.Fatalf("widget token on /api/hosts = %d, want 401", w.Code)
	}
	if w := call(h, "GET", "/api/hosts/local/stacks/web", "", "", "127.0.0.1:1", bearerHdr); w.Code != http.StatusUnauthorized {
		t.Fatalf("widget token on stack detail = %d, want 401", w.Code)
	}

	// 5. Revoking widget token immediately invalidates Bearer access.
	if w := call(h, "DELETE", "/api/settings/widget-token", "", "tok-admin", "127.0.0.1:1", map[string]string{csrfHeader: "1"}); w.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d", w.Code)
	}
	if w := call(h, "GET", "/api/integrations/summary", "", "", "127.0.0.1:1", bearerHdr); w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked widget token = %d, want 401", w.Code)
	}

	// 6. Status SVG badge: 404 for unpublished, 200 valid SVG for published, CSP intact.
	ctx := context.Background()
	unpubID, err := db.SaveStatusPage(ctx, store.StatusPage{Slug: "priv", Title: "Private & Internal", Published: false})
	if err != nil || unpubID == 0 {
		t.Fatalf("SaveStatusPage unpub: %v", err)
	}
	pubID, err := db.SaveStatusPage(ctx, store.StatusPage{Slug: "ops", Title: "Home Lab <Status>", Domain: "status.example.com", Published: true})
	if err != nil || pubID == 0 {
		t.Fatalf("SaveStatusPage pub: %v", err)
	}
	srv.StatusService().Invalidate()

	if w := call(h, "GET", "/status/priv/badge.svg", "", "", "127.0.0.1:1", nil); w.Code != http.StatusNotFound {
		t.Fatalf("unpublished badge = %d, want 404", w.Code)
	}
	w = call(h, "GET", "/status/ops/badge.svg", "", "", "127.0.0.1:1", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("published badge = %d %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/svg+xml") {
		t.Fatalf("badge Content-Type = %q", ct)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("badge CSP = %q", csp)
	}
	svg := w.Body.String()
	if !strings.HasPrefix(svg, "<svg ") || !strings.Contains(svg, "Home Lab &lt;Status&gt;") {
		t.Fatalf("unexpected badge SVG: %s", svg)
	}
	// Custom domain /badge.svg also works when published.
	req, _ := http.NewRequest("GET", "http://status.example.com/badge.svg", nil)
	req.Host = "status.example.com"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "<svg ") {
		t.Fatalf("custom domain badge = %d %s", rec.Code, rec.Body.String())
	}
}

func (f widgetFakeHost) RunAction(_ context.Context, name, action, _ string) (engine.OpInfo, error) {
	return engine.OpInfo{}, nil
}

// The browser extension (separate repo) depends on this auth and on these JSON fields.
func TestSummaryContractForExtension(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a, err := auth.New(db, log)
	if err != nil {
		t.Fatal(err)
	}
	fh := widgetFakeHost{list: []engine.StackSummary{{Name: "web", Status: engine.StatusDown, Total: 1, Self: true}}}
	srv := New(config.Config{}, a, db, host.NewRegistry(fh, "pi5", false, db), nil, nil, log, "test")
	h := srv.Handler()
	if _, err := db.SaveCheck(context.Background(), store.Check{Name: "site", Kind: "http", Target: "http://x", Interval: 60, Timeout: 5, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	get := func(secret, role, scope string) *httptest.ResponseRecorder {
		if _, err := db.CreateAPIToken(context.Background(), store.APIToken{Name: secret, TokenHash: hashAPIToken(secret), Role: role, Scopes: []string{scope}, CreatedBy: "admin"}); err != nil {
			t.Fatal(err)
		}
		return call(h, "GET", "/api/integrations/summary", "", "", "127.0.0.1:1", map[string]string{"Authorization": "Bearer " + secret})
	}
	if w := get("viewer-read", "viewer", "read"); w.Code != http.StatusForbidden {
		t.Fatalf("viewer token = %d, want 403", w.Code)
	}
	if w := get("admin-read", "admin", "read"); w.Code != http.StatusOK {
		t.Fatalf("admin read token = %d %s", w.Code, w.Body.String())
	}
	w := get("admin-deploy", "admin", "deploy")
	if w.Code != http.StatusOK {
		t.Fatalf("admin deploy token = %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Stacks []map[string]any `json:"stacks"`
		Checks []map[string]any `json:"checks"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Stacks) != 1 || len(out.Checks) != 1 {
		t.Fatalf("summary = %s (%v)", w.Body.String(), err)
	}
	for k, want := range map[string]any{"hostId": "local", "name": "web", "state": "stopped", "status": "down", "updateAvailable": false, "self": true, "readOnly": false} {
		if got := out.Stacks[0][k]; got != want {
			t.Errorf("stack %s = %v, want %v", k, got, want)
		}
	}
	// Its buttons: a POST with an extension Origin and no CSRF header, allowed by scope only.
	for secret, want := range map[string]int{"admin-deploy": http.StatusAccepted, "admin-read": http.StatusForbidden} {
		w := call(h, "POST", "/api/hosts/local/stacks/web/actions/restart", "", "", "127.0.0.1:1",
			map[string]string{"Authorization": "Bearer " + secret, "Origin": "chrome-extension://abc"})
		if w.Code != want {
			t.Errorf("restart with %s = %d %s, want %d", secret, w.Code, w.Body.String(), want)
		}
	}
	// Without a monitor the check has no result: "unknown", not a real failure.
	for k, want := range map[string]any{"name": "site", "status": "down", "monitorStatus": "unknown"} {
		if got := out.Checks[0][k]; got != want {
			t.Errorf("check %s = %v, want %v", k, got, want)
		}
	}
}

func TestWidgetSocketHandlerReadOnly(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a, err := auth.New(db, log)
	if err != nil {
		t.Fatal(err)
	}
	fh := widgetFakeHost{list: []engine.StackSummary{{Name: "web", Status: "up", Running: 1, Total: 1, Managed: true}}}
	reg := host.NewRegistry(fh, "pi5", false, db)
	srv := New(config.Config{}, a, db, reg, nil, nil, log, "test")
	h := srv.WidgetSocketHandler()

	if w := call(h, "GET", "/api/integrations/summary", "", "", "unix", nil); w.Code != http.StatusOK {
		t.Fatalf("GET /api/integrations/summary = %d %s, want 200", w.Code, w.Body.String())
	}
	if w := call(h, "POST", "/api/integrations/summary", "", "", "unix", nil); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/integrations/summary = %d, want 405", w.Code)
	}
	for _, path := range []string{"/api/hosts", "/api/settings/widget-token", "/api/stacks", "/"} {
		if w := call(h, "GET", path, "", "", "unix", nil); w.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", path, w.Code)
		}
	}
}
