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
