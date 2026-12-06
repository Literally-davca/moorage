package hamqtt

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

func cmdCfg() Config {
	return Config{Prefix: "ha", Commands: true, CommandSecret: "s3cr3t", CommandStacks: []string{"local/web", "pi/db"}}
}

func TestCommandTargetsDropAmbiguousStacks(t *testing.T) {
	c := Config{Commands: true, CommandSecret: "x", CommandStacks: []string{"a_b/c", "a/b_c", "local/web", "bad", "/x"}}
	got := c.commandTargets()
	if len(got) != 1 || got["local_web"].Stack != "web" {
		t.Fatalf("targets = %v, want only local/web (a_b/c and a/b_c collide)", got)
	}
	if (Config{CommandStacks: []string{"local/web"}}).commandTargets() != nil {
		t.Fatal("commands off must give no targets")
	}
}

func TestNormalizeCommandsAndSecret(t *testing.T) {
	c := Config{BrokerURL: "tcp://b:1883", Commands: true, CommandStacks: []string{" local/web ", "local/web", "pi/db"}}
	if err := c.Normalize(); err != nil {
		t.Fatal(err)
	}
	if len(c.CommandStacks) != 2 || c.CommandStacks[0] != "local/web" {
		t.Fatalf("stacks = %v", c.CommandStacks)
	}
	if err := c.EnsureSecret(); err != nil || len(c.CommandSecret) != 24 {
		t.Fatalf("secret = %q, %v", c.CommandSecret, err)
	}
	old := c.CommandSecret
	_ = c.EnsureSecret()
	if c.CommandSecret != old {
		t.Fatal("secret changed without being asked")
	}
	c.NewSecret = true
	_ = c.EnsureSecret()
	if c.CommandSecret == old || c.NewSecret {
		t.Fatal("NewSecret must make a new secret and clear the flag")
	}
	bad := Config{CommandStacks: []string{"nostack"}}
	if bad.Normalize() == nil {
		t.Fatal("an entry without / must be refused")
	}
}

func TestOnCommandGuards(t *testing.T) {
	cfg := cmdCfg()
	var mu sync.Mutex
	var got []string
	done := make(chan struct{}, 8)
	p := &Publisher{Command: func(_ context.Context, host, stack, action string) error {
		mu.Lock()
		got = append(got, host+"/"+stack+":"+action)
		mu.Unlock()
		done <- struct{}{}
		return nil
	}}
	base := "ha/moorage/cmd/s3cr3t/"
	p.onCommand(cfg, base+"local_web/restart", "PRESS", true)                  // retained: dropped
	p.onCommand(cfg, base+"local_web/restart", "OFF", false)                   // not PRESS
	p.onCommand(cfg, "ha/moorage/cmd/other/local_web/restart", "PRESS", false) // wrong secret
	p.onCommand(cfg, base+"local_other/restart", "PRESS", false)               // not listed
	p.onCommand(cfg, base+"local_web/stop", "PRESS", false)                    // no such action
	p.onCommand(cfg, base+"local_web/update_images", "PRESS", false)           // ok
	p.onCommand(cfg, base+"local_web/restart", "PRESS", false)                 // same stack too soon
	p.onCommand(cfg, base+"pi_db/restart", "PRESS", false)                     // ok, other stack
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("command not run")
		}
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0] != "local/web:update" && got[1] != "local/web:update" {
		t.Fatalf("ran %v, want local/web:update and pi/db:restart only", got)
	}
}

func TestButtonsDiscoveredAndClearedWhenOff(t *testing.T) {
	brk := startFakeBroker(t)
	snap := Snapshot{
		Hosts: []HostSnap{{ID: "local", Name: "pi5", Online: true}},
		Stacks: []StackSnap{
			{HostID: "local", HostName: "pi5", Name: "web", State: "running"},
			{HostID: "local", HostName: "pi5", Name: "other", State: "running"},
			{HostID: "local", HostName: "pi5", Name: "moorage", State: "running", Self: true},
		},
	}
	var mu sync.Mutex
	cfg := Config{BrokerURL: brk.Addr(), Prefix: "ha", Commands: true, CommandSecret: "s3cr3t", CommandStacks: []string{"local/web", "local/moorage"}}
	pub := &Publisher{
		Load:     func(context.Context) (Config, bool, error) { mu.Lock(); defer mu.Unlock(); return cfg, true, nil },
		Collect:  func(context.Context) (Snapshot, error) { return snap, nil },
		Command:  func(context.Context, string, string, string) error { return nil },
		Interval: time.Hour,
	}
	if l := pub.PublishNow(context.Background()); !l.OK {
		t.Fatalf("publish: %+v", l)
	}
	t.Cleanup(func() { pub.disconnect(true) })

	raw, ok := brk.Retained("ha/button/moorage/moorage_local_web_restart/config")
	if !ok || raw == "" {
		t.Fatal("no restart button for the listed stack")
	}
	var disc map[string]any
	_ = json.Unmarshal([]byte(raw), &disc)
	if disc["command_topic"] != "ha/moorage/cmd/s3cr3t/local_web/restart" || disc["payload_press"] != "PRESS" {
		t.Fatalf("button = %v", disc)
	}
	if v, _ := brk.Retained("ha/button/moorage/moorage_local_web_update_images/config"); v == "" {
		t.Fatal("no update button")
	}
	for _, id := range []string{"other", "moorage"} {
		if v, _ := brk.Retained("ha/button/moorage/moorage_local_" + id + "_restart/config"); v != "" {
			t.Fatalf("%s must not get a button", id)
		}
	}
	brk.mu.Lock()
	subs := strings.Join(brk.subs, ",")
	brk.mu.Unlock()
	if subs != "ha/moorage/cmd/s3cr3t/+/+" {
		t.Fatalf("subscribed to %q", subs)
	}

	// commands switched off: the next connection wipes the retained buttons
	mu.Lock()
	cfg.Commands = false
	mu.Unlock()
	if l := pub.PublishNow(context.Background()); !l.OK {
		t.Fatalf("publish after off: %+v", l)
	}
	if v, ok := brk.Retained("ha/button/moorage/moorage_local_web_restart/config"); !ok || v != "" {
		t.Fatalf("button not cleared: %q (%v)", v, ok)
	}
}
