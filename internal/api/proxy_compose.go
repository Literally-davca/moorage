package api

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// ---- domain labels in compose.yaml (M21E) ------------------------------------------------
//
// A domain on a service is a set of proxy labels plus the proxy network. The label
// moorage.domain marks the labels as Moorage's, so removing the domain takes out only
// what Moorage wrote and labels the user wrote are never overwritten.

const domainLabel = "moorage.domain"

// localDomain: names no public CA signs; the proxy uses its own CA (the browser warns).
func localDomain(d string) bool {
	for _, suf := range []string{".lan", ".home.arpa", ".internal", ".local", ".localhost", ".test"} {
		if strings.HasSuffix(d, suf) {
			return true
		}
	}
	return false
}

var dockerNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)

var domainRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func validDomain(d string) bool {
	return len(d) <= 253 && domainRe.MatchString(d) && strings.Contains(d, ".")
}

// domainLabels are the labels for a service behind the proxy. style is caddy or traefik;
// resolver is the Traefik certificate resolver ("" = the proxy's default certificate).
func domainLabels(style, stack, service, domain string, port int, resolver, network string) map[string]string {
	l := map[string]string{domainLabel: domain}
	switch style {
	case "caddy":
		l["caddy"] = domain
		l["caddy.reverse_proxy"] = fmt.Sprintf("{{upstreams %d}}", port)
		if localDomain(domain) {
			l["caddy.tls"] = "internal"
		}
	case "traefik":
		r := routerName(stack, service)
		l["traefik.enable"] = "true"
		l["traefik.docker.network"] = network
		l["traefik.http.routers."+r+".rule"] = "Host(`" + domain + "`)"
		l["traefik.http.routers."+r+".entrypoints"] = "websecure"
		l["traefik.http.routers."+r+".tls"] = "true"
		if resolver != "" && !localDomain(domain) {
			l["traefik.http.routers."+r+".tls.certresolver"] = resolver
		}
		l["traefik.http.services."+r+".loadbalancer.server.port"] = strconv.Itoa(port)
	}
	return l
}

func routerName(stack, service string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return '-'
	}, strings.ToLower(stack+"-"+service))
}

func proxyLabelKey(k string) bool {
	return k == "caddy" || strings.HasPrefix(k, "caddy.") || strings.HasPrefix(k, "caddy_") || strings.HasPrefix(k, "traefik.")
}

// serviceDomain reads the domain Moorage set on a service ("" = none).
func serviceDomain(svc *yaml.Node) string {
	for k, v := range labelMap(svc) {
		if k == domainLabel {
			return v
		}
	}
	return ""
}

// editDomain sets (domain != "") or removes the proxy labels and network of one service.
// port 0 means "find it in expose / ports".
func editDomain(compose, stack, service, domain string, port int, style, resolver, network string) (string, int, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(compose), &doc); err != nil {
		return "", 0, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return "", 0, errors.New("the compose file is empty")
	}
	root := doc.Content[0]
	svcs := mapValue(root, "services")
	svc := mapValue(svcs, service)
	if svc == nil || svc.Kind != yaml.MappingNode {
		return "", 0, fmt.Errorf("service %q not found", service)
	}
	labels := labelMap(svc)
	ours := labels[domainLabel] != ""
	if !ours {
		for k := range labels {
			if proxyLabelKey(k) {
				return "", 0, fmt.Errorf("%s already has proxy labels (%s) that Moorage didn't write – change them in the editor", service, k)
			}
		}
	}
	// take out what Moorage wrote before
	for k := range labels {
		if ours && (k == domainLabel || proxyLabelKey(k)) {
			delete(labels, k)
		}
	}
	if domain == "" {
		setLabelMap(svc, labels)
		detachNetwork(root, svc, network)
		return encodeYAML(&doc), 0, nil
	}
	if nm := mapValue(svc, "network_mode"); nm != nil {
		return "", 0, fmt.Errorf("%s uses network_mode: %s and can't join the proxy network – put the domain on a service in a normal network", service, nm.Value)
	}
	if port == 0 {
		port = servicePort(svc)
		if port == 0 {
			return "", 0, &portUnknownError{service}
		}
	}
	for k, v := range domainLabels(style, stack, service, domain, port, resolver, network) {
		labels[k] = v
	}
	setLabelMap(svc, labels)
	attachNetwork(root, svc, network)
	return encodeYAML(&doc), port, nil
}

type portUnknownError struct{ service string }

func (e *portUnknownError) Error() string {
	return fmt.Sprintf("Which port does %s listen on inside the container? It has no expose or ports entry.", e.service)
}

