package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"moorage/internal/engine"
	"moorage/internal/host"
	"moorage/internal/lint"
)

func seedHostPorts(t *testing.T, hostID string, ports ...engine.PortEntry) {
	t.Helper()
	hostPortCache.mu.Lock()
	hostPortCache.m[hostID] = cachedPorts{
		at:  time.Now(),
		rep: engine.PortReport{Ports: ports, Native: true},
	}
	hostPortCache.mu.Unlock()
	t.Cleanup(func() {
		hostPortCache.mu.Lock()
		delete(hostPortCache.m, hostID)
		hostPortCache.mu.Unlock()
	})
}

func TestValidateDraftWithGeneratedPort(t *testing.T) {
	env := newTemplateEnv(t)
	seedHostPorts(t, host.LocalID, engine.PortEntry{
		Port:   8090,
		Proto:  "tcp",
		Source: engine.PortSourceStack,
		Stack:  "beszel",
		State:  engine.PortStateRunning,
	})

	compose := "services:\n  deck:\n    image: ghcr.io/literally-davca/deck:latest\n    ports:\n      - \"@generate(port, 8090):8090\"\n"
	body, err := json.Marshal(lintReq{Compose: compose, Deploy: false})
	if err != nil {
		t.Fatal(err)
	}
	w := env.req("POST", "/api/hosts/local/stacks/deck/validate", string(body), "tok-admin")
	if w.Code != http.StatusOK {
		t.Fatalf("validate status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		OK     bool         `json:"ok"`
		Error  string       `json:"error"`
		Issues []lint.Issue `json:"issues"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.Error != "" {
		t.Fatalf("expected ok=true, got ok=%v error=%q issues=%+v", resp.OK, resp.Error, resp.Issues)
	}
	var hasPending bool
	for _, is := range resp.Issues {
		if is.Code == "port-taken" {
			t.Fatalf("unexpected port-taken after @generate(port, 8090): %+v", is)
		}
		if is.Code == "generate-pending" {
			hasPending = true
		}
	}
	if !hasPending {
		t.Fatalf("expected generate-pending issue, got %+v", resp.Issues)
	}

	// Invalid @generate kind in ports: returns the clear linter error instead of compose-go hostPort error.
	badCompose := "services:\n  deck:\n    image: ghcr.io/literally-davca/deck:latest\n    ports:\n      - \"@generate(password):8090\"\n"
	badBody, _ := json.Marshal(lintReq{Compose: badCompose})
	w = env.req("POST", "/api/hosts/local/stacks/deck/validate", string(badBody), "tok-admin")
	if w.Code != http.StatusOK {
		t.Fatalf("bad validate status=%d body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.OK || !strings.Contains(resp.Error, "@generate(port") {
		t.Fatalf("expected clear @generate error, got ok=%v error=%q", resp.OK, resp.Error)
	}
}

func TestLintDeclaredExcludesGeneratedPorts(t *testing.T) {
	compose := "services:\n  deck:\n    image: nginx:1.27\n    ports:\n      - \"@generate(port, 8090):8090\"\n      - \"8091:8091\"\n"
	got := lintDeclared(context.Background(), "deck", compose, "")
	if !slices.Equal(got, []int{8091}) {
		t.Fatalf("lintDeclared = %v, want [8091]", got)
	}
}

func TestUpdateStackReturnsRewrittenComposeWhenEnvAlreadyPresent(t *testing.T) {
	env := newTemplateEnv(t)
	initBody, _ := json.Marshal(map[string]string{
		"name":    "deck",
		"compose": "services:\n  deck:\n    image: nginx:1.27\n    ports:\n      - \"8095:8090\"\n",
		"env":     "SERVICE_PORT_DECK=8095\n",
	})
	if w := env.req("POST", "/api/hosts/local/stacks", string(initBody), "tok-admin"); w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	updBody, _ := json.Marshal(map[string]string{
		"compose": "services:\n  deck:\n    image: nginx:1.27\n    ports:\n      - \"@generate(port, 8090):8090\"\n",
		"env":     "SERVICE_PORT_DECK=8095\n",
	})
	w := env.req("PUT", "/api/hosts/local/stacks/deck", string(updBody), "tok-admin")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK with rewritten compose, got %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Compose string `json:"compose"`
		Env     string `json:"env"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Compose, "${SERVICE_PORT_DECK}:8090") {
		t.Fatalf("expected rewritten compose, got %s", resp.Compose)
	}
}
