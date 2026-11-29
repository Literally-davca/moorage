<script lang="ts">
  import { untrack } from 'svelte';
  import { api, engineLabel, formatBytes, statusLabel, type AutoRollback, type Check, type ContainerInfo, type HostInfo, type Op, type StackSummary, type Trial } from '../lib/api';
  import { app, canEdit, currentHost, isAdmin, link, setHost, userPrefs } from '../lib/state.svelte';
  import { lockTooltip } from '../lib/locks';
  import { checkStatusLabel } from '../lib/checks';
  import Icon from '../lib/Icon.svelte';
  import { animateNumber } from '../lib/motion';
  import SkeletonCards from '../lib/SkeletonCards.svelte';
  import ServiceLinksCard from './ServiceLinksCard.svelte';
  import MetricChart from '../lib/MetricChart.svelte';
  import Confirm from '../lib/Confirm.svelte';
  import ProblemsSummary from './ProblemsSummary.svelte';
  import BulkActions from './BulkActions.svelte';
  import OpPanel from './OpPanel.svelte';
  import TerminalPanel from './TerminalPanel.svelte';

  let { stacks, host }: { stacks: StackSummary[] | null; host: HostInfo | null } = $props();

  let checks = $state<Check[]>([]);
  let updateCount = $state(0);
  let rollbacks = $state<AutoRollback[]>([]);
  let standalone = $state<ContainerInfo[]>([]);
  let ctrOp = $state<Op | null>(null);
  let ctrErr = $state('');
  let beszelUrl = $state('');
  let openHostTerm = $state(false);
  let standaloneTerm = $state<{ id: string; name: string } | null>(null);

  const curEntry = $derived(currentHost());
  const canManageExternal = $derived(canEdit() && !!host?.locks?.manageExternal);
  const canHostTerminal = $derived(isAdmin() && !!host?.locks?.hostTerminal && !host?.locks?.readOnly && !curEntry?.readOnly);
  const canContainerTerminal = $derived(isAdmin() && (!!host?.locks?.terminal || !!curEntry?.terminal) && !host?.locks?.readOnly && !curEntry?.readOnly);

  async function loadStandalone() {
    try {
      const all = await api.containers();
      standalone = all.filter((c) => c.standalone);
    } catch {
      standalone = [];
    }
  }

  async function runStandaloneAction(id: string, action: string) {
    ctrErr = '';
    try {
      ctrOp = await api.containerAction(id, action);
    } catch (e) {
      ctrErr = (e as Error).message;
    }
  }

  async function loadExtras() {
    try {
      checks = await api.checks();
    } catch {
      checks = [];
    }
    try {
      rollbacks = await api.autoRollbacks();
    } catch {
      rollbacks = [];
    }
    try {
      const ov = await api.updates();
      let n = 0;
      const per: Record<string, number> = {};
      for (const st of ov.stacks ?? []) {
        for (const svc of st.services ?? []) {
          if (svc.status === 'update-available' || svc.status === 'pulled-not-applied' || svc.newerTag || svc.newerMajor) {
            n++;
            if (st.hostId === app.host) per[st.stack] = (per[st.stack] ?? 0) + 1;
          }
        }
      }
      updateCount = n;
      updatesByStack = per;
    } catch {
      updateCount = 0;
      updatesByStack = {};
    }
    api.sisterLinks()
      .then((sl) => (beszelUrl = sl.beszelUrl))
      .catch(() => {});
    api.stacksMemory()
      .then((m) => (memSeries = m))
      .catch(() => (memSeries = {}));
    api.trials()
      .then((t) => (trials = t.filter((x) => x.hostId === app.host)))
      .catch(() => (trials = []));
  }

  // M21J: stacks being tried, with what they use and the time left
  let trials = $state<Trial[]>([]);
  let trialBusy = $state('');
  let trialErr = $state('');
  let confirmRemove = $state<Trial | null>(null);
  let removeOpen = $state(false);
  function left(t: Trial): string {
    const h = (new Date(t.expiresAt).getTime() - Date.now()) / 3600000;
    return h <= 0 ? 'time ran out' : h < 1 ? `ends in ${Math.max(1, Math.round(h * 60))} min` : `ends in ${Math.round(h)} h`;
  }
  async function keep(t: Trial) {
    trialBusy = t.stack;
    trialErr = '';
    try {
      const r = await api.keepTrial(t.hostId, t.stack);
      if (r.op) ctrOp = r.op;
      if (r.deployError) trialErr = r.deployError;
      trials = trials.filter((x) => x !== t);
    } catch (e) {
      trialErr = (e as Error).message;
    } finally {
      trialBusy = '';
    }
  }
  async function removeTrial(t: Trial) {
    trialBusy = t.stack;
    trialErr = '';
    try {
      const r = await api.removeTrial(t.hostId, t.stack);
      ctrOp = r.op;
      trials = trials.filter((x) => x !== t);
    } catch (e) {
      trialErr = (e as Error).message;
    } finally {
      trialBusy = '';
    }
  }

  // M21I: each stack's memory over 24 h (hourly points) for the curve on its tile
  let memSeries = $state<Record<string, number[]>>({});
  function spark(vals: number[]): string {
    const top = Math.max(...vals) * 1.1 || 1;
    return vals.map((v, i) => `${((i / (vals.length - 1)) * 100).toFixed(1)},${(28 - (v / top) * 26).toFixed(1)}`).join(' ');
  }

  // M23 (item 4): concurrent stack counts across connected hosts every 30 s
  let hostCounts = $state<Record<string, { up: number; total: number }>>({});
  async function loadHostCounts() {
    if (app.hosts.length <= 1) return;
    const connected = app.hosts.filter((h) => h.connected);
    if (connected.length === 0) return;
    const res = await Promise.allSettled(connected.map((h) => api.stacks(h.id)));
    const next: Record<string, { up: number; total: number }> = { ...hostCounts };
    connected.forEach((h, i) => {
      const r = res[i];
      if (r.status === 'fulfilled' && !r.value.error) {
        const list = r.value.stacks ?? [];
        next[h.id] = { up: list.filter((s) => s.status === 'up').length, total: list.length };
      }
    });
    hostCounts = next;
  }

  $effect(() => {
    const key = app.hosts.map((h) => `${h.id}:${h.connected ? 1 : 0}`).join(',');
    if (app.hosts.length <= 1) return;
    void key;
    untrack(() => {
      void loadHostCounts();
    });
    const t = setInterval(() => {
      if (!document.hidden) void loadHostCounts();
    }, 30000);
    return () => clearInterval(t);
  });

  $effect(() => {
    void app.host;
    untrack(() => {
      void loadExtras();
      void loadStandalone();
    });
    const t = setInterval(() => {
      if (!document.hidden) {
        void loadExtras();
        void loadStandalone();
      }
    }, 30000);
    return () => clearInterval(t);
  });

  const attentionStacks = $derived((stacks ?? []).filter((s) => s.status === 'down' || s.status === 'degraded'));
  const attentionChecks = $derived(checks.filter((c) => c.enabled && (c.state.status === 'down' || c.state.status === 'pending')));
  const startWarnings = $derived(isAdmin() ? (app.nav?.startWarnings ?? []) : []);
  const attentionCount = $derived(attentionStacks.length + attentionChecks.length + startWarnings.length);
  const runningCount = $derived((stacks ?? []).filter((s) => s.status === 'up').length);
  // M23 (C2/C3/C4): first-load stagger (<=12), status-change flash only when status changes, smooth count tween
  let firstLoad = $state(true);
  let flashed = $state<Record<string, boolean>>({});
  let prevHostKey = '';
  let prevStackStatus = new Map<string, string>();
  let shownRunning = $state(0);

  $effect(() => {
    const target = runningCount;
    const cur = untrack(() => shownRunning);
    return animateNumber(cur, target, 200, (v) => (shownRunning = v));
  });

  $effect(() => {
    const h = app.host;
    const list = stacks;
    if (h !== prevHostKey) {
      prevHostKey = h;
      prevStackStatus = new Map();
      firstLoad = true;
    }
    if (!list) return;
    const nextFlash: string[] = [];
    const nextMap = new Map<string, string>();
    for (const s of list) {
      nextMap.set(s.name, s.status);
      const old = prevStackStatus.get(s.name);
      if (old !== undefined && old !== s.status) nextFlash.push(s.name);
    }
    prevStackStatus = nextMap;
    if (firstLoad) {
      setTimeout(() => (firstLoad = false), 320);
    }
    if (nextFlash.length > 0) {
      untrack(() => {
        const up = { ...flashed };
        for (const n of nextFlash) up[n] = true;
        flashed = up;
        setTimeout(() => {
          const cleared = { ...flashed };
          for (const n of nextFlash) delete cleared[n];
          flashed = cleared;
        }, 260);
      });
    }
  });

  // M21D (Home mix): the stacks as tiles or a list (remembered per user), with filter chips
  let updatesByStack = $state<Record<string, number>>({});
  let view = $state<'tiles' | 'list'>(userPrefs().homeView === 'list' ? 'list' : 'tiles');
  type Filter = 'all' | 'problems' | 'updates' | 'stopped';
  let filter = $state<Filter>('all');
  const isProblem = (s: StackSummary) => s.status === 'down' || s.status === 'degraded';
  const matches: Record<Filter, (s: StackSummary) => boolean> = {
    all: () => true,
    problems: isProblem,
    updates: (s) => (updatesByStack[s.name] ?? 0) > 0,
    stopped: (s) => s.status === 'stopped' || s.status === 'inactive',
  };
  const chips = $derived(
    (['all', 'problems', 'updates', 'stopped'] as Filter[])
      .map((f) => ({ f, n: (stacks ?? []).filter(matches[f]).length }))
      .filter((c) => c.f === 'all' || c.n > 0 || c.f === filter),
  );
  const shownStacks = $derived((stacks ?? []).filter(matches[filter]));
  const chipLabel: Record<Filter, string> = { all: 'All', problems: 'Problems', updates: 'Updates', stopped: 'Stopped' };

  async function setView(v: 'tiles' | 'list') {
    view = v;
    try {
      const p = { ...userPrefs(), homeView: v === 'list' ? ('list' as const) : undefined };
      await api.savePreferences(p);
      if (app.user) app.user.preferences = p;
    } catch {
      /* the view still switches for now */
    }
  }
  const stackHref = (s: StackSummary) => link('stacks/' + encodeURIComponent(s.name));
  const hostLabel = (u: string) => u.replace(/^https?:\/\//, '').replace(/\/$/, '');

  async function ackRollback(id: number) {
    try {
      await api.ackAutoRollback(id);
      rollbacks = rollbacks.filter((r) => r.id !== id);
    } catch {
      /* ignore */
    }
  }


  function offlineAge(iso?: string): string {
    if (!iso) return 'never';
    const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
    if (s < 3600) return `${Math.max(1, Math.round(s / 60))} min`;
    if (s < 86400) return `${Math.round(s / 3600)} h`;
    return `${Math.round(s / 86400)} d`;
  }
</script>

<!-- M21D / M23 (item 4): every host at the top, only with 2+ hosts; a click switches host -->
{#if app.hosts.length > 1}
  <nav class="hostrow" aria-label="Hosts">
    {#each app.hosts as h (h.id)}
      {@const counts = hostCounts[h.id]}
      <button type="button" class="hostchip" class:on={h.id === app.host} aria-pressed={h.id === app.host} onclick={() => setHost(h.id)}>
        <span class="dot {h.connected ? 'up' : 'offline'}"></span>
        <strong>{h.name}</strong>
        <span class="host-tag">{h.kind === 'local' ? 'hub' : 'agent'}</span>
        {#if h.readOnly}<span class="host-tag ro" title="Read-only"><Icon name="lock" /> RO</span>{/if}
        {#if h.connected}
          {#if counts}
            <span class="host-stat num" class:all={counts.total > 0 && counts.up === counts.total} class:partial={counts.total > 0 && counts.up < counts.total}>
              {counts.up}/{counts.total} up
            </span>
          {:else}
            <span class="host-stat num">–</span>
          {/if}
        {:else}
          <span class="host-stat offline num">offline · {offlineAge(h.lastSeen)}</span>
        {/if}
      </button>
    {/each}
  </nav>
{/if}

{#if stacks !== null && stacks.length === 0}
  <section class="card empty">
    <span class="mark"><Icon name="anchor" /></span>
    <h1>Add your first stack</h1>
    <p>
      A stack is a folder with a <code>compose.yaml</code> in
      <code>{host?.stacksDir ?? '/opt/stacks'}</code>. Create one here, or copy existing folders there and they show up on
      their own.
    </p>
    {#if canEdit()}<a class="btn btn-primary" href={link('new')}><Icon name="plus" /> Create stack</a>{/if}
  </section>
{:else if stacks !== null}
  <div class="home fade-content">

    {#if rollbacks.length > 0}
      <section class="card card-pad rollback-banner" role="alert">
        {#each rollbacks as rb (rb.id)}
          <div class="rb-row">
            <div class="rb-main">
              <Icon name="alert" />
              <div>
                <strong>Auto-rollback triggered on <a href={`#/h/${encodeURIComponent(rb.hostId)}/stacks/${encodeURIComponent(rb.stack)}`}>{rb.stack}</a></strong>
                <div class="meta">Check <code>{rb.checkName}</code> failed after auto-update ({rb.reason}). Rolled back and switched update policy to notify.</div>
              </div>
            </div>
            {#if canEdit()}
              <button type="button" class="btn" onclick={() => ackRollback(rb.id)}>Acknowledge</button>
            {/if}
          </div>
        {/each}
      </section>
    {/if}

    <section class="card card-pad">
      <div class="head-row">
        <div>
          <h1 class="title">{host?.name ?? 'Host'}</h1>
          <p class="meta">
            {[`${stacks.length} stacks (${shownRunning} up)`, engineLabel(host), host?.hostIp, host?.stacksDir].filter(Boolean).join(' · ')}
          </p>
          {#if host?.resources}
            <p class="meta res">
              {#each host.resources.disks as d (d.path)}
                <span class="res-item" class:warn={d.usedPct >= 85} class:bad={d.usedPct >= 95} title={`${d.label} (${d.path}): ${formatBytes(d.free)} free of ${formatBytes(d.total)}`}>
                  <span class="bar"><span style:width={Math.min(100, d.usedPct) + '%'}></span></span>
                  {d.label} {Math.round(d.usedPct)} %
                </span>
              {/each}
              {#if host.resources.memTotal}
                <span class="res-item" class:warn={(host.resources.memUsedPct ?? 0) >= 90} title={`${formatBytes(host.resources.memAvailable ?? 0)} available of ${formatBytes(host.resources.memTotal)}`}>
                  <span class="bar"><span style:width={Math.min(100, host.resources.memUsedPct ?? 0) + '%'}></span></span>
                  Memory {Math.round(host.resources.memUsedPct ?? 0)} %
                </span>
              {/if}
            </p>
          {/if}
        </div>
        <div class="svc-urls">
          {#if isAdmin()}
            <button
              type="button"
              class="btn"
              disabled={!canHostTerminal}
              title={
                canHostTerminal
                  ? 'Open interactive shell in the host OS'
                  : lockTooltip('hostTerminal', 'MOORAGE_HOST_TERMINAL', false, host?.locks?.reasons ?? curEntry?.locks?.reasons, !!(host?.locks?.readOnly || curEntry?.readOnly))
              }
              onclick={() => (openHostTerm = !openHostTerm)}
            >
              <Icon name={canHostTerminal ? 'terminal' : 'lock'} /> Host terminal
            </button>
          {/if}
          {#if beszelUrl}
            <a class="btn" href={beszelUrl} target="_blank" rel="noopener noreferrer">Open in Beszel <Icon name="external" /></a>
          {/if}
          {#if canEdit()}
            <a class="btn" href={link('new')}><Icon name="plus" /> New stack</a>
          {/if}
        </div>
      </div>

      <details class="hist">
        <summary class="meta">Resource history</summary>
        <MetricChart />
      </details>

      {#if updateCount > 0}
        <p class="upd-row meta">
          <Icon name="cloudDown" />
          <a href="#/updates">{updateCount} image {updateCount === 1 ? 'update' : 'updates'} available</a>
        </p>
      {/if}
    </section>

    <!-- M21D: what needs me comes first, as its own card; hidden when all is fine -->
    {#if attentionCount > 0}
      <section class="card card-pad attention">
        <div class="sec-head">
          <h2 class="section-title">Needs attention</h2>
          <span class="meta num">{attentionCount}</span>
        </div>
        <ul class="rows">
          {#each startWarnings as w (w)}
            <li>
              <a class="row-link" href="#/settings/general">
                <span class="dot degraded"></span>
                <span class="n">{w}</span>
                <span class="badge degraded">Config</span>
                <span class="meta">Settings</span>
              </a>
            </li>
          {/each}
          {#each attentionStacks as s (s.name)}
            <li>
              <a class="row-link" href={link('stacks/' + encodeURIComponent(s.name))}>
                <span class="dot {s.status}"></span>
                <span class="n">{s.name}</span>
                <span class="badge {s.status}">{statusLabel[s.status]}</span>
                <span class="meta num">{s.running}/{s.total} running</span>
              </a>
            </li>
          {/each}
          {#each attentionChecks as c (c.id)}
            <li>
              <a class="row-link" href={'#/checks/' + c.id}>
                <span class="dot {c.state.status}"></span>
                <span class="n">{c.name}</span>
                <span class="badge {c.state.status}">{checkStatusLabel[c.state.status]}</span>
                <span class="meta">{c.stack ? c.stack : c.kind}</span>
              </a>
            </li>
          {/each}
        </ul>
      </section>
    {/if}

    {#if trials.length > 0}
      <section class="card card-pad" aria-label="Trying">
        {#if trialErr}<p class="error-text" role="alert">{trialErr}</p>{/if}
        <ul class="rows">
          {#each trials as t (t.stack)}
            <li class="trial-row">
              <span class="try">Trying</span>
              <a class="n" href={link('stacks/' + encodeURIComponent(t.stack))}>{t.stack}</a>
              <span class="meta num">
                {t.memNow ? formatBytes(t.memNow) : '–'} of {t.memLimit} · peak {formatBytes(t.memMax)} · CPU peak {Math.round(t.cpuMax)} % ·
                <span class:warnt={t.stopped}>{t.stopped ? 'stopped, time ran out' : left(t)}</span>
              </span>
              {#if isAdmin()}
                <button type="button" class="btn btn-sm btn-primary" disabled={!!trialBusy} onclick={() => keep(t)}>Keep</button>
                <button type="button" class="btn btn-sm" disabled={!!trialBusy} onclick={() => ((confirmRemove = t), (removeOpen = true))}>Remove</button>
              {/if}
            </li>
          {/each}
        </ul>
      </section>
    {/if}

    {#if stacks.length > 0}
      <section class="stacks" aria-label="Stacks">
        <div class="stacks-bar">
          <div class="chips" role="group" aria-label="Filter stacks">
            {#each chips as c (c.f)}
              <button type="button" class="chip" class:on={filter === c.f} aria-pressed={filter === c.f} onclick={() => (filter = c.f)}>
                {chipLabel[c.f]} <span class="num">{c.n}</span>
              </button>
            {/each}
          </div>
          <div class="seg" role="group" aria-label="Stacks view">
            <button type="button" class:on={view === 'tiles'} aria-pressed={view === 'tiles'} onclick={() => setView('tiles')}>Tiles</button>
            <button type="button" class:on={view === 'list'} aria-pressed={view === 'list'} onclick={() => setView('list')}>List</button>
          </div>
        </div>
        {#if shownStacks.length === 0}
          <p class="meta">No stack matches this filter.</p>
        {:else if view === 'tiles'}
          <ul class="tiles">
            {#each shownStacks as s, i (s.name)}
              <li
                class="card tile"
                class:bad={isProblem(s)}
                class:row-flash={!!flashed[s.name]}
                class:stagger-item={firstLoad && i < 12}
                style={firstLoad && i < 12 ? `--stagger-d:${i * 18}ms` : undefined}
              >
                <a class="tile-name" href={stackHref(s)}>
                  <span class="dot {s.status}"></span>
                  <strong>{s.displayName || s.name}</strong>
                  <span class="badge {s.status}">{s.status === 'up' ? statusLabel.up : `${s.running}/${s.total}`}</span>
                </a>
                {#if s.urls?.length}
                  <a class="tile-url meta" href={s.urls[0]} target="_blank" rel="noopener noreferrer">{hostLabel(s.urls[0])} <Icon name="external" /></a>
                {/if}
                {#if (memSeries[s.name]?.length ?? 0) > 1}
                  {@const vals = memSeries[s.name]}
                  <svg class="spark" viewBox="0 0 100 30" preserveAspectRatio="none" role="img" aria-label="RAM over 24 h, now {formatBytes(vals[vals.length - 1])}">
                    <polyline points={spark(vals)} />
                  </svg>
                  <span class="meta num">RAM {formatBytes(vals[vals.length - 1])}</span>
                {/if}
                {#if updatesByStack[s.name]}
                  <a class="upd" href="#/updates">{updatesByStack[s.name]} {updatesByStack[s.name] === 1 ? 'update' : 'updates'}</a>
                {/if}
              </li>
            {/each}
          </ul>
        {:else}
          <ul class="card rows list">
            {#each shownStacks as s, i (s.name)}
              <li
                class:row-flash={!!flashed[s.name]}
                class:stagger-item={firstLoad && i < 12}
                style={firstLoad && i < 12 ? `--stagger-d:${i * 18}ms` : undefined}
              >
                <a class="row-link" href={stackHref(s)}>
                  <span class="dot {s.status}"></span>
                  <span class="n">{s.displayName || s.name}</span>
                  <span class="badge {s.status}">{statusLabel[s.status]}</span>
                  <span class="meta num">{s.running}/{s.total} running</span>
                  {#if s.urls?.length}<span class="meta grow-url">{hostLabel(s.urls[0])}</span>{/if}
                  {#if updatesByStack[s.name]}<span class="upd">{updatesByStack[s.name]} {updatesByStack[s.name] === 1 ? 'update' : 'updates'}</span>{/if}
                </a>
              </li>
            {/each}
          </ul>
        {/if}
      </section>
    {/if}

    {#if openHostTerm && canHostTerminal}
      {#key app.host}
        <TerminalPanel
          mode="host"
          hostId={app.host}
          hostName={host?.name ?? curEntry?.name ?? app.host}
          onClose={() => (openHostTerm = false)}
        />
      {/key}
    {/if}

    {#if standaloneTerm && canContainerTerminal}
      {#key standaloneTerm.id}
        <TerminalPanel
          mode="container"
          containerId={standaloneTerm.id}
          containerName={standaloneTerm.name}
          onClose={() => (standaloneTerm = null)}
        />
      {/key}
    {/if}

    <ServiceLinksCard {stacks} />
    <ProblemsSummary />
    {#if stacks}<BulkActions {stacks} />{/if}

    {#if standalone.length > 0}
      <section class="card card-pad" aria-label="Standalone containers">
        <div class="sec-head">
          <h2 class="section-title">Standalone containers</h2>
          <span class="meta">
            {canManageExternal ? 'Managed via Docker API' : 'Set MOORAGE_MANAGE_EXTERNAL=true on this host to control'}
          </span>
        </div>
        {#if ctrErr}<p class="error-text" role="alert">{ctrErr}</p>{/if}
        {#if ctrOp}
          {#key ctrOp.id}
            <OpPanel op={ctrOp} onDone={() => void loadStandalone()} onClose={() => (ctrOp = null)} />
          {/key}
        {/if}
        <ul class="rows">
          {#each standalone as c (c.id)}
            <li class="svc-row">
              <div class="svc-name">
                <span class="dot {c.state === 'running' ? 'up' : c.exitCode ? 'down' : ''}"></span>
                <div>
                  <div class="n">{c.name}</div>
                  <div class="meta mono">{c.image} · {c.status}</div>
                </div>
              </div>
              {#if isAdmin() || canManageExternal}
                <div class="svc-urls">
                  {#if isAdmin() && c.state === 'running'}
                    <button
                      type="button"
                      class="btn btn-sm"
                      disabled={!canContainerTerminal}
                      title={
                        canContainerTerminal
                          ? 'Open container shell'
                          : host?.locks?.readOnly || curEntry?.readOnly
                            ? 'Host is read-only (MOORAGE_READ_ONLY=true)'
                            : 'Set MOORAGE_TERMINAL=true on this host to enable container terminal'
                      }
                      onclick={() => (standaloneTerm = { id: c.id, name: c.name })}
                    >
                      <Icon name={canContainerTerminal ? 'terminal' : 'lock'} /> Terminal
                    </button>
                  {/if}
                  {#if canManageExternal}
                    {#if c.state === 'running'}
                      <button type="button" class="btn btn-sm" onclick={() => runStandaloneAction(c.id, 'restart')}><Icon name="refresh" /> Restart</button>
                      <button type="button" class="btn btn-sm" onclick={() => runStandaloneAction(c.id, 'stop')}><Icon name="stop" /> Stop</button>
                    {:else}
                      <button type="button" class="btn btn-sm" onclick={() => runStandaloneAction(c.id, 'start')}><Icon name="play" /> Start</button>
                    {/if}
                    <button type="button" class="btn btn-sm" onclick={() => runStandaloneAction(c.id, 'recreate')} title="Pull latest image and recreate keeping container settings"><Icon name="cloudDown" /> Pull &amp; recreate</button>
                  {/if}
                </div>
              {/if}
            </li>
          {/each}
        </ul>
      </section>
    {/if}

  </div>
{:else}
  <div class="home" aria-busy="true" aria-label="Loading host">
    <section class="card card-pad" style="display:grid;gap:10px">
      <div style="display:flex;justify-content:space-between;align-items:center;gap:12px">
        <span class="skeleton" style="height:18px;width:160px"></span>
        <span class="skeleton" style="height:24px;width:96px;border-radius:var(--r-md)"></span>
      </div>
      <span class="skeleton" style="height:12px;width:55%"></span>
    </section>
    <SkeletonCards count={6} />
  </div>
{/if}

<Confirm bind:open={removeOpen} title="Remove {confirmRemove?.stack}?" danger confirmLabel="Remove"
  body="Takes the trial stack down, deletes its volumes and its folder. The compose files stay in the version history."
  onConfirm={() => { if (confirmRemove) void removeTrial(confirmRemove); }} />

<style>
  .home {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 12px;
  }
  .head-row {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 12px;
    flex-wrap: wrap;
  }
  .sec-head {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 12px;
    margin-bottom: 8px;
  }
  .empty {
    display: grid;
    justify-items: start;
    gap: 12px;
    padding: 40px;
    max-width: 640px;
  }
  .mark {
    width: 40px;
    height: 40px;
    border-radius: 12px;
    background: var(--buoy-wash);
    color: var(--buoy-text);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 22px;
  }
  .empty h1,
  .title {
    font-size: 22px;
    font-weight: 600;
    letter-spacing: -0.015em;
  }
  .empty p {
    color: var(--mist);
    max-width: 52ch;
  }
  .empty .btn {
    margin-top: 8px;
  }
  .hostrow {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    margin-bottom: 14px;
  }
  .hostchip {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    padding: 8px 12px;
    border: 0;
    border-radius: var(--r-lg);
    background: var(--pier);
    box-shadow: inset 0 0 0 1px var(--rope);
    color: var(--foam);
    font: inherit;
    font-size: 13px;
    cursor: pointer;
    transition: transform 140ms var(--ease-out), box-shadow 150ms var(--ease-out);
  }
  .hostchip:hover {
    box-shadow: inset 0 0 0 1px var(--rope-stronger);
  }
  .hostchip:active {
    transform: scale(0.98);
  }
  .hostchip .dot {
    transition: background-color 200ms var(--ease-out);
  }
  .hostchip.on {
    box-shadow: inset 0 0 0 2px var(--buoy);
  }
  .host-tag {
    padding: 1px 6px;
    border-radius: var(--r-sm);
    background: var(--well);
    color: var(--haze);
    font-size: 10px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }
  .host-tag.ro {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    background: var(--signal-wash);
    color: var(--signal-text);
  }
  .host-stat {
    color: var(--haze);
    font-size: 12px;
    transition: color 200ms var(--ease-out), opacity 200ms var(--ease-out);
  }
  .host-stat.all {
    color: var(--afloat-text);
  }
  .host-stat.partial {
    color: var(--signal-text);
  }
  .host-stat.offline {
    color: var(--haze);
  }
  .stacks {
    display: grid;
    gap: 10px;
  }
  .stacks-bar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .chips {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }
  .chip {
    display: inline-flex;
    gap: 6px;
    align-items: center;
    height: 28px;
    padding: 0 12px;
    border: 0;
    border-radius: 999px;
    background: transparent;
    box-shadow: inset 0 0 0 1px var(--rope-stronger);
    color: var(--mist);
    font: 500 12px var(--font);
    cursor: pointer;
  }
  .chip.on {
    background: var(--buoy-wash);
    box-shadow: none;
    color: var(--foam);
  }
  .chip .num {
    color: var(--haze);
  }
  .seg {
    display: inline-flex;
    padding: 2px;
    border-radius: var(--r-md);
    background: var(--well);
  }
  .seg button {
    height: 26px;
    padding: 0 10px;
    border: 0;
    border-radius: var(--r-sm);
    background: transparent;
    color: var(--haze);
    font: 500 12px var(--font);
    cursor: pointer;
  }
  .seg button.on {
    background: var(--pier-raised);
    color: var(--foam);
  }
  .tiles {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
    gap: 10px;
  }
  .tile {
    display: grid;
    gap: 6px;
    align-content: start;
    padding: 12px 14px;
    transition: transform 150ms var(--ease-out), box-shadow 150ms var(--ease-out);
  }
  .tile:hover {
    box-shadow: inset 0 0 0 1px var(--rope-stronger);
  }
  .tile.bad {
    box-shadow: inset 0 0 0 1px var(--signal);
  }
  .tile-name {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--foam);
    text-decoration: none;
  }
  .tile-name strong {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .tile-url {
    display: inline-flex;
    gap: 4px;
    align-items: center;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .trial-row {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    padding: 4px 0;
  }
  .trial-row .n {
    flex: 0 1 auto;
    color: var(--foam);
  }
  .trial-row .meta {
    flex: 1;
  }
  .try {
    font-size: 11px;
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--buoy-wash);
    color: var(--buoy-text);
  }
  .warnt {
    color: var(--signal);
  }
  .spark {
    width: 100%;
    height: 30px;
    display: block;
  }
  .spark polyline {
    fill: none;
    stroke: var(--afloat);
    stroke-width: 1.5;
    vector-effect: non-scaling-stroke;
  }
  .tile.bad .spark polyline {
    stroke: var(--signal);
  }
  .hist {
    margin-top: 12px;
  }
  .hist summary {
    cursor: pointer;
    margin-bottom: 8px;
  }
  .upd {
    justify-self: start;
    font-size: 11px;
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--info-wash);
    color: var(--info-text);
    text-decoration: none;
  }
  .rows.list {
    padding: 6px 24px;
  }
  .grow-url {
    max-width: 30%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .rows {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .row-link {
    display: flex;
    align-items: center;
    gap: 12px;
    /* the hover fill reaches 12px into the card padding on both sides, never past it */
    width: calc(100% + 24px);
    min-height: 42px;
    padding: 6px 12px;
    margin: 0 -12px;
    border: 0;
    background: transparent;
    border-radius: var(--r-md);
    color: var(--foam);
    font: inherit;
    text-align: left;
    text-decoration: none;
    cursor: pointer;
  }
  .row-link:hover {
    background: var(--rope);
    text-decoration: none;
  }
  .n {
    font-weight: 500;
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .upd-row {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 12px;
    padding-top: 12px;
    border-top: 1px solid var(--rope);
  }
  .svc-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
    padding: 8px 0;
    border-top: 1px solid var(--rope);
  }
  .svc-row:first-child {
    border-top: 0;
  }
  .svc-name {
    display: inline-flex;
    align-items: center;
    gap: 10px;
    color: var(--foam);
    text-decoration: none;
    min-width: 0;
  }
  .svc-name:hover {
    text-decoration: underline;
  }
  .svc-urls {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 12px;
  }
  .res {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 14px;
    margin-top: 4px;
  }
  .res-item {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  .res-item .bar {
    width: 48px;
    height: 5px;
    border-radius: 3px;
    background: var(--rope-strong);
    overflow: hidden;
  }
  .res-item .bar span {
    display: block;
    height: 100%;
    background: var(--afloat);
    transition: width 220ms var(--ease-out);
  }
  .res-item.warn .bar span {
    background: var(--signal);
  }
  .res-item.bad .bar span {
    background: var(--adrift);
  }
  .rollback-banner {
    display: grid;
    gap: 10px;
    box-shadow: inset 3px 0 0 var(--signal);
  }
  .rb-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
  }
  .rb-main {
    display: flex;
    align-items: flex-start;
    gap: 10px;
  }
</style>
