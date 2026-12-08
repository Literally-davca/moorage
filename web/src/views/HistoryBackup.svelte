<script lang="ts">
  import { api, type HistoryBackup } from '../lib/api';
  import { ago } from '../lib/checks';

  let info = $state<HistoryBackup | null>(null);
  let url = $state('');
  let publicKey = $state('');
  let token = $state('');
  let busy = $state(false);
  let error = $state('');
  let saved = $state('');

  async function load() {
    info = await api.historyBackup();
    url = info.url;
    publicKey = info.publicKey;
  }
  $effect(() => {
    load().catch((e) => (error = (e as Error).message));
  });

  async function act(fn: () => Promise<string>) {
    busy = true;
    error = saved = '';
    try {
      saved = await fn();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
  const save = (e: SubmitEvent) => {
    e.preventDefault();
    void act(async () => {
      await api.setHistoryBackup(url.trim(), publicKey.trim(), token.trim());
      token = '';
      await load();
      return url.trim() ? 'Saved. Pushes happen every 30 minutes.' : 'Backup turned off.';
    });
  };
  const push = () =>
    act(async () => {
      const hosts = await api.pushHistoryBackup();
      if (info) info.hosts = hosts;
      return hosts.some((h) => h.error) ? '' : 'Pushed.';
    });
</script>

<section class="card card-pad grid1" aria-labelledby="hb-title">
  <h2 id="hb-title" class="section-title">Back up stack history to Git</h2>
  <p class="meta">
    Every host gets its own branch (hosts/&lt;id&gt;). Everything except the compose files is encrypted with your age public key; keep the private key to yourself, Moorage never needs it.
    <strong>Secrets written directly in compose.yaml are not encrypted.</strong>
  </p>
  {#if info}
    <form class="grid1" onsubmit={save}>
      <label class="row">
        <span class="label">Repository (https, empty to turn off)</span>
        <input class="field" bind:value={url} placeholder="https://github.com/you/moorage-history.git" spellcheck="false" autocomplete="off" />
      </label>
      <label class="row">
        <span class="label">age public key</span>
        <input class="field mono" bind:value={publicKey} placeholder="age1…" spellcheck="false" autocomplete="off" required={!!url} />
      </label>
      <label class="row">
        <span class="label">Write token{info.hasToken ? ' (stored; empty keeps it)' : ''}</span>
        <input class="field" type="password" bind:value={token} autocomplete="off" />
      </label>
      <div class="actions">
        <button class="btn btn-sm btn-primary" disabled={busy}>Save</button>
        {#if info.url}<button type="button" class="btn btn-sm" onclick={push} disabled={busy}>{busy ? 'Working…' : 'Push now'}</button>{/if}
      </div>
    </form>
    {#each info.hosts as h (h.host)}
      <p class={h.error ? 'error-text' : 'meta'}>
        {h.name}: {h.error ? h.error : `pushed ${ago(h.pushedAt ?? h.at)}`}
      </p>
    {/each}
  {/if}
  {#if saved}<p class="meta" role="status">{saved}</p>{/if}
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}
</section>

<style>
  .grid1 {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 10px;
  }
  .row {
    display: grid;
    gap: 4px;
    max-width: 640px;
  }
  .actions {
    display: flex;
    gap: 8px;
  }
</style>
