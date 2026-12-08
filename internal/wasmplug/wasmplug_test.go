package wasmplug

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// build compiles a Go program to a WASI module.
func build(t *testing.T, pkg string) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "plugin.wasm")
	cmd := exec.Command("go", "build", "-o", out, pkg)
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, b)
	}
	wasm, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return wasm
}

func TestExamplePlugin(t *testing.T) {
	ctx := context.Background()
	wasm := build(t, "../../examples/wasm-plugin")
	if err := Check(ctx, wasm); err != nil {
		t.Fatal(err)
	}
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = r.Method + " " + string(b)
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	run := func(allow []string, input string) string {
		out, err := Run(ctx, Module{Wasm: wasm, Allow: allow}, []byte(input))
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if out := run([]string{host}, `{"type":"notify","title":"Down","text":"db","config":{"url":"`+srv.URL+`"}}`); !strings.Contains(out, `"ok":true`) || got != "POST Down\ndb" {
		t.Errorf("notify: %s, server got %q", out, got)
	}
	got = ""
	if out := run(nil, `{"type":"check","target":"`+srv.URL+`"}`); !strings.Contains(out, "not on this plugin's list") || got != "" {
		t.Errorf("not allowed: %s, server got %q", out, got)
	}
	if out := run([]string{"169.254.169.254"}, `{"type":"check","target":"http://169.254.169.254/"}`); !strings.Contains(out, "blocked") {
		t.Errorf("metadata address: %s", out)
	}
	if _, err := Run(ctx, Module{Wasm: wasm}, []byte("nonsense")); err == nil || !strings.Contains(err.Error(), "bad input") {
		t.Errorf("failure: %v", err)
	}
}

func TestSandboxLimits(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	for name, c := range map[string]struct{ body, want string }{
		"memory":     {`s := [][]byte{}; for { b := make([]byte, 1<<20); b[0] = 1; s = append(s, b); if len(s) > 100 { println(len(s)); return } }`, "failed"},
		"filesystem": {`_, err := os.ReadFile("/etc/passwd"); if err != nil { print("denied"); os.Exit(1) }`, "denied"},
		"forever":    {`for {}`, "ran out of time"},
	} {
		src := filepath.Join(dir, name+".go")
		if err := os.WriteFile(src, []byte("package main\nimport \"os\"\nvar _ = os.Exit\nfunc main() {"+c.body+"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Run(ctx, Module{Wasm: build(t, src)}, nil); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	if err := Check(ctx, []byte("not wasm")); err == nil {
		t.Error("garbage accepted")
	}
}

func TestAllowed(t *testing.T) {
	for _, c := range []struct {
		allow, url string
		want       bool
	}{
		{"example.com", "https://example.com/x", true},
		{"example.com", "http://example.com:8080/", true},
		{"example.com:443", "https://example.com/", true},
		{"example.com:443", "http://example.com/", false},
		{"example.com", "https://evil.example.com/", false},
		{"example.com", "https://example.com.evil.net/", false},
		{"example.com", "https://example.com@evil.net/", false},
	} {
		u, _ := url.Parse(c.url)
		if got := Allowed([]string{c.allow}, u); got != c.want {
			t.Errorf("%s %s = %v", c.allow, c.url, got)
		}
	}
}
