<script lang="ts">
  import { api, formatBytes, type MoveCheck, type MoveStatus } from '../lib/api';
  import { app } from '../lib/state.svelte';
  import Icon from '../lib/Icon.svelte';
  import Select from '../lib/Select.svelte';

  // M21K: move the whole stack to another host. Check first, then the move runs on the
  // hub; the old stack is only stopped, so it can be started again.
  let { name, onClose }: { name: string; onClose: () => void } = $props();

  const targets = $derived(app.hosts.filter((h) => h.id !== app.host));
  let target = $state('');
  let check = $state<MoveCheck | null>(null);
  let status = $state<MoveStatus | null>(null);
  let acceptOutside = $state(false);
  let busy = $state(false);
  let error = $state('');
  let poll: ReturnType<typeof setInterval> | undefined;

  async function runCheck() {
    busy = true;
    error = '';
    check = null;
    try {
      check = await api.checkMove(name, target);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
  async function start() {
    busy = true;
    error = '';
    try {
      status = await api.startMove(name, target, acceptOutside);
      poll = setInterval(async () => {
        try {
          status = await api.moveState(name);
          if (status?.done) clearInterval(poll);
        } catch {
          /* keep polling */
        }
      }, 2000);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
  $effect(() => () => clearInterval(poll));
  const targetName = $derived(app.hosts.find((h) => h.id === target)?.name ?? target);
</script>

<section class="card card-pad move" aria-label="Move to host">
  <div class="mhead">
    <h2 class="section-title"><Icon name="swap" /> Move {name} to another host</h2>
    <button type="button" class="btn btn-ghost btn-sm" onclick={onClose} aria-label="Close"><Icon name="x" /></button>
  </div>
  {#if status}
    <p class:error-text={!!status.error} class:ok={status.done && !status.error}>
      {#if !status.done}<span class="spin"></span>{/if}
      {status.error ? `Stopped at “${status.step}”: ${status.error}` : status.step}
    </p>
    {#if status.done && !status.error}
      <a class="btn btn-sm btn-primary" href={`#/h/${encodeURIComponent(status.target)}/stacks/${encodeURIComponent(name)}`}>Open on {targetName}</a>
    {/if}
  {:else}
    <div class="row">
      <Select label="Target host" placeholder="Pick a host" bind:value={target} onchange={() => (check = null)}
        items={targets.map((h) => ({ value: h.id, label: h.name, disabled: h.connected ? undefined : 'offline' }))} />
      <button type="button" class="btn btn-sm" onclick={runCheck} disabled={!target || busy}>Check</button>
    </div>
    {#if check}
      {#each check.problems as p (p)}<p class="error-text"><Icon name="alert" /> {p}</p>{/each}
      {#each check.warnings as w (w)}<p class="meta"><Icon name="info" /> {w}</p>{/each}
      {#if check.bytes}<p class="meta">Data to move: about {formatBytes(check.bytes)}.</p>{/if}
      {#if check.outside.length}
        <p class="warn">These bind mounts stay on this host (outside the stack folder): {check.outside.join(', ')}</p>
        <label class="check"><input type="checkbox" bind:checked={acceptOutside} /> Move without them</label>
      {/if}
      {#if !check.problems.length}
        <button type="button" class="btn btn-primary btn-sm" onclick={start} disabled={busy || (check.outside.length > 0 && !acceptOutside)}>
          Move to {targetName}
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
  }
  .mhead {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .row {
    display: flex;
    gap: 8px;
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
  .spin {
    display: inline-block;
    width: 10px;
    height: 10px;
    margin-right: 6px;
    border-radius: 50%;
    border: 2px solid var(--buoy-wash);
    border-top-color: var(--buoy);
    animation: spin 0.8s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
</style>
