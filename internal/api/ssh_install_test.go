package api

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// startTestSSHServer answers every exec request like a forced install command would:
// it prints a line and exits 0, but only for the one authorized key.
func startTestSSHServer(t *testing.T, authorized ssh.PublicKey) (addr, hostFP string) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if bytes.Equal(key.Marshal(), authorized.Marshal()) {
			return nil, nil
		}
		return nil, errors.New("denied")
	}}
	// a real sshd offers several host keys: the confirmed one must be the ed25519 one
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ecSigner, err := ssh.NewSignerFromKey(ec)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AddHostKey(ecSigner)
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				sc, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				defer sc.Close()
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					if nc.ChannelType() != "session" {
						_ = nc.Reject(ssh.UnknownChannelType, "no")
						continue
					}
					ch, creqs, err := nc.Accept()
					if err != nil {
						return
					}
					go func() {
						for rq := range creqs {
							if rq.Type != "exec" {
								_ = rq.Reply(false, nil)
								continue
							}
							_ = rq.Reply(true, nil)
							_, _ = ch.Write([]byte("agent installed\n"))
							_, _ = ch.SendRequest("exit-status", false, []byte{0, 0, 0, 0})
							_ = ch.Close()
						}
					}()
				}
			}()
		}
	}()
	return ln.Addr().String(), ssh.FingerprintSHA256(signer.PublicKey())
}

func TestSSHInstall(t *testing.T) {
	env := newTemplateEnv(t)
	if w := env.req("GET", "/api/agents/ssh-key", "", "tok-viewer"); w.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d", w.Code)
	}
	if w := env.req("POST", "/api/agents/ssh-install", `{"host":"127.0.0.1"}`, "tok-admin"); w.Code != http.StatusBadRequest {
		t.Fatalf("no key yet: %d %s", w.Code, w.Body)
	}
	w := env.req("POST", "/api/agents/ssh-key", `{}`, "tok-admin")
	if w.Code != http.StatusOK {
		t.Fatalf("create key: %d %s", w.Code, w.Body)
	}
	var key struct {
		PublicKey   string `json:"publicKey"`
		Fingerprint string `json:"fingerprint"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &key)
	if !strings.HasPrefix(key.PublicKey, "ssh-ed25519 ") || !strings.HasSuffix(key.PublicKey, " moorage") || strings.Contains(w.Body.String(), "PRIVATE") {
		t.Fatalf("key = %s", w.Body)
	}
	if w := env.req("POST", "/api/agents/ssh-key", `{}`, "tok-admin"); w.Code != http.StatusConflict {
		t.Fatalf("second key without regenerate: %d", w.Code)
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(key.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	addr, hostFP := startTestSSHServer(t, pub)
	host, port, _ := net.SplitHostPort(addr)
	body := func(fp string) string {
		return fmt.Sprintf(`{"host":%q,"port":%s,"user":"root","hostKey":%q}`, host, port, fp)
	}

	// first call: nothing is run, the fingerprint comes back for confirmation
	w = env.req("POST", "/api/agents/ssh-install", body(""), "tok-admin")
	var conf struct{ Fingerprint string }
	_ = json.Unmarshal(w.Body.Bytes(), &conf)
	if w.Code != http.StatusConflict || conf.Fingerprint != hostFP {
		t.Fatalf("first call: %d %s (want fingerprint %s)", w.Code, w.Body, hostFP)
	}
	if w := env.req("POST", "/api/agents/ssh-install", body("SHA256:wrong"), "tok-admin"); w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "not the one you confirmed") {
		t.Fatalf("wrong fingerprint: %d %s", w.Code, w.Body)
	}
	w = env.req("POST", "/api/agents/ssh-install", body(hostFP), "tok-admin")
	if w.Code != http.StatusAccepted {
		t.Fatalf("install: %d %s", w.Code, w.Body)
	}
	var job struct{ ID string }
	_ = json.Unmarshal(w.Body.Bytes(), &job)
	var st struct {
		Done   bool
		OK     bool
		Output string
	}
	for i := 0; i < 100 && !st.Done; i++ {
		time.Sleep(50 * time.Millisecond)
		_ = json.Unmarshal(env.req("GET", "/api/agents/ssh-install/"+job.ID, "", "tok-admin").Body.Bytes(), &st)
	}
	if !st.Done || !st.OK || !strings.Contains(st.Output, "agent installed") {
		t.Fatalf("job = %+v", st)
	}

	// a key made for another hub is refused by the host
	if w := env.req("POST", "/api/agents/ssh-key", `{"regenerate":true}`, "tok-admin"); w.Code != http.StatusOK {
		t.Fatalf("regenerate: %d", w.Code)
	}
	if w := env.req("POST", "/api/agents/ssh-install", body(hostFP), "tok-admin"); w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "refused Moorage's key") {
		t.Fatalf("old line after regenerate: %d %s", w.Code, w.Body)
	}

	// input checks and the metadata guard
	for _, bad := range []string{`{"host":"a b"}`, `{"host":"x","user":"ro ot"}`, `{"host":"x","port":70000}`} {
		if w := env.req("POST", "/api/agents/ssh-install", bad, "tok-admin"); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	if w := env.req("POST", "/api/agents/ssh-install", `{"host":"169.254.169.254"}`, "tok-admin"); w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "blocked") {
		t.Fatalf("metadata address: %d %s", w.Code, w.Body)
	}
	if w := env.req("DELETE", "/api/agents/ssh-key", "", "tok-admin"); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", w.Code)
	}
	var gone sshKeyDTO
	_ = json.Unmarshal(env.req("GET", "/api/agents/ssh-key", "", "tok-admin").Body.Bytes(), &gone)
	if gone.Exists {
		t.Fatal("the key is still there after delete")
	}
}
