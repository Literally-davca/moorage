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
  <div class="card-head">
    <h3 class="section-title">New webhook receiver</h3>
    <p class="meta">
      A receiver is a private URL you paste into your registry (GHCR, Docker Hub, Gitea…). When the registry pushes
      a new image it calls the URL, and Moorage checks the stacks using that image for updates — instead of waiting
      for the next scheduled check. Stacks whose update policy is “off” are skipped.
    </p>
  </div>
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}
  <form class="grid-form" onsubmit={createWebhook}>
    <label class="field-wrap">
      <span>Receiver name</span>
      <input class="field" bind:value={whName} placeholder="e.g. GHCR pushes" required />
      <small class="meta">Only for you — shown in the list below.</small>
    </label>
    <div class="field-wrap">
      <span>Registry</span>
      <Select
        label="Webhook registry provider"
        value={whProvider}
        items={[
          { value: 'ghcr', label: 'GitHub Container Registry (GHCR)' },
          { value: 'dockerhub', label: 'Docker Hub' },
          { value: 'gitea', label: 'Gitea / Harbor' },
          { value: 'generic', label: 'Generic (any JSON POST)' },
        ]}
        onchange={(v) => (whProvider = v)}
      />
      <small class="meta">Tells Moorage how to read the pushed image name out of the payload.</small>
    </div>
    <label class="field-wrap">
      <span>HMAC secret (optional, recommended)</span>
      <input class="field mono" type="password" bind:value={whSecret} placeholder="Same secret as in the registry" />
      <small class="meta">If set, calls must carry a valid X-Hub-Signature-256 signature — anyone who finds the URL still cannot trigger it. The URL itself is also unguessable and shown once.</small>
    </label>
    <label class="check">
      <input type="checkbox" bind:checked={whApplyNow} />
      <span>
        <strong>Apply updates immediately</strong>
        <small class="meta block">
          Off: a push only refreshes the “update available” state; auto-policy stacks still wait for their update
          window. On: stacks with the <em>auto</em> policy update right away, outside their window. Notify-policy
          stacks are never updated by a webhook either way.
        </small>
      </span>
    </label>
    <div class="ractions">
      <button type="submit" class="btn btn-primary">Create receiver</button>
      <span class="meta">You get the URL once, right after creating — copy it into the registry then.</span>
    </div>
  </form>

  {#if createdWebhookUrl}
    <div class="secret-box">
      <span class="meta">Webhook URL (shown once — paste it into the registry’s webhook settings now):</span>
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
  <h3 class="section-title">Configured receivers ({webhooks.length})</h3>
  <p class="meta">Deleting a receiver kills its URL immediately; the registry will start reporting failed deliveries until you remove it there too.</p>
  {#if loading && webhooks.length === 0}
    <SkeletonRows rows={2} />
  {:else if webhooks.length === 0}
    <p class="meta">No receivers yet — create the first one above.</p>
  {:else}
    <div class="rows">
      {#each webhooks as w (w.id)}
        <div class="row-item">
          <div class="rmain">
            <div class="rtitle">
              <strong>{w.name}</strong>
              <span class="badge">{w.provider}</span>
              {#if w.applyNow}<span class="badge info" title="Auto-policy stacks update as soon as a push arrives">Applies immediately</span>{:else}<span class="badge" title="A push only refreshes update state; auto stacks wait for their window">Check only</span>{/if}
              {#if w.secretSet}<span class="badge" title="Calls must carry a valid HMAC signature">HMAC secret set</span>{:else}<span class="badge degraded" title="Anyone with the URL can trigger a check">No HMAC secret</span>{/if}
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
  .card-head {
    display: grid;
    gap: 2px;
  }
  .card-head h3,
  .card-head p {
    margin: 0;
  }
  .grid-form {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(240px, 100%), 1fr));
    gap: 10px;
  }
  .field-wrap {
    display: grid;
    gap: 4px;
    align-content: start;
    font-size: 13px;
    color: var(--foam);
  }
  .field-wrap .field {
    width: 100%;
  }
  .check {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    font-size: 13px;
    color: var(--foam);
  }
  .check input {
    margin-top: 2px;
  }
  .block {
    display: block;
    margin-top: 2px;
    line-height: 1.45;
  }
  .grid-form .ractions {
    grid-column: 1 / -1;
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
    padding: 7px 12px;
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
