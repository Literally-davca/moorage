<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type AddonInfo } from '../lib/api';
  import { app, isAdmin, type SettingsTab } from '../lib/state.svelte';
  import { CONFIGURABLE_ADDONS, addonSettingsHref } from '../lib/addonSettings';
  import type { SectionGroup, SectionItem } from '../lib/SectionNav.svelte';
  import Icon from '../lib/Icon.svelte';
  import type { IconName } from '../lib/Icon.svelte';
  import HostsView from './HostsView.svelte';
  import GeneralSettingsView from './GeneralSettingsView.svelte';
  import BackupsView from './BackupsView.svelte';
  import SharedVarsView from './SharedVarsView.svelte';
  import ConnectionsView from './ConnectionsView.svelte';
  import NotificationsView from './NotificationsView.svelte';
  import AuditView from './AuditView.svelte';
  import UsersView from './UsersView.svelte';
  import TemplateSources from './TemplateSources.svelte';
  import AddonsView from './AddonsView.svelte';
  import AddonSettingsView from './AddonSettingsView.svelte';
  import IntegrationsView from './IntegrationsView.svelte';
  import ImportView from './ImportView.svelte';
  import ProxyView from './ProxyView.svelte';

  let {
    tab,
    addon = '',
    onHostsChanged,
  }: {
    tab: SettingsTab;
    addon?: string;
    onHostsChanged: () => void;
  } = $props();

  let addons = $state<AddonInfo[] | null>(null);

  async function loadAddons() {
    if (!isAdmin()) return;
    try {
      const r = await api.addons();
      addons = r.addons;
    } catch {
      /* AddonsView / AddonSettingsView surface errors if opened */
    }
  }

  $effect(() => {
    void app.user?.role;
    untrack(() => void loadAddons());
  });

  // the UI already knows which hosts are connected; the rest comes from the nav summary
  const hostsState = $derived.by<Pick<SectionItem, 'note' | 'tone'>>(() => {
    const off = app.hosts.filter((h) => !h.connected).length;
    if (!app.hosts.length) return {};
    return off ? { note: `${off} offline`, tone: 'bad' } : { note: `${app.hosts.length} connected`, tone: 'ok' };
  });

  const item = (id: SettingsTab, label: string, icon: IconName): SectionItem => ({
    id,
    label,
    icon,
    href: '#/settings/' + id,
    ...(id === 'hosts' ? hostsState : app.nav?.settings?.[id]),
  });

  const enabledAddonItems = $derived.by<SectionItem[]>(() => {
    if (!addons) return [];
    const enabledIds = new Set(addons.filter((a) => a.enabled).map((a) => a.id));
    return CONFIGURABLE_ADDONS.filter((m) => enabledIds.has(m.id)).map((m) => {
      const extra: Pick<SectionItem, 'note' | 'tone'> =
        m.id === 'mcp-server' && app.nav?.mcpDrafts
          ? { note: `${app.nav.mcpDrafts} pending`, tone: 'warn' }
          : m.id === 'home-assistant-mqtt' && app.nav?.mqttApprovals
            ? { note: `${app.nav.mqttApprovals} waiting`, tone: 'warn' }
            : {};
      return {
        id: `addon:${m.id}`,
        label: m.shortLabel,
        icon: m.icon,
        href: addonSettingsHref(m.id),
        ...extra,
      };
    });
  });

  // Patch 9 (segment D): grouped by the job, matching Help. Add-on settings
  // live inside Extensions (enabling an add-on is what makes them appear),
  // instead of a separate group people had to discover.
  type Group = SectionGroup & { hint?: string };
  const groups = $derived<Group[]>(
    isAdmin()
      ? [
          {
            label: 'Basics',
            hint: 'This hub and its machines',
            items: [item('general', 'General', 'settings'), item('hosts', 'Hosts', 'server')],
          },
          {
            label: 'People & security',
            hint: 'Who can sign in, and the record',
            items: [item('users', 'Users & sign-in', 'users'), item('audit', 'Audit log', 'clipboardList')],
          },
          { label: 'Alerts', hint: 'Where problems are sent', items: [item('notifications', 'Notifications', 'bell')] },
          {
            label: 'Data',
            hint: 'Backups, moving in, shared defaults',
            items: [item('backups', 'Backups', 'download'), item('import', 'Import', 'swap'), item('shared-vars', 'Shared variables', 'key')],
          },
          {
            label: 'Network & integrations',
            hint: 'Domains, sign-in providers, other services',
            items: [item('proxy', 'Domains & tunnel', 'world'), item('connections', 'Connections', 'link'), item('integrations', 'Integrations', 'puzzle')],
          },
          {
            label: 'Extensions',
            hint: 'Add-ons and their settings',
            items: [item('addons', 'Add-ons', 'plug'), item('templates', 'Template sources', 'template'), ...enabledAddonItems],
          },
        ]
      : [{ items: [item('hosts', 'Hosts', 'server')] }],
  );

  // What each page is for, as the item tooltip (the note already says its state).
  const itemHint: Record<string, string> = {
    general: 'Public URL, update channel, diagnostics, environment locks, stacks folders',
    hosts: 'Hub and paired agents, port map, host locks',
    users: 'Invites, roles (Admin / Viewer), disabling accounts',
    audit: 'Who changed what — people, assistant, MCP, schedules',
    notifications: 'Channels alerts are sent to (ntfy, Telegram, e-mail…)',
    backups: 'Export, scheduled encrypted backups, restore',
    import: 'Stacks and monitors from Portainer, Dockge, Uptime Kuma, Gatus',
    'shared-vars': 'Defaults like TZ and PUID, reused across stacks',
    proxy: 'Reverse proxy, domains with HTTPS, Cloudflare Tunnel',
    connections: 'OIDC sign-in, Coolify API, registries, sister panels',
    integrations: 'Widgets and links to other homelab services',
    addons: 'Turn optional features on or off — their settings then appear below',
    templates: 'Template repositories stacks can be created from',
  };

  const activeTab = $derived<SettingsTab>(tab !== 'hosts' && !isAdmin() ? 'hosts' : tab);
  const currentNavId = $derived(activeTab === 'addon' && addon ? `addon:${addon}` : activeTab);
  // patch 6: one compact settings column (icon + label + state note) instead of
  // the wide second menu; sections stay as small headings in the same column.
  const problems = $derived(groups.flatMap((g) => g.items).filter((i) => i.tone === 'warn' || i.tone === 'bad'));
