<script lang="ts">
  import { dismiss, menuKeys } from '../lib/dismiss';
  import { untrack } from 'svelte';
  import { api, engineLabel, type HostEntry, type HostInfo, type StackSummary } from '../lib/api';
  import { app, canEdit, currentHost, go, isAdmin, link, monitoringBadge, setHost, toggleTheme, updatesBadge, type NavBadge } from '../lib/state.svelte';
  import Icon, { type IconName } from '../lib/Icon.svelte';
  import StackDetail from './StackDetail.svelte';
  import NewStack from './NewStack.svelte';
  import StackActionBar from './StackActionBar.svelte';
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
  import { chat, open as openAssistant, ask as askAssistant } from '../lib/assistantStore.svelte';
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
      if (chat.open) chat.open = false;
      else openAssistant();
    }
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
  let query = $state('');
  let navOpen = $state(false);
  let hostMenu = $state(false);
  let hostsLoaded = $state(false);
  let searchInput = $state<HTMLInputElement | null>(null);
  let sideCollapsed = $state(false);
  try {
    sideCollapsed = localStorage.getItem('moorage-sidebar-collapsed') === '1';
  } catch {
    /* ignore */
  }
  function toggleSidebar() {
    sideCollapsed = !sideCollapsed;
    try {
      localStorage.setItem('moorage-sidebar-collapsed', sideCollapsed ? '1' : '0');
    } catch {
      /* ignore */
    }
  }
  function stackInitials(name: string): string {
    const clean = name.replace(/[^a-zA-Z0-9]+/g, ' ').trim();
    if (!clean) return name.slice(0, 2).toLowerCase() || 'st';
    const parts = clean.split(/\s+/);
    if (parts.length >= 2) return (parts[0][0] + parts[1][0]).toLowerCase();
    return parts[0].slice(0, 2).toLowerCase();
  }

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

  // M21D: pages live in the sidebar above the stacks (no top row, so nothing folds or overlaps).
  type PageLink = { href: string; label: string; icon: IconName; current: boolean; badge?: NavBadge };
  const pages = $derived<PageLink[]>([
    { href: link(''), label: t('nav.home'), icon: 'home', current: app.route.page === 'home' },
    { href: link('logs'), label: t('nav.logs'), icon: 'logs', current: app.route.page === 'logs' },
    { href: '#/monitoring/checks', label: t('nav.monitoring'), icon: 'pulse', current: onMonitoring, badge: monitoringBadge() },
    { href: link('deps'), label: t('nav.dependencies'), icon: 'hierarchy', current: app.route.page === 'deps' },
    { href: '#/updates', label: t('nav.imageUpdates'), icon: 'cloudDown', current: app.route.page === 'updates', badge: updatesBadge() },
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

  const filtered = $derived.by(() => {
    const q = query.trim().toLowerCase();
    if (!q) return stacks ?? [];
    return (stacks ?? []).filter((s) => {
      const hay = [s.name, s.displayName, s.coolifyProject, ...(s.urls ?? [])].filter(Boolean).join(' ').toLowerCase();
      return hay.includes(q);
    });
  });

  // Select mode (checkboxes + action bar): off by default, admins who can edit only, scoped to
  // the current host. The collapsed sidebar has no room for it.
  let selectMode = $state(false);
  let picked = $state<string[]>([]);
  let pickRunning = $state(false);
  const canSelect = $derived(isAdmin() && canEdit() && (stacks ?? []).some((s) => s.managed && !s.self));
  const selecting = $derived(selectMode && canSelect && !sideCollapsed);
  $effect(() => {
    void app.host;
    selectMode = false;
    picked = [];
  });
  $effect(() => {
    // drop names that vanished (removed stack, search narrowed nothing: picks survive the search)
    const have = new Set((stacks ?? []).map((s) => s.name));
    if (stacks && picked.some((n) => !have.has(n))) picked = picked.filter((n) => have.has(n));
  });
  function togglePick(name: string) {
    picked = picked.includes(name) ? picked.filter((n) => n !== name) : [...picked, name];
  }

  const hasCoolifyGroups =$derived(filtered.some((s) => !!s.coolifyUuid || !!s.coolifyProject));
  let collapsedGroups = $state<Record<string, boolean>>({});
  try {
    const raw = localStorage.getItem('moorage-sidebar-groups');
    if (raw) collapsedGroups = JSON.parse(raw) as Record<string, boolean>;
  } catch {
    /* ignore */
  }
  function toggleGroup(key: string) {
    collapsedGroups = { ...collapsedGroups, [key]: !collapsedGroups[key] };
    try {
      localStorage.setItem('moorage-sidebar-groups', JSON.stringify(collapsedGroups));
    } catch {
      /* ignore */
    }
  }

  const groupedStacks = $derived.by(() => {
    if (!hasCoolifyGroups) return [] as { key: string; label: string; items: StackSummary[] }[];
    const managed: StackSummary[] = [];
    const coolifyByProj = new Map<string, StackSummary[]>();
    const coolifySys: StackSummary[] = [];
    const other: StackSummary[] = [];
    for (const s of filtered) {
      if (s.managed) {
        managed.push(s);
      } else if (s.coolifyUuid || s.coolifyProject) {
        const proj = s.coolifyProject || 'Coolify';
        const list = coolifyByProj.get(proj) ?? [];
        list.push(s);
        coolifyByProj.set(proj, list);
      } else if (s.name === 'coolify' || s.name === 'coolify-proxy') {
        coolifySys.push(s);
      } else {
        other.push(s);
      }
    }
    const groups: { key: string; label: string; items: StackSummary[] }[] = [];
    if (managed.length) groups.push({ key: 'managed', label: t('shell.groupManaged'), items: managed });
    for (const proj of [...coolifyByProj.keys()].sort((a, b) => a.localeCompare(b))) {
      const items = [...(coolifyByProj.get(proj) ?? [])].sort((a, b) =>
        (a.displayName || a.name).localeCompare(b.displayName || b.name),
      );
      groups.push({ key: `coolify:${proj}`, label: t('shell.groupCoolifyProject', { project: proj }), items });
    }
    if (coolifySys.length) groups.push({ key: 'coolify-system', label: t('shell.groupCoolifySystem'), items: coolifySys });
    if (other.length) groups.push({ key: 'other', label: t('shell.groupOther'), items: other });
    return groups;
  });
  const counts = $derived({
    up: (stacks ?? []).filter((s) => s.status === 'up').length,
    issues: (stacks ?? []).filter((s) => s.status === 'down' || s.status === 'degraded').length,
  });
  const selected = $derived(app.route.page === 'stack' ? app.route.name : '');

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
    navOpen = false;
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

<div class="shell" class:nav-open={navOpen}>
  <header class="topnav panel">
    <button class="btn btn-ghost nav-toggle" onclick={() => (navOpen = !navOpen)} aria-expanded={navOpen} aria-label={t('nav.toggleStacksMenu')}>
      <Icon name={navOpen ? 'x' : 'menu'} />
    </button>
    <a class="brand" href={link('')} aria-label={t('nav.brandHome')}>
      <span class="logo"><Icon name="anchor" /></span>
      <span class="word">Moorage</span>
    </a>
    <nav class="top-pages" aria-label={t('nav.pages')}>
      {#each pages as p (p.href)}
        <a class="pg" href={p.href} aria-current={p.current ? 'page' : undefined} title={p.label}>
          <Icon name={p.icon} />
          <span class="t">{p.label}</span>
          {#if p.badge}<span class="cnt" class:blue={p.badge.tone === 'blue'} class:badge-bump={!!badgeBumps[p.href]} title={p.badge.title}>{p.badge.n}</span>{/if}
        </a>
      {/each}
    </nav>
    <span class="top-grow"></span>
    {#if canEdit() && cur?.connected}
      <a class="tab top-icon" href={link('new')} aria-label={t('nav.newStack')} title={t('nav.newStack')}><Icon name="plus" /></a>
    {/if}
    <button type="button" class="tab pal-btn" onclick={() => (paletteOpen = true)} title={t('nav.quickSearchTitle')} aria-label={t('nav.quickSearch')}>
      <Icon name="search" /> <kbd class="kbd-hint">Ctrl K</kbd>
    </button>
    <a class="tab top-icon" class:cur={app.route.page === 'help'} href="#/help" aria-label={t('nav.help')} title={t('nav.help')}><Icon name="help" /></a>
    {#if assistantOn}
      <button type="button" id="assistant-toggle" class="tab pal-btn" onclick={() => (chat.open ? (chat.open = false) : openAssistant())} title={t('nav.assistantTitle')} aria-label={t('nav.assistant')} aria-expanded={chat.open}>
        <Icon name="wand" />
      </button>
    {/if}
    <div class="pop user" use:dismiss={() => (userMenu = false)}>
      <button class="tab user-btn" class:cur={app.route.page === 'account'} onclick={() => (userMenu = !userMenu)}
        aria-haspopup="menu" aria-expanded={userMenu} title={t('nav.accountTitle', { username: app.user?.username ?? t('nav.account') })}>
        <Icon name="userCircle" /> <span class="uname">{app.user?.username}</span> <Icon name="chevronDown" />
      </button>
      {#if userMenu}
        <div class="menu card end menu-pop menu-pop-end" role="menu" use:menuKeys>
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

  {#snippet stackRow(s: StackSummary)}
    {@const disp = s.displayName || s.name}
    {#if selecting}
      {@const can = s.managed && !s.self}
      <label class="stack-item pick" class:off={!can} title={s.self ? t('shell.moorageItself') : !s.managed ? t('shell.readOnlyStack') : disp}>
        <input type="checkbox" checked={picked.includes(s.name)} disabled={!can || pickRunning} onchange={() => togglePick(s.name)} />
        <span class="dot {s.status}" title={t(`status.${s.status}`)}></span>
        <span class="name">{disp}</span>
        {#if s.total}<span class="svc num" class:partial={s.running > 0 && s.running < s.total} title={t('palette.running', { running: s.running, total: s.total })}>{s.running}/{s.total}</span>{/if}
      </label>
    {:else}
      <a class="stack-item" class:row-flash={!!sideFlash[s.name]} href={link('stacks/' + encodeURIComponent(s.name))} aria-current={selected === s.name ? 'page' : undefined}
        title={`${disp} · ${t(`status.${s.status}`)}`}>
        <span class="dot {s.status}" title={t(`status.${s.status}`)}></span>
        <span class="ini" aria-hidden="true">{stackInitials(disp)}<span class="dot {s.status}"></span></span>
        <span class="name">{disp}</span>
        {#if s.total}<span class="svc num" class:partial={s.running > 0 && s.running < s.total} title={t('palette.running', { running: s.running, total: s.total })}>{s.running}/{s.total}</span>{/if}
        {#if s.busy || s.coolifyDeploying}<span class="busy" title={t('shell.operationRunning')}></span>{/if}
        {#if !s.managed && !s.coolifyUuid}<span class="ro" title={t('shell.readOnly')}><Icon name="lock" /></span>{/if}
      </a>
    {/if}
  {/snippet}

  <div class="body" class:collapsed={sideCollapsed}>
    <aside class="side panel" aria-label={t('shell.stacks')}>
      <div class="side-top">
        <div class="hostsw" use:dismiss={() => (hostMenu = false)}>
          <button class="host-btn" onclick={() => (hostMenu = !hostMenu)} aria-haspopup="menu" aria-expanded={hostMenu}
            title={cur?.name ?? (hostsLoaded && !app.hosts.length ? t('shell.noHostsYet') : t('shell.host'))}>
            <span class="dot {hostDot(cur)}"></span>
            <span class="hname">{cur?.name ?? (hostsLoaded && !app.hosts.length ? t('shell.noHostsYet') : t('shell.host'))}</span>
            {#if cur?.readOnly}<span class="ro" title={t('shell.readOnlyHost')}><Icon name="lock" /></span>{/if}
            <span class="hsel"><Icon name="selector" /></span>
          </button>
          {#if hostMenu}
            <div class="menu card menu-pop" role="menu">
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
        <button type="button" class="btn btn-ghost btn-icon collapse-btn" onclick={toggleSidebar}
          aria-label={sideCollapsed ? t('shell.expandSidebar') : t('shell.collapseSidebar')}
          title={sideCollapsed ? t('shell.expandSidebar') : t('shell.collapseSidebar')}>
          <Icon name={sideCollapsed ? 'chevronRight' : 'chevronLeft'} />
        </button>
      </div>

      <!-- svelte-ignore a11y_click_events_have_key_events -->
      <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
      <label class="search" onclick={() => { if (sideCollapsed) { toggleSidebar(); setTimeout(() => searchInput?.focus(), 20); } }}>
        <Icon name="search" />
        <span class="sr-only">{t('shell.searchStacks')}</span>
        <input bind:this={searchInput} bind:value={query} placeholder={t('shell.searchStacks')} spellcheck="false" />
      </label>
      {#if canSelect && !sideCollapsed}
        <button type="button" class="btn btn-sm btn-ghost sel-btn" class:on={selectMode} aria-pressed={selectMode} disabled={pickRunning}
          onclick={() => { selectMode = !selectMode; picked = []; }}>
          {selectMode ? t('shell.doneSelecting') : t('shell.select')}
        </button>
      {/if}

      <nav class="list">
        {#if stacks === null}
          {#each [1, 2, 3, 4] as i (i)}
            <div class="stack-item"><span class="skeleton" style="width:8px;height:8px;border-radius:50%"></span><span class="skeleton slbl" style="height:10px;width:{60 + i * 12}px"></span></div>
          {/each}
        {:else if filtered.length === 0}
          <p class="meta empty slbl">{query ? t('shell.noStackMatches') : listError ? '' : t('shell.noStacksYet')}</p>
        {:else if hasCoolifyGroups}
          {#each groupedStacks as grp (grp.key)}
            {@const collapsed = !!collapsedGroups[grp.key] && !query.trim()}
            <div class="sgrp">
              <button type="button" class="sgrp-btn" onclick={() => toggleGroup(grp.key)} aria-expanded={!collapsed}>
                <Icon name="chevronDown" />
                <span class="sgrp-lbl">{grp.label}</span>
                <span class="meta num">{grp.items.length}</span>
              </button>
              {#if !collapsed}
                {#each grp.items as s (s.name)}
                  {@render stackRow(s)}
                {/each}
              {/if}
            </div>
          {/each}
        {:else}
          {#each filtered as s (s.name)}
            {@render stackRow(s)}
          {/each}
        {/if}
      </nav>

      {#if selecting && stacks}
        <StackActionBar {stacks} bind:picked bind:running={pickRunning} onChanged={refresh} />
      {/if}

      <div class="side-foot">
        {#if listError}<p class="warn"><Icon name="alert" /> {listError}</p>{/if}
        <div class="host">
          <span class="dot" class:up={host?.reachable} class:down={host && !host.reachable}></span>
          <span class="meta truncate">{engineLabel(host) || (cur?.connected === false ? t('shell.agentOffline') : 'Docker')}{host?.stacksDir ? ` · ${host.stacksDir}` : ''}</span>
        </div>
        <div class="foot-row">
          <span class="meta num">{t('shell.stackCount', { count: stacks?.length ?? 0 })} · {t('shell.upCount', { count: counts.up })}{#if counts.issues}<span class="issues"> · {t('shell.needAttention', { count: counts.issues })}</span>{/if}</span>
        </div>
      </div>
    </aside>

    <main class="main">
    {#each selfNotices as n (n.hostId + n.stack)}
      <div class="card self-banner" role="alert">
        <Icon name="rollback" />
        <span><strong>{t('shell.rollbackTitle')}</strong> {t('shell.rollbackBody', { host: n.hostName, when: new Date(n.at).toLocaleString(), reason: n.reason || n.message })}</span>
        <span class="self-acts">
          <button type="button" class="btn btn-sm" onclick={() => showSelfLog(n)}>{t('shell.showLog')}</button>
          <a class="btn btn-sm" href={`#/h/${encodeURIComponent(n.hostId)}/stacks/${encodeURIComponent(n.stack)}`}>{t('shell.openStack')}</a>
          <button type="button" class="btn btn-sm btn-primary" onclick={() => ackSelf(n)}>{t('shell.acknowledge')}</button>
        </span>
      </div>
    {/each}
    {#if selfLog !== null}
      <div class="card self-log" role="dialog" aria-label={t('shell.rollbackLog')}>
        <pre class="mono">{selfLog}</pre>
        <button type="button" class="btn btn-sm" onclick={() => (selfLog = null)}>{t('common.close')}</button>
      </div>
    {/if}
    {#if app.demo}
      <div class="card demo-banner" role="status">
        <Icon name="eye" />
        <span><strong>{t('shell.demoTitle')}</strong> {t('shell.demoBody')}</span>
      </div>
    {/if}
    {#if adminRole && availUpdateVer && dismissedUpdateVer !== availUpdateVer}
      <div class="card upd-banner" role="status">
        <span class="upd-msg">
          <Icon name="cloudDown" />
          <span>{t('shell.updateAvailable', { version: availUpdateVer })}</span>
        </span>
        <span class="upd-actions">
          <a class="btn btn-ghost" href="#/settings/hosts">{t('shell.viewUpdates')}</a>
          <button type="button" class="btn btn-ghost btn-icon" aria-label={t('shell.dismissUpdateNotice')} onclick={dismissUpdateBanner}>
            <Icon name="x" />
          </button>
        </span>
      </div>
    {/if}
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
      <section class="card card-pad first">
        <h1 class="ftitle">{t('shell.firstHostTitle')}</h1>
        <p class="meta">{t('shell.firstHostBody')}</p>
        {#if isAdmin()}<a class="btn btn-primary" href="#/settings/hosts"><Icon name="plus" /> {t('shell.addHost')}</a>{/if}
      </section>
    {:else}
      <Home {stacks} {host} />
    {/if}
      </div>
    {/key}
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
  .shell {
    min-height: 100svh;
    max-width: 1464px;
    margin: 0 auto;
    padding: 0 8px 8px;
    display: grid;
    grid-template-rows: auto minmax(0, 1fr);
    gap: 8px;
  }
  .topnav {
    position: sticky;
    top: 4px;
    z-index: 20;
    display: flex;
    align-items: center;
    gap: 2px;
    padding: 3px 6px;
    margin-top: 4px;
  }
  .top-pages {
    display: flex;
    align-items: center;
    gap: 2px;
    min-width: 0;
  }
  .pg {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 28px;
    padding: 0 8px;
    border-radius: var(--r-md);
    color: var(--mist);
    text-decoration: none;
    font-size: 13px;
    white-space: nowrap;
    transition:
      transform 120ms var(--ease-out),
      background-color 120ms var(--ease-out),
      color 120ms var(--ease-out);
  }
  .pg:active {
    transform: scale(0.97);
  }
  .pg:hover {
    background: var(--rope);
    color: var(--foam);
    text-decoration: none;
  }
  .pg[aria-current='page'] {
    background: var(--buoy-wash);
    color: var(--foam);
    font-weight: 500;
  }
  .top-grow {
    flex: 1;
  }
  .top-icon {
    padding: 0 8px;
  }
  .body {
    display: grid;
    grid-template-columns: var(--sidebar) minmax(0, 1fr);
    gap: 8px;
    align-items: start;
    transition: grid-template-columns 200ms var(--ease-out);
  }
  .slbl {
    transition: opacity 150ms var(--ease-out);
  }
  .body.collapsed {
    grid-template-columns: 56px minmax(0, 1fr);
  }
  .toasts {
    position: fixed;
    right: 16px;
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
    padding: 9px 11px;
    background: var(--pier-raised);
    box-shadow: 0 0 0 1px var(--rope-strong), inset 3px 0 0 var(--adrift);
  }
  .toast-body {
    flex: 1;
    min-width: 0;
  }
  .toast-title {
    font-size: 13px;
    font-weight: 600;
    color: var(--foam);
  }
  .side {
    position: sticky;
    top: 46px;
    height: calc(100svh - 54px);
    display: flex;
    flex-direction: column;
    padding: 5px;
  }
  .side-top {
    display: flex;
    align-items: center;
    gap: 3px;
    margin-bottom: 3px;
  }
  .side-top .hostsw {
    flex: 1;
    min-width: 0;
    margin-bottom: 0;
  }
  .collapse-btn {
    flex: none;
    width: 30px;
    height: 30px;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 7px;
    color: var(--foam);
    text-decoration: none;
    margin-right: 8px;
    flex: none;
  }
  .logo {
    width: 20px;
    height: 20px;
    border-radius: 6px;
    background: var(--buoy);
    color: var(--buoy-ink);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 13px;
  }
  .word {
    font-weight: 600;
    font-size: 14px;
  }
  .search {
    display: flex;
    align-items: center;
    gap: 7px;
    height: 28px;
    padding: 0 8px;
    margin-bottom: 3px;
    border-radius: var(--r-md);
    background: var(--well);
    color: var(--murk);
    box-shadow: inset 0 0 0 1px var(--rope);
    cursor: text;
  }
  .search:focus-within {
    box-shadow:
      0 0 0 2px var(--buoy),
      0 0 0 5px var(--buoy-wash);
  }
  .search input {
    flex: 1;
    min-width: 0;
    border: 0;
    background: transparent;
    color: var(--foam);
    font: 400 13px var(--font);
    outline: none;
  }
  .search input::placeholder {
    color: var(--haze);
  }
  .list {
    flex: 1;
    overflow-y: auto;
    display: grid;
    align-content: start;
    gap: 1px;
  }
  .stack-item {
    display: flex;
    align-items: center;
    gap: 7px;
    height: 28px;
    padding: 0 8px;
    border-radius: var(--r-md);
    color: var(--mist);
    text-decoration: none;
    font-size: 13px;
    transition:
      background-color 120ms var(--ease-out),
      color 120ms var(--ease-out);
  }
  .stack-item.pick {
    cursor: pointer;
  }
  .stack-item.pick.off {
    opacity: 0.5;
    cursor: default;
  }
  .stack-item.pick input {
    accent-color: var(--buoy);
    width: 16px;
    height: 16px;
    margin: 0;
    flex: none;
  }
  .sel-btn {
    justify-self: start;
    margin: -1px 0 4px;
  }
  .stack-item:hover {
    background: var(--rope);
    text-decoration: none;
    color: var(--foam);
  }
  .stack-item[aria-current='page'] {
    background: var(--buoy-wash);
    color: var(--foam);
    font-weight: 500;
  }
  .ini {
    display: none;
    position: relative;
    width: 24px;
    height: 24px;
    border-radius: 6px;
    background: var(--pier-raised);
    color: var(--mist);
    font-size: 11px;
    font-weight: 600;
    place-items: center;
    flex: none;
  }
  .ini .dot {
    position: absolute;
    right: -2px;
    bottom: -2px;
    width: 7px;
    height: 7px;
    box-shadow: 0 0 0 2px var(--panel);
  }
  .body.collapsed .side-top {
    flex-direction: column;
    gap: 4px;
  }
  .body.collapsed .hostsw {
    width: 100%;
  }
  .body.collapsed .host-btn {
    justify-content: center;
    padding: 0;
  }
  .body.collapsed .hname,
  .body.collapsed .hsel,
  .body.collapsed .host-btn .ro,
  .body.collapsed .search input,
  .body.collapsed .slbl,
  .body.collapsed .stack-item > .dot,
  .body.collapsed .stack-item .name,
  .body.collapsed .stack-item .ro,
  .body.collapsed .stack-item .svc,
  .body.collapsed .stack-item .busy,
  .body.collapsed .sgrp-btn,
  .body.collapsed .side-foot {
    display: none;
  }
  .body.collapsed .search {
    justify-content: center;
    padding: 0;
    cursor: pointer;
  }
  .body.collapsed .stack-item {
    justify-content: center;
    padding: 0;
  }
  .body.collapsed .ini {
    display: grid;
  }
  .body.collapsed .hostsw .menu {
    left: 0;
    right: auto;
    min-width: 210px;
  }
  .svc {
    flex: none;
    font-size: 11px;
    color: var(--haze);
  }
  .svc.partial {
    color: var(--signal-text);
  }
  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .ro {
    color: var(--murk);
    font-size: 13px;
    display: inline-flex;
  }
  .busy {
    width: 12px;
    height: 12px;
    border-radius: 50%;
    border: 2px solid var(--buoy-wash);
    border-top-color: var(--buoy);
    animation: spin 0.8s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  .sgrp {
    display: grid;
    gap: 1px;
    margin-bottom: 4px;
  }
  .sgrp-btn {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 2px 8px;
    border: 0;
    border-radius: var(--r-sm);
    background: transparent;
    color: var(--haze);
    font: 600 11px var(--font);
    text-transform: uppercase;
    letter-spacing: 0.04em;
    cursor: pointer;
    text-align: left;
  }
  .sgrp-btn:hover {
    color: var(--foam);
    background: var(--rope);
  }
  .sgrp-lbl {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .empty {
    padding: 8px 10px;
  }
  .cnt {
    min-width: 20px;
    height: 20px;
    padding: 0 6px;
    border-radius: 999px;
    background: var(--adrift-wash);
    color: var(--adrift-text);
    font-size: 11px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }
  .cnt.blue {
    background: var(--info-wash);
    color: var(--info-text);
  }
  .side-foot {
    display: grid;
    gap: 3px;
    padding: 5px 5px 1px 8px;
    border-top: 1px solid var(--rope);
  }
  .host {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .host .dot {
    width: 6px;
    height: 6px;
  }
  .hostsw {
    position: relative;
    margin-bottom: 8px;
  }
  .host-btn {
    display: flex;
    align-items: center;
    gap: 7px;
    width: 100%;
    height: 30px;
    padding: 0 7px 0 8px;
    transition:
      transform 120ms var(--ease-out),
      background-color 120ms var(--ease-out);
    border: 0;
    border-radius: var(--r-md);
    background: var(--rope);
    color: var(--foam);
    font: 500 13px var(--font);
    cursor: pointer;
    text-align: left;
  }
  .host-btn:hover {
    background: var(--rope-strong);
  }
  .host-btn:active {
    transform: scale(0.97);
  }
  .host-btn:focus-visible {
    outline: 2px solid var(--buoy);
  }
  .hname {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .host-btn :global(.icon:last-child) {
    color: var(--haze);
  }
  .dot.offline {
    background: var(--becalmed);
  }
  .menu {
    position: absolute;
    left: 0;
    right: 0;
    top: 34px;
    z-index: 20;
    padding: 4px;
    background: var(--pier-raised);
    box-shadow: var(--lift-raised);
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
    min-height: 30px;
    padding: 0 9px;
    transition:
      transform 120ms var(--ease-out),
      background-color 120ms var(--ease-out),
      color 120ms var(--ease-out);
    border: 0;
    border-radius: var(--r-sm);
    background: transparent;
    color: var(--mist);
    font: 400 13px var(--font);
    text-align: left;
    text-decoration: none;
    cursor: pointer;
  }
  .menu button:hover,
  .menu a:hover {
    background: var(--rope-strong);
    color: var(--foam);
  }
  .menu button:active,
  .menu a:active {
    transform: scale(0.97);
  }
  .menu .on {
    background: var(--buoy-wash);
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
    font-size: 11px;
    color: var(--haze);
    white-space: nowrap;
  }
  .menu hr {
    border: 0;
    border-top: 1px solid var(--rope);
    margin: 2px 0;
  }
  .first {
    display: grid;
    gap: 10px;
    justify-items: start;
    max-width: 560px;
  }
  .ftitle {
    font-size: 20px;
    font-weight: 600;
    letter-spacing: -0.015em;
  }
  .foot-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-height: 0;
  }
  .foot-row:first-of-type {
    min-height: 0;
  }
  .issues {
    color: var(--adrift-text);
  }
  .warn {
    display: flex;
    gap: 6px;
    font-size: 12px;
    color: var(--signal-text);
  }
  .truncate {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .main {
    min-width: 0;
    /* M19E: room for the docked assistant */
    margin-right: var(--assistant-dock, 0px);
  }
  .nav-toggle {
    display: none;
  }
  .tab {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 28px;
    padding: 0 8px;
    transition:
      transform 120ms var(--ease-out),
      background-color 120ms var(--ease-out),
      color 120ms var(--ease-out);
    border: 0;
    border-radius: var(--r-md);
    background: transparent;
    color: var(--mist);
    font: 400 13px var(--font);
    text-decoration: none;
    white-space: nowrap;
    cursor: pointer;
  }
  .tab:hover {
    background: var(--rope);
    color: var(--foam);
    text-decoration: none;
  }
  .tab:active {
    transform: scale(0.97);
  }
  /* chevron follows the open state of its menu */
  .user-btn :global(.icon:last-child) {
    transition: transform 180ms var(--ease-out);
  }
  .user-btn[aria-expanded='true'] :global(.icon:last-child) {
    transform: rotate(180deg);
  }
  .tab:focus-visible {
    outline: 2px solid var(--buoy);
  }
  .tab.cur {
    background: var(--buoy-wash);
    color: var(--foam);
    font-weight: 500;
  }
  .pop {
    position: relative;
  }
  .uname {
    max-width: 140px;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .menu.end {
    left: auto;
    right: 0;
    min-width: 200px;
  }
  .self-banner {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    padding: 8px 12px;
    margin-bottom: 8px;
    box-shadow: inset 0 0 0 1px var(--adrift);
  }
  .self-acts {
    display: flex;
    gap: 6px;
    margin-left: auto;
    flex-wrap: wrap;
  }
  .self-log {
    padding: 9px;
    margin-bottom: 8px;
    display: grid;
    gap: 8px;
  }
  .self-log pre {
    margin: 0;
    max-height: 320px;
    overflow: auto;
    font-size: 12px;
    white-space: pre-wrap;
  }
  .demo-banner {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 7px 11px;
    margin-bottom: 8px;
    font-size: 13px;
    color: var(--foam);
    background: var(--info-wash);
    box-shadow: inset 0 0 0 1px var(--rope-strong);
  }
  .upd-banner {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
    padding: 7px 11px;
    margin-bottom: 8px;
    max-width: 880px;
    background: var(--buoy-wash);
    box-shadow: inset 0 0 0 1px var(--rope-strong);
  }
  .upd-msg {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 13px;
    color: var(--foam);
  }
  .upd-actions {
    display: inline-flex;
    align-items: center;
    gap: 4px;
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
  }
  .restart-head {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .restart-head h2 {
    font-size: 16px;
    font-weight: 600;
  }
  .restart-actions {
    display: flex;
    justify-content: flex-end;
  }

  .pal-btn {
    border: 0;
    background: transparent;
    cursor: pointer;
    font: 500 13px var(--font);
    gap: 6px;
  }
  .kbd-hint {
    font: 500 11px var(--mono);
    color: var(--haze);
    padding: 1px 5px;
    border-radius: 5px;
    background: var(--well);
    box-shadow: inset 0 0 0 1px var(--rope);
  }

  @media (max-width: 900px) {
    .pg .t,
    .kbd-hint,
    .uname {
      display: none;
    }
  }

  @media (max-width: 767px) {
    .shell {
      padding: 0 8px 8px;
    }
    .body,
    .body.collapsed {
      grid-template-columns: minmax(0, 1fr);
    }
    .side {
      display: none;
      position: static;
      height: auto;
      min-height: calc(100svh - 58px);
    }
    .nav-open .side {
      display: flex;
    }
    .nav-open .main {
      display: none;
    }
    .collapse-btn {
      display: none;
    }
    .nav-toggle {
      display: inline-flex;
    }
    .stack-item {
      height: 42px;
      font-size: 14px;
    }
    .pg,
    .tab {
      height: 36px;
    }
  }
</style>