// servicePort: the first container port of expose, then of ports.
func servicePort(svc *yaml.Node) int {
	for _, key := range []string{"expose", "ports"} {
		seq := mapValue(svc, key)
		if seq == nil || seq.Kind != yaml.SequenceNode {
			continue
		}
		for _, it := range seq.Content {
			v := it.Value
			if it.Kind == yaml.MappingNode {
				if t := mapValue(it, "target"); t != nil {
					v = t.Value
				}
			}
			v = strings.Split(v, "/")[0]
			parts := strings.Split(v, ":")
			if n, err := strconv.Atoi(parts[len(parts)-1]); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

func mapValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func setMapValue(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, v)
}

func deleteMapKey(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

// labelMap reads labels in either syntax (map, or a list of key=value).
func labelMap(svc *yaml.Node) map[string]string {
	out := map[string]string{}
	l := mapValue(svc, "labels")
	if l == nil {
		return out
	}
	switch l.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(l.Content); i += 2 {
			out[l.Content[i].Value] = l.Content[i+1].Value
		}
	case yaml.SequenceNode:
		for _, it := range l.Content {
			k, v, _ := strings.Cut(it.Value, "=")
			out[k] = v
		}
	}
	return out
}

// setLabelMap writes the labels back in the syntax the file used (map when new); keys
// keep their order, new ones go to the end sorted. No labels left → the key goes.
func setLabelMap(svc *yaml.Node, want map[string]string) {
	l := mapValue(svc, "labels")
	if len(want) == 0 {
		deleteMapKey(svc, "labels")
		return
	}
	seq := l != nil && l.Kind == yaml.SequenceNode
	var order []string
	seen := map[string]bool{}
	if l != nil {
		if seq {
			for _, it := range l.Content {
				k, _, _ := strings.Cut(it.Value, "=")
				order, seen[k] = append(order, k), true
			}
		} else {
			for i := 0; i+1 < len(l.Content); i += 2 {
				order, seen[l.Content[i].Value] = append(order, l.Content[i].Value), true
			}
		}
	}
	var added []string
	for k := range want {
		if !seen[k] {
			added = append(added, k)
		}
	}
	sort.Strings(added)
	order = append(order, added...)
	n := &yaml.Node{Kind: yaml.MappingNode}
	if seq {
		n = &yaml.Node{Kind: yaml.SequenceNode}
	}
	for _, k := range order {
		v, ok := want[k]
		if !ok {
			continue
		}
		if seq {
			n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: k + "=" + v})
		} else {
			n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: k}, &yaml.Node{Kind: yaml.ScalarNode, Value: v, Style: quoteStyle(v)})
		}
	}
	setMapValue(svc, "labels", n)
}

func quoteStyle(v string) yaml.Style {
	if v == "true" || v == "false" || strings.ContainsAny(v, "{}`:") || v == "" {
		return yaml.DoubleQuotedStyle
	}
	if _, err := strconv.Atoi(v); err == nil {
		return yaml.DoubleQuotedStyle
	}
	return 0
}

// attachNetwork puts the service on the proxy network and declares that network as
// external. A service without networks keeps "default", or it would lose its stack.
func attachNetwork(root, svc *yaml.Node, network string) {
	nets := mapValue(svc, "networks")
	switch {
	case nets == nil:
		setMapValue(svc, "networks", &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Value: "default"}, {Kind: yaml.ScalarNode, Value: network}}})
	case nets.Kind == yaml.SequenceNode:
		for _, it := range nets.Content {
			if it.Value == network {
				goto top
			}
		}
		nets.Content = append(nets.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: network})
	case nets.Kind == yaml.MappingNode:
		if mapValue(nets, network) == nil {
			setMapValue(nets, network, &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle})
		}
	}
top:
	top := mapValue(root, "networks")
	if top == nil || top.Kind != yaml.MappingNode {
		top = &yaml.Node{Kind: yaml.MappingNode}
		setMapValue(root, "networks", top)
	}
	if mapValue(top, network) == nil {
		setMapValue(top, network, &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Value: "external"}, {Kind: yaml.ScalarNode, Value: "true", Tag: "!!bool"},
			{Kind: yaml.ScalarNode, Value: "name"}, {Kind: yaml.ScalarNode, Value: network}}})
	}
}

// detachNetwork undoes attachNetwork; the top-level network stays while another service
// of the stack still uses it.
func detachNetwork(root, svc *yaml.Node, network string) {
	nets := mapValue(svc, "networks")
	if nets != nil {
		switch nets.Kind {
		case yaml.SequenceNode:
			var keep []*yaml.Node
			for _, it := range nets.Content {
				if it.Value != network {
					keep = append(keep, it)
				}
			}
			nets.Content = keep
			if len(keep) == 1 && keep[0].Value == "default" {
				deleteMapKey(svc, "networks") // what attachNetwork added to a service without networks
			}
		case yaml.MappingNode:
			deleteMapKey(nets, network)
		}
	}
	svcs := mapValue(root, "services")
	for i := 1; svcs != nil && i < len(svcs.Content); i += 2 {
		n := mapValue(svcs.Content[i], "networks")
		if n == nil {
			continue
		}
		for _, it := range n.Content {
			if it.Value == network {
				return
			}
		}
		if mapValue(n, network) != nil {
			return
		}
	}
	if top := mapValue(root, "networks"); top != nil {
		deleteMapKey(top, network)
		if len(top.Content) == 0 {
			deleteMapKey(root, "networks")
		}
	}
}

func encodeYAML(doc *yaml.Node) string {
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	_ = enc.Encode(doc)
	_ = enc.Close()
	return b.String()
}

// composeDomains maps each service with a Moorage domain to that domain.
func composeDomains(compose string) map[string]string {
	out := map[string]string{}
	var doc yaml.Node
	if yaml.Unmarshal([]byte(compose), &doc) != nil || len(doc.Content) == 0 {
		return out
	}
	svcs := mapValue(doc.Content[0], "services")
	for i := 0; svcs != nil && i+1 < len(svcs.Content); i += 2 {
		if d := serviceDomain(svcs.Content[i+1]); d != "" {
			out[svcs.Content[i].Value] = d
		}
	}
	return out
}

func serviceDomainOf(compose, service string) string { return composeDomains(compose)[service] }
