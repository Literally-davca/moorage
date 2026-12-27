<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type GitLink } from '../lib/api';
  import { app, isAdmin } from '../lib/state.svelte';
  import Icon from '../lib/Icon.svelte';
  import Confirm from '../lib/Confirm.svelte';
  import Select from '../lib/Select.svelte';

  // M21G: the stack follows a Git branch (compose read-only here), and M21H previews.
  let { name, onLinked }: { name: string; onLinked: (linked: boolean) => void } = $props();

  let link = $state<GitLink | null>(null);
  let open = $state(false);
  let busy = $state(false);
  let error = $state('');
  let webhookUrl = $state('');
  let confirmDetach = $state(false);
  let form = $state({ url: '', branch: 'main', path: 'compose.yaml', auth: 'none' as 'none' | 'token' | 'ssh', secret: '', autoDeploy: true, previews: false });

  async function load() {
    try {
      link = await api.gitLink(name);
      onLinked(!!link.linked);
      if (link.linked) form = { url: link.url ?? '', branch: link.branch ?? 'main', path: link.path ?? 'compose.yaml', auth: link.auth ?? 'none', secret: '', autoDeploy: !!link.autoDeploy, previews: !!link.previews };
    } catch {
      link = null;
    }
  }
  $effect(() => {
    void name;
    void app.host;
    untrack(() => void load());
  });

  async function save() {
    busy = true;
    error = '';
    try {
      const r = await api.setGitLink(name, form);
      webhookUrl = r.webhookUrl ?? '';
      open = false;
      await load();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
  async function act(action: 'sync' | 'deploy' | 'webhook') {
    busy = true;
    error = '';
    try {
      const r = await api.gitAction(name, action);
      if (action === 'webhook') webhookUrl = (r as { webhookUrl: string }).webhookUrl;
      await load();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
  async function detach() {
    busy = true;
    try {
      await api.detachGit(name);
      webhookUrl = '';
      await load();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
  const ago = (iso?: string) => (iso ? new Date(iso).toLocaleString() : 'never');
</script>

{#if link?.linked}
  <div class="git card-inset">
    <div class="ghead">
      <Icon name="merge" />
      <span>Follows <span class="mono">{link.url}</span> · <strong>{link.branch}</strong> · <span class="mono">{link.path}</span></span>
      {#if link.previewOf}<span class="tag">Preview of {link.previewOf}</span>{/if}
    </div>
    <p class="meta">
      compose.yaml is read-only here (change it in the repository); .env stays local. Commit {link.lastCommit?.slice(0, 7) || '–'} ·
      checked {ago(link.lastCheck)} · {link.autoDeploy ? 'deploys new commits' : 'prepares new commits'}{link.previews ? ' · branch previews on' : ''}
    </p>
    {#if link.lastError}<p class="error-text" role="alert">{link.lastError}</p>{/if}
    {#if link.pendingCommit}<p class="pending"><Icon name="clock" /> Commit {link.pendingCommit.slice(0, 7)} is ready to deploy.</p>{/if}
    {#if webhookUrl}
      <p class="meta">Webhook (shown once – add it in GitHub, Gitea, Forgejo or GitLab, push and pull request events):</p>
      <pre class="mono hook">{webhookUrl}</pre>
    {/if}
    {#if error}<p class="error-text" role="alert">{error}</p>{/if}
    {#if isAdmin()}
      <div class="acts">
        {#if link.pendingCommit}<button type="button" class="btn btn-sm btn-primary" onclick={() => act('deploy')} disabled={busy}>Deploy</button>{/if}
        <button type="button" class="btn btn-sm" onclick={() => act('sync')} disabled={busy}><Icon name="refresh" /> Sync now</button>
        <button type="button" class="btn btn-sm btn-ghost" onclick={() => act('webhook')} disabled={busy}>New webhook URL</button>
        <button type="button" class="btn btn-sm btn-ghost" onclick={() => (open = !open)} disabled={busy}>Change</button>
        <button type="button" class="btn btn-sm btn-ghost" onclick={() => (confirmDetach = true)} disabled={busy}>Detach from Git</button>
      </div>
    {/if}
  </div>
{:else if link && isAdmin()}
  <button type="button" class="btn btn-sm btn-ghost" onclick={() => (open = !open)}><Icon name="merge" /> Follow a Git repository…</button>
{/if}

{#if open && isAdmin()}
  <form class="git card-inset gform" onsubmit={(e) => { e.preventDefault(); void save(); }}>
    <label>Repository <input class="field mono" bind:value={form.url} placeholder="https://github.com/you/homelab.git" required /></label>
    <div class="row3">
      <label>Branch <input class="field mono" bind:value={form.branch} /></label>
      <label>Compose file <input class="field mono" bind:value={form.path} /></label>
      <div class="lbl">Access
        <Select label="Access" bind:value={form.auth} items={[{ value: 'none', label: 'Public' }, { value: 'token', label: 'Access token (HTTPS)' }, { value: 'ssh', label: 'Deploy key (SSH)' }]} />
      </div>
    </div>
    {#if form.auth === 'token'}
      <label>Token <input class="field mono" type="password" bind:value={form.secret} autocomplete="off" placeholder={link?.linked ? '•••••••• (kept)' : ''} /></label>
    {:else if form.auth === 'ssh'}
      <label>Private deploy key <textarea class="field mono" rows="4" bind:value={form.secret} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"></textarea></label>
    {/if}
    <label class="check"><input type="checkbox" bind:checked={form.autoDeploy} /> Deploy new commits right away (off: prepare, then Deploy)</label>
    <label class="check"><input type="checkbox" bind:checked={form.previews} /> Branch previews: a trial stack for each other branch or pull request (webhook)</label>
    {#if error}<p class="error-text" role="alert">{error}</p>{/if}
    <div class="acts">
      <button type="submit" class="btn btn-sm btn-primary" disabled={busy} aria-busy={busy}>{link?.linked ? 'Save' : 'Link and sync'}</button>
      <button type="button" class="btn btn-sm btn-ghost" onclick={() => (open = false)}>Cancel</button>
    </div>
    <p class="meta">The first sync runs now: a new commit replaces compose.yaml as a new version (its hash is in the history). A commit that fails the checks isn't deployed; the last good version keeps running.</p>
  </form>
{/if}

<Confirm bind:open={confirmDetach} title="Detach {name} from Git?" confirmLabel="Detach"
  body="compose.yaml stays as it is and becomes editable here again. Moorage stops following the repository." onConfirm={detach} />

<style>
  .git {
    display: grid;
    gap: 8px;
    margin-bottom: 12px;
  }
  .ghead {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    font-size: 13px;
  }
  .tag {
    font-size: 11px;
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--primary-wash);
    color: var(--primary-text);
  }
  .pending {
    display: flex;
    gap: 6px;
    align-items: center;
    color: var(--info-text);
    margin: 0;
  }
  .hook {
    margin: 0;
    padding: 8px 10px;
    border-radius: var(--r-md);
    background: var(--well);
    overflow-x: auto;
  }
  .acts {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }
  .gform label {
    display: grid;
    gap: 4px;
    font-size: 13px;
  }
  .gform label.check {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .row3 {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
    gap: 8px;
  }
</style>
