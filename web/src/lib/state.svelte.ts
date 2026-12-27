// App-wide reactive state: session, hash route, theme.
import { api, type CoolifyNameMeta, type HostEntry, type NavSummary, type User, type UserPreferences } from './api';

export type SettingsTab =
  | 'general'
  | 'hosts'
  | 'backups'
  | 'shared-vars'
  | 'connections'
  | 'notifications'
  | 'audit'
  | 'users'
  | 'templates'
  | 'addons'
  | 'addon'
  | 'integrations'
  | 'import'
  | 'proxy';
export type MonitoringTab = 'checks' | 'status-pages' | 'maintenance';

export type Route =
  | { page: 'home' }
  | { page: 'new' }
  | { page: 'logs' }
  | { page: 'deps' }
  | { page: 'templates' }
  | { page: 'template'; source: string; id: string }
  | { page: 'stack'; name: string; tab?: 'history'; at?: number }
  | { page: 'settings'; tab: SettingsTab; addon?: string }
  | { page: 'monitoring'; tab: MonitoringTab }
  | { page: 'check'; id: number }
  | { page: 'checkForm'; id: number | null; host?: string; stack?: string; kind?: 'tls' | 'domain'; target?: string }
  | { page: 'statusPageForm'; id: number | null }
  | { page: 'updates' }
  | { page: 'account' }
  | { page: 'assistant' }
  | { page: 'help' }
  | { page: 'maintenanceForm'; id: number | null };

const globalPages = ['settings', 'monitoring', 'hosts', 'checks', 'status-pages', 'maintenance', 'updates', 'notifications', 'audit', 'template-sources', 'users', 'account', 'assistant', 'help'];

