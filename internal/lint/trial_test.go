package lint

import (
	"strings"
	"testing"
)

func TestTrialLimits(t *testing.T) {
	in := `services:
  # the app
  app:
    image: louislam/uptime-kuma:2
    ports:
      - "3001:3001"
  db:
    image: postgres:17
    mem_limit: 512m
`
	got, err := SetTrialLimits(in, "1g", "1")
	if err != nil {
		t.Fatal(err)
	}
	want := `services:
  # the app
  app:
    mem_limit: 1g # moorage-trial
    cpus: 1 # moorage-trial
    image: louislam/uptime-kuma:2
    ports:
      - "3001:3001"
  db:
    cpus: 1 # moorage-trial
    image: postgres:17
    mem_limit: 512m
`
	if got != want {
		t.Fatalf("got:\n%s", got)
	}
	if _, err := parseNode(got); err != nil {
		t.Fatalf("result isn't valid YAML: %v", err)
	}
	if back := RemoveTrialLimits(got); back != in {
		t.Fatalf("remove gave:\n%s", back)
	}
	if crlf, _ := SetTrialLimits(strings.ReplaceAll(in, "\n", "\r\n"), "1g", "1"); !strings.Contains(crlf, "mem_limit: 1g # moorage-trial\r\n") {
		t.Fatalf("CRLF lost: %q", crlf)
	}
}
