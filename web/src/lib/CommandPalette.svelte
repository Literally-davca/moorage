<script lang="ts">
  import { untrack } from 'svelte';
  import { chat as assistantChat, open as openAssistant } from './assistantStore.svelte';
  import { api, type Check, type SisterLinks, type StackSummary } from './api';
  import { app, isAdmin, link, setHost, stackLabel } from './state.svelte';
  import { CONFIGURABLE_ADDONS, addonSettingsHref } from './addonSettings';
  import Icon, { type IconName } from './Icon.svelte';
  import { t, type MessageKey } from './i18n/index.svelte';

  let { open = $bindable(false) }: { open: boolean } = $props();

  interface PaletteItem {
    id: string;
    group: 'Stack' | 'Service' | 'Host' | 'Check' | 'Page';
    title: string;
    sub?: string;
    icon: IconName;
    dot?: string;
    run: () => void;
  }

  const groupLabel: Record<PaletteItem['group'], MessageKey> = {
    Stack: 'palette.groupStack',
    Service: 'palette.groupService',
    Host: 'palette.groupHost',
    Check: 'palette.groupCheck',
    Page: 'palette.groupPage',
  };

  let query = $state('');
  let cursor = $state(0);
  let inputEl = $state<HTMLInputElement | null>(null);
  let allStacks = $state<{ hostId: string; hostName: string; stack: StackSummary }[]>([]);
  let checks = $state<Check[]>([]);
  let sister = $state<SisterLinks | null>(null);
  let loading = $state(false);

  async function loadAll() {
    loading = true;
    const hosts = app.hosts.filter((h) => h.connected);
    const [stackLists, checkList, sisterRes] = await Promise.all([
      Promise.all(
        hosts.map(async (h) => {
          try {
            const r = await api.stacks(h.id);
            return r.stacks.map((stack) => ({ hostId: h.id, hostName: h.name, stack }));
          } catch {
            return [];
          }
        }),
      ),
      api.checks().catch(() => [] as Check[]),
      api.sisterLinks().catch(() => null),
    ]);
    allStacks = stackLists.flat();
    checks = checkList;
    sister = sisterRes;
    loading = false;
  }

  // only `open` may re-run this: loadAll reads app.hosts, which refreshes in the
  // background, and a re-run would clear what the user is typing
  $effect(() => {
    if (!open) return;
    untrack(() => {
      query = '';
      cursor = 0;
      void loadAll();
      queueMicrotask(() => inputEl?.focus());
    });
  });

  function onGlobalKey(e: KeyboardEvent) {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      open = !open;
    } else if (open && e.key === 'Escape') {
      e.preventDefault();
      open = false;
    }
  }

  const pageItems = $derived<PaletteItem[]>([
    { id: 'pg:home', group: 'Page', title: t('nav.home'), sub: t('palette.pageHomeSub'), icon: 'anchor', run: () => { location.hash = link(''); } },
    ...(assistantChat.info?.enabled && assistantChat.info?.configured
      ? [{ id: 'pg:ask', group: 'Page' as const, title: t('palette.pageAsk'), sub: t('palette.pageAskSub'), icon: 'wand' as const, run: () => openAssistant() }]
      : []),
    { id: 'pg:logs', group: 'Page', title: t('nav.logs'), sub: t('palette.pageLogsSub'), icon: 'logs', run: () => { location.hash = link('logs'); } },
    { id: 'pg:checks', group: 'Page', title: t('palette.pageChecks'), sub: t('palette.pageChecksSub'), icon: 'pulse', run: () => { location.hash = '#/monitoring/checks'; } },
    { id: 'pg:status', group: 'Page', title: t('palette.pageStatusPages'), sub: t('palette.pageStatusPagesSub'), icon: 'world', run: () => { location.hash = '#/monitoring/status-pages'; } },
    { id: 'pg:maint', group: 'Page', title: t('palette.pageMaintenance'), sub: t('palette.pageMaintenanceSub'), icon: 'tool', run: () => { location.hash = '#/monitoring/maintenance'; } },
    { id: 'pg:tpl', group: 'Page', title: t('palette.pageTemplates'), sub: t('palette.pageTemplatesSub'), icon: 'template', run: () => { location.hash = link('templates'); } },
    { id: 'pg:deps', group: 'Page', title: t('nav.dependencies'), sub: t('palette.pageDepsSub'), icon: 'hierarchy', run: () => { location.hash = link('deps'); } },
    { id: 'pg:upd', group: 'Page', title: t('nav.imageUpdates'), sub: t('palette.pageUpdatesSub'), icon: 'cloudDown', run: () => { location.hash = '#/updates'; } },
    { id: 'pg:hosts', group: 'Page', title: t('palette.pageSettingsHosts'), sub: t('palette.pageSettingsHostsSub'), icon: 'server', run: () => { location.hash = '#/settings/hosts'; } },
    ...(isAdmin()
      ? [
          { id: 'pg:gen', group: 'Page' as const, title: t('palette.pageSettingsGeneral'), sub: t('palette.pageSettingsGeneralSub'), icon: 'settings' as const, run: () => { location.hash = '#/settings/general'; } },
          { id: 'pg:bk', group: 'Page' as const, title: t('palette.pageSettingsBackups'), sub: t('palette.pageSettingsBackupsSub'), icon: 'download' as const, run: () => { location.hash = '#/settings/backups'; } },
          { id: 'pg:sv', group: 'Page' as const, title: t('palette.pageSettingsSharedVars'), sub: t('palette.pageSettingsSharedVarsSub'), icon: 'key' as const, run: () => { location.hash = '#/settings/shared-vars'; } },
          { id: 'pg:conn', group: 'Page' as const, title: t('palette.pageSettingsConnections'), sub: t('palette.pageSettingsConnectionsSub'), icon: 'link' as const, run: () => { location.hash = '#/settings/connections'; } },
          { id: 'pg:notif', group: 'Page' as const, title: t('palette.pageSettingsNotifications'), sub: t('palette.pageSettingsNotificationsSub'), icon: 'bell' as const, run: () => { location.hash = '#/settings/notifications'; } },
          { id: 'pg:audit', group: 'Page' as const, title: t('palette.pageSettingsAudit'), sub: t('palette.pageSettingsAuditSub'), icon: 'clipboardList' as const, run: () => { location.hash = '#/settings/audit'; } },
          { id: 'pg:users', group: 'Page' as const, title: t('palette.pageSettingsUsers'), sub: t('palette.pageSettingsUsersSub'), icon: 'users' as const, run: () => { location.hash = '#/settings/users'; } },
          { id: 'pg:tsrc', group: 'Page' as const, title: t('palette.pageSettingsTemplateSources'), sub: t('palette.pageSettingsTemplateSourcesSub'), icon: 'template' as const, run: () => { location.hash = '#/settings/templates'; } },
          { id: 'pg:addons', group: 'Page' as const, title: t('palette.pageSettingsAddons'), sub: t('palette.pageSettingsAddonsSub'), icon: 'plug' as const, run: () => { location.hash = '#/settings/addons'; } },
          ...CONFIGURABLE_ADDONS.map((m) => ({
            id: `pg:addon:${m.id}`,
            group: 'Page' as const,
            title: t('palette.pageSettingsAddon', { label: m.label }),
            sub: m.summary,
            icon: m.icon,
            run: () => {
              location.hash = addonSettingsHref(m.id);
            },
          })),
          { id: 'pg:integ', group: 'Page' as const, title: t('palette.pageSettingsIntegrations'), sub: t('palette.pageSettingsIntegrationsSub'), icon: 'puzzle' as const, run: () => { location.hash = '#/settings/integrations'; } },
          { id: 'pg:import', group: 'Page' as const, title: t('palette.pageSettingsImport'), sub: t('palette.pageSettingsImportSub'), icon: 'swap' as const, run: () => { location.hash = '#/settings/import'; } },
        ]
      : []),
    { id: 'pg:acc', group: 'Page', title: t('nav.account'), sub: t('palette.pageAccountSub'), icon: 'userCircle', run: () => { location.hash = '#/account'; } },
    { id: 'pg:help', group: 'Page', title: t('nav.help'), sub: t('palette.pageHelpSub'), icon: 'help', run: () => { location.hash = '#/help'; } },
  ]);

  const allItems = $derived.by<PaletteItem[]>(() => {
    const items: PaletteItem[] = [];
    for (const { hostId, hostName, stack } of allStacks) {
      const disp = stackLabel(hostId, stack.name, stack.displayName);
      items.push({
        id: `st:${hostId}/${stack.name}`,
        group: 'Stack',
        title: disp,
        sub: [hostName, stack.coolifyProject, t('palette.running', { running: stack.running, total: stack.total }), disp !== stack.name ? stack.name : ''].filter(Boolean).join(' · '),
        icon: 'server',
        dot: stack.status,
        run: () => {
          location.hash = `#/h/${encodeURIComponent(hostId)}/stacks/${encodeURIComponent(stack.name)}`;
        },
      });
      for (const u of stack.urls ?? []) {
        items.push({
          id: `url:${hostId}/${stack.name}:${u}`,
          group: 'Service',
          title: u.replace(/^https?:\/\//, '').replace(/\/+$/, ''),
          sub: `${disp} (${hostName})`,
          icon: 'external',
          dot: stack.status,
          run: () => {
            window.open(u, '_blank', 'noopener,noreferrer');
          },
        });
      }
      for (const a of stack.altUrls ?? []) {
        items.push({
          id: `url:${hostId}/${stack.name}:${a.url}`,
          group: 'Service',
          title: a.url.replace(/^https?:\/\//, '').replace(/\/+$/, ''),
          sub: t('palette.via', { stack: disp, host: hostName, label: a.label }),
          icon: 'external',
          dot: stack.status,
          run: () => {
            window.open(a.url, '_blank', 'noopener,noreferrer');
          },
        });
      }
    }
    for (const h of app.hosts) {
      items.push({
        id: `host:${h.id}`,
        group: 'Host',
        title: h.name,
        sub: h.kind === 'local' ? t('palette.hub') : h.connected ? t('palette.agentOnline') : t('palette.agentOffline'),
        icon: 'server',
        dot: h.connected ? 'up' : 'offline',
        run: () => setHost(h.id),
      });
    }
    for (const c of checks) {
      items.push({
        id: `chk:${c.id}`,
        group: 'Check',
        title: c.name,
        sub: c.stack ? `${c.stack} · ${c.kind}` : c.kind,
        icon: 'pulse',
        dot: c.state.status,
        run: () => {
          location.hash = `#/checks/${c.id}`;
        },
      });
    }
    if (sister?.grafanaUrl) {
      items.push({
        id: 'sis:grafana',
        group: 'Service',
        title: t('palette.openGrafana'),
        sub: sister.grafanaUrl,
        icon: 'external',
        run: () => window.open(sister!.grafanaUrl, '_blank', 'noopener,noreferrer'),
      });
    }
    if (sister?.beszelUrl) {
      items.push({
        id: 'sis:beszel',
        group: 'Service',
        title: t('palette.openBeszel'),
        sub: sister.beszelUrl,
        icon: 'external',
        run: () => window.open(sister!.beszelUrl, '_blank', 'noopener,noreferrer'),
      });
    }
    for (const lk of sister?.links ?? []) {
      items.push({
        id: `sis:${lk.label}:${lk.url}`,
        group: 'Service',
        title: lk.label,
        sub: lk.url,
        icon: 'external',
        run: () => window.open(lk.url, '_blank', 'noopener,noreferrer'),
      });
    }
    items.push(...pageItems);
    return items;
  });

  const results = $derived.by(() => {
    const q = query.trim().toLowerCase();
    if (!q) return allItems.slice(0, 12);
    return allItems
      .filter((it) => it.title.toLowerCase().includes(q) || it.sub?.toLowerCase().includes(q) || it.group.toLowerCase().includes(q))
      .slice(0, 18);
  });

  $effect(() => {
    void results.length;
    if (cursor >= results.length) cursor = Math.max(0, results.length - 1);
  });

  function pick(it: PaletteItem) {
    open = false;
    it.run();
  }

  function onInputKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (results.length) cursor = (cursor + 1) % results.length;
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (results.length) cursor = (cursor - 1 + results.length) % results.length;
    } else if (e.key === 'Enter' && results[cursor]) {
      e.preventDefault();
      pick(results[cursor]);
    }
  }
