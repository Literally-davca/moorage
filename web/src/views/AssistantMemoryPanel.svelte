<script lang="ts">
  import { api, type AssistantMemory, type AssistantMemoryMode } from '../lib/api';
  import Icon from '../lib/Icon.svelte';
  import Segmented from '../lib/Segmented.svelte';
  import { app } from '../lib/state.svelte';
  import { t } from '../lib/i18n/index.svelte';

  // Assistant memory (Patch 5, scope in Patch 7): the signed-in user's facts
  // and preferences, kept across chats — globally, or per host+stack (only
  // chats about that stack see those). The mode decides whether the assistant
  // asks first (default), remembers automatically with a note in the chat, or
  // keeps nothing. Secrets are refused by the server, whoever sends them.

  let memories = $state<AssistantMemory[]>([]);
  let mode = $state<AssistantMemoryMode>('ask');
  let max = $state(100);
  let loaded = $state(false);
  let error = $state('');
  let draft = $state('');
  let editing = $state<number | null>(null);
  let editText = $state('');
  let editScope = $state<'global' | 'stack'>('global');
  let editStack = $state('');
  let busy = $state(false);
  // the add form's scope; a per-stack memory defaults to the open stack
  let draftScope = $state<'global' | 'stack'>('global');
  let draftStack = $state('');

  const modes = $derived([
    { value: 'ask', label: t('assistant.memoryAskShort'), title: t('assistant.memoryAsk') },
    { value: 'auto', label: t('assistant.memoryAutoShort'), title: t('assistant.memoryAuto') },
    { value: 'off', label: t('assistant.memoryOffShort'), title: t('assistant.memoryOff') },
  ]);
  const scopes = $derived([
    { value: 'global', label: t('assistant.memoryScopeGlobal') },
    { value: 'stack', label: t('assistant.memoryScopeStack') },
  ]);
  const currentStack = $derived.by(() => {
    const r = app.route as { page: string; name?: string };
    return r.page === 'stack' ? (r.name ?? '') : '';
  });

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
      const stack = draftScope === 'stack' ? draftStack.trim() || currentStack : '';
      const r = await api.addAssistantMemory({
        text: draft.trim(),
        scope: draftScope,
        hostId: draftScope === 'stack' && stack === currentStack ? app.host : '',
        stack,
      });
      if (r.created) memories = [...memories, r.memory];
      draft = '';
    });

  const saveEdit = (m: AssistantMemory) =>
    run(async () => {
      const r = await api.updateAssistantMemory(m.id, {
        text: editText.trim(),
        scope: editScope,
        hostId: editScope === 'stack' ? (m.hostId ?? '') : '',
        stack: editScope === 'stack' ? editStack.trim() : '',
      });
      memories = memories.map((x) => (x.id === m.id ? r.memory : x));
      editing = null;
    });
  const startEdit = (m: AssistantMemory) => {
    editing = m.id;
    editText = m.text;
    editScope = m.scope;
    editStack = m.stack ?? '';
  };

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
    <Segmented label={t('assistant.memoryMode')} value={mode} options={modes} onchange={setMode} />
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
              <Segmented label={t('assistant.memoryScopeGlobal')} value={editScope} options={scopes} onchange={(v) => (editScope = v as 'global' | 'stack')} />
              {#if editScope === 'stack'}
                <input class="field stack-in" bind:value={editStack} maxlength="128" placeholder={t('assistant.memoryStackPlaceholder')} aria-label={t('assistant.memoryScopeStack')} />
              {/if}
              <button type="button" class="btn btn-sm btn-primary" disabled={busy || !editText.trim() || (editScope === 'stack' && !editStack.trim())} onclick={() => saveEdit(m)}>{t('assistant.memorySave')}</button>
              <button type="button" class="btn btn-sm btn-ghost" onclick={() => (editing = null)}>{t('common.cancel')}</button>
            {:else}
              <span class="grow">
                {m.text}
                {#if m.source === 'assistant'}<span class="meta">· {t('assistant.memoryFromAssistant')}</span>{/if}
              </span>
              <span class="scope-pill">{m.scope === 'stack' ? t('assistant.memoryScopeStackOf', { stack: m.stack ?? '' }) : t('assistant.memoryScopeGlobal')}</span>
              <button type="button" class="btn btn-sm btn-ghost" onclick={() => startEdit(m)}>{t('assistant.memoryEdit')}</button>
              <button type="button" class="btn btn-sm btn-ghost" disabled={busy} onclick={() => remove(m.id)} aria-label="{t('assistant.memoryDelete')}: {m.text}"><Icon name="trash" /></button>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
    <form class="add" onsubmit={(e) => { e.preventDefault(); if (draft.trim()) void add(); }}>
      <input class="field grow" bind:value={draft} maxlength="500" placeholder={t('assistant.memoryPlaceholder')} aria-label={t('assistant.memoryAdd')} />
      <Segmented label={t('assistant.memoryScopeGlobal')} value={draftScope} options={scopes} onchange={(v) => (draftScope = v as 'global' | 'stack')} />
      {#if draftScope === 'stack'}
        <input class="field stack-in" bind:value={draftStack} maxlength="128" placeholder={currentStack || t('assistant.memoryStackPlaceholder')} aria-label={t('assistant.memoryScopeStack')} />
      {/if}
      <button type="submit" class="btn btn-sm" disabled={busy || !draft.trim() || (draftScope === 'stack' && !draftStack.trim() && !currentStack)}><Icon name="plus" /> {t('assistant.memoryAdd')}</button>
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
  .scope-pill {
    flex: none;
    font-size: 11px;
    font-weight: 500;
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--asst-input);
    color: var(--asst-think-head);
    white-space: nowrap;
  }
  .stack-in {
    width: 160px;
    max-width: 100%;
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
    flex-wrap: wrap;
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
