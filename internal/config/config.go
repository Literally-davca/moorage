// Package config reads Moorage settings from environment variables.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Config holds runtime settings. All fields come from MOORAGE_* variables.
type Config struct {
	Listen             string // MOORAGE_LISTEN, e.g. ":5080" (empty when WebUI is off)
	WebUI              bool   // MOORAGE_WEB_UI, defaults to true when MOORAGE_LISTEN is set, else false (headless CLI mode)
	WebUISet           bool   // true when MOORAGE_WEB_UI was explicitly set in env
	SocketPath         string // MOORAGE_SOCKET, local Unix socket path (default <DataDir>/moorage.sock, "off" disables)
	WidgetSocketPath   string // MOORAGE_WIDGET_SOCKET, optional read-only Unix socket for /api/integrations/summary (empty disables)
	DataDir            string // MOORAGE_DATA_DIR, default "/data"
	StacksDir          string // MOORAGE_STACKS_DIR, default "/opt/stacks"
	StacksDirSet       bool   // true when MOORAGE_STACKS_DIR was explicitly set
	ExtraStacksDirsSet bool   // true when MOORAGE_EXTRA_STACKS_DIRS was explicitly set
	SecureCookies      bool   // MOORAGE_SECURE_COOKIES, auto-detected from HTTPS when unset
	SecureCookiesSet   bool   // true when MOORAGE_SECURE_COOKIES was explicitly set in env
	PublicURL          string // MOORAGE_PUBLIC_URL, e.g. https://moorage.example.com, used for links in alerts
	PublicURLSet       bool   // true when MOORAGE_PUBLIC_URL was set in env (otherwise loaded from Settings at start)
	PUID, PGID         int    // MOORAGE_PUID / MOORAGE_PGID, owner of written stack files (-1 = leave as is)

	// hub
	AgentListen  string // MOORAGE_AGENT_LISTEN, default ":5081"; "off" disables pairing agents
	StatusListen string // MOORAGE_STATUS_LISTEN, optional separate listen address for public status pages only (e.g. ":5085")
	MetricsToken string // MOORAGE_METRICS_TOKEN, enables GET /metrics for Prometheus with this bearer token (min 16 chars)
	TemplatesDir string // MOORAGE_TEMPLATES_DIR, local stack templates (one subfolder each), default <data dir>/templates
	BackupsDir   string // <data dir>/backups, the default local target of backup add-ons (created at start)
	// DirWarnings are data subfolders that could not be created. They never stop Moorage
	// (the feature that needs the folder says so); main logs them at start.
	DirWarnings []string
	// ListenWarnings are listen addresses corrected at start (a bare port, M19B).
	ListenWarnings []string
	// StartWarnings are non-fatal startup configuration warnings (M22), shown in UI and logged.
	StartWarnings []string

	// agent
	Hub            string // MOORAGE_HUB, host:port of the hub's agent port
	JoinToken      string // MOORAGE_JOIN_TOKEN, needed for the first start only
	ReadOnly       bool   // MOORAGE_READ_ONLY, refuse every change on this host
	Terminal       bool   // MOORAGE_TERMINAL, allow interactive container shells on this host (default false)
	WatchdogListen string // MOORAGE_WATCHDOG_LISTEN, optional peer mTLS listen address, e.g. ":5082"
	WatchdogAddr   string // MOORAGE_WATCHDOG_ADDR, host:port other agents dial to reach this agent's watchdog
	// Probes is MOORAGE_PROBES (default true): run HTTP/TCP/ping/DNS checks for the hub from
	// this host's network. Allowed on a read-only agent, because a probe changes nothing here.
	Probes bool

	// Self-update (MOORAGE_UPDATE_URL, MOORAGE_UPDATE_CHANNEL, MOORAGE_SELF_UPDATE).
	UpdateURL        string // MOORAGE_UPDATE_URL, default GitHub releases API of Literally-davca/moorage
	UpdateChannel    string // MOORAGE_UPDATE_CHANNEL: "stable" (default) or "pre"
	UpdateChannelSet bool   // true when MOORAGE_UPDATE_CHANNEL was explicitly set in env
	SelfUpdate       bool   // MOORAGE_SELF_UPDATE (default true), enforced on each node
	// TailscaleServe lets admins publish services with Tailscale Serve through the
	// mounted tailscaled socket (M19J); env only, the socket controls the whole node.
	TailscaleServe     bool   // MOORAGE_TAILSCALE_SERVE (default false)
	TailscaleServeSet  bool   // true when MOORAGE_TAILSCALE_SERVE was explicitly set
	TailscaleSocket    string // MOORAGE_TAILSCALE_SOCKET (default /var/run/tailscale/tailscaled.sock)
	TailscaleSocketSet bool   // true when MOORAGE_TAILSCALE_SOCKET was explicitly set

	// OIDC sign-in (MOORAGE_OIDC_*). A broken setting never stops Moorage: it is kept in
	// OIDC.Err, logged, and shown to admins, and the SSO button stays hidden.
	OIDC OIDCConfig
	// Forward-auth from a trusted reverse proxy (MOORAGE_TRUSTED_PROXIES, MOORAGE_PROXY_*).
	// Off when Trusted is empty. A broken setting stops Moorage, because guessing what a
	// security setting meant would be worse than not starting.
	Proxy ProxyConfig

	// Host security locks. They are env only on the machine itself: never settable from
	// the web, so a compromised account can't widen what a host allows.
	ManageExternal  bool     // MOORAGE_MANAGE_EXTERNAL: control compose projects and containers outside the stacks folder
	ExtraStacksDirs []string // MOORAGE_EXTRA_STACKS_DIRS: more folders with fully managed stacks (":"-separated)
	HostTerminal    bool     // MOORAGE_HOST_TERMINAL: a shell in the host's OS (never with MOORAGE_READ_ONLY)
	Exec            bool     // MOORAGE_EXEC: run commands in containers for scheduled tasks

	// Network addresses of this hub and host (Settings shows them; env wins over the UI).
	StatusPublicURL string // MOORAGE_STATUS_PUBLIC_URL
	AgentPublicAddr string // MOORAGE_AGENT_PUBLIC_ADDR, host:port agents dial (prefills MOORAGE_HUB)
	HostIP          string // MOORAGE_HOST_IP, primary IP or host name of this host (service links)
	BaseDomain      string // MOORAGE_BASE_DOMAIN, prefilled domain for templates on this host

	// Demo is MOORAGE_DEMO: a read-only public demo with sample data (M18C). No Docker
	// socket is opened, every change through the API is refused, agents can't pair and
	// the UI shows a banner. Hub / all-in-one only.
	Demo bool

	// StandbyOf is MOORAGE_STANDBY_OF, host:port of a hub's agent port: this process is a
	// passive copy of that hub until an admin promotes it.
	StandbyOf string
	// RestoreFile is MOORAGE_RESTORE_FILE (M20K): a .mbk backup restored on the first
	// start of an empty data folder. RestorePassword comes from MOORAGE_RESTORE_PASSWORD
	// or the file in MOORAGE_RESTORE_PASSWORD_FILE.
	RestoreFile     string
	RestorePassword string

	// Env reads every MOORAGE_* variable of the process (for "Set via environment" in
	// Settings). Values of secret variables are never sent to the browser.
	Env map[string]string

	// LockReasons explains why each host security lock is on or off ("enabled", "default",
	// "via_terminal", "read_only", "demo", "false", "unset").
	LockReasons map[string]string
}

