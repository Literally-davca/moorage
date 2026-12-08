// Package engine talks to the Docker daemon: stacks (compose), containers, stats and logs.
package engine

import (
	"moorage/internal/tsserve"

	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/docker/cli/cli/command"
	"github.com/docker/cli/cli/flags"
	"github.com/moby/moby/client"

	"moorage/internal/config"
)

// Errors returned to the API layer.
var (
	ErrNotFound    = errors.New("stack not found")
	ErrReadOnly    = errors.New("this stack lives outside the Moorage stacks folder and is read-only")
	ErrBusy        = errors.New("another operation is running on this stack")
	ErrExists      = errors.New("a stack with this name already exists")
	ErrHasRunning  = errors.New("stop the stack with Down before deleting it")
	ErrInvalidName = errors.New("use 1–63 characters: lowercase letters, digits, dash or underscore, starting with a letter or digit")
)

// ValidationError carries a compose validation message for the editor.
type ValidationError struct{ Msg string }

func (e ValidationError) Error() string { return e.Msg }

// Compose project names must be lowercase; the same rule keeps paths safe.
var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// ComposeFileNames are recognised in this order, like docker compose.
var ComposeFileNames = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}

// Engine is the Docker-facing side of Moorage.
type Engine struct {
	cfg config.Config
	log *slog.Logger
	cli command.Cli
	api client.APIClient

	mu sync.Mutex

	archOnce sync.Once // hostArch (M18F diagnosis)
	arch     string
	busy     map[string]bool // stack name -> operation running

	ops  *opRegistry
	hist *History // nil when the history repo can't be opened

	// ImageBackend overrides the real Docker/registry image client in tests.
	ImageBackend ImageBackend
	// ExecBackend overrides the real Docker exec calls in tests.
	ExecBackend ExecBackend
	// HostShellBackend overrides the host OS terminal launcher in tests.
	HostShellBackend HostShellBackend

	imgMu    sync.Mutex
	imgSem   chan struct{}
	imgCache map[string]cachedRemoteImage
	imgBusy  map[string]chan struct{} // refs being looked up right now; others wait for the result
	// platforms caches the platform manifest digests of image indexes (image_index.go).
	platforms platformCache

	termMu     sync.Mutex
	terms      map[*mobyTerminalSession]struct{} // open container shells, ended on Close
	hostShells map[io.Closer]struct{}            // open host OS shells, ended on Close

	selfMu sync.Mutex
	self   *SelfStack      // the stack Moorage runs from, nil for binary installs (self.go)
	ts     *tsserve.Client // Tailscale Serve (M19J), created on first use
	rtNet  RuntimeNet      // how Moorage is attached to the host network (hostnet.go)

	cfgMu           sync.RWMutex
	stacksDirs      []StacksDirEntry
	mountMismatches []MountMismatch
	inContainer     bool
	mountsDetected  bool
	mountDetector   func(ctx context.Context) bool

	engMu    sync.Mutex
	eng      engineIdent // Docker or Podman, from /version (see podman.go)
	engKnown bool
	ownWarn  sync.Once
}

// New connects to the Docker daemon from DOCKER_HOST or the default socket.
func New(ctx context.Context, cfg config.Config, log *slog.Logger) (*Engine, error) {
	// A scratch image has no HOME; keep the docker CLI config inside the data dir.
	if os.Getenv("DOCKER_CONFIG") == "" && os.Getenv("HOME") == "" {
		os.Setenv("DOCKER_CONFIG", filepath.Join(cfg.DataDir, "docker"))
	}
	cli, err := command.NewDockerCli()
	if err != nil {
		return nil, err
	}
	if err := cli.Initialize(flags.NewClientOptions()); err != nil {
		return nil, fmt.Errorf("docker client: %w", err)
	}
	e := &Engine{cfg: cfg, log: log, cli: cli, api: cli.Client(), busy: map[string]bool{}, ops: newOpRegistry()}
	if h, err := openHistory(filepath.Join(cfg.DataDir, "history.git")); err != nil {
		log.Error("version history disabled", "err", err)
	} else {
		e.hist = h
	}

	if _, ok := e.detectEngine(ctx); !ok {
		log.Warn("docker daemon not reachable yet", "host", os.Getenv("DOCKER_HOST"))
	}
	return e, nil
}

