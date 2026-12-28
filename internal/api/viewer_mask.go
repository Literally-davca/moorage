package api

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"moorage/internal/assistant"
	"moorage/internal/diagnose"
	"moorage/internal/engine"
	"moorage/internal/host"
)

// ---- viewer masking (Patch 9A) -------------------------------------------------------
//
// A viewer (any signed-in role that is not admin, including read/deploy API tokens
// chatting as a viewer) must never receive .env values, secret variables, the
// internal addresses of hosts or absolute paths on a host's disk through the API.
// Admin responses are unchanged: the
// editor keeps working on the real files, and every save endpoint stays admin-only,
// so a masked value can never be written back by a viewer.
//
// Masked values keep their keys ("KEY=********", the same mask the assistant and
// MCP already use) so the UI can show what exists without showing what it holds.

const viewerMask = "********"

// viewerReq reports whether the requester gets masked data. Anything that is not
// an admin fails closed.
func viewerReq(r *http.Request) bool { return currentUser(r).Role != "admin" }

// maskEnvAll hides every value of a .env text, secret or not, keeping the keys,
// blank lines and the export prefix. Comments and malformed lines are masked too:
// a secret typed into a comment is still a secret.
func maskEnvAll(env string) string {
	if env == "" {
		return env
	}
	lines := strings.Split(strings.ReplaceAll(env, "\r\n", "\n"), "\n")
	for i, line := range lines {
		t := strings.TrimSpace(line)
		switch {
		case t == "":
			lines[i] = ""
		case strings.HasPrefix(t, "#"):
			lines[i] = "# " + viewerMask
		default:
			export := ""
			rest := t
			if strings.HasPrefix(rest, "export ") {
				export, rest = "export ", strings.TrimSpace(rest[len("export "):])
			}
			if k, v, ok := strings.Cut(rest, "="); ok && strings.TrimSpace(k) != "" {
				if strings.TrimSpace(v) == "" {
					lines[i] = export + strings.TrimSpace(k) + "="
				} else {
					lines[i] = export + strings.TrimSpace(k) + "=" + viewerMask
				}
			} else if envKeyRe.MatchString(rest) {
				lines[i] = export + rest // a bare key passes the host value through; no value here
			} else {
				lines[i] = viewerMask
			}
		}
	}
	return strings.Join(lines, "\n")
}

var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// interpolationOnly reports whether a compose value is only variable references
// (${VAR}, $VAR, ${VAR:-default} with a non-secret default handled elsewhere), so
// it carries no literal value to hide.
func interpolationOnly(v string) bool {
	v = strings.Trim(strings.TrimSpace(v), `"'`)
	if v == "" {
		return true
	}
	rest := interpRe.ReplaceAllString(v, "")
	return strings.TrimSpace(rest) == ""
}

var interpRe = regexp.MustCompile(`\$\{[^}]*\}|\$[A-Za-z_][A-Za-z0-9_]*`)

// interpDefaultRe matches ${VAR:-default} and friends.
var interpDefaultRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(:?[-?+])([^}]*)\}`)

// maskInterpDefaults hides the default of a secret-named variable reference:
// ${DB_PASSWORD:-hunter2} must not hand the fallback to a viewer.
func maskInterpDefaults(text string) string {
	return interpDefaultRe.ReplaceAllStringFunc(text, func(m string) string {
		sm := interpDefaultRe.FindStringSubmatch(m)
		if secretEnvNameRe.MatchString(sm[1]) && sm[3] != "" {
			return "${" + sm[1] + sm[2] + viewerMask + "}"
		}
		return m
	})
}

type envPair struct{ key, value string }

// composeEnvPairs collects the literal environment values of a compose file
// (mapping, sequence and flow forms), for masking them wherever else they appear.
func composeEnvPairs(compose string) []envPair {
	var out []envPair
	scanComposeBlocks(compose, func(kind, key, value string) {
		if kind == "environment" {
			out = append(out, envPair{key, strings.Trim(strings.TrimSpace(value), `"'`)})
		}
	})
	return out
}

