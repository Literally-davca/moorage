package api

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"sync"
	"time"

	"moorage/internal/netguard"
)

// Values of serviceLink.Reach.
const (
	reachOK   = "reachable"
	reachDown = "not responding from the hub"
)

const reachTTL = 5 * time.Minute

type reachEntry struct {
	state string
	at    time.Time
}

var reachClient = &http.Client{
	Timeout:       3 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport: &http.Transport{
		DialContext:       netguard.Dialer(3*time.Second, false).DialContext,
		DisableKeepAlives: true,
	},
}

// checkReach marks the links built by decorateStackLinks. It never takes an
// address from the client and never hides a link: it may work from elsewhere.
func (s *Server) checkReach(ctx context.Context, lists ...[]serviceLink) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, 16)
	for _, links := range lists {
		for i := range links {
			l := &links[i]
			if l.URL == "" || !safeLink(l.URL) {
				continue
			}
			if v, ok := s.reach.Load(l.URL); ok && time.Since(v.(reachEntry).at) < reachTTL {
				l.Reach = v.(reachEntry).state
				continue
			}
			wg.Add(1)
			slots <- struct{}{}
			go func() {
				defer func() { <-slots; wg.Done() }()
				l.Reach = probeLink(ctx, l.URL)
				if ctx.Err() == nil {
					s.reach.Store(l.URL, reachEntry{l.Reach, time.Now()})
				}
			}()
		}
	}
	wg.Wait()
}

// probeLink: any answer counts (401 and 403 too), except a proxy saying that
// the service behind it is gone.
func probeLink(ctx context.Context, url string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return reachDown
	}
	res, err := reachClient.Do(req)
	if err != nil {
		// a self-signed certificate is still an answer
		var cert *tls.CertificateVerificationError
		if errors.As(err, &cert) {
			return reachOK
		}
		return reachDown
	}
	res.Body.Close()
	switch res.StatusCode {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return reachDown
	}
	return reachOK
}
