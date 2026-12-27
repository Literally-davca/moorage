<script lang="ts">
  import Icon from './Icon.svelte';
  import EffortPicker from './EffortPicker.svelte';
  import ModelPicker from './ModelPicker.svelte';
  import AssistantChat from './AssistantChat.svelte';
  import AssistantHistory from './AssistantHistory.svelte';
  import { t } from './i18n/index.svelte';
  import { app, go } from './state.svelte';
  import { chat, reset, revoke, loadStatus, loadCommands } from './assistantStore.svelte';

  // The assistant panel (M18G, M19E): docked on the right from 1280 px (the page gets
  // narrower), an overlay below, full screen under 768 px. Expand opens the same chat on
  // #/assistant. The chat lives in assistantChat.svelte.ts, so it survives page changes.
  // Patch 6: collapsible to a slim rail; the collapsed state is remembered
  // for the session only. The chat stays mounted while collapsed, so
  // streaming/scroll state is untouched.
  // Patch 7: narrower still (340 px, OW side panel) on a white/light surface,
  // with the saved-chat history one click away in the header.

  const MIN_W = 300;
  const MAX_W = 560;
  const RAIL_W = 44;
  let width = $state(readWidth());
  let collapsed = $state(readCollapsed());
  let vw = $state(typeof window !== 'undefined' ? window.innerWidth : 1400);
  const onPage = $derived((app.route as { page: string }).page === 'assistant');
  const shown = $derived(chat.open && !onPage);
  const docked = $derived(shown && vw >= 1280);
  const mobile = $derived(vw < 768);
  const railed = $derived(collapsed && !mobile);
  const panelW = $derived(railed ? RAIL_W : width);

  function readWidth(): number {
    try {
      // v3: patch 7 narrowed the default again; older preferences are not kept
      const n = Number(localStorage.getItem('moorage-assistant-width-3'));
      if (n >= MIN_W && n <= MAX_W) return n;
    } catch {
      /* storage blocked */
    }
    return 340;
  }
  function readCollapsed(): boolean {
    try {
      return sessionStorage.getItem('moorage-assistant-collapsed') === '1';
    } catch {
      return false;
    }
  }
  function toggleCollapsed() {
    collapsed = !collapsed;
    try {
      sessionStorage.setItem('moorage-assistant-collapsed', collapsed ? '1' : '0');
    } catch {
      /* storage blocked */
    }
  }

  // the page makes room for the docked panel
  $effect(() => {
    const root = document.documentElement;
    if (docked) root.style.setProperty('--assistant-dock', panelW + 'px');
    else root.style.removeProperty('--assistant-dock');
    return () => root.style.removeProperty('--assistant-dock');
  });

  $effect(() => {
    if (shown) {
      void loadStatus();
      void loadCommands();
    }
  });

  let showHistory = $state(false);
  let dragging = $state(false);
  function startDrag(e: PointerEvent) {
    dragging = true;
    (e.target as HTMLElement).setPointerCapture(e.pointerId);
  }
  function onDrag(e: PointerEvent) {
    if (!dragging) return;
    width = Math.min(MAX_W, Math.max(MIN_W, window.innerWidth - e.clientX));
  }
  function endDrag() {
    dragging = false;
    try {
      localStorage.setItem('moorage-assistant-width-3', String(width));
    } catch {
      /* storage blocked */
    }
  }
  function onResizeKey(e: KeyboardEvent) {
    if (e.key === 'ArrowLeft') width = Math.min(MAX_W, width + 20);
    else if (e.key === 'ArrowRight') width = Math.max(MIN_W, width - 20);
    else return;
    e.preventDefault();
    endDrag();
  }

  function close() {
    chat.open = false;
    document.getElementById('assistant-toggle')?.focus();
  }
  function onKey(e: KeyboardEvent) {
    if (e.key === 'Escape' && !chat.busy && !chat.editing) close();
  }
  function onGlobalKey(e: KeyboardEvent) {
    if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.key.toLowerCase() === 'o' && (shown || onPage)) {
      e.preventDefault();
      reset();
    }
  }

  const tokenWarn = $derived(
    chat.info?.tokenLimit && chat.info.tokensUsed !== undefined && chat.info.tokensUsed >= chat.info.tokenLimit * 0.8
      ? `${Math.round((chat.info.tokensUsed / chat.info.tokenLimit) * 100)} % of this month's tokens used`
      : '',
  );
</script>

<svelte:window onresize={() => (vw = window.innerWidth)} onkeydown={onGlobalKey} />

