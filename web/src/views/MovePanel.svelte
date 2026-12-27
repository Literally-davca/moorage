<script lang="ts">
  import { api, formatBytes, type MoveCheck, type MoveStatus } from '../lib/api';
  import { app } from '../lib/state.svelte';
  import Icon from '../lib/Icon.svelte';
  import Select from '../lib/Select.svelte';
  import Confirm from '../lib/Confirm.svelte';

  // M21K: move the whole stack, or some of its services into a new stack, to another host.
  // Check first, then the move runs on the hub; the old side is only stopped, so it can be
  // started again.
  let { name, onClose }: { name: string; onClose: () => void } = $props();

  const targets = $derived(app.hosts.filter((h) => h.id !== app.host));
  let target = $state('');
  let services = $state<string[]>([]);
  let some = $state(false);
  let picked = $state<string[]>([]);
  let targetName = $state('');
  let check = $state<MoveCheck | null>(null);
  let status = $state<MoveStatus | null>(null);
  let acceptOutside = $state(false);
  let acceptArch = $state(false);
  let gitToken = $state('');
  let busy = $state(false);
  let error = $state('');
  let confirmCleanup = $state(false);
  let cleaned = $state(false);
  let poll: ReturnType<typeof setInterval> | undefined;

  const suggested = $derived(picked.length ? `${name}-${picked[0]}` : '');
  const targetHost = $derived(app.hosts.find((h) => h.id === (status?.target ?? target))?.name ?? status?.target ?? target);
  const pick = $derived(some ? { services: picked, targetName: targetName.trim() || suggested } : undefined);

  function reset() {
    check = null;
    acceptOutside = false;
    acceptArch = false;
  }
  function follow() {
    clearInterval(poll);
    poll = setInterval(async () => {
      try {
        status = (await api.moveState(name)).status;
        if (!status || status.done) clearInterval(poll);
      } catch {
        /* keep polling */
      }
    }, 2000);
  }
  // a move started earlier is still there when the panel is opened again
  $effect(() => {
    const stack = name;
    api
      .moveState(stack)
      .then((s) => {
        services = s.services;
        status = s.status;
        if (status && !status.done) follow();
      })
      .catch((e) => (error = (e as Error).message));
    return () => clearInterval(poll);
  });

  async function act(fn: () => Promise<void>) {
    busy = true;
    error = '';
    try {
      await fn();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
  const runCheck = () =>
    act(async () => {
      check = null;
      check = await api.checkMove(name, target, pick);
    });
  const start = () =>
    act(async () => {
      status = await api.startMove(name, target, { acceptOutside, acceptArch, gitToken }, pick);
      gitToken = '';
      follow();
    });
  const cleanup = () =>
    act(async () => {
      if (!status?.services) return;
      await api.moveCleanup(name, status.target, status.name, status.services);
      cleaned = true;
    });
</script>

<section class="card card-pad move" aria-label="Move to host">
  <div class="mhead">
    <h2 class="section-title"><Icon name="swap" /> Move {name} to another host</h2>
    <button type="button" class="btn btn-ghost btn-sm" onclick={onClose} aria-label="Close"><Icon name="x" /></button>
  </div>
  {#if status}
    <p class:error-text={!!status.error} class:ok={status.done && !status.error} role="status">
      {#if !status.done}<span class="spin"></span>{/if}
      {status.error ? `Stopped at “${status.step}”: ${status.error}` : cleaned ? `Removed ${status.services?.join(', ')} from ${name}. Their volumes stay on this host.` : status.step}
    </p>
    <div class="row">
      {#if status.done && !status.error}
        <a class="btn btn-sm btn-primary" href={`#/h/${encodeURIComponent(status.target)}/stacks/${encodeURIComponent(status.name)}`}>Open {status.name} on {targetHost}</a>
        {#if status.services && !cleaned && !status.branch}
          <button type="button" class="btn btn-sm btn-danger" onclick={() => (confirmCleanup = true)} disabled={busy}>Remove {status.services.join(', ')} from {name}</button>
        {/if}
      {/if}
      {#if status.done}
        <button type="button" class="btn btn-sm" onclick={() => ((status = null), reset())}>New move</button>
      {/if}
    </div>
    {#if status.branch}
      <p class="meta">Pushed branch <span class="mono">{status.branch}</span>. Open the pull request and merge it; the next sync removes the services here.</p>
    {/if}
    <Confirm bind:open={confirmCleanup} title="Remove {status.services?.join(', ')} from {name}?" danger confirmLabel="Remove"
      body="compose.yaml gets a new version without them and their containers are removed. Their volumes and folders stay on this host." onConfirm={cleanup} />
  {:else}
    {#if services.length > 1}
      <div class="seg" role="radiogroup" aria-label="What to move">
        <button type="button" role="radio" aria-checked={!some} class:on={!some} onclick={() => ((some = false), reset())}>Whole stack</button>
        <button type="button" role="radio" aria-checked={some} class:on={some} onclick={() => ((some = true), reset())}>Some services</button>
      </div>
    {/if}
    {#if some}
      <fieldset>
        <legend class="label">Services</legend>
        <div class="picks">
          {#each services as s (s)}
            <label class="check"><input type="checkbox" value={s} bind:group={picked} onchange={reset} /> <span class="mono">{s}</span></label>
          {/each}
        </div>
      </fieldset>
      <label class="label" for="move-name">Name of the new stack</label>
      <input id="move-name" class="field" bind:value={targetName} placeholder={suggested} oninput={reset} />
    {/if}
    <div class="row">
      <Select label="Target host" placeholder="Pick a host" bind:value={target} onchange={reset}
        items={targets.map((h) => ({ value: h.id, label: h.name, disabled: h.connected ? undefined : 'offline' }))} />
      <button type="button" class="btn btn-sm" onclick={runCheck} disabled={!target || busy || (some && !picked.length)}>Check</button>
    </div>
    {#if check}
      {#if check.split?.added.length}
        {#each check.split.added as a (a.service)}<p class="warn"><span class="mono">{a.service}</span> comes along: {a.reason}.</p>{/each}
      {/if}
      {#each check.problems as p (p)}<p class="error-text"><Icon name="alert" /> {p}</p>{/each}
      {#each check.warnings as w (w)}<p class="meta"><Icon name="info" /> {w}</p>{/each}
      {#if check.bytes}<p class="meta">Data to move: about {formatBytes(check.bytes)}.</p>{/if}
      {#if check.split}
        {#if check.split.hints.length}
          <p class="warn">These names stop resolving, because the two sides will be on different hosts. Publish the port and use the host's address:</p>
          <ul class="hints">
            {#each check.split.hints as h (h.from + h.to + h.where)}
              <li>
                <span class="mono">{h.from}</span> reaches <span class="mono">{h.to}</span> ({h.where}){#if h.address}:
                  use <button type="button" class="copy mono" title="Copy" onclick={() => navigator.clipboard?.writeText(h.address + (h.port ? `:${h.published || h.port}` : ''))}>{h.address}{h.port ? `:${h.published || h.port}` : ''}</button>{/if}{#if h.port && !h.published}. Port {h.port} isn't published yet.{/if}
              </li>
            {/each}
          </ul>
        {/if}
        <details>
          <summary>New stack's compose.yaml</summary>
          <pre class="mono">{check.split.compose}</pre>
        </details>
        <details>
          <summary>What “remove from {name}” would change later</summary>
          <pre class="mono">{#each check.split.diff.split('\n') as l, i (i)}<span class:add={l.startsWith('+')} class:del={l.startsWith('-')}>{l + '\n'}</span>{/each}</pre>
        </details>
      {/if}
      {#if check.outside.length}
        <p class="warn">These bind mounts stay on this host (outside the stack folder): {check.outside.join(', ')}</p>
        <label class="check"><input type="checkbox" bind:checked={acceptOutside} /> Move without them</label>
      {/if}
      {#if check.arch?.length}
        {#each check.arch as a (a)}<p class="warn">No build for the target's CPU: {a}</p>{/each}
        <label class="check"><input type="checkbox" bind:checked={acceptArch} /> Move anyway (these services won't start there)</label>
      {/if}
      {#if check.git && !check.problems.length}
        <label class="label" for="move-token">Token that may write to the repository (used once, not stored)</label>
        <input id="move-token" class="field" type="password" bind:value={gitToken} autocomplete="off" />
      {/if}
      {#if !check.problems.length}
        <button type="button" class="btn btn-primary btn-sm go" onclick={start} disabled={busy || (!!check.git && !gitToken) || (check.outside.length > 0 && !acceptOutside) || (!!check.arch?.length && !acceptArch)}>
          Move to {targetHost}
        </button>
      {/if}
    {/if}
  {/if}
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}
</section>

<style>
  .move {
    display: grid;
    gap: 8px;
    min-width: 0;
  }
  .mhead {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .seg,
  .go {
    justify-self: start;
  }
  fieldset {
    border: 0;
    margin: 0;
    padding: 0;
  }
  .picks {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 12px;
  }
  .warn {
    color: var(--signal);
  }
  .ok {
    color: var(--afloat);
  }
  .check {
    display: flex;
    gap: 8px;
    align-items: center;
    font-size: 13px;
  }
  .hints {
    margin: 0;
    padding-left: 18px;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .copy {
    border: 0;
    background: var(--well);
    border-radius: var(--r-md);
    padding: 1px 6px;
    color: inherit;
    cursor: pointer;
  }
  details {
    min-width: 0;
  }
  summary {
    cursor: pointer;
    font-size: 13px;
  }
  pre {
    margin: 6px 0 0;
    padding: 8px;
    max-height: 260px;
    overflow: auto;
    background: var(--well);
    border-radius: var(--r-md);
    font-size: 12px;
  }
  .add {
    color: var(--afloat);
  }
  .del {
    color: var(--signal);
  }
  .spin {
    display: inline-block;
    width: 10px;
    height: 10px;
    margin-right: 6px;
    border-radius: 50%;
    border: 2px solid var(--primary-wash);
    border-top-color: var(--primary);
    animation: spin 0.8s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
</style>
