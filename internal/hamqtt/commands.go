package hamqtt

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// ---- command buttons (opt-in) ----------------------------------------------------------
//
// Off by default. With Config.Commands on, every stack listed in Config.CommandStacks gets
// `button` entities in Home Assistant for the actions it may take (Restart and Update images
// by default; Start and Stop, or one switch for both, when chosen). Pressing one publishes
// PRESS on <prefix>/moorage/cmd/<secret>/<host>_<stack>/<action>. The secret only keeps a
// blind publisher from guessing the topic: the discovery message carries it too, so anyone
// who can read the broker sees it. The real protection is the broker's ACL (docs/home-assistant.md).
// Retained messages are ignored, so a stored PRESS never replays after a reconnect.

const (
	commandRestart = "restart"
	commandUpdate  = "update"
	commandStart   = "start"
	commandStop    = "stop"
	commandPayload = "PRESS"
	// commandMinGap is the shortest time between two accepted presses on one stack.
	commandMinGap    = 10 * time.Second
	maxCommandStacks = 200
)

type cmdTarget struct{ HostID, Stack string }

// Actions are everything Home Assistant can be allowed to do to a stack.
var Actions = []string{commandRestart, commandUpdate, commandStart, commandStop}

// ErrPendingApproval is returned by Publisher.Command when an admin has to confirm first.
var ErrPendingApproval = errors.New("waiting for an admin to approve")

// Rule says what Home Assistant may do to a stack ("hostID/stack") and whether it needs approval.
func (c Config) Rule(stack, action string) (allowed, approval bool) {
	if !c.commandsOn() || !slices.Contains(c.CommandStacks, stack) || !slices.Contains(Actions, action) {
		return false, false
	}
	switch c.CommandRules[stack][action] {
	case "off":
		return false, false
	case "allow":
		return true, false
	case "approve":
		return true, true
	}
	if c.CommandActions == nil {
		allowed = action == commandRestart || action == commandUpdate
	} else {
		allowed = slices.Contains(c.CommandActions, action)
	}
	return allowed, allowed && c.CommandApproval
}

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
	opts, _ := json.Marshal([]any{c.CommandActions, c.CommandRules, c.CommandSwitch})
	return c.CommandSecret + "|" + strings.Join(list, ",") + "|" + string(opts)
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
	if c.CommandActions != nil {
		actions := []string{}
		for _, a := range Actions {
			if slices.Contains(c.CommandActions, a) {
				actions = append(actions, a)
			}
		}
		c.CommandActions = actions
	}
	rules := map[string]map[string]string{}
	for stack, byAction := range c.CommandRules {
		if !seen[stack] {
			continue
		}
		for action, rule := range byAction {
			if rule == "" {
				continue
			}
			if !slices.Contains(Actions, action) || (rule != "off" && rule != "allow" && rule != "approve") {
				return errors.New("a command rule must be off, allow or approve for restart, update, start or stop")
			}
			if rules[stack] == nil {
				rules[stack] = map[string]string{}
			}
			rules[stack][action] = rule
		}
	}
	c.CommandRules = rules
	return nil
}

func commandBase(prefix, secret string) string {
	return prefix + "/moorage/cmd/" + secret + "/"
}

