<script lang="ts">
  import { app, isAdmin, type SettingsTab } from '../lib/state.svelte';
  import SectionNav, { type SectionGroup, type SectionItem } from '../lib/SectionNav.svelte';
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
  import IntegrationsView from './IntegrationsView.svelte';
  import ImportView from './ImportView.svelte';
  import ProxyView from './ProxyView.svelte';

  let { tab, onHostsChanged }: { tab: SettingsTab; onHostsChanged: () => void } = $props();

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

  const groups = $derived<SectionGroup[]>(
    isAdmin()
      ? [
          { label: 'Basics', items: [item('general', 'General', 'settings'), item('hosts', 'Hosts', 'server'), item('users', 'Users & sign-in', 'users')] },
          { label: 'Alerts', items: [item('notifications', 'Notifications', 'bell')] },
          { label: 'Data', items: [item('backups', 'Backups', 'download'), item('import', 'Import', 'swap'), item('shared-vars', 'Shared variables', 'key')] },
          { label: 'Extensions', items: [item('addons', 'Add-ons', 'plug'), item('integrations', 'Integrations', 'puzzle'), item('proxy', 'Domains & tunnel', 'world'), item('connections', 'Connections', 'link'), item('templates', 'Template sources', 'template')] },
          { label: 'Security', items: [item('audit', 'Audit log', 'clipboardList')] },
        ]
      : [{ items: [item('hosts', 'Hosts', 'server')] }],
  );

  const activeTab = $derived<SettingsTab>(tab !== 'hosts' && !isAdmin() ? 'hosts' : tab);
</script>

<SectionNav label="Settings sections" {groups} current={activeTab}>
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
    <AddonsView />
  {:else if activeTab === 'integrations'}
    <IntegrationsView />
  {:else if activeTab === 'import'}
    <ImportView />
  {:else if activeTab === 'proxy'}
    <ProxyView />
  {/if}
</SectionNav>
