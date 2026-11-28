package api

import (
	"encoding/json"
	"testing"
)

func TestGitWebhookBranches(t *testing.T) {
	cases := []struct {
		body   string
		branch string
		gone   bool
	}{
		{`{"ref":"refs/heads/main","after":"abc"}`, "main", false},
		{`{"ref":"refs/heads/feature/x","after":"0000000000000000000000000000000000000000"}`, "feature/x", true},
		{`{"ref":"refs/heads/feature/x","deleted":true}`, "feature/x", true},
		{`{"action":"opened","pull_request":{"head":{"ref":"fix-1"}}}`, "fix-1", false},
		{`{"action":"closed","pull_request":{"head":{"ref":"fix-1"}}}`, "fix-1", true},
		{`{"object_attributes":{"source_branch":"mr-2","action":"merge"}}`, "mr-2", true},
		{`{"ref":"refs/tags/v1"}`, "", false},
	}
	for _, c := range cases {
		var ev gitWebhookEvent
		_ = json.Unmarshal([]byte(c.body), &ev)
		if b, g := ev.branchEvent(); b != c.branch || g != c.gone {
			t.Errorf("%s: got %q %v", c.body, b, g)
		}
	}
	if n := previewName("shop", "Feature/New UI!"); n != "shop-feature-new-ui" {
		t.Errorf("previewName = %q", n)
	}
}
