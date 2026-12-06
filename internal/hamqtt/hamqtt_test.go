package hamqtt

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type mqttMsg struct {
	Topic   string
	Payload string
	Retain  bool
	QoS     byte
}

// fakeBroker is a minimal in-memory MQTT 3.1.1 TCP broker sufficient for paho.mqtt.golang tests.
type fakeBroker struct {
	ln       net.Listener
	mu       sync.Mutex
	will     *mqttMsg
	msgs     []mqttMsg
	retained map[string]string
	conns    []net.Conn
	subs     []string
}

func startFakeBroker(t *testing.T) *fakeBroker {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &fakeBroker{ln: ln, retained: map[string]string{}}
	t.Cleanup(func() {
		ln.Close()
		b.mu.Lock()
		for _, c := range b.conns {
			c.Close()
		}
		b.mu.Unlock()
	})
	go b.acceptLoop()
	return b
}

func (b *fakeBroker) Addr() string { return "tcp://" + b.ln.Addr().String() }

func (b *fakeBroker) acceptLoop() {
	for {
		c, err := b.ln.Accept()
		if err != nil {
			return
		}
		b.mu.Lock()
		b.conns = append(b.conns, c)
		b.mu.Unlock()
		go b.serveConn(c)
	}
}

func (b *fakeBroker) serveConn(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	for {
		hdr, err := r.ReadByte()
		if err != nil {
			return
		}
		remLen, err := readVarLen(r)
		if err != nil {
			return
		}
		buf := make([]byte, remLen)
		if _, err := io.ReadFull(r, buf); err != nil {
			return
		}
		pktType := hdr >> 4
		switch pktType {
		case 1: // CONNECT
			b.handleConnect(buf)
			// CONNACK: type=2, remLen=2, flags=0, rc=0
			_, _ = c.Write([]byte{0x20, 0x02, 0x00, 0x00})
		case 3: // PUBLISH
			qos := (hdr >> 1) & 0x03
			retain := (hdr & 0x01) == 1
			if len(buf) < 2 {
				return
			}
			tlen := int(binary.BigEndian.Uint16(buf[:2]))
			pos := 2
			topic := string(buf[pos : pos+tlen])
			pos += tlen
			var pktID uint16
			if qos > 0 {
				pktID = binary.BigEndian.Uint16(buf[pos : pos+2])
				pos += 2
			}
			payload := string(buf[pos:])
			b.mu.Lock()
			b.msgs = append(b.msgs, mqttMsg{Topic: topic, Payload: payload, Retain: retain, QoS: qos})
			if retain {
				b.retained[topic] = payload
			}
			b.mu.Unlock()
			if qos == 1 {
				var ack [4]byte
				ack[0] = 0x40
				ack[1] = 0x02
				binary.BigEndian.PutUint16(ack[2:], pktID)
				_, _ = c.Write(ack[:])
			}
		case 8: // SUBSCRIBE: record the filters, grant QoS 1
			if len(buf) < 5 {
				return
			}
			ack := []byte{0x90, 0, buf[0], buf[1]}
			pos := 2
			for pos+3 <= len(buf) {
				tl := int(binary.BigEndian.Uint16(buf[pos : pos+2]))
				if pos+2+tl+1 > len(buf) {
					return
				}
				b.mu.Lock()
				b.subs = append(b.subs, string(buf[pos+2:pos+2+tl]))
				b.mu.Unlock()
				ack = append(ack, 0x01)
				pos += 2 + tl + 1
			}
			ack[1] = byte(len(ack) - 2)
			_, _ = c.Write(ack)
		case 12: // PINGREQ
			_, _ = c.Write([]byte{0xD0, 0x00})
		case 14: // DISCONNECT
			return
		}
	}
}

func (b *fakeBroker) handleConnect(buf []byte) {
	if len(buf) < 10 {
		return
	}
	plen := int(binary.BigEndian.Uint16(buf[:2]))
	pos := 2 + plen + 1 // proto name + level
	flags := buf[pos]
	pos += 3 // flags + keepalive
	readStr := func() string {
		if pos+2 > len(buf) {
			return ""
		}
		n := int(binary.BigEndian.Uint16(buf[pos : pos+2]))
		pos += 2
		if pos+n > len(buf) {
			return ""
		}
		s := string(buf[pos : pos+n])
		pos += n
		return s
	}
	_ = readStr() // clientID
	if flags&0x04 != 0 {
		wt := readStr()
		wp := readStr()
		b.mu.Lock()
		b.will = &mqttMsg{Topic: wt, Payload: wp, Retain: flags&0x20 != 0, QoS: (flags >> 3) & 0x03}
		b.mu.Unlock()
	}
}

func readVarLen(r *bufio.Reader) (int, error) {
	mult := 1
	val := 0
	for {
		b, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		val += int(b&0x7f) * mult
		if b&0x80 == 0 {
			return val, nil
		}
		mult *= 128
	}
}

func (b *fakeBroker) Retained(topic string) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	v, ok := b.retained[topic]
	return v, ok
}

