// Package hamqtt publishes Moorage host, stack and check state to Home Assistant via MQTT
// discovery (M23 item 16). Publishing runs on the hub only and reconnects with exponential
// backoff when the broker is temporarily unreachable. Command buttons (Restart, Update
// images) exist only when an admin turns them on and lists the stacks (commands.go).
package hamqtt

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

const (
	DefaultPrefix   = "homeassistant"
	DefaultInterval = 60 * time.Second
)

// Config holds the MQTT broker connection settings for Home Assistant discovery.
type Config struct {
	BrokerURL string `json:"brokerUrl"`
	Username  string `json:"username,omitempty"`
	Password  string `json:"password,omitempty"`
	Prefix    string `json:"prefix"`

	// Commands turns on the Restart / Update images buttons for CommandStacks ("hostID/stack").
	// CommandSecret is a random segment of the command topics; it is never sent to the UI and
	// NewSecret (input only) asks for a fresh one.
	Commands      bool     `json:"commands,omitempty"`
	CommandStacks []string `json:"commandStacks,omitempty"`
	CommandSecret string   `json:"commandSecret,omitempty"`
	NewSecret     bool     `json:"newSecret,omitempty"`
	// CommandActions are the actions offered by default; null means restart and update, so
	// an upgrade never adds a Stop button on its own.
	CommandActions []string `json:"commandActions"`
	// CommandApproval makes an admin confirm every command.
	CommandApproval bool `json:"commandRequireApproval,omitempty"`
	// CommandSwitch shows start and stop as one switch instead of two buttons.
	CommandSwitch bool `json:"commandSwitch,omitempty"`
	// CommandRules override the defaults: stack -> action -> off | allow | approve.
	CommandRules map[string]map[string]string `json:"commandRules,omitempty"`
}

// Merge preserves the existing password when the form submits an empty password for the same broker.
func (c *Config) Merge(saved Config) {
	if strings.TrimSpace(c.Password) == "" && strings.TrimSpace(c.BrokerURL) == strings.TrimSpace(saved.BrokerURL) {
		c.Password = saved.Password
	}
}

// Configured reports whether a broker URL is configured.
func (c Config) Configured() bool {
	return strings.TrimSpace(c.BrokerURL) != ""
}

// Describe returns a safe broker endpoint string without credentials.
func (c Config) Describe() string {
	u, err := parseBrokerURL(c.BrokerURL)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// Normalize validates and normalizes broker URL and discovery prefix.
func (c *Config) Normalize() error {
	c.BrokerURL = strings.TrimSpace(c.BrokerURL)
	c.Username = strings.TrimSpace(c.Username)
	c.Prefix = strings.Trim(strings.TrimSpace(c.Prefix), "/")
	if c.Prefix == "" {
		c.Prefix = DefaultPrefix
	}
	if strings.ContainsAny(c.Prefix, "/#+$ \t\r\n") || len(c.Prefix) > 64 {
		return errors.New("discovery prefix must be a single path segment without MQTT wildcards (for example homeassistant)")
	}
	if err := c.normalizeCommands(); err != nil {
		return err
	}
	if c.BrokerURL == "" {
		return nil
	}
	u, err := parseBrokerURL(c.BrokerURL)
	if err != nil {
		return err
	}
	if u.User != nil {
		return errors.New("put username and password in their dedicated fields instead of the broker URL")
	}
	c.BrokerURL = u.String()
	return nil
}

func parseBrokerURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("broker URL is required")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return nil, errors.New("enter a valid MQTT broker URL (for example tcp://192.168.1.10:1883)")
	}
	scheme := strings.ToLower(u.Scheme)
	defaultPort := ""
	switch scheme {
	case "tcp", "mqtt":
		scheme = "tcp"
		defaultPort = "1883"
	case "ssl", "tls", "mqtts":
		scheme = "tls"
		defaultPort = "8883"
	case "ws":
		defaultPort = "80"
	case "wss":
		defaultPort = "443"
	default:
		return nil, errors.New("broker URL must start with tcp://, mqtt://, tls://, ssl://, ws:// or wss://")
	}
	u.Scheme = scheme
	if u.Port() == "" {
		u.Host = u.Hostname() + ":" + defaultPort
	}
	return u, nil
}

