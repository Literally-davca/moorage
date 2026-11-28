package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// M21C: MOORAGE_RESTORE_FILE=remote takes the newest backup from WebDAV, restores it with
// MOORAGE_BACKUP_PASSWORD and removes the downloaded file.
func TestRestoreFromRemote(t *testing.T) {
	ctx := context.Background()
	payload, err := os.ReadFile(makeBackup(t, "remote-pw-123"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		switch {
		case r.Method == "PROPFIND":
			w.WriteHeader(207)
			w.Write([]byte(`<multistatus xmlns="DAV:"><response><href>/dav/</href></response>` +
				`<response><href>/dav/moorage-backup-20261101-040000.mbk</href></response>` +
				`<response><href>/dav/moorage-backup-20261127-040000.mbk</href></response>` +
				`<response><href>/dav/notes.txt</href></response></multistatus>`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "20261127-040000.mbk"):
			w.Write(payload)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	env := map[string]string{
		"MOORAGE_BACKUP_WEBDAV_URL": srv.URL + "/dav", "MOORAGE_BACKUP_WEBDAV_ALLOW_PRIVATE": "true", "MOORAGE_BACKUP_PASSWORD": "remote-pw-123",
	}
	data := t.TempDir()

	if _, err := RestoreAtStart(ctx, RestoreOptions{File: "remote:moorage-backup-20250101-000000.mbk", DataDir: data, Env: env}, nil); err == nil ||
		!strings.Contains(err.Error(), "moorage-backup-20261127-040000.mbk") {
		t.Fatalf("missing name: the error should list what was found, got %v", err)
	}

	rep, err := RestoreAtStart(ctx, RestoreOptions{File: "remote", DataDir: data, StacksDir: t.TempDir(), Env: env}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(rep.File, "moorage-backup-20261127-040000.mbk") || !fileExists(filepath.Join(data, "moorage.db")) {
		t.Fatalf("report %+v", rep)
	}
	if fileExists(rep.File) {
		t.Error("the downloaded backup was kept after a successful restore")
	}
}

func TestRemoteRestoreNeedsStorage(t *testing.T) {
	_, err := RestoreAtStart(context.Background(), RestoreOptions{File: "remote", DataDir: t.TempDir(), Env: map[string]string{}}, nil)
	if err == nil || !strings.Contains(err.Error(), "MOORAGE_BACKUP_WEBDAV_URL") {
		t.Fatalf("got %v", err)
	}
}