func TestConfigNormalizeAndDescribe(t *testing.T) {
	c := Config{BrokerURL: "mqtt://mosquitto.local", Username: "u", Password: "secret-password"}
	if err := c.Normalize(); err != nil {
		t.Fatal(err)
	}
	if c.BrokerURL != "tcp://mosquitto.local:1883" || c.Prefix != DefaultPrefix {
		t.Fatalf("normalized: %+v", c)
	}
	if strings.Contains(c.Describe(), "secret-password") || c.Describe() != "tcp://mosquitto.local:1883" {
		t.Fatalf("describe leaked or wrong: %q", c.Describe())
	}
}

func TestPublisherDiscoveryStateAndDeletion(t *testing.T) {
	brk := startFakeBroker(t)
	snap := Snapshot{
		Hosts: []HostSnap{
			{ID: "local", Name: "pi5", Online: true, CPUPercent: 12.5, RAMPercent: 44.2, DiskPercent: 60.0, RunningStacks: 1, UpdatesAvailable: 1},
		},
		Stacks: []StackSnap{
			{HostID: "local", HostName: "pi5", Name: "jellyfin", State: "running", UpdateAvailable: true, CPUPercent: 8.4, RAMMB: 256.5},
		},
		Checks: []CheckSnap{
			{ID: 7, Name: "HTTP", HostID: "local", HostName: "pi5", Stack: "jellyfin", Up: true},
		},
	}

	var mu sync.Mutex
	curSnap := snap
	pub := &Publisher{
		Load: func(context.Context) (Config, bool, error) {
			return Config{BrokerURL: brk.Addr(), Prefix: "ha"}, true, nil
		},
		Collect: func(context.Context) (Snapshot, error) {
			mu.Lock()
			defer mu.Unlock()
			return curSnap, nil
		},
		Interval: time.Hour,
	}

	if err := TestConnection(context.Background(), Config{BrokerURL: brk.Addr()}); err != nil {
		t.Fatalf("TestConnection: %v", err)
	}

	last := pub.PublishNow(context.Background())
	if !last.OK || last.Status != "connected" || last.Entities != 11 {
		t.Fatalf("publish last = %+v, want OK with 11 entities", last)
	}
	t.Cleanup(func() { pub.disconnect(true) })

	brk.mu.Lock()
	will := brk.will
	brk.mu.Unlock()
	if will == nil || will.Topic != "ha/moorage/status" || will.Payload != "offline" || !will.Retain {
		t.Fatalf("LWT = %+v", will)
	}
	if av, ok := brk.Retained("ha/moorage/status"); !ok || av != "online" {
		t.Fatalf("availability retained = %q (%v)", av, ok)
	}

	stackDiscTopic := "ha/sensor/moorage/moorage_local_jellyfin_status/config"
	rawDisc, ok := brk.Retained(stackDiscTopic)
	if !ok || rawDisc == "" {
		t.Fatalf("missing discovery topic %s", stackDiscTopic)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(rawDisc), &parsed); err != nil {
		t.Fatal(err)
	}
	dev, _ := parsed["device"].(map[string]any)
	if dev["via_device"] != "moorage_host_local" {
		t.Fatalf("via_device = %v, want moorage_host_local", dev["via_device"])
	}

	// Delete stack + check -> empty retained payloads must clear HA entities.
	mu.Lock()
	curSnap = Snapshot{Hosts: snap.Hosts}
	mu.Unlock()
	pub.RemoveStack("local", "jellyfin")
	pub.RemoveCheck(7)
	last = pub.PublishNow(context.Background())
	if !last.OK || last.Entities != 6 {
		t.Fatalf("after deletion last = %+v, want 6 host entities", last)
	}
	if v, ok := brk.Retained(stackDiscTopic); !ok || v != "" {
		t.Fatalf("deleted stack discovery not cleared: %q (%v)", v, ok)
	}
	if v, ok := brk.Retained("ha/binary_sensor/moorage/moorage_check_7/config"); !ok || v != "" {
		t.Fatalf("deleted check discovery not cleared: %q (%v)", v, ok)
	}
}

func TestLiveMosquittoBroker(t *testing.T) {
	broker := os.Getenv("MOORAGE_MQTT_BROKER")
	if broker == "" {
		t.Skip("MOORAGE_MQTT_BROKER not set")
	}
	cfg := Config{BrokerURL: broker, Prefix: "homeassistant"}
	if err := TestConnection(context.Background(), cfg); err != nil {
		t.Fatalf("live TestConnection(%s): %v", broker, err)
	}
	pub := &Publisher{
		Load: func(context.Context) (Config, bool, error) { return cfg, true, nil },
		Collect: func(context.Context) (Snapshot, error) {
			return Snapshot{
				Hosts:  []HostSnap{{ID: "local", Name: "wsl-test", Online: true, CPUPercent: 5.5, RAMPercent: 20.1, DiskPercent: 30.2, RunningStacks: 1}},
				Stacks: []StackSnap{{HostID: "local", HostName: "wsl-test", Name: "demo", State: "running", CPUPercent: 1.2, RAMMB: 42.0}},
			}, nil
		},
		ClientID: "moorage-live-test",
		Interval: time.Hour,
	}
	last := pub.PublishNow(context.Background())
	t.Cleanup(func() { pub.disconnect(true) })
	if !last.OK || last.Status != "connected" || last.Entities != 10 {
		t.Fatalf("live publish last = %+v", last)
	}
}
