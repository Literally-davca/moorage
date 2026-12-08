package tui

import (
	"strings"
	"testing"
)

func TestConfigure(t *testing.T) {
	defer Configure(nil)

	Configure(&Config{Theme: "no-color", Keys: map[string]string{"quit": "x", "up": "q"}})
	if startWarning != "" || fgBuoy != "" || bgSel != ansiReverse {
		t.Fatalf("no-color: %q %q", startWarning, fgBuoy)
	}
	for pressed, want := range map[rune]rune{'x': 'q', 'q': 'u', 'u': 0, 'd': 'd'} {
		if got := translate(pressed); got != want {
			t.Errorf("translate(%q) = %q, want %q", pressed, got, want)
		}
	}
	m := NewModel("", "test", "local")
	if cmd, _ := m.HandleKey(KeyEvent{Kind: KeyRune, Rune: 'x'}); !cmd.Quit {
		t.Error("the remapped key must quit")
	}
	if cmd, _ := m.HandleKey(KeyEvent{Kind: KeyCtrlC}); !cmd.Quit {
		t.Error("Ctrl+C must always quit")
	}
	if footer := renderFooter(m, 200); !strings.Contains(footer, "x quit") || !strings.Contains(footer, "q up") {
		t.Errorf("footer: %s", footer)
	}

	for name, keys := range map[string]map[string]string{
		"conflict": {"up": "d"},
		"unknown":  {"explode": "x"},
		"reserved": {"quit": "1"},
	} {
		Configure(&Config{Keys: keys, Colors: map[string]string{"buoy": "#ff0000"}})
		if startWarning == "" || translate('d') != 'd' || key("quit") != "q" {
			t.Errorf("%s: warning %q", name, startWarning)
		}
		if fgBuoy != "\x1b[38;2;255;0;0m" {
			t.Errorf("%s: color override lost: %q", name, fgBuoy)
		}
	}
	Configure(nil)
	if fgBuoy != calmHarbor["buoy"] || translate('u') != 'u' {
		t.Error("defaults not restored")
	}
}
