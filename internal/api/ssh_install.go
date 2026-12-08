package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"moorage/internal/netguard"
	"moorage/internal/store"
)

// ---- install an agent over SSH ---------------------------------------------------------
//
// Moorage keeps one ed25519 key. The admin pastes `restrict,command="<agent install>" <key>`
// into the new host's authorized_keys, so the key can run that one install and nothing else:
// the server runs the forced command whatever the client asks for, and the client here asks
// for a constant, harmless name. The private key stays in the hub's settings (like the other
// secrets there) and is never sent anywhere. The host's key fingerprint is shown once and
// confirmed by the admin before the first login; nothing about the host is stored.

const (
	sshClientCommand = "moorage-agent-install" // ignored by a forced command
	sshInstallLimit  = 10 * time.Minute
	sshOutputLimit   = 64 << 10
)

var (
	sshUserRe = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	sshHostRe = regexp.MustCompile(`^[A-Za-z0-9._:\[\]-]{1,253}$`)
)

type sshKeyRecord struct {
	Private string `json:"private"` // PKCS#8 PEM
	Public  string `json:"public"`  // authorized_keys form with the comment "moorage"
}

func newSSHKeyRecord() (sshKeyRecord, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return sshKeyRecord{}, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return sshKeyRecord{}, err
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		return sshKeyRecord{}, err
	}
	return sshKeyRecord{
		Private: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		Public:  strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp))) + " moorage",
	}, nil
}

func (s *Server) sshKey(ctx context.Context) (sshKeyRecord, bool, error) {
	var k sshKeyRecord
	raw, err := s.store.GetSetting(ctx, store.SettingSSHInstallKey)
	if err != nil || raw == "" {
		return k, false, err
	}
	if err := json.Unmarshal([]byte(raw), &k); err != nil || k.Private == "" {
		return k, false, errors.New("the stored SSH key is unreadable: create a new one")
	}
	return k, true, nil
}

func (k sshKeyRecord) fingerprint() string {
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(k.Public))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(pk)
}

type sshKeyDTO struct {
	Exists      bool   `json:"exists"`
	PublicKey   string `json:"publicKey,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

func (s *Server) getSSHKey(w http.ResponseWriter, r *http.Request) {
	k, ok, err := s.sshKey(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeJSON(w, http.StatusOK, sshKeyDTO{})
		return
	}
	writeJSON(w, http.StatusOK, sshKeyDTO{Exists: true, PublicKey: k.Public, Fingerprint: k.fingerprint()})
}

// createSSHKey makes the key; with one already there it needs regenerate=true, because
// every authorized_keys line made with the old key stops working.
func (s *Server) createSSHKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Regenerate bool `json:"regenerate"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if _, ok, _ := s.sshKey(r.Context()); ok && !req.Regenerate {
		writeErr(w, http.StatusConflict, "There is a key already. Making a new one invalidates every line you pasted on hosts.")
		return
	}
	k, err := newSSHKeyRecord()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	b, _ := json.Marshal(k)
	if err := s.store.SetSetting(r.Context(), store.SettingSSHInstallKey, string(b)); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	setAuditTarget(r, k.fingerprint())
	writeJSON(w, http.StatusOK, sshKeyDTO{Exists: true, PublicKey: k.Public, Fingerprint: k.fingerprint()})
}

func (s *Server) deleteSSHKey(w http.ResponseWriter, r *http.Request) {
	if err := s.store.SetSetting(r.Context(), store.SettingSSHInstallKey, ""); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- jobs ------------------------------------------------------------------------------

type sshJob struct {
	mu     sync.Mutex
	out    bytes.Buffer
	done   bool
	err    string
	expiry time.Time
}

func (j *sshJob) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if room := sshOutputLimit - j.out.Len(); room > 0 {
		if len(p) > room {
			p = p[:room]
		}
		j.out.Write(p)
	}
	return len(p), nil
}

func (j *sshJob) finish(err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.done = true
	if err != nil {
		j.err = err.Error()
	}
}

var sshJobs = struct {
	sync.Mutex
	m map[string]*sshJob
}{m: map[string]*sshJob{}}

