package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

func TestSweepOrphanHostShells(t *testing.T) {
	var mu sync.Mutex
	var lastFilter string
	var removed []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if i := strings.Index(p[1:], "/"); strings.HasPrefix(p, "/v1.") && i > 0 {
			p = p[i+1:]
		}
		switch {
		case r.Method == http.MethodGet && p == "/containers/json":
			mu.Lock()
			lastFilter = r.URL.Query().Get("filters")
			mu.Unlock()
			items := []container.Summary{
				{ID: "hs-run", State: "running", Labels: map[string]string{LabelRole: RoleHostShell}},
				{ID: "hs-exit", State: "exited", Labels: map[string]string{LabelRole: RoleHostShell}},
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(items)
		case r.Method == http.MethodDelete && strings.HasPrefix(p, "/containers/"):
			id := strings.TrimPrefix(p, "/containers/")
			mu.Lock()
			removed = append(removed, id)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli, err := client.New(client.WithHost("tcp://"+strings.TrimPrefix(srv.URL, "http://")), client.WithAPIVersion("1.41"))
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()

	e := &Engine{api: cli}
	n := e.SweepOrphanHostShells(context.Background())
	if n != 2 {
		t.Fatalf("SweepOrphanHostShells removed %d, want 2", n)
	}
	mu.Lock()
	filter := lastFilter
	gotRemoved := append([]string(nil), removed...)
	mu.Unlock()
	if !strings.Contains(filter, RoleHostShell) || strings.Contains(filter, "exited") {
		t.Fatalf("unexpected filter at startup sweep: %q", filter)
	}
	slices.Sort(gotRemoved)
	if !slices.Equal(gotRemoved, []string{"hs-exit", "hs-run"}) {
		t.Fatalf("removed = %v, want [hs-exit hs-run]", gotRemoved)
	}

	// Regular helper sweep on launch still filters to exited only.
	e.sweepHostShellHelpers(context.Background())
	mu.Lock()
	filterAfter := lastFilter
	mu.Unlock()
	if !strings.Contains(filterAfter, "exited") {
		t.Fatalf("launch sweep must filter exited only, got %q", filterAfter)
	}
}
