package tunnel

// Passive standby hub. The standby pairs with a one-time code, pulls copies of the hub over
// mutual TLS and is promoted by hand. Fencing: promotion raises the hub epoch, signed with
// the CA key both hubs share. Agents remember the highest epoch they saw and refuse a lower
// one; a hub that is shown a higher one stops acting.

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"moorage/internal/store"
)

// Settings of the standby feature.
const (
	SettingHubEpoch   = "hub_epoch"     // how many promotions this data went through
	SettingHubFenced  = "hub_fenced"    // a newer hub exists: its epoch
	SettingStandby    = "standby_peer"  // StandbyPeer as JSON
	SettingStandbyJob = "standby_copy"  // StandbyCopy as JSON
	settingCode       = "standby_code"  // "<secret hash> <unix expiry>"
	SettingOneAddress = "standby_solo:" // + agent id: it knows only one hub address
)

const (
	headerEpoch  = "Moorage-Epoch"
	headerHubs   = "Moorage-Hubs"
	HeaderSchema = "Moorage-Schema"
	HeaderVer    = "Moorage-Version"
	HeaderSolo   = "Moorage-Solo-Agents" // JSON list of agent names that know one address
)

// StandbyPeer is the one paired standby.
type StandbyPeer struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Password string    `json:"password"` // encrypts the copies
	PairedAt time.Time `json:"pairedAt"`
}

// StandbyCopy is the last copy the standby fetched.
type StandbyCopy struct {
	At      time.Time `json:"at"`
	Version string    `json:"version"` // of the standby
}

func epochDigest(n int) []byte {
	sum := sha256.Sum256([]byte("moorage-epoch:" + strconv.Itoa(n)))
	return sum[:]
}

