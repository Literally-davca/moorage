package selfupdate

import (
	"context"
	"os"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"

	"moorage/internal/config"
	"moorage/internal/engine"
)

// DetectedMounts holds stacks directories, mismatched bind mounts, and tailscaled socket
// found by inspecting the running Moorage container's own mounts.
type DetectedMounts struct {
	InContainer      bool
	StacksDirs       []string
	MismatchedMounts []engine.MountMismatch
	TailscaleSocket  string
}

var excludedSystemRoots = []string{
	"/etc", "/proc", "/sys", "/dev", "/run", "/var/run",
	"/usr", "/bin", "/sbin", "/lib", "/lib64", "/boot", "/var/lib/docker", "/tmp",
}

func cleanContainerPath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if p == "" {
		return ""
	}
	return path.Clean(p)
}

func isWithinContainerPath(root, p string) bool {
	if root == "" || p == "" {
		return false
	}
	if root == "/" {
		return strings.HasPrefix(p, "/")
	}
	return p == root || strings.HasPrefix(p, root+"/")
}

func isExcludedMountPath(dst, dataDir, dockerSocket string) bool {
	if dst == "" || dst == "/" {
		return true
	}
	if dataDir != "" && isWithinContainerPath(dataDir, dst) {
		return true
	}
	if dockerSocket != "" && dst == dockerSocket {
		return true
	}
	if strings.HasSuffix(dst, ".sock") || dst == "/var/run/docker.sock" || dst == "/run/docker.sock" {
		return true
	}
	for _, sys := range excludedSystemRoots {
		if isWithinContainerPath(sys, dst) {
			return true
		}
	}
	return false
}

// DetectMountsFromSpec inspects container mount points and classifies same-path bind mounts
// as stacks directories, mismatched bind mounts as diagnostics hints, and tailscaled.sock.
func DetectMountsFromSpec(mounts []container.MountPoint, dataDir, dockerSocket string) DetectedMounts {
	out := DetectedMounts{InContainer: true}
	cleanData := cleanContainerPath(dataDir)
	cleanSock := cleanContainerPath(dockerSocket)
	seen := map[string]bool{}

	for _, m := range mounts {
		if m.Type != mount.TypeBind {
			continue
		}
		src := cleanContainerPath(m.Source)
		dst := cleanContainerPath(m.Destination)
		if src == "" || dst == "" {
			continue
		}
		if strings.HasSuffix(dst, "/tailscaled.sock") {
			if out.TailscaleSocket == "" {
				out.TailscaleSocket = dst
			}
			continue
		}
		if dst == "/var/run/tailscale" || dst == "/run/tailscale" {
			if out.TailscaleSocket == "" {
				out.TailscaleSocket = path.Join(dst, "tailscaled.sock")
			}
			continue
		}
		if isExcludedMountPath(dst, cleanData, cleanSock) {
			continue
		}
		if src == dst {
			if !seen[dst] {
				seen[dst] = true
				out.StacksDirs = append(out.StacksDirs, dst)
			}
		} else {
			out.MismatchedMounts = append(out.MismatchedMounts, engine.MountMismatch{Source: src, Destination: dst})
		}
	}
	sort.Strings(out.StacksDirs)
	return out
}

// DetectContainerMounts inspects Moorage's own running container to discover mounted
// stacks folders and tailscaled socket. Returns (DetectedMounts{}, false) outside
// containers or when Docker is not reachable yet.
func DetectContainerMounts(ctx context.Context, eng ContainerEngine, dataDir string) (DetectedMounts, bool) {
	re := defaultRuntimeEnv(true)
	if !inContainerEnv(re) {
		return DetectedMounts{}, false
	}
	if eng == nil {
		return DetectedMounts{InContainer: true}, false
	}
	insp, _ := findSelfContainer(ctx, eng, re)
	if insp == nil {
		return DetectedMounts{InContainer: true}, false
	}
	dockerSock := ""
	if dh := os.Getenv("DOCKER_HOST"); strings.HasPrefix(dh, "unix://") {
		dockerSock = strings.TrimPrefix(dh, "unix://")
	}
	return DetectMountsFromSpec(insp.Mounts, dataDir, dockerSock), true
}

// ResolveStacksConfig combines explicit environment overrides, mount detection, and UI default
// stacks directory into the effective primary folder, extra folders, source list, and Tailscale Serve state.
func ResolveStacksConfig(cfg config.Config, detected DetectedMounts, uiDefault string) (primary string, extras []string, entries []engine.StacksDirEntry, tsServe bool, tsSocket string) {
	seen := map[string]bool{}
	addEntry := func(p, src string) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		entries = append(entries, engine.StacksDirEntry{Path: p, Source: src})
	}

	switch {
	case cfg.StacksDirSet && cfg.StacksDir != "":
		primary = cfg.StacksDir
		addEntry(primary, "MOORAGE_STACKS_DIR")
	case slices.Contains(detected.StacksDirs, "/opt/stacks"):
		primary = "/opt/stacks"
		addEntry(primary, "mount")
	case uiDefault != "" && slices.Contains(detected.StacksDirs, uiDefault):
		primary = uiDefault
		addEntry(primary, "mount")
	case len(detected.StacksDirs) > 0:
		primary = detected.StacksDirs[0]
		addEntry(primary, "mount")
	default:
		primary = cfg.StacksDir
		if primary == "" {
			primary = "/opt/stacks"
		}
		addEntry(primary, "default")
	}

	if cfg.ExtraStacksDirsSet {
		for _, d := range cfg.ExtraStacksDirs {
			if d == "" || seen[d] {
				continue
			}
			extras = append(extras, d)
			addEntry(d, "MOORAGE_EXTRA_STACKS_DIRS")
		}
	} else {
		for _, d := range detected.StacksDirs {
			if d == "" || seen[d] {
				continue
			}
			extras = append(extras, d)
			addEntry(d, "mount")
		}
	}

	tsServe = cfg.TailscaleServe
	tsSocket = cfg.TailscaleSocket
	if detected.TailscaleSocket != "" {
		if !cfg.TailscaleSocketSet {
			tsSocket = detected.TailscaleSocket
		}
		if !cfg.TailscaleServeSet {
			tsServe = true
		}
	}
	return primary, extras, entries, tsServe, tsSocket
}
