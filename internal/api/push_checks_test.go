package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"moorage/internal/monitor"
	"moorage/internal/store"
)

func TestPushCheckEndpoints(t *testing.T) {
	e := newMaintEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := e.mon.Start(ctx); err != nil {
		t.Fatal(err)
	}
	r := e.req("POST", "/api/checks", `{"name":"backup","kind":"push","interval":86400,"enabled":true,"settings":{"grace":60},"channels":[]}`, "tok-admin")
	if r.Code != http.StatusOK {
		t.Fatalf("create: %d %s", r.Code, r.Body)
	}
	var created struct{ ID int64 }
	json.Unmarshal([]byte(r.Body), &created) //nolint:errcheck
	path := "/api/checks/" + itoa(created.ID)

	var dto struct {
		Push *pushDTO `json:"push"`
	}
	json.Unmarshal([]byte(e.req("GET", path, "", "tok-admin").Body), &dto) //nolint:errcheck
	if dto.Push == nil || !strings.Contains(dto.Push.URL, "/api/push/push_") {
		t.Fatalf("admin sees no push URL: %+v", dto.Push)
	}
	token := dto.Push.URL[strings.Index(dto.Push.URL, "/api/push/"):]
	for _, viewer := range []string{e.req("GET", path, "", "tok-viewer").Body, e.req("GET", "/api/checks", "", "tok-viewer").Body} {
		if strings.Contains(viewer, "push_") {
			t.Fatalf("a viewer sees the token: %s", viewer)
		}
	}

	// no session and no CSRF header: the token is the credential
	ping := func(method, p, body, contentType string) int {
		return do(e.h, method, p, body, map[string]string{"Content-Type": contentType}).Code
	}
	if c := ping("GET", token+"?status=up&msg=OK&ping=12", "", ""); c != http.StatusOK {
		t.Fatalf("ping: %d", c)
	}
	if s := e.mon.State(created.ID); s.Status != monitor.StatusUp || s.Last.LatencyMS != 12 {
		t.Fatalf("state %+v", s.Last)
	}
	if c := ping("POST", token+"/3", "rsync: no space left", "text/plain"); c != http.StatusOK {
		t.Fatalf("exit code ping: %d", c)
	}
	if s := e.mon.State(created.ID); s.Status != monitor.StatusDown || s.Last.Msg != "Exit code 3." {
		t.Fatalf("state %+v", s.Last)
	}
	if body := e.req("GET", path, "", "tok-viewer").Body; strings.Contains(body, "no space left") {
		t.Fatalf("a viewer sees the job output: %s", body)
	}
	if body := e.req("GET", path, "", "tok-admin").Body; !strings.Contains(body, "no space left") {
		t.Fatalf("the admin doesn't see the job output: %s", body)
	}
	if c := ping("POST", token, "status=up&msg=fine", "application/x-www-form-urlencoded"); c != http.StatusOK {
		t.Fatalf("form ping: %d", c)
	}
	for _, bad := range []string{"/api/push/push_nope", token + "/999", token + "/huh"} {
		if c := ping("GET", bad, "", ""); c != http.StatusNotFound {
			t.Fatalf("%s: %d", bad, c)
		}
	}
	if c := ping("DELETE", token, "", ""); c != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE: %d", c)
	}

	if r := e.req("POST", path+"/rotate-token", "", "tok-viewer"); r.Code != http.StatusForbidden {
		t.Fatalf("viewer rotate: %d", r.Code)
	}
	if r := e.req("POST", path+"/rotate-token", "", "tok-admin"); r.Code != http.StatusOK {
		t.Fatalf("rotate: %d %s", r.Code, r.Body)
	}
	if c := ping("GET", token, "", ""); c != http.StatusNotFound {
		t.Fatalf("old URL still works: %d", c)
	}

	e.srv.cfg.Demo = true
	c, _ := e.db.PushState(context.Background(), created.ID)
	if code := ping("GET", "/api/push/"+c.Token, "", ""); code != http.StatusForbidden {
		t.Fatalf("demo: %d", code)
	}
}

// The push URL follows the public URL saved in Settings; a LAN http:// address is fine.
func TestPushURLUsesSavedPublicURL(t *testing.T) {
	e := newMaintEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := e.mon.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.db.SetSetting(ctx, store.SettingPublicURL, "http://moorage.lan:5080/"); err != nil {
		t.Fatal(err)
	}
	r := e.req("POST", "/api/checks", `{"name":"job","kind":"push","interval":3600,"enabled":true,"settings":{},"channels":[]}`, "tok-admin")
	var created struct{ ID int64 }
	json.Unmarshal([]byte(r.Body), &created) //nolint:errcheck
	body := e.req("GET", "/api/checks/"+itoa(created.ID), "", "tok-admin").Body
	if !strings.Contains(body, `"url":"http://moorage.lan:5080/api/push/push_`) {
		t.Fatalf("%d %s", r.Code, body)
	}
}