// HostSnap is the current state of one Docker host.
type HostSnap struct {
	ID               string
	Name             string
	Online           bool
	CPUPercent       float64
	RAMPercent       float64
	DiskPercent      float64
	RunningStacks    int
	UpdatesAvailable int
}

// StackSnap is the current state of one Compose stack on a host.
type StackSnap struct {
	HostID          string
	HostName        string
	Name            string
	State           string // running | partial | stopped
	Status          string // engine status: up | degraded | down | stopped | inactive
	UpdateAvailable bool
	CPUPercent      float64
	RAMMB           float64
	Self            bool // Moorage's own stack: never gets command buttons
	ReadOnly        bool // read-only host: never gets command buttons
}

// CheckSnap is the current state of one monitor check.
type CheckSnap struct {
	ID       int64
	Name     string
	HostID   string
	HostName string
	Stack    string
	Up       bool
	Status   string // monitor status; Up is true only for "up"
}

// Snapshot is the state published on one tick.
type Snapshot struct {
	Hosts  []HostSnap
	Stacks []StackSnap
	Checks []CheckSnap
}

// Last records the publisher's most recent runtime status (never includes secrets).
type Last struct {
	At       time.Time `json:"at,omitzero"`
	OK       bool      `json:"ok"`
	Status   string    `json:"status,omitempty"` // disabled | connected | error
	Error    string    `json:"error,omitempty"`
	Broker   string    `json:"broker,omitempty"`
	Entities int       `json:"entities,omitempty"`
}

// Publisher pushes Home Assistant MQTT discovery payloads and state topics.
type Publisher struct {
	Load     func(ctx context.Context) (Config, bool, error)
	Collect  func(ctx context.Context) (Snapshot, error)
	Save     func(ctx context.Context, last Last)
	Log      *slog.Logger
	ClientID string
	Interval time.Duration

	kickCh chan string

	mu               sync.Mutex
	client           mqtt.Client
	connSig          string
	last             Last
	publishedConfigs map[string]string // discoveryTopic -> sha256 of JSON payload
	lastStates       map[string]string // stateTopic -> payload
	pendingClears    []string          // explicit discovery topics to wipe
	currentPrefix    string

	// Command runs a pressed button (action "restart" or "update"); nil = commands off.
	Command      func(ctx context.Context, hostID, stack, action string) error
	lastCommand  map[string]time.Time // stack key -> last accepted press
	buttonClears map[string]bool      // button topics already wiped on this connection
}

// Kick triggers an immediate publish cycle.
func (p *Publisher) Kick(reason string) {
	p.mu.Lock()
	ch := p.kickCh
	p.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- reason:
	default:
	}
}

// SetLast seeds persisted runtime status at boot.
func (p *Publisher) SetLast(l Last) {
	p.mu.Lock()
	p.last = l
	p.mu.Unlock()
}

// Last returns the most recent publish status.
func (p *Publisher) Last() Last {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.last
}

// RemoveHost schedules empty retained discovery payloads for a removed host's entities.
func (p *Publisher) RemoveHost(hostID string) {
	p.enqueueClearTopics(HostDiscoveryTopics(p.prefixOrDefault(), hostID)...)
}

// RemoveStack schedules empty retained discovery payloads for a deleted stack's entities.
func (p *Publisher) RemoveStack(hostID, stack string) {
	p.enqueueClearTopics(StackDiscoveryTopics(p.prefixOrDefault(), hostID, stack)...)
}

// RemoveCheck schedules an empty retained discovery payload for a deleted check.
func (p *Publisher) RemoveCheck(checkID int64) {
	p.enqueueClearTopics(CheckDiscoveryTopic(p.prefixOrDefault(), checkID))
}

