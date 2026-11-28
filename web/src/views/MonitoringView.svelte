<script lang="ts">
  import { untrack } from 'svelte';
  import { api } from '../lib/api';
  import { app, type MonitoringTab } from '../lib/state.svelte';
  import SectionNav, { type SectionGroup } from '../lib/SectionNav.svelte';
  import ChecksView from './ChecksView.svelte';
  import StatusPagesView from './StatusPagesView.svelte';
  import MaintenanceView from './MaintenanceView.svelte';

  let { tab }: { tab: MonitoringTab } = $props();
  let grafanaUrl = $state('');

  $effect(() => {
    untrack(() => {
      api.sisterLinks()
        .then((sl) => (grafanaUrl = sl.grafanaUrl))
        .catch(() => {});
    });
  });

  // M21D: same side list as Settings; failing checks and running maintenance show inline
  const groups = $derived<SectionGroup[]>([
    {
      items: [
        {
          id: 'checks', label: 'Checks', icon: 'pulse', href: '#/monitoring/checks',
          ...((app.nav?.checksFailing ?? 0) > 0 ? { note: `${app.nav?.checksFailing} failing`, tone: 'bad' as const } : {}),
        },
        { id: 'status-pages', label: 'Status pages', icon: 'world', href: '#/monitoring/status-pages' },
        {
          id: 'maintenance', label: 'Maintenance', icon: 'tool', href: '#/monitoring/maintenance',
          ...((app.nav?.maintenanceActive ?? 0) > 0 ? { note: `${app.nav?.maintenanceActive} running`, tone: 'info' as const } : {}),
        },
      ],
    },
    ...(grafanaUrl
      ? [{ label: 'Elsewhere', items: [{ id: 'grafana', label: 'Grafana', icon: 'external' as const, href: grafanaUrl, external: true }] }]
      : []),
  ]);
</script>

<SectionNav label="Monitoring sections" {groups} current={tab}>
  {#if tab === 'checks'}
    <ChecksView />
  {:else if tab === 'status-pages'}
    <StatusPagesView />
  {:else if tab === 'maintenance'}
    <MaintenanceView />
  {/if}
</SectionNav>