// SignEpoch proves an epoch: only a holder of the CA key can make one.
func (ca *CA) SignEpoch(n int) (string, error) {
	sig, err := ecdsa.SignASN1(rand.Reader, ca.Key, epochDigest(n))
	if err != nil {
		return "", err
	}
	return strconv.Itoa(n) + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// VerifyEpoch returns the epoch of a token signed by the CA, 0 for anything else.
func VerifyEpoch(ca *x509.Certificate, token string) int {
	num, sig, _ := strings.Cut(strings.TrimSpace(token), ".")
	n, err := strconv.Atoi(num)
	raw, derr := base64.RawURLEncoding.DecodeString(sig)
	pub, ok := ca.PublicKey.(*ecdsa.PublicKey)
	if err != nil || derr != nil || !ok || n <= 0 || !ecdsa.VerifyASN1(pub, epochDigest(n), raw) {
		return 0
	}
	return n
}

// NewStandbyCode creates the one-time pairing code, replacing an older one.
func (h *Hub) NewStandbyCode(ctx context.Context) (string, time.Time, error) {
	tok, hash, err := NewJoinToken(h.CA)
	if err != nil {
		return "", time.Time{}, err
	}
	exp := time.Now().Add(time.Hour)
	return tok, exp, h.St.SetSetting(ctx, settingCode, hash+" "+strconv.FormatInt(exp.Unix(), 10))
}

// StandbyPeer returns the paired standby, if any.
func ReadStandbyPeer(ctx context.Context, st *store.Store) (StandbyPeer, bool) {
	var p StandbyPeer
	v, err := st.GetSetting(ctx, SettingStandby)
	return p, err == nil && v != "" && json.Unmarshal([]byte(v), &p) == nil && p.ID != ""
}

type standbyEnrollResp struct {
	ID       string `json:"id"`
	Cert     []byte `json:"cert"`
	CA       []byte `json:"ca"`
	Password string `json:"password"`
}

func (h *Hub) standbyEnroll(w http.ResponseWriter, r *http.Request) {
	var req enrollReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	h.standbyMu.Lock()
	defer h.standbyMu.Unlock()
	v, _ := h.St.GetSetting(ctx, settingCode)
	hash, exp, _ := strings.Cut(v, " ")
	until, _ := strconv.ParseInt(exp, 10, 64)
	if hash == "" || time.Now().Unix() > until || subtle.ConstantTimeCompare([]byte(hash), []byte(HashSecret(req.Secret))) != 1 {
		h.Log.Warn("standby pairing refused", "remote", r.RemoteAddr)
		http.Error(w, "the standby code is unknown, used or expired; create a new one on the hub", http.StatusForbidden)
		return
	}
	b := make([]byte, 24)
	rand.Read(b) //nolint:errcheck // never fails
	peer := StandbyPeer{ID: "standby-" + newAgentID(), Name: cleanHostname(req.Hostname), Password: base64.RawURLEncoding.EncodeToString(b), PairedAt: time.Now()}
	der, err := h.CA.SignAgent(req.CSR, peer.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	rec, _ := json.Marshal(peer)
	err = h.St.SetSetting(ctx, SettingStandby, string(rec))
	if err == nil {
		err = errors.Join(h.St.SetSetting(ctx, settingCode, ""), h.St.SetSetting(ctx, SettingStandbyJob, ""))
	}
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h.St.Audit(ctx, store.AuditEntry{Actor: store.AuditActorSystem, Action: "standby.paired", Target: peer.Name}) //nolint:errcheck
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(standbyEnrollResp{ID: peer.ID, Cert: der, CA: h.CA.Cert.Raw, Password: peer.Password}) //nolint:errcheck
}

func (h *Hub) standbyCopy(w http.ResponseWriter, r *http.Request) {
	peer, ok := ReadStandbyPeer(r.Context(), h.St)
	if !ok || r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || r.TLS.VerifiedChains[0][0].Subject.CommonName != peer.ID {
		http.Error(w, "this standby isn't paired with the hub", http.StatusForbidden)
		return
	}
	if h.Snapshot == nil {
		http.Error(w, "the hub can't make copies", http.StatusServiceUnavailable)
		return
	}
	solo := []string{}
	agents, _ := h.St.Agents(r.Context())
	for _, a := range agents {
		// an agent that never said it knows two addresses counts: old agents say nothing
		if v, _ := h.St.GetSetting(r.Context(), SettingOneAddress+a.ID); v != "no" {
			solo = append(solo, a.Name)
		}
	}
	b, _ := json.Marshal(solo)
	w.Header().Set(HeaderSolo, base64.StdEncoding.EncodeToString(b))
	w.Header().Set(HeaderSchema, strconv.Itoa(store.SchemaVersion()))
	w.Header().Set(HeaderVer, h.Version)
	if err := h.Snapshot(r.Context(), w, peer.Password); err != nil {
		h.Log.Warn("standby copy failed", "err", err)
		panic(http.ErrAbortHandler) // cut the stream: the standby must not keep half a copy
	}
	rec, _ := json.Marshal(StandbyCopy{At: time.Now(), Version: r.Header.Get(HeaderVer)})
	h.St.SetSetting(r.Context(), SettingStandbyJob, string(rec)) //nolint:errcheck
}

// fence: a promoted standby tells the hub it came from to stop. The signature is the proof.
func (h *Hub) fence(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
	n := VerifyEpoch(h.CA.Cert, string(b))
	if n <= h.Epoch {
		http.Error(w, "not a newer hub", http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
	h.fenced(n)
}

func (h *Hub) fenced(epoch int) {
	h.fenceOnce.Do(func() {
		h.Log.Error("a newer hub took over, this one stops acting", "epoch", epoch, "mine", h.Epoch)
		if h.OnFenced != nil {
			go h.OnFenced(epoch)
		}
	})
}

// ---- standby side ------------------------------------------------------------------------

// Standby is the client of a passive hub. Dir keeps its key, certificates and password.
type Standby struct {
	Primary string // host:port of the hub's agent port
	Dir     string
}

func (s *Standby) path(name string) string { return filepath.Join(s.Dir, name) }

// Paired reports whether pairing already happened.
func (s *Standby) Paired() bool {
	_, err := os.Stat(s.path("password"))
	return err == nil
}

// Password decrypts the copies.
func (s *Standby) Password() (string, error) {
	b, err := os.ReadFile(s.path("password"))
	return string(b), err
}

// Pair redeems the one-time code.
func (s *Standby) Pair(ctx context.Context, code string) error {
	secret, fp, err := ParseJoinToken(code)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	hostname, _ := os.Hostname()
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: hostname}}, key)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: pinnedTLS(fp)}}
	body, _ := json.Marshal(enrollReq{Secret: secret, CSR: csr, Hostname: hostname})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+s.Primary+"/standby/enroll", bytes.NewReader(body))
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("the hub answered %d: %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	var er standbyEnrollResp
	if err := json.NewDecoder(res.Body).Decode(&er); err != nil {
		return err
	}
	if fingerprint(er.CA) != fp {
		return errors.New("the hub sent a different CA than the code names")
	}
	if err := writeKey(s.path("standby.key"), key); err != nil {
		return err
	}
	if err := writePEM(s.path("ca.crt"), "CERTIFICATE", er.CA, 0o644); err != nil {
		return err
	}
	if err := writePEM(s.path("standby.crt"), "CERTIFICATE", er.Cert, 0o644); err != nil {
		return err
	}
	return os.WriteFile(s.path("password"), []byte(er.Password), 0o600) // last: marks the pairing complete
}

// Fetch asks the hub for a copy. The caller closes the body.
func (s *Standby) Fetch(ctx context.Context, version string) (*http.Response, error) {
	cfg, err := clientTLS(s.path("standby.crt"), s.path("standby.key"), s.path("ca.crt"))
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+s.Primary+"/standby/copy", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set(HeaderVer, version)
	res, err := (&http.Client{Transport: &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true}}).Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		res.Body.Close()
		return nil, fmt.Errorf("the hub answered %d: %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	return res, nil
}

// SendFence tells the hub at addr that a newer one acts now.
func SendFence(ctx context.Context, ca *CA, addr string, epoch int) error {
	token, err := ca.SignEpoch(epoch)
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, ServerName: HubServerName}}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+addr+"/standby/fence", strings.NewReader(token))
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return fmt.Errorf("the old hub answered %d", res.StatusCode)
	}
	return nil
}
