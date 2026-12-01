package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func zipUploadBody(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	for name, data := range files {
		fw, _ := zw.Create(name)
		fw.Write([]byte(data))
	}
	zw.Close()
	return zb.String(), "application/zip"
}

func TestStackFromZip(t *testing.T) {
	env := newTemplateEnv(t)
	upload := func(token string, files map[string]string) (int, string) {
		body, ctype := zipUploadBody(t, files)
		w := do(env.h, "POST", "/api/hosts/local/stacks/zip", body, map[string]string{csrfHeader: "1", "Content-Type": ctype, "Cookie": cookieName + "=" + token})
		return w.Code, w.Body.String()
	}
	files := map[string]string{
		"app-main/docker-compose.yml": "services:\n  web:\n    image: nginx\n",
		"app-main/.env":               "A=1\n",
		"app-main/conf/app.conf":      "listen 80;\n",
	}
	if code, _ := upload("tok-viewer", files); code != http.StatusForbidden {
		t.Fatalf("viewer upload: %d", code)
	}
	if code, body := upload("tok-admin", map[string]string{"compose.yaml": "services: {}\n", "../x": "evil"}); code != http.StatusBadRequest || !strings.Contains(body, "inside the folder") {
		t.Fatalf("path escape: %d %s", code, body)
	}
	code, body := upload("tok-admin", files)
	if code != http.StatusOK {
		t.Fatalf("upload: %d %s", code, body)
	}
	var prev struct {
		ID      string `json:"id"`
		Compose string `json:"compose"`
		Env     string `json:"env"`
		Files   []struct {
			Path string `json:"path"`
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(body), &prev); err != nil || prev.ID == "" || prev.Env != "A=1\n" || len(prev.Files) != 1 || prev.Files[0].Path != "conf/app.conf" {
		t.Fatalf("preview: %s %v", body, err)
	}
	create, _ := json.Marshal(map[string]any{"name": "zipped", "compose": prev.Compose, "env": prev.Env, "archive": prev.ID})
	if w := env.req("POST", "/api/hosts/local/stacks", string(create), "tok-admin"); w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	w := env.req("GET", "/api/hosts/local/stacks/zipped/files/content?path=conf/app.conf", "", "tok-admin")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "listen 80;") {
		t.Fatalf("unpacked file: %d %s", w.Code, w.Body)
	}
	// The upload is used up; a second create with the same id is refused.
	again, _ := json.Marshal(map[string]any{"name": "zipped2", "compose": prev.Compose, "archive": prev.ID})
	if w := env.req("POST", "/api/hosts/local/stacks", string(again), "tok-admin"); w.Code != http.StatusBadRequest {
		t.Fatalf("reused archive: %d %s", w.Code, w.Body)
	}
}

func TestDownloadStackZip(t *testing.T) {
	env := newTemplateEnv(t)
	body, ctype := zipUploadBody(t, map[string]string{"compose.yaml": "services: {}\n", ".env": "A=1\n", "conf/app.conf": "listen 80;\n"})
	w := do(env.h, "POST", "/api/hosts/local/stacks/zip", body, map[string]string{csrfHeader: "1", "Content-Type": ctype, "Cookie": cookieName + "=tok-admin"})
	var prev struct {
		ID      string `json:"id"`
		Compose string `json:"compose"`
		Env     string `json:"env"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &prev); err != nil || prev.ID == "" {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	create, _ := json.Marshal(map[string]any{"name": "dl", "compose": prev.Compose, "env": prev.Env, "archive": prev.ID})
	if w := env.req("POST", "/api/hosts/local/stacks", string(create), "tok-admin"); w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if w := env.req("GET", "/api/hosts/local/stacks/dl/zip", "", "tok-viewer"); w.Code != http.StatusForbidden {
		t.Fatalf("viewer download: %d", w.Code)
	}
	w = env.req("GET", "/api/hosts/local/stacks/dl/zip", "", "tok-admin")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("download: %d %s", w.Code, w.Header())
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range zr.File {
		got[f.Name] = true
	}
	for _, want := range []string{"compose.yaml", ".env", "conf/app.conf"} {
		if !got[want] {
			t.Errorf("%s missing from the ZIP: %v", want, got)
		}
	}
}