func (p *Publisher) prefixOrDefault() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.currentPrefix != "" {
		return p.currentPrefix
	}
	return DefaultPrefix
}

func (p *Publisher) enqueueClearTopics(topics ...string) {
	p.mu.Lock()
	p.pendingClears = append(p.pendingClears, topics...)
	p.mu.Unlock()
	p.Kick("delete")
}

// Run drives MQTT connection, discovery and 60 s + on-change state publishing until ctx ends.
func (p *Publisher) Run(ctx context.Context) {
	p.mu.Lock()
	if p.kickCh == nil {
		p.kickCh = make(chan string, 16)
	}
	ch := p.kickCh
	p.mu.Unlock()

	interval := p.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	backoff := 2 * time.Second
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// Publish shortly after startup once monitor/hosts initialize.
	err := p.publishCycle(ctx, true)
	if err != nil {
		backoff = nextBackoff(backoff)
	} else {
		backoff = 2 * time.Second
	}

	var retryTimer *time.Timer
	var retryCh <-chan time.Time
	armRetry := func(d time.Duration) {
		if retryTimer == nil {
			retryTimer = time.NewTimer(d)
			retryCh = retryTimer.C
		} else {
			if !retryTimer.Stop() {
				select {
				case <-retryTimer.C:
				default:
				}
			}
			retryTimer.Reset(d)
		}
	}
	defer func() {
		if retryTimer != nil {
			retryTimer.Stop()
		}
		p.disconnect(true)
	}()

	if err != nil {
		armRetry(backoff)
	}

	for {
		forceState := false
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			forceState = true
		case <-retryCh:
			forceState = true
		case <-ch:
		}
		if err := p.publishCycle(ctx, forceState); err != nil {
			backoff = nextBackoff(backoff)
			armRetry(backoff)
		} else {
			backoff = 2 * time.Second
		}
	}
}

func nextBackoff(cur time.Duration) time.Duration {
	if cur <= 0 {
		return 2 * time.Second
	}
	next := cur * 2
	if next > time.Minute {
		return time.Minute
	}
	return next
}

// PublishNow executes one immediate publish cycle (discover + state).
func (p *Publisher) PublishNow(ctx context.Context) Last {
	_ = p.publishCycle(ctx, true)
	return p.Last()
}

func (p *Publisher) publishCycle(ctx context.Context, forceState bool) error {
	if p.Load == nil || p.Collect == nil {
		return nil
	}
	cfg, enabled, err := p.Load(ctx)
	if err != nil {
		p.recordLast(Last{At: time.Now(), Status: "error", Error: err.Error()})
		return err
	}
	_ = cfg.Normalize()
	if !enabled || !cfg.Configured() {
		p.disconnect(true)
		p.recordLast(Last{At: time.Now(), OK: true, Status: "disabled", Broker: cfg.Describe()})
		return nil
	}
	cl, fresh, err := p.ensureConnected(cfg)
	if err != nil {
		p.recordLast(Last{At: time.Now(), Status: "error", Error: err.Error(), Broker: cfg.Describe()})
		if p.Log != nil {
			p.Log.Warn("home assistant mqtt connect failed", "broker", cfg.Describe(), "err", err)
		}
		return err
	}
	snap, err := p.Collect(ctx)
	if err != nil {
		p.recordLast(Last{At: time.Now(), Status: "error", Error: err.Error(), Broker: cfg.Describe()})
		return err
	}
	if fresh {
		forceState = true
	}
	nEntities, err := p.syncSnapshot(cl, cfg, snap, fresh || forceState)
	if err != nil {
		p.disconnect(false)
		p.recordLast(Last{At: time.Now(), Status: "error", Error: err.Error(), Broker: cfg.Describe()})
		return err
	}
	p.recordLast(Last{
		At:       time.Now(),
		OK:       true,
		Status:   "connected",
		Broker:   cfg.Describe(),
		Entities: nEntities,
	})
	return nil
}

