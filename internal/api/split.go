package api

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"go.yaml.in/yaml/v4"

	"moorage/internal/engine"
)

// Splitting one or more services off a stack (service move). Everything here works on the
// compose and .env text only; the checks that need the host are in move.go.

type splitAdded struct {
	Service string `json:"service"`
	Reason  string `json:"reason"`
}

// splitHint is a host name or depends_on link that will cross the two hosts.
type splitHint struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Where     string `json:"where"`
	Port      int    `json:"port,omitempty"`
	Published string `json:"published,omitempty"` // host port the peer already publishes
	Address   string `json:"address,omitempty"`   // of the host the peer will run on
}

type splitResult struct {
	Services []string     `json:"services"` // picked plus coupled
	Added    []splitAdded `json:"added"`
	Hints    []splitHint  `json:"hints"`
	Compose  string       `json:"compose"` // the new stack
	Diff     string       `json:"diff"`    // what cleanup removes from the source

	Env      string   `json:"-"`
	Source   string   `json:"-"` // source compose without the services
	Blockers []string `json:"-"`
	Warnings []string `json:"-"`
	// which side needs the other one, for the cross-host dependency
	MovedNeedsRest, RestNeedsMoved bool `json:"-"`
}

var splitVarRe = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)`)

// stackServices lists the service names of a compose file (profiles included).
func stackServices(ctx context.Context, name, compose, env string) []string {
	proj, err := engine.LoadProject(ctx, name, splitDir(), compose, env)
	if err != nil {
		return []string{}
	}
	return sortedKeys(proj.AllServices())
}

func splitDir() string { return filepath.Join(os.TempDir(), "moorage-split") }

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func splitStack(ctx context.Context, name, compose, env string, pick []string) (splitResult, error) {
	r := splitResult{Services: []string{}, Added: []splitAdded{}, Hints: []splitHint{}}
	dir := splitDir()
	proj, err := engine.LoadProject(ctx, name, dir, compose, env)
	if err != nil {
		return r, fmt.Errorf("the compose file can't be read: %w", err)
	}
	all := proj.AllServices()
	moved := map[string]bool{}
	for _, s := range pick {
		if _, ok := all[s]; !ok {
			return r, fmt.Errorf("there is no service %q in this stack", s)
		}
		moved[s] = true
	}
	if len(moved) == 0 {
		return r, errors.New("pick a service")
	}

	// services that can't be apart from the picked ones come along
	for changed := true; changed; {
		changed = false
		for _, other := range sortedKeys(all) {
			if moved[other] {
				continue
			}
			for _, m := range sortedKeys(moved) {
				if why := coupled(all[other], all[m], dir); why != "" {
					moved[other], changed = true, true
					r.Added = append(r.Added, splitAdded{Service: other, Reason: why})
					break
				}
			}
		}
	}
	r.Services = sortedKeys(moved)
	if len(moved) == len(all) {
		r.Blockers = append(r.Blockers, "That is every service of the stack: move the whole stack instead.")
	}
	containerNames := map[string]string{}
	for n, s := range all {
		if s.ContainerName != "" {
			containerNames[s.ContainerName] = n
		}
	}
	for _, n := range sortedKeys(all) {
		s := all[n]
		for _, ref := range append([]string{s.NetworkMode, s.Pid, s.Ipc}, s.VolumesFrom...) {
			if c, ok := strings.CutPrefix(ref, "container:"); ok {
				c, _, _ = strings.Cut(c, ":")
				if moved[n] || moved[containerNames[c]] {
					r.Blockers = append(r.Blockers, fmt.Sprintf("%s is tied to the container %s, which can't span two hosts.", n, c))
				}
			}
		}
		if !moved[n] {
			continue
		}
		if s.Build != nil {
			r.Blockers = append(r.Blockers, n+" is built from files in the stack folder, which don't move.")
		}
		for _, v := range s.Volumes {
			if v.Type == types.VolumeTypeBind && filepath.Clean(v.Source) == filepath.Clean(dir) {
				r.Blockers = append(r.Blockers, n+" mounts the whole stack folder.")
			}
		}
		for _, f := range s.EnvFiles {
			if rel, err := filepath.Rel(dir, f.Path); err != nil || rel != ".env" {
				r.Warnings = append(r.Warnings, fmt.Sprintf("%s reads the env file %s, which isn't copied: add it on the target.", n, filepath.Base(f.Path)))
			}
		}
		for _, c := range s.Configs {
			if def, ok := proj.Configs[c.Source]; ok && def.File != "" {
				r.Warnings = append(r.Warnings, fmt.Sprintf("The config file for %q isn't copied: add it on the target.", c.Source))
			}
		}
		for _, c := range s.Secrets {
			if def, ok := proj.Secrets[c.Source]; ok && def.File != "" {
				r.Warnings = append(r.Warnings, fmt.Sprintf("The secret file for %q isn't copied: add it on the target.", c.Source))
			}
		}
		for _, v := range s.Volumes {
			if def, ok := proj.Volumes[v.Source]; ok && v.Type == types.VolumeTypeVolume && bool(def.External) {
				r.Warnings = append(r.Warnings, fmt.Sprintf("The external volume %q must already exist on the target.", v.Source))
			}
		}
	}

	r.hints(proj, all, moved, env)
	if err := r.rewrite(compose, proj, all, moved); err != nil {
		return r, err
	}
	r.Env = splitEnv(r.Compose, env)
	for _, n := range r.Services {
		for _, f := range all[n].EnvFiles {
			if rel, err := filepath.Rel(dir, f.Path); err == nil && rel == ".env" {
				r.Env = env
				r.Warnings = append(r.Warnings, n+" loads the whole .env (env_file), so all of it is copied.")
				return r, nil
			}
		}
	}
	return r, nil
}

// coupled says why a can't live on another host than b ("" = it can).
func coupled(a, b types.ServiceConfig, dir string) string {
	for _, pair := range [][2]types.ServiceConfig{{a, b}, {b, a}} {
		x, y := pair[0], pair[1]
		for what, ref := range map[string]string{"network": x.NetworkMode, "process namespace": x.Pid, "IPC namespace": x.Ipc} {
			if ref == "service:"+y.Name {
				return fmt.Sprintf("%s uses the %s of %s", x.Name, what, y.Name)
			}
		}
		for _, v := range x.VolumesFrom {
			if n, _, _ := strings.Cut(v, ":"); n == y.Name {
				return fmt.Sprintf("%s mounts the volumes of %s", x.Name, y.Name)
			}
		}
	}
	for _, v := range a.Volumes {
		inStack := false
		if v.Type == types.VolumeTypeBind {
			rel, err := filepath.Rel(dir, v.Source)
			inStack = err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
		}
		// folders outside the stack stay where they are, so sharing one couples nothing
		if v.Source == "" || (v.Type != types.VolumeTypeVolume && !inStack) {
			continue
		}
		for _, w := range b.Volumes {
			if w.Type == v.Type && w.Source == v.Source {
				what := v.Source
				if inStack {
					what, _ = filepath.Rel(dir, v.Source)
					what = "./" + filepath.ToSlash(what)
				}
				return fmt.Sprintf("shares %s with %s", what, b.Name)
			}
		}
	}
	return ""
}

// hints finds depends_on links and host names that will cross the two hosts.
func (r *splitResult) hints(proj *types.Project, all types.Services, moved map[string]bool, env string) {
	names := func(s types.ServiceConfig) []string {
		out := []string{s.Name}
		if s.ContainerName != "" {
			out = append(out, s.ContainerName)
		}
		for _, n := range s.Networks {
			if n != nil {
				out = append(out, n.Aliases...)
			}
		}
		return out
	}
	need := func(from string) {
		if moved[from] {
			r.MovedNeedsRest = true
		} else {
			r.RestNeedsMoved = true
		}
	}
	for _, from := range sortedKeys(all) {
		s := all[from]
		values := map[string]string{}
		for k, v := range s.Environment {
			if v != nil {
				values["environment "+k] = *v
			}
		}
		for k, v := range s.Labels {
			values["label "+k] = v
		}
		if len(s.Command) > 0 {
			values["command"] = strings.Join(s.Command, " ")
		}
		if len(s.Entrypoint) > 0 {
			values["entrypoint"] = strings.Join(s.Entrypoint, " ")
		}
		if len(s.EnvFiles) > 0 {
			for _, line := range strings.Split(env, "\n") {
				if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok && !strings.HasPrefix(k, "#") {
					values[".env "+k] = strings.Trim(v, `"'`)
				}
			}
		}
		for _, to := range sortedKeys(all) {
			if moved[from] == moved[to] {
				continue
			}
			peer := all[to]
			if _, ok := s.DependsOn[to]; ok {
				need(from)
			}
			for _, host := range names(peer) {
				re := regexp.MustCompile(`(?:^|//|@|=|\s|,|;)` + regexp.QuoteMeta(host) + `(?::(\d{1,5}))?(?:$|/|\s|,|;|\?)`)
				for _, where := range sortedKeys(values) {
					m := re.FindStringSubmatch(values[where])
					if m == nil {
						continue
					}
					need(from)
					h := splitHint{From: from, To: to, Where: where}
					h.Port, _ = strconv.Atoi(m[1])
					if h.Port == 0 && len(peer.Ports) > 0 {
						h.Port = int(peer.Ports[0].Target)
					}
					for _, p := range peer.Ports {
						if int(p.Target) == h.Port {
							h.Published = p.Published
						}
					}
					if !slices.ContainsFunc(r.Hints, func(x splitHint) bool { return x.From == from && x.To == to && x.Where == where }) {
						r.Hints = append(r.Hints, h)
					}
				}
			}
		}
	}
}

