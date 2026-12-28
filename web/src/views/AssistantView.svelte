<script lang="ts">
  import Icon from '../lib/Icon.svelte';
  import AssistantChat from '../lib/AssistantChat.svelte';
  import AssistantHistory from '../lib/AssistantHistory.svelte';
  import ModelPicker from '../lib/ModelPicker.svelte';
  import EffortPicker from '../lib/EffortPicker.svelte';
  import Segmented from '../lib/Segmented.svelte';
  import { chat, reset, loadStatus, loadCommands, backToPanel } from '../lib/assistantStore.svelte';
  import { api } from '../lib/api';
  import AssistantSettingsPanel from './AssistantSettingsPanel.svelte';
  import AssistantMemoryPanel from './AssistantMemoryPanel.svelte';
  import { t, locale, setLocale } from '../lib/i18n/index.svelte';

  // #/assistant: the same chat as the panel on a whole page, and the
  // assistant's own settings page (Patch 7): sections for history, providers,
  // permissions, memory, thinking & language and the user's commands —
  // instead of one long form buried under Settings → Add-ons. Provider,
  // permission and thinking sections are admin-only, like the settings API.

  $effect(() => {
    void loadStatus();
    void loadCommands();
  });

  type Section = 'history' | 'providers' | 'permissions' | 'memory' | 'thinking' | 'commands';
  let section = $state<Section>('history');
  const sections = $derived<{ id: Section; label: string; admin?: boolean }[]>([
    { id: 'history', label: t('assistant.history') },
    { id: 'providers', label: t('assistant.tabProviders'), admin: true },
    { id: 'permissions', label: t('assistant.tabPermissions'), admin: true },
    { id: 'memory', label: t('assistant.tabMemory') },
    { id: 'thinking', label: t('assistant.tabThinking'), admin: true },
    { id: 'commands', label: t('assistant.tabCommands') },
  ]);
  const visibleSections = $derived(sections.filter((s) => !s.admin || chat.info?.admin));

  let name = $state('');
  let text = $state('');
  let err = $state('');
  async function saveCmd() {
    err = '';
    try {
      chat.commands = (await api.saveAssistantCommand(name.trim().toLowerCase(), text)).commands;
      name = text = '';
    } catch (e) {
      err = (e as Error).message;
    }
  }
  async function delCmd(n: string) {
    try {
      await api.deleteAssistantCommand(n);
      chat.commands = chat.commands.filter((c) => c.name !== n);
    } catch (e) {
      err = (e as Error).message;
    }
  }
</script>