</script>

<div class="set-page">
  <nav class="set-nav" aria-label="Settings sections">
    {#if problems.length}
      <p class="attn">
        <strong>{problems.length} need{problems.length === 1 ? 's' : ''} attention</strong>
        · {problems.map((p) => p.label).join(', ')}
      </p>
    {/if}
    {#each groups as g, gi (gi)}
      {#if g.label}<div class="sect">{g.label}{#if g.hint}<span class="sect-hint">{g.hint}</span>{/if}</div>{/if}
      {#each g.items as it (it.id)}
        <a class="item" href={it.href} aria-current={currentNavId === it.id ? 'page' : undefined}
          target={it.external ? '_blank' : undefined} rel={it.external ? 'noopener noreferrer' : undefined} title={[it.label, itemHint[it.id], it.note].filter(Boolean).join(' · ')}>
          <Icon name={it.icon} />
          <span class="lbl">{it.label}</span>
          {#if it.external}<Icon name="external" />{/if}
          {#if it.note}<small class="note {it.tone ?? ''}">{it.note}</small>{/if}
        </a>
      {/each}
    {/each}
  </nav>
  <div class="set-body">
  {#if !isAdmin()}
    <p class="viewer-note" role="note">
      <Icon name="lock" />
      <span>
        You're signed in as a <strong>viewer</strong> (read-only). You can look at hosts, stacks and logs,
        but settings and changes are reserved for admins — the other sections are hidden for your role.
        Ask an admin if you need something changed.
      </span>
    </p>
  {/if}
  {#if activeTab === 'hosts'}
    <HostsView onChanged={onHostsChanged} />
  {:else if activeTab === 'general'}
    <GeneralSettingsView />
  {:else if activeTab === 'backups'}
    <BackupsView />
  {:else if activeTab === 'shared-vars'}
    <SharedVarsView />
  {:else if activeTab === 'connections'}
    <ConnectionsView />
  {:else if activeTab === 'notifications'}
    <NotificationsView />
  {:else if activeTab === 'audit'}
    <AuditView />
  {:else if activeTab === 'users'}
    <UsersView />
  {:else if activeTab === 'templates'}
    <TemplateSources />
  {:else if activeTab === 'addons'}
    <AddonsView onChanged={loadAddons} />
  {:else if activeTab === 'addon'}
    <AddonSettingsView addonId={addon} {addons} onAddonsChanged={loadAddons} />
  {:else if activeTab === 'integrations'}
    <IntegrationsView />
  {:else if activeTab === 'import'}
    <ImportView />
  {:else if activeTab === 'proxy'}
    <ProxyView />
  {/if}
  </div>
</div>

<style>
  /* patch 7: settings sections are rows inside the one white panel */
  .set-page {
    display: grid;
    grid-template-columns: 204px minmax(0, 1fr);
    gap: 30px;
    align-items: start;
  }
  .set-nav {
    position: sticky;
    top: 16px;
    max-height: calc(100svh - 32px);
    overflow-y: auto;
    display: grid;
    gap: 1px;
  }
  .set-body {
    min-width: 0;
    display: grid;
    gap: 18px;
    align-content: start;
  }
  .attn {
    margin: 0 0 6px;
    padding: 8px 12px;
    border-radius: var(--r-md);
    background: var(--signal-wash);
    color: var(--signal-text);
    font-size: 12.5px;
  }
  .attn strong {
    color: var(--signal-text);
    font-weight: 600;
  }
  .viewer-note {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    margin: 0;
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--well);
    color: var(--mist);
    font-size: 13px;
    line-height: 1.45;
  }
  .viewer-note :global(.icon) {
    flex: none;
    margin-top: 2px;
    color: var(--haze);
  }
  .sect {
    padding: 12px 12px 3px;
    color: var(--murk);
    font: 600 10.5px var(--font);
    text-transform: uppercase;
    letter-spacing: 0.05em;
  }
  .sect:first-of-type {
    padding-top: 3px;
  }
  .sect-hint {
    display: block;
    margin-top: 1px;
    color: var(--haze);
    font: 400 11px var(--font);
    text-transform: none;
    letter-spacing: 0;
  }
  .item {
    display: flex;
    align-items: center;
    gap: 9px;
    height: 36px;
    padding: 0 12px;
    border-radius: 999px;
    color: var(--mist);
    font-size: 13px;
    text-decoration: none;
    transition:
      background-color 120ms var(--ease-out),
      color 120ms var(--ease-out);
  }
  .item :global(.icon) {
    font-size: 15px;
    color: var(--haze);
  }
  .item:hover {
    background: var(--well);
    color: var(--foam);
    text-decoration: none;
  }
  .item[aria-current='page'] {
    background: var(--primary-wash);
    color: var(--rail-cur-ink);
    font-weight: 500;
  }
  .item[aria-current='page'] :global(.icon) {
    color: var(--primary-text);
  }
  .lbl {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .note {
    flex: none;
    max-width: 74px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 11px;
    color: var(--haze);
  }
  .note.ok {
    color: var(--afloat-text);
  }
  .note.warn {
    color: var(--signal-text);
  }
  .note.bad {
    color: var(--adrift-text);
  }
  .note.info {
    color: var(--info-text);
  }
  @media (max-width: 1023px) {
    .set-page {
      grid-template-columns: minmax(0, 1fr);
    }
    .set-nav {
      position: static;
      max-height: none;
      display: flex;
      flex-wrap: wrap;
      gap: 4px;
    }
    .set-nav .sect {
      flex-basis: 100%;
    }
  }
</style>