// scanComposeBlocks walks the environment/args/labels blocks of a compose file
// line by line and reports each entry. It is a text scan, not a YAML parse: the
// file a viewer sees must stay recognisable, and a broken file must still mask.
func scanComposeBlocks(compose string, fn func(kind, key, value string)) {
	lines := strings.Split(strings.ReplaceAll(compose, "\r\n", "\n"), "\n")
	blockKind, blockIndent := "", -1
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if m := blockKeyRe.FindStringSubmatch(line); m != nil {
			kind, rest := m[2], strings.TrimSpace(m[3])
			if strings.HasPrefix(rest, "[") || strings.HasPrefix(rest, "{") {
				for _, p := range flowPairs(rest) {
					fn(kind, p.key, p.value)
				}
				blockKind, blockIndent = "", -1
				continue
			}
			if rest == "" || strings.HasPrefix(rest, "#") {
				blockKind, blockIndent = kind, indent
				continue
			}
		}
		if blockKind == "" || trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// A sequence item may sit at the same indent as its key.
		if indent < blockIndent || (indent == blockIndent && !strings.HasPrefix(trimmed, "-")) {
			blockKind, blockIndent = "", -1
			continue
		}
		if k, v, ok := blockEntry(trimmed); ok {
			fn(blockKind, k, v)
		}
	}
}

var blockKeyRe = regexp.MustCompile(`^(\s*)(?:-\s+)?(environment|args|labels)\s*:\s*(.*)$`)

// blockEntry reads one entry of an environment/args/labels block in any of the
// compose shapes: "- KEY=value", "- KEY", "KEY: value", "KEY:".
func blockEntry(trimmed string) (string, string, bool) {
	s := strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))
	if s == trimmed && strings.HasPrefix(trimmed, "-") {
		return "", "", false
	}
	if k, v, ok := strings.Cut(s, "="); ok && envKeyRe.MatchString(strings.TrimSpace(k)) {
		return strings.TrimSpace(k), strings.TrimSpace(v), true
	}
	if m := mappingEntryRe.FindStringSubmatch(s); m != nil {
		return m[1], strings.TrimSpace(m[2]), true
	}
	if envKeyRe.MatchString(s) {
		return s, "", true
	}
	return "", "", false
}

var mappingEntryRe = regexp.MustCompile(`^["']?([A-Za-z_][A-Za-z0-9_.-]*)["']?\s*:\s*(.*)$`)

// flowPairs reads [A=1, B=2] and {A: 1, B: "2"} flow collections.
func flowPairs(rest string) []envPair {
	inner := strings.TrimSpace(rest)
	inner = strings.TrimPrefix(inner, "[")
	inner = strings.TrimPrefix(inner, "{")
	inner = strings.TrimSuffix(inner, "]")
	inner = strings.TrimSuffix(inner, "}")
	var out []envPair
	for _, item := range splitFlow(inner) {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if k, v, ok := strings.Cut(item, "="); ok && envKeyRe.MatchString(strings.TrimSpace(k)) {
			out = append(out, envPair{strings.TrimSpace(k), strings.TrimSpace(v)})
		} else if m := mappingEntryRe.FindStringSubmatch(item); m != nil {
			out = append(out, envPair{m[1], strings.TrimSpace(m[2])})
		} else if envKeyRe.MatchString(item) {
			out = append(out, envPair{item, ""})
		}
	}
	return out
}

func splitFlow(s string) []string {
	var out []string
	depth, quote, start := 0, byte(0), 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '[' || c == '{' || c == '(':
			depth++
		case c == ']' || c == '}' || c == ')':
			depth--
		case c == ',' && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// maskComposeForViewer hides the literal environment values of a compose file
// (every value, secret or not), secret-named values elsewhere (build args,
// labels, config keys), secret defaults in ${VAR:-…}, the secret values of the
// stack's .env wherever they appear literally, credential patterns and internal
// addresses. Pure ${VAR} references stay: they name a variable, not its value.
func maskComposeForViewer(compose, env string) string {
	if compose == "" {
		return compose
	}
	lines := strings.Split(strings.ReplaceAll(compose, "\r\n", "\n"), "\n")
	blockKind, blockIndent := "", -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if m := blockKeyRe.FindStringSubmatch(line); m != nil {
			kind, rest := m[2], strings.TrimSpace(m[3])
			if strings.HasPrefix(rest, "[") || strings.HasPrefix(rest, "{") {
				lines[i] = maskFlowLine(line, kind)
				blockKind, blockIndent = "", -1
				continue
			}
			if rest == "" || strings.HasPrefix(rest, "#") {
				blockKind, blockIndent = kind, indent
				continue
			}
		}
		if blockKind != "" && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			if indent < blockIndent || (indent == blockIndent && !strings.HasPrefix(trimmed, "-")) {
				blockKind, blockIndent = "", -1
			} else {
				lines[i] = maskBlockEntryLine(line, blockKind)
				continue
			}
		}
		lines[i] = maskSecretMappingLine(line)
	}
	out := strings.Join(lines, "\n")
	out = maskInterpDefaults(out)
	out = maskKnownSecrets(out, secretValuesOf(env, compose))
	out = extraSecretPatternRe.ReplaceAllString(out, "${1}"+viewerMask)
	return maskPathsInText(maskInternalAddrsInText(assistant.MaskSecretPatterns(out)))
}