func (p *Publisher) recordLast(l Last) {
	p.mu.Lock()
	p.last = l
	p.mu.Unlock()
	if p.Save != nil {
		p.Save(context.Background(), l)
	}
}

func (p *Publisher) ensureConnected(cfg Config) (mqtt.Client, bool, error) {
	sig := cfg.BrokerURL + "\x00" + cfg.Username + "\x00" + cfg.Password + "\x00" + cfg.Prefix + "\x00" + cfg.commandSig()
	p.mu.Lock()
	if p.client != nil && p.connSig == sig && p.client.IsConnectionOpen() {
		cl := p.client
		p.mu.Unlock()
		return cl, false, nil
	}
	old := p.client
	p.client = nil
	p.connSig = ""
	p.publishedConfigs = map[string]string{}
	p.lastStates = map[string]string{}
	p.currentPrefix = cfg.Prefix
	p.mu.Unlock()
	if old != nil {
		p.disconnectClient(old, cfg.Prefix, true)
	}

	cl, err := p.dialMQTT(cfg)
	if err != nil {
		return nil, false, err
	}
	availTopic := availabilityTopic(cfg.Prefix)
	if err := publishWait(cl, availTopic, 1, true, "online"); err != nil {
		cl.Disconnect(100)
		return nil, false, err
	}
	p.mu.Lock()
	p.client = cl
	p.connSig = sig
	p.publishedConfigs = map[string]string{}
	p.lastStates = map[string]string{}
	p.buttonClears = map[string]bool{}
	p.currentPrefix = cfg.Prefix
	p.mu.Unlock()
	if err := p.subscribeCommands(cl, cfg); err != nil {
		p.disconnect(false)
		return nil, false, err
	}
	return cl, true, nil
}

func (p *Publisher) disconnect(sendOffline bool) {
	p.mu.Lock()
	cl := p.client
	prefix := p.currentPrefix
	if prefix == "" {
		prefix = DefaultPrefix
	}
	p.client = nil
	p.connSig = ""
	p.publishedConfigs = nil
	p.lastStates = nil
	p.mu.Unlock()
	if cl != nil {
		p.disconnectClient(cl, prefix, sendOffline)
	}
}

func (p *Publisher) disconnectClient(cl mqtt.Client, prefix string, sendOffline bool) {
	if sendOffline && cl.IsConnectionOpen() {
		_ = publishWait(cl, availabilityTopic(prefix), 1, true, "offline")
	}
	cl.Disconnect(250)
}

func (p *Publisher) dialMQTT(cfg Config) (mqtt.Client, error) {
	opts := mqtt.NewClientOptions()
	opts.AddBroker(cfg.BrokerURL)
	cid := strings.TrimSpace(p.ClientID)
	if cid == "" {
		cid = "moorage-hub"
	}
	opts.SetClientID(cid)
	if cfg.Username != "" {
		opts.SetUsername(cfg.Username)
		opts.SetPassword(cfg.Password)
	} else if cfg.Password != "" {
		opts.SetPassword(cfg.Password)
	}
	opts.SetCleanSession(true)
	opts.SetAutoReconnect(false)
	opts.SetConnectTimeout(8 * time.Second)
	opts.SetWriteTimeout(5 * time.Second)
	opts.SetKeepAlive(30 * time.Second)
	opts.SetWill(availabilityTopic(cfg.Prefix), "offline", 1, true)
	if strings.HasPrefix(cfg.BrokerURL, "tls://") || strings.HasPrefix(cfg.BrokerURL, "wss://") {
		opts.SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12})
	}
	cl := mqtt.NewClient(opts)
	tok := cl.Connect()
	if !tok.WaitTimeout(10 * time.Second) {
		cl.Disconnect(50)
		return nil, errors.New("timed out connecting to MQTT broker")
	}
	if err := tok.Error(); err != nil {
		cl.Disconnect(50)
		return nil, err
	}
	return cl, nil
}

