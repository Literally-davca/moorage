<script lang="ts">
  import Icon from './Icon.svelte';
  import { chat, loadHistory, openChat, deleteChat, clearHistory, reset } from './assistantStore.svelte';
  import { filterChats, chatDay } from './assistantHistory';
  import { t } from './i18n/index.svelte';

  // Saved chats (Patch 7): search, reopen to continue, delete. Used in the
  // panel (compact) and on the assistant page (with the hint and clear-all).
  let { compact = false, onopen }: { compact?: boolean; onopen?: () => void } = $props();

  let query = $state('');
  let error = $state('');
  const shown = $derived(filterChats(chat.history, query));

  $effect(() => {
    void loadHistory();
  });

  async function run(fn: () => Promise<void>) {
    error = '';
    try {
      await fn();
    } catch (e) {
      error = (e as Error).message;
    }
  }
  const dayLabel = (iso: string) => {
    const d = chatDay(iso);
    return d === 'today' ? t('assistant.historyToday') : d === 'yesterday' ? t('assistant.historyYesterday') : d;
  };
</script>

<div class="hist">
  {#if !compact}<p class="meta">{t('assistant.historyHint')}</p>{/if}
  {#if error || chat.historyError}<p class="error-text" role="alert">{error || chat.historyError}</p>{/if}
  <div class="hist-tools">
    <label class="search">
      <Icon name="search" />
      <input class="field" type="search" bind:value={query} placeholder={t('assistant.historySearch')} aria-label={t('assistant.historySearch')} />
    </label>
    <button type="button" class="btn btn-sm" onclick={() => { reset(); onopen?.(); }}>
      <Icon name="plus" /> {t('assistant.newChat')}
    </button>
    {#if !compact && chat.history.length > 0}
      <button type="button" class="btn btn-sm btn-ghost" onclick={() => run(clearHistory)}>{t('assistant.historyClearAll')}</button>
    {/if}
  </div>
  {#if chat.history.length === 0}
    <p class="meta">{t('assistant.historyEmpty')}</p>
  {:else if shown.length === 0}
    <p class="meta">{t('assistant.historyNoMatch')}</p>
  {:else}
    <ul class="list">
      {#each shown as c (c.id)}
        <li class:current={chat.chatId === c.id}>
          <button
            type="button"
            class="open"
            disabled={chat.busy}
            onclick={() => run(async () => { await openChat(c.id); onopen?.(); })}
          >
            <span class="title">{c.title || t('assistant.newChat')}</span>
            <span class="meta sub">
              {dayLabel(c.updated)} · {t('assistant.historyMessages', { count: c.messageCount })}{#if c.stack} · {c.stack}{/if}{#if chat.chatId === c.id} · {t('assistant.historyCurrent')}{/if}
            </span>
          </button>
          <button
            type="button"
            class="btn btn-ghost btn-sm btn-icon"
            aria-label="{t('assistant.historyDelete')}: {c.title}"
            onclick={() => run(() => deleteChat(c.id))}
          >
            <Icon name="trash" />
          </button>
        </li>
      {/each}
    </ul>
  {/if}
</div>

<style>
  .hist {
    display: grid;
    gap: 8px;
    min-height: 0;
  }
  .hist-tools {
    display: flex;
    gap: 6px;
    align-items: center;
    flex-wrap: wrap;
  }
  .search {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: 1;
    min-width: 140px;
    color: var(--haze);
  }
  .search .field {
    flex: 1;
    min-width: 0;
  }
  .list {
    display: grid;
    gap: 2px;
    margin: 0;
    padding: 0;
    list-style: none;
    overflow: auto;
    min-height: 0;
  }
  .list li {
    display: flex;
    align-items: center;
    gap: 2px;
    border-radius: var(--r-md);
    animation: hist-in 180ms ease-out;
  }
  .list li:hover {
    background: var(--well);
  }
  .list li.current {
    background: var(--asst-input);
    box-shadow: inset 0 0 0 1px var(--rope);
  }
  .open {
    flex: 1;
    min-width: 0;
    display: grid;
    gap: 1px;
    text-align: left;
    border: 0;
    background: transparent;
    color: inherit;
    font: inherit;
    padding: 7px 9px;
    cursor: pointer;
    border-radius: var(--r-md);
  }
  .open:focus-visible {
    outline: 2px solid var(--buoy);
  }
  .title {
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
    font-size: 13.5px;
  }
  .sub {
    font-size: 12px;
  }
  @keyframes hist-in {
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
