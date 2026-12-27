<script lang="ts">
  import { api, type ImagePolicy, type StackSummary } from '../lib/api';
  import Icon from '../lib/Icon.svelte';

  // Select-mode action bar (was the Bulk actions card, M19M): run one action on the ticked
  // stacks of this host, one after another. Moorage's own stack is skipped (it updates through
  // Moorage updates and restarts only through Apply & restart); a stack whose action fails is
  // listed with the reason and the rest go on.
  let { stacks, picked = $bindable(), running = $bindable(false), onChanged }: { stacks: StackSummary[]; picked: string[]; running?: boolean; onChanged?: () => void } = $props();

  let current = $state('');
  let results = $state<{ stack: string; ok: boolean; msg: string }[]>([]);
  let total = $state(0);

  async function waitIdle(name: string) {
    const until = Date.now() + 10 * 60 * 1000;
    while (Date.now() < until) {
      await new Promise((r) => setTimeout(r, 1500));
      try {
        const st = await api.stack(name);
        if (!st.busy) return st;
      } catch {
        /* keep waiting */
      }
    }
    return null;
  }

  async function run(kind: 'up' | 'restart' | 'stop' | 'update' | ImagePolicy) {
    if (!picked.length || running) return;
    const verb = { up: 'Start', restart: 'Restart', stop: 'Stop', update: 'Update images', off: 'Updates: off', notify: 'Updates: notify', auto: 'Updates: auto' }[kind];
    if ((kind === 'stop' || kind === 'restart') && !confirm(`${verb} ${picked.length} stacks?`)) return;
    running = true;
    results = [];
    const names = [...picked];
    total = names.length;
    for (const name of names) {
      current = name;
      const s = stacks.find((x) => x.name === name);
      if (s?.self) {
        results.push({ stack: name, ok: false, msg: 'skipped: Moorage itself (use Apply & restart or Moorage updates)' });
        continue;
      }
      try {
        if (kind === 'off' || kind === 'notify' || kind === 'auto') {
          await api.saveStackImagePolicy(name, kind);
          results.push({ stack: name, ok: true, msg: verb });
          continue;
        }
        if (kind === 'update') await api.updateStackImages(name);
        else await api.action(name, kind);
        const st = await waitIdle(name);
        if (!st) results.push({ stack: name, ok: false, msg: 'still running after 10 minutes' });
        else if (kind !== 'stop' && (st.status === 'down' || st.status === 'degraded')) results.push({ stack: name, ok: false, msg: `${verb} finished, but the stack is ${st.status}` });
        else results.push({ stack: name, ok: true, msg: `${verb} done` });
      } catch (e) {
        results.push({ stack: name, ok: false, msg: (e as Error).message });
      }
    }
    current = '';
    running = false;
    onChanged?.();
  }
</script>

{#if picked.length || results.length}
  <section class="bar" aria-label="Actions for selected stacks">
    {#if picked.length}
      <div class="top">
        <strong>{picked.length} selected</strong>
        <button type="button" class="btn btn-sm btn-ghost" disabled={running} onclick={() => (picked = [])}>Clear</button>
      </div>
      <div class="acts">
        <button type="button" class="btn btn-sm" disabled={running} onclick={() => run('up')}><Icon name="play" /> Start</button>
        <button type="button" class="btn btn-sm" disabled={running} onclick={() => run('restart')}><Icon name="refresh" /> Restart</button>
        <button type="button" class="btn btn-sm" disabled={running} onclick={() => run('stop')}><Icon name="stop" /> Stop</button>
        <button type="button" class="btn btn-sm" disabled={running} onclick={() => run('update')}><Icon name="cloudDown" /> Update</button>
      </div>
      <div class="acts policy">
        <span class="meta">Image updates:</span>
        <button type="button" class="btn btn-sm btn-ghost" disabled={running} onclick={() => run('off')}>Off</button>
        <button type="button" class="btn btn-sm btn-ghost" disabled={running} onclick={() => run('notify')}>Notify</button>
        <button type="button" class="btn btn-sm btn-ghost" disabled={running} onclick={() => run('auto')}>Auto</button>
      </div>
    {/if}
    {#if running}<p class="meta" role="status">Working on {current} ({results.length + 1} of {total})</p>{/if}
    {#if results.length}
      <ul class="res">
        {#each results as r (r.stack)}
          <li class:bad={!r.ok}><Icon name={r.ok ? 'check' : 'alert'} /> <span><strong>{r.stack}</strong> – {r.msg}</span></li>
        {/each}
      </ul>
      {#if !running}
        <p class="meta">
          {results.filter((r) => r.ok).length} done, {results.filter((r) => !r.ok).length} skipped or failed.
          <button type="button" class="btn btn-sm btn-ghost" onclick={() => (results = [])}>Dismiss</button>
        </p>
      {/if}
    {/if}
  </section>
{/if}

<style>
  /* Patch 6: fits the 200px sidebar - actions in a 2x2 grid, the image
     policy as one segmented row instead of three loose buttons. */
  .bar {
    display: grid;
    gap: 5px;
    padding: 7px 0 0;
    margin-top: 7px;
    border-top: 1px solid var(--rope);
  }
  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 12.5px;
  }
  .acts {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 4px;
  }
  .acts .btn {
    justify-content: flex-start;
    padding: 0 8px;
  }
  .acts.policy {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 2px;
    padding: 2px;
    border-radius: var(--r-md);
    background: var(--well);
    box-shadow: inset 0 0 0 1px var(--rope);
  }
  .acts.policy .meta {
    flex-basis: 100%;
    padding: 2px 6px 0;
    white-space: nowrap;
  }
  .acts.policy .btn {
    flex: 1;
    justify-content: center;
    height: 24px;
    padding: 0 4px;
  }
  .acts.policy .btn:hover {
    background: var(--pier-raised);
  }
  .res {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 3px;
    max-height: 140px;
    overflow-y: auto;
    font-size: 12px;
  }
  .res li {
    display: flex;
    gap: 6px;
    align-items: flex-start;
  }
  .res li.bad {
    color: var(--adrift-text);
  }
</style>
