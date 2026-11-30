package deps

import (
	"sort"

	"moorage/internal/store"
)

// MaxDepth bounds how far up or down the graph a cascade looks.
const MaxDepth = 3

// Graph is an immutable snapshot of the active (not ignored) edges plus implicit
// stack -> host root relationships. Edges inside a cycle are kept for display but left out
// of Upstream and Downstream, so cascade grouping never loops and never picks a "cause"
// that is itself caused by the stack.
type Graph struct {
	up       map[string][]string // stack key -> stack keys it depends on
	down     map[string][]string // stack or @host key -> dependent stack keys
	hostEdge map[string]store.StackDep
	cyclic   map[string]bool // stack keys that are part of a cycle
	cycles   [][]store.StackRef
}

// Build makes a graph from stored edges; ignored edges don't count.
func Build(edges []store.StackDep) *Graph {
	return BuildWithStacks(edges, nil)
}

// BuildWithStacks makes a graph from stored edges plus the known stacks per host,
// computing implicit stack -> @host blast-radius edges in memory (never stored in stack_deps).
func BuildWithStacks(edges []store.StackDep, hostStacks map[string][]string) *Graph {
	all := map[string][]string{}
	addStackRef := func(set map[store.StackRef]bool, r store.StackRef) {
		if !r.IsHostRef() && r.HostID != "" && r.Stack != "" {
			set[r] = true
		}
	}
	stacks := map[store.StackRef]bool{}
	for _, e := range edges {
		addStackRef(stacks, e.From)
		addStackRef(stacks, e.To)
		if e.Ignored || e.From == e.To || e.From.IsHostRef() || e.To.IsHostRef() {
			continue
		}
		all[e.From.Key()] = append(all[e.From.Key()], e.To.Key())
	}
	for hid, names := range hostStacks {
		if hid == "" {
			continue
		}
		for _, name := range names {
			addStackRef(stacks, store.StackRef{HostID: hid, Stack: name})
		}
	}

	g := &Graph{
		up:       map[string][]string{},
		down:     map[string][]string{},
		hostEdge: map[string]store.StackDep{},
		cyclic:   map[string]bool{},
	}
	comp := components(all)
	for _, members := range comp {
		if len(members) < 2 {
			continue
		}
		var refs []store.StackRef
		for _, k := range members {
			g.cyclic[k] = true
			if r, ok := store.ParseStackRef(k); ok {
				refs = append(refs, r)
			}
		}
		sort.Slice(refs, func(i, j int) bool { return refs[i].Key() < refs[j].Key() })
		g.cycles = append(g.cycles, refs)
	}
	sort.Slice(g.cycles, func(i, j int) bool { return g.cycles[i][0].Key() < g.cycles[j][0].Key() })
	sccOf := map[string]int{}
	for i, members := range comp {
		for _, k := range members {
			sccOf[k] = i
		}
	}
	for from, tos := range all {
		for _, to := range tos {
			if sccOf[from] == sccOf[to] {
				continue // an edge inside a cycle
			}
			g.up[from] = append(g.up[from], to)
			g.down[to] = append(g.down[to], from)
		}
	}
	// Synthesize implicit host -> stack links for host blast radius (Downstream(@host))
	// without polluting stack-to-stack Upstream() or cycle calculations.
	for ref := range stacks {
		hk := store.HostRef(ref.HostID).Key()
		rk := ref.Key()
		g.down[hk] = append(g.down[hk], rk)
		g.hostEdge[rk] = store.StackDep{
			From:   ref,
			To:     store.HostRef(ref.HostID),
			Source: store.DepImplicit,
			Reason: "host",
		}
	}
	for _, m := range []map[string][]string{g.up, g.down} {
		for k := range m {
			sort.Strings(m[k])
		}
	}
	return g
}

// ImplicitEdges returns the synthesized stack -> @host edges in deterministic order.
func (g *Graph) ImplicitEdges() []store.StackDep {
	if g == nil || len(g.hostEdge) == 0 {
		return nil
	}
	keys := make([]string, 0, len(g.hostEdge))
	for k := range g.hostEdge {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]store.StackDep, 0, len(keys))
	for i, k := range keys {
		e := g.hostEdge[k]
		e.ID = -int64(i + 1)
		out = append(out, e)
	}
	return out
}

// Upstream returns the stacks r depends on, directly or transitively up to depth, nearest
// first. Cycle edges are skipped.
func (g *Graph) Upstream(r store.StackRef, depth int) []store.StackRef {
	return g.walk(g.up, r, depth)
}

// Downstream returns the stacks that depend on r (including all stacks on r when r is a
// host root @host), nearest first.
func (g *Graph) Downstream(r store.StackRef, depth int) []store.StackRef {
	return g.walk(g.down, r, depth)
}

func (g *Graph) walk(adj map[string][]string, r store.StackRef, depth int) []store.StackRef {
	if g == nil {
		return nil
	}
	start := r.Key()
	seen := map[string]bool{start: true}
	level := []string{start}
	var out []store.StackRef
	for d := 0; d < depth && len(level) > 0; d++ {
		var next []string
		for _, k := range level {
			for _, n := range adj[k] {
				if seen[n] {
					continue
				}
				seen[n] = true
				next = append(next, n)
				if ref, ok := store.ParseStackRef(n); ok {
					out = append(out, ref)
				}
			}
		}
		level = next
	}
	return out
}

// Cycles lists the groups of stacks that depend on each other in a loop.
func (g *Graph) Cycles() [][]store.StackRef {
	if g == nil {
		return nil
	}
	return g.cycles
}

// InCycle reports whether a stack is part of a cycle.
func (g *Graph) InCycle(r store.StackRef) bool {
	return g != nil && g.cyclic[r.Key()]
}

// components returns the strongly connected components of adj (recursive Tarjan; the
// recursion depth is bounded by the number of stacks, which stays small).
func components(adj map[string][]string) [][]string {
	var nodes []string
	seenNode := map[string]bool{}
	for from, tos := range adj {
		for _, k := range append([]string{from}, tos...) {
			if !seenNode[k] {
				seenNode[k] = true
				nodes = append(nodes, k)
			}
		}
	}
	sort.Strings(nodes)
	index, low := map[string]int{}, map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	var out [][]string
	next := 0
	var visit func(v string)
	visit = func(v string) {
		index[v], low[v] = next, next
		next++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range adj[v] {
			if _, ok := index[w]; !ok {
				visit(w)
				low[v] = min(low[v], low[w])
			} else if onStack[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] == index[v] {
			var comp []string
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				comp = append(comp, w)
				if w == v {
					break
				}
			}
			sort.Strings(comp)
			out = append(out, comp)
		}
	}
	for _, v := range nodes {
		if _, ok := index[v]; !ok {
			visit(v)
		}
	}
	return out
}
