// Package certcheck judges the TLS certificate a domain serves (proxy domain card, M24).
// It dials through netguard and verifies the chain itself, so a bad certificate can be
// described instead of only failing the handshake.
package certcheck

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"

	"moorage/internal/netguard"
)

// WarnDays: a certificate closer to expiry than this is a warning.
const WarnDays = 14

// Result of one check.
type Result struct {
	State    string // ok | warn | error | unknown
	Issuer   string
	NotAfter *time.Time
	Message  string
}

// Check handshakes with addr (SNI = domain) and judges the certificate it gets.
func Check(ctx context.Context, domain, addr string) Result {
	c := Result{State: "unknown"}
	d := tls.Dialer{NetDialer: netguard.Dialer(5*time.Second, true), Config: &tls.Config{ServerName: domain, InsecureSkipVerify: true}} // verified below, so a bad cert can be described
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		c.Message = "Not reachable from the hub: " + shortErr(err)
		return c
	}
	defer conn.Close()
	certs := conn.(*tls.Conn).ConnectionState().PeerCertificates
	if len(certs) == 0 {
		c.State, c.Message = "error", "The proxy sent no certificate."
		return c
	}
	leaf := certs[0]
	na := leaf.NotAfter
	c.NotAfter, c.Issuer = &na, issuerName(leaf)
	inter := x509.NewCertPool()
	for _, ic := range certs[1:] {
		inter.AddCert(ic)
	}
	_, verr := leaf.Verify(x509.VerifyOptions{Intermediates: inter})
	var invalid x509.CertificateInvalidError
	var unknown x509.UnknownAuthorityError
	days := int(time.Until(na).Hours() / 24)
	switch {
	case leaf.VerifyHostname(domain) != nil: // checked first: a wrong name means issuing failed
		c.State, c.Message = "error", "The certificate is for "+strings.Join(leaf.DNSNames, ", ")+", not "+domain+" (often the proxy's fallback certificate: issuing failed)."
	case errors.As(verr, &invalid) && invalid.Reason == x509.Expired:
		c.State, c.Message = "error", "The certificate expired on "+na.Format("2006-01-02")+"."
	case errors.As(verr, &unknown):
		c.State, c.Message = "warn", "Not trusted by browsers (staging, self-signed or the proxy's own CA)."
	case verr != nil:
		c.State, c.Message = "error", shortErr(verr)
	case days < WarnDays:
		c.State, c.Message = "warn", fmt.Sprintf("Expires in %d days; renewal should have started.", days)
	default:
		c.State, c.Message = "ok", fmt.Sprintf("Valid, expires in %d days.", days)
	}
	return c
}

// Trust replaces the system roots for a service with a private CA, or pins one certificate.
type Trust struct {
	CAPEM string // PEM certificates
	Pin   string // SHA-256 of the leaf certificate, hex
}

// NormalizePin accepts the usual spellings (colons, spaces, upper case).
func NormalizePin(s string) (string, error) {
	s = strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(strings.TrimPrefix(strings.TrimSpace(s), "SHA256:")))
	if b, err := hex.DecodeString(s); s != "" && (err != nil || len(b) != sha256.Size) {
		return "", errors.New("A certificate fingerprint is 64 hex characters (SHA-256).")
	}
	return s, nil
}

// ParseCAs reads PEM certificates and refuses anything else, private keys above all.
func ParseCAs(text string) ([]*x509.Certificate, error) {
	var out []*x509.Certificate
	rest := []byte(strings.TrimSpace(text))
	for len(rest) > 0 {
		var b *pem.Block
		if b, rest = pem.Decode(rest); b == nil {
			return nil, errors.New("Paste PEM certificates (-----BEGIN CERTIFICATE-----).")
		}
		if b.Type != "CERTIFICATE" {
			return nil, errors.New("Only certificates belong here. Never paste a private key.")
		}
		cert, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			return nil, errors.New("A certificate can't be read: " + shortErr(err))
		}
		out = append(out, cert)
		rest = []byte(strings.TrimSpace(string(rest)))
	}
	if len(out) == 0 {
		return nil, errors.New("Paste at least one certificate.")
	}
	return out, nil
}

