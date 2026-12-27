<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type AutoRestartMode, type DepNode, type HostDeps, type StackDep } from '../lib/api';
  import { app, currentHost, isAdmin, stackLabel, userPrefs } from '../lib/state.svelte';
  import Icon from '../lib/Icon.svelte';
  import SkeletonCards from '../lib/SkeletonCards.svelte';
  import Select, { type SelectItem } from '../lib/Select.svelte';
  import {
    autoRestartLabels,
    computeSubtree,
    detectionText,
    edgeKind,
    edgeText,
    layoutByHost,
    nodeClass,
    nodeText,
    reduceHostEdges,
    refKey,
    wouldCreateCycle,
  } from '../lib/deps';
  import type { Placed } from '../lib/deps';

  let data = $state<HostDeps | null>(null);
  let error = $state('');
  let detecting = $state(false);
  let busy = $state(false);
  let scope = $state<'current' | 'all'>('current');

  // Filters
  let onlyUnhealthy = $state(false);
  let hideExternal = $state(false);
  let showStandalone = $state(true);
  let hideIgnored = $state(true);

  // Selection & hover (blast radius)
  let hoverKey = $state<string | null>(null);
  let selectedKey = $state<string | null>(null);
  let selectedEdgeId = $state<number | null>(null);

  // Add dependency form
  let showAdd = $state(false);
  let fromHost = $state(app.host);
  let fromStack = $state('');
  let toHost = $state(app.host);
  let toStack = $state('');
  let fromOptions = $state<SelectItem[]>([]);
  let toOptions = $state<SelectItem[]>([]);

  // Zoom & pan state
  let zoom = $state(1);
  let panX = $state(0);
  let panY = $state(0);
  let panning = $state(false);
  let dragMoved = false;
  let dragStart = { x: 0, y: 0, px: 0, py: 0 };
  let viewportEl = $state<HTMLDivElement | null>(null);

  const hostId = $derived(app.host);

  async function load() {
    const wantHost = app.host;
    const wantScope = scope;
    try {
      const d = wantScope === 'all' ? await api.allDeps() : await api.deps(wantHost);
      if (wantScope !== scope || (wantScope === 'current' && wantHost !== app.host)) return;
      data = d;
      error = '';
    } catch (e) {
      if (wantScope !== scope || (wantScope === 'current' && wantHost !== app.host)) return;
      error = (e as Error).message;
    }
  }

  $effect(() => {
    void hostId;
    void scope;
    data = null;
    selectedKey = null;
    selectedEdgeId = null;
    untrack(() => void load());
    const t = setInterval(() => !document.hidden && void load(), 15000);
    return () => clearInterval(t);
  });

  $effect(() => {
    if (!showAdd) return;
    const fh = fromHost;
    untrack(() => {
      fromOptions = [];
      api.stacksOf(fh)
        .then((r) => {
          if (fh === fromHost) {
            fromOptions = r.stacks.map((s) => {
              const disp = stackLabel(fh, s.name, s.displayName);
              return { value: s.name, label: disp, meta: disp !== s.name ? s.name : undefined };
            });
          }
        })
        .catch(() => {});
    });
  });

  $effect(() => {
    if (!showAdd) return;
    const th = toHost;
    untrack(() => {
      toOptions = [];
      api.stacksOf(th)
        .then((r) => {
          if (th === toHost) {
            toOptions = r.stacks.map((s) => {
              const disp = stackLabel(th, s.name, s.displayName);
              return { value: s.name, label: disp, meta: disp !== s.name ? s.name : undefined };
            });
          }
        })
        .catch(() => {});
    });
  });

  const addValidation = $derived.by(() => {
    const fs = fromStack.trim();
    const ts = toStack.trim();
    if (!fs || !ts) return '';
    const fk = `${fromHost}/${fs}`;
    const tk = `${toHost}/${ts}`;
    if (fk === tk) return "A stack can't depend on itself.";
    const existing = (data?.edges ?? []).find((e) => !e.ignored && refKey(e.from) === fk && refKey(e.to) === tk);
    if (existing) return 'This dependency already exists.';
    if (wouldCreateCycle(fk, tk, data?.edges ?? [])) {
      return `${ts} already depends on ${fs}: this edge would create a dependency loop.`;
    }
    return '';
  });

  async function act(fn: () => Promise<unknown>) {
    busy = true;
    error = '';
    try {
      await fn();
      await load();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }

  function openAdd() {
    fromHost = app.host;
    toHost = app.host;
    fromStack = selectedNode ? selectedNode.stack : '';
    if (selectedNode) fromHost = selectedNode.hostId;
    toStack = '';
    showAdd = true;
  }

  function submitAdd(ev: SubmitEvent) {
    ev.preventDefault();
    if (addValidation || !fromStack.trim() || !toStack.trim()) return;
    void act(async () => {
      await api.addDep(fromStack.trim(), { hostId: toHost, stack: toStack.trim() }, fromHost);
      toStack = '';
      showAdd = false;
    });
  }

  async function detect() {
    detecting = true;
    try {
      await api.detectDeps();
      setTimeout(() => void load(), 1500);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      detecting = false;
    }
  }

  // Graph geometry
  // M19F: compact nodes (dot + name) by default; Detailed is the earlier view. The
  // choice is a user preference, so it follows the user to other devices.
  let view = $state<'compact' | 'detailed' | 'list'>(
    userPrefs().depsView === 'detailed' || userPrefs().depsView === 'list' ? (userPrefs().depsView as 'detailed' | 'list') : 'compact',
  );
  const compact = $derived(view === 'compact');
  const listMode = $derived(view === 'list');
  const W = $derived(compact ? 132 : 172);
  const H = $derived(compact ? 30 : 48);
  const GX = $derived(compact ? 18 : 28);
  const GY = $derived(compact ? 40 : 56);
  async function setView(v: 'compact' | 'detailed' | 'list') {
    view = v;
    try {
      const p = { ...userPrefs(), depsView: v };
      await api.savePreferences(p);
      if (app.user) app.user.preferences = p;
    } catch {
      /* the view still switches for now */
    }
  }
  const PAD = 12;

  const nodeByKey = $derived(new Map((data?.nodes ?? []).map((n) => [refKey(n), n])));

  function isNodeUnhealthy(n: DepNode | undefined): boolean {
    if (!n) return false;
    const cls = nodeClass(n);
    return cls === 'down' || cls === 'degraded';
  }

  const filteredEdges = $derived.by(() => {
    let edges = data?.edges ?? [];
    if (hideIgnored) edges = edges.filter((e) => !e.ignored);
    if (hideExternal && scope === 'current') {
      edges = edges.filter((e) => e.from.hostId === app.host && e.to.hostId === app.host);
    }
    if (onlyUnhealthy) {
      edges = edges.filter((e) => isNodeUnhealthy(nodeByKey.get(refKey(e.from))) || isNodeUnhealthy(nodeByKey.get(refKey(e.to))));
    }
    return edges;
  });

  // Display-only: the blast radius and cascade keep using every edge.
  const drawnEdges = $derived(reduceHostEdges(filteredEdges));

  const graphNodes = $derived.by(() => {
    const stackLinked = new Set<string>();
    for (const e of filteredEdges) {
      if (e.source === 'implicit') continue;
      stackLinked.add(refKey(e.from));
      stackLinked.add(refKey(e.to));
    }
    const visibleHosts = new Set<string>();
    const keptStacks = (data?.nodes ?? []).filter((n) => {
      if (n.isHost || n.stack === '@host') return false;
      if (hideExternal && scope === 'current' && n.external) return false;
      const isLinked = stackLinked.has(refKey(n));
      if (!showStandalone && !isLinked) return false;
      if (onlyUnhealthy && !isNodeUnhealthy(n) && !isLinked) return false;
      visibleHosts.add(n.hostId);
      return true;
    });
    const hostRoots = (data?.nodes ?? []).filter((n) => {
      if (!n.isHost && n.stack !== '@host') return false;
      if (hideExternal && scope === 'current' && n.external) return false;
      if (onlyUnhealthy && !isNodeUnhealthy(n) && !visibleHosts.has(n.hostId)) return false;
      return visibleHosts.has(n.hostId) || (!onlyUnhealthy && scope === 'all');
    });
    return [...hostRoots, ...keptStacks];
  });

  const alone = $derived.by(() => {
    const linkedAll = new Set<string>();
    for (const e of data?.edges ?? []) {
      if (e.source === 'implicit') continue;
      if (hideIgnored && e.ignored) continue;
      linkedAll.add(refKey(e.from));
      linkedAll.add(refKey(e.to));
    }
    return (data?.nodes ?? []).filter((n) => !n.isHost && n.stack !== '@host' && !n.external && !linkedAll.has(refKey(n)));
  });

  // M19F: in compact view the stacks without dependencies are one row of chips; the
  // filters still apply
  const aloneChips = $derived(alone.filter((n) => !onlyUnhealthy || isNodeUnhealthy(n)));

  const aloneText = $derived.by(() => {
    if (!alone.length) return '';
    if (scope !== 'all') return alone.map((n) => stackLabel(n.hostId, n.stack, n.displayName)).join(', ');
    const byHost = new Map<string, string[]>();
    for (const n of alone) {
      const hlabel = n.hostName || n.hostId;
      const list = byHost.get(hlabel) ?? [];
      list.push(stackLabel(n.hostId, n.stack, n.displayName));
      byHost.set(hlabel, list);
    }
    return [...byHost.entries()].map(([h, s]) => `${h}: ${s.join(', ')}`).join(' · ');
  });

  const graph = $derived(
    layoutByHost(graphNodes, drawnEdges, data?.hosts ?? [], {
      nodeW: W,
      nodeH: H,
      gapX: GX,
      gapY: GY,
    }),
  );
  const pos = $derived(new Map(graph.placed.map((p) => [refKey(p.node), p])));

  const activeFocusKey = $derived(hoverKey ?? selectedKey);
  const subtree = $derived(activeFocusKey ? computeSubtree(activeFocusKey, filteredEdges, 3) : null);
  const pinnedSubtree = $derived(selectedKey ? computeSubtree(selectedKey, data?.edges ?? [], 3) : null);
  const selectedNode = $derived(selectedKey ? (nodeByKey.get(selectedKey) ?? null) : null);
  const selectedEdge = $derived(selectedEdgeId !== null ? ((data?.edges ?? []).find((e) => e.id === selectedEdgeId) ?? null) : null);

  // Edges meeting at one node get their own x offset, ordered by the far end to avoid crossings.
  const ports = $derived.by(() => {
    const groups = new Map<string, { id: number; other: number }[]>();
    const add = (k: string, id: number, other: string) => {
      const o = pos.get(other);
      const list = groups.get(k) ?? [];
      list.push({ id, other: o ? o.x : 0 });
      groups.set(k, list);
    };
    for (const e of drawnEdges) {
      add(`out|${refKey(e.from)}`, e.id, refKey(e.to));
      add(`in|${refKey(e.to)}`, e.id, refKey(e.from));
    }
    const out = new Map<string, number>();
    for (const [k, list] of groups) {
      const step = Math.min(14, (W - 32) / Math.max(1, list.length));
      list.sort((p, q) => p.other - q.other || p.id - q.id);
      list.forEach((it, i) => out.set(`${k.startsWith('out') ? 'o' : 'i'}${it.id}`, (i - (list.length - 1) / 2) * step));
    }
    return out;
  });

  // Same-host edge that skips a layer: runs along the row gutters and a free column gap
  // instead of straight through the nodes in between.
  function longEdgePath(a: Placed, b: Placed, x1: number, x2: number): string {
    const sameHost = a.node.hostId === b.node.hostId;
    if (!sameHost || Math.abs(a.y - b.y) <= H + GY + 1) return '';
    const cols = graph.placed.filter((p) => p.node.hostId === a.node.hostId);
    const minX = Math.min(...cols.map((p) => p.x));
    const maxX = Math.max(...cols.map((p) => p.x));
    const step = W + GX;
    const origin = a.x + W + GX / 2;
    const k = Math.round(((a.x + b.x) / 2 + W / 2 - origin) / step);
    const cx = Math.min(maxX + W + GX / 2, Math.max(minX - GX / 2, origin + k * step)) + PAD;
    const up = a.y > b.y;
    const ya = (up ? a.y - GY / 2 : a.y + H + GY / 2) + PAD;
    const yb = (up ? b.y + H + GY / 2 : b.y - GY / 2) + PAD;
    const y1 = (up ? a.y : a.y + H) + PAD;
    const y2 = (up ? b.y + H : b.y) + PAD + (up ? 4 : -4);
    const r = 8;
    const sx = Math.sign(cx - x1) || 1;
    const ex = Math.sign(x2 - cx) || 1;
    const dy = up ? -1 : 1;
    return (
      `M ${x1} ${y1} L ${x1} ${ya - dy * r} Q ${x1} ${ya} ${x1 + sx * r} ${ya} L ${cx - sx * r} ${ya} ` +
      `Q ${cx} ${ya} ${cx} ${ya + dy * r} L ${cx} ${yb - dy * r} Q ${cx} ${yb} ${cx + ex * r} ${yb} ` +
      `L ${x2 - ex * r} ${yb} Q ${x2} ${yb} ${x2} ${yb + dy * r} L ${x2} ${y2}`
    );
  }

  function edgePath(e: StackDep): string {
    const a = pos.get(refKey(e.from));
    const b = pos.get(refKey(e.to));
    if (!a || !b) return '';
    const x1 = a.x + W / 2 + PAD + (ports.get(`o${e.id}`) ?? 0);
    const x2 = b.x + W / 2 + PAD + (ports.get(`i${e.id}`) ?? 0);
    const long = longEdgePath(a, b, x1, x2);
    if (long) return long;
    if (a.y === b.y) {
      const y = a.y + H + PAD;
      return `M ${x1} ${y} C ${x1} ${y + 30}, ${x2} ${y + 30}, ${x2} ${y + 4}`;
    }
    const up = a.y > b.y;
    const y1 = up ? a.y + PAD : a.y + H + PAD;
    const y2 = up ? b.y + H + PAD + 4 : b.y + PAD - 4;
    const my = (y1 + y2) / 2;
    return `M ${x1} ${y1} C ${x1} ${my}, ${x2} ${my}, ${x2} ${y2}`;
  }

  function href(n: { hostId: string; stack: string; isHost?: boolean }): string {
    if (n.isHost || n.stack === '@host') return `#/h/${encodeURIComponent(n.hostId)}`;
    return `#/h/${encodeURIComponent(n.hostId)}/stacks/${encodeURIComponent(n.stack)}`;
  }

  function hostRole(hostId: string): string {
    const h = (data?.hosts ?? []).find((x) => x.id === hostId);
    if (!h) return 'Agent';
    return h.kind === 'local' ? 'Hub' : h.connected ? 'Agent' : 'Agent · offline';
  }

  function label(n: DepNode): string {
    if (n.isHost || n.stack === '@host') return `${n.displayName || n.hostName || n.hostId} (${hostRole(n.hostId)})`;
    const disp = stackLabel(n.hostId, n.stack, n.displayName);
    return n.external || scope === 'all' ? `${disp} (${n.hostName || n.hostId})` : disp;
  }

  function refDisplay(r: { hostId: string; stack: string }): string {
    const n = nodeByKey.get(refKey(r));
    if (n) {
      if (n.isHost || n.stack === '@host') return n.displayName || n.hostName || n.hostId;
      return stackLabel(n.hostId, n.stack, n.displayName);
    }
    if (r.stack === '@host') return r.hostId;
    return stackLabel(r.hostId, r.stack);
  }

  function keyLabel(k: string): string {
    const n = nodeByKey.get(k);
    if (n) return label(n);
    const [h, s] = k.split('/');
    if (s === '@host') return h;
    const disp = stackLabel(h, s);
    return h === app.host && scope !== 'all' ? disp : `${disp} (${h})`;
  }

  function clip(s: string, max = 20): string {
    return s.length > max ? s.slice(0, max - 1) + '…' : s;
  }

  // List view: every chain from a stack nobody needs down to what it needs. Ignored and
  // implicit host edges don't count; a loop ends the chain, and the number of rows is capped.
  const chainsByHost = $derived.by(() => {
    const next = new Map<string, string[]>();
    const hasIn = new Set<string>();
    for (const e of filteredEdges) {
      if (e.source === 'implicit' || e.ignored) continue;
      const f = refKey(e.from);
      const t = refKey(e.to);
      if (f === t || !nodeByKey.has(f) || !nodeByKey.has(t)) continue;
      next.set(f, [...(next.get(f) ?? []), t]);
      hasIn.add(t);
    }
    const out = new Map<string, DepNode[][]>();
    let rows = 0;
    const walk = (path: string[]) => {
      if (rows >= 300) return;
      const tails = (next.get(path[path.length - 1]) ?? []).filter((t) => !path.includes(t));
      if (!tails.length) {
        const nodes = path.map((k) => nodeByKey.get(k)!);
        const host = nodes[0].hostName || nodes[0].hostId;
        out.set(host, [...(out.get(host) ?? []), nodes]);
        rows++;
        return;
      }
      for (const t of tails) walk([...path, t]);
    };
    for (const k of [...next.keys()].sort()) if (!hasIn.has(k)) walk([k]);
    return [...out.entries()].sort((a, b) => a[0].localeCompare(b[0])).map(([host, chains]) => ({ host, chains }));
  });

  const sortedEdges = $derived(
    [...filteredEdges]
      .filter((e) => e.source !== 'implicit')
      .sort((a, b) => Number(a.ignored) - Number(b.ignored) || a.from.stack.localeCompare(b.from.stack) || a.to.stack.localeCompare(b.to.stack)),
  );

  // Zoom & Pan controls
  function clampZoom(z: number): number {
    return Math.min(2.0, Math.max(0.4, Math.round(z * 100) / 100));
  }

  function stepZoom(delta: number) {
    zoom = clampZoom(zoom + delta);
  }

  function fitGraph() {
    if (!viewportEl || graph.width <= 0) {
      zoom = 1;
      panX = 0;
      panY = 0;
      return;
    }
    const vw = viewportEl.clientWidth - 24;
    const gw = graph.width + PAD * 2;
    const nextZ = gw > vw && vw > 120 ? clampZoom(vw / gw) : 1;
    zoom = nextZ;
    panX = 0;
    panY = 0;
  }

  function onWheel(e: WheelEvent) {
    if (!viewportEl) return;
    e.preventDefault();
    // Firefox mouse wheels report lines, not pixels.
    const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? 400 : 1;
    const dx = e.deltaX * unit;
    const dy = e.deltaY * unit;
    // Pinch on a touchpad arrives as wheel + ctrlKey; Ctrl+wheel zooms for mouse users.
    if (e.ctrlKey) {
      const rect = viewportEl.getBoundingClientRect();
      zoomAt(e.clientX - rect.left, e.clientY - rect.top, zoom * Math.exp(-dy * 0.01));
      return;
    }
    panX -= dx;
    panY -= dy;
  }

  function zoomAt(cx: number, cy: number, target: number) {
    const next = clampZoom(target);
    if (next === zoom) return;
    const ratio = next / zoom;
    panX = cx - (cx - panX) * ratio;
    panY = cy - (cy - panY) * ratio;
    zoom = next;
  }

  // Active pointers for touch pinch; a single pointer keeps the drag-to-pan behaviour.
  const pointers = new Map<number, { x: number; y: number }>();
  let pinchDist = 0;

  function pinchState() {
    const [a, b] = [...pointers.values()];
    return { dist: Math.hypot(a.x - b.x, a.y - b.y), mx: (a.x + b.x) / 2, my: (a.y + b.y) / 2 };
  }

  function onPointerDown(e: PointerEvent) {
    if (e.button !== 0) return;
    const target = e.target as Element | null;
    if (target?.closest('.graph-toolbar') || target?.closest('.floating-panel')) return;
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    if (pointers.size === 2) {
      pinchDist = pinchState().dist;
      panning = false;
      dragMoved = true;
      return;
    }
    panning = true;
    dragMoved = false;
    dragStart = { x: e.clientX, y: e.clientY, px: panX, py: panY };
  }

  function onPointerMove(e: PointerEvent) {
    if (pointers.has(e.pointerId)) pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (pointers.size === 2 && viewportEl) {
      const p = pinchState();
      if (pinchDist > 0 && p.dist > 0) {
        const rect = viewportEl.getBoundingClientRect();
        zoomAt(p.mx - rect.left, p.my - rect.top, zoom * (p.dist / pinchDist));
      }
      pinchDist = p.dist;
      return;
    }
    if (!panning) return;
    const dx = e.clientX - dragStart.x;
    const dy = e.clientY - dragStart.y;
    if (Math.abs(dx) > 4 || Math.abs(dy) > 4) dragMoved = true;
    panX = dragStart.px + dx;
    panY = dragStart.py + dy;
  }

  function onPointerUp(e: PointerEvent) {
    const wasPinch = pointers.size >= 2;
    pointers.delete(e.pointerId);
    if (wasPinch) {
      // Lifting one finger of a pinch must not start a pan with a stale origin.
      panning = false;
      return;
    }
    if (!panning) return;
    panning = false;
    const target = e.target as Element | null;
    if (!dragMoved && !target?.closest('.node') && !target?.closest('.edge-hit')) {
      selectedKey = null;
      selectedEdgeId = null;
    }
  }

  function selectNode(k: string, e: MouseEvent | KeyboardEvent) {
    e.preventDefault();
    e.stopPropagation();
    if (dragMoved) return;
    selectedEdgeId = null;
    selectedKey = selectedKey === k ? null : k;
  }

  function selectEdge(id: number, e: MouseEvent) {
    e.preventDefault();
    e.stopPropagation();
    if (dragMoved) return;
    selectedKey = null;
    selectedEdgeId = selectedEdgeId === id ? null : id;
  }
</script>

<div class="page">
  <section class="card card-pad head">
    <div>
      <h1 class="title">Dependencies</h1>
      <p class="meta">
        {scope === 'all' ? 'All hosts' : (currentHost()?.name ?? app.host)} · operational dependency map, blast radius and auto-restart rules.
      </p>
    </div>
    <div class="head-actions">
      {#if app.hosts.length > 1}
        <div class="seg" role="group" aria-label="Dependency scope">
          <button type="button" class:active={scope === 'current'} onclick={() => (scope = 'current')}>Current host</button>
          <button type="button" class:active={scope === 'all'} onclick={() => (scope = 'all')}>All hosts</button>
        </div>
      {/if}
      {#if scope === 'current' && isAdmin() && currentHost()?.connected}
        <button class="btn" onclick={detect} disabled={detecting || data?.detection.running}>
          <Icon name="refresh" /> {data?.detection.running ? 'Detecting…' : 'Detect now'}
        </button>
      {/if}
      {#if isAdmin()}
        <button class="btn btn-primary" type="button" onclick={openAdd}>
          <Icon name="plus" /> Add dependency
        </button>
      {/if}
    </div>
  </section>

  {#if showAdd && isAdmin()}
    <form class="card card-pad add-card" onsubmit={submitAdd}>
      <div class="add-head">
        <span class="section-title">Add manual dependency</span>
        <button type="button" class="btn btn-sm btn-ghost" onclick={() => (showAdd = false)} aria-label="Close"><Icon name="x" /></button>
      </div>
      <div class="add-grid">
        <div class="endpoint">
          <span class="meta ep-lbl">Dependent stack</span>
          <div class="ep-fields">
            <div class="ep-host">
              <Select
                label="Dependent host"
                value={fromHost}
                items={app.hosts.map((h) => ({ value: h.id, label: h.name }))}
                onchange={(v) => (fromHost = v)}
              />
            </div>
            <div class="grow">
              <Select
                label="Dependent stack"
                items={fromOptions}
                bind:value={fromStack}
                allowCustom={true}
                placeholder="Stack name (e.g. app)"
                customPlaceholder="Filter or type stack name…"
              />
            </div>
          </div>
        </div>
        <span class="meta arrow-word">depends on →</span>
        <div class="endpoint">
          <span class="meta ep-lbl">Upstream stack</span>
          <div class="ep-fields">
            <div class="ep-host">
              <Select
                label="Upstream host"
                value={toHost}
                items={app.hosts.map((h) => ({ value: h.id, label: h.name }))}
                onchange={(v) => (toHost = v)}
              />
            </div>
            <div class="grow">
              <Select
                label="Upstream stack"
                items={toOptions}
                bind:value={toStack}
                allowCustom={true}
                placeholder="Stack it needs (e.g. postgres)"
                customPlaceholder="Filter or type stack name…"
              />
            </div>
          </div>
        </div>
      </div>
      {#if addValidation}
        <p class="error-text" role="alert">{addValidation}</p>
      {/if}
      <div class="add-actions">
        <button class="btn btn-primary" type="submit" disabled={busy || !!addValidation || !fromStack.trim() || !toStack.trim()}>
          <Icon name="plus" /> Add dependency
        </button>
        <button class="btn btn-ghost" type="button" onclick={() => (showAdd = false)}>Cancel</button>
      </div>
    </form>
  {/if}

  {#if error}<p class="error-text" role="alert">{error}</p>{/if}

  {#if data}
    {#if scope === 'current' || data.stacksError}
      <p class="meta note" class:warn={data.detection?.unsupported || !!data.detection?.error}>
        {#if data.detection?.unsupported || data.detection?.error}<Icon name="alert" />{/if}
        {#if scope === 'current'}{detectionText(data.detection)}{/if}
        {#if data.stacksError}<span> {data.stacksError}</span>{/if}
      </p>
    {/if}

    {#if data.cycles.length}
      <section class="card card-pad loop" role="alert">
        <Icon name="alert" />
        <div>
          <p class="section-title">Dependency loop</p>
          {#each data.cycles as c, i (i)}
            <p class="meta">{c.map((r) => r.stack).join(' ↔ ')} depend on each other. Their alerts and auto-restarts are skipped; remove or ignore one of the dependencies.</p>
          {/each}
        </div>
      </section>
    {/if}

    <section class="card card-pad graph-card" aria-label="Dependency graph">
      <div class="toolbar-row">
        <div class="filters" role="group" aria-label="Graph filters">
          <span class="seg" role="group" aria-label="View">
            <button type="button" class="chip" class:on={compact} onclick={() => setView('compact')}>Compact</button>
            <button type="button" class="chip" class:on={view === 'detailed'} onclick={() => setView('detailed')}>Detailed</button>
            <button type="button" class="chip" class:on={listMode} onclick={() => setView('list')}>List</button>
          </span>
          <button type="button" class="chip" class:on={onlyUnhealthy} onclick={() => (onlyUnhealthy = !onlyUnhealthy)}>
            Only unhealthy
          </button>
          {#if scope === 'current'}
            <button type="button" class="chip" class:on={hideExternal} onclick={() => (hideExternal = !hideExternal)}>
              Hide external
            </button>
          {/if}
          <button type="button" class="chip" class:on={showStandalone} onclick={() => (showStandalone = !showStandalone)}>
            Show standalone{compact && alone.length ? ` (${alone.length})` : ''}
          </button>
          <button type="button" class="chip" class:on={hideIgnored} onclick={() => (hideIgnored = !hideIgnored)}>
            Hide ignored
          </button>
        </div>
        <div class="legend meta">
          <span><svg width="24" height="8" aria-hidden="true"><line x1="0" y1="4" x2="24" y2="4" class="e manual" /></svg> manual</span>
          <span><svg width="24" height="8" aria-hidden="true"><line x1="0" y1="4" x2="24" y2="4" class="e detected" /></svg> detected</span>
          <span><svg width="24" height="8" aria-hidden="true"><line x1="0" y1="4" x2="24" y2="4" class="e implicit" /></svg> host</span>
          {#if !hideIgnored}
            <span><svg width="24" height="8" aria-hidden="true"><line x1="0" y1="4" x2="24" y2="4" class="e ignored" /></svg> ignored</span>
          {/if}
          <span>arrows point at needed stack</span>
          <span>Ctrl + wheel to zoom</span>
        </div>
      </div>

      {#if graphNodes.length === 0}
        <div class="empty">
          <p class="section-title">{data.edges.length === 0 ? 'No dependencies yet' : 'No stacks match the active filters'}</p>
          <p class="meta">
            {#if data.edges.length === 0}
              Stacks sharing an external Compose network or service hostname are linked automatically. Enable <strong>Show standalone</strong> to view unlinked stacks or click <strong>Add dependency</strong>.
            {:else}
              Clear one of the filters above to see the full dependency map.
            {/if}
          </p>
        </div>
      {:else if listMode}
        <!-- Text view for phones and screen readers: each row is one chain, "A → B" = A needs B. -->
        {#if chainsByHost.length === 0}
          <p class="meta">No stack depends on another one in this view.</p>
        {/if}
        {#each chainsByHost as g (g.host)}
          <h3 class="chain-host">{g.host}</h3>
          <ul class="chains">
            {#each g.chains as ch, i (i)}
              <li>
                {#each ch as n, j (j)}
                  {#if j > 0}<span class="arrow" aria-hidden="true">→</span><span class="sr-only"> needs </span>{/if}
                  <a href={href(n)}><span class="dot {nodeClass(n) === 'up' ? 'up' : nodeClass(n)}"></span> {label(n)}</a>
                {/each}
              </li>
            {/each}
          </ul>
        {/each}
        {#if showStandalone && alone.length}<p class="meta">Without dependencies: {aloneText}</p>{/if}
      {:else}
        <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
        <div
          class="graph-viewport"
          class:panning
          bind:this={viewportEl}
          onwheel={onWheel}
          onpointerdown={onPointerDown}
          onpointermove={onPointerMove}
          onpointerup={onPointerUp}
          onpointercancel={onPointerUp}
          role="application"
          aria-label="Interactive dependency graph; pan by dragging or scrolling, zoom with Ctrl+wheel, pinch or buttons"
        >
          <div class="graph-toolbar">
            <button type="button" class="btn btn-sm btn-icon" onclick={() => stepZoom(0.2)} title="Zoom in" aria-label="Zoom in"><Icon name="zoomIn" /></button>
            <button type="button" class="btn btn-sm btn-icon" onclick={() => stepZoom(-0.2)} title="Zoom out" aria-label="Zoom out"><Icon name="zoomOut" /></button>
            <button type="button" class="btn btn-sm" onclick={fitGraph} title="Fit graph"><Icon name="fit" /> <span class="num">{Math.round(zoom * 100)}%</span></button>
          </div>

          <svg
            class="graph"
            width={Math.max(graph.width + PAD * 2, 320)}
            height={Math.max(graph.height + PAD * 2 + 36, 220)}
          >
            <defs>
              <marker id="dep-arrow" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                <path d="M0,0 L8,4 L0,8 z" class="arrow" />
              </marker>
              <marker id="dep-arrow-up" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                <path d="M0,0 L8,4 L0,8 z" class="arrow-up" />
              </marker>
              <marker id="dep-arrow-down" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                <path d="M0,0 L8,4 L0,8 z" class="arrow-down" />
              </marker>
            </defs>
            <g transform="translate({panX}, {panY}) scale({zoom})">
              {#each graph.boxes as b (b.host.id)}
                {@const roleTag = b.host.kind === 'local' ? 'Hub' : b.host.connected ? 'Agent' : 'Agent · offline'}
                {@const hasHostNode = graph.placed.some((p) => (p.node.isHost || p.node.stack === '@host') && p.node.hostId === b.host.id)}
                <g class="host-box" class:offline={!b.host.connected}>
                  <rect x={b.x + PAD} y={b.y + PAD} width={b.width} height={b.height} rx="12" class="hbox" />
                  {#if !hasHostNode}
                    <circle cx={b.x + PAD + 16} cy={b.y + PAD + 18} r="4" class="hst" class:up={b.host.connected} />
                    <text x={b.x + PAD + 26} y={b.y + PAD + 22} class="hname">{clip(b.host.name || b.host.id, 22)}</text>
                    <text x={b.x + PAD + b.width - 14} y={b.y + PAD + 22} text-anchor="end" class="hkind">{roleTag}</text>
                  {/if}
                </g>
              {/each}

              {#each drawnEdges as e (e.id)}
                {@const d = edgePath(e)}
                {#if d}
                  {@const inSub = subtree ? subtree.edges.has(e.id) : true}
                  {@const isUpstreamEdge = subtree ? (refKey(e.from) === subtree.focus || subtree.upstreamDirect.has(refKey(e.from)) || subtree.upstreamTransitive.has(refKey(e.from))) && (subtree.upstreamDirect.has(refKey(e.to)) || subtree.upstreamTransitive.has(refKey(e.to))) : false}
                  {@const isDownstreamEdge = subtree && inSub && !isUpstreamEdge}
                  {@const marker = !subtree || !inSub ? 'url(#dep-arrow)' : isUpstreamEdge ? 'url(#dep-arrow-up)' : 'url(#dep-arrow-down)'}
                  <g
                    class="edge-group"
                    class:faded={!!subtree && !inSub && selectedEdgeId !== e.id}
                  >
                    <path
                      {d}
                      class="e {edgeKind(e)}"
                      class:hi-up={isUpstreamEdge}
                      class:hi-down={isDownstreamEdge}
                      class:selected={selectedEdgeId === e.id}
                      marker-end={marker}
                    />
                    <!-- Wide invisible hit target so clicking an edge is effortless -->
                    <path
                      {d}
                      class="edge-hit"
                      onclick={(ev) => selectEdge(e.id, ev)}
                      role="button"
                      tabindex="0"
                      aria-label="{refDisplay(e.from)} depends on {refDisplay(e.to)}"
                      onkeydown={(ev) => { if (ev.key === 'Enter' || ev.key === ' ') selectEdge(e.id, ev as unknown as MouseEvent); }}
                    >
                      <title>{refDisplay(e.from)} depends on {refDisplay(e.to)} · {edgeText(e)}{e.autoRestart && e.autoRestart !== 'off' ? ` · ${autoRestartLabels[e.autoRestart]}` : ''}</title>
                    </path>
                  </g>
                {/if}
              {/each}

              {#each graph.placed as p (refKey(p.node))}
                {@const k = refKey(p.node)}
                {@const isHost = !!(p.node.isHost || p.node.stack === '@host')}
                {@const cls = nodeClass(p.node)}
                {@const inSub = subtree ? subtree.nodes.has(k) : true}
                {@const isPinned = selectedKey === k}
                {@const isBlast = subtree ? subtree.downstreamDirect.has(k) || subtree.downstreamTransitive.has(k) : false}
                {@const isUp = subtree ? subtree.upstreamDirect.has(k) || subtree.upstreamTransitive.has(k) : false}
                <g
                  class="node"
                  class:host-node={isHost}
                  class:faded={!!subtree && !inSub}
                  class:pinned={isPinned}
                  class:blast={isBlast}
                  class:upstream={isUp}
                  role="button"
                  tabindex="0"
                  aria-pressed={isPinned}
                  aria-label="{label(p.node)}: {nodeText(p.node)}"
                  onmouseenter={() => (hoverKey = k)}
                  onmouseleave={() => { if (hoverKey === k) hoverKey = null; }}
                  onclick={(ev) => selectNode(k, ev)}
                  onkeydown={(ev) => { if (ev.key === 'Enter' || ev.key === ' ') selectNode(k, ev); }}
                >
                  <rect x={p.x + PAD} y={p.y + PAD} width={W} height={H} rx="8" class="box {cls}" class:host-box-node={isHost} class:loop={p.node.inCycle} />
                  <title>{isHost ? label(p.node) : stackLabel(p.node.hostId, p.node.stack, p.node.displayName)} – {nodeText(p.node)}</title>
                  {#if isHost}
                    {@const dispHost = p.node.displayName || p.node.hostName || p.node.hostId}
                    {#if compact}
                      <circle cx={p.x + PAD + 12} cy={p.y + PAD + 15} r="4" class="st {cls}" />
                      <text x={p.x + PAD + 22} y={p.y + PAD + 19} class="nname">{clip(dispHost, 15)}</text>
                    {:else}
                      <circle cx={p.x + PAD + 14} cy={p.y + PAD + 16} r="4" class="st {cls}" />
                      <text x={p.x + PAD + 24} y={p.y + PAD + 20} class="nname">{clip(dispHost)}</text>
                      <text x={p.x + PAD + 24} y={p.y + PAD + 36} class="nstat">{hostRole(p.node.hostId)} · {nodeText(p.node)}</text>
                    {/if}
                  {:else if compact}
                    {@const allUp = !p.node.total || (p.node.running ?? 0) === p.node.total}
                    <circle cx={p.x + PAD + 12} cy={p.y + PAD + 15} r="4" class="st {cls}" />
                    <text x={p.x + PAD + 22} y={p.y + PAD + 19} class="nname">
                      {clip(stackLabel(p.node.hostId, p.node.stack, p.node.displayName) + (allUp && !p.node.inCycle ? '' : ` · ${p.node.running ?? 0}/${p.node.total}`), 15)}
                    </text>
                  {:else}
                    <circle cx={p.x + PAD + 14} cy={p.y + PAD + 16} r="4" class="st {cls}" />
                    <text x={p.x + PAD + 24} y={p.y + PAD + 20} class="nname">{clip(stackLabel(p.node.hostId, p.node.stack, p.node.displayName))}</text>
                    <text x={p.x + PAD + 24} y={p.y + PAD + 36} class="nstat">
                      {clip(nodeText(p.node) + (p.node.total ? ` · ${p.node.running ?? 0}/${p.node.total}` : '') + (p.node.inCycle ? ' · loop' : ''), 25)}
                    </text>
                  {/if}
                </g>
              {/each}
            </g>
          </svg>

          {#if selectedNode && pinnedSubtree}
            {@const blastCount = pinnedSubtree.downstreamDirect.size + pinnedSubtree.downstreamTransitive.size}
            {@const upCount = pinnedSubtree.upstreamDirect.size + pinnedSubtree.upstreamTransitive.size}
            <aside class="floating-panel" aria-label="Selected stack details">
              <div class="fp-head">
                <div>
                  <div class="fp-title">{label(selectedNode)}</div>
                  <div class="fp-sub">
                    <span class="badge {nodeClass(selectedNode)}">{nodeText(selectedNode)}</span>
                    {#if selectedNode.total !== undefined && selectedNode.total > 0}
                      <span class="meta num">{selectedNode.running ?? 0}/{selectedNode.total} containers</span>
                    {/if}
                  </div>
                </div>
                <button type="button" class="btn btn-sm btn-ghost btn-icon" onclick={() => (selectedKey = null)} aria-label="Close"><Icon name="x" /></button>
              </div>

              <div class="fp-section">
                <div class="fp-sec-lbl">Depends on (upstream · {upCount})</div>
                {#if upCount === 0}
                  <p class="meta">None</p>
                {:else}
                  <div class="fp-chips">
                    {#each [...pinnedSubtree.upstreamDirect] as k (k)}
                      <button type="button" class="fp-chip direct" onclick={() => (selectedKey = k)} title="Direct dependency">{keyLabel(k)}</button>
                    {/each}
                    {#each [...pinnedSubtree.upstreamTransitive] as k (k)}
                      <button type="button" class="fp-chip transitive" onclick={() => (selectedKey = k)} title="Transitive dependency">{keyLabel(k)} · transitive</button>
                    {/each}
                  </div>
                {/if}
              </div>

              <div class="fp-section">
                <div class="fp-sec-lbl">Used by / Blast radius ({blastCount})</div>
                {#if blastCount === 0}
                  <p class="meta">No dependent stacks impacted</p>
                {:else}
                  <div class="fp-chips">
                    {#each [...pinnedSubtree.downstreamDirect] as k (k)}
                      <button type="button" class="fp-chip blast-direct" onclick={() => (selectedKey = k)} title="Directly impacted">{keyLabel(k)}</button>
                    {/each}
                    {#each [...pinnedSubtree.downstreamTransitive] as k (k)}
                      <button type="button" class="fp-chip transitive" onclick={() => (selectedKey = k)} title="Transitively impacted (depth ≤ 3)">{keyLabel(k)} · transitive</button>
                    {/each}
                  </div>
                {/if}
              </div>

              <div class="fp-foot">
                <a class="btn btn-sm btn-primary" href={href(selectedNode)}>{selectedNode.isHost || selectedNode.stack === '@host' ? 'Open host →' : 'Open stack →'}</a>
                {#if isAdmin() && !selectedNode.isHost && selectedNode.stack !== '@host'}
                  <button type="button" class="btn btn-sm" onclick={openAdd}><Icon name="plus" /> Add dep</button>
                {/if}
              </div>
            </aside>
          {:else if selectedEdge}
            <aside class="floating-panel" aria-label="Selected dependency edge">
              <div class="fp-head">
                <div>
                  <div class="fp-title">{refDisplay(selectedEdge.from)} → {refDisplay(selectedEdge.to)}</div>
                  <div class="meta">{edgeText(selectedEdge)}{selectedEdge.detail ? ` · ${selectedEdge.detail}` : ''}</div>
                </div>
                <button type="button" class="btn btn-sm btn-ghost btn-icon" onclick={() => (selectedEdgeId = null)} aria-label="Close"><Icon name="x" /></button>
              </div>
              {#if selectedEdge.source === 'implicit'}
                <p class="meta">Implicit host dependency — every stack depends on its host and cannot be removed or ignored.</p>
              {:else if isAdmin()}
                {#if !selectedEdge.ignored}
                  <div class="fp-field">
                    <span class="meta">Auto-restart dependent stack</span>
                    <Select
                      label="Auto-restart dependent stack"
                      value={selectedEdge.autoRestart ?? 'off'}
                      disabled={busy}
                      items={Object.entries(autoRestartLabels).map(([val, txt]) => ({ value: val, label: txt }))}
                      onchange={(v) => act(() => api.setDepAutoRestart(selectedEdge.from.stack, selectedEdge.id, v as AutoRestartMode, selectedEdge.from.hostId))}
                    />
                  </div>
                {/if}
                <div class="fp-foot">
                  {#if selectedEdge.source === 'manual'}
                    <button
                      type="button"
                      class="btn btn-sm danger-btn"
                      disabled={busy}
                      onclick={() => act(async () => { await api.removeDep(selectedEdge.from.stack, selectedEdge.id, selectedEdge.from.hostId); selectedEdgeId = null; })}
                    >
                      <Icon name="trash" /> Delete
                    </button>
                  {:else}
                    <button
                      type="button"
                      class="btn btn-sm"
                      disabled={busy}
                      onclick={() => act(() => api.ignoreDep(selectedEdge.from.stack, selectedEdge.id, !selectedEdge.ignored, selectedEdge.from.hostId))}
                    >
                      {selectedEdge.ignored ? 'Unignore' : 'Ignore'}
                    </button>
                  {/if}
                </div>
              {:else if selectedEdge.autoRestart && selectedEdge.autoRestart !== 'off'}
                <p class="meta">Auto-restart: {autoRestartLabels[selectedEdge.autoRestart]}</p>
              {/if}
            </aside>
          {/if}
        </div>
      {/if}
    </section>

    {#if sortedEdges.length}
      <section class="card list" aria-label="Dependencies list">
        {#each sortedEdges as e (e.id)}
          {@const from = nodeByKey.get(refKey(e.from))}
          {@const to = nodeByKey.get(refKey(e.to))}
          <div class="row" class:dim={e.ignored}>
            <div class="row-main">
              <span class="pair">
                <a href={href(e.from)}>{from ? label(from) : e.from.stack}</a>
                <span class="badge {nodeClass(from)}">{nodeText(from)}</span>
                <span class="meta">depends on</span>
                <a href={href(e.to)}>{to ? label(to) : e.to.stack}</a>
                <span class="badge {nodeClass(to)}">{nodeText(to)}</span>
              </span>
              <span class="meta sub">
                {edgeText(e)}{e.detail ? ` · ${e.detail}` : ''}
                {#if !isAdmin() && e.autoRestart && e.autoRestart !== 'off'}
                  · {autoRestartLabels[e.autoRestart]}
                {/if}
              </span>
            </div>
            {#if isAdmin()}
              <div class="row-actions">
                {#if !e.ignored}
                  <div class="auto-sel">
                    <Select
                      label="Auto-restart policy for {refDisplay(e.from)}"
                      compact={true}
                      value={e.autoRestart ?? 'off'}
                      disabled={busy}
                      items={Object.entries(autoRestartLabels).map(([val, txt]) => ({ value: val, label: txt }))}
                      onchange={(v) => act(() => api.setDepAutoRestart(e.from.stack, e.id, v as AutoRestartMode, e.from.hostId))}
                    />
                  </div>
                {/if}
                {#if e.source === 'manual'}
                  <button
                    type="button"
                    class="btn btn-sm danger-btn"
                    disabled={busy}
                    onclick={() => act(() => api.removeDep(e.from.stack, e.id, e.from.hostId))}
                  >
                    Delete
                  </button>
                {:else if e.ignored}
                  <button
                    type="button"
                    class="btn btn-sm"
                    disabled={busy}
                    onclick={() => act(() => api.ignoreDep(e.from.stack, e.id, false, e.from.hostId))}
                  >
                    Unignore
                  </button>
                {:else}
                  <button
                    type="button"
                    class="btn btn-sm btn-ghost"
                    disabled={busy}
                    onclick={() => act(() => api.ignoreDep(e.from.stack, e.id, true, e.from.hostId))}
                  >
                    Ignore
                  </button>
                {/if}
              </div>
            {/if}
          </div>
        {/each}
      </section>
    {/if}

    {#if compact && showStandalone && aloneChips.length}
      <section class="card card-pad alone-row" aria-label="Stacks without dependencies">
        <span class="meta">Without dependencies ({aloneChips.length}):</span>
        {#each aloneChips as n (refKey(n))}
          <button type="button" class="chip alone-chip" title={stackLabel(n.hostId, n.stack, n.displayName)} onclick={() => (selectedKey = refKey(n))}>
            <span class="dot {nodeClass(n) === 'up' ? 'up' : nodeClass(n)}"></span> {clip(stackLabel(n.hostId, n.stack, n.displayName), 24)}
          </button>
        {/each}
      </section>
    {:else if alone.length && !showStandalone && !compact}
      <p class="meta note">Standalone stacks without dependencies: {aloneText}</p>
    {/if}
  {:else if !error}
    <SkeletonCards count={4} />
  {/if}
</div>

<style>
  .page {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 12px;
  }
  .head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .head-actions {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .seg {
    display: inline-flex;
    padding: 2px;
    border-radius: var(--r-md);
    background: var(--well);
    box-shadow: inset 0 0 0 1px var(--rope);
  }
  .seg button {
    border: 0;
    background: transparent;
    color: var(--mist);
    font: 500 12px var(--font);
    padding: 5px 10px;
    border-radius: var(--r-sm);
    cursor: pointer;
  }
  .seg button.active {
    background: var(--pier-raised);
    color: var(--foam);
    box-shadow: 0 0 0 1px var(--rope-strong);
  }
  .title {
    font-size: 21px;
    font-weight: 500;
    letter-spacing: -0.015em;
  }
  .add-card {
    display: grid;
    gap: 12px;
  }
  .add-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
  }
  .add-grid {
    display: flex;
    align-items: flex-end;
    gap: 12px;
    flex-wrap: wrap;
  }
  .endpoint {
    flex: 1 1 260px;
    display: grid;
    gap: 4px;
  }
  .ep-lbl {
    font-size: 12px;
  }
  .ep-fields {
    display: flex;
    gap: 8px;
  }
  .ep-fields .ep-host {
    min-width: 130px;
  }
  .ep-fields .grow {
    flex: 1;
    min-width: 140px;
  }
  .arrow-word {
    padding-bottom: 8px;
    font-weight: 500;
  }
  .add-actions {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .chain-host {
    margin: 12px 0 4px;
    font-size: 13px;
    font-weight: 600;
  }
  .chains {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 6px;
  }
  .chains li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 8px;
  }
  .chains a {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  .arrow {
    color: var(--murk);
  }
  .alone-row {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .alone-chip {
    display: inline-flex;
    gap: 6px;
    align-items: center;
    max-width: 220px;
  }
  .seg {
    display: inline-flex;
    gap: 2px;
    margin-right: 8px;
  }
  .note {
    display: flex;
    gap: 6px;
    align-items: baseline;
    flex-wrap: wrap;
    padding: 0 4px;
  }
  .note.warn {
    color: var(--signal-text);
  }
  .loop {
    display: flex;
    gap: 10px;
    color: var(--signal-text);
  }
  .empty {
    display: grid;
    gap: 8px;
    padding: 12px 4px;
  }
  .empty .meta {
    max-width: 64ch;
  }
  .graph-card {
    display: grid;
    gap: 12px;
  }
  .toolbar-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .filters {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }
  .chip {
    height: 28px;
    padding: 0 10px;
    border-radius: var(--r-sm);
    border: 0;
    background: var(--well);
    box-shadow: inset 0 0 0 1px var(--rope-strong);
    color: var(--mist);
    font: 500 12px var(--font);
    cursor: pointer;
  }
  .chip:hover {
    color: var(--foam);
    box-shadow: inset 0 0 0 1px var(--rope-stronger);
  }
  .chip.on {
    background: var(--primary-wash);
    color: var(--foam);
    box-shadow: inset 0 0 0 1px var(--primary);
  }
  .legend {
    display: flex;
    gap: 12px;
    flex-wrap: wrap;
    align-items: center;
    font-size: 12px;
  }
  .legend span {
    display: inline-flex;
    gap: 6px;
    align-items: center;
  }
  .graph-viewport {
    position: relative;
    overflow: hidden;
    min-height: 280px;
    border-radius: var(--r-md);
    background: var(--well);
    box-shadow: inset 0 0 0 1px var(--rope);
    cursor: grab;
    touch-action: none;
    user-select: none;
  }
  .graph-viewport.panning {
    cursor: grabbing;
  }
  .graph-toolbar {
    position: absolute;
    top: 10px;
    right: 10px;
    z-index: 3;
    display: inline-flex;
    gap: 4px;
    padding: 4px;
    border-radius: var(--r-md);
    background: var(--pier-raised);
    box-shadow: 0 0 0 1px var(--rope-strong);
  }
  .graph {
    display: block;
    min-width: 100%;
  }
  .e {
    fill: none;
    stroke-width: 1.5;
    pointer-events: none;
  }
  .e.manual {
    stroke: var(--mist);
    stroke-width: 2;
  }
  .e.detected {
    stroke: var(--haze);
    stroke-dasharray: 6 4;
  }
  .e.implicit {
    stroke: var(--rope-stronger);
    stroke-width: 1;
    stroke-dasharray: 2 4;
  }
  .e.ignored {
    stroke: var(--murk);
    stroke-dasharray: 2 4;
    opacity: 0.7;
  }
  .e.hi-up {
    stroke: var(--primary);
    stroke-width: 2.25;
  }
  .e.hi-down {
    stroke: var(--signal);
    stroke-width: 2.25;
  }
  .e.selected {
    stroke: var(--primary);
    stroke-width: 2.5;
  }
  .edge-hit {
    fill: none;
    stroke: transparent;
    stroke-width: 14;
    cursor: pointer;
  }
  .arrow {
    fill: var(--haze);
  }
  .arrow-up {
    fill: var(--primary);
  }
  .arrow-down {
    fill: var(--signal);
  }
  .node {
    cursor: pointer;
    transition: opacity 150ms cubic-bezier(0.23, 1, 0.32, 1);
  }
  .edge-group {
    transition: opacity 150ms cubic-bezier(0.23, 1, 0.32, 1);
  }
  .node.faded,
  .edge-group.faded {
    opacity: 0.2;
  }
  .box {
    fill: var(--pier-raised);
    stroke: var(--rope-stronger);
    stroke-width: 1;
  }
  .box.down {
    stroke: var(--adrift);
  }
  .box.degraded,
  .box.maintenance {
    stroke: var(--signal);
  }
  .box.loop {
    stroke-dasharray: 4 3;
  }
  .box.host-box-node {
    fill: var(--well);
    stroke-width: 1.5;
  }
  .node:hover .box,
  .node:focus-visible .box,
  .node.pinned .box {
    stroke: var(--primary);
    stroke-width: 2;
  }
  .node.blast .box {
    stroke: var(--signal);
    stroke-width: 1.75;
  }
  .node.upstream .box {
    stroke: var(--primary-text);
    stroke-width: 1.75;
  }
  .st {
    fill: var(--becalmed);
  }
  .st.up {
    fill: var(--afloat);
  }
  .st.down {
    fill: var(--adrift);
  }
  .st.degraded,
  .st.maintenance {
    fill: var(--signal);
  }
  .nname {
    fill: var(--foam);
    font: 500 13px var(--font);
  }
  .nstat {
    fill: var(--haze);
    font: 400 11px var(--font);
    font-variant-numeric: tabular-nums;
  }
  .hbox {
    fill: var(--pier);
    stroke: var(--rope-strong);
    stroke-width: 1;
  }
  .host-box.offline .hbox {
    stroke-dasharray: 4 3;
    opacity: 0.75;
  }
  .hst {
    fill: var(--becalmed);
  }
  .hst.up {
    fill: var(--afloat);
  }
  .hname {
    fill: var(--foam);
    font: 600 12px var(--font);
  }
  .hkind {
    fill: var(--haze);
    font: 500 11px var(--font);
  }
  .floating-panel {
    position: absolute;
    left: 12px;
    bottom: 12px;
    z-index: 4;
    width: min(340px, calc(100% - 24px));
    max-height: calc(100% - 24px);
    overflow-y: auto;
    padding: 12px 14px;
    border-radius: var(--r-card);
    background: var(--pier-raised);
    box-shadow: 0 0 0 1px var(--rope-stronger);
    display: grid;
    gap: 10px;
    cursor: default;
  }
  .fp-head {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 8px;
  }
  .fp-title {
    font-size: 14px;
    font-weight: 600;
    color: var(--foam);
  }
  .fp-sub {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 4px;
    flex-wrap: wrap;
  }
  .fp-section {
    display: grid;
    gap: 6px;
    padding-top: 8px;
    border-top: 1px solid var(--rope);
  }
  .fp-sec-lbl {
    font-size: 11px;
    font-weight: 600;
    color: var(--haze);
    font-variant-numeric: tabular-nums;
  }
  .fp-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .fp-chip {
    border: 0;
    border-radius: var(--r-sm);
    padding: 3px 8px;
    font: 500 12px var(--font);
    background: var(--well);
    color: var(--foam);
    box-shadow: inset 0 0 0 1px var(--rope-strong);
    cursor: pointer;
  }
  .fp-chip.direct {
    box-shadow: inset 0 0 0 1px var(--primary);
  }
  .fp-chip.blast-direct {
    box-shadow: inset 0 0 0 1px var(--signal);
  }
  .fp-chip.transitive {
    color: var(--mist);
  }
  .fp-field {
    display: grid;
    gap: 4px;
  }
  .fp-foot {
    display: flex;
    gap: 8px;
    align-items: center;
    padding-top: 4px;
  }
  .list {
    padding: 4px 0;
  }
  .row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
    padding: 8px 14px;
  }
  .row + .row {
    border-top: 1px solid var(--rope);
  }
  .row.dim {
    opacity: 0.68;
  }
  .row-main {
    display: grid;
    gap: 4px;
    min-width: 0;
    flex: 1 1 260px;
  }
  .row-actions {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .auto-sel {
    width: auto;
    height: 28px;
    padding: 0 8px;
    font-size: 12px;
  }
  .danger-btn {
    color: var(--adrift-text, var(--adrift));
  }
  .pair {
    display: flex;
    gap: 8px;
    align-items: center;
    flex-wrap: wrap;
    overflow-wrap: anywhere;
  }
  .sub {
    font-size: 12px;
    color: var(--haze);
    overflow-wrap: anywhere;
  }
  @media (prefers-reduced-motion: reduce) {
    .node,
    .edge-group {
      transition: none;
    }
  }
  @media (max-width: 640px) {
    .graph-card {
      display: none;
    }
    .row {
      padding: 12px 14px;
    }
  }
</style>