func buttonTopics(prefix, hid, sid string) []string {
	return []string{
		discoveryTopic(prefix, "button", stackObjID(hid, sid, "restart")),
		discoveryTopic(prefix, "button", stackObjID(hid, sid, "update_images")),
		discoveryTopic(prefix, "button", stackObjID(hid, sid, "start")),
		discoveryTopic(prefix, "button", stackObjID(hid, sid, "stop")),
		discoveryTopic(prefix, "switch", stackObjID(hid, sid, "power")),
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

func (p *Publisher) addCommandButtons(dst map[string]string, cfg Config, targets map[string]cmdTarget, st StackSnap, stateTopic string, dev map[string]any, avail string) {
	if !commandAllowed(targets, st) {
		return
	}
	hid, sid := SanitizeID(st.HostID), SanitizeID(st.Name)
	base := commandBase(cfg.Prefix, cfg.CommandSecret) + hid + "_" + sid + "/"
	key := st.HostID + "/" + st.Name
	add := func(kind, suffix, label, icon string, extra map[string]any) {
		id := stackObjID(hid, sid, suffix)
		d := map[string]any{
			"name":               st.Name + " " + label,
			"unique_id":          id,
			"default_entity_id":  kind + "." + id,
			"icon":               icon,
			"availability_topic": avail,
			"device":             dev,
		}
		maps.Copy(d, extra)
		addDisc(dst, discoveryTopic(cfg.Prefix, kind, id), d)
	}
	for _, b := range []struct{ suffix, label, action, icon string }{
		{"restart", "Restart", commandRestart, "mdi:restart"},
		{"update_images", "Update images", commandUpdate, "mdi:cloud-download-outline"},
		{"start", "Start", commandStart, "mdi:play"},
		{"stop", "Stop", commandStop, "mdi:stop"},
	} {
		if allowed, _ := cfg.Rule(key, b.action); !allowed || (cfg.CommandSwitch && (b.action == commandStart || b.action == commandStop)) {
			continue
		}
		add("button", b.suffix, b.label, b.icon, map[string]any{"command_topic": base + b.suffix, "payload_press": commandPayload})
	}
	canStart, _ := cfg.Rule(key, commandStart)
	canStop, _ := cfg.Rule(key, commandStop)
	if cfg.CommandSwitch && (canStart || canStop) {
		// not optimistic: the switch moves only when the stack really did
		add("switch", "power", "Power", "mdi:power", map[string]any{
			"command_topic": base + "power", "payload_on": "ON", "payload_off": "OFF",
			"state_topic": stateTopic, "value_template": "{{ 'OFF' if value_json.state == 'stopped' else 'ON' }}",
			"state_on": "ON", "state_off": "OFF",
		})
	}
}

// staleButtonTopics lists command entities that must not exist (commands off, stack not
// listed, action not allowed...), once per connection: a retained entity from an earlier
// setting would otherwise stay in Home Assistant.
func (p *Publisher) staleButtonTopics(prefix string, desired map[string]string, snap Snapshot) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.buttonClears == nil {
		p.buttonClears = map[string]bool{}
	}
	var out []string
	for _, st := range snap.Stacks {
		for _, t := range buttonTopics(prefix, SanitizeID(st.HostID), SanitizeID(st.Name)) {
			if _, wanted := desired[t]; !wanted && !p.buttonClears[t] {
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
	if retained || p.Command == nil {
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
	action, payload := "", strings.TrimSpace(payload)
	switch {
	case name == "power" && cfg.CommandSwitch && payload == "ON":
		action = commandStart
	case name == "power" && cfg.CommandSwitch && payload == "OFF":
		action = commandStop
	case payload != commandPayload:
		return
	case name == "update_images":
		action = commandUpdate
	case name == commandRestart || (!cfg.CommandSwitch && (name == commandStart || name == commandStop)):
		action = name
	default:
		return
	}
	key := t.HostID + "/" + t.Stack
	if allowed, _ := cfg.Rule(key, action); !allowed {
		return
	}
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

// PublishResult reports the outcome of a command decided later, on the stack's result topic.
func (p *Publisher) PublishResult(prefix, hostID, stack, action string, err error) {
	p.publishCommandResult(prefix, SanitizeID(hostID)+"_"+SanitizeID(stack), action, err)
}

func (p *Publisher) publishCommandResult(prefix, seg, action string, cmdErr error) {
	p.mu.Lock()
	cl := p.client
	p.mu.Unlock()
	if cl == nil || !cl.IsConnectionOpen() {
		return
	}
	res := map[string]any{"action": action, "ok": cmdErr == nil, "at": time.Now().UTC().Format(time.RFC3339)}
	if errors.Is(cmdErr, ErrPendingApproval) {
		res["status"] = "pending_approval"
	} else if cmdErr != nil {
		res["error"] = cmdErr.Error()
	}
	b, _ := json.Marshal(res)
	_ = publishWait(cl, prefix+"/moorage/stack/"+seg+"/last_command", 0, false, string(b))
}
