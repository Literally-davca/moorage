package hamqtt

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestCommandRules(t *testing.T) {
	c := Config{Commands: true, CommandSecret: "s", CommandStacks: []string{"local/web", "local/db"}}
	check := func(stack, action string, allowed, approval bool) {
		t.Helper()
		if a, p := c.Rule(stack, action); a != allowed || p != approval {
			t.Errorf("%s %s: %v %v", stack, action, a, p)
		}
	}
	// an old configuration keeps restart and update only
	check("local/web", "restart", true, false)
	check("local/web", "update", true, false)
	check("local/web", "stop", false, false)
	check("local/other", "restart", false, false)
	c.CommandActions = []string{}
	check("local/web", "restart", false, false)
	c.CommandActions, c.CommandApproval = []string{"restart", "stop"}, true
	c.CommandRules = map[string]map[string]string{"local/db": {"stop": "off", "restart": "allow", "start": "approve"}}
	check("local/web", "stop", true, true)
	check("local/db", "stop", false, false)
	check("local/db", "restart", true, false)
	check("local/db", "start", true, true)

	c.CommandRules["local/gone"] = map[string]string{"stop": "allow"}
	c.CommandActions = []string{"stop", "nonsense"}
	if err := c.normalizeCommands(); err != nil || len(c.CommandRules) != 1 || len(c.CommandActions) != 1 {
		t.Fatalf("normalize: %v %+v %v", err, c.CommandRules, c.CommandActions)
	}
	c.CommandRules = map[string]map[string]string{"local/db": {"stop": "maybe"}}
	if err := c.normalizeCommands(); err == nil {
		t.Error("an unknown rule was accepted")
	}
}

func TestSwitchModeEntitiesAndPresses(t *testing.T) {
	cfg := Config{Prefix: "ha", Commands: true, CommandSecret: "s", CommandStacks: []string{"local/web"},
		CommandActions: []string{"restart", "start", "stop"}, CommandSwitch: true}
	got := make(chan string, 4)
	p := &Publisher{Command: func(_ context.Context, _, _, action string) error { got <- action; return nil }}
	disc := map[string]string{}
	p.addCommandButtons(disc, cfg, cfg.commandTargets(), StackSnap{HostID: "local", Name: "web"}, "ha/state", map[string]any{}, "ha/avail")
	var kinds []string
	for topic := range disc {
		kinds = append(kinds, strings.Split(topic, "/")[1])
	}
	if len(disc) != 2 || !strings.Contains(strings.Join(kinds, " "), "switch") {
		t.Fatalf("want one restart button and one switch, got %v", disc)
	}
	base := commandBase("ha", "s") + "local_web/"
	press := func(name, payload string) string {
		p.mu.Lock()
		p.lastCommand = nil // not testing the rate limit here
		p.mu.Unlock()
		p.onCommand(cfg, base+name, payload, false)
		select {
		case a := <-got:
			return a
		case <-time.After(200 * time.Millisecond):
			return ""
		}
	}
	if a := press("power", "OFF"); a != "stop" {
		t.Errorf("switch off: %q", a)
	}
	if a := press("power", "ON"); a != "start" {
		t.Errorf("switch on: %q", a)
	}
	for _, bad := range [][2]string{{"stop", "PRESS"}, {"power", "PRESS"}, {"update_images", "PRESS"}} {
		if a := press(bad[0], bad[1]); a != "" {
			t.Errorf("%v ran %q", bad, a)
		}
	}
}
