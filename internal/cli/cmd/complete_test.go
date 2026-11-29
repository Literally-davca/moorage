package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"moorage/internal/cli/client"
)

func TestDynamicCompletions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/hosts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"hosts": []client.HostEntry{
					{ID: "local", Name: "Hub", Connected: true},
					{ID: "pi-1", Name: "Raspberry Pi", Connected: true},
				},
			})
		case "/api/hosts/local/stacks":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"stacks": []client.StackSummary{
					{Name: "traefik", Status: "up"},
					{Name: "uptime-kuma", Status: "up"},
				},
			})
		case "/api/hosts/local/stacks/traefik/history":
			_ = json.NewEncoder(w).Encode([]client.Version{
				{Hash: "abcdef1234567", Short: "abcdef1", Message: "Update image"},
			})
		case "/api/checks":
			_ = json.NewEncoder(w).Encode([]client.Check{
				{ID: 42, Name: "Homepage HTTP"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	t.Setenv("MOORAGE_URL", srv.URL)
	t.Setenv("MOORAGE_TOKEN", "mrg_test_token")

	runComplete := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		root := newRootCmd("0.1.7", ServerHooks{})
		root.SetOut(&out)
		root.SetErr(&bytes.Buffer{})
		root.SetArgs(append([]string{"__complete"}, args...))
		if err := root.Execute(); err != nil {
			t.Fatalf("__complete %v failed: %v", args, err)
		}
		return out.String()
	}

	// Stacks completion on stacks status and compose get
	for _, sub := range [][]string{{"stacks", "status", ""}, {"compose", "get", ""}} {
		got := runComplete(sub...)
		if !strings.Contains(got, "traefik\t") || !strings.Contains(got, "uptime-kuma\t") {
			t.Fatalf("__complete %v = %q, want traefik and uptime-kuma", sub, got)
		}
	}

	// Version hash completion on history show <stack> ""
	if got := runComplete("history", "show", "traefik", ""); !strings.Contains(got, "abcdef1\t") {
		t.Fatalf("history show completion = %q", got)
	}

	// Checks completion
	if got := runComplete("checks", "get", ""); !strings.Contains(got, "42\t") {
		t.Fatalf("checks get completion = %q", got)
	}

	// --host flag completion
	if got := runComplete("--host", ""); !strings.Contains(got, "local\t") || !strings.Contains(got, "pi-1\t") {
		t.Fatalf("--host completion = %q", got)
	}

	// Built-in completion scripts for all 4 shells
	for _, sh := range []string{"bash", "zsh", "fish", "powershell"} {
		var out bytes.Buffer
		root := newRootCmd("0.1.7", ServerHooks{})
		root.SetOut(&out)
		root.SetArgs([]string{"completion", sh})
		if err := root.Execute(); err != nil {
			t.Fatalf("completion %s failed: %v", sh, err)
		}
		if out.Len() == 0 {
			t.Fatalf("completion %s produced empty output", sh)
		}
	}

	// Error / unreachable hub yields no error and no completions
	t.Setenv("MOORAGE_URL", "http://127.0.0.1:1")
	got := runComplete("stacks", "status", "")
	if strings.Contains(got, "traefik") {
		t.Fatalf("unreachable server returned completions: %q", got)
	}
}
