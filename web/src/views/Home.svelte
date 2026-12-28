<script lang="ts">
  import { untrack } from 'svelte';
  import { api, engineLabel, formatBytes, type AutoRollback, type Check, type ContainerInfo, type HostInfo, type Op, type StackSummary, type Trial } from '../lib/api';
  import { app, canEdit, currentHost, isAdmin, link, setHost, userPrefs } from '../lib/state.svelte';
  import { lockTooltip } from '../lib/locks';
  import { t, type MessageKey } from '../lib/i18n/index.svelte';
  import Icon from '../lib/Icon.svelte';
  import { animateNumber } from '../lib/motion';
  import SkeletonCards from '../lib/SkeletonCards.svelte';
  import ServiceLinksCard from './ServiceLinksCard.svelte';
  import MetricChart from '../lib/MetricChart.svelte';
  import Confirm from '../lib/Confirm.svelte';
  import ProblemsSummary from './ProblemsSummary.svelte';
  import OpPanel from './OpPanel.svelte';
  import TerminalPanel from './TerminalPanel.svelte';
  import StackActionBar from './StackActionBar.svelte';

  let { stacks, host, onChanged }: { stacks: StackSummary[] | null; host: HostInfo | null; onChanged?: () => void } = $props();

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

  // Patch 9: the summary counts (checks / updates / rollbacks) load async.
  // Until the first load for this host finishes they show a skeleton, never
  // a guessed 0 or "All clear"; on refresh the previous numbers stay put
  // (marked busy) instead of blinking through zero, and a failed refresh
  // keeps them rather than resetting. extrasFailed blocks "All clear":
  // unknown is not clear.
  let extrasReady = $state(false);
  let extrasRefreshing = $state(false);
  let extrasFailed = $state(false);
  let extrasHost = '';

  async function loadExtras() {
    const hostAtStart = app.host;
    if (extrasHost !== hostAtStart) {
      extrasHost = hostAtStart;
      extrasReady = false;
      extrasFailed = false;
    }
    extrasRefreshing = true;
    const [checksR, rollbacksR, updatesR] = await Promise.allSettled([
      api.checks(),
      api.autoRollbacks(),
      api.updates(),
    ]);
    if (hostAtStart !== app.host) return; // switched hosts meanwhile
    let failed = false;
    if (checksR.status === 'fulfilled') checks = checksR.value;
    else failed = true;
    if (rollbacksR.status === 'fulfilled') rollbacks = rollbacksR.value;
    else failed = true;
    if (updatesR.status === 'fulfilled') {
      let n = 0;
      const per: Record<string, number> = {};
      for (const st of updatesR.value.stacks ?? []) {
        for (const svc of st.services ?? []) {
          if (svc.status === 'update-available' || svc.status === 'pulled-not-applied' || svc.newerTag || svc.newerMajor) {
            n++;
            if (st.hostId === app.host) per[st.stack] = (per[st.stack] ?? 0) + 1;
          }
        }
      }
      updateCount = n;
      updatesByStack = per;
    } else {
      failed = true;
    }
    extrasFailed = failed;
    extrasReady = true;
    extrasRefreshing = false;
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
  function left(tr: Trial): string {
    const h = (new Date(tr.expiresAt).getTime() - Date.now()) / 3600000;
    return h <= 0
      ? t('home.trialTimeOut')
      : h < 1
        ? t('home.trialEndsMinutes', { count: Math.max(1, Math.round(h * 60)) })
        : t('home.trialEndsHours', { count: Math.round(h) });
  }
  async function keep(tr: Trial) {
    trialBusy = tr.stack;
    trialErr = '';
    try {
      const r = await api.keepTrial(tr.hostId, tr.stack);
      if (r.op) ctrOp = r.op;
      if (r.deployError) trialErr = r.deployError;
      trials = trials.filter((x) => x !== tr);
    } catch (e) {
      trialErr = (e as Error).message;
    } finally {
      trialBusy = '';
    }
  }
  async function removeTrial(tr: Trial) {
    trialBusy = tr.stack;
    trialErr = '';
    try {
      const r = await api.removeTrial(tr.hostId, tr.stack);
      ctrOp = r.op;
      trials = trials.filter((x) => x !== tr);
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
  const degradedCount = $derived((stacks ?? []).filter((s) => s.status === 'degraded').length);
  const downCount = $derived((stacks ?? []).filter((s) => s.status === 'down').length);
  const stoppedCount = $derived((stacks ?? []).filter((s) => s.status === 'stopped' || s.status === 'inactive').length);
  // "All clear" only when really nothing is outstanding: no attention rows,
  // nothing stopped, no image updates, no unacknowledged rollbacks, and the
  // async counts actually loaded. Stopped/updates/rollbacks are named
  // instead of being hidden behind a green "All clear".
  const allClear = $derived(
    extrasReady && !extrasFailed && attentionCount === 0 && stoppedCount === 0 && updateCount === 0 && rollbacks.length === 0,
  );
  const notClearParts = $derived(
    [
      stoppedCount > 0 ? t('home.stoppedPart', { count: stoppedCount }) : '',
      updateCount > 0 ? t('home.updatePill', { count: updateCount }) : '',
      rollbacks.length > 0 ? t('home.rollbackPart', { count: rollbacks.length }) : '',
    ].filter(Boolean),
  );
  // Needs attention actions: restart a down/degraded stack right here (the
  // detail stays one click away for logs and the cause).
  let confirmRestart = $state<StackSummary | null>(null);
  let restartOpen = $state(false);
  async function restartStack(st: StackSummary) {
    ctrErr = '';
    try {
      ctrOp = await api.action(st.name, 'restart');
      onChanged?.();
    } catch (e) {
      ctrErr = (e as Error).message;
    }
  }
  const checkSince = (c: Check) =>
    c.state.since ? t('home.attentionSince', { when: new Date(c.state.since).toLocaleString() }) : '';
  // Select mode (bulk actions) lived in the stack sidebar until patch 7; the
  // rail replaced the sidebar, so it moves here next to the stack list.
  let selectMode = $state(false);
  let picked = $state<string[]>([]);
  let pickRunning = $state(false);
  const canSelect = $derived(isAdmin() && canEdit() && (stacks ?? []).some((x) => x.managed && !x.self));
  const selecting = $derived(selectMode && canSelect);
  $effect(() => {
    void app.host;
    selectMode = false;
    picked = [];
  });
  function togglePick(name: string) {
    picked = picked.includes(name) ? picked.filter((n) => n !== name) : [...picked, name];
  }
  const enabledChecks = $derived(checks.filter((c) => c.enabled));
  const checksUp = $derived(enabledChecks.filter((c) => c.state.status === 'up').length);
  const statusText = (status: StackSummary['status']) => t(`status.${status}` as MessageKey);
  const checkText = (status: Check['state']['status']) =>
    status === 'degraded' || status === 'pending' || status === 'unknown'
      ? t(`check.${status}` as MessageKey)
      : t(`status.${status}` as MessageKey);
  // M23 (C2/C3/C4): first-load stagger (<=12), status-change flash only when status changes, smooth count tween
  let firstLoad = $state(true);
  let flashed = $state<Record<string, boolean>>({});
  let prevHostKey = '';
  let prevStackStatus = new Map<string, string>();
  let shownRunning = $state(0);

  let shownSeeded = false;
  let shownHost = '';
  $effect(() => {
    if (app.host !== shownHost) {
      shownHost = app.host;
      shownSeeded = false;
    }
    if (stacks === null) return; // loading: keep the last number, don't tween through 0
    const target = runningCount;
    if (!shownSeeded) {
      shownSeeded = true;
      shownRunning = target; // first real value appears as-is, no count-up from 0
      return;
    }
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
  const rank = (s: StackSummary) =>
    isProblem(s) ? 0 : (updatesByStack[s.name] ?? 0) > 0 ? 1 : s.status === 'up' ? 2 : 3;
  const shownStacks = $derived(
    (stacks ?? [])
      .filter(matches[filter])
      .slice()
      .sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name)),
  );
  const chipLabel = $derived<Record<Filter, string>>({
    all: t('home.filterAll'),
    problems: t('home.filterProblems'),
    updates: t('home.filterUpdates'),
    stopped: t('home.filterStopped'),
  });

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
    if (!iso) return t('home.never');
    const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
    if (s < 3600) return t('home.minutesShort', { count: Math.max(1, Math.round(s / 60)) });
    if (s < 86400) return t('home.hoursShort', { count: Math.round(s / 3600) });
    return t('home.daysShort', { count: Math.round(s / 86400) });
  }
</script>

<!-- Patch 6 (Home density): one-line summary strip and a tighter tile grid
     (more columns on wide screens); problems still come first below the head.
     Patch 2 (Home clarity): hosts, then one compact header with the summary
     strip, everything that needs a decision, the stacks, and only then the
     reference cards (services, standalone). Nothing is stated twice: the
     header meta no longer repeats the stack count, updates live in the
     summary strip and on their tile, attention rows carry their badge next
     to the name instead of at the far edge. -->
{#if app.hosts.length > 1}
  <nav class="hostrow" aria-label={t('home.hosts')}>
    {#each app.hosts as h (h.id)}
      {@const counts = hostCounts[h.id]}
      <button type="button" class="hostchip" class:on={h.id === app.host} aria-pressed={h.id === app.host} onclick={() => setHost(h.id)}>
        <span class="dot {h.connected ? 'up' : 'offline'}"></span>
        <strong>{h.name}</strong>
        <span class="host-tag">{h.kind === 'local' ? t('home.hub') : t('home.agent')}</span>
        {#if h.readOnly}<span class="host-tag ro" title={t('shell.readOnly')}><Icon name="lock" /> {t('home.readOnlyShort')}</span>{/if}
        {#if h.connected}
          {#if counts}
            <span class="host-stat num" class:all={counts.total > 0 && counts.up === counts.total} class:partial={counts.total > 0 && counts.up < counts.total}>
              {t('home.upOfTotal', { up: counts.up, total: counts.total })}
            </span>
          {:else}
            <span class="host-stat num">–</span>
          {/if}
        {:else}
          <span class="host-stat offline num">{t('home.offlineAge', { age: offlineAge(h.lastSeen) })}</span>
        {/if}
      </button>
    {/each}
  </nav>
{/if}

{#if stacks !== null && stacks.length === 0}
  <section class="empty">
    <span class="mark"><Icon name="anchor" /></span>
    <h1>{t('home.emptyTitle')}</h1>
    <p>{t('home.emptyBody', { dir: host?.stacksDir ?? '/opt/stacks' })}</p>
    {#if canEdit()}<a class="btn btn-buoy" href={link('new')}><Icon name="plus" /> {t('home.createStack')}</a>{/if}
  </section>
{:else if stacks !== null}
  <div class="home fade-content">
    <section class="head">
      <div class="head-row">
        <div class="head-main">
          <h1 class="title">{host?.name ?? t('shell.host')}</h1>
          <p class="meta">{[engineLabel(host), host?.hostIp, host?.stacksDir].filter(Boolean).join(' · ')}</p>
        </div>
        {#if canEdit()}
          <a class="btn btn-buoy" href={link('new')}><Icon name="plus" /> {t('nav.newStack')}</a>
        {/if}
      </div>

      <!-- Patch 7: the state summary is the first thing on the page – big
           numbers, problems coloured; each stat leads to its detail. -->
      <div class="summary" aria-busy={!extrasReady || extrasRefreshing} aria-label={!extrasReady ? t('home.loadingCounts') : undefined}>
        <button type="button" class="stat" onclick={() => (filter = 'all')}>
          <span class="stat-value num">{shownRunning}</span>
          <span class="stat-label">{t('home.summaryUp')}</span>
        </button>
        <button type="button" class="stat" onclick={() => (filter = 'problems')}>
          <span class="stat-value num" class:warn={degradedCount > 0}>{degradedCount}</span>
          <span class="stat-label">{t('home.summaryDegraded')}</span>
        </button>
        <button type="button" class="stat" onclick={() => (filter = 'problems')}>
          <span class="stat-value num" class:bad={downCount > 0}>{downCount}</span>
          <span class="stat-label">{t('home.summaryDown')}</span>
        </button>
        <button type="button" class="stat" onclick={() => (filter = 'stopped')}>
          <span class="stat-value num">{stoppedCount}</span>
          <span class="stat-label">{t('home.summaryStopped')}</span>
        </button>
        <a class="stat" href="#/updates">
          {#if extrasReady}
            <span class="stat-value num" class:info={updateCount > 0} class:refreshing={extrasRefreshing}>{updateCount}</span>
          {:else}
            <span class="stat-value"><span class="skeleton stat-skeleton"></span></span>
          {/if}
          <span class="stat-label">{t('home.summaryImageUpdates')}</span>
        </a>
        {#if !extrasReady}
          <span class="stat">
            <span class="stat-value"><span class="skeleton stat-skeleton"></span></span>
            <span class="stat-label">{t('home.summaryChecks')}</span>
          </span>
        {:else if enabledChecks.length > 0}
          <a class="stat" href="#/checks">
            <span class="stat-value num" class:bad={attentionChecks.length > 0} class:refreshing={extrasRefreshing}>{checksUp}/{enabledChecks.length}</span>
            <span class="stat-label">{t('home.summaryChecks')}</span>
          </a>
        {/if}
        {#if !extrasReady}
          <span class="stat">
            <span class="stat-value"><span class="skeleton stat-skeleton wide"></span></span>
            <span class="stat-label">{t('home.summaryAttention')}</span>
          </span>
        {:else if attentionCount > 0}
          <span class="stat">
            <span class="stat-value num bad" class:refreshing={extrasRefreshing}>{attentionCount}</span>
            <span class="stat-label">{t('home.summaryAttention')}</span>
          </span>
        {:else if allClear}
          <span class="stat">
            <span class="stat-value ok" class:refreshing={extrasRefreshing}>{t('home.allClear')}</span>
            <span class="stat-label">{t('home.summaryAttention')}</span>
          </span>
        {:else}
          <span class="stat">
            <span class="stat-value named" class:refreshing={extrasRefreshing}>
              {notClearParts.length ? notClearParts.join(' · ') : t('home.statusIncomplete')}
            </span>
            <span class="stat-label">{t('home.summaryOverall')}</span>
          </span>
        {/if}
      </div>
    </section>

    {#if ctrErr}<p class="error-text" role="alert">{ctrErr}</p>{/if}
    {#if ctrOp}
      {#key ctrOp.id}
        <OpPanel op={ctrOp} onDone={() => { void loadStandalone(); onChanged?.(); }} onClose={() => (ctrOp = null)} />
      {/key}
    {/if}

    {#if rollbacks.length > 0}
      <section class="rollback-banner" role="alert">
        {#each rollbacks as rb (rb.id)}
          <div class="rb-row">
            <div class="rb-main">
              <Icon name="alert" />
              <div>
                <strong>
                  {t('home.rollbackTitleBefore')}
                  <a href={`#/h/${encodeURIComponent(rb.hostId)}/stacks/${encodeURIComponent(rb.stack)}`}>{rb.stack}</a>
                </strong>
                <div class="meta">{t('home.rollbackBody', { check: rb.checkName, reason: rb.reason })}</div>
              </div>
            </div>
            {#if canEdit()}
              <button type="button" class="btn" onclick={() => ackRollback(rb.id)}>{t('shell.acknowledge')}</button>
            {/if}
          </div>
        {/each}
      </section>
    {/if}

    <!-- what needs me comes first, with the reason and the action next to it -->
    {#if attentionCount > 0}
      <section class="attention" aria-label={t('home.summaryAttention')}>
        <div class="sec-head">
          <h2 class="section-title">{t('home.summaryAttention')}</h2>
        </div>
        <ul class="rows">
          {#each startWarnings as w (w)}
            <li class="attn-row">
              <span class="dot degraded"></span>
              <span class="attn-main">
                <span class="n">{w}</span>
                <span class="why">{t('home.configBadge')} · {t('home.settings')}</span>
              </span>
              <a class="btn btn-sm" href="#/settings/general">{t('home.settings')}</a>
            </li>
          {/each}
          {#each attentionStacks as s (s.name)}
            <li class="attn-row">
              <span class="dot {s.status}"></span>
              <span class="attn-main">
                <a class="n" href={link('stacks/' + encodeURIComponent(s.name))}>{s.displayName || s.name}</a>
                <span class="why">{t('home.attentionStackReason', { status: statusText(s.status), running: s.running, total: s.total })}{#if updatesByStack[s.name]} · {t('home.updatePill', { count: updatesByStack[s.name] })}{/if}</span>
              </span>
              <a class="btn btn-sm" href={link('stacks/' + encodeURIComponent(s.name))}>{t('stack.logs')}</a>
              {#if canEdit() && s.managed && !s.self}
                <button type="button" class="btn btn-sm btn-primary" onclick={() => { confirmRestart = s; restartOpen = true; }}>{t('home.restart')}</button>
              {:else}
                <a class="btn btn-sm" href={link('stacks/' + encodeURIComponent(s.name))}>{t('home.openStack')}</a>
              {/if}
            </li>
          {/each}
          {#each attentionChecks as c (c.id)}
            <li class="attn-row">
              <span class="dot {c.state.status}"></span>
              <span class="attn-main">
                <a class="n" href={'#/checks/' + c.id}>{c.name}</a>
                <span class="why">{c.state.last?.msg || checkText(c.state.status)}{#if checkSince(c)} · {checkSince(c)}{/if}{#if c.stack} · {c.stack}{/if}</span>
              </span>
              <a class="btn btn-sm" href={'#/checks/' + c.id}>{t('home.openCheck')}</a>
            </li>
          {/each}
        </ul>
      </section>
    {/if}

    <ProblemsSummary />

    {#if trials.length > 0}
      <section class="trying" aria-label={t('home.trying')}>
        {#if trialErr}<p class="error-text" role="alert">{trialErr}</p>{/if}
        <ul class="rows">
          {#each trials as tr (tr.stack)}
            <li class="trial-row">
              <span class="try">{t('home.trying')}</span>
              <a class="n" href={link('stacks/' + encodeURIComponent(tr.stack))}>{tr.stack}</a>
              <span class="meta num">
                {t('home.trialMeta', {
                  now: tr.memNow ? formatBytes(tr.memNow) : '–',
                  limit: tr.memLimit,
                  peak: formatBytes(tr.memMax),
                  cpu: Math.round(tr.cpuMax),
                })}
                ·
                <span class:warnt={tr.stopped}>{tr.stopped ? t('home.trialStopped') : left(tr)}</span>
              </span>
              {#if isAdmin()}
                <button type="button" class="btn btn-sm btn-primary" disabled={!!trialBusy} onclick={() => keep(tr)}>{t('home.keep')}</button>
                <button type="button" class="btn btn-sm" disabled={!!trialBusy} onclick={() => ((confirmRemove = tr), (removeOpen = true))}>{t('home.remove')}</button>
              {/if}
            </li>
          {/each}
        </ul>
      </section>
    {/if}

    {#if stacks.length > 0}
      <section class="stacks" aria-label={t('home.stacksTitle')}>
        <div class="stacks-bar">
          <h2 class="section-title stacks-title">
            {t('home.stacksTitle')}
            {#if filter !== 'all'}<span class="meta num">{shownStacks.length}/{stacks.length}</span>{/if}
          </h2>
          <div class="chips" role="group" aria-label={t('home.filterLabel')}>
            {#each chips as c (c.f)}
              <button type="button" class="chip" class:on={filter === c.f} aria-pressed={filter === c.f} onclick={() => (filter = c.f)}>
                {chipLabel[c.f]} <span class="num">{c.n}</span>
              </button>
            {/each}
          </div>
          {#if canSelect}
            <button type="button" class="chip" class:on={selecting} aria-pressed={selecting} disabled={pickRunning}
              onclick={() => { selectMode = !selectMode; picked = []; }}>
              {selecting ? t('shell.doneSelecting') : t('shell.select')}
            </button>
          {/if}
          <div class="seg" role="group" aria-label={t('home.viewLabel')}>
            <button type="button" class:on={view === 'tiles'} aria-pressed={view === 'tiles'} onclick={() => setView('tiles')}>{t('home.tiles')}</button>
            <button type="button" class:on={view === 'list'} aria-pressed={view === 'list'} onclick={() => setView('list')}>{t('home.list')}</button>
          </div>
        </div>
        {#if shownStacks.length === 0}
          <p class="meta">{t('home.noStackMatchesFilter')}</p>
        {:else if view === 'tiles' && !selecting}
          <ul class="tiles">
            {#each shownStacks as s, i (s.name)}
              <li
                class="tile"
                class:bad={isProblem(s)}
                class:down={s.status === 'down'}
                class:row-flash={!!flashed[s.name]}
                class:stagger-item={firstLoad && i < 12}
                style={firstLoad && i < 12 ? `--stagger-d:${i * 18}ms` : undefined}
              >
                <a class="tile-name" href={stackHref(s)} title={statusText(s.status)}>
                  <span class="dot {s.status}"></span>
                  <strong>{s.displayName || s.name}</strong>
                  <span class="badge {s.status} num">{s.running}/{s.total}</span>
                </a>
                {#if s.urls?.length}
                  <a class="tile-url meta" href={s.urls[0]} target="_blank" rel="noopener noreferrer">{hostLabel(s.urls[0])} <Icon name="external" /></a>
                {/if}
                {#if (memSeries[s.name]?.length ?? 0) > 1 || updatesByStack[s.name]}
                  <div class="tile-foot">
                    {#if (memSeries[s.name]?.length ?? 0) > 1}
                      {@const vals = memSeries[s.name]}
                      <svg class="spark" viewBox="0 0 100 30" preserveAspectRatio="none" role="img" aria-label={t('home.ramAria', { size: formatBytes(vals[vals.length - 1]) })}>
                        <polyline points={spark(vals)} />
                      </svg>
                      <span class="meta num">{t('home.ramNow', { size: formatBytes(vals[vals.length - 1]) })}</span>
                    {/if}
                    {#if updatesByStack[s.name]}
                      <a class="upd" href="#/updates">{t('home.updatePill', { count: updatesByStack[s.name] })}</a>
                    {/if}
                  </div>
                {/if}
              </li>
            {/each}
          </ul>
        {:else}
          {#if selecting}
            <StackActionBar stacks={stacks ?? []} bind:picked bind:running={pickRunning} onChanged={() => onChanged?.()} />
          {/if}
          <ul class="rows list">
            {#each shownStacks as s, i (s.name)}
              <li
                class:row-flash={!!flashed[s.name]}
                class:stagger-item={firstLoad && i < 12}
                style={firstLoad && i < 12 ? `--stagger-d:${i * 18}ms` : undefined}
              >
                {#if selecting}
                  {@const can = s.managed && !s.self}
                  <label class="row-link pick" class:off={!can} title={s.self ? t('shell.moorageItself') : !s.managed ? t('shell.readOnlyStack') : s.displayName || s.name}>
                    <input type="checkbox" checked={picked.includes(s.name)} disabled={!can || pickRunning} onchange={() => togglePick(s.name)} />
                    <span class="dot {s.status}"></span>
                    <span class="n">{s.displayName || s.name}</span>
                    <span class="badge {s.status}">{statusText(s.status)}</span>
                    <span class="meta num">{t('palette.running', { running: s.running, total: s.total })}</span>
                  </label>
                {:else}
                <a class="row-link" href={stackHref(s)}>
                  <span class="dot {s.status}"></span>
                  <span class="n">{s.displayName || s.name}</span>
                  <span class="badge {s.status}">{statusText(s.status)}</span>
                  <span class="meta num">{t('palette.running', { running: s.running, total: s.total })}</span>
                  {#if s.urls?.length}<span class="meta grow-url">{hostLabel(s.urls[0])}</span>{/if}
                  {#if updatesByStack[s.name]}<span class="upd">{t('home.updatePill', { count: updatesByStack[s.name] })}</span>{/if}
                </a>
                {/if}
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

    {#if standalone.length > 0}
      <section class="standalone" aria-label={t('home.standaloneTitle')}>
        <div class="sec-head">
          <h2 class="section-title">{t('home.standaloneTitle')}</h2>
          <span class="meta">{canManageExternal ? t('home.standaloneManaged') : t('home.standaloneHint')}</span>
        </div>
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
                          ? t('home.terminalTitle')
                          : host?.locks?.readOnly || curEntry?.readOnly
                            ? t('home.hostReadOnlyTitle')
                            : t('home.terminalHint')
                      }
                      onclick={() => (standaloneTerm = { id: c.id, name: c.name })}
                    >
                      <Icon name={canContainerTerminal ? 'terminal' : 'lock'} /> {t('home.terminal')}
                    </button>
                  {/if}
                  {#if canManageExternal}
                    {#if c.state === 'running'}
                      <button type="button" class="btn btn-sm" onclick={() => runStandaloneAction(c.id, 'restart')}><Icon name="refresh" /> {t('home.restart')}</button>
                      <button type="button" class="btn btn-sm" onclick={() => runStandaloneAction(c.id, 'stop')}><Icon name="stop" /> {t('home.stop')}</button>
                    {:else}
                      <button type="button" class="btn btn-sm" onclick={() => runStandaloneAction(c.id, 'start')}><Icon name="play" /> {t('home.start')}</button>
                    {/if}
                    <button type="button" class="btn btn-sm" onclick={() => runStandaloneAction(c.id, 'recreate')} title={t('home.pullRecreateTitle')}>
                      <Icon name="cloudDown" /> {t('home.pullRecreate')}
                    </button>
                  {/if}
                </div>
              {/if}
            </li>
          {/each}
        </ul>
      </section>
    {/if}

    <!-- Patch 7: resources and secondary actions live in a quiet footer row;
         the only primary action on Home is New stack. -->
    <footer class="home-foot">
      {#if host?.resources}
        <span class="res">
          {#each host.resources.disks as d (d.path)}
            <span
              class="res-item"
              class:warn={d.usedPct >= 85}
              class:bad={d.usedPct >= 95}
              title={t('home.diskTitle', { label: d.label, path: d.path, free: formatBytes(d.free), total: formatBytes(d.total) })}
            >
              <span class="bar"><span style:width={Math.min(100, d.usedPct) + '%'}></span></span>
              {d.label} {Math.round(d.usedPct)} %
            </span>
          {/each}
          {#if host.resources.memTotal}
            <span
              class="res-item"
              class:warn={(host.resources.memUsedPct ?? 0) >= 90}
              title={t('home.memoryTitle', { available: formatBytes(host.resources.memAvailable ?? 0), total: formatBytes(host.resources.memTotal) })}
            >
              <span class="bar"><span style:width={Math.min(100, host.resources.memUsedPct ?? 0) + '%'}></span></span>
              {t('home.memory')} {Math.round(host.resources.memUsedPct ?? 0)} %
            </span>
          {/if}
        </span>
      {/if}
      <span class="foot-links">
        <details class="hist">
          <summary>{t('home.resourceHistory')}</summary>
          <div class="hist-chart"><MetricChart /></div>
        </details>
        <a href={link('deps')}>{t('home.footerDeps')}</a>
        <a href={link('templates')}>{t('home.footerTemplates')}</a>
        {#if beszelUrl}
          <a href={beszelUrl} target="_blank" rel="noopener noreferrer">{t('home.openInBeszel')}</a>
        {/if}
        {#if isAdmin()}
          <button
            type="button"
            class="foot-btn"
            disabled={!canHostTerminal}
            title={
              canHostTerminal
                ? t('home.hostTerminalTitle')
                : lockTooltip('hostTerminal', 'MOORAGE_HOST_TERMINAL', false, host?.locks?.reasons ?? curEntry?.locks?.reasons, !!(host?.locks?.readOnly || curEntry?.readOnly))
            }
            onclick={() => (openHostTerm = !openHostTerm)}
          >
            <Icon name={canHostTerminal ? 'terminal' : 'lock'} /> {t('home.hostTerminal')}
          </button>
        {/if}
      </span>
    </footer>
  </div>
{:else}
  <div class="home" aria-busy="true" aria-label={t('home.loadingHost')}>
    <section style="display:grid;gap:10px">
      <div style="display:flex;justify-content:space-between;align-items:center;gap:12px">
        <span class="skeleton" style="height:18px;width:160px"></span>
        <span class="skeleton" style="height:24px;width:96px;border-radius:var(--r-md)"></span>
      </div>
      <span class="skeleton" style="height:12px;width:55%"></span>
    </section>
    <SkeletonCards count={6} />
  </div>
{/if}

<Confirm
  bind:open={restartOpen}
  title={t('home.confirmRestartTitle', { name: confirmRestart?.displayName || confirmRestart?.name || '' })}
  confirmLabel={t('home.restart')}
  body={t('home.confirmRestartBody')}
  onConfirm={() => {
    if (confirmRestart) void restartStack(confirmRestart);
  }}
/>

<Confirm
  bind:open={removeOpen}
  title={t('home.removeTrialTitle', { stack: confirmRemove?.stack ?? '' })}
  danger
  confirmLabel={t('home.remove')}
  body={t('home.removeTrialBody')}
  onConfirm={() => {
    if (confirmRemove) void removeTrial(confirmRemove);
  }}
/>

<style>
  .home {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 18px;
  }
  .head-row {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 12px;
    flex-wrap: wrap;
  }
  .head-main {
    display: grid;
    gap: 2px;
    min-width: 0;
  }
  .head-row > *,
  .summary > *,
  .trial-row > * {
    min-width: 0;
  }
  /* Patch 7: state summary as big numbers under the host name. */
  .summary {
    display: flex;
    align-items: flex-start;
    gap: 10px 30px;
    flex-wrap: wrap;
    margin-top: 14px;
  }
  .stat {
    display: grid;
    gap: 0;
    padding: 4px 8px;
    margin: -4px -8px;
    border: 0;
    border-radius: var(--r-md);
    background: transparent;
    color: inherit;
    font: inherit;
    text-align: left;
    text-decoration: none;
  }
  a.stat:hover,
  button.stat:hover {
    background: var(--well);
    text-decoration: none;
  }
  button.stat {
    cursor: pointer;
  }
  .stat-value {
    font-size: 21px;
    font-weight: 500;
    line-height: 1.25;
    letter-spacing: -0.01em;
    color: var(--foam);
  }
  .stat-value.warn {
    color: var(--signal-text);
  }
  .stat-value.bad {
    color: var(--adrift-text);
  }
  .stat-value.info {
    color: var(--info-text);
  }
  .stat-value.ok {
    color: var(--afloat-text);
    font-size: 17px;
    padding-top: 3px;
  }
  /* named outstanding work (stopped / updates / rollbacks) instead of All clear */
  .stat-value.named {
    color: var(--signal-text);
    font-size: 17px;
    padding-top: 3px;
    white-space: nowrap;
  }
  .stat-skeleton {
    display: inline-block;
    width: 26px;
    height: 18px;
    vertical-align: -2px;
  }
  .stat-skeleton.wide {
    width: 64px;
  }
  /* refresh keeps the previous number, just dimmed until the new one lands */
  .stat-value.refreshing {
    opacity: 0.45;
    transition: opacity 150ms ease;
  }
  .stat-label {
    font-size: 12px;
    color: var(--haze);
  }
  /* Needs attention: reason under the name, action at the right edge */
  .attn-row {
    display: flex;
    align-items: center;
    gap: 11px;
    padding: 9px 10px;
    margin: 0 -10px;
    border-radius: var(--r-md);
  }
  .attn-row:hover {
    background: var(--well);
  }
  .attn-main {
    flex: 1;
    min-width: 0;
    display: grid;
  }
  .attn-main .n {
    color: var(--foam);
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .attn-main .why {
    color: var(--haze);
    font-size: 12.5px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  /* quiet footer: resources + secondary actions */
  .home-foot {
    display: flex;
    align-items: center;
    gap: 8px 22px;
    flex-wrap: wrap;
    padding-top: 14px;
    border-top: 1px solid var(--rope);
    color: var(--haze);
    font-size: 12.5px;
  }
  .foot-links {
    display: inline-flex;
    align-items: center;
    gap: 8px 18px;
    flex-wrap: wrap;
    margin-left: auto;
  }
  .foot-links a {
    color: var(--primary-text);
  }
  .foot-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    border: 0;
    background: transparent;
    padding: 0;
    color: var(--primary-text);
    font: inherit;
    cursor: pointer;
  }
  .foot-btn:disabled {
    color: var(--murk);
    cursor: default;
  }
  .hist summary {
    cursor: pointer;
    color: var(--primary-text);
    list-style: none;
  }
  .hist summary::-webkit-details-marker {
    display: none;
  }
  .hist[open] {
    flex-basis: 100%;
    order: 2;
  }
  .hist-chart {
    margin-top: 8px;
  }
  .attention .section-title,
  .stacks-title {
    font-size: 14px;
    color: var(--foam);
  }
  .sec-head {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 12px;
    margin-bottom: 4px;
  }
  .empty {
    display: grid;
    justify-items: start;
    gap: 12px;
    padding: 28px;
    max-width: 640px;
  }
  .mark {
    width: 40px;
    height: 40px;
    border-radius: 12px;
    background: var(--primary-wash);
    color: var(--primary-text);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 22px;
  }
  .empty h1,
  .title {
    font-size: 21px;
    font-weight: 500;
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
    gap: 6px;
    flex-wrap: wrap;
    margin-bottom: 8px;
  }
  .hostchip {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    padding: 5px 10px;
    border: 0;
    border-radius: 999px;
    background: var(--well);
    color: var(--foam);
    font: inherit;
    font-size: 13px;
    cursor: pointer;
    transition:
      transform 140ms var(--ease-out),
      box-shadow 150ms var(--ease-out);
  }
  @media (hover: hover) and (pointer: fine) {
    .hostchip:hover {
      background: var(--primary-wash);
    }
    .tile:hover {
      box-shadow: inset 0 0 0 1px var(--rope-stronger);
    }
  }
  .hostchip:active {
    transform: scale(0.98);
  }
  .hostchip .dot {
    transition: background-color 200ms var(--ease-out);
  }
  .hostchip.on {
    background: var(--primary-wash);
    color: var(--rail-cur-ink);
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
    transition:
      color 200ms var(--ease-out),
      opacity 200ms var(--ease-out);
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
    gap: 6px;
  }
  .stacks-bar {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .stacks-title {
    display: inline-flex;
    align-items: baseline;
    gap: 8px;
  }
  .chips {
    display: flex;
    gap: 4px;
    flex-wrap: wrap;
    margin-right: auto;
  }
  .chip {
    display: inline-flex;
    gap: 6px;
    align-items: center;
    height: 26px;
    padding: 0 10px;
    border: 0;
    border-radius: 999px;
    background: transparent;
    box-shadow: inset 0 0 0 1px var(--rope-stronger);
    color: var(--mist);
    font: 500 12px var(--font);
    cursor: pointer;
    transition:
      transform 120ms var(--ease-out),
      background-color 120ms var(--ease-out),
      color 120ms var(--ease-out);
  }
  .chip:active {
    transform: scale(0.97);
  }
  .chip.on {
    background: var(--primary-wash);
    box-shadow: none;
    color: var(--rail-cur-ink);
  }
  .chip .num {
    color: var(--haze);
  }
  .tiles {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(172px, 100%), 1fr));
    gap: 8px;
  }
  .tile {
    position: relative;
    min-width: 0;
    overflow: hidden;
    display: grid;
    gap: 3px;
    align-content: start;
    padding: 12px 14px;
    border-radius: var(--r-card);
    background: var(--well);
    transition: background-color 150ms var(--ease-out);
  }
  .tile.bad {
    background: var(--signal-wash);
  }
  .tile.down {
    background: var(--adrift-wash);
  }
  .tile-name {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--foam);
    text-decoration: none;
  }
  /* the whole tile opens the stack; the URL and update links stay on top */
  .tile-name::after {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: var(--r-card);
  }
  .tile-name:focus-visible::after {
    box-shadow:
      0 0 0 2px var(--primary),
      0 0 0 5px var(--primary-wash);
  }
  .tile-name strong {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 13px;
  }
  .tile .badge {
    height: 20px;
    padding: 0 7px;
    font-size: 11px;
  }
  .tile-url {
    position: relative;
    z-index: 1;
    display: inline-flex;
    gap: 4px;
    align-items: center;
    justify-self: start;
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .tile-foot {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 7px;
    min-height: 17px;
    white-space: nowrap;
  }
  .tile-foot .meta,
  .tile-foot .upd {
    flex: none;
  }
  .trial-row {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    padding: 2px 0;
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
    background: var(--primary-wash);
    color: var(--primary-text);
  }
  .warnt {
    color: var(--signal-text);
  }
  .spark {
    flex: 1 1 36px;
    min-width: 24px;
    height: 16px;
    display: block;
  }
  .spark polyline {
    fill: none;
    stroke: var(--mist);
    stroke-width: 1.5;
    vector-effect: non-scaling-stroke;
  }
  .tile.bad .spark polyline {
    stroke: var(--signal);
  }
  .upd {
    position: relative;
    z-index: 1;
    justify-self: start;
    font-size: 11px;
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--info-wash);
    color: var(--info-text);
    text-decoration: none;
    white-space: nowrap;
  }
  .rows.list {
    padding: 0;
  }
  .row-link.pick {
    cursor: pointer;
  }
  .row-link.pick.off {
    opacity: 0.5;
    cursor: default;
  }
  .row-link.pick input {
    accent-color: var(--primary);
    width: 16px;
    height: 16px;
    margin: 0;
    flex: none;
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
    gap: 10px;
    /* the hover fill reaches 10px into the card padding on both sides, never past it */
    width: calc(100% + 20px);
    min-height: 32px;
    padding: 2px 10px;
    margin: 0 -10px;
    border: 0;
    background: transparent;
    border-radius: var(--r-md);
    color: var(--foam);
    font: inherit;
    text-align: left;
    text-decoration: none;
    cursor: pointer;
    transition: background-color 120ms var(--ease-out);
  }
  .row-link:hover {
    background: var(--rope);
    text-decoration: none;
  }
  .row-link .n {
    flex: 0 1 auto;
  }
  .row-meta {
    margin-left: auto;
    white-space: nowrap;
  }
  .n {
    font-weight: 500;
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .svc-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
    padding: 5px 0;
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
    min-width: 0;
  }
  .res {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 14px;
    margin-top: 2px;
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
    gap: 8px;
    padding: 12px 16px;
    border-radius: var(--r-card);
    background: var(--signal-wash);
    color: var(--signal-text);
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