// Close releases the Docker client.
func (e *Engine) Close() error {
	e.closeTerminals()
	return e.api.Close()
}

// RawClient exposes the underlying moby client for self-update container inspection/replacement.
func (e *Engine) RawClient() client.APIClient {
	return e.api
}

// HostInfo describes the Docker host for the UI header.
type HostInfo struct {
	Name string `json:"name"`
	// DockerVersion is the engine's server version, kept for hubs older than Podman
	// support. For Podman it is Podman's version, the same as EngineVersion.
	DockerVersion string `json:"dockerVersion"`
	// Engine is "docker" or "podman"; empty when the engine isn't reachable (and from
	// agents older than Podman support, which read as Docker).
	Engine        string `json:"engine,omitempty"`
	EngineVersion string `json:"engineVersion,omitempty"`
	Rootless      bool   `json:"rootless,omitempty"`
	StacksDir     string `json:"stacksDir"`
	Reachable     bool   `json:"reachable"`
	Error         string `json:"error,omitempty"`
	// Locks are the host's security switches (env only on that machine, see config.LockedVars).
	Locks HostLocks `json:"locks"`
	// HostIP and BaseDomain come from MOORAGE_HOST_IP / MOORAGE_BASE_DOMAIN of that host.
	HostIP     string `json:"hostIp,omitempty"`
	BaseDomain string `json:"baseDomain,omitempty"`
	// Resources: disk and memory of the host (M19M); nil from older agents.
	Resources *HostResources `json:"resources,omitempty"`
	// NetMode, Addresses and DataHostPath: how Moorage sees the host network (M17B,
	// hostnet.go). Addresses are auto-detected only in native / host-network mode.
	NetMode      string        `json:"netMode,omitempty"`
	Addresses    []HostAddress `json:"addresses,omitempty"`
	DataHostPath string        `json:"dataHostPath,omitempty"`
	// StacksDirs lists all managed stacks folders and where each came from (M23).
	StacksDirs      []StacksDirEntry `json:"stacksDirs,omitempty"`
	MountMismatches []MountMismatch  `json:"mountMismatches,omitempty"`
	InContainer     bool             `json:"inContainer,omitempty"`
	// RestoreCreates: a data restore works on a stack without containers (a move needs
	// it); false from older agents.
	RestoreCreates bool `json:"restoreCreates,omitempty"`
	// Arch is the CPU architecture in Go's names (amd64, arm64, …); "" from older agents.
	Arch string `json:"arch,omitempty"`
}

// StacksDirEntry describes one configured or mount-detected stacks directory.
type StacksDirEntry struct {
	Path   string `json:"path"`
	Source string `json:"source"` // mount | MOORAGE_STACKS_DIR | MOORAGE_EXTRA_STACKS_DIRS | default
}

// MountMismatch describes a bind mount whose host source differs from its container path.
type MountMismatch struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
}

// DuplicateStack describes a stack name present in more than one managed stacks folder.
type DuplicateStack struct {
	Name string   `json:"name"`
	Dirs []string `json:"dirs"`
}

// HostLocks are the security switches of a host, as its own environment sets them.
type HostLocks struct {
	ReadOnly        bool              `json:"readOnly"`
	ManageExternal  bool              `json:"manageExternal"`
	ExtraStacksDirs []string          `json:"extraStacksDirs,omitempty"`
	Terminal        bool              `json:"terminal"`
	HostTerminal    bool              `json:"hostTerminal"`
	Exec            bool              `json:"exec"`
	SelfUpdate      bool              `json:"selfUpdate"`
	TailscaleServe  bool              `json:"tailscaleServe,omitempty"`
	Reasons         map[string]string `json:"reasons,omitempty"`
}

// Network returns MOORAGE_HOST_IP and MOORAGE_BASE_DOMAIN.
func (e *Engine) Network() (string, string) {
	if e == nil {
		return "", ""
	}
	return e.cfg.HostIP, e.cfg.BaseDomain
}

