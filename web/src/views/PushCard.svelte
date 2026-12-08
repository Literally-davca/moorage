<script lang="ts">
  import { api, type Check } from '../lib/api';
  import Icon from '../lib/Icon.svelte';

  // The secret URL of a heartbeat check; the server sends it to signed-in admins only.
  let { check }: { check: Check } = $props();

  let rotated = $state<string | null>(null);
  let confirming = $state(false);
  let busy = $state(false);
  let error = $state('');
  let copied = $state('');

  const url = $derived.by(() => {
    const u = rotated ?? check.push?.url ?? '';
    return u.startsWith('/') ? location.origin + u : u;
  });
  const lines = $derived([
    { label: 'After a successful run', code: `curl -fsS -m 10 ${url}` },
    { label: 'Report the exit code and output', code: `curl -fsS -m 10 --data-binary @job.log ${url}/$?` },
    { label: 'Optional, at the start (measures the run time)', code: `curl -fsS -m 10 ${url}/start` },
  ]);

  async function copy(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      copied = text;
      setTimeout(() => (copied = ''), 1500);
    } catch {
      error = 'Copy failed: select the text and copy it yourself.';
    }
  }

  async function rotate() {
    busy = true;
    error = '';
    try {
      rotated = (await api.rotatePushToken(check.id)).url;
      confirming = false;
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
</script>

<section class="card card-pad">
  <h2 class="head">Push URL</h2>
  <p class="meta">
    Call it from your job. Anyone who has this address can report for this check, so keep it secret.
    {#if !check.push?.lastPing}Waiting for the first ping: nothing alerts until it arrives.{/if}
  </p>
  <ul>
    {#each lines as l (l.label)}
      <li>
        <span class="label">{l.label}</span>
        <div class="line">
          <code class="mono">{l.code}</code>
          <button type="button" class="btn btn-ghost" onclick={() => copy(l.code)} aria-label={`Copy: ${l.label}`}>
            <Icon name={copied === l.code ? 'check' : 'copy'} />
          </button>
        </div>
      </li>
    {/each}
  </ul>
  {#if check.push?.output}
    <span class="label">Output of the last ping</span>
    <pre class="out mono">{check.push.output}</pre>
  {/if}
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}
  <div class="buttons">
    {#if confirming}
      <span class="meta">The old address stops working at once.</span>
      <button type="button" class="btn" onclick={rotate} disabled={busy} aria-busy={busy}>Make a new URL</button>
      <button type="button" class="btn btn-ghost" onclick={() => (confirming = false)}>Cancel</button>
    {:else}
      <button type="button" class="btn btn-ghost" onclick={() => (confirming = true)}>Rotate URL…</button>
    {/if}
  </div>
</section>

<style>
  .head {
    font-size: 15px;
    font-weight: 600;
    margin-bottom: 4px;
  }
  ul {
    list-style: none;
    padding: 0;
    margin: 10px 0;
    display: grid;
    gap: 8px;
  }
  .line {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  code {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
    background: var(--well);
    border-radius: var(--r-sm);
    padding: 6px 8px;
    font-size: 12px;
  }
  .out {
    background: var(--well);
    border-radius: var(--r-sm);
    padding: 8px;
    font-size: 12px;
    max-height: 220px;
    overflow: auto;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    margin: 4px 0 10px;
  }
  .buttons {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
</style>
