<script lang="ts">
  import { dismiss, menuKeys } from '../lib/dismiss';
  import { untrack } from 'svelte';
  import { api, engineLabel, type HostEntry, type HostInfo, type StackSummary } from '../lib/api';
  import { app, currentHost, go, isAdmin, link, monitoringBadge, setHost, toggleTheme, updatesBadge, type NavBadge } from '../lib/state.svelte';
  import Icon, { type IconName } from '../lib/Icon.svelte';
  import StackDetail from './StackDetail.svelte';
  import NewStack from './NewStack.svelte';
  import Home from './Home.svelte';
  import SettingsView from './SettingsView.svelte';
  import MonitoringView from './MonitoringView.svelte';
  import CheckDetail from './CheckDetail.svelte';
  import CheckForm from './CheckForm.svelte';
  import StatusPageForm from './StatusPageForm.svelte';
  import UpdatesView from './UpdatesView.svelte';
  import MaintenanceForm from './MaintenanceForm.svelte';
  import DepsView from './DepsView.svelte';
  import LogsView from './LogsView.svelte';
  import TemplatesView from './TemplatesView.svelte';
  import TemplateDeploy from './TemplateDeploy.svelte';
  import AccountView from './AccountView.svelte';
  import ModeOnboarding from './ModeOnboarding.svelte';
  import CommandPalette from '../lib/CommandPalette.svelte';
  import AssistantPanel from '../lib/AssistantPanel.svelte';
  import AssistantView from './AssistantView.svelte';
  import HelpView from './HelpView.svelte';
  import { chat, ask as askAssistant, toggle as toggleAssistant, noteRoute } from '../lib/assistantStore.svelte';
  import { noteToast } from '../lib/pageNotices.svelte';
  import { t } from '../lib/i18n/index.svelte';

  let { onSignedOut }: { onSignedOut: () => void } = $props();
  let paletteOpen = $state(false);
  // M18H: rolled-back Apply & restart runs no admin dismissed yet
  let selfNotices = $state<{ hostId: string; hostName: string; stack: string; at: string; message: string; reason?: string }[]>([]);
  let selfLog = $state<string | null>(null);
  async function loadSelfNotices() {
    if (app.user?.role !== 'admin') return;
    try {
      selfNotices = await api.selfApplyNotices();
    } catch {
      selfNotices = [];
    }
  }
  loadSelfNotices();
  async function ackSelf(n: { hostId: string }) {
    try {
      await api.ackSelfApply(n.hostId);
      selfNotices = selfNotices.filter((x) => x !== n);
    } catch {
      /* keep the banner */
    }
  }
  async function showSelfLog(n: { hostId: string }) {
    try {
      selfLog = (await api.selfApplyLog(n.hostId)).log;
    } catch (e) {
      selfLog = (e as Error).message;
    }
  }
  // AI assistant (M18G, M19E): shown only when the add-on is on and configured. The
  // state is re-read on window focus and after its settings are saved (event), so Ctrl+J
  // works without a reload.
  let assistantOn = $state(false);
  async function loadAssistant() {
    try {
      const st = await api.assistantStatus();
      assistantOn = st.enabled && st.configured;
      chat.info = { ...(chat.info ?? {}), ...st };
    } catch {
      assistantOn = false;
    }
  }
  loadAssistant();
  $effect(() => {
    const h = () => void loadAssistant();
    window.addEventListener('moorage-assistant-changed', h);
    return () => window.removeEventListener('moorage-assistant-changed', h);
  });
  function assistantKey(e: KeyboardEvent) {
    if ((e.ctrlKey || e.metaKey) && !e.shiftKey && e.key.toLowerCase() === 'j' && assistantOn) {
      e.preventDefault();
      toggleAssistant();
    }
  }
  // Patch 9: remember the last non-assistant page, so "Back to the panel"
  // (and the top-bar button on the assistant page) opens the panel over it.
  $effect(() => {
    void app.route;
    noteRoute(location.hash);
  });
  const assistantPanelShown = $derived(chat.open && app.route.page !== 'assistant');
  async function assistantButton() {
    // Always visible (Patch 9): with the add-on off or unconfigured the
    // assistant page explains that instead of the button doing nothing.
    if (!assistantOn) await loadAssistant();
    if (assistantOn) toggleAssistant();
    else go('assistant');
  }
  // ?ask=explain on an incident or check opens the panel with a question (M19I)
  $effect(() => {
    void app.route;
    const q = new URLSearchParams(location.hash.split('?')[1] ?? '');
    if (q.get('ask') === 'explain' && assistantOn) {
      const r = app.route as { page: string; id?: number; name?: string };
      if (r.page === 'check' && r.id) askAssistant(`Explain this alert of check #${r.id}: what failed, why, and how do I fix it?`);
      else if (r.page === 'stack' && r.name)
        askAssistant(`Explain the latest alert of the stack ${r.name}: what failed, why, what changed before it, and how do I fix it?`);
      // once: the question is filled in, nothing is sent; reloading doesn't ask again
      history.replaceState(null, '', location.pathname + location.search + location.hash.split('?')[0]);
    }
  });

  let stacks = $state<StackSummary[] | null>(null);
  let listError = $state('');
  let host = $state<HostInfo | null>(null);
  let hostMenu = $state(false);
  let hostsLoaded = $state(false);

  const cur = $derived(currentHost());
  let availUpdateVer = $state('');
  let dismissedUpdateVer = $state('');
  try {
    dismissedUpdateVer = localStorage.getItem('moorage-dismissed-update') || '';
  } catch {
    /* ignore */
  }
  const onMonitoring = $derived(
    ['monitoring', 'check', 'checkForm', 'statusPageForm', 'maintenanceForm'].includes(app.route.page),
  );

  function settingsHref(): string {
    if (!isAdmin()) return '#/settings/hosts';
    const st = app.nav?.settings ?? {};
    const problem = (id: string) => st[id]?.tone === 'warn' || st[id]?.tone === 'bad';
    // same order as the Settings side list
    for (const id of ['general', 'hosts', 'users', 'notifications', 'backups']) {
      if (id === 'hosts' ? app.hosts.some((h) => !h.connected) : problem(id)) return '#/settings/' + id;
    }
    return '#/settings/general';
  }

  // Patch 7: one navigation level – a 64px icon rail (Home / Logs / Checks /
  // Updates / Assistant / Settings) instead of the top row + stack sidebar.
  // Checks is the monitoring page, Updates the image updates page, Assistant
  // its full page (#/assistant); the panel still opens with Ctrl+J. Stacks are
  // reached through Home, Ctrl+K and the pill strip above a stack detail.
  type PageLink = { href: string; label: string; icon: IconName; current: boolean; badge?: NavBadge; id?: string };
  const pages = $derived<PageLink[]>([
    { href: link(''), label: t('nav.home'), icon: 'home', current: app.route.page === 'home' || app.route.page === 'stack' || app.route.page === 'new' },
    { href: link('logs'), label: t('nav.logs'), icon: 'logs', current: app.route.page === 'logs' },
    { href: '#/monitoring/checks', label: t('nav.checks'), icon: 'pulse', current: onMonitoring, badge: monitoringBadge() },
    { href: '#/updates', label: t('nav.updates'), icon: 'cloudDown', current: app.route.page === 'updates', badge: updatesBadge() },
    { href: '#/assistant', label: t('nav.assistant'), icon: 'wand', current: app.route.page === 'assistant' || chat.open },
    {
      // with MCP drafts or HA MQTT commands waiting, Settings leads straight to them; else
      // to the first section with a problem (M21D), else General
      href: app.nav?.mcpDrafts
        ? '#/settings/addon/mcp-server'
        : app.nav?.mqttApprovals
          ? '#/settings/addon/home-assistant-mqtt'
          : settingsHref(),
      label: t('nav.settings'),
      icon: 'settings',
      current: app.route.page === 'settings',
      badge:
        (app.nav?.mcpDrafts ?? 0) + (app.nav?.mqttApprovals ?? 0) > 0
          ? {
              n: (app.nav?.mcpDrafts ?? 0) + (app.nav?.mqttApprovals ?? 0),
              tone: 'blue',
              title: [
                app.nav?.mcpDrafts ? t('nav.mcpDraftsWaiting', { count: app.nav.mcpDrafts }) : '',
                app.nav?.mqttApprovals ? t('nav.mqttApprovalsWaiting', { count: app.nav.mqttApprovals }) : '',
              ]
                .filter(Boolean)
                .join(' · '),
            }
          : undefined,
    },
  ]);
  // M23 (C13/C2/C17): badge bump on count increase, sidebar status flash, 120 ms route transition
  let prevBadges: Record<string, number> = {};
  let badgeBumps = $state<Record<string, boolean>>({});
  $effect(() => {
    const curCounts: Record<string, number> = {};
    const grow: string[] = [];
    for (const p of pages) {
      if (p.badge) {
        curCounts[p.href] = p.badge.n;
        if (prevBadges[p.href] !== undefined && p.badge.n > prevBadges[p.href]) {
          grow.push(p.href);
        }
      }
    }
    prevBadges = curCounts;
    if (grow.length > 0) {
      untrack(() => {
        const up = { ...badgeBumps };
        for (const k of grow) up[k] = true;
        badgeBumps = up;
        setTimeout(() => {
          const cleared = { ...badgeBumps };
          for (const k of grow) delete cleared[k];
          badgeBumps = cleared;
        }, 250);
      });
    }
  });
  let sideFlash = $state<Record<string, boolean>>({});
  let prevSideHost = '';
  let prevSideMap = new Map<string, string>();
  $effect(() => {
    const h = app.host;
    const list = stacks;
    if (h !== prevSideHost) {
      prevSideHost = h;
      prevSideMap = new Map();
    }
    if (!list) return;
    const changed: string[] = [];
    const next = new Map<string, string>();
    for (const s of list) {
      next.set(s.name, s.status);
      const old = prevSideMap.get(s.name);
      if (old !== undefined && old !== s.status) changed.push(s.name);
    }
    prevSideMap = next;
    if (changed.length > 0) {
      untrack(() => {
        const up = { ...sideFlash };
        for (const n of changed) up[n] = true;
        sideFlash = up;
        setTimeout(() => {
          const clr = { ...sideFlash };
          for (const n of changed) delete clr[n];
          sideFlash = clr;
        }, 260);
      });
    }
  });
  const routeAnimKey = $derived(
    `${app.host}:${app.route.page}:${'name' in app.route ? app.route.name : ''}:${'tab' in app.route ? app.route.tab : ''}`,
  );
  let userMenu = $state(false);

  type Toast = { id: number; title: string; body: string };
  let toasts = $state<Toast[]>([]);
  let prevDownIds: Set<number> | null = null;
  let toastSeq = 0;

  function pushToast(title: string, body: string) {
    const id = ++toastSeq;
    toasts = [...toasts.slice(-3), { id, title, body }];
    // M19I: the assistant knows the alerts of the last 5 minutes (check messages quote
    // outside services, so they count as outside content)
    noteToast({ id: 'toast:' + id, severity: 'error', title, text: body, foreign: !!body });
    setTimeout(() => {
      toasts = toasts.filter((t) => t.id !== id);
    }, 8000);
    try {
      if (localStorage.getItem('moorage-browser-alerts') === '1' && 'Notification' in window && Notification.permission === 'granted') {
        new Notification(title, { body });
      }
    } catch {
      /* ignore */
    }
  }

  // One light summary call feeds every badge (it never touches registries or hosts). On a
  // network error or sign-out the badges keep their last value instead of jumping.
  async function loadCheckCount() {
    try {
      const nav = await api.navSummary();
      app.nav = nav;
      const curIds = new Set(nav.failing.map((c) => c.id));
      if (prevDownIds !== null) {
        for (const c of nav.failing) {
          if (!prevDownIds.has(c.id)) {
            pushToast(t(c.status === 'degraded' ? 'shell.checkPartiallyDown' : 'shell.checkDown', { name: c.name }), c.msg || '');
          }
        }
      }
      prevDownIds = curIds;
    } catch {
      /* not important */
    }
  }
  async function loadAvailUpdate() {
    if (!isAdmin()) {
      availUpdateVer = '';
      return;
    }
    try {
      const ov = await api.systemUpdates();
      const hasUpd = ov.release && ov.nodes.some((n) => n.updateAvailable);
      availUpdateVer = hasUpd && ov.release ? ov.release.version : '';
    } catch {
      /* optional */
    }
  }
  function dismissUpdateBanner() {
    if (!availUpdateVer) return;
    dismissedUpdateVer = availUpdateVer;
    try {
      localStorage.setItem('moorage-dismissed-update', availUpdateVer);
    } catch {
      /* ignore */
    }
  }
  $effect(() => {
    untrack(loadCheckCount);
    const timer = setInterval(() => !document.hidden && loadCheckCount(), 15000);
    return () => clearInterval(timer);
  });
  const adminRole = $derived(isAdmin());
  $effect(() => {
    void adminRole;
    untrack(() => {
      void loadAvailUpdate();
    });
    const timer = setInterval(() => {
      if (!document.hidden && adminRole) void loadAvailUpdate();
    }, 60000);
    return () => clearInterval(timer);
  });

  // Hub self-update: "waiting" while the job runs other steps (agents first in "Update
  // all"), so the page stays usable; the overlay shows from "restarting" on, and turns
  // into "failed" with the job's message after RESTART_TIMEOUT_MS.
  const RESTART_TIMEOUT_MS = 4 * 60 * 1000;
  const restartingActive = $derived(app.restarting !== null);
  let restartPhase = $state<'waiting' | 'restarting' | 'failed'>('waiting');
  let restartStatus = $state('');
  async function hubJob(id: number) {
    const ov = await api.systemUpdates();
    const job = ov.nodes.find((n) => n.id === 'hub')?.job;
    return job && job.id === id ? job : null;
  }
  $effect(() => {
    if (!restartingActive) return;
    const target = untrack(() => app.restarting);
    if (!target) return;
    let stopped = false;
    let busy = false;
    let sawDisconnect = false;
    let restartingSince = 0;
    restartPhase = 'waiting';
    restartStatus = '';
    const enterRestarting = () => {
      if (restartPhase !== 'waiting') return;
      restartPhase = 'restarting';
      restartingSince = Date.now();
    };
    const done = () => {
      stopped = true;
      app.restarting = null;
      location.reload();
    };
    const fail = (msg: string) => {
      restartPhase = 'failed';
      restartStatus = msg;
    };
    const check = async () => {
      if (restartPhase === 'waiting') {
        try {
          const job = await hubJob(target.jobId);
          if (stopped) return;
          if (!job || job.status === 'running') return;
          if (job.status === 'restarting') {
            enterRestarting();
            return;
          }
          // Settled before the hub restarted (e.g. an agent failed and the hub was
          // skipped): the updates page shows the result, no overlay needed.
          stopped = true;
          app.restarting = null;
        } catch {
          // The hub went away before we saw "restarting": it is restarting.
          sawDisconnect = true;
          enterRestarting();
        }
        return;
      }
      if (restartPhase !== 'restarting') return;
      if (Date.now() - restartingSince > RESTART_TIMEOUT_MS) {
        try {
          const job = await hubJob(target.jobId);
          if (stopped) return;
          fail(
            job && job.status !== 'restarting' && job.message
              ? job.message
              : t('shell.restartTimeout'),
          );
        } catch {
          if (!stopped) fail(t('shell.restartTimeout'));
        }
        return;
      }
      try {
        const s = await api.session();
        if (stopped) return;
        // Boot ID changes on every process start — catches sub-2s container restarts even if sawDisconnect never fired.
        if (s.bootId && app.bootId && s.bootId !== app.bootId) return done();
        if (s.version && s.version !== target.fromVersion) return done();
        // Same version answering: either not stopped yet, or rolled back. The job tells.
        const job = await hubJob(target.jobId);
        if (stopped) return;
        if (job && job.status !== 'restarting' && job.status !== 'running') {
          if (sawDisconnect || job.status === 'done' || job.status === 'rolled-back') return done();
          fail(job.message || t('shell.hubUpdateFailed'));
        }
      } catch {
        sawDisconnect = true;
        restartStatus = t('shell.restartWaiting');
      }
    };
    const timer = setInterval(() => {
      if (stopped || busy || restartPhase === 'failed') return;
      busy = true;
      void check().finally(() => (busy = false));
    }, 2000);
    return () => {
      stopped = true;
      clearInterval(timer);
    };
  });
  function closeRestart() {
    app.restarting = null;
  }

  const counts = $derived({
    up: (stacks ?? []).filter((s) => s.status === 'up').length,
    issues: (stacks ?? []).filter((s) => s.status === 'down' || s.status === 'degraded').length,
  });
  const selected = $derived(app.route.page === 'stack' ? app.route.name : '');
  const avatarInitial = $derived((app.user?.username ?? '?').slice(0, 1).toUpperCase());

  export async function refresh() {
    loadHosts();
    if (!app.hosts.length && hostsLoaded) {
      stacks = [];
      return;
    }
    const want = app.host;
    try {
      const r = await api.stacks();
      if (want !== app.host) return; // the user switched hosts meanwhile
      stacks = r.stacks;
      listError = r.error ?? '';
    } catch (e) {
      if (want !== app.host) return;
      stacks = [];
      listError = (e as Error).message;
    }
  }

  async function loadHosts() {
    try {
      const r = await api.hosts();
      app.hosts = r.hosts;
      hostsLoaded = true;
      // first start in hub mode, or a remembered host that was removed
      if (r.hosts.length && !r.hosts.some((h) => h.id === app.host)) setHost(r.hosts[0].id, app.route.page !== 'settings');
    } catch {
      /* the stack list shows the error */
    }
  }

  async function loadHost() {
    try {
      host = await api.host();
    } catch {
      host = null;
    }
  }

  // reload everything when the host changes; poll every 5 s
  $effect(() => {
    void app.host;
    stacks = null;
    listError = '';
    host = null;
    // untracked: refresh reads app.hosts, which loadHosts replaces on every poll
    untrack(() => {
      refresh();
      loadHost();
    });
    const timer = setInterval(() => {
      if (!document.hidden) refresh();
    }, 5000);
    return () => clearInterval(timer);
  });

  function hostDot(h: HostEntry | undefined): string {
    if (!h) return '';
    return h.connected ? 'up' : 'offline';
  }

  function seen(iso?: string): string {
    if (!iso) return t('shell.neverConnected');
    const s = (Date.now() - new Date(iso).getTime()) / 1000;
    if (s < 3600) return t('shell.seenMinutesAgo', { count: Math.max(1, Math.round(s / 60)) });
    if (s < 86400) return t('shell.seenHoursAgo', { count: Math.round(s / 3600) });
    return t('shell.seenDaysAgo', { count: Math.round(s / 86400) });
  }

  // close the mobile nav after navigating
  $effect(() => {
    app.route;
    hostMenu = false;
    userMenu = false;
  });

  async function signOut() {
    const r = await api.logout().catch(() => undefined);
    app.user = null;
    // An SSO user continues to the identity provider's sign-out when it has one.
    if (r?.redirect) {
      location.href = r.redirect;
      return;
    }
    onSignedOut();
  }
