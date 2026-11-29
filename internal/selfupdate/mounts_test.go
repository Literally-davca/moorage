package selfupdate

import (
	"slices"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"

	"moorage/internal/config"
)

func TestDetectMountsFromSpec(t *testing.T) {
	mounts := []container.MountPoint{
		{Type: mount.TypeBind, Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock"},
		{Type: mount.TypeVolume, Source: "moorage-data", Destination: "/data"},
		{Type: mount.TypeBind, Source: "/data", Destination: "/data"},
		{Type: mount.TypeBind, Source: "/data/cache", Destination: "/data/cache"},
		{Type: mount.TypeBind, Source: "/etc/localtime", Destination: "/etc/localtime"},
		{Type: mount.TypeBind, Source: "/proc", Destination: "/proc"},
		{Type: mount.TypeBind, Source: "/sys", Destination: "/sys"},
		{Type: mount.TypeBind, Source: "/dev", Destination: "/dev"},
		{Type: mount.TypeBind, Source: "/run", Destination: "/run"},
		{Type: mount.TypeBind, Source: "/var/run", Destination: "/var/run"},
		{Type: mount.TypeBind, Source: "/", Destination: "/"},
		{Type: mount.TypeBind, Source: "/var/run/tailscale/tailscaled.sock", Destination: "/var/run/tailscale/tailscaled.sock"},
		{Type: mount.TypeBind, Source: "/srv/stacks", Destination: "/srv/stacks"},
		{Type: mount.TypeBind, Source: "/opt/stacks", Destination: "/opt/stacks"},
		{Type: mount.TypeBind, Source: "/host/bad", Destination: "/container/bad"},
	}

	got := DetectMountsFromSpec(mounts, "/data", "/var/run/docker.sock")
	if !slices.Equal(got.StacksDirs, []string{"/opt/stacks", "/srv/stacks"}) {
		t.Fatalf("StacksDirs = %v, want [/opt/stacks /srv/stacks]", got.StacksDirs)
	}
	if got.TailscaleSocket != "/var/run/tailscale/tailscaled.sock" {
		t.Fatalf("TailscaleSocket = %q", got.TailscaleSocket)
	}
	if len(got.MismatchedMounts) != 1 || got.MismatchedMounts[0].Source != "/host/bad" || got.MismatchedMounts[0].Destination != "/container/bad" {
		t.Fatalf("MismatchedMounts = %+v", got.MismatchedMounts)
	}
}

func TestResolveStacksConfigPriorityAndOverrides(t *testing.T) {
	// 1. Only /srv/stacks mounted, no MOORAGE_STACKS_DIR -> /srv/stacks becomes primary.
	cfg := config.Config{StacksDir: "/opt/stacks", TailscaleSocket: "/var/run/tailscale/tailscaled.sock"}
	det := DetectedMounts{InContainer: true, StacksDirs: []string{"/srv/stacks"}}
	primary, extras, entries, tsServe, _ := ResolveStacksConfig(cfg, det, "")
	if primary != "/srv/stacks" || len(extras) != 0 {
		t.Fatalf("single other mount: primary=%q extras=%v", primary, extras)
	}
	if len(entries) != 1 || entries[0].Source != "mount" {
		t.Fatalf("entries = %+v", entries)
	}
	if tsServe {
		t.Fatalf("tsServe should be false without tailscaled socket")
	}

	// 2. /opt/stacks + /srv/stacks mounted -> /opt/stacks wins over /srv/stacks; /srv/stacks is extra.
	det2 := DetectedMounts{InContainer: true, StacksDirs: []string{"/opt/stacks", "/srv/stacks"}, TailscaleSocket: "/var/run/tailscale/tailscaled.sock"}
	primary, extras, _, tsServe, tsSock := ResolveStacksConfig(cfg, det2, "")
	if primary != "/opt/stacks" || !slices.Equal(extras, []string{"/srv/stacks"}) {
		t.Fatalf("/opt/stacks priority: primary=%q extras=%v", primary, extras)
	}
	if !tsServe || tsSock != "/var/run/tailscale/tailscaled.sock" {
		t.Fatalf("tailscale mount auto-enable failed: serve=%v sock=%q", tsServe, tsSock)
	}

	// 3. UI default picks /srv/stacks when /opt/stacks is not mounted.
	det3 := DetectedMounts{InContainer: true, StacksDirs: []string{"/home/stacks", "/srv/stacks"}}
	primary, extras, _, _, _ = ResolveStacksConfig(cfg, det3, "/srv/stacks")
	if primary != "/srv/stacks" || !slices.Equal(extras, []string{"/home/stacks"}) {
		t.Fatalf("UI default priority: primary=%q extras=%v", primary, extras)
	}

	// 4. MOORAGE_STACKS_DIR and MOORAGE_EXTRA_STACKS_DIRS and MOORAGE_TAILSCALE_SERVE=false override detection.
	cfgOverride := config.Config{
		StacksDir:          "/custom/stacks",
		StacksDirSet:       true,
		ExtraStacksDirs:    []string{"/extra/one"},
		ExtraStacksDirsSet: true,
		TailscaleServe:     false,
		TailscaleServeSet:  true,
		TailscaleSocket:    "/var/run/tailscale/tailscaled.sock",
	}
	primary, extras, entries, tsServe, _ = ResolveStacksConfig(cfgOverride, det2, "/srv/stacks")
	if primary != "/custom/stacks" || !slices.Equal(extras, []string{"/extra/one"}) {
		t.Fatalf("env override failed: primary=%q extras=%v", primary, extras)
	}
	if entries[0].Source != "MOORAGE_STACKS_DIR" || entries[1].Source != "MOORAGE_EXTRA_STACKS_DIRS" {
		t.Fatalf("entry sources = %+v", entries)
	}
	if tsServe {
		t.Fatalf("MOORAGE_TAILSCALE_SERVE=false must disable Tailscale Serve even when socket is mounted")
	}
}
