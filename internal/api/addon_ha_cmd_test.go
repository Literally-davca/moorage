package api

import (
	"strings"
	"testing"
)

func TestHAApprovalsEmptyIsAList(t *testing.T) {
	w := newMaintEnv(t).req("GET", "/api/addons/home-assistant/approvals", "", "tok-admin")
	if w.Code != 200 || strings.TrimSpace(w.Body) != "[]" {
		t.Fatalf("got %d %q, want 200 []", w.Code, w.Body)
	}
}
