// Package rdap asks domain registries when a registration ends (no port-43 WHOIS). Only the
// expiry date, the registrar and the status codes are kept: never registrant contacts.
package rdap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"

	"moorage/internal/netguard"
)

const (
	bootstrapURL = "https://data.iana.org/rdap/dns.json"
	bootstrapTTL = 7 * 24 * time.Hour
	answerTTL    = 24 * time.Hour
	retryAfter   = 6 * time.Hour
	maxBody      = 1 << 20
)

var (
	ErrNoServer    = errors.New("This top-level domain does not publish an RDAP server.")
	ErrRateLimited = errors.New("RDAP rate limit reached; trying again later.")
)

// Store keeps the cache across restarts (the hub's settings table).
type Store interface {
	GetSetting(ctx context.Context, key string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Info is what Moorage keeps about a registration.
type Info struct {
	Domain    string    `json:"domain"`
	Expires   time.Time `json:"expires"`
	Registrar string    `json:"registrar,omitempty"`
	Status    []string  `json:"status,omitempty"`
	Fetched   time.Time `json:"fetched"`
}

// Client looks domains up with a cache in front.
type Client struct {
	st Store
	mu sync.Mutex // one lookup at a time: registries rate-limit

	// overridable in tests
	bootstrap string
	http      *http.Client
}

// New returns a client that caches in st.
func New(st Store) *Client {
	tr := &http.Transport{DialContext: netguard.DialContext(10*time.Second, false), TLSHandshakeTimeout: 10 * time.Second}
	return &Client{st: st, bootstrap: bootstrapURL, http: &http.Client{Transport: tr, Timeout: 15 * time.Second}}
}

// Apex is the registrable domain of a name: app.example.co.uk → example.co.uk.
func Apex(name string) (string, error) {
	name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	bad := errors.New("Enter a public domain such as example.com.")
	if name == "" || net.ParseIP(name) != nil || strings.ContainsAny(name, "/:@ ") || !strings.Contains(name, ".") {
		return "", bad
	}
	for _, local := range []string{".lan", ".local", ".home", ".internal", ".localhost", ".test", ".home.arpa", ".ts.net"} {
		if strings.HasSuffix(name, local) {
			return "", errors.New("That is a private name: no registry knows it.")
		}
	}
	apex, err := publicsuffix.EffectiveTLDPlusOne(name)
	if err != nil {
		return "", bad
	}
	return apex, nil
}

// Lookup returns the registration of name's registrable domain, at most once a day per
// domain. When the registry can't answer, a cached expiry is used instead.
func (c *Client) Lookup(ctx context.Context, name string, now time.Time) (Info, error) {
	apex, err := Apex(name)
	if err != nil {
		return Info{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var cached Info
	c.load(ctx, "rdap:"+apex, &cached)
	if !cached.Expires.IsZero() && now.Sub(cached.Fetched) < answerTTL {
		return cached, nil
	}
	var failedAt time.Time
	c.load(ctx, "rdap_fail:"+apex, &failedAt)
	info, err := Info{}, ErrRateLimited
	if now.Sub(failedAt) >= retryAfter {
		if info, err = c.fetch(ctx, apex, now); err != nil {
			c.save(ctx, "rdap_fail:"+apex, now)
		}
	}
	if err != nil {
		if !cached.Expires.IsZero() {
			return cached, nil // an old date is better than an alarm about the registry
		}
		return Info{}, err
	}
	c.save(ctx, "rdap:"+apex, info)
	return info, nil
}

func (c *Client) load(ctx context.Context, key string, v any) {
	if raw, err := c.st.GetSetting(ctx, key); err == nil && raw != "" {
		json.Unmarshal([]byte(raw), v) //nolint:errcheck // a broken cache is refetched
	}
}

func (c *Client) save(ctx context.Context, key string, v any) {
	if b, err := json.Marshal(v); err == nil {
		c.st.SetSetting(ctx, key, string(b)) //nolint:errcheck // cache only
	}
}

func (c *Client) get(ctx context.Context, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Moorage/rdap")
	req.Header.Set("Accept", "application/rdap+json, application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return ErrRateLimited
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(v)
}

type bootstrapFile struct {
	Services [][][]string `json:"services"`
	Fetched  time.Time    `json:"fetched"`
}

// server finds the registry's RDAP base URL in IANA's list.
func (c *Client) server(ctx context.Context, apex string, now time.Time) (string, error) {
	var b bootstrapFile
	c.load(ctx, "rdap_bootstrap", &b)
	if len(b.Services) == 0 || now.Sub(b.Fetched) >= bootstrapTTL {
		var fresh bootstrapFile
		if err := c.get(ctx, c.bootstrap, &fresh); err != nil {
			if len(b.Services) == 0 {
				return "", err
			}
		} else {
			fresh.Fetched, b = now, fresh
			b.Fetched = now
			c.save(ctx, "rdap_bootstrap", b)
		}
	}
	tld := apex[strings.LastIndex(apex, ".")+1:]
	for _, s := range b.Services {
		if len(s) != 2 {
			continue
		}
		for _, t := range s[0] {
			if strings.EqualFold(t, tld) {
				for _, u := range s[1] {
					if strings.HasPrefix(u, "https://") || strings.HasPrefix(c.bootstrap, "http://") {
						return strings.TrimRight(u, "/"), nil
					}
				}
			}
		}
	}
	return "", ErrNoServer
}

type entity struct {
	Roles []string `json:"roles"`
	VCard []any    `json:"vcardArray"`
}

type answer struct {
	Events []struct {
		Action string    `json:"eventAction"`
		Date   time.Time `json:"eventDate"`
	} `json:"events"`
	Status   []string `json:"status"`
	Entities []entity `json:"entities"`
}

func (c *Client) fetch(ctx context.Context, apex string, now time.Time) (Info, error) {
	base, err := c.server(ctx, apex, now)
	if err != nil {
		return Info{}, err
	}
	var a answer
	if err := c.get(ctx, base+"/domain/"+apex, &a); err != nil {
		return Info{}, err
	}
	info := Info{Domain: apex, Status: a.Status, Fetched: now}
	for _, e := range a.Events {
		if e.Action == "expiration" {
			info.Expires = e.Date
		}
	}
	if info.Expires.IsZero() {
		return Info{}, errors.New("The registry does not publish an expiry date for this domain.")
	}
	for _, e := range a.Entities {
		for _, r := range e.Roles {
			if r == "registrar" {
				info.Registrar = vcardName(e.VCard)
			}
		}
	}
	return info, nil
}

// vcardName reads the "fn" property of a jCard: ["vcard", [["fn", {}, "text", "Name"], …]].
func vcardName(v []any) string {
	if len(v) != 2 {
		return ""
	}
	props, _ := v[1].([]any)
	for _, p := range props {
		f, _ := p.([]any)
		if len(f) == 4 && f[0] == "fn" {
			name, _ := f[3].(string)
			return name
		}
	}
	return ""
}