// TestConnection verifies broker connectivity and clean LWT/connect handshake.
func TestConnection(ctx context.Context, cfg Config) error {
	if err := cfg.Normalize(); err != nil {
		return err
	}
	if !cfg.Configured() {
		return errors.New("broker URL is required")
	}
	pub := &Publisher{ClientID: fmt.Sprintf("moorage-test-%d", time.Now().UnixNano()%1000000)}
	done := make(chan error, 1)
	go func() {
		cl, err := pub.dialMQTT(cfg)
		if err != nil {
			done <- err
			return
		}
		cl.Disconnect(100)
		done <- nil
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-done:
		return err
	}
}

func publishWait(cl mqtt.Client, topic string, qos byte, retained bool, payload string) error {
	tok := cl.Publish(topic, qos, retained, payload)
	if !tok.WaitTimeout(5 * time.Second) {
		return fmt.Errorf("mqtt publish timeout on %s", topic)
	}
	return tok.Error()
}

type entitySpec struct {
	discTopic string
	discJSON  string
}

func (p *Publisher) syncSnapshot(cl mqtt.Client, cfg Config, snap Snapshot, forceState bool) (int, error) {
	prefix := cfg.Prefix
	targets := cfg.commandTargets()
	desiredDisc := make(map[string]string)
	desiredState := make(map[string]string)

	avail := availabilityTopic(prefix)

	// Hosts
	for _, h := range snap.Hosts {
		hid := SanitizeID(h.ID)
		dev := map[string]any{
			"identifiers":  []string{"moorage_host_" + hid},
			"name":         "Moorage Host " + h.Name,
			"manufacturer": "Moorage",
			"model":        "Docker Host",
		}
		stateTopic := fmt.Sprintf("%s/moorage/host/%s/state", prefix, hid)
		onlineStr := "OFF"
		if h.Online {
			onlineStr = "ON"
		}
		stateJSON, _ := json.Marshal(map[string]any{
			"online":         onlineStr,
			"cpu":            round1(h.CPUPercent),
			"ram":            round1(h.RAMPercent),
			"disk":           round1(h.DiskPercent),
			"stacks_running": h.RunningStacks,
			"updates":        h.UpdatesAvailable,
		})
		desiredState[stateTopic] = string(stateJSON)

		addDisc(desiredDisc, discoveryTopic(prefix, "binary_sensor", hostObjID(hid, "online")), map[string]any{
			"name":               h.Name + " Online",
			"unique_id":          hostObjID(hid, "online"),
			"default_entity_id":  "binary_sensor." + hostObjID(hid, "online"),
			"state_topic":        stateTopic,
			"value_template":     "{{ value_json.online }}",
			"payload_on":         "ON",
			"payload_off":        "OFF",
			"device_class":       "connectivity",
			"availability_topic": avail,
			"device":             dev,
		})
		addDisc(desiredDisc, discoveryTopic(prefix, "sensor", hostObjID(hid, "cpu")), map[string]any{
			"name":                h.Name + " CPU",
			"unique_id":           hostObjID(hid, "cpu"),
			"default_entity_id":   "sensor." + hostObjID(hid, "cpu"),
			"state_topic":         stateTopic,
			"value_template":      "{{ value_json.cpu }}",
			"unit_of_measurement": "%",
			"state_class":         "measurement",
			"icon":                "mdi:cpu-64-bit",
			"availability_topic":  avail,
			"device":              dev,
		})
		addDisc(desiredDisc, discoveryTopic(prefix, "sensor", hostObjID(hid, "ram")), map[string]any{
			"name":                h.Name + " RAM",
			"unique_id":           hostObjID(hid, "ram"),
			"default_entity_id":   "sensor." + hostObjID(hid, "ram"),
			"state_topic":         stateTopic,
			"value_template":      "{{ value_json.ram }}",
			"unit_of_measurement": "%",
			"state_class":         "measurement",
			"icon":                "mdi:memory",
			"availability_topic":  avail,
			"device":              dev,
		})
		addDisc(desiredDisc, discoveryTopic(prefix, "sensor", hostObjID(hid, "disk")), map[string]any{
			"name":                h.Name + " Disk",
			"unique_id":           hostObjID(hid, "disk"),
			"default_entity_id":   "sensor." + hostObjID(hid, "disk"),
			"state_topic":         stateTopic,
			"value_template":      "{{ value_json.disk }}",
			"unit_of_measurement": "%",
			"state_class":         "measurement",
			"icon":                "mdi:harddisk",
			"availability_topic":  avail,
			"device":              dev,
		})
		addDisc(desiredDisc, discoveryTopic(prefix, "sensor", hostObjID(hid, "stacks_running")), map[string]any{
			"name":               h.Name + " Running Stacks",
			"unique_id":          hostObjID(hid, "stacks_running"),
			"default_entity_id":  "sensor." + hostObjID(hid, "stacks_running"),
			"state_topic":        stateTopic,
			"value_template":     "{{ value_json.stacks_running }}",
			"state_class":        "measurement",
			"icon":               "mdi:docker",
			"availability_topic": avail,
			"device":             dev,
		})
		addDisc(desiredDisc, discoveryTopic(prefix, "sensor", hostObjID(hid, "updates")), map[string]any{
			"name":               h.Name + " Updates Available",
			"unique_id":          hostObjID(hid, "updates"),
			"default_entity_id":  "sensor." + hostObjID(hid, "updates"),
			"state_topic":        stateTopic,
			"value_template":     "{{ value_json.updates }}",
			"state_class":        "measurement",
			"icon":               "mdi:package-up",
			"availability_topic": avail,
			"device":             dev,
		})
	}

	// Stacks
	for _, st := range snap.Stacks {
		hid := SanitizeID(st.HostID)
		sid := SanitizeID(st.Name)
		dev := map[string]any{
			"identifiers":  []string{"moorage_stack_" + hid + "_" + sid},
			"name":         st.Name + " (" + st.HostName + ")",
			"manufacturer": "Moorage",
			"model":        "Compose Stack",
			"via_device":   "moorage_host_" + hid,
		}
		stateTopic := fmt.Sprintf("%s/moorage/stack/%s_%s/state", prefix, hid, sid)
		updStr := "OFF"
		if st.UpdateAvailable {
			updStr = "ON"
		}
		stateJSON, _ := json.Marshal(map[string]any{
			"state":  st.State,
			"update": updStr,
			"cpu":    round1(st.CPUPercent),
			"ram_mb": round1(st.RAMMB),
		})
		desiredState[stateTopic] = string(stateJSON)

		addDisc(desiredDisc, discoveryTopic(prefix, "sensor", stackObjID(hid, sid, "status")), map[string]any{
			"name":               st.Name + " Status",
			"unique_id":          stackObjID(hid, sid, "status"),
			"default_entity_id":  "sensor." + stackObjID(hid, sid, "status"),
			"state_topic":        stateTopic,
			"value_template":     "{{ value_json.state }}",
			"icon":               "mdi:layers-outline",
			"availability_topic": avail,
			"device":             dev,
		})
		p.addCommandButtons(desiredDisc, cfg, targets, st, stateTopic, dev, avail)
		addDisc(desiredDisc, discoveryTopic(prefix, "binary_sensor", stackObjID(hid, sid, "update")), map[string]any{
			"name":               st.Name + " Update Available",
			"unique_id":          stackObjID(hid, sid, "update"),
			"default_entity_id":  "binary_sensor." + stackObjID(hid, sid, "update"),
			"state_topic":        stateTopic,
			"value_template":     "{{ value_json.update }}",
			"payload_on":         "ON",
			"payload_off":        "OFF",
			"device_class":       "update",
			"availability_topic": avail,
			"device":             dev,
		})
		addDisc(desiredDisc, discoveryTopic(prefix, "sensor", stackObjID(hid, sid, "cpu")), map[string]any{
			"name":                st.Name + " CPU",
			"unique_id":           stackObjID(hid, sid, "cpu"),
			"default_entity_id":   "sensor." + stackObjID(hid, sid, "cpu"),
			"state_topic":         stateTopic,
			"value_template":      "{{ value_json.cpu }}",
			"unit_of_measurement": "%",
			"state_class":         "measurement",
			"icon":                "mdi:cpu-64-bit",
			"availability_topic":  avail,
			"device":              dev,
		})
		addDisc(desiredDisc, discoveryTopic(prefix, "sensor", stackObjID(hid, sid, "ram")), map[string]any{
			"name":                st.Name + " RAM",
			"unique_id":           stackObjID(hid, sid, "ram"),
			"default_entity_id":   "sensor." + stackObjID(hid, sid, "ram"),
			"state_topic":         stateTopic,
			"value_template":      "{{ value_json.ram_mb }}",
			"unit_of_measurement": "MB",
			"device_class":        "data_size",
			"state_class":         "measurement",
			"icon":                "mdi:memory",
			"availability_topic":  avail,
			"device":              dev,
		})
	}

	// Checks
	for _, ch := range snap.Checks {
		var dev map[string]any
		if ch.HostID != "" {
			hid := SanitizeID(ch.HostID)
			dev = map[string]any{
				"identifiers": []string{"moorage_host_" + hid},
				"name":        "Moorage Host " + nonEmpty(ch.HostName, ch.HostID),
			}
		} else {
			dev = map[string]any{
				"identifiers":  []string{"moorage_hub"},
				"name":         "Moorage Hub",
				"manufacturer": "Moorage",
				"model":        "Hub",
			}
		}
		stateTopic := fmt.Sprintf("%s/moorage/check/%d/state", prefix, ch.ID)
		val := "OFF"
		if ch.Up {
			val = "ON"
		}
		desiredState[stateTopic] = val
		objID := checkObjID(ch.ID)
		addDisc(desiredDisc, discoveryTopic(prefix, "binary_sensor", objID), map[string]any{
			"name":               "Check " + ch.Name,
			"unique_id":          objID,
			"default_entity_id":  "binary_sensor." + objID,
			"state_topic":        stateTopic,
			"payload_on":         "ON",
			"payload_off":        "OFF",
			"device_class":       "connectivity",
			"availability_topic": avail,
			"device":             dev,
		})
	}

	p.mu.Lock()
	prevDisc := p.publishedConfigs
	if prevDisc == nil {
		prevDisc = map[string]string{}
	}
	prevStates := p.lastStates
	if prevStates == nil {
		prevStates = map[string]string{}
	}
	clears := p.pendingClears
	p.pendingClears = nil
	p.mu.Unlock()

	clears = append(clears, p.staleButtonTopics(prefix, desiredDisc, snap)...)

	// Clear any removed discovery topics (either disappeared from snapshot or explicitly deleted).
	clearSet := map[string]struct{}{}
	for topic := range prevDisc {
		if _, ok := desiredDisc[topic]; !ok {
			clearSet[topic] = struct{}{}
		}
	}
	for _, topic := range clears {
		if _, ok := desiredDisc[topic]; !ok {
			clearSet[topic] = struct{}{}
		}
	}
	clearTopics := make([]string, 0, len(clearSet))
	for t := range clearSet {
		clearTopics = append(clearTopics, t)
	}
	sort.Strings(clearTopics)
	for _, t := range clearTopics {
		if err := publishWait(cl, t, 1, true, ""); err != nil {
			return 0, err
		}
		delete(prevDisc, t)
	}

	// Publish discovery configs that are new or changed.
	discTopics := make([]string, 0, len(desiredDisc))
	for t := range desiredDisc {
		discTopics = append(discTopics, t)
	}
	sort.Strings(discTopics)
	for _, t := range discTopics {
		payload := desiredDisc[t]
		h := hashString(payload)
		if prevDisc[t] != h {
			if err := publishWait(cl, t, 1, true, payload); err != nil {
				return 0, err
			}
			prevDisc[t] = h
		}
	}

	// Publish states on change or every 60s interval.
	stateTopics := make([]string, 0, len(desiredState))
	for t := range desiredState {
		stateTopics = append(stateTopics, t)
	}
	sort.Strings(stateTopics)
	for _, t := range stateTopics {
		payload := desiredState[t]
		if forceState || prevStates[t] != payload {
			if err := publishWait(cl, t, 0, true, payload); err != nil {
				return 0, err
			}
			prevStates[t] = payload
		}
	}

	p.mu.Lock()
	p.publishedConfigs = prevDisc
	p.lastStates = prevStates
	p.mu.Unlock()

	return len(desiredDisc), nil
}

