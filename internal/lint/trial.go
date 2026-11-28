package lint

import (
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v4"
)

// TrialMark ends the lines Moorage adds to a stack that is being tried (M21J), so Keep can
// take exactly those lines out again and leave the user's own limits alone.
const TrialMark = "# moorage-trial"

// SetTrialLimits gives every service a memory and CPU limit, as lines marked TrialMark
// right under the service name. A service that already sets mem_limit or cpus keeps its
// own value. Comments and formatting stay as they are.
func SetTrialLimits(compose, mem, cpus string) (string, error) {
	doc, err := parseNode(compose)
	if err != nil {
		return "", err
	}
	svcs := serviceNodes(doc)
	if len(svcs) == 0 {
		return "", errors.New("the compose file has no services")
	}
	nl := "\n"
	if strings.Contains(compose, "\r\n") {
		nl = "\r\n"
	}
	lines := strings.Split(compose, nl)
	// insert from the bottom, so earlier line numbers stay right
	for i := len(svcs) - 1; i >= 0; i-- {
		s := svcs[i]
		if s.node.Kind != yaml.MappingNode || len(s.node.Content) == 0 {
			continue
		}
		indent := strings.Repeat(" ", s.node.Content[0].Column-1)
		var add []string
		if mapGet(s.node, "mem_limit") == nil && !hasDeployLimit(s.node, "memory") {
			add = append(add, fmt.Sprintf("%smem_limit: %s %s", indent, mem, TrialMark))
		}
		if mapGet(s.node, "cpus") == nil && !hasDeployLimit(s.node, "cpus") {
			add = append(add, fmt.Sprintf("%scpus: %s %s", indent, cpus, TrialMark))
		}
		at := s.line // 1-based line of "name:", so the slice index right after it
		if at > len(lines) {
			continue
		}
		lines = append(lines[:at], append(add, lines[at:]...)...)
	}
	return strings.Join(lines, nl), nil
}

// RemoveTrialLimits takes out the lines SetTrialLimits added.
func RemoveTrialLimits(compose string) string {
	nl := "\n"
	if strings.Contains(compose, "\r\n") {
		nl = "\r\n"
	}
	var out []string
	for _, l := range strings.Split(compose, nl) {
		if !strings.HasSuffix(strings.TrimRight(l, " "), TrialMark) {
			out = append(out, l)
		}
	}
	return strings.Join(out, nl)
}

func hasDeployLimit(svc *yaml.Node, key string) bool {
	d := mapGet(svc, "deploy")
	if d == nil {
		return false
	}
	r := mapGet(d.val, "resources")
	if r == nil {
		return false
	}
	l := mapGet(r.val, "limits")
	return l != nil && mapGet(l.val, key) != nil
}