// rewrite builds the new stack's compose and the source compose without the services,
// editing the YAML tree so comments and order stay.
func (r *splitResult) rewrite(compose string, proj *types.Project, all types.Services, moved map[string]bool) error {
	parse := func() (*yaml.Node, *yaml.Node, error) {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(compose), &doc); err != nil {
			return nil, nil, err
		}
		if len(doc.Content) == 0 || mapValue(doc.Content[0], "services") == nil {
			return nil, nil, errors.New("the compose file has no services")
		}
		return &doc, doc.Content[0], nil
	}
	before, _, err := parse()
	if err != nil {
		return err
	}
	tdoc, target, err := parse()
	if err != nil {
		return err
	}
	sdoc, source, err := parse()
	if err != nil {
		return err
	}
	if mapValue(target, "include") != nil {
		r.Blockers = append(r.Blockers, "The compose file uses include, which can't be split automatically.")
	}
	deleteMapKey(target, "name") // the new stack is named by its folder

	for _, side := range []struct {
		root *yaml.Node
		keep bool // true: the moved services stay
	}{{target, true}, {source, false}} {
		services := mapValue(side.root, "services")
		for _, n := range sortedKeys(all) {
			if moved[n] != side.keep {
				deleteMapKey(services, n)
				continue
			}
			svc := mapValue(services, n)
			if svc == nil {
				continue
			}
			if ext := mapValue(svc, "extends"); ext != nil && side.keep {
				base := ext.Value
				if ext.Kind == yaml.MappingNode {
					if f := mapValue(ext, "file"); f != nil {
						r.Blockers = append(r.Blockers, n+" extends a service from another file.")
					}
					if b := mapValue(ext, "service"); b != nil {
						base = b.Value
					}
				}
				if !moved[base] {
					r.Blockers = append(r.Blockers, fmt.Sprintf("%s extends %s, which stays behind.", n, base))
				}
			}
			for _, key := range []string{"depends_on", "links"} {
				gone := dropServiceRefs(svc, key, func(ref string) bool { return all[ref].Name != "" && moved[ref] != side.keep })
				if side.keep {
					for _, g := range gone {
						r.Warnings = append(r.Warnings, fmt.Sprintf("%s: %s %s is removed (they will run on different hosts).", n, key, g))
					}
				}
			}
		}
	}

	// top-level definitions follow the services that use them
	uses := func(s types.ServiceConfig, section string) []string {
		var out []string
		switch section {
		case "volumes":
			for _, v := range s.Volumes {
				if v.Type == types.VolumeTypeVolume {
					out = append(out, v.Source)
				}
			}
		case "networks":
			for n := range s.Networks {
				out = append(out, n)
			}
		case "configs":
			for _, c := range s.Configs {
				out = append(out, c.Source)
			}
		case "secrets":
			for _, c := range s.Secrets {
				out = append(out, c.Source)
			}
		}
		return out
	}
	for _, section := range []string{"volumes", "networks", "configs", "secrets"} {
		inMoved, inRest := map[string]int{}, map[string]int{}
		for n, s := range all {
			for _, k := range uses(s, section) {
				if moved[n] {
					inMoved[k]++
				} else {
					inRest[k]++
				}
			}
		}
		if section == "networks" {
			for _, k := range sortedKeys(inMoved) {
				def := proj.Networks[k]
				switch {
				case def.Internal && inMoved[k] < 2:
					// nothing else is left to talk to on it
					for _, n := range sortedKeys(moved) {
						if svc := mapValue(mapValue(target, "services"), n); svc != nil {
							dropServiceRefs(svc, "networks", func(ref string) bool { return ref == k })
						}
					}
					delete(inMoved, k)
					r.Warnings = append(r.Warnings, fmt.Sprintf("The internal network %q can't reach the other host and is left out.", k))
				case bool(def.External):
					r.Warnings = append(r.Warnings, fmt.Sprintf("The external network %q must already exist on the target.", k))
				}
			}
		}
		filterSection(target, section, func(k string) bool { return inMoved[k] > 0 })
		filterSection(source, section, func(k string) bool { return inMoved[k] == 0 || inRest[k] > 0 })
	}

	for _, doc := range []*yaml.Node{tdoc, sdoc} {
		if a := danglingAlias(doc); a != "" {
			r.Blockers = append(r.Blockers, fmt.Sprintf("The services share the YAML anchor &%s, so the file can't be split automatically.", a))
			return nil
		}
	}
	r.Compose, r.Source = encodeYAML(tdoc), encodeYAML(sdoc)
	r.Diff = engine.UnifiedDiff(encodeYAML(before), r.Source, 3)
	return nil
}

