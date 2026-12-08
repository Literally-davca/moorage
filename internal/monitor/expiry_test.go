package monitor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"moorage/internal/store"
)

func TestMilestone(t *testing.T) {
	day := 24 * time.Hour
	for _, c := range []struct {
		left time.Duration
		want int
	}{{20 * day, 0}, {14 * day, 14}, {8 * day, 14}, {5 * day, 7}, {12 * time.Hour, 1}, {-time.Hour, 1}} {
		if got := milestone(CertWarnDays, c.left); got != c.want {
			t.Errorf("%s left: %d, want %d", c.left, got, c.want)
		}
	}
}

func TestTLSProbeTrustAndWarnings(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	leaf := srv.Certificate()
	addr := strings.TrimPrefix(srv.URL, "https://")
	ctx := context.Background()
	run := func(st Settings) Outcome { return probeTLS(ctx, addr, st, 5*time.Second) }

	if o := run(Settings{}); !o.OK || o.Warn == "" || o.Expiry == nil {
		t.Fatalf("self-signed: %+v", o)
	}
	if o := run(Settings{IgnoreTLS: true}); o.Warn != "" {
		t.Fatalf("ignored trust still warns: %q", o.Warn)
	}
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw}))
	if o := run(Settings{CAPEM: ca}); !o.OK || o.Warn != "" {
		t.Fatalf("own CA: %+v", o)
	}
	sum := sha256.Sum256(leaf.Raw)
	if o := run(Settings{CertPin: hex.EncodeToString(sum[:])}); !o.OK || o.Warn != "" {
		t.Fatalf("right pin: %+v", o)
	}
	if o := run(Settings{CertPin: strings.Repeat("0", 64)}); o.OK {
		t.Fatalf("wrong pin passed: %+v", o)
	}
	if o := run(Settings{ServerName: "other.example"}); o.OK {
		t.Fatalf("wrong name passed: %+v", o)
	}
	// the same trust applies to HTTPS checks, and the expiry comes with the answer
	o := probeHTTP(ctx, srv.URL, Settings{CAPEM: ca, WarnDays: CertWarnDays}, 5*time.Second)
	if !o.OK || o.Expiry == nil || !o.Expiry.At.Equal(leaf.NotAfter) {
		t.Fatalf("https: %+v", o)
	}
	if o := probeHTTP(ctx, srv.URL, Settings{CertPin: strings.Repeat("0", 64)}, 5*time.Second); o.OK {
		t.Fatalf("https wrong pin passed: %+v", o)
	}
}

func TestExpiryNoticeOncePerMilestone(t *testing.T) {
	m, st, _ := newTestMonitor(t)
	ctx := context.Background()
	id, err := st.SaveCheck(ctx, store.Check{Name: "mail", Kind: KindTLS, Target: "mail.example:993", Interval: 3600, Timeout: 10, Retries: 1, Settings: "{}", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := st.CheckByID(ctx, id)
	now := time.Now()
	end := now.Add(10 * 24 * time.Hour)
	out := func() Outcome {
		return Outcome{OK: true, Expiry: &Expiry{At: end, What: "Certificate of mail.example"}}
	}
	warned := func() string { v, _ := st.ExpiryWarned(ctx, id); return v }

	m.handle(c, out(), now)
	first := warned()
	if !strings.HasSuffix(first, ":14") {
		t.Fatalf("first warning: %q", first)
	}
	if s := m.State(id); s.Status != StatusUp || s.Last.Warn == "" {
		t.Fatalf("a warning must stay up: %+v", s)
	}
	if open, _ := st.OpenIncidents(ctx); len(open) != 0 {
		t.Fatal("a warning opened an incident")
	}
	m.handle(c, out(), now.Add(6*24*time.Hour))
	if got := warned(); !strings.HasSuffix(got, ":7") {
		t.Fatalf("closer milestone: %q", got)
	}
	end = now.Add(90 * 24 * time.Hour) // renewed
	m.handle(c, out(), now)
	if got := warned(); got != "" {
		t.Fatalf("renewal didn't reset: %q", got)
	}
}
