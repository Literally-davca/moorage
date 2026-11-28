package api

import (
	"strings"
	"testing"
)

func TestProxyFragmentsMerge(t *testing.T) {
	base := "services:\n  restic:\n    image: restic/restic\n"
	for _, c := range []proxyConfig{{Kind: "caddy", Email: "a@b.cz"}, {Kind: "traefik", Challenge: "http"}, {Kind: "traefik", Challenge: "dns"}} {
		merged, err := mergeAddonCompose(base, addonReverseProxy, []byte(proxyFragment(c)))
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		if !strings.Contains(merged, "reverse-proxy:") || !strings.Contains(merged, "name: moorage-proxy") || !strings.Contains(merged, "restic:") {
			t.Fatalf("%+v merged:\n%s", c, merged)
		}
		if c.Challenge == "dns" && (!strings.Contains(merged, "dnschallenge.provider=cloudflare") || strings.Contains(merged, "httpchallenge")) {
			t.Fatalf("dns challenge:\n%s", merged)
		}
		withTunnel, err := mergeAddonCompose(merged, addonTunnel, []byte(tunnelFragment()))
		if err != nil || !strings.Contains(withTunnel, "cloudflared:") || strings.Contains(withTunnel, "eyJ") {
			t.Fatalf("tunnel merge: %v\n%s", err, withTunnel)
		}
	}
}

func TestEnvValues(t *testing.T) {
	env := "A=1\r\nCF_DNS_API_TOKEN=old\r\n"
	got := setEnvValues(env, map[string]string{"CF_DNS_API_TOKEN": "new", "PROXY_ACME_EMAIL": "a@b.cz"})
	if !strings.Contains(got, "CF_DNS_API_TOKEN=new") || strings.Contains(got, "old") || !strings.Contains(got, "A=1") || !strings.Contains(got, "PROXY_ACME_EMAIL=") {
		t.Fatalf("set: %q", got)
	}
	if d := dropEnvKey("A=1\nTUNNEL_TOKEN=x\n", "TUNNEL_TOKEN"); strings.Contains(d, "TUNNEL") || !strings.Contains(d, "A=1") {
		t.Fatalf("drop: %q", d)
	}
}
