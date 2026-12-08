package api

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExpiryCheckValidationAndCAs(t *testing.T) {
	e := newMaintEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := e.mon.Start(ctx); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	cert := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))

	body, _ := json.Marshal(map[string]string{"name": "lab", "pem": cert})
	if r := e.req("POST", "/api/tls-cas", string(body), "tok-viewer"); r.Code != http.StatusForbidden {
		t.Fatalf("viewer added a CA: %d", r.Code)
	}
	r := e.req("POST", "/api/tls-cas", string(body), "tok-admin")
	if r.Code != http.StatusOK {
		t.Fatalf("add CA: %d %s", r.Code, r.Body)
	}
	var ca caDTO
	json.Unmarshal([]byte(r.Body), &ca) //nolint:errcheck
	if r := e.req("POST", "/api/tls-cas", `{"name":"x","pem":"-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"}`, "tok-admin"); r.Code != http.StatusBadRequest {
		t.Fatalf("private key accepted: %d %s", r.Code, r.Body)
	}

	for _, bad := range []string{
		`{"name":"d","kind":"domain","target":"nas.lan","interval":86400,"timeout":10,"retries":1,"channels":[]}`,
		`{"name":"d","kind":"domain","target":"example.com","interval":60,"timeout":10,"retries":1,"channels":[]}`,
		`{"name":"t","kind":"tls","target":"https://x","interval":3600,"timeout":10,"retries":1,"channels":[]}`,
		`{"name":"t","kind":"tls","target":"x.example:993","interval":3600,"timeout":10,"retries":1,"channels":[],"settings":{"warnDays":[900]}}`,
		`{"name":"t","kind":"tls","target":"x.example:993","interval":3600,"timeout":10,"retries":1,"channels":[],"settings":{"certPin":"abc"}}`,
		`{"name":"t","kind":"tls","target":"x.example:993","interval":3600,"timeout":10,"retries":1,"channels":[],"settings":{"caId":"gone"}}`,
	} {
		if res := e.req("POST", "/api/checks", bad, "tok-admin"); res.Code != http.StatusBadRequest {
			t.Errorf("accepted %s: %d", bad, res.Code)
		}
	}
	res := e.req("POST", "/api/checks", `{"name":"mail","kind":"tls","target":"x.example:993","interval":3600,"timeout":10,"retries":1,"enabled":false,"channels":[],"settings":{"warnDays":[1,14,14,7],"caId":"`+ca.ID+`","caPem":"sneaky","keyword":"drop"}}`, "tok-admin")
	if res.Code != http.StatusOK {
		t.Fatalf("tls check: %d %s", res.Code, res.Body)
	}
	list := e.req("GET", "/api/checks", "", "tok-admin").Body
	if !strings.Contains(list, `"warnDays":[14,7,1]`) || strings.Contains(list, "sneaky") || strings.Contains(list, "drop") {
		t.Fatalf("settings not normalised: %s", list)
	}
	if r := e.req("DELETE", "/api/tls-cas/"+ca.ID, "", "tok-admin"); r.Code != http.StatusConflict || !strings.Contains(r.Body, "mail") {
		t.Fatalf("a CA in use was removed: %d %s", r.Code, r.Body)
	}
	apex := e.req("POST", "/api/checks", `{"name":"dom","kind":"domain","target":"www.example.co.uk","interval":86400,"timeout":10,"retries":1,"enabled":false,"channels":[]}`, "tok-admin")
	if apex.Code != http.StatusOK || !strings.Contains(e.req("GET", "/api/checks", "", "tok-admin").Body, `"target":"example.co.uk"`) {
		t.Fatalf("domain check: %d %s", apex.Code, apex.Body)
	}
}
