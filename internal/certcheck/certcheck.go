// Package certcheck judges the TLS certificate a domain serves (proxy domain card, M24).
// It dials through netguard and verifies the chain itself, so a bad certificate can be
// described instead of only failing the handshake.
package certcheck

import (
	"context"
	"crypto/tls"
	"crypto/x509"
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
