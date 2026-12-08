package standby

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"moorage/internal/api"
	"moorage/internal/config"
	"moorage/internal/host"
	"moorage/internal/store"
	"moorage/internal/tunnel"
)

// A standby pairs once, keeps the last complete copy, and after promotion it is a hub with
// a higher epoch that can tell the old one to stop.
func TestPairCopyPromoteFence(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	dirA, dirB := t.TempDir(), t.TempDir()

	st, err := store.Open(dirA)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetSetting(ctx, "marker", "from the primary"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertPendingUser(ctx, store.User{Username: "admin", PasswordHash: "x", Role: "admin", TOTPSecret: "JBSWY3DPEHPK3PXP"}); err != nil {
		t.Fatal(err)
	}
	if u, err := st.UserByName(ctx, "admin"); err != nil {
		t.Fatal(err)
	} else if err := st.ActivateUser(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	ca, err := tunnel.LoadOrCreateCA(filepath.Join(dirA, "ca"))
	if err != nil {
		t.Fatal(err)
	}
	srv := api.New(config.Config{DataDir: dirA}, nil, st, nil, nil, nil, log, "test")
	fenced := make(chan int, 1)
	hub := &tunnel.Hub{CA: ca, St: st, Reg: host.NewRegistry(nil, "", false, st), Log: log, Version: "test",
		Snapshot: srv.WriteStandbyCopy, OnFenced: func(n int) { fenced <- n }}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go hub.ServeListener(ctx, ln) //nolint:errcheck

	code, _, err := hub.NewStandbyCode(ctx)
	if err != nil {
		t.Fatal(err)
	}
	opt := Options{Primary: ln.Addr().String(), Code: code, DataDir: dirB, Version: "test"}
	n, err := newNode(opt, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.pull(ctx); err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(n.path("copy.mbk"))
	if err != nil {
		t.Fatal(err)
	}
	// the code works once
	other, _ := newNode(Options{Primary: opt.Primary, Code: code, DataDir: t.TempDir()}, log)
	if err := other.pull(ctx); err == nil || !strings.Contains(err.Error(), "used or expired") {
		t.Fatalf("second pairing: %v", err)
	}
	// a copy that breaks off never replaces the good one
	hub.Snapshot = func(ctx context.Context, w io.Writer, _ string) error {
		w.Write([]byte("half a copy")) //nolint:errcheck
		return errors.New("disk on fire")
	}
	if err := n.pull(ctx); err == nil {
		t.Fatal("a broken copy was accepted")
	}
	if now, _ := os.ReadFile(n.path("copy.mbk")); string(now) != string(good) {
		t.Fatal("the good copy was replaced")
	}

	page := httptest.NewServer(n.handler())
	defer page.Close()
	post := func(code string) int {
		res, err := http.PostForm(page.URL+"/promote", url.Values{"code": {code}})
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if got := post("wrong"); got != http.StatusForbidden {
		t.Fatalf("wrong code: %d", got)
	}
	if _, done := WasPromoted(dirB); done {
		t.Fatal("promoted without the code")
	}
	if got := post(n.code); got != http.StatusOK {
		t.Fatalf("promote: %d", got)
	}
	p, done := WasPromoted(dirB)
	if !done || p.Epoch != 1 || p.Primary != opt.Primary {
		t.Fatalf("promotion record: %v %+v", done, p)
	}
	copied, err := store.Open(dirB)
	if err != nil {
		t.Fatal(err)
	}
	defer copied.Close()
	marker, _ := copied.GetSetting(ctx, "marker")
	epoch, _ := copied.GetSetting(ctx, tunnel.SettingHubEpoch)
	if marker != "from the primary" || epoch != "1" {
		t.Fatalf("restored data: %q epoch %q", marker, epoch)
	}
	if _, ok := tunnel.ReadStandbyPeer(ctx, copied); ok {
		t.Fatal("the new hub still thinks it has a standby")
	}
	same, err := tunnel.LoadOrCreateCA(filepath.Join(dirB, "ca"))
	if err != nil || same.Fingerprint() != ca.Fingerprint() {
		t.Fatalf("the CA wasn't taken over: %v", err)
	}
	FenceOld(ctx, same, p.Primary, p.Epoch, log)
	select {
	case got := <-fenced:
		if got != 1 {
			t.Fatalf("fenced with epoch %d", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the old hub wasn't told to stop")
	}
}