func addDisc(dst map[string]string, topic string, payload map[string]any) {
	b, _ := json.Marshal(payload)
	dst[topic] = string(b)
}

func availabilityTopic(prefix string) string {
	return prefix + "/moorage/status"
}

func discoveryTopic(prefix, component, objectID string) string {
	return prefix + "/" + component + "/moorage/" + objectID + "/config"
}

func hostObjID(hid, suffix string) string {
	return "moorage_" + hid + "_" + suffix
}

func stackObjID(hid, sid, suffix string) string {
	return "moorage_" + hid + "_" + sid + "_" + suffix
}

func checkObjID(id int64) string {
	return "moorage_check_" + strconv.FormatInt(id, 10)
}

// HostDiscoveryTopics returns the discovery topics owned by hostID.
func HostDiscoveryTopics(prefix, hostID string) []string {
	hid := SanitizeID(hostID)
	return []string{
		discoveryTopic(prefix, "binary_sensor", hostObjID(hid, "online")),
		discoveryTopic(prefix, "sensor", hostObjID(hid, "cpu")),
		discoveryTopic(prefix, "sensor", hostObjID(hid, "ram")),
		discoveryTopic(prefix, "sensor", hostObjID(hid, "disk")),
		discoveryTopic(prefix, "sensor", hostObjID(hid, "stacks_running")),
		discoveryTopic(prefix, "sensor", hostObjID(hid, "updates")),
	}
}