// LockedVars are the host security locks that Settings shows but can never change.
var LockedVars = []string{"MOORAGE_READ_ONLY", "MOORAGE_MANAGE_EXTERNAL", "MOORAGE_EXTRA_STACKS_DIRS", "MOORAGE_TERMINAL",
	"MOORAGE_HOST_TERMINAL", "MOORAGE_EXEC", "MOORAGE_TRUSTED_PROXIES", "MOORAGE_LISTEN", "MOORAGE_WEB_UI", "MOORAGE_DEMO", "MOORAGE_TAILSCALE_SERVE"}

// RoleMapping turns external groups into a Moorage role: admin groups win over viewer
// groups, then the default role ("none" refuses the sign-in, or "viewer").
type RoleMapping struct {
	AdminGroups  []string
	ViewerGroups []string
	DefaultRole  string // "none" or "viewer"
}

// OIDCConfig is MOORAGE_OIDC_* as read; the sso package validates it.
type OIDCConfig struct {
	Issuer       string   // MOORAGE_OIDC_ISSUER
	ClientID     string   // MOORAGE_OIDC_CLIENT_ID
	ClientSecret string   // MOORAGE_OIDC_CLIENT_SECRET or the file in MOORAGE_OIDC_CLIENT_SECRET_FILE
	Scopes       []string // MOORAGE_OIDC_SCOPES, default "openid profile email groups"
	GroupsClaim  string   // MOORAGE_OIDC_GROUPS_CLAIM, default "groups"; a dotted path for nested claims
	Roles        RoleMapping
	Label        string // MOORAGE_OIDC_LABEL, default "Sign in with SSO"
	LocalLogin   bool   // MOORAGE_OIDC_LOCAL_LOGIN, default true
	Err          string // why the settings can't be used, "" when fine
}

