package cmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"moorage/internal/engine"
)

// The server side is encoded with the engine's own types, so a JSON tag drift
// between engine and CLI client (the 0001-01-01 dates) fails here.
func TestHistoryCommands(t *testing.T) {
	hA := strings.Repeat("a", 40)
	hB := strings.Repeat("b", 40)
	at := time.Date(2026, 11, 29, 14, 5, 0, 0, time.Local)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/hosts":
			_ = json.NewEncoder(w).Encode(map[string]any{"hosts": []map[string]any{{"id": "local", "name": "Hub", "connected": true}}})
		case "/api/hosts/local/stacks/web/history":
			_ = json.NewEncoder(w).Encode([]engine.Version{
				{Hash: hB, Short: hB[:7], Message: "Edit compose.yaml", Author: "bob", Time: at},
				{Hash: hA, Short: hA[:7], Message: "Create stack", Author: "ann", Time: at},
			})
		case "/api/hosts/local/stacks/web/history/" + hA:
			_ = json.NewEncoder(w).Encode(engine.VersionDetail{
				Version: engine.Version{Hash: hA, Time: at},
				Content: map[string]string{"compose.yaml": "image: nginx:1.27\n"},
			})
		case "/api/hosts/local/stacks/web/history/" + hB:
			_ = json.NewEncoder(w).Encode(engine.VersionDetail{
				Version: engine.Version{Hash: hB, Time: at},
				Diff: []engine.FileDiff{{Name: "compose.yaml", Status: "modified", Hunks: []engine.Hunk{{NewStart: 1, Lines: []engine.DiffLine{
					{Op: "-", Text: "image: nginx:1.27"}, {Op: "+", Text: "image: nginx:1.29"},
				}}}}},
				Content: map[string]string{"compose.yaml": "image: nginx:1.29\n"},
			})
		case "/api/hosts/local/stacks/web":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "web", "compose": "image: nginx:1.30\n"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	t.Setenv("MOORAGE_URL", srv.URL)
	t.Setenv("MOORAGE_TOKEN", "mrg_test_token")

	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		root := newRootCmd("0.1.7", ServerHooks{})
		root.SetOut(&out)
		root.SetErr(&bytes.Buffer{})
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v failed: %v", args, err)
		}
		return out.String()
	}

	if got := run("history", "list", "web"); !strings.Contains(got, "2026-11-29 14:05") || strings.Contains(got, "0001-01-01") {
		t.Fatalf("history list dates: %q", got)
	}
	// short hash, one revision: what it changed
	if got := run("history", "diff", "web", hB[:7]); !strings.Contains(got, "- image: nginx:1.27") || !strings.Contains(got, "+ image: nginx:1.29") {
		t.Fatalf("diff of one revision: %q", got)
	}
	// two revisions
	if got := run("history", "diff", "web", hA[:7], hB[:7]); !strings.Contains(got, "+ image: nginx:1.29") {
		t.Fatalf("diff of two revisions: %q", got)
	}
	// revision against the live files
	if got := run("history", "diff", "web", hB[:7], "live"); !strings.Contains(got, "+ image: nginx:1.30") {
		t.Fatalf("diff against live: %q", got)
	}
	if got := run("history", "show", "web", hA[:7]); !strings.Contains(got, "image: nginx:1.27") {
		t.Fatalf("history show: %q", got)
	}
}