// StackDiscoveryTopics returns the discovery topics owned by hostID/stack.
func StackDiscoveryTopics(prefix, hostID, stack string) []string {
	hid := SanitizeID(hostID)
	sid := SanitizeID(stack)
	return []string{
		discoveryTopic(prefix, "sensor", stackObjID(hid, sid, "status")),
		discoveryTopic(prefix, "binary_sensor", stackObjID(hid, sid, "update")),
		discoveryTopic(prefix, "sensor", stackObjID(hid, sid, "cpu")),
		discoveryTopic(prefix, "sensor", stackObjID(hid, sid, "ram")),
		discoveryTopic(prefix, "button", stackObjID(hid, sid, "restart")),
		discoveryTopic(prefix, "button", stackObjID(hid, sid, "update_images")),
		discoveryTopic(prefix, "button", stackObjID(hid, sid, "start")),
		discoveryTopic(prefix, "button", stackObjID(hid, sid, "stop")),
		discoveryTopic(prefix, "switch", stackObjID(hid, sid, "power")),
	}
}

// CheckDiscoveryTopic returns the discovery topic owned by checkID.
func CheckDiscoveryTopic(prefix string, checkID int64) string {
	return discoveryTopic(prefix, "binary_sensor", checkObjID(checkID))
}

// SanitizeID converts arbitrary Moorage IDs/stack names into safe lowercase HA identifiers.
func SanitizeID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "unknown"
	}
	var b strings.Builder
	prevUnderscore := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevUnderscore = false
		} else if !prevUnderscore {
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "unknown"
	}
	return out
}

func hashString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func nonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