// maskBlockEntryLine masks one entry line of an environment/args/labels block.
// Environment values always go; args/labels only when the key looks secret.
func maskBlockEntryLine(line, kind string) string {
	trimmed := strings.TrimSpace(line)
	key, value, ok := blockEntry(trimmed)
	if !ok {
		// A nested or malformed line inside the block (a wrapped value, a
		// continuation): hide its content rather than guess.
		if kind == "environment" {
			return line[:len(line)-len(strings.TrimLeft(line, " \t"))] + viewerMask
		}
		return line
	}
	if value == "" || interpolationOnly(value) {
		return line
	}
	if kind != "environment" && !secretEnv(key, strings.Trim(value, `"'`)) {
		return line
	}
	// Keep the shape: "- KEY=…" stays a sequence entry, "KEY: …" a mapping.
	if strings.Contains(trimmed, "=") && !mappingEntryRe.MatchString(strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))) {
		return replaceAfter(line, "=", viewerMask)
	}
	return replaceAfter(line, ":", " "+viewerMask)
}

// maskFlowLine masks the values of a flow environment/args/labels collection.
func maskFlowLine(line, kind string) string {
	open := strings.IndexAny(line, "[{")
	if open < 0 {
		return line
	}
	head, rest := line[:open+1], line[open+1:]
	closeCh := "]"
	if line[open] == '{' {
		closeCh = "}"
	}
	tail := ""
	if idx := strings.LastIndex(rest, closeCh); idx >= 0 {
		tail, rest = rest[idx:], rest[:idx]
	}
	items := splitFlow(rest)
	for i, item := range items {
		t := strings.TrimSpace(item)
		lead := item[:len(item)-len(strings.TrimLeft(item, " \t"))]
		if k, v, ok := strings.Cut(t, "="); ok && envKeyRe.MatchString(strings.TrimSpace(k)) {
			if strings.TrimSpace(v) != "" && !interpolationOnly(v) && (kind == "environment" || secretEnv(strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`))) {
				items[i] = lead + strings.TrimSpace(k) + "=" + viewerMask
			}
		} else if m := mappingEntryRe.FindStringSubmatch(t); m != nil {
			if strings.TrimSpace(m[2]) != "" && !interpolationOnly(m[2]) && (kind == "environment" || secretEnv(m[1], strings.Trim(strings.TrimSpace(m[2]), `"'`))) {
				items[i] = lead + m[1] + ": " + viewerMask
			}
		}
	}
	return head + strings.Join(items, ",") + tail
}

// maskSecretMappingLine hides "password: …" style values anywhere in the file.
func maskSecretMappingLine(line string) string {
	m := secretMappingRe.FindStringSubmatch(line)
	if m == nil || interpolationOnly(m[2]) {
		return line
	}
	return m[1] + viewerMask
}

var secretMappingRe = regexp.MustCompile(`(?i)^(\s*(?:-\s+)?["']?[A-Za-z0-9_.-]*(?:password|passwd|secret|token|api[_-]?key|credential|private[_-]?key)[A-Za-z0-9_.-]*["']?\s*:\s*)(\S.*)$`)

// replaceAfter swaps everything after the first sep for repl, keeping the prefix.
func replaceAfter(line, sep, repl string) string {
	idx := strings.Index(line, sep)
	if idx < 0 {
		return line
	}
	return line[:idx+len(sep)] + repl
}

// secretValuesOf lists the values that must not appear literally in viewer text:
// the secret-classified .env values and the secret-classified literal
// environment values of the compose file, longest first.
func secretValuesOf(env, compose string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(k, v string) {
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if len(v) >= 4 && !seen[v] && secretEnv(k, v) && !interpolationOnly(v) {
			seen[v] = true
			out = append(out, v)
		}
	}
	envPairs(env, add)
	for _, p := range composeEnvPairs(compose) {
		add(p.key, p.value)
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

func maskKnownSecrets(text string, values []string) string {
	for _, v := range values {
		text = strings.ReplaceAll(text, v, viewerMask)
	}
	return text
}

// ---- internal addresses ---------------------------------------------------------------

// internalIP reports whether an address belongs to a private/internal network:
// RFC1918, loopback, link-local, ULA and the CGNAT range Tailscale uses.
func internalIP(ip netip.Addr) bool {
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip.Is4() {
		b := ip.As4()
		return b[0] == 100 && b[1] >= 64 && b[1] <= 127 // 100.64.0.0/10
	}
	return false
}

var internalSuffixes = []string{".localhost", ".local", ".lan", ".home", ".internal", ".intranet", ".corp", ".ts.net", ".home.arpa"}

// isInternalHost reports whether a bare host name or IP is an internal address:
// a private IP, localhost, an internal suffix, or a single-label name that only
// resolves inside the network.
func isInternalHost(h string) bool {
	h = strings.ToLower(strings.Trim(strings.TrimSpace(h), "[]"))
	if h == "" {
		return false
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		return internalIP(ip)
	}
	if h == "localhost" {
		return true
	}
	for _, suf := range internalSuffixes {
		if strings.HasSuffix(h, suf) {
			return true
		}
	}
	return !strings.Contains(h, ".")
}

// viewerURL returns the URL a viewer may see: "" for internal addresses and
// credential-carrying URLs lose their userinfo.
func viewerURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return raw // relative or unparsable: no address in it
	}
	if isInternalHost(u.Hostname()) {
		return ""
	}
	if u.User != nil {
		u.User = nil
		return u.String()
	}
	return raw
}

func filterViewerURLs(urls []string) []string {
	if urls == nil {
		return nil
	}
	out := make([]string, 0, len(urls))
	for _, u := range urls {
		if v := viewerURL(u); v != "" {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

var (
	ipv4InTextRe = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	ipv6InTextRe = regexp.MustCompile(`\b(?:[0-9a-fA-F]{0,4}:){2,7}[0-9a-fA-F]{0,4}\b`)
	hostInTextRe = regexp.MustCompile(`(?i)\b[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*\.(?:local|lan|home|internal|intranet|corp|ts\.net|home\.arpa)\b`)
)

// maskInternalAddrsInText hides private-network addresses inside free text (log
// lines, compose extra_hosts, problem evidence). Loopback and 0.0.0.0 stay:
// they name no host. Public addresses stay too.
func maskInternalAddrsInText(text string) string {
	text = ipv4InTextRe.ReplaceAllStringFunc(text, func(m string) string {
		ip, err := netip.ParseAddr(m)
		if err == nil && internalIP(ip) && !ip.IsLoopback() && !ip.IsUnspecified() {
			return viewerMask
		}
		return m
	})
	text = ipv6InTextRe.ReplaceAllStringFunc(text, func(m string) string {
		ip, err := netip.ParseAddr(m)
		if err == nil && internalIP(ip) && !ip.IsLoopback() && !ip.IsUnspecified() {
			return viewerMask
		}
		return m
	})
	return hostInTextRe.ReplaceAllString(text, viewerMask)
}

// maskAddressField hides one configured host address value.
func maskAddressField(s string) string {
	if strings.TrimSpace(s) == "" {
		return s
	}
	return viewerMask
}

func maskHostAddressList(list []engine.HostAddress) []engine.HostAddress {
	if list == nil {
		return nil
	}
	out := make([]engine.HostAddress, len(list))
	for i, a := range list {
		if a.Address != "" {
			a.Label = strings.ReplaceAll(a.Label, a.Address, viewerMask)
			a.Address = viewerMask
		}
		out[i] = a
	}
	return out
}

func maskHostEntryForViewer(e *host.Entry) {
	e.HostIP = maskAddressField(e.HostIP)
	e.BaseDomain = maskAddressField(e.BaseDomain)
	e.Hostname = maskAddressField(e.Hostname)
	e.WatchdogAddr = maskAddressField(e.WatchdogAddr)
	e.Addresses = maskHostAddressList(e.Addresses)
	e.DetectedAddresses = maskHostAddressList(e.DetectedAddresses)
	maskHostEntryPaths(e)
}

// maskHostEntryPaths hides the disk paths of a host entry: the stacks folders
// and Moorage's own data folder on that host.
func maskHostEntryPaths(e *host.Entry) {
	e.StacksDirs, e.StacksDir, e.DefaultStacksDir = maskStacksDirFields(e.StacksDirs, e.StacksDir, e.DefaultStacksDir)
	e.DataHostPath = maskHostPath(e.DataHostPath)
}

func maskHostInfoForViewer(info *engine.HostInfo) {
	info.HostIP = maskAddressField(info.HostIP)
	info.BaseDomain = maskAddressField(info.BaseDomain)
	info.Addresses = maskHostAddressList(info.Addresses)
	if info.Error != "" {
		info.Error = maskViewerText(info.Error, nil)
	}
	maskHostInfoPaths(info)
}

// maskHostInfoPaths hides the disk paths of a host info: the stacks folders,
// the data folder, mount mismatches and the disk list (path and the label that
// repeats it).
func maskHostInfoPaths(info *engine.HostInfo) {
	info.StacksDirs, info.StacksDir, _ = maskStacksDirFields(info.StacksDirs, info.StacksDir, "")
	info.DataHostPath = maskHostPath(info.DataHostPath)
	if info.MountMismatches != nil {
		mm := append([]engine.MountMismatch(nil), info.MountMismatches...)
		for i := range mm {
			mm[i].Source = maskHostPath(mm[i].Source)
			mm[i].Destination = maskHostPath(mm[i].Destination)
		}
		info.MountMismatches = mm
	}
	if info.Resources != nil && info.Resources.Disks != nil {
		disks := append([]engine.DiskUse(nil), info.Resources.Disks...)
		for i := range disks {
			disks[i].Path = maskHostPath(disks[i].Path)
			disks[i].Label = maskPathsInText(disks[i].Label)
		}
		res := *info.Resources
		res.Disks = disks
		info.Resources = &res
	}
}

// maskPortString hides the bind address of a published port ("192.168.1.10:8080:80/tcp"
// becomes "********:8080:80/tcp"); loopback binds name no host and stay.
func maskPortString(s string) string {
	b, ok := engine.ParsePortString(s)
	if !ok || b.IP == "" {
		return s
	}
	ip, err := netip.ParseAddr(strings.Trim(b.IP, "[]"))
	if err != nil || !internalIP(ip) || ip.IsLoopback() || ip.IsUnspecified() {
		return s
	}
	if strings.HasPrefix(s, "[") {
		return "[" + viewerMask + "]" + s[strings.Index(s, "]")+1:]
	}
	return viewerMask + s[len(b.IP):]
}

func maskSummaryForViewer(sm *engine.StackSummary) {
	sm.Location = maskStackLocation(sm.Location)
	sm.URLs = filterViewerURLs(sm.URLs)
	sm.ProxyURLs = filterViewerURLs(sm.ProxyURLs)
	sm.AltURLs = nil // every alternative is a host address
	if sm.CoolifyURL != "" {
		sm.CoolifyURL = viewerURL(sm.CoolifyURL)
	}
}

// maskImageRef hides an internal registry address in an image reference
// ("192.168.1.10:5000/app:1" -> "********/app:1"); public registries stay.
func maskImageRef(ref string) string {
	hostPart, rest, ok := strings.Cut(ref, "/")
	if !ok {
		return ref
	}
	h := hostPart
	if i := strings.LastIndex(h, ":"); i > 0 && !strings.HasPrefix(h, "[") {
		h = h[:i]
	}
	if isInternalHost(h) {
		return viewerMask + "/" + rest
	}
	return ref
}

func maskContainerForViewer(c *engine.Container) {
	c.Image = maskImageRef(c.Image)
	c.URLs = filterViewerURLs(c.URLs)
	c.ProxyURLs = filterViewerURLs(c.ProxyURLs)
	c.AltURLs = nil
	for i := range c.Ports {
		c.Ports[i] = maskPortString(c.Ports[i])
	}
}

// maskStackForViewer masks a stack detail in place. Call it after link
// decoration, which still needs the real files to build the links.
func maskStackForViewer(st *engine.Stack) {
	env := st.Env
	st.ComposeFile = maskStackLocation(st.ComposeFile) // a bare file name stays; a path keeps only its last part
	st.Compose = maskComposeForViewer(st.Compose, env)
	st.Env = maskEnvAll(env)
	maskSummaryForViewer(&st.StackSummary)
	for i := range st.Containers {
		maskContainerForViewer(&st.Containers[i])
	}
	if st.SelfResult != nil {
		r := *st.SelfResult
		r.Message = maskViewerText(r.Message, nil)
		r.Reason = maskViewerText(r.Reason, nil)
		for i := range r.Checked {
			r.Checked[i] = maskViewerText(r.Checked[i], nil)
		}
		st.SelfResult = &r
	}
}

func maskServiceLinksForViewer(links []serviceLink) {
	for i := range links {
		links[i].URL = viewerURL(links[i].URL)
		links[i].Alternatives = nil
		for j := range links[i].Ports {
			links[i].Ports[j] = maskPortString(links[i].Ports[j])
		}
		if links[i].Note != "" {
			links[i].Note = maskViewerText(links[i].Note, nil)
		}
	}
}

// maskVersionDetailForViewer masks a history version: file contents and every
// diff line, so an old .env or compose secret stays hidden too.
func maskVersionDetailForViewer(v *engine.VersionDetail) {
	env := ""
	for name, content := range v.Content {
		if isEnvFileName(name) {
			env = content
		}
	}
	compose := ""
	for name, content := range v.Content {
		if isComposeFileName(name) {
			compose = content
		}
	}
	for name, content := range v.Content {
		switch {
		case isEnvFileName(name):
			v.Content[name] = maskEnvAll(content)
		case isComposeFileName(name):
			v.Content[name] = maskComposeForViewer(content, env)
		default:
			v.Content[name] = maskViewerText(content, secretValuesOf(env, compose))
		}
	}
	for i := range v.Diff {
		for j := range v.Diff[i].Hunks {
			for k := range v.Diff[i].Hunks[j].Lines {
				line := &v.Diff[i].Hunks[j].Lines[k]
				switch {
				case isEnvFileName(v.Diff[i].Name):
					line.Text = maskEnvAll(line.Text)
				case isComposeFileName(v.Diff[i].Name):
					line.Text = maskComposeForViewer(line.Text, env)
				default:
					line.Text = maskViewerText(line.Text, secretValuesOf(env, compose))
				}
			}
		}
	}
}

func isEnvFileName(name string) bool {
	base := name[strings.LastIndex(name, "/")+1:]
	return base == ".env" || strings.HasPrefix(base, ".env.")
}

func isComposeFileName(name string) bool {
	base := strings.ToLower(name[strings.LastIndex(name, "/")+1:])
	return strings.Contains(base, "compose") && (strings.HasSuffix(base, ".yaml") || strings.HasSuffix(base, ".yml"))
}

// ---- host disk paths ------------------------------------------------------------------
//
// Absolute paths name the host's disk layout (where stacks, data and bind mounts
// live), so a viewer never receives them: dedicated path fields become the mask,
// a stack's location keeps only its folder name (what the UI shows anyway), and
// absolute paths inside free text (compose bind mounts, log lines, errors) are
// masked in place. Relative paths stay: "./data" names no host. Every save
// endpoint for these fields is admin-only, so a masked value can't be written
// back by a viewer.

// isAbsHostPath reports whether s is an absolute path on a host: unix, home
// relative, a Windows drive or UNC share, or a file:// URL.
func isAbsHostPath(s string) bool {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return false
	case strings.HasPrefix(s, "/"), strings.HasPrefix(s, `\\`):
		return true
	case strings.HasPrefix(s, "~/"):
		return true
	case strings.HasPrefix(s, "~") && strings.Contains(s, "/"):
		return true // ~user/…
	case len(s) >= 2 && s[1] == ':' && isDriveLetter(s[0]):
		return true // C:\… or C:/… (drive-relative C:… too: still a host path)
	case strings.HasPrefix(strings.ToLower(s), "file://"):
		return true
	}
	return false
}

func isDriveLetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// maskHostPath hides one dedicated path field. Empty and relative values stay.
func maskHostPath(s string) string {
	if isAbsHostPath(s) {
		return viewerMask
	}
	return s
}

// maskStackLocation reduces an absolute stack folder to its last part, so the
// UI still shows which folder the stack is without showing where it sits.
// Relative values (already just a name) and empty stay.
func maskStackLocation(s string) string {
	if !isAbsHostPath(s) {
		return s
	}
	t := strings.TrimRight(strings.TrimSpace(s), `/\`)
	if i := strings.LastIndexAny(t, `/\`); i >= 0 {
		t = t[i+1:]
	}
	if t == "" || strings.Contains(t, ":") {
		return viewerMask
	}
	return t
}

// maskStacksDirFields masks a stacks-folder list plus the primary/default
// fields that repeat one of its entries. Masked entries stay distinct
// ("********", "******** (2)", …) because the UI uses the path as the select
// value and list key; the primary/default fields get the same masked value as
// their entry, so the selection still matches. The input slice is not mutated.
func maskStacksDirFields(dirs []engine.StacksDirEntry, primary, def string) ([]engine.StacksDirEntry, string, string) {
	masked := map[string]string{}
	used := map[string]bool{}
	mask := func(p string) string {
		if !isAbsHostPath(p) {
			return p
		}
		if m, ok := masked[p]; ok {
			return m
		}
		m := viewerMask
		for n := 2; used[m]; n++ {
			m = fmt.Sprintf("%s (%d)", viewerMask, n)
		}
		used[m] = true
		masked[p] = m
		return m
	}
	var out []engine.StacksDirEntry
	if dirs != nil {
		out = make([]engine.StacksDirEntry, len(dirs))
		for i, d := range dirs {
			d.Path = mask(d.Path)
			out[i] = d
		}
	}
	return out, mask(primary), mask(def)
}

var (
	// file:///srv/data, file://host/share
	fileURLInTextRe = regexp.MustCompile(`(?i)file://[^\s"']*`)
	// //server/share/path (UNC in unix spelling); the restricted prefix keeps
	// https://… URLs intact, their // follows a colon.
	uncSlashInTextRe = regexp.MustCompile(`(^|[\s"'(=\[,;` + "`" + `])(//[A-Za-z0-9._~%+=,@-]+(?:/[A-Za-z0-9._~%+=,@-]+)+)`)
	// C:\stacks\app, C:/stacks/app, \\server\share\app; stops at a colon so a
	// compose bind "C:\data:/data" masks only the host side here.
	windowsPathInTextRe = regexp.MustCompile(`(?i)(^|[\s"'(=:\[,;` + "`" + `])((?:[a-z]:[\\/]|\\\\)(?:[^\s"':\\]+[\\/])*[^\s"':\\]*)`)
	// ~/stacks/app, ~david/stacks/app; stops at a colon (bind mounts).
	homePathInTextRe = regexp.MustCompile(`(^|[\s"'(=:\[,;` + "`" + `])(~[A-Za-z0-9_.-]*(?:/[^\s"':]+)+)`)
	// /srv/stacks/app (two or more segments), or a single segment in value
	// position (/data:/data, "/data", path=/data). The prefix requirement
	// keeps URLs (the path follows a host name), dates and fractions intact.
	unixPathInTextRe = regexp.MustCompile(`(^|[\s"'(=:\[,;` + "`" + `}])(/(?:[A-Za-z0-9._~%+=,@-]+/)+[A-Za-z0-9._~%+=,@-]*|/[A-Za-z0-9._~%+=,@-]{2,}(?::|["')\],;]|$))`)
)

// maskPathsInText hides absolute host paths inside free text. Container paths
// in a log line are indistinguishable from host paths and go too; relative
// paths, public URLs and image references stay.
func maskPathsInText(text string) string {
	if !strings.ContainsAny(text, `/\~`) {
		return text
	}
	text = fileURLInTextRe.ReplaceAllString(text, viewerMask)
	text = uncSlashInTextRe.ReplaceAllString(text, "${1}"+viewerMask)
	text = windowsPathInTextRe.ReplaceAllString(text, "${1}"+viewerMask)
	text = homePathInTextRe.ReplaceAllString(text, "${1}"+viewerMask)
	return unixPathInTextRe.ReplaceAllStringFunc(text, func(m string) string {
		sm := unixPathInTextRe.FindStringSubmatch(m)
		path, suffix := sm[2], ""
		// The single-segment form consumes its terminator (":" of a bind
		// mount, a closing quote/bracket); keep it.
		if last := path[len(path)-1]; strings.ContainsRune(`:"')\],;`, rune(last)) {
			suffix = path[len(path)-1:]
		}
		return sm[1] + viewerMask + suffix
	})
}

// ---- free text (logs, evidence, errors) ----------------------------------------------

// maskViewerText hides secret patterns, known secret values, internal
// addresses and absolute host paths in free text a viewer receives.
func maskViewerText(text string, secretValues []string) string {
	text = maskKnownSecrets(text, secretValues)
	text = assistant.MaskSecretPatterns(text)
	text = extraSecretPatternRe.ReplaceAllString(text, "${1}"+viewerMask)
	return maskPathsInText(maskInternalAddrsInText(text))
}

var extraSecretPatternRe = regexp.MustCompile("(?i)(--?(?:password|passwd|secret|token|api[-_]?key|auth(?:orization)?)(?:[= ]+|[\"']\\s*,\\s*[\"']))[^\\s\"',\\]]+")

// viewerTextMasker masks log-like text with the secret values of the stacks in
// scope. Built once per request; masking itself is per line.
type viewerTextMasker struct{ values []string }

func (m *viewerTextMasker) mask(text string) string {
	if m == nil {
		return text
	}
	return maskViewerText(text, m.values)
}

// logMaskerFor builds the masker for a log request: the named stack's secrets,
// or every stack's when the request is host-wide, plus shared secret variables.
// It never fails the request: on any error the pattern/address masking remains.
func (s *Server) logMaskerFor(ctx context.Context, h host.Host, hostID, stack string) *viewerTextMasker {
	seen := map[string]bool{}
	var values []string
	add := func(vs []string) {
		for _, v := range vs {
			if !seen[v] {
				seen[v] = true
				values = append(values, v)
			}
		}
	}
	if h != nil && stack != "" {
		if st, err := h.GetStack(ctx, stack); err == nil {
			add(secretValuesOf(st.Env, st.Compose))
		}
	} else if h != nil {
		if list, err := h.ListStacks(ctx); err == nil {
			for i, sm := range list {
				if i >= 200 {
					break
				}
				if st, err := h.GetStack(ctx, sm.Name); err == nil {
					add(secretValuesOf(st.Env, st.Compose))
				}
			}
		}
	}
	for _, v := range s.resolvedSharedMap(ctx, hostID) {
		if v.Secret && len(v.Value) >= 4 {
			add([]string{v.Value})
		}
	}
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	return &viewerTextMasker{values: values}
}

// maskProblemsForViewer masks problem titles, details and log evidence in place.
func maskProblemsForViewer(ps []diagnose.Problem, values []string) {
	for i := range ps {
		ps[i].Title = maskViewerText(ps[i].Title, values)
		ps[i].Detail = maskViewerText(ps[i].Detail, values)
		ps[i].Cause = maskViewerText(ps[i].Cause, values)
		for j := range ps[i].Evidence {
			ps[i].Evidence[j] = maskViewerText(ps[i].Evidence[j], values)
		}
		for j := range ps[i].Fixes {
			ps[i].Fixes[j].Label = maskViewerText(ps[i].Fixes[j].Label, values)
		}
	}
}

// ---- viewer error responses -----------------------------------------------------------
//
// Error messages are free text too: a Docker or filesystem error can name the
// host path it failed on ("bind source path does not exist: /srv/…"). Handlers
// write errors without knowing the role, so requireRole wraps a viewer's
// ResponseWriter: success responses (including streams and websocket upgrades)
// pass through untouched, an error body is buffered (errors are small JSON) and
// masked before it goes out. Admins get the raw writer, unchanged.

type viewerErrorWriter struct {
	http.ResponseWriter
	status  int
	buf     []byte
	flushed bool // buffered error already sent; later writes are masked per chunk
}

const viewerErrorBufMax = 64 << 10

func (w *viewerErrorWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	if status < 400 {
		w.ResponseWriter.WriteHeader(status)
	}
	// An error header is held until the masked body is ready.
}

func (w *viewerErrorWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.status < 400 {
		return w.ResponseWriter.Write(p)
	}
	if w.flushed {
		_, err := w.ResponseWriter.Write([]byte(maskViewerText(string(p), nil)))
		return len(p), err
	}
	w.buf = append(w.buf, p...)
	if len(w.buf) > viewerErrorBufMax {
		w.flush()
	}
	return len(p), nil
}

// flush sends the buffered error body, masked. Called by requireRole after
// the handler returns (and early if an error body grows past the cap).
func (w *viewerErrorWriter) flush() {
	if w.status < 400 || w.flushed {
		return
	}
	w.flushed = true
	w.Header().Del("Content-Length")
	w.ResponseWriter.WriteHeader(w.status)
	w.ResponseWriter.Write([]byte(maskViewerText(string(w.buf), nil))) //nolint:errcheck
	w.buf = nil
}

func (w *viewerErrorWriter) Flush() {
	if w.status >= 400 && !w.flushed {
		w.flush()
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *viewerErrorWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := w.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, fmt.Errorf("hijacking not supported")
}

func (w *viewerErrorWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// serveAsRole runs a handler, wrapping the writer for non-admin roles so error
// bodies get masked (see viewerErrorWriter).
func serveAsRole(h http.HandlerFunc, w http.ResponseWriter, r *http.Request, role string) {
	if role == "admin" {
		h(w, r)
		return
	}
	vw := &viewerErrorWriter{ResponseWriter: w}
	h(vw, r)
	vw.flush()
}
