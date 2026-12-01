package tui

import (
	"strings"
	"testing"

	"moorage/internal/cli/client"
)

func TestAskPanelFlow(t *testing.T) {
	m := NewModel("test", "dev", "local")
	m.Stacks = []client.StackSummary{{Name: "app"}}
	m.HandleKey(KeyEvent{Kind: KeyRune, Rune: 'a'})
	if !m.Ask.Open {
		t.Fatal("a must open the panel")
	}
	for _, r := range "why down? q" { // q is text here, not quit
		if cmd, _ := m.HandleKey(KeyEvent{Kind: KeyRune, Rune: r}); cmd.Quit {
			t.Fatal("typing must not quit")
		}
	}
	cmd, _ := m.HandleKey(KeyEvent{Kind: KeyEnter})
	if !cmd.Ask || !m.Ask.Busy || len(m.Ask.History) != 1 || m.Ask.History[0].Text != "why down? q" {
		t.Fatalf("send: %+v %+v", cmd, m.Ask)
	}
	m.applyAskEvent(client.AskEvent{Type: "delta", Text: "Out of "})
	m.applyAskEvent(client.AskEvent{Type: "delta", Text: "memory."})
	m.applyAskEvent(client.AskEvent{Type: "text", Text: "Out of memory.", Streamed: true})
	m.applyAskEvent(client.AskEvent{Type: "action", Action: &client.AskAction{DraftID: 4, Title: "Raise limit", Diff: "-a\n+b"}})
	m.finishAsk(nil)
	if m.Ask.Busy || m.Ask.Draft == nil || m.Ask.Draft.DraftID != 4 || m.Ask.History[1].Text != "Out of memory." {
		t.Fatalf("after answer: %+v", m.Ask)
	}
	out := Render(m, 130, 30)
	if !strings.Contains(out, "Out of memory.") || !strings.Contains(out, "Apply?") {
		t.Fatalf("render misses the answer or the proposal")
	}
	_ = Render(m, 50, 14) // narrow: full-screen panel, must not panic
	cmd, _ = m.HandleKey(KeyEvent{Kind: KeyRune, Rune: 'y'})
	if cmd.DecideDraft != 4 || !cmd.DraftApply || m.Ask.Draft != nil {
		t.Fatalf("y: %+v", cmd)
	}
	cmd, _ = m.HandleKey(KeyEvent{Kind: KeyEsc})
	if m.Ask.Open || cmd.AskCancel {
		t.Fatalf("Esc closes the idle panel: %+v", cmd)
	}
}

func TestWrapText(t *testing.T) {
	got := wrapText("aaaa bbbb cccc", 9)
	if len(got) != 2 || got[0] != "aaaa bbbb" || got[1] != "cccc" {
		t.Fatalf("wrap: %q", got)
	}
}