</script>

<div class="shell">
  <aside class="rail" aria-label={t('nav.railLabel')}>
    <a class="logo" href={link('')} aria-label={t('nav.brandHome')} title="Moorage"><Icon name="anchor" /></a>
    <nav class="rail-nav" aria-label={t('nav.pages')}>
      {#each pages as p (p.href + p.label)}
        <a class="rail-item" id={p.id} href={p.href} aria-current={p.current ? 'page' : undefined} title={p.label}>
          <span class="rail-ic"><Icon name={p.icon} /></span>
          <span class="rail-lbl">{p.label}</span>
          {#if p.badge}<span class="cnt" class:blue={p.badge.tone === 'blue'} class:badge-bump={!!badgeBumps[p.href]} title={p.badge.title}>{p.badge.n}</span>{/if}
        </a>
      {/each}
    </nav>
    <span class="rail-grow"></span>
    <a class="rail-item" class:cur={app.route.page === 'help'} href="#/help" aria-label={t('nav.help')} title={t('nav.help')}>
      <span class="rail-ic"><Icon name="help" /></span>
      <span class="rail-lbl">{t('nav.help')}</span>
    </a>
  </aside>

  <div class="body">
    <header class="topbar">
      <button type="button" class="search-pill" onclick={() => (paletteOpen = true)} title={t('nav.quickSearchTitle')} aria-label={t('nav.quickSearch')}>
        <Icon name="search" />
        <span class="search-txt">{t('nav.searchPlaceholder')}</span>
        <kbd>Ctrl K</kbd>
      </button>
      <span class="top-grow"></span>
      <!-- Patch 9: a permanent assistant button in the top bar; the panel was
           discoverable mainly through Ctrl+J (the rail item opens the page). -->
      <button
        type="button"
        id="assistant-toggle"
        class="assistant-pill"
        class:cur={assistantPanelShown || app.route.page === 'assistant'}
        onclick={assistantButton}
        aria-expanded={assistantPanelShown}
        aria-label={assistantPanelShown ? t('assistant.closePanelButton') : t('assistant.openPanel')}
        title={assistantPanelShown ? t('assistant.closePanelButton') : t('assistant.openPanel')}
      >
        <Icon name="wand" />
        <span class="assistant-lbl">{t('nav.assistant')}</span>
        <kbd>Ctrl J</kbd>
      </button>
      <div class="pop hostsw" use:dismiss={() => (hostMenu = false)}>
        <button class="host-pill" onclick={() => (hostMenu = !hostMenu)} aria-haspopup="menu" aria-expanded={hostMenu}
          title={cur?.name ?? (hostsLoaded && !app.hosts.length ? t('shell.noHostsYet') : t('shell.host'))}>
          <span class="dot {hostDot(cur)}"></span>
          <span class="hname">{cur?.name ?? (hostsLoaded && !app.hosts.length ? t('shell.noHostsYet') : t('shell.host'))}</span>
          {#if cur?.readOnly}<span class="ro" title={t('shell.readOnlyHost')}><Icon name="lock" /></span>{/if}
          <Icon name="chevronDown" />
        </button>
        {#if hostMenu}
          <div class="menu card menu-pop menu-pop-end" role="menu">
            {#each app.hosts as h (h.id)}
              <button role="menuitemradio" aria-checked={h.id === app.host} class:on={h.id === app.host}
                onclick={() => { hostMenu = false; setHost(h.id); }}>
                <span class="dot {hostDot(h)}"></span>
                <span class="mname">{h.name}</span>
                <span class="mmeta">{h.connected ? (h.kind === 'local' ? t('shell.thisServer') : h.readOnly ? t('shell.readOnlyMeta') : '') : seen(h.lastSeen)}</span>
              </button>
            {/each}
            {#if app.hosts.length}<hr />{/if}
            <a role="menuitem" href="#/settings/hosts" onclick={() => (hostMenu = false)}><Icon name="server" /> {isAdmin() ? t('shell.manageHosts') : t('shell.allHosts')}</a>
          </div>
        {/if}
      </div>
      <div class="pop user" use:dismiss={() => (userMenu = false)}>
        <button class="avatar" class:cur={app.route.page === 'account'} onclick={() => (userMenu = !userMenu)}
          aria-haspopup="menu" aria-expanded={userMenu} title={t('nav.accountTitle', { username: app.user?.username ?? t('nav.account') })}>
          {avatarInitial}
        </button>
        {#if userMenu}
          <div class="menu card end menu-pop menu-pop-end" role="menu" use:menuKeys>
            <p class="menu-user">{app.user?.username}</p>
            {#if !app.demo}<a role="menuitem" href="#/account" onclick={() => (userMenu = false)}><Icon name="userCircle" /> {t('nav.account')}</a>{/if}
            <button role="menuitem" onclick={() => { toggleTheme(); userMenu = false; }}>
              <Icon name={app.theme === 'dark' ? 'sun' : 'moon'} /> {app.theme === 'dark' ? t('nav.lightTheme') : t('nav.darkTheme')}
            </button>
            {#if !app.demo}
              <hr />
              <button role="menuitem" onclick={signOut}><Icon name="logout" /> {t('nav.signOut')}</button>
            {/if}
          </div>
        {/if}
      </div>
    </header>

    {#if app.route.page === 'stack' && stacks && stacks.length > 1}
      <!-- compact stack switcher above the panel (replaces the stack sidebar) -->
      <nav class="stack-pills" aria-label={t('shell.stackSwitcher')}>
        <span class="badge info host-sum">
          {t('shell.hostSummary', { name: cur?.name ?? t('shell.host'), up: counts.up, total: stacks.length })}
        </span>
        <span class="pills-scroll">
          {#each stacks as s (s.name)}
            <a class="stack-pill" class:cur={selected === s.name} class:row-flash={!!sideFlash[s.name]}
              href={link('stacks/' + encodeURIComponent(s.name))} aria-current={selected === s.name ? 'page' : undefined}
              title={`${s.displayName || s.name} · ${t(`status.${s.status}`)}`}>
              <span class="dot {s.status}"></span>
              <span class="pill-name">{s.displayName || s.name}</span>
              {#if !s.managed && !s.coolifyUuid}<span class="ro" title={t('shell.readOnly')}><Icon name="lock" /></span>{/if}
              {#if s.busy || s.coolifyDeploying}<span class="busy" title={t('shell.operationRunning')}></span>{/if}
            </a>
          {/each}
        </span>
        {#if host}
          <span class="meta pills-meta">{engineLabel(host)}{host.stacksDir ? ` · ${host.stacksDir}` : ''}</span>
        {/if}
      </nav>
    {/if}

    <main class="main">
    {#each selfNotices as n (n.hostId + n.stack)}
      <div class="banner alert" role="alert">
        <Icon name="rollback" />
        <span><strong>{t('shell.rollbackTitle')}</strong> {t('shell.rollbackBody', { host: n.hostName, when: new Date(n.at).toLocaleString(), reason: n.reason || n.message })}</span>
        <span class="banner-acts">
          <button type="button" class="btn btn-sm" onclick={() => showSelfLog(n)}>{t('shell.showLog')}</button>
          <a class="btn btn-sm" href={`#/h/${encodeURIComponent(n.hostId)}/stacks/${encodeURIComponent(n.stack)}`}>{t('shell.openStack')}</a>
          <button type="button" class="btn btn-sm btn-primary" onclick={() => ackSelf(n)}>{t('shell.acknowledge')}</button>
        </span>
      </div>
    {/each}
    {#if selfLog !== null}
      <div class="banner self-log" role="dialog" aria-label={t('shell.rollbackLog')}>
        <pre class="mono">{selfLog}</pre>
        <button type="button" class="btn btn-sm" onclick={() => (selfLog = null)}>{t('common.close')}</button>
      </div>
    {/if}
    {#if app.demo}
      <div class="banner info" role="status">
        <Icon name="eye" />
        <span><strong>{t('shell.demoTitle')}</strong> {t('shell.demoBody')}</span>
      </div>
    {/if}
    {#if adminRole && availUpdateVer && dismissedUpdateVer !== availUpdateVer}
      <div class="banner info" role="status">
        <span class="banner-msg">
          <Icon name="cloudDown" />
          <span>{t('shell.updateAvailable', { version: availUpdateVer })}</span>
        </span>
        <span class="banner-acts">
          <a class="btn btn-ghost btn-sm" href="#/settings/hosts">{t('shell.viewUpdates')}</a>
          <button type="button" class="btn btn-ghost btn-icon btn-sm" aria-label={t('shell.dismissUpdateNotice')} onclick={dismissUpdateBanner}>
            <Icon name="x" />
          </button>
        </span>
      </div>
    {/if}
    {#if listError && app.route.page !== 'home'}
      <div class="banner warn" role="status">
        <Icon name="alert" />
        <span>{listError}</span>
      </div>
    {/if}
    <div class="ow-panel">
    {#key routeAnimKey}
      <div class="route-enter">
    {#if app.route.page === 'settings'}
      <SettingsView tab={app.route.tab} addon={app.route.addon} onHostsChanged={loadHosts} />
    {:else if app.route.page === 'monitoring'}
      <MonitoringView tab={app.route.tab} />
    {:else if app.route.page === 'check'}
      {#key app.route.id}<CheckDetail id={app.route.id} />{/key}
    {:else if app.route.page === 'checkForm'}
      {#key JSON.stringify(app.route)}<CheckForm id={app.route.id} host={app.route.host} stack={app.route.stack} kind={app.route.kind} target={app.route.target} />{/key}
    {:else if app.route.page === 'statusPageForm'}
      {#key app.route.id}<StatusPageForm id={app.route.id} />{/key}
    {:else if app.route.page === 'maintenanceForm'}
      {#key app.route.id}<MaintenanceForm id={app.route.id} />{/key}
    {:else if app.route.page === 'updates'}
      <UpdatesView />
    {:else if app.route.page === 'account'}
      <AccountView />
    {:else if app.route.page === 'assistant'}
      <AssistantView />
    {:else if app.route.page === 'help'}
      <HelpView />
    {:else if app.route.page === 'stack'}
      {#key app.route.name}
        <StackDetail name={app.route.name} onChanged={refresh} />
      {/key}
    {:else if app.route.page === 'templates'}
      <TemplatesView />
    {:else if app.route.page === 'template'}
      {#key app.route.source + '/' + app.route.id + '@' + app.host}
        <TemplateDeploy source={app.route.source} id={app.route.id} onCreated={refresh} />
      {/key}
    {:else if app.route.page === 'logs'}
      <LogsView />
    {:else if app.route.page === 'deps'}
      <DepsView />
    {:else if app.route.page === 'new'}
      <NewStack onCreated={(n) => { refresh(); go('stacks/' + encodeURIComponent(n)); }} />
    {:else if hostsLoaded && !app.hosts.length}
      <section class="first">
        <h1 class="ftitle">{t('shell.firstHostTitle')}</h1>
        <p class="meta">{t('shell.firstHostBody')}</p>
        {#if isAdmin()}<a class="btn btn-primary" href="#/settings/hosts"><Icon name="plus" /> {t('shell.addHost')}</a>{/if}
      </section>
    {:else}
      <Home {stacks} {host} onChanged={refresh} />
    {/if}
      </div>
    {/key}
    </div>
  </main>
  </div>
</div>

<CommandPalette bind:open={paletteOpen} />
<AssistantPanel />
<svelte:window onkeydown={assistantKey} onfocus={loadAssistant} />

{#if app.user && app.user.preferences && !app.user.preferences.onboardingDone}
  <ModeOnboarding />
{/if}

{#if app.restarting && restartPhase !== 'waiting'}
  <div class="restart-overlay" role="dialog" aria-modal="true" aria-labelledby="restart-title">
    <div class="card card-pad restart-box">
      <div class="restart-head">
        {#if restartPhase === 'restarting'}<span class="busy"></span>{/if}
        <h2 id="restart-title">
          {restartPhase === 'failed' ? t('shell.restartFailed') : t('shell.restarting')}
        </h2>
      </div>
      <p class="meta">{app.restarting.label}</p>
      {#if restartStatus}
        <p class={restartPhase === 'failed' ? 'error-text' : 'meta'} role={restartPhase === 'failed' ? 'alert' : undefined}>
          {restartStatus}
        </p>
      {/if}
      {#if restartPhase === 'restarting'}
        <p class="meta">{t('shell.restartReloadNote')}</p>
      {/if}
      <div class="restart-actions">
        <button type="button" class="btn" onclick={closeRestart}>{t('common.close')}</button>
      </div>
    </div>
  </div>
{/if}

{#if toasts.length > 0}
  <div class="toasts" aria-live="polite">
    {#each toasts as toast (toast.id)}
      <div class="toast card toast-enter">
        <Icon name="alert" />
        <div class="toast-body">
          <div class="toast-title">{toast.title}</div>
          {#if toast.body}<div class="meta">{toast.body}</div>{/if}
        </div>
        <button type="button" class="btn btn-ghost btn-icon" aria-label={t('common.dismiss')} onclick={() => (toasts = toasts.filter((x) => x.id !== toast.id))}>
          <Icon name="x" />
        </button>
      </div>
    {/each}
  </div>
{/if}

<style>
  /* Patch 7 shell: 64px icon rail + top pill search/host/avatar + one white
     panel (radius 24). The same proportions in the dark theme. */
  .shell {
    min-height: 100svh;
    max-width: 1500px;
    margin: 0 auto;
    padding: 10px 14px 14px 6px;
    display: grid;
    grid-template-columns: var(--rail) minmax(0, 1fr);
    gap: 10px;
    align-items: start;
  }
  .rail {
    position: sticky;
    top: 10px;
    height: calc(100svh - 24px);
    overflow-y: auto;
    scrollbar-width: none;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 4px;
    padding: 6px 0;
  }
  .logo {
    width: 36px;
    height: 36px;
    border-radius: 11px;
    background: var(--buoy);
    color: var(--buoy-ink);
    display: grid;
    place-items: center;
    font-size: 20px;
    margin-bottom: 12px;
    flex: none;
  }
  .logo:hover {
    text-decoration: none;
  }
  .rail-nav {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 4px;
  }
  .rail-grow {
    flex: 1;
  }
  .rail-item {
    position: relative;
    width: 56px;
    padding: 7px 0 5px;
    border-radius: 16px;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 2px;
    color: var(--mist);
    font-size: 10px;
    font-weight: 500;
    line-height: 1.2;
    text-decoration: none;
    transition:
      background-color 120ms var(--ease-out),
      color 120ms var(--ease-out);
  }
  .rail-ic {
    display: grid;
    place-items: center;
    width: 44px;
    height: 30px;
    border-radius: 999px;
    font-size: 19px;
    transition: background-color 120ms var(--ease-out);
  }
  .rail-item:hover {
    color: var(--foam);
    text-decoration: none;
  }
  .rail-item:hover .rail-ic {
    background: var(--rope);
  }
  .rail-item[aria-current='page'],
  .rail-item.cur {
    color: var(--foam);
  }
  .rail-item[aria-current='page'] .rail-ic,
  .rail-item.cur .rail-ic {
    background: var(--rail-cur-bg);
    color: var(--rail-cur-ink);
  }
  .rail-item:focus-visible {
    outline: 2px solid var(--primary);
    outline-offset: 1px;
  }
  .cnt {
    position: absolute;
    top: 2px;
    right: 6px;
    min-width: 18px;
    height: 18px;
    padding: 0 5px;
    border-radius: 999px;
    background: var(--adrift-wash);
    color: var(--adrift-text);
    font-size: 10.5px;
    font-weight: 700;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }
  .cnt.blue {
    background: var(--primary);
    color: var(--primary-ink);
  }

  .body {
    display: grid;
    gap: 10px;
    align-content: start;
    min-width: 0;
  }
  .topbar {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 2px 6px 2px 2px;
    min-width: 0;
    /* same dock room as .main, so host/user menus are not under the panel */
    margin-right: var(--assistant-dock, 0px);
  }
  .search-pill {
    flex: 1;
    max-width: 520px;
    min-width: 0;
    height: 46px;
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 0 10px 0 18px;
    border: 0;
    border-radius: 999px;
    background: var(--card);
    box-shadow: var(--lift);
    color: var(--haze);
    font: 400 14px var(--font);
    cursor: pointer;
    text-align: left;
    transition: box-shadow 120ms var(--ease-out);
  }
  .search-pill:hover {
    box-shadow: var(--lift-raised);
  }
  .search-pill:focus-visible {
    outline: 2px solid var(--primary);
    outline-offset: 2px;
  }
  .search-txt {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .search-pill kbd {
    font: 500 11px var(--mono);
    color: var(--haze);
    background: var(--well);
    border-radius: 6px;
    padding: 2px 7px;
    flex: none;
  }
  .top-grow {
    flex: 1;
  }
  /* Patch 9: permanent assistant button, filled so it is found without Ctrl+J */
  .assistant-pill {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    height: 36px;
    padding: 0 13px;
    border: 0;
    border-radius: 999px;
    background: var(--primary);
    color: var(--primary-ink);
    font: 500 13px var(--font);
    cursor: pointer;
    flex: none;
    transition: transform 120ms var(--ease-out);
  }
  .assistant-pill:hover {
    box-shadow: var(--lift-raised);
  }
  .assistant-pill:active {
    transform: scale(0.97);
  }
  .assistant-pill.cur {
    box-shadow: inset 0 0 0 2px var(--primary-ink);
  }
  .assistant-pill:focus-visible {
    outline: 2px solid var(--primary);
    outline-offset: 2px;
  }
  .assistant-pill kbd {
    font: 500 11px var(--mono);
    background: rgb(255 255 255 / 0.22);
    border-radius: 6px;
    padding: 2px 6px;
  }
  .pop {
    position: relative;
    flex: none;
  }
  .host-pill {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    height: 36px;
    padding: 0 13px;
    border: 0;
    border-radius: 999px;
    background: var(--primary-wash);
    color: var(--rail-cur-ink);
    font: 500 13px var(--font);
    cursor: pointer;
    max-width: 240px;
    transition: transform 120ms var(--ease-out);
  }
  .host-pill:active {
    transform: scale(0.97);
  }
  .host-pill:focus-visible,
  .avatar:focus-visible {
    outline: 2px solid var(--primary);
    outline-offset: 2px;
  }
  .hname {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .ro {
    color: inherit;
    opacity: 0.75;
    font-size: 13px;
    display: inline-flex;
  }
  .avatar {
    width: 38px;
    height: 38px;
    border: 0;
    border-radius: 50%;
    background: var(--primary);
    color: var(--primary-ink);
    font: 500 15px var(--font);
    cursor: pointer;
    display: grid;
    place-items: center;
    transition: transform 120ms var(--ease-out);
  }
  .avatar:active {
    transform: scale(0.97);
  }
  .avatar.cur {
    box-shadow: 0 0 0 2px var(--deep-water), 0 0 0 4px var(--primary);
  }
  .menu {
    position: absolute;
    right: 0;
    top: calc(100% + 6px);
    z-index: 40;
    min-width: min(220px, calc(100vw - 32px));
    max-width: min(360px, calc(100vw - 32px));
    padding: 6px;
    background: var(--pier-raised);
    box-shadow: var(--lift-raised);
    border-radius: var(--r-card);
    display: grid;
    gap: 2px;
    max-height: 60vh;
    overflow-y: auto;
  }
  .menu button,
  .menu a {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 34px;
    padding: 0 11px;
    border: 0;
    border-radius: 10px;
    background: transparent;
    color: var(--mist);
    font: 400 13.5px var(--font);
    text-align: left;
    text-decoration: none;
    cursor: pointer;
    transition:
      background-color 120ms var(--ease-out),
      color 120ms var(--ease-out);
  }
  .menu button:hover,
  .menu a:hover {
    background: var(--well);
    color: var(--foam);
    text-decoration: none;
  }
  .menu .on {
    background: var(--primary-wash);
    color: var(--foam);
    font-weight: 500;
  }
  .menu hr {
    border: 0;
    border-top: 1px solid var(--rope);
    margin: 3px 0;
  }
  .menu-user {
    padding: 6px 11px 2px;
    font-weight: 500;
    color: var(--foam);
  }
  .mname {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .mmeta {
    font-size: 11.5px;
    color: var(--haze);
    white-space: nowrap;
  }
  .dot.offline {
    background: var(--becalmed);
  }

  /* compact stack pills above the panel on a stack detail */
  .stack-pills {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 0 4px;
    min-width: 0;
  }
  .host-sum {
    flex: none;
  }
  .pills-scroll {
    display: flex;
    gap: 6px;
    overflow-x: auto;
    scrollbar-width: none;
    min-width: 0;
    padding: 2px;
  }
  .pills-scroll::-webkit-scrollbar {
    display: none;
  }
  .stack-pill {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 28px;
    padding: 0 12px;
    border-radius: 999px;
    background: var(--becalmed-wash);
    color: var(--mist);
    font-size: 12.5px;
    font-weight: 500;
    text-decoration: none;
    white-space: nowrap;
    flex: none;
    transition:
      background-color 120ms var(--ease-out),
      color 120ms var(--ease-out);
  }
  .stack-pill:hover {
    background: var(--primary-wash);
    color: var(--foam);
    text-decoration: none;
  }
  .stack-pill.cur {
    background: var(--primary-wash);
    color: var(--rail-cur-ink);
  }
  .pills-meta {
    margin-left: auto;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .busy {
    width: 11px;
    height: 11px;
    border-radius: 50%;
    border: 2px solid var(--primary-wash);
    border-top-color: var(--primary);
    animation: spin 0.8s linear infinite;
    flex: none;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }

  .main {
    min-width: 0;
    display: grid;
    gap: 10px;
    align-content: start;
    /* room for the docked assistant */
    margin-right: var(--assistant-dock, 0px);
  }
  .banner {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    padding: 10px 16px;
    border-radius: var(--r-card);
    font-size: 13.5px;
    background: var(--card);
    box-shadow: var(--lift);
  }
  .banner.alert {
    background: var(--adrift-wash);
    color: var(--adrift-text);
  }
  .banner.warn {
    background: var(--signal-wash);
    color: var(--signal-text);
  }
  .banner.info {
    background: var(--info-wash);
    color: var(--foam);
  }
  .banner-msg {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .banner-acts {
    display: flex;
    gap: 6px;
    margin-left: auto;
    flex-wrap: wrap;
    align-items: center;
  }
  .self-log {
    display: grid;
    gap: 8px;
    align-items: start;
  }
  .self-log pre {
    margin: 0;
    max-height: 320px;
    overflow: auto;
    font-size: 12px;
    white-space: pre-wrap;
  }
  .first {
    display: grid;
    gap: 10px;
    justify-items: start;
    max-width: 560px;
  }
  .ftitle {
    font-size: 21px;
    font-weight: 500;
    letter-spacing: -0.01em;
  }

  .toasts {
    position: fixed;
    right: calc(16px + var(--assistant-dock, 0px));
    bottom: 16px;
    z-index: 60;
    display: grid;
    gap: 8px;
    width: min(360px, calc(100vw - 32px));
  }
  .toast {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 11px 14px;
    background: var(--pier-raised);
    border-radius: var(--r-card);
    box-shadow: var(--lift-raised), inset 3px 0 0 var(--adrift);
  }
  .toast-body {
    flex: 1;
    min-width: 0;
  }
  .toast-title {
    font-size: 13px;
    font-weight: 500;
    color: var(--foam);
  }
  .restart-overlay {
    position: fixed;
    inset: 0;
    z-index: 100;
    background: var(--scrim);
    display: grid;
    place-items: center;
    padding: 16px;
  }
  .restart-box {
    width: min(440px, 100%);
    display: grid;
    gap: 8px;
    padding: 20px 22px;
    border-radius: var(--r-panel);
  }
  .restart-head {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .restart-head h2 {
    font-size: 16px;
    font-weight: 500;
  }
  .restart-actions {
    display: flex;
    justify-content: flex-end;
  }

  @media (max-width: 767px) {
    .shell {
      grid-template-columns: 56px minmax(0, 1fr);
      padding: 8px 8px 10px 2px;
      gap: 6px;
    }
    .rail-item {
      width: 50px;
      font-size: 9px;
    }
    .rail-ic {
      width: 40px;
      height: 28px;
      font-size: 17px;
    }
    .search-pill {
      height: 42px;
      padding-left: 14px;
    }
    .search-pill kbd,
    .assistant-pill kbd,
    .assistant-lbl,
    .pills-meta {
      display: none;
    }
    .assistant-pill {
      padding: 0 11px;
    }
    .host-pill {
      max-width: 130px;
      padding: 0 10px;
    }
  }
</style>
