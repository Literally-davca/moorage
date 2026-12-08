<script lang="ts">
  import { api, ApiError, type SshKeyInfo } from '../lib/api';
  import Icon from '../lib/Icon.svelte';

  // Install the agent over SSH (Hosts > Add host). Moorage keeps one key. The line below makes
  // it usable on the new host for this one install only (restrict + forced command), so a leaked
  // hub database gives a repeatable agent install, not a shell.
  let { command, disabled }: { command: string; disabled: boolean } = $props();

  let key = $state<SshKeyInfo | null>(null);
  let error = $state('');
  let busy = $state(false);
  let host = $state('');
  let user = $state('root');
  let port = $state('22');
  let confirmFp = $state('');
  let job = $state<{ done: boolean; ok: boolean; error: string; output: string } | null>(null);
  let copied = $state('');

  async function load() {
    try {
      key = await api.sshKey();
    } catch (e) {
      error = (e as Error).message;
    }
  }
  void load();

  const q = (s: string) => `'${s.replace(/'/g, `'\\''`)}'`;
  // sshd only unescapes \" in command="…"; every other backslash is literal.
  const esc = (s: string) => s.replace(/"/g, '\\"');
  const line = $derived(key?.publicKey ? `restrict,command="${esc(command)}" ${key.publicKey}` : '');
  const addCmd = $derived(
    line ? `mkdir -p ~/.ssh && chmod 700 ~/.ssh && printf '%s\\n' ${q(line)} >> ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys` : '',
  );
  const cleanCmd = "sed -i '/ moorage$/d' ~/.ssh/authorized_keys";

  async function copy(text: string, what: string) {
    try {
      await navigator.clipboard.writeText(text);
      copied = what;
      setTimeout(() => (copied = ''), 2000);
    } catch {
      copied = 'Copy failed: select the text by hand';
    }
  }

  async function createKey(regenerate = false) {
    if (regenerate && !confirm('Make a new key? Every line you pasted on a host with the old key stops working.')) return;
    busy = true;
    error = '';
    try {
      key = await api.createSshKey(regenerate);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }

  async function deleteKey() {
    if (!confirm('Delete the SSH key? Installing over SSH stops until you make a new one.')) return;
    busy = true;
    try {
      await api.deleteSshKey();
      key = { exists: false };
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }

  async function run(fingerprint = '') {
    busy = true;
    error = '';
    job = null;
    try {
      const r = await api.sshInstall({ host: host.trim(), port: Number(port) || 22, user: user.trim() || 'root', hostKey: fingerprint });
      confirmFp = '';
      void poll(r.id);
    } catch (e) {
      // the first call only reads the host's fingerprint and asks to confirm it
      const m = e instanceof ApiError && e.status === 409 ? /SHA256:[A-Za-z0-9+/=]+/.exec(e.message) : null;
      if (m) confirmFp = m[0];
      else error = (e as Error).message;
    } finally {
      busy = false;
    }
  }

  async function poll(id: string) {
    for (;;) {
      try {
        job = await api.sshInstallStatus(id);
      } catch (e) {
        error = (e as Error).message;
        return;
      }
      if (job.done) return;
      await new Promise((r) => setTimeout(r, 1500));
    }
  }
</script>

<details class="ssh">
  <summary>Install over SSH instead</summary>
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}
  {#if !key}
    <p class="meta">Loading…</p>
  {:else if !key.exists}
    <p class="meta">Moorage can run the install for you. It keeps one SSH key and you add a restricted line to the new host once.</p>
    <button class="btn" onclick={() => createKey()} disabled={busy}><Icon name="key" /> Create Moorage's SSH key</button>
  {:else if disabled}
    <p class="meta">Fix the install fields above first: the line contains the install command.</p>
  {:else}
    <p class="meta">
      <strong>1.</strong> On the new host, as the user Moorage logs in as, add the key. It can run only this install (the token pairs one agent, works once and expires):
    </p>
    <div class="snip-head">
      <span class="meta">Key {key.fingerprint}</span>
      <button class="btn btn-ghost" onclick={() => copy(addCmd, 'Copied the command to add the key')}><Icon name="copy" /> Copy</button>
    </div>
    <pre class="snip">{addCmd}</pre>

    <p class="meta"><strong>2.</strong> Tell Moorage where to log in:</p>
    <div class="row">
      <label><span class="lbl">Host or address</span><input class="field mono" bind:value={host} placeholder="192.168.1.11" spellcheck="false" /></label>
      <label><span class="lbl">User</span><input class="field mono" bind:value={user} spellcheck="false" /></label>
      <label><span class="lbl">Port</span><input class="field mono" bind:value={port} inputmode="numeric" /></label>
      <button class="btn btn-primary" onclick={() => run()} disabled={busy || !host.trim()} aria-busy={busy}>Install agent</button>
    </div>
    {#if confirmFp}
      <div class="confirm" role="alert">
        <p>The host's SSH key fingerprint is <span class="mono">{confirmFp}</span>. Check it on the host (<code>ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</code>), then confirm.</p>
        <button class="btn btn-primary" onclick={() => run(confirmFp)} disabled={busy}>It matches, install</button>
        <button class="btn btn-ghost" onclick={() => (confirmFp = '')}>Cancel</button>
      </div>
    {/if}
    {#if job}
      <p class="meta" role="status">{job.done ? (job.ok ? 'Finished. The host appears above as connected once the agent starts.' : `Failed: ${job.error}`) : 'Running…'}</p>
      {#if job.output}<pre class="snip">{job.output}</pre>{/if}
    {/if}

    <p class="meta"><strong>3.</strong> After the agent connected, remove the line again (it is only needed for the install):</p>
    <div class="snip-head">
      <span class="meta"></span>
      <button class="btn btn-ghost" onclick={() => copy(cleanCmd, 'Copied the cleanup command')}><Icon name="copy" /> Copy</button>
    </div>
    <pre class="snip">{cleanCmd}</pre>
    <p class="meta">
      <button class="btn btn-ghost" onclick={() => createKey(true)} disabled={busy}>Make a new key</button>
      <button class="btn btn-ghost danger" onclick={deleteKey} disabled={busy}>Delete key</button>
    </p>
  {/if}
  {#if copied}<p class="meta ok" role="status">{copied}</p>{/if}
</details>

<style>
  .ssh {
    display: grid;
    gap: 8px;
    margin-top: 6px;
  }
  .ssh summary {
    cursor: pointer;
    font-weight: 500;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    align-items: end;
  }
  .lbl {
    display: block;
    font-size: 12px;
    color: var(--mist);
    margin-bottom: 4px;
  }
  .snip-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .snip {
    margin: 0;
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--well);
    font: 12px var(--mono, monospace);
    white-space: pre-wrap;
    word-break: break-all;
    max-height: 240px;
    overflow: auto;
  }
  .confirm {
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--signal-wash);
    display: grid;
    gap: 8px;
  }
  .danger {
    color: var(--adrift-text);
  }
</style>
