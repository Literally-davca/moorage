package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"moorage/internal/cli/client"
	"moorage/internal/engine"
)

func TestHistoryDiffViewAndRollback(t *testing.T) {
	m := NewModel("unix:///data/moorage.sock", "0.1.7", "local")
	m.Stacks = []client.StackSummary{{Name: "web", Status: "up", Managed: true}}
	m.Pane, m.Tab = PaneRight, TabHistory
	m.Versions = []client.Version{{Hash: strings.Repeat("a", 40), Short: "aaaaaaa", Message: "Edit compose.yaml"}}

	cmd, _ := m.HandleKey(KeyEvent{Kind: KeyEnter})
	if !m.HistDiffOpen || cmd.LoadVersion != m.Versions[0].Hash || m.Confirm != nil {
		t.Fatalf("Enter should open the diff, not a rollback: open=%v cmd=%+v confirm=%v", m.HistDiffOpen, cmd, m.Confirm)
	}
	if got := strings.Join(renderHistoryTab(m), "\n"); !strings.Contains(got, "Loading diff") {
		t.Fatalf("diff while loading: %q", got)
	}
	m.HistDiff = &client.Version{Diff: []engine.FileDiff{{Name: "compose.yaml", Status: "modified", Hunks: []engine.Hunk{{NewStart: 3, Lines: []engine.DiffLine{
		{Op: "-", Text: "image: nginx:1.27"}, {Op: "+", Text: "image: nginx:1.29"},
	}}}}}}
	got := strings.Join(renderHistoryTab(m), "\n")
	if !strings.Contains(got, fgRed+"- image: nginx:1.27") || !strings.Contains(got, fgGreen+"+ image: nginx:1.29") {
		t.Fatalf("diff colours: %q", got)
	}

	m.HandleKey(KeyEvent{Kind: KeyRune, Rune: 'R'})
	if m.Confirm == nil || m.Confirm.Action != "rollback" || m.Confirm.Hash != m.Versions[0].Hash {
		t.Fatalf("R in the diff should ask to roll back: %+v", m.Confirm)
	}
	m.Confirm = nil
	m.HandleKey(KeyEvent{Kind: KeyEsc})
	if m.HistDiffOpen {
		t.Fatal("Esc should close the diff")
	}
	// outside the diff R still refreshes
	if cmd, _ := m.HandleKey(KeyEvent{Kind: KeyRune, Rune: 'R'}); !cmd.Refresh || m.Confirm != nil {
		t.Fatalf("R outside the diff: %+v", cmd)
	}
}

func TestStackChecksOnlyThisStack(t *testing.T) {
	var checks []client.Check
	if err := json.Unmarshal([]byte(`[
		{"id":1,"name":"site","kind":"http","target":"https://x"},
		{"id":2,"name":"web up","kind":"stack","hostId":"local","stack":"web"},
		{"id":3,"name":"web on vps","kind":"stack","hostId":"vps","stack":"web"},
		{"id":4,"name":"both","kind":"stack","settings":{"stacks":[{"hostId":"local","stack":"db"},{"hostId":"local","stack":"web"}]}}
	]`), &checks); err != nil {
		t.Fatal(err)
	}
	m := NewModel("unix:///data/moorage.sock", "0.1.7", "local")
	m.Stacks = []client.StackSummary{{Name: "web", Status: "up"}}
	m.Checks = checks
	var ids []int64
	for _, c := range m.StackChecks() {
		ids = append(ids, c.ID)
	}
	if len(ids) != 2 || ids[0] != 2 || ids[1] != 4 {
		t.Fatalf("stack checks = %v, want [2 4]", ids)
	}

	m.Checks = checks[:1]
	if got := strings.Join(renderChecksTab(m), "\n"); !strings.Contains(got, "No checks watch this stack") {
		t.Fatalf("empty state: %q", got)
	}
}