<section class="page">
  <header class="head">
    <h1><Icon name="wand" /> {t('assistant.title')}</h1>
    <ModelPicker />
    <EffortPicker />
    <button type="button" class="btn btn-ghost btn-sm" onclick={reset} disabled={chat.items.length === 0 && chat.chatId === null}>{t('assistant.newChat')}</button>
    <!-- Patch 9: opens the panel over the page the user came from;
         history.back() used to land on Settings with no panel. -->
    <button type="button" class="btn btn-ghost btn-sm" onclick={backToPanel}><Icon name="minimize" /> {t('assistant.backToPanel')}</button>
  </header>
  {#if chat.info && !chat.info.enabled}
    <p class="meta">The assistant add-on is off. An admin turns it on in <a href="#/settings/addon/assistant">Settings → Extensions → AI Assistant</a>.</p>
  {:else}
    <div class="card card-pad chatbox"><AssistantChat /></div>

    <nav class="tabs" aria-label={t('assistant.settings')}>
      {#each visibleSections as s (s.id)}
        <button type="button" class:cur={section === s.id} aria-current={section === s.id ? 'page' : undefined} onclick={() => (section = s.id)}>
          {s.label}
        </button>
      {/each}
    </nav>

    <div class="card card-pad panel">
      {#if section === 'history'}
        <h2><Icon name="history" /> {t('assistant.history')}</h2>
        <AssistantHistory />
      {:else if section === 'providers' && chat.info?.admin}
        <h2><Icon name="plug" /> {t('assistant.tabProviders')}</h2>
        <AssistantSettingsPanel section="providers" />
      {:else if section === 'permissions' && chat.info?.admin}
        <h2><Icon name="shield" /> {t('assistant.permissions')}</h2>
        <AssistantSettingsPanel section="permissions" />
      {:else if section === 'memory'}
        <h2><Icon name="brain" /> {t('assistant.memory')}</h2>
        <AssistantMemoryPanel />
      {:else if section === 'thinking' && chat.info?.admin}
        <h2><Icon name="brain" /> {t('assistant.tabThinking')}</h2>
        <AssistantSettingsPanel section="thinking" />
        <div class="row">
          <span>{t('assistant.language')}</span>
          <Segmented
            label={t('assistant.language')}
            value={locale()}
            options={[
              { value: 'en', label: 'English' },
              { value: 'cs', label: t('assistant.languageSoon'), disabled: true },
            ]}
            onchange={(v) => setLocale(v)}
          />
        </div>
      {:else if section === 'commands'}
        <h2>{t('assistant.tabCommands')} <span class="meta">({chat.commands.length} / 50) – run with /name</span></h2>
        <p class="meta">{t('assistant.commandsHint')}</p>
        {#each chat.commands as c (c.name)}
          <div class="cmd">
            <code>/{c.name}</code>
            <span class="meta grow">{c.text}</span>
            <button type="button" class="btn btn-ghost btn-sm" onclick={() => { name = c.name; text = c.text; }}>{t('assistant.memoryEdit')}</button>
            <button type="button" class="btn btn-ghost btn-sm" onclick={() => delCmd(c.name)} aria-label="Delete /{c.name}"><Icon name="trash" /></button>
          </div>
        {/each}
        <form class="cmd-form" onsubmit={(e) => { e.preventDefault(); void saveCmd(); }}>
          <input class="field" placeholder="name (e.g. disk)" bind:value={name} aria-label="Command name" maxlength="32" />
          <textarea class="field" rows="2" placeholder="Text, e.g. Is {'{host}'} running out of disk space?" bind:value={text} aria-label="Command text" maxlength="2000"></textarea>
          <button type="submit" class="btn btn-primary" disabled={!name.trim() || !text.trim()}>Save</button>
        </form>
        {#if err}<p class="error-text">{err}</p>{/if}
      {/if}
    </div>
  {/if}
</section>

<style>
  .page {
    display: grid;
    gap: 12px;
    max-width: 900px;
    margin: 0 auto;
    width: 100%;
  }
  .head {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .head h1 {
    display: inline-flex;
    gap: 8px;
    align-items: center;
    font-size: 20px;
    margin-right: auto;
  }
  .chatbox {
    height: calc(100vh - 220px);
    min-height: 420px;
    background: var(--card);
  }
  /* Section tabs (OW): quiet text tabs, the current one underlined blue. */
  .tabs {
    display: flex;
    gap: 2px;
    flex-wrap: wrap;
    border-bottom: 1px solid var(--rope);
  }
  .tabs button {
    appearance: none;
    border: 0;
    background: transparent;
    color: var(--mist);
    font: 500 13.5px var(--font);
    padding: 8px 12px;
    cursor: pointer;
    border-bottom: 2px solid transparent;
    margin-bottom: -1px;
    white-space: nowrap;
    transition: color 150ms var(--ease-out);
  }
  .tabs button:hover {
    color: var(--foam);
  }
  .tabs button.cur {
    color: var(--asst-think-head);
    border-bottom-color: var(--asst-think-head);
  }
  .tabs button:focus-visible {
    outline: 2px solid var(--buoy);
    outline-offset: -2px;
  }
  .panel {
    display: grid;
    gap: 10px;
    animation: panel-in 180ms ease-out;
  }
  .panel h2 {
    display: inline-flex;
    gap: 8px;
    align-items: center;
    font-size: 16px;
    margin: 0;
  }
  @keyframes panel-in {
    from {
      opacity: 0;
      transform: translateY(3px);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .panel {
      animation: none;
    }
    .tabs button {
      transition: none;
    }
  }
  .row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .cmd {
    display: flex;
    gap: 8px;
    align-items: center;
    margin-top: 6px;
  }
  .grow {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .cmd-form {
    display: grid;
    grid-template-columns: 160px 1fr auto;
    gap: 6px;
    margin-top: 8px;
    align-items: start;
  }
  @media (max-width: 640px) {
    .cmd-form {
      grid-template-columns: 1fr;
    }
  }
</style>
