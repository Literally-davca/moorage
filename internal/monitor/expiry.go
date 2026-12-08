package monitor

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"moorage/internal/certcheck"
	"moorage/internal/netguard"
	"moorage/internal/notify"
	"moorage/internal/rdap"
	"moorage/internal/store"
)

const (
	// KindTLS watches the certificate of any TLS port (HTTPS, MQTT-TLS, IMAPS, LDAPS…).
	KindTLS = "tls"
	// KindDomain watches a domain registration through RDAP.
	KindDomain = "domain"
)

// Default milestones, in days before the end.
var (
	CertWarnDays   = []int{14, 7, 3, 1}
	DomainWarnDays = []int{30, 14, 7, 1}
)

// Expiry is when something a check looks at stops being valid.
type Expiry struct {
	At     time.Time `json:"at"`
	Issuer string    `json:"issuer,omitempty"` // certificate issuer or domain registrar
	What   string    `json:"what"`
}

// warnDays are the check's milestones, with the defaults of its kind.
func warnDays(c store.Check) []int {
	if d := ParseSettings(c.Settings).WarnDays; len(d) > 0 {
		return d
	}
	switch c.Kind {
	case KindTLS:
		return CertWarnDays
	case KindDomain:
		return DomainWarnDays
	}
	return nil
}

// milestone is the closest passed milestone (0 = none).
func milestone(days []int, left time.Duration) int {
	best := 0
	for _, d := range days {
		if left <= time.Duration(d)*24*time.Hour && (best == 0 || d < best) {
			best = d
		}
	}
	return best
}

func daysLeft(at, now time.Time) int { return int(at.Sub(now).Hours() / 24) }

// warning is the one line the UI shows next to an up check.
func (o Outcome) warning(c store.Check, now time.Time) string {
	if o.Warn != "" {
		return o.Warn
	}
	if o.Expiry != nil && o.OK && milestone(warnDays(c), o.Expiry.At.Sub(now)) > 0 {
		return fmt.Sprintf("%s expires in %d days.", o.Expiry.What, daysLeft(o.Expiry.At, now))
	}
	return ""
}

// expiryNotice sends one warning per milestone and expiry date. It never opens an incident,
// so a certificate that is merely close to its end leaves status pages green.
func (m *Monitor) expiryNotice(c store.Check, out Outcome, now time.Time) {
	if out.Expiry == nil && out.Warn == "" && c.Kind != KindHTTP && c.Kind != KindTLS && c.Kind != KindDomain {
		return // nothing to warn about or to clear
	}
	var key, title, text string
	if out.Expiry != nil {
		if ms := milestone(warnDays(c), out.Expiry.At.Sub(now)); ms > 0 {
			key = fmt.Sprintf("%d:%d", out.Expiry.At.Unix(), ms)
			title = fmt.Sprintf("%s expires in %d days: %s", strings.SplitN(out.Expiry.What, " of ", 2)[0], daysLeft(out.Expiry.At, now), c.Name)
			text = fmt.Sprintf("%s ends on %s.", out.Expiry.What, out.Expiry.At.Local().Format("2006-01-02 15:04"))
			if out.Expiry.Issuer != "" {
				text += " Issued by " + out.Expiry.Issuer + "."
			}
		}
	}
	if key == "" && out.Warn != "" {
		key, title, text = "warn:"+out.Warn, "Warning: "+c.Name, out.Warn
	}
	ctx := context.Background()
	prev, err := m.st.ExpiryWarned(ctx, c.ID)
	if err != nil || c.ID == 0 {
		return
	}
	if key == "" {
		if prev != "" && (out.Expiry != nil || out.Warn == "") {
			m.log.Info("check warning cleared", "check", c.Name)
			m.st.SetExpiryWarned(ctx, c.ID, "") //nolint:errcheck // renewed: warn again next time
		}
		return
	}
	if key == prev || m.quiet(c, now) {
		return // quiet: not recorded, so it is sent once the window ends
	}
	if err := m.st.SetExpiryWarned(ctx, c.ID, key); err != nil {
		m.log.Error("store expiry warning", "check", c.ID, "err", err)
		return
	}
	m.log.Warn("check warning", "check", c.Name, "warning", text)
	msg := notify.Message{Status: "warn", Title: title, Text: text, URL: m.getPublicURL(),
		Data: []map[string]any{{"checkId": c.ID, "check": c.Name, "kind": c.Kind, "target": c.Target, "status": "warn", "cause": text, "at": now.UTC().Format(time.RFC3339)}}}
	go m.sendWarning(c, msg)
}

