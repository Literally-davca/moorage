package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"moorage/internal/cli/client"
)

func TestModelNavigationFilterAndConfirm(t *testing.T) {
	m := NewModel("unix:///data/moorage.sock", "0.1.4", "local")
	m.Hosts = []client.HostEntry{{ID: "local", Name: "Hub", Connected: true}}
	m.Stacks = []client.StackSummary{
		{Name: "traefik", Status: "up", Running: 1, Total: 1, Managed: true},
		{Name: "abc-uuid-123", DisplayName: "Plausible", Status: "up", Running: 3, Total: 3, Managed: true},
	}

	// Move down to Plausible
	cmd, redraw := m.HandleKey(KeyEvent{Kind: KeyRune, Rune: 'j'})
	if !redraw || !cmd.LoadStack || m.Selected != 1 {
		t.Fatalf("expected cursor=1 + LoadStack, got sel=%d cmd=%+v", m.Selected, cmd)
	}

	// Prompt restart -> confirm modal -> accept
	_, redraw = m.HandleKey(KeyEvent{Kind: KeyRune, Rune: 'r'})
	if !redraw || m.Confirm == nil || m.Confirm.Action != "restart" {
		t.Fatalf("expected restart confirm dialog, got %+v", m.Confirm)
	}
	cmd, _ = m.HandleKey(KeyEvent{Kind: KeyRune, Rune: 'y'})
	if cmd.RunOp == nil || cmd.RunOp.Action != "restart" || cmd.RunOp.Stack != "abc-uuid-123" {
		t.Fatalf("expected RunOp restart, got %+v", cmd.RunOp)
	}

	// Filter by Coolify DisplayName
	m.HandleKey(KeyEvent{Kind: KeyRune, Rune: '/'})
	for _, r := range "plaus" {
		m.HandleKey(KeyEvent{Kind: KeyRune, Rune: r})
	}
	if got := m.FilteredStacks(); len(got) != 1 || got[0].Name != "abc-uuid-123" {
		t.Fatalf("expected Plausible match, got %+v", got)
	}
	m.HandleKey(KeyEvent{Kind: KeyEsc})
	if m.FilterMode || m.FilterText != "" {
		t.Fatalf("expected filter cleared on Esc")
	}

	// Render both wide and compact layouts cleanly
	wide := Render(m, 120, 36)
	if !strings.Contains(wide, "Plausible") || !strings.Contains(wide, "traefik") {
		t.Fatalf("wide render missing stack names")
	}
	compact := Render(m, 72, 22)
	if !strings.Contains(compact, "Moorage CLI") {
		t.Fatalf("compact render missing header")
	}
}

func TestPadRightANSIAndRenderWidths(t *testing.T) {
	colored := fgGreen + "●" + ansiReset + " very-long-stack-name-with-unicode-český"
	padded := padRight(colored, 20)
	if got := visibleWidth(padded); got != 20 {
		t.Fatalf("visibleWidth(padRight(colored, 20)) = %d, want 20 (%q)", got, padded)
	}
	if !strings.HasSuffix(padded, ansiReset) {
		t.Fatalf("truncated colored string must close with ansiReset: %q", padded)
	}

	m := NewModel("unix:///data/moorage.sock", "0.1.7", "local")
	m.Hosts = []client.HostEntry{{ID: "local", Name: "hub", Connected: true}}
	m.Stacks = []client.StackSummary{
		{Name: "a-very-long-stack-name-that-overflows-narrow-left-pane", Status: "up", Running: 2, Total: 2, Managed: true},
		{Name: "db", Status: "down", Running: 0, Total: 1, Managed: true},
	}
	m.Detail = &client.Stack{
		StackSummary: m.Stacks[0],
		Containers: []client.Container{
			{ID: "cid-1", Name: "web-1", Service: "web", State: "running", Health: "none", Image: "nginx:1.27"},
		},
	}

	for _, dims := range [][2]int{{110, 30}, {75, 20}} {
		frame := Render(m, dims[0], dims[1])
		if strings.Contains(frame, "running(none)") {
			t.Fatalf("health \"none\" must not render in %dx%d frame", dims[0], dims[1])
		}
		lines := strings.Split(strings.TrimSuffix(frame, "\x1b[K"), "\r\n")
		for idx, ln := range lines {
			clean := strings.TrimSuffix(ln, "\x1b[K")
			if vw := visibleWidth(clean); vw != dims[0] {
				t.Fatalf("%dx%d line %d visibleWidth=%d, want %d: %q", dims[0], dims[1], idx, vw, dims[0], clean)
			}
		}
	}
}

func TestDecodeAndRenderStats(t *testing.T) {
	raw := `[{"id":"ctr-123","cpu":12.5,"memUsed":52428800,"memLimit":134217728},{"id":"ctr-456","cpu":0,"memUsed":0,"memLimit":0,"cpuNote":"n/a","memNote":"n/a"}]`
	var stats []client.ContainerStat
	if err := json.Unmarshal([]byte(raw), &stats); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	m := NewModel("http://hub", "0.1.7", "local")
	m.Detail = &client.Stack{
		StackSummary: client.StackSummary{Name: "app", Status: "up", Running: 2, Total: 2, Managed: true},
		Containers: []client.Container{
			{ID: "ctr-123", Name: "app-web-1", Service: "web", State: "running", Health: "healthy", Image: "nginx:1.27"},
			{ID: "ctr-456", Name: "app-worker-1", Service: "worker", State: "running", Health: "none", Image: "busybox:1.36"},
		},
	}
	for _, st := range stats {
		m.Stats[st.ID] = st
	}
	lines := renderContainersTab(m)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "12.5%") || !strings.Contains(joined, "50 MiB") {
		t.Fatalf("expected CPU 12.5%% and MEM 50 MiB, got:\n%s", joined)
	}
	if strings.Contains(joined, "running(none)") {
		t.Fatalf("unexpected running(none) in:\n%s", joined)
	}
}
