package engine

import (
	"testing"

	"moorage/internal/stacksnap"
)

func TestRestoreSourceAfterAMove(t *testing.T) {
	srcs := []SnapshotSource{
		{Kind: "volume", Source: "web-db_pg", Target: "/var/lib/data", Service: "db"},
		{Kind: "bind", Source: "/srv/stacks/web-db/conf", Target: "/etc/app", Service: "db"},
		{Kind: "bind", Source: "/mnt/media", Target: "/media", Service: "db", External: true},
	}
	dir := "/srv/stacks/web-db"
	for _, c := range []struct {
		kind, source, target, want string
	}{
		{"volume", "web_pg", "/var/lib/data", "web-db_pg"},
		{"bind", "/opt/stacks/web/conf", "/etc/app", "/srv/stacks/web-db/conf"},
		{"bind", "/opt/stacks/web/other", "/etc/app", ""}, // another folder is never overwritten
		{"bind", "/mnt/old-media", "/media", ""},          // nor a path outside the stack folder
		{"bind", "/mnt/media", "/media", "/mnt/media"},
		{"volume", "web_gone", "/elsewhere", ""},
	} {
		p := stacksnap.Part{Kind: c.kind, Source: c.source, Target: c.target, Service: "db"}
		if got, ok := restoreSource(p, srcs, dir); got != c.want || ok != (c.want != "") {
			t.Errorf("%s %s: got %q %v, want %q", c.kind, c.source, got, ok, c.want)
		}
	}
	part := []stacksnap.Part{{Kind: stacksnap.PartVolume, Service: "db"}, {Kind: stacksnap.PartConfig}}
	if !lacksContainers(part, nil) || lacksContainers(part, []Container{{Service: "db"}}) {
		t.Error("lacksContainers")
	}
}
