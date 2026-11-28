package api

import (
	"errors"
	"strings"
	"testing"
)

const jellyfinCompose = `services:
  # media server
  jellyfin:
    image: jellyfin/jellyfin:10.10
    ports:
      - "8096:8096"
  helper:
    image: alpine
`

func TestEditDomainCaddy(t *testing.T) {
	out, port, err := editDomain(jellyfinCompose, "media", "jellyfin", "jellyfin.example.com", 0, "caddy", "", "moorage-proxy")
	if err != nil || port != 8096 {
		t.Fatalf("set: %v, port %d", err, port)
	}
	for _, want := range []string{"caddy: jellyfin.example.com", `caddy.reverse_proxy: "{{upstreams 8096}}"`, "moorage.domain: jellyfin.example.com",
		"- default", "- moorage-proxy", "external: true", "# media server"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "caddy.tls") {
		t.Error("a public domain must not use the internal CA")
	}
	// removing takes out exactly what was added
	back, _, err := editDomain(out, "media", "jellyfin", "", 0, "caddy", "", "moorage-proxy")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(back, "caddy") || strings.Contains(back, "moorage-proxy") || strings.Contains(back, "networks") {
		t.Fatalf("remove left:\n%s", back)
	}
}

func TestEditDomainTraefikAndConflicts(t *testing.T) {
	out, _, err := editDomain(jellyfinCompose, "media", "jellyfin", "media.home.arpa", 0, "traefik", "le", "moorage-proxy")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "traefik.http.routers.media-jellyfin.rule: \"Host(`media.home.arpa`)\"") ||
		!strings.Contains(out, `traefik.http.services.media-jellyfin.loadbalancer.server.port: "8096"`) {
		t.Fatalf("traefik labels:\n%s", out)
	}
	if strings.Contains(out, "certresolver") {
		t.Error("a local domain gets no ACME resolver")
	}
	// a service without ports asks for one
	if _, _, err := editDomain(jellyfinCompose, "media", "helper", "x.example.com", 0, "caddy", "", "moorage-proxy"); !errors.As(err, new(*portUnknownError)) {
		t.Fatalf("want the port question, got %v", err)
	}
	// the user's own labels are never overwritten
	own := strings.Replace(jellyfinCompose, "    image: alpine\n", "    image: alpine\n    labels:\n      - traefik.enable=true\n", 1)
	if _, _, err := editDomain(own, "media", "helper", "x.example.com", 80, "traefik", "", "moorage-proxy"); err == nil || !strings.Contains(err.Error(), "didn't write") {
		t.Fatalf("want a conflict, got %v", err)
	}
	host := strings.Replace(jellyfinCompose, "    image: alpine\n", "    image: alpine\n    network_mode: host\n", 1)
	if _, _, err := editDomain(host, "media", "helper", "x.example.com", 80, "caddy", "", "moorage-proxy"); err == nil {
		t.Fatal("network_mode: host must be refused")
	}
}