func (m *Monitor) sendWarning(c store.Check, msg notify.Message) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if m.Push != nil {
		m.Push(ctx, notify.EventChecks, msg)
	}
	channels, err := m.st.Channels(ctx)
	if err != nil {
		m.log.Error("load channels", "err", err)
		return
	}
	for _, ch := range channels {
		var cfg notify.Config
		if !ch.Enabled || !slices.Contains(c.Channels, ch.ID) || (json.Unmarshal([]byte(ch.Config), &cfg) == nil && !cfg.WantsEvent(notify.EventChecks)) {
			continue
		}
		if err := m.Deliver(ctx, ch, msg, ParseSettings(c.Settings).Critical); err != nil {
			m.log.Warn("notification failed", "channel", ch.Name, "kind", ch.Kind, "err", redact(ch, err))
		}
	}
}

// TLSAddr turns a target (host or host:port) into a dial address and the name to verify.
func TLSAddr(target, serverName string) (addr, name string, err error) {
	host, port, splitErr := net.SplitHostPort(target)
	if splitErr != nil {
		host, port = strings.Trim(target, "[]"), "443"
	}
	n, perr := strconv.Atoi(port)
	if host == "" || perr != nil || n < 1 || n > 65535 || strings.ContainsAny(host, "/ ") {
		return "", "", errors.New("Use a host name, or host:port, for example mail.example.com:993.")
	}
	if serverName == "" {
		serverName = host
	}
	return net.JoinHostPort(host, port), serverName, nil
}

func probeTLS(ctx context.Context, target string, st Settings, timeout time.Duration) Outcome {
	addr, name, err := TLSAddr(target, st.ServerName)
	if err != nil {
		return fail("%v", err)
	}
	d := tls.Dialer{NetDialer: netguard.Dialer(timeout, st.AllowLinkLocal),
		Config: &tls.Config{ServerName: name, InsecureSkipVerify: true}} //nolint:gosec // judged below, to say what is wrong
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fail("%s", cleanErr(err))
	}
	defer conn.Close()
	certs := conn.(*tls.Conn).ConnectionState().PeerCertificates
	now := time.Now()
	v := certcheck.Judge(certs, name, certcheck.Trust{CAPEM: st.CAPEM, Pin: st.CertPin}, now)
	if v.Err != "" {
		return Outcome{Msg: v.Err}
	}
	leaf := certs[0]
	out := Outcome{OK: true,
		Msg:    fmt.Sprintf("Certificate valid, expires in %d days.", daysLeft(leaf.NotAfter, now)),
		Expiry: &Expiry{At: leaf.NotAfter, Issuer: certcheck.IssuerName(leaf), What: "Certificate of " + name}}
	if !st.IgnoreTLS {
		out.Warn = v.Untrusted
	}
	return out
}

// probeDomain runs on the hub only: the registry answer is cached for a day.
func (m *Monitor) probeDomain(ctx context.Context, c store.Check, now time.Time) Outcome {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	info, err := m.rdap.Lookup(ctx, c.Target, now)
	if err != nil {
		msg := err.Error()
		if !errors.Is(err, rdap.ErrNoServer) && !errors.Is(err, rdap.ErrRateLimited) {
			msg = "The registry can't be asked right now: " + cleanErr(err)
		}
		return Outcome{Unknown: true, Msg: msg}
	}
	exp := &Expiry{At: info.Expires, Issuer: info.Registrar, What: "Domain registration of " + info.Domain}
	if !info.Expires.After(now) {
		return Outcome{Msg: "The domain registration expired on " + info.Expires.Format("2006-01-02") + ".", Expiry: exp}
	}
	return Outcome{OK: true, Expiry: exp, Msg: fmt.Sprintf("Registered until %s (%d days).", info.Expires.Format("2006-01-02"), daysLeft(info.Expires, now))}
}

// ---- private CAs -----------------------------------------------------------

// CA is a private certificate authority an admin added in Settings.
type CA struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	PEM  string `json:"pem"`
}

const caSetting = "tls_cas"

// CAs returns the stored authorities.
func CAs(ctx context.Context, st *store.Store) ([]CA, error) {
	raw, err := st.GetSetting(ctx, caSetting)
	if err != nil || raw == "" {
		return nil, err
	}
	var out []CA
	return out, json.Unmarshal([]byte(raw), &out)
}

// SaveCAs replaces the stored authorities.
func SaveCAs(ctx context.Context, st *store.Store, cas []CA) error {
	if len(cas) == 0 {
		return st.SetSetting(ctx, caSetting, "")
	}
	b, err := json.Marshal(cas)
	if err != nil {
		return err
	}
	return st.SetSetting(ctx, caSetting, string(b))
}

// withTrust puts the chosen CA into the settings of this run, so agents get it too.
func (m *Monitor) withTrust(ctx context.Context, c store.Check) store.Check {
	st := ParseSettings(c.Settings)
	st.CAPEM = ""
	if st.CAID == "" {
		return c
	}
	cas, err := CAs(ctx, m.st)
	if err != nil {
		return c
	}
	for _, ca := range cas {
		if ca.ID == st.CAID {
			st.CAPEM = ca.PEM
			b, _ := json.Marshal(st)
			c.Settings = string(b)
		}
	}
	return c
}
