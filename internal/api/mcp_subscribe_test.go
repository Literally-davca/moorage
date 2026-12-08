package api

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"moorage/internal/config"
	"moorage/internal/engine"
	"moorage/internal/host"
	"moorage/internal/store"
)

type flipHost struct {
	host.Host
	status *atomic.Value
}

func (h flipHost) ListStacks(context.Context) ([]engine.StackSummary, error) {
	return []engine.StackSummary{{Name: "app", Status: h.status.Load().(string)}}, nil
}

func TestMCPSubscribe(t *testing.T) {
	ctx := context.Background()
	old := mcpPoll
	mcpPoll = 20 * time.Millisecond
	t.Cleanup(func() { mcpPoll = old })

	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	status := &atomic.Value{}
	status.Store("up")
	reg := host.NewRegistry(flipHost{status: status}, "box", false, db)
	api := New(config.Config{}, nil, db, reg, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), "test")
	if err := db.SetAddon(ctx, addonMCPServer, true); err != nil {
		t.Fatal(err)
	}
	plain, hash := generateRandomToken("mr_mcp_")
	token, err := db.CreateMCPToken(ctx, "sub", hash, []store.MCPACLRule{{HostID: "*", StackPattern: "app*", Scope: "read"}}, false, time.Time{}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(srv.Close)
	t.Cleanup(api.CloseStreams)

	call := func(method, session, body string) *http.Response {
		req, _ := http.NewRequest(method, srv.URL+"/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+plain)
		req.Header.Set("Accept", "application/json, text/event-stream")
		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	text := func(res *http.Response) string {
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	init := call("POST", "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	session := init.Header.Get("Mcp-Session-Id")
	if out := text(init); session == "" || !strings.Contains(out, `"subscribe":true`) || !strings.Contains(out, "2025-03-26") {
		t.Fatalf("initialize: %q %s", session, out)
	}
	if out := text(call("POST", "", `{"jsonrpc":"2.0","id":2,"method":"resources/subscribe","params":{"uri":"moorage://hosts/local"}}`)); !strings.Contains(out, "no session") {
		t.Fatalf("without a session: %s", out)
	}
	if res := call("GET", "nonsense", ""); res.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown session: %d", res.StatusCode)
	}

	subscribe := func(stack string) string {
		return text(call("POST", session, `{"jsonrpc":"2.0","id":3,"method":"resources/subscribe","params":{"uri":"moorage://hosts/local/stacks/`+stack+`"}}`))
	}
	if out := subscribe("secret"); !strings.Contains(out, "forbidden") {
		t.Fatalf("outside the ACL: %s", out)
	}
	if out := subscribe("app"); !strings.Contains(out, `"result"`) {
		t.Fatalf("subscribe: %s", out)
	}

	stream := call("GET", session, "")
	if stream.StatusCode != http.StatusOK || stream.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: %d", stream.StatusCode)
	}
	t.Cleanup(func() { stream.Body.Close() })
	done, told := make(chan struct{}), make(chan string, 8)
	go func() {
		defer close(done)
		for sc := bufio.NewScanner(stream.Body); sc.Scan(); {
			if strings.HasPrefix(sc.Text(), "data:") {
				told <- sc.Text()
			}
		}
	}()
	time.Sleep(5 * mcpPoll) // the first look sets the baseline
	status.Store("down")
	select {
	case line := <-told:
		if !strings.Contains(line, "notifications/resources/updated") || !strings.Contains(line, "hosts/local/stacks/app") {
			t.Fatalf("notification: %s", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no notification after the stack went down")
	}
	// a revoked token loses its stream
	if err := db.DeleteMCPToken(ctx, token.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream stayed open after the token was deleted")
	}
}
