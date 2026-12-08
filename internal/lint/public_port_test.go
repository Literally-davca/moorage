package lint

import (
	"context"
	"strings"
	"testing"
)

func TestPublicPortWarning(t *testing.T) {
	compose := "services:\n  web:\n    image: nginx:1.27\n    ports:\n      - \"8080:80\" # ui\n      - \"127.0.0.1:9000:9000\"\n      - \"5353:5353/udp\"\n"
	opts := Options{Name: "t", PublicPorts: &PublicPorts{VPN: "100.64.0.7", Hidden: map[string]bool{"5353/udp": true}}}
	var got []Issue
	for _, is := range Lint(context.Background(), compose, "", opts) {
		if is.Code == "public-port" {
			got = append(got, is)
		}
	}
	if len(got) != 1 || got[0].Fix == nil || got[0].Alt == nil {
		t.Fatalf("issues: %+v", got)
	}
	for _, c := range []struct {
		fix  Fix
		want string
	}{{*got[0].Fix, `"127.0.0.1:8080:80" # ui`}, {*got[0].Alt, `"100.64.0.7:8080:80" # ui`}} {
		r, err := Apply(compose, "", c.fix)
		if err != nil || !strings.Contains(r.Compose, c.want) {
			t.Errorf("%s: %v\n%s", c.fix.Label, err, r.Compose)
		}
	}
	for _, is := range Lint(context.Background(), compose, "", Options{Name: "t"}) {
		if is.Code == "public-port" {
			t.Error("the rule must be off without PublicPorts")
		}
	}
}
