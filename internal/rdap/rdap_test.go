package rdap

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type mem map[string]string

func (m mem) GetSetting(_ context.Context, k string) (string, error) { return m[k], nil }
func (m mem) SetSetting(_ context.Context, k, v string) error        { m[k] = v; return nil }

func TestApex(t *testing.T) {
	for in, want := range map[string]string{"app.example.com": "example.com", "a.b.example.co.uk": "example.co.uk", "Example.COM.": "example.com"} {
		if got, err := Apex(in); err != nil || got != want {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "localhost", "nas.lan", "host.tail1.ts.net", "192.168.1.1", "https://example.com", "com"} {
		if got, err := Apex(bad); err == nil {
			t.Errorf("%q accepted as %q", bad, got)
		}
	}
}

func TestLookupCachesAndSurvivesRateLimits(t *testing.T) {
	var hits int
	status := http.StatusOK
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dns.json" {
			fmt.Fprintf(w, `{"services":[[["com"],["%s/rdap/"]]]}`, srv.URL)
			return
		}
		hits++
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		fmt.Fprint(w, `{"events":[{"eventAction":"registration","eventDate":"2020-01-01T00:00:00Z"},{"eventAction":"expiration","eventDate":"2027-03-04T05:06:07Z"}],
			"status":["active"],"entities":[{"roles":["registrant"],"vcardArray":["vcard",[["fn",{},"text","Jane Private"]]]},
			{"roles":["registrar"],"vcardArray":["vcard",[["version",{},"text","4.0"],["fn",{},"text","Example Registrar"]]]}]}`)
	}))
	defer srv.Close()
	store := mem{}
	c := New(store)
	c.bootstrap, c.http = srv.URL+"/dns.json", srv.Client()
	ctx := context.Background()
	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)

	info, err := c.Lookup(ctx, "www.example.com", now)
	if err != nil || info.Domain != "example.com" || info.Registrar != "Example Registrar" || info.Expires.Year() != 2027 {
		t.Fatalf("%+v %v", info, err)
	}
	for k, v := range store {
		if k == "rdap:example.com" && (v == "" || contains(v, "Jane")) {
			t.Fatalf("registrant data was kept: %s", v)
		}
	}
	if _, err := c.Lookup(ctx, "mail.example.com", now.Add(time.Hour)); err != nil || hits != 1 {
		t.Fatalf("not cached: %d hits, %v", hits, err)
	}
	status = http.StatusTooManyRequests
	if info, err = c.Lookup(ctx, "example.com", now.Add(25*time.Hour)); err != nil || info.Expires.Year() != 2027 {
		t.Fatalf("a rate limit lost the cached date: %v", err)
	}
	if _, err := c.Lookup(ctx, "other.com", now); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("rate limit: %v", err)
	}
	before := hits
	if _, err := c.Lookup(ctx, "other.com", now.Add(time.Minute)); !errors.Is(err, ErrRateLimited) || hits != before {
		t.Fatalf("retried at once: %v", err)
	}
	if _, err := c.Lookup(ctx, "example.org", now); !errors.Is(err, ErrNoServer) {
		t.Fatalf("unsupported TLD: %v", err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
