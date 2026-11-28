package api

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"moorage/internal/config"
	"moorage/internal/engine"
	"moorage/internal/host"
	"moorage/internal/store"
	"moorage/internal/tsserve"
)

type m22LinkHost struct {
	host.Host
	ports engine.PortReport
	ts    tsserve.Status
}

func (m m22LinkHost) Info(context.Context) engine.HostInfo {
	return engine.HostInfo{Name: "test-host", NetMode: engine.NetModeHost, HostIP: "100.87.100.2"}
}
func (m m22LinkHost) Network() (string, string) { return "100.87.100.2", "" }
func (m m22LinkHost) Ports(context.Context) (engine.PortReport, error) { return m.ports, nil }
func (m m22LinkHost) TailscaleStatus(context.Context) (tsserve.Status, error) {
	return m.ts, nil
}
func (m m22LinkHost) TailscaleServe(context.Context, int, string) (tsserve.Entry, error) {
	return tsserve.Entry{}, nil
}
func (m m22LinkHost) TailscaleStop(context.Context, int) error { return nil }

func TestM22HostNetworkAndTailscaleLinks(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	h := m22LinkHost{
		ports: engine.PortReport{
			Native: true,
			Ports: []engine.PortEntry{
				{IP: "", Port: 9100, Proto: "tcp", Source: engine.PortSourceHost, State: engine.PortStateListening},
				{IP: "127.0.0.1", Port: 9200, Proto: "tcp", Source: engine.PortSourceHost, State: engine.PortStateListening},
				{IP: "", Port: 45876, Proto: "tcp", Source: engine.PortSourceHost, State: engine.PortStateListening},
			},
		},
		ts: tsserve.Status{
			DNSName: "ep-pi.tail1.ts.net",
			IP:      "100.87.100.2",
			Entries: []tsserve.Entry{
				{Port: 443, URL: "https://ep-pi.tail1.ts.net", Target: "http://127.0.0.1:8090", Kind: "web"},
				{Port: 9101, URL: "http://100.87.100.2:9101", Target: "127.0.0.1:9101", Kind: "tcp"},
				// Port 5001 is held by Tailscale Serve, pointing somewhere else -> hides Fix for 127.0.0.1:5001
				{Port: 5001, URL: "https://ep-pi.tail1.ts.net:5001", Target: "http://10.0.0.9:5001", Kind: "web"},
			},
		},
	}
	reg := host.NewRegistry(h, "test-host", false, db)
	srv := New(config.Config{HostIP: "100.87.100.2"}, nil, db, reg, nil, nil, log, "test")

	st := &engine.Stack{
		StackSummary: engine.StackSummary{Name: "m22-test", Managed: true, Status: engine.StatusUp},
		Compose: `services:
  agent:
    image: henrygd/beszel-agent
    network_mode: host
    expose:
      - "45876"
`,
		Containers: []engine.Container{
			// 1. Host-network via ExposedPorts + nativeListening
			{ID: "c1", Name: "node-exporter", Service: "node-exporter", State: "running", HostNetwork: true, ExposedPorts: []int{9100}},
			// 2. Host-network via compose expose: + nativeListening
			{ID: "c2", Name: "beszel-agent", Service: "agent", State: "running", HostNetwork: true},
			// 3. Loopback matched via Tailscale Web
			{ID: "c3", Name: "beszel", Service: "beszel", State: "running", Ports: []string{"127.0.0.1:8090:8090/tcp"}},
			// 4. Loopback matched via Tailscale TCPForward
			{ID: "c4", Name: "tcp-svc", Service: "tcp-svc", State: "running", Ports: []string{"127.0.0.1:9101:9101/tcp"}},
			// 5. Loopback port 5001 held on tailnet by Tailscale Serve -> no URL, Fix ports hidden
			{ID: "c5", Name: "dockge", Service: "dockge", State: "running", Ports: []string{"127.0.0.1:5001:5001/tcp"}},
		},
	}

	links := srv.decorateStackLinks(context.Background(), host.LocalID, h, st)
	bySvc := map[string]serviceLink{}
	for _, l := range links {
		bySvc[l.Service] = l
	}

	if got := bySvc["node-exporter"]; got.URL != "http://100.87.100.2:9100" || got.Source != linkExpose {
		t.Fatalf("node-exporter: got %+v", got)
	}
	if got := bySvc["agent"]; got.URL != "http://100.87.100.2:45876" || got.Source != linkExpose {
		t.Fatalf("beszel-agent: got %+v", got)
	}
	if got := bySvc["beszel"]; got.URL != "https://ep-pi.tail1.ts.net" || got.Source != linkTailscale {
		t.Fatalf("beszel: got %+v", got)
	}
	if got := bySvc["tcp-svc"]; got.URL != "http://100.87.100.2:9101" || got.Source != linkTailscale {
		t.Fatalf("tcp-svc: got %+v", got)
	}
	if got := bySvc["dockge"]; got.URL != "" || got.Reason != reasonLoopback || len(got.Ports) != 0 {
		t.Fatalf("dockge should have loopback reason without Fix ports when Tailscale holds 5001, got %+v", got)
	}
}

func TestRewritePortLine(t *testing.T) {
	compose := "services:\r\n  beszel:\r\n    ports:\r\n      - \"127.0.0.1:8090:8090\" # web\r\n      - 127.0.0.1:9000:9000/tcp\r\n"
	b := engine.PortBinding{IP: "127.0.0.1", Public: 8090, Private: 8090}
	out, err := rewritePortLine(compose, b, "100.87.100.2")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "      - \"100.87.100.2:8090:8090\" # web\r\n") {
		t.Fatalf("vpn: %q", out)
	}
	out, err = rewritePortLine(compose, engine.PortBinding{IP: "127.0.0.1", Public: 9000, Private: 9000}, "")
	if err != nil || !strings.Contains(out, "      - 9000:9000/tcp\r\n") {
		t.Fatalf("all: %q %v", out, err)
	}
	if _, err := rewritePortLine("services:\n  a:\n    ports:\n      - ${PORT}:80\n", engine.PortBinding{IP: "127.0.0.1", Public: 80, Private: 80}, ""); err == nil || !strings.Contains(err.Error(), "variable") {
		t.Fatalf("variable: %v", err)
	}
}