</script>

<svelte:window onkeydown={onGlobalKey} />

{#if open}
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="pal-backdrop" onclick={() => (open = false)} onkeydown={(e) => e.key === 'Escape' && (open = false)}>
    <div
      class="card pal-box"
      role="dialog"
      aria-modal="true"
      aria-label={t('nav.quickSearch')}
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={onInputKey}
    >
      <div class="pal-input">
        <Icon name="search" />
        <input
          bind:this={inputEl}
          bind:value={query}
          placeholder={t('palette.placeholder')}
          spellcheck="false"
          autocomplete="off"
        />
        {#if loading}<span class="skeleton" style="width:48px;height:12px;flex:none" aria-busy="true" aria-label={t('common.loading')}></span>{/if}
        <kbd class="kbd">Esc</kbd>
      </div>
      <div class="pal-list" role="listbox">
        {#if results.length === 0}
          <p class="meta pal-empty">{t('palette.nothingMatches', { query })}</p>
        {:else}
          {#each results as it, i (it.id)}
            <button
              type="button"
              class="pal-item"
              class:active={i === cursor}
              role="option"
              aria-selected={i === cursor}
              onmouseenter={() => (cursor = i)}
              onclick={() => pick(it)}
            >
              {#if it.dot}
                <span class="dot {it.dot}"></span>
              {:else}
                <Icon name={it.icon} />
              {/if}
              <span class="pal-main">
                <span class="pal-title">{it.title}</span>
                {#if it.sub}<span class="meta pal-sub">{it.sub}</span>{/if}
              </span>
              <span class="badge">{t(groupLabel[it.group])}</span>
            </button>
          {/each}
        {/if}
      </div>
    </div>
  </div>
{/if}

<style>
  .pal-backdrop {
    position: fixed;
    inset: 0;
    background: var(--scrim);
    display: grid;
    place-items: start center;
    padding: 10vh 16px 16px;
    z-index: 90;
    animation: m23-fade 120ms var(--ease-out);
  }
  .pal-box {
    width: min(620px, 100%);
    overflow: hidden;
    border-radius: var(--r-panel);
    background: var(--pier-raised);
    box-shadow: var(--lift-raised);
    animation: pal-pop 180ms var(--ease-out);
  }
  @keyframes pal-pop {
    from {
      opacity: 0;
      transform: translateY(-4px) scale(0.95);
    }
  }
  .pal-input {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 14px 18px;
    border-bottom: 1px solid var(--rope);
    color: var(--haze);
  }
  .pal-input input {
    flex: 1;
    min-width: 0;
    border: 0;
    background: transparent;
    color: var(--foam);
    font: 400 14px var(--font);
    outline: none;
  }
  .pal-input input::placeholder {
    color: var(--haze);
  }
  .kbd {
    font: 500 11px var(--mono);
    color: var(--haze);
    padding: 2px 6px;
    border-radius: 5px;
    background: var(--well);
    box-shadow: inset 0 0 0 1px var(--rope);
  }
  .pal-list {
    max-height: 55vh;
    overflow-y: auto;
    padding: 6px;
    display: grid;
    gap: 2px;
  }
  .pal-item {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    padding: 9px 12px;
    border: 0;
    border-radius: var(--r-md);
    background: transparent;
    color: var(--foam);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .pal-item.active {
    background: var(--primary-wash);
  }
  .pal-main {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: baseline;
    gap: 8px;
    flex-wrap: wrap;
  }
  .pal-title {
    font-weight: 500;
    font-size: 13px;
  }
  .pal-sub {
    font-size: 12px;
  }
  .pal-empty {
    padding: 12px;
  }
</style>