// Locks returns this host's security switches.
func (e *Engine) Locks() HostLocks {
	if e == nil {
		return HostLocks{}
	}
	e.cfgMu.RLock()
	c := e.cfg
	extra := append([]string(nil), e.cfg.ExtraStacksDirs...)
	e.cfgMu.RUnlock()
	var reasons map[string]string
	if len(c.LockReasons) > 0 {
		reasons = make(map[string]string, len(c.LockReasons))
		for k, v := range c.LockReasons {
			reasons[k] = v
		}
	}
	return HostLocks{
		ReadOnly: c.ReadOnly, ManageExternal: c.ManageExternal && !c.ReadOnly, ExtraStacksDirs: extra,
		Terminal: c.Terminal && !c.ReadOnly, HostTerminal: c.HostTerminal && !c.ReadOnly,
		Exec: (c.Exec || c.Terminal) && !c.ReadOnly, SelfUpdate: c.SelfUpdate,
		TailscaleServe: c.TailscaleServe, Reasons: reasons,
	}
}

// SetMountDetector registers a callback invoked once when Docker becomes reachable
// if startup detection had to be deferred (M23).
func (e *Engine) SetMountDetector(fn func(ctx context.Context) bool) {
	e.cfgMu.Lock()
	e.mountDetector = fn
	e.cfgMu.Unlock()
}

// ApplyDetectedConfig updates stacks directories and Tailscale settings from container
// mount inspection (M23).
func (e *Engine) ApplyDetectedConfig(primary string, extras []string, entries []StacksDirEntry, mismatches []MountMismatch, inContainer bool, tsServe bool, tsSocket string) {
	e.cfgMu.Lock()
	if primary != "" {
		e.cfg.StacksDir = primary
	}
	e.cfg.ExtraStacksDirs = append([]string(nil), extras...)
	e.stacksDirs = append([]StacksDirEntry(nil), entries...)
	e.mountMismatches = append([]MountMismatch(nil), mismatches...)
	e.inContainer = inContainer
	e.cfg.TailscaleServe = tsServe
	if tsSocket != "" {
		e.cfg.TailscaleSocket = tsSocket
	}
	e.mountsDetected = true
	e.cfgMu.Unlock()

	e.selfMu.Lock()
	e.ts = nil // recreate with updated socket if needed
	e.selfMu.Unlock()
}

// PrimaryStacksDir returns the host's primary stacks folder.
func (e *Engine) PrimaryStacksDir() string {
	if e == nil {
		return ""
	}
	e.cfgMu.RLock()
	defer e.cfgMu.RUnlock()
	return e.cfg.StacksDir
}