// Routes: #/h/<host>, #/h/<host>/new, #/h/<host>/stacks/<name>, #/settings/hosts.
// Older links without a host (#/stacks/<name>) open on the current host.
function parse(hash: string): { route: Route; host?: string } {
  let h = hash.replace(/^#\/?/, '');
  const [path, query = ''] = h.split('?');
  const q = new URLSearchParams(query);
  if (path === 'settings' || path === 'settings/hosts' || path === 'hosts') return { route: { page: 'settings', tab: 'hosts' } };
  if (path === 'settings/general') return { route: { page: 'settings', tab: 'general' } };
  if (path === 'settings/backups') return { route: { page: 'settings', tab: 'backups' } };
  if (path === 'settings/shared-vars') return { route: { page: 'settings', tab: 'shared-vars' } };
  if (path === 'settings/connections') return { route: { page: 'settings', tab: 'connections' } };
  if (path === 'settings/notifications' || path === 'notifications') return { route: { page: 'settings', tab: 'notifications' } };
  if (path === 'settings/audit' || path === 'audit') return { route: { page: 'settings', tab: 'audit' } };
  if (path === 'settings/users' || path === 'users') return { route: { page: 'settings', tab: 'users' } };
  if (path === 'settings/templates' || path === 'template-sources') return { route: { page: 'settings', tab: 'templates' } };
  if (path === 'settings/addons') return { route: { page: 'settings', tab: 'addons' } };
  const am = /^settings\/addon\/([^/]+)$/.exec(path);
  if (am) return { route: { page: 'settings', tab: 'addon', addon: decodeURIComponent(am[1]) } };
  if (path === 'settings/integrations') return { route: { page: 'settings', tab: 'integrations' } };
  if (path === 'settings/import' || path === 'import') return { route: { page: 'settings', tab: 'import' } };
  if (path === 'settings/proxy') return { route: { page: 'settings', tab: 'proxy' } };
  if (path === 'monitoring' || path === 'monitoring/checks' || path === 'checks') return { route: { page: 'monitoring', tab: 'checks' } };
  if (path === 'monitoring/status-pages' || path === 'status-pages') return { route: { page: 'monitoring', tab: 'status-pages' } };
  if (path === 'monitoring/maintenance' || path === 'maintenance') return { route: { page: 'monitoring', tab: 'maintenance' } };
  if (path === 'updates') return { route: { page: 'updates' } };
  if (path === 'account') return { route: { page: 'account' } };
  if (path === 'assistant') return { route: { page: 'assistant' } };
  if (path === 'help') return { route: { page: 'help' } };
  if (path === 'maintenance/new') return { route: { page: 'maintenanceForm', id: null } };
  const mm = /^maintenance\/(\d+)$/.exec(path);
  if (mm) return { route: { page: 'maintenanceForm', id: Number(mm[1]) } };
  if (path === 'status-pages/new') return { route: { page: 'statusPageForm', id: null } };
  const sm = /^status-pages\/(\d+)(\/edit)?$/.exec(path);
  if (sm) return { route: { page: 'statusPageForm', id: Number(sm[1]) } };
  if (path === 'checks/new') {
    const k = q.get('kind');
    const kind = k === 'tls' || k === 'domain' ? k : undefined;
    return { route: { page: 'checkForm', id: null, host: q.get('host') ?? undefined, stack: q.get('stack') ?? undefined, kind, target: q.get('target') ?? undefined } };
  }
  const cm = /^checks\/(\d+)(\/edit)?$/.exec(path);
  if (cm) return { route: cm[2] ? { page: 'checkForm', id: Number(cm[1]) } : { page: 'check', id: Number(cm[1]) } };
  let host: string | undefined;
  const hm = /^h\/([^/]+)\/?(.*)$/.exec(h);
  if (hm) {
    host = decodeURIComponent(hm[1]);
    h = hm[2];
  }
  if (h === 'new') return { route: { page: 'new' }, host };
  if (h === 'logs') return { route: { page: 'logs' }, host };
  if (h === 'deps') return { route: { page: 'deps' }, host };
  if (h === 'templates') return { route: { page: 'templates' }, host };
  const tm = /^templates\/([^/?]+)\/([^/?]+)$/.exec(h);
  if (tm) return { route: { page: 'template', source: decodeURIComponent(tm[1]), id: decodeURIComponent(tm[2]) }, host };
  // #/h/<host>/stacks/<name>/history?at=<unix> opens the timeline at the 2 h before that time.
  const m = /^stacks\/([^/?]+)(\/history)?(?:\?.*)?$/.exec(h);
  if (m) {
    const at = Number(q.get('at'));
    const route: Route = { page: 'stack', name: decodeURIComponent(m[1]) };
    if (m[2]) route.tab = 'history';
    if (m[2] && Number.isInteger(at) && at > 0) route.at = at;
    return { route, host };
  }
  return { route: { page: 'home' }, host };
}

// isKnownRoute reports whether a hash is a page of this app (M19E: links in assistant
// answers are clickable only then). Unknown paths fall back to the home page in parse.
export function isKnownRoute(hash: string): boolean {
  const path = hash.replace(/^#\/?/, '').split('?')[0];
  if (path === '' || /^h\/[^/]+\/?$/.test(path)) return true;
  return parse(hash).route.page !== 'home';
}

function savedHost(): string {
  try {
    return localStorage.getItem('moorage-host') || 'local';
  } catch {
    return 'local';
  }
}

const first = parse(location.hash);

// A hub self-update the UI follows. The restart overlay only appears once the hub job
// reaches "restarting" (an "Update all" first updates the agents, page still usable).
export interface HubRestartState {
  fromVersion: string;
  toVersion: string;
  label: string;
  startedAt: number;
  jobId: number;
}

export const app = $state<{
  user: User | null;
  route: Route;
  host: string;
  hosts: HostEntry[];
  theme: 'dark' | 'light';
  version: string;
  bootId: string;
  restarting: HubRestartState | null;
  /** Last answer of GET /api/nav-summary (badges in the top bar and the Monitoring tabs). */
  nav: NavSummary | null;
  /** Cached Coolify UUID -> displayName metadata keyed by `${hostId}:${uuid}`. */
  coolifyNames: Record<string, CoolifyNameMeta>;
  /** Read-only demo mode (MOORAGE_DEMO): every change is refused, a banner says so. */
  demo: boolean;
  /** "Generated: …" note of the last stack created with @generate keywords (M18E). */
  generatedNote: string;
}>({
  user: null,
  route: first.route,
  host: first.host ?? savedHost(),
  hosts: [],
  theme: 'light', // patch 7: light is the default; a stored choice wins
  version: '',
  bootId: '',
  restarting: null,
  nav: null,
  coolifyNames: {},
  demo: false,
  generatedNote: '',
});

export const DEFAULT_PREFS: UserPreferences = {
  mode: 'beginner',
  composeView: 'form',
  envView: 'vars',
  linterShowTips: true,
  newStackDefault: 'templates',
  guidesMode: 'extended',
  confirmActions: 'all',
  onboardingDone: false,
  manualOverrides: {},
};

export function userPrefs(): UserPreferences {
  const p = app.user?.preferences;
  if (!p) return { ...DEFAULT_PREFS, manualOverrides: {} };
  return {
    ...DEFAULT_PREFS,
    ...p,
    manualOverrides: { ...(p.manualOverrides ?? {}) },
  };
}

export function isManualOverride(addonId: string): boolean {
  return !!app.user?.preferences?.manualOverrides?.[addonId];
}

export function setCoolifyNames(map: Record<string, CoolifyNameMeta>) {
  app.coolifyNames = { ...app.coolifyNames, ...map };
}

export async function loadCoolifyNames() {
  try {
    const res = await api.coolifyNames();
    setCoolifyNames(res.names ?? {});
  } catch {
    /* ignore */
  }
}

/** Returns human display name for a Coolify stack UUID (or falls back to raw stack name). */
export function stackLabel(hostId: string | undefined, stack: string, fallbackDisplay?: string): string {
  if (fallbackDisplay && fallbackDisplay !== stack) return fallbackDisplay;
  if (!stack) return '';
  if (hostId) {
    const byHost = app.coolifyNames[`${hostId}/${stack}`];
    if (byHost?.name) return byHost.name;
  }
  const suffix = `/${stack}`;
  for (const [k, v] of Object.entries(app.coolifyNames)) {
    if (k.endsWith(suffix) && v?.name) return v.name;
  }
  return fallbackDisplay || stack;
}

/** NavBadge is the single badge of a navigation item: red = failing, blue = information. */
export type NavBadge = { n: number; tone: 'red' | 'blue'; title: string };

/** monitoringBadge: red for failing checks outside maintenance, else blue for running windows. */
export function monitoringBadge(): NavBadge | undefined {
  const n = app.nav;
  if (!n) return undefined;
  if (n.checksFailing > 0) return { n: n.checksFailing, tone: 'red', title: `${n.checksFailing} checks failing` };
  if (n.maintenanceActive > 0) return { n: n.maintenanceActive, tone: 'blue', title: `${n.maintenanceActive} maintenance windows running` };
  return undefined;
}

/** updatesBadge: red for failed automatic updates, else blue for available updates. */
export function updatesBadge(): NavBadge | undefined {
  const n = app.nav;
  if (!n) return undefined;
  if (n.updatesFailed > 0) return { n: n.updatesFailed, tone: 'red', title: `${n.updatesFailed} automatic updates failed` };
  if (n.updatesAvailable > 0) return { n: n.updatesAvailable, tone: 'blue', title: `${n.updatesAvailable} image updates available` };
  return undefined;
}

export function startHubRestart(fromVersion: string, toVersion: string, label: string, jobId: number) {
  app.restarting = { fromVersion, toVersion, label, startedAt: Date.now(), jobId };
}

window.addEventListener('hashchange', () => {
  const p = parse(location.hash);
  app.route = p.route;
  if (p.host && p.host !== app.host) setHost(p.host, false);
});

export function setHost(id: string, navigate = true) {
  app.host = id;
  try {
    localStorage.setItem('moorage-host', id);
  } catch {
    /* ignore */
  }
  if (navigate) go('');
}

/** link builds a hash URL on the current host; 'hosts' is global. */
export function link(path: string): string {
  if (globalPages.includes(path.split(/[/?]/)[0])) return '#/' + path;
  return '#/h/' + encodeURIComponent(app.host) + (path ? '/' + path : '');
}

export function go(path: string) {
  location.hash = link(path);
}

// Theme is a per-browser convenience; storage may be unavailable (private mode).
try {
  const t = localStorage.getItem('moorage-theme');
  if (t === 'light' || t === 'dark') app.theme = t;
} catch {
  /* ignore */
}

export function toggleTheme() {
  app.theme = app.theme === 'dark' ? 'light' : 'dark';
  try {
    localStorage.setItem('moorage-theme', app.theme);
  } catch {
    /* ignore */
  }
}

export const isAdmin = () => app.user?.role === 'admin';

/** The token of an invite or reset link (#/invite/<token>), or ''. The token stays in the
 * URL fragment, which browsers never send to the server or in a Referer. */
export function inviteToken(): string {
  const m = /^#\/invite\/([A-Za-z0-9]+)$/.exec(location.hash);
  return m ? m[1] : '';
}

/** Query parameters of the login route (#/login?sso=denied&local=1). */
export function loginParams(): URLSearchParams {
  const m = /^#\/login\?(.*)$/.exec(location.hash);
  return new URLSearchParams(m ? m[1] : '');
}

/** The host shown in the UI, once the host list has loaded. */
export const currentHost = (): HostEntry | undefined => app.hosts.find((h) => h.id === app.host);

/** Admins can change stacks unless the host's agent runs read-only. */
export const canEdit = () => isAdmin() && !currentHost()?.readOnly;
