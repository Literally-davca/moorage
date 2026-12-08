<script lang="ts">
  import { api, type AddonInfo } from '../lib/api';
  import { addonSettingsMeta } from '../lib/addonSettings';
  import AddonSettingsShell from '../lib/AddonSettingsShell.svelte';
  import Icon from '../lib/Icon.svelte';
  import SkeletonRows from '../lib/SkeletonRows.svelte';
  import AssistantSettingsPanel from './AssistantSettingsPanel.svelte';
  import HomeAssistantPanel from './HomeAssistantPanel.svelte';
  import StatusSnapshotPanel from './StatusSnapshotPanel.svelte';
  import PromGenPanel from './PromGenPanel.svelte';
  import ResticSnapshots from './ResticSnapshots.svelte';
  import SchedulerPanel from './SchedulerPanel.svelte';
  import SocketProxyPanel from './SocketProxyPanel.svelte';
  import RegistryWebhooksPanel from './RegistryWebhooksPanel.svelte';
  import McpServerPanel from './McpServerPanel.svelte';

  let {
    addonId,
    addons,
    onAddonsChanged,
  }: {
    addonId: string;
    addons: AddonInfo[] | null;
    onAddonsChanged: () => void | Promise<void>;
  } = $props();

  let toggling = $state(false);
  let toggleError = $state('');

  const meta = $derived(addonSettingsMeta(addonId));
  const matching = $derived((addons ?? []).filter((a) => a.id === addonId));
  const primary = $derived(matching[0] ?? null);
  const enabledInstances = $derived(matching.filter((a) => a.enabled));
  const isEnabled = $derived(enabledInstances.length > 0);

  const statusLabel = $derived.by(() => {
    if (!meta) return '';
    if (meta.perHost) {
      if (enabledInstances.length === 0) return 'Not installed';
      return enabledInstances.length === 1
        ? `Installed on ${enabledInstances[0].hostName || enabledInstances[0].hostId}`
        : `Installed on ${enabledInstances.length} hosts`;
    }
    return isEnabled ? 'Enabled' : 'Disabled';
  });

  async function setEnabled(next: boolean) {
    if (!primary || !primary.toggleable) return;
    toggling = true;
    toggleError = '';
    try {
      await api.setAddon(primary.id, next);
      await onAddonsChanged();
      if (!next) {
        location.hash = '#/settings/addons';
      }
    } catch (e) {
      toggleError = (e as Error).message;
    } finally {
      toggling = false;
    }
  }
</script>

{#if !meta}
  <section class="card card-pad state-card">
    <h2 class="section-title">Unknown add-on settings</h2>
    <p class="meta">This add-on does not have a settings page here.</p>
    <div>
      <a class="btn btn-sm" href="#/settings/addons"><Icon name="chevronLeft" /> Back to Add-ons</a>
    </div>
  </section>
{:else if addons === null}
  <section class="card card-pad" aria-busy="true">
    <SkeletonRows rows={4} />
  </section>
{:else}
  <AddonSettingsShell
    addonId={meta.id}
    title={primary?.name ?? meta.label}
    icon={meta.icon}
    description={primary?.description ?? meta.summary}
    category={primary?.category}
    {statusLabel}
    statusTone={isEnabled ? 'up' : ''}
    docsUrl={primary?.docsUrl}
  >
    {#snippet headerActions()}
      {#if primary?.toggleable && isEnabled}
        <button type="button" class="btn btn-sm btn-ghost" disabled={toggling} aria-busy={toggling} onclick={() => setEnabled(false)}>
          Disable
        </button>
      {/if}
    {/snippet}

    {#if toggleError}<p class="error-text" role="alert">{toggleError}</p>{/if}

    {#if !isEnabled}
      <section class="card card-pad state-card">
        {#if meta.perHost}
          <p class="meta">
            <strong>{meta.label}</strong> is not installed on any host yet. Install it from Add-ons first.
          </p>
          <div>
            <a class="btn btn-primary btn-sm" href="#/settings/addons"><Icon name="plug" /> Open Add-ons</a>
          </div>
        {:else}
          <p class="meta">
            <strong>{primary?.name ?? meta.label}</strong> is currently disabled. Enable it to configure its settings.
          </p>
          <div class="actions">
            {#if primary?.toggleable}
              <button type="button" class="btn btn-primary btn-sm" disabled={toggling} aria-busy={toggling} onclick={() => setEnabled(true)}>
                <Icon name="power" /> {toggling ? 'Enabling…' : `Enable ${primary.name}`}
              </button>
            {/if}
            <a class="btn btn-sm btn-ghost" href="#/settings/addons">Open Add-ons</a>
          </div>
        {/if}
      </section>
    {:else if meta.id === 'assistant'}
      <section class="card card-pad panel-wrap"><AssistantSettingsPanel /></section>
    {:else if meta.id === 'home-assistant-mqtt'}
      <section class="card card-pad panel-wrap"><HomeAssistantPanel /></section>
    {:else if meta.id === 'status-snapshot'}
      <section class="card card-pad panel-wrap"><StatusSnapshotPanel /></section>
    {:else if meta.id === 'prometheus-grafana'}
      <section class="card card-pad panel-wrap"><PromGenPanel /></section>
    {:else if meta.id === 'stack-scheduler'}
      <SchedulerPanel />
    {:else if meta.id === 'socket-proxy-check'}
      <SocketProxyPanel />
    {:else if meta.id === 'registry-webhooks'}
      <RegistryWebhooksPanel />
    {:else if meta.id === 'mcp-server'}
      <McpServerPanel />
    {:else if meta.id === 'restic-backup'}
      <section class="card card-pad restic-card">
        <h3 class="section-title">Host backup options</h3>
        <p class="meta">Choose per host whether Restic also backs up Moorage stack snapshots.</p>
        <div class="restic-hosts">
          {#each enabledInstances as inst (inst.hostId ?? inst.id)}
            {#if inst.hostId}
              <div class="restic-row">
                <div class="restic-host">
                  <strong>{inst.hostName || inst.hostId}</strong>
                  {#if inst.detail}<span class="meta mono">{inst.detail}</span>{/if}
                </div>
                <ResticSnapshots hostId={inst.hostId} />
              </div>
            {/if}
          {/each}
        </div>
      </section>
    {/if}
  </AddonSettingsShell>
{/if}

<style>
  .state-card,
  .restic-card {
    display: grid;
    gap: 10px;
  }
  .state-card h2,
  .state-card p,
  .restic-card h3,
  .restic-card p {
    margin: 0;
  }
  .actions {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .panel-wrap {
    min-width: 0;
  }
  .restic-hosts {
    display: grid;
    gap: 8px;
  }
  .restic-row {
    display: grid;
    gap: 6px;
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--well);
    box-shadow: inset 0 0 0 1px var(--rope);
  }
  .restic-host {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
</style>
