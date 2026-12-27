<script lang="ts">
  import { api, type AssistantMemory, type AssistantMemoryMode } from '../lib/api';
  import Icon from '../lib/Icon.svelte';
  import Select from '../lib/Select.svelte';
  import { t } from '../lib/i18n/index.svelte';

  // Assistant memory (Patch 5): the signed-in user's facts and preferences, kept
  // across chats. The mode decides whether the assistant asks first (default),
  // remembers automatically with a note in the chat, or keeps nothing.

  let memories = $state<AssistantMemory[]>([]);
  let mode = $state<AssistantMemoryMode>('ask');
  let max = $state(100);
  let loaded = $state(false);
  let error = $state('');
  let draft = $state('');
  let editing = $state<number | null>(null);
  let editText = $state('');
  let busy = $state(false);

  const modes = $derived([
    { value: 'ask', label: t('assistant.memoryAsk') },
    { value: 'auto', label: t('assistant.memoryAuto') },
    { value: 'off', label: t('assistant.memoryOff') },
  ]);

  async function load() {
    try {
      const r = await api.assistantMemory();
      memories = r.memories;
      mode = r.mode;
      max = r.max;
      loaded = true;
    } catch (e) {
      error = (e as Error).message;
    }
  }
  void load();

  async function run(fn: () => Promise<void>) {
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

  const setMode = (v: string) =>
    run(async () => {
      const r = await api.setAssistantMemoryMode(v as AssistantMemoryMode);
      memories = r.memories;
      mode = r.mode;
      max = r.max;
    });

  const add = () =>
    run(async () => {
      const r = await api.addAssistantMemory(draft.trim());
      if (r.created) memories = [...memories, r.memory];
      draft = '';
    });

  const saveEdit = (id: number) =>
    run(async () => {
      const r = await api.updateAssistantMemory(id, editText.trim());
      memories = memories.map((m) => (m.id === id ? r.memory : m));
      editing = null;
    });

  const remove = (id: number) =>
    run(async () => {
      await api.deleteAssistantMemory(id);
      memories = memories.filter((m) => m.id !== id);
    });

  const clearAll = () =>
    run(async () => {
      await api.clearAssistantMemory();
      memories = [];
      editing = null;
    });
</script>

<div class="mpanel">
  <p class="meta">{t('assistant.memoryHint')}</p>
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}
  <div class="row">
    <span>{t('assistant.memoryMode')}</span>
    <div class="sel-wrap"><Select label={t('assistant.memoryMode')} value={mode} items={modes} onchange={setMode} /></div>
  </div>
  {#if loaded}
    <p class="meta count">{t('assistant.memoryCount', { count: memories.length, max })}</p>
    {#if memories.length === 0}
      <p class="meta">{t('assistant.memoryEmpty')}</p>
    {:else}
      <ul class="list">
        {#each memories as m (m.id)}
          <li>
            {#if editing === m.id}
              <input class="field grow" bind:value={editText} maxlength="500" aria-label={t('assistant.memoryEdit')} />
              <button type="button" class="btn btn-sm btn-primary" disabled={busy || !editText.trim()} onclick={() => saveEdit(m.id)}>{t('assistant.memorySave')}</button>
              <button type="button" class="btn btn-sm btn-ghost" onclick={() => (editing = null)}>{t('common.cancel')}</button>
            {:else}
              <span class="grow">
                {m.text}
                {#if m.source === 'assistant'}<span class="meta">· {t('assistant.memoryFromAssistant')}</span>{/if}
              </span>
              <button type="button" class="btn btn-sm btn-ghost" onclick={() => { editing = m.id; editText = m.text; }}>{t('assistant.memoryEdit')}</button>
              <button type="button" class="btn btn-sm btn-ghost" disabled={busy} onclick={() => remove(m.id)} aria-label="{t('assistant.memoryDelete')}: {m.text}"><Icon name="trash" /></button>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
    <form class="add" onsubmit={(e) => { e.preventDefault(); if (draft.trim()) void add(); }}>
      <input class="field grow" bind:value={draft} maxlength="500" placeholder={t('assistant.memoryPlaceholder')} aria-label={t('assistant.memoryAdd')} />
      <button type="submit" class="btn btn-sm" disabled={busy || !draft.trim()}><Icon name="plus" /> {t('assistant.memoryAdd')}</button>
      {#if memories.length > 0}
        <button type="button" class="btn btn-sm btn-ghost" disabled={busy} onclick={clearAll}>{t('assistant.memoryClearAll')}</button>
      {/if}
    </form>
  {/if}
</div>

<style>
  .mpanel {
    display: grid;
    gap: 10px;
  }
  .row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .sel-wrap {
    min-width: min(320px, 100%);
  }
  .count {
    margin: 0;
  }
  .list {
    display: grid;
    gap: 4px;
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .list li {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 8px;
    border-radius: var(--r-md);
    box-shadow: inset 0 0 0 1px var(--rope);
    animation: mem-in 180ms ease-out;
  }
  .grow {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .add {
    display: flex;
    gap: 6px;
    align-items: center;
    flex-wrap: wrap;
  }
  @keyframes mem-in {
    from {
      opacity: 0;
      transform: translateY(3px);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .list li {
      animation: none;
    }
  }
</style>
