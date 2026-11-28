package api

import (
	"strings"
	"testing"
)

func TestTrialRequest(t *testing.T) {
	var t0 trialRequest
	out, err := t0.apply("services:\n  app:\n    image: nginx\n")
	if err != nil || !strings.Contains(out, "mem_limit: 1g # moorage-trial") || !strings.Contains(out, "cpus: 1 # moorage-trial") || t0.Hours != 24 {
		t.Fatalf("defaults: %q, %v, %+v", out, err, t0)
	}
	for _, bad := range []trialRequest{{MemLimit: "1g; rm -rf"}, {CPUs: "0"}, {Hours: 24 * 31}} {
		if _, err := bad.apply("services:\n  app:\n    image: nginx\n"); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
}
