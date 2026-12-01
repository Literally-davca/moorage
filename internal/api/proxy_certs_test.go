package api

import "testing"

func TestIsACMEError(t *testing.T) {
	cases := []struct {
		line string
		want bool
	}{
		{`{"level":"error","logger":"tls.obtain","msg":"could not get certificate from issuer","identifier":"app.example.com","error":"HTTP 400 urn:ietf:params:acme:error:dns"}`, true},
		{`time="2026-12-01T10:00:00Z" level=error msg="Unable to obtain ACME certificate for domains \"app.example.com\""`, true},
		{`level=error msg="Unable to obtain ACME certificate for domains \"*.example.com\""`, true},
		{`{"level":"info","msg":"certificate obtained successfully","identifier":"app.example.com"}`, false},
		{`{"level":"error","msg":"could not get certificate","identifier":"other.example.org"}`, false},
	}
	for _, c := range cases {
		if got := isACMEError(c.line, "app.example.com"); got != c.want {
			t.Errorf("isACMEError(%q) = %v, want %v", c.line, got, c.want)
		}
	}
}

func TestMergeLogError(t *testing.T) {
	if c := mergeLogError(certState{State: "ok"}, "acme error", ""); c.LogError != "" {
		t.Fatalf("a valid certificate must hide an old log error: %+v", c)
	}
	if c := mergeLogError(certState{State: "unknown"}, "acme error", "t"); c.State != "error" || c.LogError == "" {
		t.Fatalf("log error must show when no valid certificate: %+v", c)
	}
}
