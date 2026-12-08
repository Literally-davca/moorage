<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type StandbyStatus } from '../lib/api';
  import Confirm from '../lib/Confirm.svelte';

  let info = $state<StandbyStatus | null>(null);
  let code = $state('');
  let error = $state('');
  let confirmRemove = $state(false);
  const when = (iso: string) => new Date(iso).toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });

  async function load() {
    try {
      info = await api.standby();
    } catch (e) {
      error = (e as Error).message;
    }
  }
  $effect(() => {
    untrack(load);
    const t = setInterval(load, 20000);
    return () => clearInterval(t);
  });

  async function run(fn: () => Promise<unknown>) {
    error = '';
    try {
      await fn();
      await load();
    } catch (e) {
      error = (e as Error).message;
    }
  }
</script>

<section class="card card-pad block" aria-labelledby="standby-title">
  <h2 class="section-title" id="standby-title">Standby hub</h2>
  <p class="hint">
    A second Moorage that keeps a copy of this hub, refreshed every minute, and does nothing until you promote it. It holds every secret
    of this hub: protect it the same way. There is no automatic failover.
  </p>
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}

  {#if info && !info.available}
    <p class="hint">Turn on the agent port (MOORAGE_AGENT_LISTEN) to use a standby.</p>
  {:else if info}
    {#if info.name}
      <p>
        <span class="dot {info.stale ? 'down' : 'up'}"></span>
        <b>{info.name}</b>:
        {info.lastCopy ? `last copy ${when(info.lastCopy)}` : 'no copy yet'}{info.version ? ` · runs ${info.version}` : ''}
      </p>
      {#if info.stale && info.lastCopy}<p class="error-text">The copy is older than 5 minutes. Check the standby's log.</p>{/if}
      {#if info.soloAgents.length}
        <p class="hint">
          These agents know only one hub address and would not follow the standby: {info.soloAgents.join(', ')}. Set their MOORAGE_HUB to
          both addresses, for example <code>hub:5081,standby:5081</code>.
        </p>
      {/if}
    {/if}
    <div class="buttons">
      <button class="btn" onclick={() => run(async () => (code = (await api.standbyCode()).code))}>{info.name ? 'Pair another standby' : 'Pair a standby'}</button>
      {#if info.name}<button class="btn btn-ghost danger" onclick={() => (confirmRemove = true)}>Remove standby</button>{/if}
    </div>
    {#if code}
      <p class="hint">Start the second Moorage with these variables (the code works once, for an hour):</p>
      <pre class="mono">MOORAGE_STANDBY_OF={location.hostname}:5081
MOORAGE_JOIN_TOKEN={code}</pre>
    {/if}
  {/if}
</section>

<Confirm
  bind:open={confirmRemove}
  title="Remove the standby?"
  body="It stops receiving copies. What it already has stays on that machine."
  confirmLabel="Remove"
  danger
  onConfirm={() => run(api.removeStandby)}
/>

<style>
  .buttons {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    margin-top: 10px;
  }
  pre {
    overflow-x: auto;
    user-select: all;
  }
</style>