func newSSHJob() (string, *sshJob) {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	j := &sshJob{expiry: time.Now().Add(time.Hour)}
	sshJobs.Lock()
	defer sshJobs.Unlock()
	for k, v := range sshJobs.m {
		if time.Now().After(v.expiry) {
			delete(sshJobs.m, k)
		}
	}
	sshJobs.m[id] = j
	return id, j
}

type sshInstallReq struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	User string `json:"user"`
	// HostKey is the fingerprint the admin confirmed; empty on the first call.
	HostKey string `json:"hostKey"`
}

var errSSHConfirm = errors.New("confirm the host key")

// startSSHInstall logs in with Moorage's key and runs the install in the background. The
// first call (no HostKey) only reads the host's fingerprint and answers 409 with it.
func (s *Server) startSSHInstall(w http.ResponseWriter, r *http.Request) {
	var req sshInstallReq
	if !readJSON(w, r, &req) {
		return
	}
	req.Host, req.User = strings.TrimSpace(req.Host), strings.TrimSpace(req.User)
	if req.User == "" {
		req.User = "root"
	}
	if req.Port == 0 {
		req.Port = 22
	}
	if !sshHostRe.MatchString(req.Host) || req.Port < 1 || req.Port > 65535 || !sshUserRe.MatchString(req.User) {
		writeErr(w, http.StatusBadRequest, "Give a host name or address, a port and a plain user name.")
		return
	}
	k, ok, err := s.sshKey(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusBadRequest, "Create Moorage's SSH key first.")
		return
	}
	signer, err := ssh.ParsePrivateKey([]byte(k.Private))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "The stored SSH key is unreadable: create a new one.")
		return
	}
	setAuditTarget(r, req.User+"@"+req.Host)

	seen := ""
	cfg := &ssh.ClientConfig{
		User:    req.User,
		Auth:    []ssh.AuthMethod{ssh.PublicKeys(signer)},
		Timeout: 15 * time.Second,
		// ed25519 first: the dialog tells the admin to compare that key's fingerprint
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521,
			ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			seen = ssh.FingerprintSHA256(key)
			if req.HostKey == "" {
				return errSSHConfirm
			}
			if req.HostKey != seen {
				return errors.New("the host's SSH key is not the one you confirmed")
			}
			return nil
		},
	}
	addr := net.JoinHostPort(strings.Trim(req.Host, "[]"), strconv.Itoa(req.Port))
	conn, err := netguard.Dialer(15*time.Second, false).DialContext(r.Context(), "tcp", addr)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "Can't reach "+addr+": "+err.Error())
		return
	}
	cc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		switch {
		case seen != "" && req.HostKey == "":
			writeJSON(w, http.StatusConflict, map[string]string{"error": "Confirm the SSH host key fingerprint of this host: " + seen, "fingerprint": seen})
		case strings.Contains(err.Error(), "unable to authenticate"):
			writeErr(w, http.StatusBadGateway, "The host refused Moorage's key. Add the line shown above to ~/.ssh/authorized_keys of "+req.User+" on that host.")
		default:
			writeErr(w, http.StatusBadGateway, "SSH to "+addr+" failed: "+err.Error())
		}
		return
	}
	client := ssh.NewClient(cc, chans, reqs)
	id, job := newSSHJob()
	s.log.Info("ssh agent install started", "target", req.User+"@"+addr, "user", currentUser(r).Username)
	go func() {
		defer client.Close()
		timer := time.AfterFunc(sshInstallLimit, func() { client.Close() })
		defer timer.Stop()
		sess, err := client.NewSession()
		if err != nil {
			job.finish(err)
			return
		}
		defer sess.Close()
		sess.Stdout, sess.Stderr = job, job
		job.finish(sess.Run(sshClientCommand))
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{"id": id})
}

func (s *Server) sshInstallStatus(w http.ResponseWriter, r *http.Request) {
	sshJobs.Lock()
	j := sshJobs.m[r.PathValue("id")]
	sshJobs.Unlock()
	if j == nil {
		writeErr(w, http.StatusNotFound, "No such install, or it is more than an hour old.")
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"done": j.done, "ok": j.done && j.err == "", "error": j.err, "output": j.out.String()})
}
