package hamqtt

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// ---- command buttons (opt-in) ----------------------------------------------------------
//
// Off by default. With Config.Commands on, every stack listed in Config.CommandStacks gets
// two `button` entities in Home Assistant: Restart and Update images. Pressing one publishes
// PRESS on <prefix>/moorage/cmd/<secret>/<host>_<stack>/<action>. The secret only keeps a
// blind publisher from guessing the topic: the discovery message carries it too, so anyone
// who can read the broker sees it. The real protection is the broker's ACL (docs/home-assistant.md).
// Retained messages are ignored, so a stored PRESS never replays after a reconnect.

const (
	commandRestart = "restart"
	commandUpdate  = "update"
	commandPayload = "PRESS"
	// commandMinGap is the shortest time between two accepted presses on one stack.
	commandMinGap    = 10 * time.Second
	maxCommandStacks = 200
)

type cmdTarget struct{ HostID, Stack string }

func (c Config) commandsOn() bool {
	return c.Commands && c.CommandSecret != "" && len(c.CommandStacks) > 0
}

// commandSig changes whenever the buttons, their secret or their stacks change, so the
// publisher reconnects and subscribes again.
func (c Config) commandSig() string {
	if !c.commandsOn() {
		return ""
	}
	list := append([]string(nil), c.CommandStacks...)
	sort.Strings(list)
	return c.CommandSecret + "|" + strings.Join(list, ",")
}

// commandTargets maps the topic segment <host>_<stack> to the stack. Two stacks that sanitize
// to the same segment are both left out: a press could not tell them apart.
func (c Config) commandTargets() map[string]cmdTarget {
	if !c.commandsOn() {
		return nil
	}
	out := map[string]cmdTarget{}
	dup := map[string]bool{}
	for _, e := range c.CommandStacks {
		h, s, ok := strings.Cut(e, "/")
		if !ok || h == "" || s == "" {
			continue
		}
		k := SanitizeID(h) + "_" + SanitizeID(s)
		if _, seen := out[k]; seen {
			dup[k] = true
			continue
		}
		out[k] = cmdTarget{HostID: h, Stack: s}
	}
	for k := range dup {
		delete(out, k)
	}
	return out
}

// EnsureSecret gives a config with commands on a secret topic segment (or a fresh one when
// asked) and clears the one-shot flag. Called when an admin saves, never on read.
func (c *Config) EnsureSecret() error {
	if c.NewSecret || (c.Commands && c.CommandSecret == "") {
		b := make([]byte, 12)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		c.CommandSecret = hex.EncodeToString(b)
	}
	c.NewSecret = false
	return nil
}

func (c *Config) normalizeCommands() error {
	seen := map[string]bool{}
	list := make([]string, 0, len(c.CommandStacks))
	for _, e := range c.CommandStacks {
		e = strings.TrimSpace(e)
		h, s, ok := strings.Cut(e, "/")
		if !ok || h == "" || s == "" || len(e) > 200 || strings.ContainsAny(e, "\x00\r\n\t") {
			return errors.New("command stacks must look like hostID/stack")
		}
		if !seen[e] {
			seen[e] = true
			list = append(list, e)
		}
	}
	if len(list) > maxCommandStacks {
		return fmt.Errorf("at most %d stacks can have command buttons", maxCommandStacks)
	}
	sort.Strings(list)
	c.CommandStacks = list
	return nil
}

func commandBase(prefix, secret string) string {
	return prefix + "/moorage/cmd/" + secret + "/"
}

func buttonTopics(prefix, hid, sid string) []string {
	return []string{
		discoveryTopic(prefix, "button", stackObjID(hid, sid, "restart")),
		discoveryTopic(prefix, "button", stackObjID(hid, sid, "update_images")),
	}
}

// commandAllowed: the stack is listed, is not Moorage itself and sits on a writable host.
func commandAllowed(targets map[string]cmdTarget, st StackSnap) bool {
	if st.Self || st.ReadOnly {
		return false
	}
	t, ok := targets[SanitizeID(st.HostID)+"_"+SanitizeID(st.Name)]
	return ok && t.HostID == st.HostID && t.Stack == st.Name
}

