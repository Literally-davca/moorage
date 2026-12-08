<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type Op, type TemplateDetail, type TemplateSet, type TemplateSetCheck } from '../lib/api';
  import { app, currentHost, link } from '../lib/state.svelte';
  import Icon from '../lib/Icon.svelte';
  import OpPanel from './OpPanel.svelte';

  let { set, onClose }: { set: TemplateSet; onClose: () => void } = $props();

  let members = $state<{ id: string; detail: TemplateDetail }[]>([]);
  let names = $state<Record<string, string>>({});
  let values = $state<Record<string, Record<string, string>>>({});
  let check = $state<TemplateSetCheck | null>(null);
  let busy = $state(false);
  let error = $state('');

  // one entry per member once deploying starts
  let progress = $state<Record<string, 'working' | 'done' | 'failed'>>({});
  let started = $state(false);
  let op = $state<Op | null>(null);
  let opDone: (ok: boolean) => void = () => {};

  $effect(() => {
    untrack(() => void load());
  });

  async function load() {
    try {
      const list = await Promise.all(set.templates.map(async (id) => ({ id, detail: await api.template(set.source, id) })));
      for (const m of list) {
        names[m.id] = m.id;
        values[m.id] = Object.fromEntries(m.detail.variables.map((v) => [v.name, m.detail.generated?.[v.name] ?? v.default ?? '']));
      }
      members = list;
    } catch (e) {
      error = (e as Error).message;
    }
  }

  async function review(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      check = await api.checkTemplateSet(set.source, set.id, $state.snapshot(names), $state.snapshot(values));
    } catch (err) {
      error = (err as Error).message;
    } finally {
      busy = false;
    }
  }

  async function deploy() {
    if (!check) return;
    started = true;
    busy = true;
    error = '';
    for (const m of check.members) {
      progress[m.name] = 'working';
      try {
        await api.create(m.name, m.compose, m.env, { source: set.source, id: m.template }, undefined, undefined, m.attachStack ? { attachStack: m.attachStack } : undefined);
        // the next members join this one's network, so wait for it to be up
        const finished = new Promise<boolean>((resolve) => (opDone = resolve));
        op = await api.action(m.name, 'up');
        if (!(await finished)) throw new Error('Starting it failed, see the output below.');
        progress[m.name] = 'done';
      } catch (err) {
        progress[m.name] = 'failed';
        const missing = check.members.filter((x) => progress[x.name] !== 'done').map((x) => x.name);
        error = `${m.name}: ${(err as Error).message} What was created stays; not deployed: ${missing.join(', ')}.`;
        break;
      }
    }
    busy = false;
  }
</script>

<section class="card card-pad grid1">
  <div class="top">
    <h2>{set.name}</h2>
    <button type="button" class="btn btn-ghost btn-sm" onclick={onClose} disabled={busy && started}><Icon name="chevronLeft" /> Back</button>
  </div>
  {#if set.description}<p class="meta">{set.description}</p>{/if}
  <p class="meta">
    {set.templates.length} stacks on {currentHost()?.name ?? app.host}. The others join the network of {set.templates[0]} and are recorded as depending on it. The apps are not configured
    against each other.
  </p>

  {#if !members.length && !error}
    <span class="skeleton" style="height:14px;width:200px;display:block"></span>
  {:else if !started}
    <form class="grid1" onsubmit={review} oninput={() => (check = null)}>
      {#each members as m (m.id)}
        <fieldset class="member">
          <legend>{m.detail.template.name}</legend>
          <label class="row">
            <span class="label">Stack name</span>
            <input class="field" bind:value={names[m.id]} spellcheck="false" autocomplete="off" required />
          </label>
          {#if m.detail.variables.length}
            <details>
              <summary class="meta">{m.detail.variables.length} values (defaults filled in)</summary>
              {#each m.detail.variables as v (v.name)}
                <label class="row">
                  <span class="label">{v.label || v.name}</span>
                  <input class="field" type={v.secret ? 'password' : 'text'} bind:value={values[m.id][v.name]} spellcheck="false" autocomplete="off" />
                </label>
              {/each}
            </details>
          {/if}
        </fieldset>
      {/each}
      <div class="actions">
        <button class="btn" disabled={busy || !members.length}>Check names, ports and disk</button>
        {#if check && !check.problems.length}
          <button type="button" class="btn btn-primary" onclick={deploy}>Create and start {check.members.length} stacks</button>
        {/if}
      </div>
    </form>
    {#if check}
      {#each check.problems as p (p)}<p class="error-text" role="alert">{p}</p>{/each}
      {#each check.warnings as w (w)}<p class="meta"><Icon name="alert" /> {w}</p>{/each}
      {#if !check.problems.length}<p class="meta">Names and ports are free.</p>{/if}
    {/if}
  {:else if check}
    <ul class="progress">
      {#each check.members as m (m.name)}
        <li>
          {#if progress[m.name]}<a href={link('stacks/' + encodeURIComponent(m.name))}>{m.name}</a>{:else}<span>{m.name}</span>{/if}
          <span class="meta">{progress[m.name] === 'done' ? 'running' : progress[m.name] === 'failed' ? 'failed' : progress[m.name] === 'working' ? 'starting…' : 'waiting'}</span>
        </li>
      {/each}
    </ul>
    {#if op}
      {#key op.id}
        <OpPanel {op} onDone={(ok) => opDone(ok)} onClose={() => (op = null)} />
      {/key}
    {/if}
  {/if}
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}
</section>

<style>
  .grid1 {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 12px;
  }
  .top,
  .actions {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
  }
  .actions {
    justify-content: flex-start;
  }
  h2 {
    font-size: 16px;
    font-weight: 600;
  }
  .member {
    display: grid;
    gap: 8px;
    border: 1px solid var(--rope-stronger);
    border-radius: var(--r-md);
    padding: 10px 12px;
    min-width: 0;
  }
  .member legend {
    font-size: 13px;
    font-weight: 600;
    padding: 0 4px;
  }
  .row {
    display: grid;
    gap: 4px;
    max-width: 420px;
    margin-top: 6px;
  }
  .progress {
    display: grid;
    gap: 6px;
    list-style: none;
    padding: 0;
    font-size: 13px;
  }
  .progress li {
    display: flex;
    gap: 10px;
  }
</style>
