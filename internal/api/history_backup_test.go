package api

import (
	"net/http"
	"strings"
	"testing"

	"filippo.io/age"
)

func TestHistoryBackupSettings(t *testing.T) {
	e := newMaintEnv(t)
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	put := func(url, key, token string) int {
		return e.req("PUT", "/api/history-backup", `{"url":"`+url+`","publicKey":"`+key+`","token":"`+token+`"}`, "tok-admin").Code
	}
	pub := id.Recipient().String()
	for name, code := range map[string]int{
		"private key instead of public": put("https://git.example.com/a.git", id.String(), "t0ken"),
		"token in the URL":              put("https://x:y@git.example.com/a.git", pub, "t0ken"),
		"no token":                      put("https://git.example.com/a.git", pub, ""),
	} {
		if code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, code)
		}
	}
	if code := put("https://git.example.com/a.git", pub, "t0ken"); code != http.StatusNoContent {
		t.Fatalf("save: %d", code)
	}
	if body := e.req("GET", "/api/history-backup", "", "tok-admin").Body; strings.Contains(body, "t0ken") || !strings.Contains(body, `"hasToken":true`) {
		t.Fatalf("token handling: %s", body)
	}
	if code := put("https://git.example.com/a.git", pub, ""); code != http.StatusNoContent {
		t.Errorf("keeping the token: %d", code)
	}
	if code := put("https://elsewhere.example.com/a.git", pub, ""); code != http.StatusBadRequest {
		t.Errorf("the stored token must not follow to another address: %d", code)
	}
	if code := put("", "", ""); code != http.StatusNoContent {
		t.Errorf("turn off: %d", code)
	}
	if body := e.req("GET", "/api/history-backup", "", "tok-admin").Body; !strings.Contains(body, `"hasToken":false`) {
		t.Errorf("token kept after turning off: %s", body)
	}
}