// dropServiceRefs removes entries of a list or map key of a service, and the key itself
// when nothing is left. It returns what it removed.
func dropServiceRefs(svc *yaml.Node, key string, drop func(string) bool) []string {
	n := mapValue(svc, key)
	if n == nil {
		return nil
	}
	var gone []string
	var kept []*yaml.Node
	switch n.Kind {
	case yaml.SequenceNode:
		for _, item := range n.Content {
			if ref, _, _ := strings.Cut(item.Value, ":"); drop(ref) {
				gone = append(gone, ref)
			} else {
				kept = append(kept, item)
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			if ref := n.Content[i].Value; drop(ref) {
				gone = append(gone, ref)
			} else {
				kept = append(kept, n.Content[i], n.Content[i+1])
			}
		}
	default:
		return nil
	}
	n.Content = kept
	if len(kept) == 0 {
		deleteMapKey(svc, key)
	}
	return gone
}

func filterSection(root *yaml.Node, section string, keep func(string) bool) {
	n := mapValue(root, section)
	if n == nil || n.Kind != yaml.MappingNode {
		return
	}
	var kept []*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		if keep(n.Content[i].Value) {
			kept = append(kept, n.Content[i], n.Content[i+1])
		}
	}
	n.Content = kept
	if len(kept) == 0 {
		deleteMapKey(root, section)
	}
}