func (p *Publisher) addCommandButtons(dst map[string]string, cfg Config, targets map[string]cmdTarget, st StackSnap, dev map[string]any, avail string) {
	if !commandAllowed(targets, st) {
		return
	}
	hid, sid := SanitizeID(st.HostID), SanitizeID(st.Name)
	base := commandBase(cfg.Prefix, cfg.CommandSecret) + hid + "_" + sid + "/"
	for _, b := range []struct{ suffix, label, action, icon string }{
		{"restart", "Restart", commandRestart, "mdi:restart"},
		{"update_images", "Update images", "update_images", "mdi:cloud-download-outline"},
	} {
		id := stackObjID(hid, sid, b.suffix)
		addDisc(dst, discoveryTopic(cfg.Prefix, "button", id), map[string]any{
			"name":               st.Name + " " + b.label,
			"unique_id":          id,
			"default_entity_id":  "button." + id,
			"command_topic":      base + b.action,
			"payload_press":      commandPayload,
			"icon":               b.icon,
			"availability_topic": avail,
			"device":             dev,
		})
	}
}

// staleButtonTopics lists the button topics of stacks that must not have buttons (commands
// off, stack not listed...), once per connection: a retained button from an earlier setting
// would otherwise stay in Home Assistant.
func (p *Publisher) staleButtonTopics(prefix string, targets map[string]cmdTarget, snap Snapshot) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.buttonClears == nil {
		p.buttonClears = map[string]bool{}
	}
	var out []string
	for _, st := range snap.Stacks {
		if commandAllowed(targets, st) {
			continue
		}
		for _, t := range buttonTopics(prefix, SanitizeID(st.HostID), SanitizeID(st.Name)) {
			if !p.buttonClears[t] {
				p.buttonClears[t] = true
				out = append(out, t)
			}
		}
	}
	return out
}

func (p *Publisher) subscribeCommands(cl mqtt.Client, cfg Config) error {
	if len(cfg.commandTargets()) == 0 {
		return nil
	}
	base := commandBase(cfg.Prefix, cfg.CommandSecret)
	tok := cl.Subscribe(base+"+/+", 1, func(_ mqtt.Client, m mqtt.Message) {
		p.onCommand(cfg, m.Topic(), string(m.Payload()), m.Retained())
	})
	if !tok.WaitTimeout(5 * time.Second) {
		return errors.New("mqtt subscribe timeout on the command topics")
	}
	return tok.Error()
}

// onCommand checks one message on a command topic and, when it is a fresh PRESS for a listed
// stack, runs it in the background. Everything else is dropped without an answer.
func (p *Publisher) onCommand(cfg Config, topic, payload string, retained bool) {
	if retained || strings.TrimSpace(payload) != commandPayload || p.Command == nil {
		return
	}
	rest, ok := strings.CutPrefix(topic, commandBase(cfg.Prefix, cfg.CommandSecret))
	if !ok {
		return
	}
	seg, name, ok := strings.Cut(rest, "/")
	if !ok {
		return
	}
	t, ok := cfg.commandTargets()[seg]
	if !ok {
		return
	}
	action := ""
	switch name {
	case commandRestart:
		action = commandRestart
	case "update_images":
		action = commandUpdate
	default:
		return
	}
	key := t.HostID + "/" + t.Stack
	p.mu.Lock()
	if p.lastCommand == nil {
		p.lastCommand = map[string]time.Time{}
	}
	if time.Since(p.lastCommand[key]) < commandMinGap {
		p.mu.Unlock()
		return
	}
	p.lastCommand[key] = time.Now()
	p.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		err := p.Command(ctx, t.HostID, t.Stack, action)
		if p.Log != nil {
			p.Log.Info("home assistant command", "host", t.HostID, "stack", t.Stack, "action", action, "ok", err == nil)
		}
		p.publishCommandResult(cfg.Prefix, seg, action, err)
	}()
}

func (p *Publisher) publishCommandResult(prefix, seg, action string, cmdErr error) {
	p.mu.Lock()
	cl := p.client
	p.mu.Unlock()
	if cl == nil || !cl.IsConnectionOpen() {
		return
	}
	res := map[string]any{"action": action, "ok": cmdErr == nil, "at": time.Now().UTC().Format(time.RFC3339)}
	if cmdErr != nil {
		res["error"] = cmdErr.Error()
	}
	b, _ := json.Marshal(res)
	_ = publishWait(cl, prefix+"/moorage/stack/"+seg+"/last_command", 0, false, string(b))
}
