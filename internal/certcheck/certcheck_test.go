package certcheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "https://")

	// httptest's certificate names example.com but no browser trusts its CA.
	if c := Check(context.Background(), "example.com", addr); c.State != "warn" || c.NotAfter == nil {
		t.Fatalf("untrusted CA: %+v", c)
	}
	if c := Check(context.Background(), "app.example.org", addr); c.State != "error" || !strings.Contains(c.Message, "not app.example.org") {
		t.Fatalf("name mismatch: %+v", c)
	}
	srv.Close()
	if c := Check(context.Background(), "example.com", addr); c.State != "unknown" {
		t.Fatalf("unreachable: %+v", c)
	}
}
