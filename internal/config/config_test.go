package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMetricsToken(t *testing.T) {
	if v, err := metricsToken(""); err != nil || v != "" {
		t.Errorf("empty: %q %v (the endpoint must stay off)", v, err)
	}
	if _, err := metricsToken("short-token"); err == nil || !strings.Contains(err.Error(), "16") {
		t.Errorf("short token accepted: %v", err)
	}
	if v, err := metricsToken("0123456789abcdef"); err != nil || v != "0123456789abcdef" {
		t.Errorf("16 chars: %q %v", v, err)
	}
	for _, bad := range []string{"0123456789 abcdef", "0123456789abcdef\n", "\t0123456789abcdef"} {
		if _, err := metricsToken(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestFromEnvMetricsToken(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MOORAGE_DATA_DIR", dir+"/data")
	t.Setenv("MOORAGE_STACKS_DIR", dir+"/stacks")
	t.Setenv("MOORAGE_METRICS_TOKEN", "too-short")
	c, err := FromEnv()
	if err != nil || c.MetricsToken != "" || len(c.StartWarnings) == 0 {
		t.Fatalf("short MOORAGE_METRICS_TOKEN should warn and disable endpoint, got err=%v token=%q warns=%v", err, c.MetricsToken, c.StartWarnings)
	}
	t.Setenv("MOORAGE_METRICS_TOKEN", "a-long-enough-metrics-token")
	c, err = FromEnv()
	if err != nil || c.MetricsToken != "a-long-enough-metrics-token" {
		t.Fatalf("%v %q", err, c.MetricsToken)
	}
}

// MOORAGE_PROBES defaults to on, so agents help multi-location checks without extra setup.
func TestFromEnvProbesDefault(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MOORAGE_DATA_DIR", dir+"/data")
	t.Setenv("MOORAGE_STACKS_DIR", dir+"/stacks")
	t.Setenv("MOORAGE_PROBES", "")
	if c, err := FromEnv(); err != nil || !c.Probes {
		t.Fatalf("default: %v %v", c.Probes, err)
	}
	t.Setenv("MOORAGE_PROBES", "false")
	if c, err := FromEnv(); err != nil || c.Probes {
		t.Fatalf("false: %v %v", c.Probes, err)
	}
	t.Setenv("MOORAGE_PROBES", "maybe")
	if _, err := FromEnv(); err == nil {
		t.Fatal("invalid MOORAGE_PROBES accepted")
	}
}

// MOORAGE_TEMPLATES_DIR defaults to <data dir>/templates; it and <data dir>/backups are
// created at start, so an empty folder is the normal state (M17).
func TestFromEnvTemplatesDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MOORAGE_DATA_DIR", dir+"/data")
	t.Setenv("MOORAGE_STACKS_DIR", dir+"/stacks")
	t.Setenv("MOORAGE_TEMPLATES_DIR", "")
	c, err := FromEnv()
	if err != nil || c.TemplatesDir != filepath.Join(dir, "data", "templates") {
		t.Fatalf("default: %q %v", c.TemplatesDir, err)
	}
	for _, d := range []string{c.TemplatesDir, c.BackupsDir} {
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			t.Fatalf("%s must be created: %v", d, err)
		}
	}
	if c.BackupsDir != filepath.Join(dir, "data", "backups") || len(c.DirWarnings) != 0 {
		t.Fatalf("backups %q warnings %v", c.BackupsDir, c.DirWarnings)
	}
	t.Setenv("MOORAGE_TEMPLATES_DIR", dir+"/mine")
	if c, err := FromEnv(); err != nil || c.TemplatesDir != filepath.Join(dir, "mine") {
		t.Fatalf("set: %q %v", c.TemplatesDir, err)
	}
}

// A subfolder that can't be created (here a file is in the way) is a warning, never a
// failed start; an existing folder (e.g. mounted :ro) is left alone.
func TestFromEnvDataSubfolderProblems(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MOORAGE_DATA_DIR", dir+"/data")
	t.Setenv("MOORAGE_STACKS_DIR", dir+"/stacks")
	if err := os.MkdirAll(dir+"/data", 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/data/backups", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MOORAGE_TEMPLATES_DIR", "")
	c, err := FromEnv()
	if err != nil {
		t.Fatalf("a blocked subfolder stopped the start: %v", err)
	}
	if len(c.DirWarnings) != 1 || !strings.Contains(c.DirWarnings[0], "backups") {
		t.Fatalf("warnings: %v", c.DirWarnings)
	}
	if err := ensureDir(c.TemplatesDir); err != nil {
		t.Fatalf("existing folder: %v", err)
	}
}

func TestFromEnvProxy(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MOORAGE_DATA_DIR", dir+"/data")
	t.Setenv("MOORAGE_STACKS_DIR", dir+"/stacks")
	t.Setenv("MOORAGE_TRUSTED_PROXIES", "")
	if c, err := FromEnv(); err != nil || len(c.Proxy.Trusted) != 0 {
		t.Fatalf("off by default: %+v %v", c.Proxy, err)
	}
	t.Setenv("MOORAGE_TRUSTED_PROXIES", "10.0.0.0/8, 192.168.1.5")
	if c, err := FromEnv(); err != nil || len(c.Proxy.Trusted) != 0 || c.Proxy.Err == "" {
		t.Fatalf("trusted proxies without a user header should warn and disable: %+v %v", c.Proxy, err)
	}
	t.Setenv("MOORAGE_PROXY_USER_HEADER", "Remote-User")
	t.Setenv("MOORAGE_PROXY_ADMIN_GROUPS", "admins, ops")
	c, err := FromEnv()
	if err != nil || len(c.Proxy.Trusted) != 2 || c.Proxy.Trusted[1].String() != "192.168.1.5/32" ||
		len(c.Proxy.Roles.AdminGroups) != 2 || c.Proxy.Roles.DefaultRole != "none" || c.Proxy.Err != "" {
		t.Fatalf("%+v %v", c.Proxy, err)
	}
	t.Setenv("MOORAGE_TRUSTED_PROXIES", "10.0.0.0/33")
	if c, err := FromEnv(); err != nil || len(c.Proxy.Trusted) != 0 || c.Proxy.Err == "" {
		t.Fatalf("bad CIDR should warn and disable: %+v %v", c.Proxy, err)
	}
	t.Setenv("MOORAGE_TRUSTED_PROXIES", "10.0.0.1")
	t.Setenv("MOORAGE_PROXY_DEFAULT_ROLE", "admin")
	if c, err := FromEnv(); err != nil || len(c.Proxy.Trusted) != 0 || c.Proxy.Err == "" {
		t.Fatalf("default role admin should warn and disable: %+v %v", c.Proxy, err)
	}
}

func TestM22ConfigMatrix(t *testing.T) {
	dir := t.TempDir()
	base := func() {
		t.Setenv("MOORAGE_DATA_DIR", dir+"/data")
		t.Setenv("MOORAGE_STACKS_DIR", dir+"/stacks")
	}

	// Tolerant bools, quotes, trailing spaces, CRLF
	base()
	t.Setenv("MOORAGE_READ_ONLY", "\"yes\"\r")
	t.Setenv("MOORAGE_TERMINAL", " 'on' ")
	t.Setenv("MOORAGE_PROBES", "no\r")
	t.Setenv("MOORAGE_LISTEN", `":5080" `)
	c, err := FromEnv()
	if err != nil {
		t.Fatalf("tolerant parsing failed: %v", err)
	}
	if !c.ReadOnly || !c.Terminal || c.Probes || c.Listen != ":5080" {
		t.Fatalf("unexpected parsed values: %+v", c)
	}

	// PUID without PGID, quoted PUID, bad update channel, bad non-essential listen
	base()
	t.Setenv("MOORAGE_PUID", `"1000"`)
	t.Setenv("MOORAGE_PGID", "")
	t.Setenv("MOORAGE_UPDATE_CHANNEL", "beta")
	t.Setenv("MOORAGE_AGENT_LISTEN", "badhost")
	c, err = FromEnv()
	if err != nil {
		t.Fatalf("non-essential settings must warn, not fail: %v", err)
	}
	if c.PUID != -1 || c.PGID != -1 || c.UpdateChannel != "stable" || c.AgentListen != "" || len(c.StartWarnings) < 3 {
		t.Fatalf("unexpected fallbacks: PUID=%d PGID=%d ch=%q agent=%q warns=%v", c.PUID, c.PGID, c.UpdateChannel, c.AgentListen, c.StartWarnings)
	}

	// PUID + PGID both quoted -> parsed cleanly
	base()
	t.Setenv("MOORAGE_PUID", `"1000"`)
	t.Setenv("MOORAGE_PGID", "1000\r")
	t.Setenv("MOORAGE_UPDATE_CHANNEL", "pre")
	c, err = FromEnv()
	if err != nil || c.PUID != 1000 || c.PGID != 1000 || c.UpdateChannel != "pre" {
		t.Fatalf("PUID/PGID failed: %d/%d ch=%q err=%v", c.PUID, c.PGID, c.UpdateChannel, err)
	}

	// config.Check without filesystem touch
	errs, warns := Check(map[string]string{
		"MOORAGE_LISTEN":         "badlisten",
		"MOORAGE_UPDATE_CHANNEL": "beta",
		"MOORAGE_METRICS_TOKEN":  "short",
		"MOORAGE_LOG_LEVEL":      "loud",
	})
	if len(errs) != 1 || !strings.Contains(errs[0], "MOORAGE_LISTEN") {
		t.Fatalf("want MOORAGE_LISTEN error, got %v", errs)
	}
	if len(warns) < 3 {
		t.Fatalf("want at least 3 warnings, got %v", warns)
	}
}

// A broken OIDC setting never fails the start; it lands in OIDC.Err.
func TestFromEnvOIDC(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MOORAGE_DATA_DIR", dir+"/data")
	t.Setenv("MOORAGE_STACKS_DIR", dir+"/stacks")
	t.Setenv("MOORAGE_OIDC_ISSUER", "https://idp.example.com")
	t.Setenv("MOORAGE_OIDC_CLIENT_ID", "moorage")
	t.Setenv("MOORAGE_OIDC_SCOPES", "profile email")
	c, err := FromEnv()
	if err != nil || c.OIDC.Err != "" || c.OIDC.Scopes[0] != "openid" || c.OIDC.GroupsClaim != "groups" ||
		!c.OIDC.LocalLogin || c.OIDC.Label != "Sign in with SSO" || c.OIDC.Roles.DefaultRole != "none" {
		t.Fatalf("defaults: %+v %v", c.OIDC, err)
	}
	secret := filepath.Join(dir, "secret")
	os.WriteFile(secret, []byte("from-file\n"), 0o600) //nolint:errcheck
	t.Setenv("MOORAGE_OIDC_CLIENT_SECRET_FILE", secret)
	if c, _ := FromEnv(); c.OIDC.ClientSecret != "from-file" || c.OIDC.Err != "" {
		t.Fatalf("secret file: %+v", c.OIDC)
	}
	t.Setenv("MOORAGE_OIDC_CLIENT_SECRET_FILE", filepath.Join(dir, "missing"))
	t.Setenv("MOORAGE_OIDC_DEFAULT_ROLE", "admin")
	t.Setenv("MOORAGE_OIDC_LOCAL_LOGIN", "maybe")
	c, err = FromEnv()
	if err != nil || !strings.Contains(c.OIDC.Err, "SECRET_FILE") || !strings.Contains(c.OIDC.Err, "DEFAULT_ROLE") || !c.OIDC.LocalLogin {
		t.Fatalf("broken: %+v %v", c.OIDC, err)
	}
}

func TestEnvCasingAndLockReasons(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MOORAGE_DATA_DIR", dir+"/data")
	t.Setenv("MOORAGE_STACKS_DIR", dir+"/stacks")
	t.Setenv("moorage_host_terminal", "true")
	t.Setenv("MOORAGE_HOST_TERMINAL", "false")
	t.Setenv("MOORAGE_TERMINAL", "true")
	c, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	foundCaseWarn := false
	for _, w := range c.StartWarnings {
		if strings.Contains(w, "moorage_host_terminal") && strings.Contains(w, "MOORAGE_HOST_TERMINAL") {
			foundCaseWarn = true
		}
	}
	if !foundCaseWarn {
		t.Fatalf("expected case-sensitivity warning, got %v", c.StartWarnings)
	}
	if c.LockReasons["hostTerminal"] != "false" {
		t.Fatalf("hostTerminal reason = %q, want false", c.LockReasons["hostTerminal"])
	}
	if c.LockReasons["manageExternal"] != "unset" {
		t.Fatalf("manageExternal reason = %q, want unset", c.LockReasons["manageExternal"])
	}
	if c.LockReasons["terminal"] != "enabled" || c.LockReasons["exec"] != "via_terminal" {
		t.Fatalf("terminal/exec reasons = %+v", c.LockReasons)
	}

	t.Setenv("MOORAGE_READ_ONLY", "true")
	c, err = FromEnv()
	if err != nil {
		t.Fatalf("FromEnv read-only: %v", err)
	}
	if c.LockReasons["readOnly"] != "enabled" || c.LockReasons["hostTerminal"] != "read_only" || c.LockReasons["terminal"] != "read_only" {
		t.Fatalf("read-only reasons = %+v", c.LockReasons)
	}

	_, checkWarns := Check(map[string]string{"moorage_host_terminal": "true"})
	if len(checkWarns) == 0 || !strings.Contains(checkWarns[0], "MOORAGE_HOST_TERMINAL") {
		t.Fatalf("Check casing warning missing: %v", checkWarns)
	}
}