// Configured reports whether any OIDC setting is present.
func (c OIDCConfig) Configured() bool { return c.Issuer != "" || c.ClientID != "" }

// ProxyConfig is the forward-auth setup.
type ProxyConfig struct {
	Trusted      []netip.Prefix // MOORAGE_TRUSTED_PROXIES
	UserHeader   string         // MOORAGE_PROXY_USER_HEADER
	GroupsHeader string         // MOORAGE_PROXY_GROUPS_HEADER, optional
	Roles        RoleMapping    // MOORAGE_PROXY_ADMIN_GROUPS / _VIEWER_GROUPS / _DEFAULT_ROLE
	Err          string         // why the settings can't be used, "" when fine
}

// DefaultUpdateURL points at the upstream Moorage GitHub releases API.
const DefaultUpdateURL = "https://api.github.com/repos/Literally-davca/moorage/releases"

// cleanEnv trims whitespace (\r, \n, spaces, tabs) and one pair of matching surrounding
// quotes ("..." or '...') from an env value (e.g. docker --env-file or Windows CRLF).
func cleanEnv(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
		v = strings.TrimSpace(v[1 : len(v)-1])
	}
	return v
}

// parseBool parses tolerant boolean env values (true/false, 1/0, yes/no, on/off, y/n, t/f).
func parseBool(raw string) (bool, bool) {
	switch strings.ToLower(cleanEnv(raw)) {
	case "1", "t", "true", "yes", "y", "on":
		return true, true
	case "0", "f", "false", "no", "n", "off":
		return false, true
	default:
		return false, false
	}
}

