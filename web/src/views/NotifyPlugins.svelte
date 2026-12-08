<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type Plugin } from '../lib/api';
  import Icon from '../lib/Icon.svelte';
  import Confirm from '../lib/Confirm.svelte';

  let { onchange }: { onchange?: () => void } = $props();

  let plugins = $state<Plugin[]>([]);
  let allow = $state<Record<string, string>>({});
  let error = $state('');
  let busy = $state(false);
  let name = $state('');
  let newAllow = $state('');
  let file = $state<File | null>(null);
  let removing = $state<Plugin | null>(null);
  let confirmRemove = $state(false);

  const list = (s: string) => s.split(/[\s,]+/).filter(Boolean);

  async function load() {
    try {
      plugins = await api.plugins();
      allow = Object.fromEntries(plugins.map((p) => [p.name, p.allow.join(', ')]));
    } catch (e) {
      error = (e as Error).message;
    }
  }
  $effect(() => {
    untrack(load);
  });

  async function run(fn: () => Promise<unknown>) {
    busy = true;
    error = '';
    try {
      await fn();
      await load();
      onchange?.();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }

  function pick(e: Event) {
    file = (e.currentTarget as HTMLInputElement).files?.[0] ?? null;
    if (file && !name) name = file.name.replace(/\.wasm$/i, '').toLowerCase().replace(/[^a-z0-9-]+/g, '-').slice(0, 40);
  }

  function upload(e: SubmitEvent) {
    e.preventDefault();
    const f = file;
    if (!f) return;
    run(async () => {
      const dataURL = await new Promise<string>((resolve, reject) => {
        const r = new FileReader();
        r.onload = () => resolve(r.result as string);
        r.onerror = () => reject(new Error("The file couldn't be read."));
        r.readAsDataURL(f);
      });
      await api.uploadPlugin({ name, wasm: dataURL.slice(dataURL.indexOf(',') + 1), allow: list(newAllow) });
      name = newAllow = '';
      file = null;
      (e.target as HTMLFormElement).reset();
    });
  }
</script>

<section class="card card-pad" aria-labelledby="plugins-title">
  <h2 class="section-title" id="plugins-title">Plugins</h2>
  <p class="hint">
    Your own WebAssembly (WASI) modules for notification channels and checks. A module gets no files and no environment, and can only
    call the addresses you list here. A new upload is off until you turn it on.
  </p>

  {#if error}<p class="error-text" role="alert">{error}</p>{/if}

  {#each plugins as p (p.name)}
    <div class="plugin">
      <div class="top">
        <span class="dot {p.enabled ? 'up' : 'paused'}"></span>
        <b>{p.name}</b>
        <span class="meta mono" title={p.sha256}>{p.sha256.slice(0, 12)} · {(p.size / 1048576).toFixed(1)} MB</span>
        <span class="grow"></span>
        <button class="btn btn-ghost" disabled={busy} onclick={() => run(() => api.savePlugin(p.name, { enabled: !p.enabled, allow: p.allow }))}>
          {p.enabled ? 'Turn off' : 'Turn on'}
        </button>
        <button class="btn btn-ghost danger" aria-label="Delete {p.name}" onclick={() => { removing = p; confirmRemove = true; }}><Icon name="trash" /></button>
      </div>
      {#if p.usedBy.length}<span class="meta">Used by {p.usedBy.join(', ')}</span>{/if}
      <div class="allow">
        <input class="field mono" aria-label="Addresses {p.name} may call" bind:value={allow[p.name]} placeholder="No network access" />
        {#if allow[p.name] !== p.allow.join(', ')}
          <button class="btn" disabled={busy} onclick={() => run(() => api.savePlugin(p.name, { enabled: p.enabled, allow: list(allow[p.name]) }))}>Save addresses</button>
        {/if}
      </div>
    </div>
  {/each}

  <form class="upload" onsubmit={upload}>
    <label>
      <span class="label">Module (.wasm, up to 10 MB)</span>
      <input class="field" type="file" accept=".wasm,application/wasm" onchange={pick} required />
    </label>
    <label>
      <span class="label">Name</span>
      <input class="field mono" bind:value={name} pattern="[a-z0-9][a-z0-9\-]{'{0,39}'}" maxlength="40" required />
    </label>
    <label>
      <span class="label">Allowed addresses <span class="opt">optional</span></span>
      <input class="field mono" bind:value={newAllow} placeholder="api.example.com, 192.168.1.5:8080" />
    </label>
    <button class="btn" disabled={busy || !file} aria-busy={busy}>Upload</button>
  </form>
</section>

<Confirm
  bind:open={confirmRemove}
  title="Delete plugin {removing?.name}?"
  body="The module is removed from Moorage."
  confirmLabel="Delete"
  danger
  onConfirm={() => {
    const p = removing;
    if (p) run(() => api.deletePlugin(p.name));
  }}
/>

<style>
  .plugin {
    display: grid;
    gap: 6px;
    padding: 12px 0;
    border-bottom: 1px solid var(--rope);
  }
  .top,
  .allow {
    display: flex;
    gap: 8px;
    align-items: center;
    flex-wrap: wrap;
  }
  .grow {
    flex: 1;
  }
  .allow input {
    flex: 1;
    min-width: 220px;
  }
  .upload {
    display: grid;
    gap: 12px;
    grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
    align-items: end;
    margin-top: 12px;
  }
</style>
