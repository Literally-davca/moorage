<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type RegistryWebhook } from '../lib/api';
  import Icon from '../lib/Icon.svelte';
  import Select from '../lib/Select.svelte';
  import SkeletonRows from '../lib/SkeletonRows.svelte';

  let loading = $state(false);
  let error = $state('');
  let copied = $state(false);
  let webhooks = $state<RegistryWebhook[]>([]);
  let whName = $state('');
  let whProvider = $state('ghcr');
  let whSecret = $state('');
  let whApplyNow = $state(false);
  let createdWebhookUrl = $state('');

  async function load() {
    loading = true;
    error = '';
    try {
      const r = await api.registryWebhooks();
      webhooks = r.webhooks;
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    untrack(() => void load());
  });

  async function copyUrl() {
    try {
      await navigator.clipboard.writeText(createdWebhookUrl);
      copied = true;
      setTimeout(() => (copied = false), 2000);
    } catch {
      /* ignore */
    }
  }

  async function createWebhook(e: SubmitEvent) {
    e.preventDefault();
    error = '';
    createdWebhookUrl = '';
    try {
      const res = await api.createRegistryWebhook({
        name: whName.trim(),
        provider: whProvider,
        secret: whSecret.trim(),
        applyNow: whApplyNow,
      });
      createdWebhookUrl = res.url;
      whName = '';
      whSecret = '';
      await load();
    } catch (e) {
      error = (e as Error).message;
    }
  }

  async function deleteWebhook(id: number) {
    error = '';
    try {
      await api.deleteRegistryWebhook(id);
      await load();
    } catch (e) {
      error = (e as Error).message;
    }
  }
</script>

<section class="card card-pad panel-card">
  <h3 class="section-title">Create webhook receiver</h3>
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}
  <form class="grid-form" onsubmit={createWebhook}>
    <input class="field" bind:value={whName} placeholder="Webhook name (e.g. GHCR Deploy)" required />
    <div class="sel-wrap">
      <Select
        label="Webhook registry provider"
        value={whProvider}
        items={[
          { value: 'ghcr', label: 'GitHub Container Registry (GHCR)' },
          { value: 'dockerhub', label: 'Docker Hub' },
          { value: 'gitea', label: 'Gitea / Harbor' },
          { value: 'generic', label: 'Generic' },
        ]}
        onchange={(v) => (whProvider = v)}
      />
    </div>
    <input class="field mono" type="password" bind:value={whSecret} placeholder="Optional HMAC secret (X-Hub-Signature-256)" />
    <label class="check">
      <input type="checkbox" bind:checked={whApplyNow} />
      <span class="meta">Apply Auto-policy immediately (outside window)</span>
    </label>
    <button type="submit" class="btn btn-primary">Create webhook</button>
  </form>

  {#if createdWebhookUrl}
    <div class="secret-box">
      <span class="meta">Webhook URL (shown once — copy now):</span>
      <div class="ractions">
        <code class="mono">{createdWebhookUrl}</code>
        <button type="button" class="btn btn-sm" onclick={copyUrl}>
          <Icon name="copy" /> {copied ? 'Copied' : 'Copy URL'}
        </button>
      </div>
    </div>
  {/if}
</section>

<section class="card card-pad panel-card">
  <h3 class="section-title">Configured webhooks</h3>
  {#if loading && webhooks.length === 0}
    <SkeletonRows rows={2} />
  {:else if webhooks.length === 0}
    <p class="meta">No registry webhooks configured yet.</p>
  {:else}
    <div class="rows">
      {#each webhooks as w (w.id)}
        <div class="row-item">
          <div class="rmain">
            <div class="rtitle">
              <strong>{w.name}</strong>
              <span class="badge">{w.provider}</span>
              {#if w.applyNow}<span class="badge info">Apply immediately</span>{/if}
              {#if w.secretSet}<span class="badge">HMAC</span>{/if}
            </div>
            {#if w.lastHitAt}
              <div class="meta mono">Last hit: {new Date(w.lastHitAt).toLocaleString()} · {w.lastResult}</div>
            {/if}
          </div>
          <button type="button" class="btn btn-sm btn-ghost btn-danger" onclick={() => deleteWebhook(w.id)} aria-label="Delete webhook"><Icon name="trash" /></button>
        </div>
      {/each}
    </div>
  {/if}
</section>

<style>
  .panel-card {
    display: grid;
    gap: 10px;
  }
  .panel-card h3 {
    margin: 0;
  }
  .grid-form {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    align-items: center;
  }
  .grid-form .field {
    flex: 1 1 180px;
  }
  .check {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  .secret-box {
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--info-wash);
    box-shadow: inset 0 0 0 1px var(--info);
    display: grid;
    gap: 6px;
  }
  .rows {
    display: grid;
    gap: 8px;
  }
  .row-item {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 10px;
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--well);
    box-shadow: inset 0 0 0 1px var(--rope);
    flex-wrap: wrap;
  }
  .rmain {
    display: grid;
    gap: 4px;
    min-width: 0;
  }
  .rtitle,
  .ractions {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
</style>