// Verdict is what a served chain is worth. Untrusted means only the issuer is unknown.
type Verdict struct {
	Err       string // the connection must be refused
	Untrusted string // works, but browsers would complain
}

// Judge verifies a served chain for name (empty skips the name check, for pins).
func Judge(certs []*x509.Certificate, name string, trust Trust, now time.Time) Verdict {
	if len(certs) == 0 {
		return Verdict{Err: "The server sent no certificate."}
	}
	leaf := certs[0]
	expired := func() Verdict {
		return Verdict{Err: "The certificate expired on " + leaf.NotAfter.Format("2006-01-02") + "."}
	}
	if trust.Pin != "" {
		sum := sha256.Sum256(leaf.Raw)
		if hex.EncodeToString(sum[:]) != trust.Pin {
			return Verdict{Err: "The certificate does not match the pinned fingerprint."}
		}
		if now.After(leaf.NotAfter) {
			return expired()
		}
		return Verdict{}
	}
	if name != "" && leaf.VerifyHostname(name) != nil {
		return Verdict{Err: "The certificate is for " + strings.Join(leaf.DNSNames, ", ") + ", not " + name + "."}
	}
	opts := x509.VerifyOptions{Intermediates: x509.NewCertPool(), CurrentTime: now}
	for _, ic := range certs[1:] {
		opts.Intermediates.AddCert(ic)
	}
	if trust.CAPEM != "" {
		cas, err := ParseCAs(trust.CAPEM)
		if err != nil {
			return Verdict{Err: err.Error()}
		}
		opts.Roots = x509.NewCertPool()
		for _, ca := range cas {
			opts.Roots.AddCert(ca)
		}
	}
	_, err := leaf.Verify(opts)
	var invalid x509.CertificateInvalidError
	var unknown x509.UnknownAuthorityError
	switch {
	case err == nil:
		return Verdict{}
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		if now.After(leaf.NotAfter) {
			return expired()
		}
		if trust.CAPEM != "" {
			cas, _ := ParseCAs(trust.CAPEM)
			for _, ca := range cas {
				if now.After(ca.NotAfter) {
					return Verdict{Untrusted: "Your CA certificate expired on " + ca.NotAfter.Format("2006-01-02") + "."}
				}
			}
		}
		return Verdict{Err: "A certificate in the chain is expired or not valid yet."}
	case errors.As(err, &unknown) && trust.CAPEM == "":
		return Verdict{Untrusted: "Not issued by a trusted authority (add your CA or pin the certificate)."}
	default:
		return Verdict{Err: shortErr(err)}
	}
}

// IssuerName is the readable issuer of a certificate.
func IssuerName(c *x509.Certificate) string { return issuerName(c) }

// ClientConfig makes a TLS client config that applies trust through Judge.
func ClientConfig(serverName string, trust Trust) *tls.Config {
	cfg := &tls.Config{ServerName: serverName, InsecureSkipVerify: true} //nolint:gosec // verified in VerifyConnection
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		v := Judge(cs.PeerCertificates, cs.ServerName, trust, time.Now())
		if msg := v.Err + v.Untrusted; msg != "" {
			return errors.New(msg)
		}
		return nil
	}
	return cfg
}

func issuerName(c *x509.Certificate) string {
	if c.Issuer.CommonName != "" {
		if len(c.Issuer.Organization) > 0 {
			return c.Issuer.Organization[0] + " (" + c.Issuer.CommonName + ")"
		}
		return c.Issuer.CommonName
	}
	return strings.Join(c.Issuer.Organization, ", ")
}

func shortErr(err error) string {
	m := err.Error()
	if len(m) > 200 {
		m = m[:200] + "…"
	}
	return m
}
