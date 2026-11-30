package engine

import (
	"bytes"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
)

func TestBuildHelperArgs(t *testing.T) {
	p := &types.Project{Services: types.Services{
		"web": {Name: "web", Build: &types.BuildConfig{Context: "."}},
		"db":  {Name: "db", Image: "postgres:17"},
		"api": {Name: "api", Build: &types.BuildConfig{Context: "./api"}},
	}}
	if got := buildServices(p); strings.Join(got, ",") != "api,web" {
		t.Fatalf("buildServices = %v", got)
	}
	got := strings.Join(buildArgs("shop", "/opt/stacks/shop", "/opt/stacks/shop/compose.yaml", true), " ")
	want := "docker compose -p shop --project-directory /opt/stacks/shop -f /opt/stacks/shop/compose.yaml --env-file /opt/stacks/shop/.env build"
	if strings.ReplaceAll(got, `\`, "/") != want {
		t.Fatalf("args = %s", got)
	}
}

func TestCopyDockerLog(t *testing.T) {
	frame := func(stream byte, s string) []byte {
		n := len(s)
		return append([]byte{stream, 0, 0, 0, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}, s...)
	}
	in := append(frame(1, "Step 1/2\n"), frame(2, "warning\n")...)
	var out bytes.Buffer
	if _, err := copyDockerLog(&out, bytes.NewReader(in)); err != nil || out.String() != "Step 1/2\nwarning\n" {
		t.Fatalf("got %q, %v", out.String(), err)
	}
}

func TestSuggestComposeFromDockerfile(t *testing.T) {
	df := `
# comment EXPOSE 9999
FROM node:22-alpine
EXPOSE 3000/tcp 8443/udp \
       $PORT 3000
`
	got := SuggestComposeFromDockerfile("my-app", df)
	for _, want := range []string{"build: .", `my-app:`, `"3000:3000"`, `"8443:8443"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in compose:\n%s", want, got)
		}
	}
	if strings.Contains(got, "9999") {
		t.Fatalf("commented port leaked:\n%s", got)
	}
	noExpose := SuggestComposeFromDockerfile("", "FROM scratch\nCOPY . .\n")
	if strings.Contains(noExpose, "ports:") || !strings.Contains(noExpose, "app:") {
		t.Fatalf("unexpected compose without EXPOSE:\n%s", noExpose)
	}
}

func TestPodmanBuildWarningAndError(t *testing.T) {
	p := &types.Project{
		Services: types.Services{
			"web": {Name: "web", Build: &types.BuildConfig{Context: "."}},
		},
	}
	warns := podmanComposeWarnings(p, false)
	if len(warns) != 1 || !strings.Contains(warns[0], "Podman") || !strings.Contains(warns[0], BuildHelperImage) {
		t.Fatalf("unexpected podman warnings: %v", warns)
	}
	err := podmanBuildUnsupportedErr(buildServices(p))
	if err == nil || !strings.Contains(err.Error(), "Podman") {
		t.Fatalf("unexpected podman build error: %v", err)
	}
}