// Check validates MOORAGE_* environment values without touching the filesystem (M22).
// Fatal problems are returned in errs; non-fatal ones in warns.
func Check(envMap map[string]string) (errs, warns []string) {
	lookup := func(k string) (string, bool) {
		v, ok := envMap[k]
		return v, ok
	}
	_, errs, warns = parseConfig(lookup, false)
	keys := make([]string, 0, len(envMap))
	for k := range envMap {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	warns = append(warns, checkEnvCasing(keys)...)
	warns = append(warns, checkLogEnv(lookup)...)
	return errs, warns
}

// FromEnv builds a Config and checks that the directories are usable.
func FromEnv() (Config, error) {
	c, errs, warns := parseConfig(os.LookupEnv, true)
	var keys []string
	for _, kv := range os.Environ() {
		if k, _, ok := strings.Cut(kv, "="); ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	warns = append(warns, checkEnvCasing(keys)...)
	c.StartWarnings = warns
	if len(errs) > 0 {
		return c, errors.New(strings.Join(errs, "; "))
	}
	return c, nil
}

// checkEnvCasing warns when an environment variable starts with MOORAGE_ ignoring case
// (e.g. moorage_host_terminal) because Docker and Linux env vars are case-sensitive.
func checkEnvCasing(keys []string) []string {
	var warns []string
	for _, k := range keys {
		upper := strings.ToUpper(k)
		if strings.HasPrefix(upper, "MOORAGE_") && k != upper {
			warns = append(warns, fmt.Sprintf("%s is ignored (environment variable names are case-sensitive; did you mean %s?)", k, upper))
		}
	}
	return warns
}

func parseConfig(lookup func(string) (string, bool), checkFS bool) (Config, []string, []string) {
	get := func(k string) (string, bool) {
		v, ok := lookup(k)
		if !ok {
			return "", false
		}
		return cleanEnv(v), true
	}
	envOr := func(k, def string) string {
		if v, ok := get(k); ok && v != "" {
			return v
		}
		return def
	}
	boolOf := func(k string) (bool, error) {
		v, _ := get(k)
		if v == "" {
			return false, nil
		}
		b, ok := parseBool(v)
		if !ok {
			return false, fmt.Errorf("%s: invalid boolean %q", k, v)
		}
		return b, nil
	}
	boolDef := func(k string, def bool) (bool, error) {
		v, _ := get(k)
		if v == "" {
			return def, nil
		}
		b, ok := parseBool(v)
		if !ok {
			return false, fmt.Errorf("%s: invalid boolean %q", k, v)
		}
		return b, nil
	}

	var errs, warns []string
	listenVal, listenSet := get("MOORAGE_LISTEN")
	webVal, webSet := get("MOORAGE_WEB_UI")

	rawURL := envOr("MOORAGE_UPDATE_URL", DefaultUpdateURL)
	rawChan, chanSet := get("MOORAGE_UPDATE_CHANNEL")
	pubURL, pubSet := get("MOORAGE_PUBLIC_URL")
	statusListen, _ := get("MOORAGE_STATUS_LISTEN")
	hub, _ := get("MOORAGE_HUB")
	joinTok, _ := get("MOORAGE_JOIN_TOKEN")
	wdAddr, _ := get("MOORAGE_WATCHDOG_ADDR")

	stacksDirVal, stacksDirSet := get("MOORAGE_STACKS_DIR")
	c := Config{
		DataDir:          envOr("MOORAGE_DATA_DIR", "/data"),
		StacksDir:        envOr("MOORAGE_STACKS_DIR", "/opt/stacks"),
		StacksDirSet:     stacksDirSet && stacksDirVal != "",
		PUID:             -1,
		PGID:             -1,
		AgentListen:      envOr("MOORAGE_AGENT_LISTEN", ":5081"),
		StatusListen:     statusListen,
		PublicURL:        pubURL,
		Hub:              hub,
		JoinToken:        joinTok,
		WatchdogListen:   envOr("MOORAGE_WATCHDOG_LISTEN", ":5082"),
		WatchdogAddr:     wdAddr,
		UpdateURL:        strings.TrimRight(rawURL, "/"),
		UpdateChannel:    strings.ToLower(rawChan),
		UpdateChannelSet: chanSet && rawChan != "",
		PublicURLSet:     pubSet && pubURL != "",
	}
	if c.UpdateChannel == "" {
		c.UpdateChannel = "stable"
	} else if c.UpdateChannel != "stable" && c.UpdateChannel != "pre" {
		warns = append(warns, fmt.Sprintf("MOORAGE_UPDATE_CHANNEL=%q must be stable or pre; using stable", c.UpdateChannel))
		c.UpdateChannel = "stable"
		c.UpdateChannelSet = false
	}

	if webSet && webVal != "" {
		b, ok := parseBool(webVal)
		if !ok {
			errs = append(errs, fmt.Sprintf("MOORAGE_WEB_UI: invalid boolean %q", webVal))
		} else {
			c.WebUI = b
			c.WebUISet = true
			if c.WebUI {
				if listenSet && listenVal != "" && !strings.EqualFold(listenVal, "off") {
					c.Listen = listenVal
				} else if strings.EqualFold(listenVal, "off") {
					c.WebUI = false
					c.Listen = ""
				} else {
					c.Listen = ":5080"
				}
			} else {
				c.Listen = ""
			}
		}
	} else if listenSet && strings.EqualFold(listenVal, "off") {
		c.WebUI = false
		c.Listen = ""
	} else if listenSet && listenVal != "" {
		c.WebUI = true
		c.Listen = listenVal
	} else if listenSet && listenVal == "" {
		// Set in compose/env without a value (e.g. MOORAGE_LISTEN: ${MOORAGE_LISTEN}): keep web UI on :5080 and warn.
		c.WebUI = true
		c.Listen = ":5080"
		warns = append(warns, `MOORAGE_LISTEN is set but empty; using ":5080". Set MOORAGE_LISTEN=off or MOORAGE_WEB_UI=false to disable the web UI.`)
	} else {
		c.WebUI = false
		c.Listen = ""
	}
	if strings.EqualFold(c.WatchdogListen, "off") {
		c.WatchdogListen = ""
	}
	if strings.EqualFold(c.AgentListen, "off") {
		c.AgentListen = ""
	}
	if strings.EqualFold(c.StatusListen, "off") {
		c.StatusListen = ""
	}

	// M19B: a bare port ("5080") would crash-loop with "missing port in address";
	// take it as ":5080" and say so.
	for _, l := range []struct {
		name string
		v    *string
		warn bool
	}{
		{"MOORAGE_LISTEN", &c.Listen, false},
		{"MOORAGE_AGENT_LISTEN", &c.AgentListen, true},
		{"MOORAGE_STATUS_LISTEN", &c.StatusListen, true},
		{"MOORAGE_WATCHDOG_LISTEN", &c.WatchdogListen, true},
	} {
		val := *l.v
		if val == "" {
			continue
		}
		if n, err := strconv.Atoi(val); err == nil && n > 0 && n < 65536 {
			*l.v = ":" + strconv.Itoa(n)
			w := fmt.Sprintf("%s=%d has no colon; using %q. Write %q (all addresses) or \"127.0.0.1:%d\".", l.name, n, *l.v, *l.v, n)
			c.ListenWarnings = append(c.ListenWarnings, w)
			warns = append(warns, w)
			val = *l.v
		}
		if err := validateListen(val); err != nil {
			msg := fmt.Sprintf("%s=%q is not a valid listen address (%v)", l.name, val, err)
			if l.warn {
				warns = append(warns, msg+"; listener disabled")
				*l.v = ""
			} else {
				errs = append(errs, msg)
			}
		}
	}

	var err error
	if v, _ := get("MOORAGE_SECURE_COOKIES"); v != "" {
		c.SecureCookiesSet = true
	}
	if c.SecureCookies, err = boolOf("MOORAGE_SECURE_COOKIES"); err != nil {
		errs = append(errs, err.Error())
	}
	if c.ReadOnly, err = boolOf("MOORAGE_READ_ONLY"); err != nil {
		errs = append(errs, err.Error())
	}
	if c.Terminal, err = boolOf("MOORAGE_TERMINAL"); err != nil {
		errs = append(errs, err.Error())
	}
	if c.Probes, err = boolDef("MOORAGE_PROBES", true); err != nil {
		errs = append(errs, err.Error())
	}
	if c.SelfUpdate, err = boolDef("MOORAGE_SELF_UPDATE", true); err != nil {
		errs = append(errs, err.Error())
	}
	if v, _ := get("MOORAGE_TAILSCALE_SERVE"); v != "" {
		c.TailscaleServeSet = true
	}
	if c.TailscaleServe, err = boolDef("MOORAGE_TAILSCALE_SERVE", false); err != nil {
		errs = append(errs, err.Error())
	}
	tsSockVal, tsSockSet := get("MOORAGE_TAILSCALE_SOCKET")
	c.TailscaleSocketSet = tsSockSet && tsSockVal != ""
	c.TailscaleSocket = envOr("MOORAGE_TAILSCALE_SOCKET", "/var/run/tailscale/tailscaled.sock")

	puidStr, _ := get("MOORAGE_PUID")
	pgidStr, _ := get("MOORAGE_PGID")
	if puidStr != "" || pgidStr != "" {
		puid, errU := strconv.Atoi(puidStr)
		pgid, errG := strconv.Atoi(pgidStr)
		switch {
		case puidStr == "" || pgidStr == "":
			warns = append(warns, "MOORAGE_PUID and MOORAGE_PGID must be set together; ignoring both")
		case errU != nil || puid < 0:
			warns = append(warns, fmt.Sprintf("MOORAGE_PUID=%q is not a valid user ID; ignoring MOORAGE_PUID and MOORAGE_PGID", puidStr))
		case errG != nil || pgid < 0:
			warns = append(warns, fmt.Sprintf("MOORAGE_PGID=%q is not a valid group ID; ignoring MOORAGE_PUID and MOORAGE_PGID", pgidStr))
		default:
			c.PUID, c.PGID = puid, pgid
		}
	}

	rawMetrics, _ := get("MOORAGE_METRICS_TOKEN")
	if c.MetricsToken, err = metricsToken(rawMetrics); err != nil {
		warns = append(warns, err.Error()+"; /metrics endpoint is disabled")
		c.MetricsToken = ""
	}

	if c.ManageExternal, err = boolOf("MOORAGE_MANAGE_EXTERNAL"); err != nil {
		errs = append(errs, err.Error())
	}
	if c.HostTerminal, err = boolOf("MOORAGE_HOST_TERMINAL"); err != nil {
		errs = append(errs, err.Error())
	}
	if c.Exec, err = boolOf("MOORAGE_EXEC"); err != nil {
		errs = append(errs, err.Error())
	}
	if c.Demo, err = boolOf("MOORAGE_DEMO"); err != nil {
		errs = append(errs, err.Error())
	}
	rawReadOnly, rawManageExt, rawTerm, rawHostTerm, rawExec, rawSelfUpd := c.ReadOnly, c.ManageExternal, c.Terminal, c.HostTerminal, c.Exec, c.SelfUpdate
	setVal := func(k string) bool { v, _ := get(k); return v != "" }
	if c.Demo {
		// The demo is read-only, pairs no agents and never updates itself.
		c.ReadOnly, c.Terminal, c.SelfUpdate, c.AgentListen = true, false, false, ""
	}
	if c.ReadOnly {
		// read-only wins over every lock that would allow a change
		c.ManageExternal, c.HostTerminal, c.Exec = false, false, false
	}
	c.LockReasons = computeLockReasons(c, rawReadOnly, rawManageExt, rawTerm, rawHostTerm, rawExec, rawSelfUpd, setVal)

	extraRaw, extraSet := get("MOORAGE_EXTRA_STACKS_DIRS")
	c.ExtraStacksDirsSet = extraSet && extraRaw != ""
	for _, d := range filepath.SplitList(extraRaw) {
		if d = cleanEnv(d); d == "" {
			continue
		}
		abs, err := filepath.Abs(d)
		if err != nil {
			errs = append(errs, fmt.Sprintf("MOORAGE_EXTRA_STACKS_DIRS: %v", err))
			continue
		}
		c.ExtraStacksDirs = append(c.ExtraStacksDirs, filepath.Clean(abs))
	}
	sPub, _ := get("MOORAGE_STATUS_PUBLIC_URL")
	c.StatusPublicURL = strings.TrimRight(sPub, "/")
	c.AgentPublicAddr, _ = get("MOORAGE_AGENT_PUBLIC_ADDR")
	c.HostIP, _ = get("MOORAGE_HOST_IP")
	c.BaseDomain, _ = get("MOORAGE_BASE_DOMAIN")
	c.StandbyOf, _ = get("MOORAGE_STANDBY_OF")
	c.RestoreFile, _ = get("MOORAGE_RESTORE_FILE")
	c.RestorePassword, _ = get("MOORAGE_RESTORE_PASSWORD")
	if f, _ := get("MOORAGE_RESTORE_PASSWORD_FILE"); f != "" {
		if c.RestorePassword != "" {
			errs = append(errs, "set MOORAGE_RESTORE_PASSWORD or MOORAGE_RESTORE_PASSWORD_FILE, not both")
		} else if checkFS {
			b, err := os.ReadFile(f)
			if err != nil {
				errs = append(errs, fmt.Sprintf("MOORAGE_RESTORE_PASSWORD_FILE: %v", err))
			} else {
				c.RestorePassword = strings.TrimRight(string(b), "\r\n")
			}
		}
	}

	c.Env = map[string]string{}
	if checkFS {
		for _, kv := range os.Environ() {
			if k, v, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, "MOORAGE_") {
				c.Env[k] = cleanEnv(v)
			}
		}
	}
	c.OIDC = oidcFromLookup(get, checkFS)
	c.Proxy = proxyFromLookup(get)
	if c.Proxy.Err != "" {
		warns = append(warns, c.Proxy.Err+"; forward-auth is disabled")
	}

	if checkFS {
		for _, d := range []*string{&c.DataDir, &c.StacksDir} {
			abs, err := filepath.Abs(*d)
			if err != nil {
				errs = append(errs, err.Error())
				continue
			}
			*d = abs
			if err := os.MkdirAll(abs, 0o750); err != nil {
				errs = append(errs, fmt.Sprintf("create %s: %v", abs, err))
			}
		}
		c.TemplatesDir = envOr("MOORAGE_TEMPLATES_DIR", filepath.Join(c.DataDir, "templates"))
		if c.TemplatesDir, err = filepath.Abs(c.TemplatesDir); err != nil {
			errs = append(errs, fmt.Sprintf("MOORAGE_TEMPLATES_DIR: %v", err))
		}
		c.BackupsDir = filepath.Join(c.DataDir, "backups")
		// Subfolders Moorage owns are created at start, so an empty folder is the normal
		// state and nobody has to mkdir them by hand. MkdirAll is a no-op on a folder that
		// already exists, so one mounted read-only (:ro) never stops the start.
		for _, d := range []string{c.TemplatesDir, c.BackupsDir} {
			if err := ensureDir(d); err != nil {
				c.DirWarnings = append(c.DirWarnings, err.Error())
				warns = append(warns, err.Error())
			}
		}
		sock, _ := get("MOORAGE_SOCKET")
		switch {
		case strings.EqualFold(sock, "off"):
			c.SocketPath = ""
		case sock == "":
			c.SocketPath = filepath.Join(c.DataDir, "moorage.sock")
		default:
			if c.SocketPath, err = filepath.Abs(sock); err != nil {
				errs = append(errs, fmt.Sprintf("MOORAGE_SOCKET: %v", err))
			}
		}
		if wsock, ok := get("MOORAGE_WIDGET_SOCKET"); ok && strings.TrimSpace(wsock) != "" && !strings.EqualFold(strings.TrimSpace(wsock), "off") {
			if c.WidgetSocketPath, err = filepath.Abs(strings.TrimSpace(wsock)); err != nil {
				errs = append(errs, fmt.Sprintf("MOORAGE_WIDGET_SOCKET: %v", err))
			}
		}
	}
	return c, errs, warns
}

func validateListen(addr string) error {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(p)
	if err != nil || n <= 0 || n > 65535 {
		return fmt.Errorf("port %q must be 1–65535", p)
	}
	return nil
}

// ensureDir creates dir (0750) unless it already exists. The error says what to fix.
func ensureDir(dir string) error {
	if fi, err := os.Stat(dir); err == nil {
		if !fi.IsDir() {
			return fmt.Errorf("%s exists but is not a folder", dir)
		}
		return nil
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("could not create %s (%v): create it on the host or make its parent writable for Moorage's user", dir, err)
	}
	return nil
}

// MinMetricsToken is the shortest accepted MOORAGE_METRICS_TOKEN. The endpoint has no
// rate limit, so the token itself must be too long to guess.
const MinMetricsToken = 16

// metricsToken validates MOORAGE_METRICS_TOKEN. Empty means the endpoint is off.
func metricsToken(v string) (string, error) {
	if v == "" {
		return "", nil
	}
	if len(v) < MinMetricsToken {
		return "", fmt.Errorf("MOORAGE_METRICS_TOKEN must be at least %d characters", MinMetricsToken)
	}
	// It travels in an HTTP header: whitespace or control characters would never match
	// what Prometheus sends, so refuse them instead of failing every scrape.
	for _, r := range v {
		if r <= ' ' || r == 0x7f {
			return "", fmt.Errorf("MOORAGE_METRICS_TOKEN must not contain spaces or control characters")
		}
	}
	return v, nil
}

// oidcFromLookup reads MOORAGE_OIDC_*. Problems go to Err instead of failing the start.
func oidcFromLookup(get func(string) (string, bool), checkFS bool) OIDCConfig {
	envOr := func(k, def string) string {
		if v, ok := get(k); ok && v != "" {
			return v
		}
		return def
	}
	issuer, _ := get("MOORAGE_OIDC_ISSUER")
	clientID, _ := get("MOORAGE_OIDC_CLIENT_ID")
	secret, _ := get("MOORAGE_OIDC_CLIENT_SECRET")
	c := OIDCConfig{
		Issuer:       issuer,
		ClientID:     clientID,
		ClientSecret: secret,
		Scopes:       strings.Fields(envOr("MOORAGE_OIDC_SCOPES", "openid profile email groups")),
		GroupsClaim:  envOr("MOORAGE_OIDC_GROUPS_CLAIM", "groups"),
		Label:        envOr("MOORAGE_OIDC_LABEL", "Sign in with SSO"),
		LocalLogin:   true,
	}
	var errs []string
	if f, _ := get("MOORAGE_OIDC_CLIENT_SECRET_FILE"); f != "" {
		if c.ClientSecret != "" {
			errs = append(errs, "set MOORAGE_OIDC_CLIENT_SECRET or MOORAGE_OIDC_CLIENT_SECRET_FILE, not both")
		}
		if checkFS {
			b, err := os.ReadFile(f)
			if err != nil {
				errs = append(errs, fmt.Sprintf("MOORAGE_OIDC_CLIENT_SECRET_FILE: %v", err))
			}
			c.ClientSecret = strings.TrimSpace(string(b))
		}
	}
	if !slices.Contains(c.Scopes, "openid") {
		c.Scopes = append([]string{"openid"}, c.Scopes...)
	}
	var err error
	if c.Roles, err = roleMappingLookup("MOORAGE_OIDC", get); err != nil {
		errs = append(errs, err.Error())
	}
	if v, _ := get("MOORAGE_OIDC_LOCAL_LOGIN"); v != "" {
		if b, ok := parseBool(v); ok {
			c.LocalLogin = b
		} else {
			c.LocalLogin = true // the safe reading of a typo: keep the password form
			errs = append(errs, fmt.Sprintf("MOORAGE_OIDC_LOCAL_LOGIN: invalid boolean %q", v))
		}
	}
	c.Err = strings.Join(errs, "; ")
	return c
}

// proxyFromLookup reads the forward-auth settings. Problems go to Err and disable forward-auth.
func proxyFromLookup(get func(string) (string, bool)) ProxyConfig {
	var c ProxyConfig
	rawTrusted, _ := get("MOORAGE_TRUSTED_PROXIES")
	for _, f := range strings.FieldsFunc(rawTrusted, func(r rune) bool { return r == ',' || r == ' ' }) {
		p, err := parsePrefix(f)
		if err != nil {
			return ProxyConfig{Err: fmt.Sprintf("MOORAGE_TRUSTED_PROXIES: %q is not an IP address or CIDR range", f)}
		}
		c.Trusted = append(c.Trusted, p)
	}
	c.UserHeader, _ = get("MOORAGE_PROXY_USER_HEADER")
	c.GroupsHeader, _ = get("MOORAGE_PROXY_GROUPS_HEADER")
	var err error
	if c.Roles, err = roleMappingLookup("MOORAGE_PROXY", get); err != nil {
		return ProxyConfig{Err: err.Error()}
	}
	if len(c.Trusted) > 0 && c.UserHeader == "" {
		return ProxyConfig{Err: "MOORAGE_TRUSTED_PROXIES is set: also set MOORAGE_PROXY_USER_HEADER, for example Remote-User"}
	}
	return c
}

// parsePrefix accepts a CIDR range or a single address.
func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		return p.Masked(), err
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// roleMappingLookup reads <prefix>_ADMIN_GROUPS, _VIEWER_GROUPS and _DEFAULT_ROLE.
func roleMappingLookup(prefix string, get func(string) (string, bool)) (RoleMapping, error) {
	adm, _ := get(prefix + "_ADMIN_GROUPS")
	vwr, _ := get(prefix + "_VIEWER_GROUPS")
	def, _ := get(prefix + "_DEFAULT_ROLE")
	if def == "" {
		def = "none"
	} else {
		def = strings.ToLower(def)
	}
	m := RoleMapping{
		AdminGroups:  splitList(adm),
		ViewerGroups: splitList(vwr),
		DefaultRole:  def,
	}
	if m.DefaultRole != "none" && m.DefaultRole != "viewer" {
		bad := m.DefaultRole
		m.DefaultRole = "none"
		return m, fmt.Errorf("%s_DEFAULT_ROLE must be none or viewer, not %q", prefix, bad)
	}
	return m, nil
}

func splitList(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func computeLockReasons(c Config, rawRO, rawExt, rawTerm, rawHostTerm, rawExec, rawSelfUpd bool, isSet func(string) bool) map[string]string {
	r := map[string]string{}
	offReason := func(env string) string {
		if isSet(env) {
			return "false"
		}
		return "unset"
	}
	switch {
	case c.Demo:
		r["readOnly"] = "demo"
	case rawRO:
		r["readOnly"] = "enabled"
	default:
		r["readOnly"] = offReason("MOORAGE_READ_ONLY")
	}
	if c.Demo {
		for _, k := range []string{"manageExternal", "terminal", "hostTerminal", "exec", "selfUpdate"} {
			r[k] = "demo"
		}
		return r
	}
	if c.ReadOnly {
		for _, k := range []string{"manageExternal", "terminal", "hostTerminal", "exec"} {
			r[k] = "read_only"
		}
	} else {
		if rawExt {
			r["manageExternal"] = "enabled"
		} else {
			r["manageExternal"] = offReason("MOORAGE_MANAGE_EXTERNAL")
		}
		if rawTerm {
			r["terminal"] = "enabled"
		} else {
			r["terminal"] = offReason("MOORAGE_TERMINAL")
		}
		if rawHostTerm {
			r["hostTerminal"] = "enabled"
		} else {
			r["hostTerminal"] = offReason("MOORAGE_HOST_TERMINAL")
		}
		switch {
		case rawExec:
			r["exec"] = "enabled"
		case rawTerm:
			r["exec"] = "via_terminal"
		default:
			r["exec"] = offReason("MOORAGE_EXEC")
		}
	}
	switch {
	case rawSelfUpd && isSet("MOORAGE_SELF_UPDATE"):
		r["selfUpdate"] = "enabled"
	case rawSelfUpd:
		r["selfUpdate"] = "default"
	default:
		r["selfUpdate"] = "false"
	}
	return r
}
