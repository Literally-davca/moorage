<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type SocketFinding } from '../lib/api';
  import Icon from '../lib/Icon.svelte';
  import Select from '../lib/Select.svelte';
  import SkeletonRows from '../lib/SkeletonRows.svelte';

  let loading = $state(false);
  let error = $state('');
  let copied = $state(false);
  let findings = $state<SocketFinding[]>([]);
  let proxySnippet = $state('');
  let proxyMode = $state<'ro' | 'write'>('ro');

  async function load() {
    loading = true;
    error = '';
    try {
      const r = await api.socketProxyScan(proxyMode);
      findings = r.findings;
      proxySnippet = r.snippet;
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    untrack(() => void load());
  });

  async function copySnippet() {
    try {
      await navigator.clipboard.writeText(proxySnippet);
      copied = true;
      setTimeout(() => (copied = false), 2000);
    } catch {
      /* ignore */
    }
  }
</script>

<section class="card card-pad panel-card">
  <div class="ractions">
    <button type="button" class="btn btn-primary" onclick={load} disabled={loading}>
      <Icon name="shield" /> {loading ? 'Scanning…' : 'Scan hosts'}
    </button>
    <div class="sel-wrap">
      <Select
        label="Socket proxy mode"
        compact={true}
        value={proxyMode}
        items={[
          { value: 'ro', label: 'Read-only socket proxy' },
          { value: 'write', label: 'Read-write socket proxy' },
        ]}
        onchange={(v) => {
          proxyMode = v as 'ro' | 'write';
          void load();
        }}
      />
    </div>
    <button type="button" class="btn" onclick={copySnippet} disabled={!proxySnippet}>
      <Icon name="copy" /> {copied ? 'Copied' : 'Copy socket-proxy snippet'}
    </button>
  </div>

  {#if error}<p class="error-text" role="alert">{error}</p>{/if}

  {#if loading && findings.length === 0 && !proxySnippet}
    <SkeletonRows rows={3} />
  {:else if findings.length === 0 && !loading}
    <p class="ok-msg"><Icon name="check" /> No exposed Docker sockets or TCP :2375 found across connected stacks.</p>
  {:else if findings.length > 0}
    <div class="rows">
      {#each findings as f, idx (`${f.hostId}-${f.stack}-${f.service}-${idx}`)}
        <div class="row-item">
          <div class="rmain">
            <div class="rtitle">
              <span class="badge {f.severity === 'critical' ? 'down' : 'degraded'}">{f.severity}</span>
              <strong>{f.hostName}/{f.stack}/{f.service}</strong>
              <span>{f.issue}</span>
            </div>
            <div class="meta mono">{f.detail}</div>
          </div>
        </div>
      {/each}
    </div>
  {/if}
</section>

{#if proxySnippet}
  <section class="card card-pad panel-card">
    <h3 class="section-title">Scoped socket proxy snippet</h3>
    <pre class="code mono">{proxySnippet}</pre>
  </section>
{/if}

<style>
  .panel-card {
    display: grid;
    gap: 10px;
  }
  .panel-card h3 {
    margin: 0;
  }
  .ractions,
  .rtitle {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .rows {
    display: grid;
    gap: 8px;
  }
  .row-item {
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--well);
    box-shadow: inset 0 0 0 1px var(--rope);
  }
  .rmain {
    display: grid;
    gap: 4px;
  }
  .ok-msg {
    margin: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--afloat-text);
  }
  .code {
    margin: 0;
    padding: 10px 12px;
    max-height: 280px;
    overflow: auto;
    border-radius: var(--r-md);
    background: var(--well);
    box-shadow: inset 0 0 0 1px var(--rope);
    font-size: 12px;
    white-space: pre;
  }
</style>