// danglingAlias returns the name of an alias whose anchor is no longer in the tree.
func danglingAlias(doc *yaml.Node) string {
	present := map[*yaml.Node]bool{}
	var aliases []*yaml.Node
	var walk func(*yaml.Node)
	walk = func(n *yaml.Node) {
		present[n] = true
		if n.Kind == yaml.AliasNode {
			aliases = append(aliases, n)
			return
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(doc)
	for _, a := range aliases {
		if !present[a.Alias] {
			return a.Value
		}
	}
	return ""
}

// splitEnv keeps the .env entries the new compose file needs, so the other services'
// secrets stay behind.
func splitEnv(compose, env string) string {
	need := map[string]bool{}
	scan := func(s string) {
		for _, m := range splitVarRe.FindAllStringSubmatch(strings.ReplaceAll(s, "$$", ""), -1) {
			need[m[1]] = true
		}
	}
	for _, l := range strings.Split(compose, "\n") {
		if t := strings.TrimSpace(l); !strings.HasPrefix(t, "#") {
			scan(t)
		}
	}
	// pass-through entries ("- NAME" or "NAME:") take their value from .env too
	var doc yaml.Node
	if yaml.Unmarshal([]byte(compose), &doc) == nil && len(doc.Content) > 0 {
		if services := mapValue(doc.Content[0], "services"); services != nil {
			for i := 1; i < len(services.Content); i += 2 {
				e := mapValue(services.Content[i], "environment")
				switch {
				case e == nil:
				case e.Kind == yaml.SequenceNode:
					for _, item := range e.Content {
						if !strings.Contains(item.Value, "=") {
							need[item.Value] = true
						}
					}
				case e.Kind == yaml.MappingNode:
					for j := 0; j+1 < len(e.Content); j += 2 {
						if e.Content[j+1].Tag == "!!null" {
							need[e.Content[j].Value] = true
						}
					}
				}
			}
		}
	}

	// entries, a quoted value may span lines
	type entry struct{ key, text string }
	var entries []entry
	open := byte(0)
	for _, line := range strings.Split(strings.ReplaceAll(env, "\r\n", "\n"), "\n") {
		if open != 0 {
			entries[len(entries)-1].text += "\n" + line
			if strings.IndexByte(line, open) >= 0 {
				open = 0
			}
			continue
		}
		k, v, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "export "), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		if v = strings.TrimSpace(v); v != "" && (v[0] == '"' || v[0] == '\'') && strings.IndexByte(v[1:], v[0]) < 0 {
			open = v[0]
		}
		entries = append(entries, entry{strings.TrimSpace(k), line})
	}
	for changed := true; changed; { // values that refer to other entries
		before := len(need)
		for _, e := range entries {
			if need[e.key] {
				scan(e.text)
			}
		}
		changed = len(need) != before
	}
	var out strings.Builder
	for _, e := range entries {
		if need[e.key] {
			out.WriteString(e.text + "\n")
		}
	}
	return out.String()
}