{#if shown}
  <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
  <aside
    class="assistant card panel-enter"
    class:docked
    class:mobile
    class:railed
    class:dragging
    style:width={mobile ? undefined : panelW + 'px'}
    aria-label={t('assistant.title')}
    onkeydown={onKey}
  >
    {#if !mobile && !railed}
      <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
      <div
        class="grip"
        role="separator"
        aria-orientation="vertical"
        aria-label={t('assistant.resizePanel')}
        aria-valuemin={MIN_W}
        aria-valuemax={MAX_W}
        aria-valuenow={width}
        tabindex="0"
        onpointerdown={startDrag}
        onpointermove={onDrag}
        onpointerup={endDrag}
        onkeydown={onResizeKey}
      ></div>
    {/if}
    <header class="ahead">
      <strong><Icon name="wand" /> <span class="ahead-title">{t('assistant.title')}</span>{#if railed && chat.busy}<span class="rail-busy" aria-label="Working"></span>{/if}</strong>
      {#if !mobile}
        <button
          type="button"
          class="btn btn-ghost btn-sm btn-icon"
          onclick={toggleCollapsed}
          aria-expanded={!railed}
          aria-label={railed ? t('assistant.expandPanel') : t('assistant.collapsePanel')}
          title={railed ? t('assistant.expandPanel') : t('assistant.collapsePanel')}
        >
          <Icon name={railed ? 'chevronLeft' : 'chevronRight'} />
        </button>
      {/if}
      <button
        type="button"
        class="btn btn-ghost btn-sm btn-icon hide-railed"
        class:hist-on={showHistory}
        onclick={() => (showHistory = !showHistory)}
        aria-expanded={showHistory}
        aria-label={t('assistant.history')}
        title={t('assistant.history')}
      >
        <Icon name="history" />
      </button>
      <button type="button" class="btn btn-ghost btn-sm hide-railed" onclick={() => { showHistory = false; reset(); }} title="{t('assistant.newChat')} (Ctrl+Shift+O)" disabled={chat.items.length === 0 && chat.chatId === null}>{t('assistant.newChat')}</button>
      <button type="button" class="btn btn-ghost btn-sm btn-icon hide-railed" onclick={() => go('assistant')} aria-label={t('assistant.expandPage')}><Icon name="maximize" /></button>
      <button type="button" class="btn btn-ghost btn-sm btn-icon hide-railed" onclick={close} aria-label={t('assistant.closePanel')}><Icon name="x" /></button>
    </header>
    <div class="sub">
      <ModelPicker />
      <EffortPicker />
      {#each chat.allow as a (a)}
        <span class="chip">{a} allowed <button type="button" aria-label="Revoke {a}" onclick={() => revoke(a)}><Icon name="x" /></button></span>
      {/each}
      {#if tokenWarn}<span class="meta warn">{tokenWarn}</span>{/if}
    </div>
    {#if showHistory && !railed}
      <div class="hist-wrap"><AssistantHistory compact onopen={() => (showHistory = false)} /></div>
    {:else}
      <AssistantChat />
    {/if}
  </aside>
{/if}

<style>
  .assistant {
    position: fixed;
    right: 14px;
    top: 68px;
    bottom: 14px;
    max-width: calc(100vw - 28px);
    z-index: 60;
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: auto auto 1fr;
    gap: 5px;
    padding: 10px 12px;
    /* Patch 7: the OW panel is a white sheet in light mode; --card is that
       white, and its dark mirror keeps the same layering. */
    background: var(--card);
    border-radius: var(--r-panel);
    box-shadow: var(--lift-raised);
    transition: width 180ms var(--ease-out);
  }
  .hist-wrap {
    min-height: 0;
    overflow: auto;
    display: grid;
    align-content: start;
  }
  .hist-on {
    background: var(--asst-input);
    color: var(--asst-think-head);
  }
  .assistant.dragging {
    transition: none;
  }
  /* collapsed rail: only the wand, the busy dot and the expand button;
     the chat stays mounted (display:none) so nothing restarts */
  .assistant.railed {
    padding: 10px 6px;
    grid-template-rows: auto;
  }
  .assistant.railed .sub,
  .assistant.railed .hist-wrap,
  .assistant.railed :global(.chat),
  .assistant.railed .ahead-title,
  .assistant.railed .hide-railed {
    display: none;
  }
  .assistant.railed .ahead {
    flex-direction: column;
    align-items: center;
    gap: 8px;
  }
  .assistant.railed .ahead strong {
    flex-direction: column;
    margin-right: 0;
  }
  .rail-busy {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--primary);
    animation: rail-pulse 1.2s ease-in-out infinite;
  }
  @keyframes rail-pulse {
    50% {
      opacity: 0.25;
    }
  }
  .assistant.docked {
    right: 0;
    top: 0;
    bottom: 0;
    border-radius: 0;
    box-shadow: -1px 0 0 var(--rope-strong);
  }
  .assistant.mobile {
    inset: 0;
    max-width: none;
    border-radius: 0;
    padding: max(10px, env(safe-area-inset-top)) max(12px, env(safe-area-inset-right)) max(10px, env(safe-area-inset-bottom))
      max(12px, env(safe-area-inset-left));
  }
  .grip {
    position: absolute;
    left: -4px;
    top: 0;
    bottom: 0;
    width: 8px;
    cursor: col-resize;
  }
  .grip:focus-visible {
    outline: 2px solid var(--primary);
  }
  .ahead {
    display: flex;
    align-items: center;
    gap: 3px;
  }
  .ahead strong {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin-right: auto;
    font-size: 13.5px;
  }
  .sub {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    align-items: center;
    padding-bottom: 5px;
    border-bottom: 1px solid var(--rope);
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    padding: 1px 4px 1px 8px;
    border-radius: 999px;
    font-size: 12px;
    background: var(--signal-wash);
    color: var(--signal-text);
  }
  .chip button {
    border: 0;
    background: none;
    color: inherit;
    cursor: pointer;
    display: inline-flex;
  }
  .warn {
    color: var(--signal-text);
  }
</style>
