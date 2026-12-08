package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckReach(t *testing.T) {
	code := http.StatusUnauthorized
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
	defer srv.Close()
	gone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer gone.Close()

	s := &Server{}
	links := []serviceLink{{URL: srv.URL}, {URL: gone.URL}, {URL: "http://169.254.169.254/"}, {}}
	s.checkReach(context.Background(), links)
	for i, want := range []string{reachOK, reachDown, reachDown, ""} {
		if links[i].Reach != want {
			t.Errorf("link %d: %q, want %q", i, links[i].Reach, want)
		}
	}
	code = http.StatusBadGateway
	s.checkReach(context.Background(), links)
	if links[0].Reach != reachOK {
		t.Errorf("result not cached: %q", links[0].Reach)
	}
}
