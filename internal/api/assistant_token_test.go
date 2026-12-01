package api

import (
	"context"
	"strings"
	"testing"

	"moorage/internal/store"
)

// moorage ask: a read token may chat (as a viewer) but never decide a proposal.
func TestReadTokenAssistantChat(t *testing.T) {
	env := newAuditEnv(t)
	secret := "mrg_read_test_token_secret_0123456789"
	if _, err := env.db.CreateAPIToken(context.Background(), store.APIToken{Name: "ask", TokenHash: hashAPIToken(secret), Role: "admin", Scopes: []string{"read"}, CreatedBy: "admin"}); err != nil {
		t.Fatal(err)
	}
	bearer := func(method, path, body string) (int, string) {
		w := do(env.h, method, path, body, map[string]string{"Authorization": "Bearer " + secret, "Content-Type": "application/json"})
		return w.Code, w.Body.String()
	}
	// Past the token check: the add-on is simply off in this test.
	if code, body := bearer("POST", "/api/assistant/chat", `{"messages":[{"role":"user","text":"hi"}]}`); code != 403 || !strings.Contains(body, "add-on is off") {
		t.Fatalf("chat with read token: %d %s", code, body)
	}
	if code, body := bearer("POST", "/api/assistant/actions/1/apply", `{}`); code != 403 || !strings.Contains(body, "lacks permission") {
		t.Fatalf("apply with read token: %d %s", code, body)
	}
}