// ManagedStacksDirs returns the primary stacks folder followed by all extra/mount folders,
// cleaned and deduplicated.
func (e *Engine) ManagedStacksDirs() []string {
	if e == nil {
		return nil
	}
	e.cfgMu.RLock()
	primary := e.cfg.StacksDir
	extras := append([]string(nil), e.cfg.ExtraStacksDirs...)
	e.cfgMu.RUnlock()
	var out []string
	seen := map[string]bool{}
	add := func(d string) {
		if d == "" {
			return
		}
		c := filepath.Clean(d)
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	add(primary)
	for _, d := range extras {
		add(d)
	}
	return out
}

// StacksDirsInfo returns the configured/detected stacks folders with their source.
func (e *Engine) StacksDirsInfo() []StacksDirEntry {
	if e == nil {
		return nil
	}
	e.cfgMu.RLock()
	entries := append([]StacksDirEntry(nil), e.stacksDirs...)
	primary := e.cfg.StacksDir
	primarySet := e.cfg.StacksDirSet
	extras := append([]string(nil), e.cfg.ExtraStacksDirs...)
	extrasSet := e.cfg.ExtraStacksDirsSet
	e.cfgMu.RUnlock()
	if len(entries) > 0 {
		return entries
	}
	src := "default"
	if primarySet {
		src = "MOORAGE_STACKS_DIR"
	}
	var out []StacksDirEntry
	seen := map[string]bool{}
	if primary != "" {
		c := filepath.Clean(primary)
		seen[c] = true
		out = append(out, StacksDirEntry{Path: c, Source: src})
	}
	esrc := "mount"
	if extrasSet {
		esrc = "MOORAGE_EXTRA_STACKS_DIRS"
	}
	for _, d := range extras {
		c := filepath.Clean(d)
		if !seen[c] {
			seen[c] = true
			out = append(out, StacksDirEntry{Path: c, Source: esrc})
		}
	}
	return out
}

// Host returns basic information about the Docker host.
func (e *Engine) Host(ctx context.Context) HostInfo {
	if e.api != nil {
		e.cfgMu.RLock()
		needDetect := !e.mountsDetected && e.mountDetector != nil
		detector := e.mountDetector
		e.cfgMu.RUnlock()
		if needDetect && detector(ctx) {
			e.cfgMu.Lock()
			e.mountsDetected = true
			e.cfgMu.Unlock()
		}
	}
	e.cfgMu.RLock()
	primary := e.cfg.StacksDir
	mismatches := append([]MountMismatch(nil), e.mountMismatches...)
	inCtr := e.inContainer
	e.cfgMu.RUnlock()
	h := HostInfo{
		StacksDir:       primary,
		StacksDirs:      e.StacksDirsInfo(),
		MountMismatches: mismatches,
		InContainer:     inCtr,
		RestoreCreates:  true,
		Locks:           e.Locks(),
		HostIP:          e.cfg.HostIP,
		BaseDomain:      e.cfg.BaseDomain,
	}
	h.NetMode, h.Addresses, h.DataHostPath = e.NetMode(), e.DetectedAddresses(), e.RuntimeNet().DataHostPath
	if e.api == nil {
		h.Name, _ = os.Hostname()
		return h
	}
	info, err := e.api.Info(ctx, client.InfoOptions{})
	if err != nil {
		h.Error = "Docker isn't reachable: " + err.Error()
		h.Name, _ = os.Hostname()
		return h
	}
	h.Reachable = true
	h.Name = info.Info.Name
	h.Arch = NormalizeArch(info.Info.Architecture)
	h.DockerVersion = info.Info.ServerVersion
	h.Engine, h.EngineVersion = EngineDocker, info.Info.ServerVersion
	if id, ok := e.detectEngine(ctx); ok {
		h.Engine = id.Kind
		if id.Version != "" {
			h.EngineVersion = id.Version
		}
	}
	h.Rootless = isRootless(info.Info.SecurityOptions) || (h.Engine == EnginePodman && rootlessSocket(os.Getenv("DOCKER_HOST")))
	e.warnRootlessOwnership(h.Rootless)
	h.Resources = e.Resources() // M19M
	return h
}

func (e *Engine) lock(name string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.busy[name] {
		return false
	}
	e.busy[name] = true
	return true
}

func (e *Engine) unlock(name string) {
	e.mu.Lock()
	delete(e.busy, name)
	e.mu.Unlock()
}

func (e *Engine) isBusy(name string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.busy[name]
}

// StackDir returns the absolute directory of a managed stack after validating the name.
func (e *Engine) StackDir(name string) (string, error) {
	return e.stackDir(name)
}

// stackDir returns the absolute directory of a managed stack after validating the name.
func (e *Engine) stackDir(name string) (string, error) {
	if !nameRe.MatchString(name) {
		return "", ErrInvalidName
	}
	dirs := e.ManagedStacksDirs()
	for _, root := range dirs {
		p := filepath.Join(root, name)
		if composeFile(p) != "" {
			return p, nil
		}
	}
	if ext := e.externalStackDir(name); ext != "" {
		return ext, nil // a usable working dir (external.go)
	}
	return filepath.Join(e.PrimaryStacksDir(), name), nil
}

// composeFile finds the compose file in dir, or "" when there is none.
func composeFile(dir string) string {
	for _, f := range ComposeFileNames {
		p := filepath.Join(dir, f)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// ComposeFileIn returns the path of the compose file in dir ("" when none), for helpers.
func ComposeFileIn(dir string) string { return composeFile(dir) }
