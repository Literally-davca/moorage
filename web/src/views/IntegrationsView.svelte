<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type IntegrationSummary, type StatusPage } from '../lib/api';
  import Icon from '../lib/Icon.svelte';
  import Select from '../lib/Select.svelte';
  import MultiSelect from '../lib/MultiSelect.svelte';
  import SkeletonRows from '../lib/SkeletonRows.svelte';

  type SectionId = 'hosts' | 'stacks' | 'checks' | 'updates' | 'metrics';
  type LayoutMode = 'list' | 'grid' | 'compact';
  type OutputTab = 'homepage' | 'ha' | 'json' | 'badge';

  const sectionLabels: Record<SectionId, string> = {
    hosts: 'Hosts',
    stacks: 'Stacks',
    checks: 'Checks',
    updates: 'Updates',
    metrics: 'Metrics',
  };

  let loading = $state(true);
  let error = $state('');
  let summary = $state<IntegrationSummary | null>(null);
  let statusPages = $state<StatusPage[]>([]);
  let tokenConfigured = $state(false);
  let freshToken = $state('');
  let tokenBusy = $state(false);
  let copiedKey = $state('');

  // Builder state
  let sections = $state<Array<{ id: SectionId; enabled: boolean }>>([
    { id: 'hosts', enabled: true },
    { id: 'stacks', enabled: true },
    { id: 'checks', enabled: true },
    { id: 'updates', enabled: true },
    { id: 'metrics', enabled: false },
  ]);
  let pickedStacks = $state<string[]>([]);
  let layout = $state<LayoutMode>('grid');
  let baseUrl = $state(typeof location !== 'undefined' ? location.origin : 'https://moorage.example.com');
  let outputTab = $state<OutputTab>('homepage');

  async function load() {
    loading = true;
    error = '';
    try {
      const [wt, sum, pages] = await Promise.all([
        api.widgetTokenStatus(),
        api.integrationSummary(),
        api.statusPages().catch(() => [] as StatusPage[]),
      ]);
      tokenConfigured = wt.configured;
      summary = sum;
      statusPages = pages.filter((p) => p.published);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }
  $effect(() => {
    untrack(() => void load());
  });

  async function rotateToken() {
    tokenBusy = true;
    error = '';
    try {
      const r = await api.generateWidgetToken();
      tokenConfigured = r.configured;
      freshToken = r.token;
    } catch (e) {
      error = (e as Error).message;
    } finally {
      tokenBusy = false;
    }
  }

  async function revokeToken() {
    tokenBusy = true;
    error = '';
    try {
      await api.revokeWidgetToken();
      tokenConfigured = false;
      freshToken = '';
    } catch (e) {
      error = (e as Error).message;
    } finally {
      tokenBusy = false;
    }
  }

  function moveSection(index: number, delta: -1 | 1) {
    const next = index + delta;
    if (next < 0 || next >= sections.length) return;
    const copy = [...sections];
    const [item] = copy.splice(index, 1);
    copy.splice(next, 0, item);
    sections = copy;
  }

  function toggleSection(id: SectionId) {
    sections = sections.map((s) => (s.id === id ? { ...s, enabled: !s.enabled } : s));
  }

  const cleanBase = $derived(baseUrl.trim().replace(/\/+$/, '') || 'https://moorage.example.com');
  const activeSections = $derived(sections.filter((s) => s.enabled).map((s) => s.id));
  const stackChoices = $derived(
    (summary?.stacks ?? []).map((st) => ({
      value: `${st.hostId}/${st.name}`,
      label: st.name,
      meta: st.hostName,
    })),
  );
  const filteredStacks = $derived.by(() => {
    const all = summary?.stacks ?? [];
    if (!pickedStacks.length) return all;
    const set = new Set(pickedStacks);
    return all.filter((st) => set.has(`${st.hostId}/${st.name}`));
  });
  const filteredChecks = $derived.by(() => {
    const all = summary?.checks ?? [];
    if (!pickedStacks.length) return all;
    const set = new Set(pickedStacks);
    return all.filter((c) => !c.stack || set.has(`${c.hostId ?? 'local'}/${c.stack}`));
  });

  function sanitizeHaId(raw: string): string {
    return (
      raw
        .trim()
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '_')
        .replace(/^_+|_+$/g, '') || 'unknown'
    );
  }

  const homepageYaml = $derived.by(() => {
    const mappings: Array<{ field: string; label: string }> = [];
    for (const sec of activeSections) {
      if (sec === 'hosts') mappings.push({ field: 'summary.hostsOnline', label: 'Hosts online' });
      if (sec === 'stacks') {
        mappings.push({ field: 'summary.stacksRunning', label: 'Running' });
        mappings.push({ field: 'summary.stacksTotal', label: 'Stacks' });
      }
      if (sec === 'checks') mappings.push({ field: 'summary.checksDown', label: 'Checks down' });
      if (sec === 'updates') mappings.push({ field: 'summary.updatesAvailable', label: 'Updates' });
      if (sec === 'metrics') {
        mappings.push({ field: 'metrics.avgCpuPercent', label: 'Avg CPU %' });
        mappings.push({ field: 'metrics.avgRamPercent', label: 'Avg RAM %' });
      }
    }
    const lines = [
      `- Moorage:`,
      `    href: ${cleanBase}`,
      `    description: Docker Compose stacks (${layout})`,
      `    widget:`,
      `      type: customapi`,
      `      url: "${cleanBase}/api/integrations/summary"`,
      `      headers:`,
      `        Authorization: "Bearer ${freshToken || 'YOUR_WIDGET_TOKEN'}"`,
      `      mappings:`,
    ];
    for (const m of mappings.slice(0, 4)) {
      lines.push(`        - field: ${m.field}`);
      lines.push(`          label: ${m.label}`);
    }
    return lines.join('\n');
  });

  const haYaml = $derived.by(() => {
    const entities: string[] = [];
    const hosts = summary?.hosts ?? [];
    const stacks = filteredStacks.slice(0, 12);
    const checks = filteredChecks.slice(0, 12);
    for (const sec of activeSections) {
      if (sec === 'hosts') {
        for (const h of hosts) entities.push(`  - entity: binary_sensor.moorage_${sanitizeHaId(h.id)}_online\n    name: "${h.name} Online"`);
      }
      if (sec === 'stacks') {
        for (const s of stacks) {
          const base = `moorage_${sanitizeHaId(s.hostId)}_${sanitizeHaId(s.name)}`;
          entities.push(`  - entity: sensor.${base}_status\n    name: "${s.name} (${s.hostName})"`);
        }
      }
      if (sec === 'checks') {
        for (const c of checks) entities.push(`  - entity: binary_sensor.moorage_check_${c.id}\n    name: "${c.name}"`);
      }
      if (sec === 'updates') {
        for (const h of hosts) entities.push(`  - entity: sensor.moorage_${sanitizeHaId(h.id)}_updates\n    name: "${h.name} Updates"`);
      }
      if (sec === 'metrics') {
        for (const h of hosts) {
          const hid = sanitizeHaId(h.id);
          entities.push(`  - entity: sensor.moorage_${hid}_cpu\n    name: "${h.name} CPU %"`);
          entities.push(`  - entity: sensor.moorage_${hid}_ram\n    name: "${h.name} RAM %"`);
        }
      }
    }
    if (!entities.length) entities.push('  - entity: sensor.moorage_local_stacks_running');
    const cardType = layout === 'compact' ? 'glance' : 'entities';
    return [`type: ${cardType}`, `title: Moorage`, `entities:`, ...entities].join('\n');
  });

  const jsonSnippet = $derived(
    `curl -sS -H "Authorization: Bearer ${freshToken || 'YOUR_WIDGET_TOKEN'}" "${cleanBase}/api/integrations/summary"`,
  );

  const badgeSnippets = $derived.by(() => {
    if (!statusPages.length) return '';
    return statusPages
      .map((p) => {
        const badgeUrl = p.domain ? `https://${p.domain}/badge.svg` : `${cleanBase}/status/${p.slug}/badge.svg`;
        const pageUrl = p.domain ? `https://${p.domain}/` : `${cleanBase}/status/${p.slug}`;
        return `# ${p.title}\n[![${p.title}](${badgeUrl})](${pageUrl})\n<img src="${badgeUrl}" alt="${p.title} status" />`;
      })
      .join('\n\n');
  });

  async function copyText(key: string, text: string) {
    try {
      await navigator.clipboard.writeText(text);
      copiedKey = key;
      setTimeout(() => (copiedKey = ''), 1500);
    } catch {
      /* ignore */
    }
  }
</script>

<div class="page">
  <section class="card card-pad stack-col">
    <div class="head-row">
      <div>
        <h1 class="title">Integrations &amp; Widgets</h1>
        <p class="meta">
          Narrow Widget tokens read only <span class="mono">GET /api/integrations/summary</span> without granting access to compose files, <span class="mono">.env</span> or mutations. No iframe embeds.
        </p>
      </div>
    </div>

    {#if error}<p class="error-text" role="alert">{error}</p>{/if}

    <div class="token-row">
      <div class="token-status">
        <Icon name="key" />
        <span>
          Widget token:
          {#if tokenConfigured}
            <strong class="ok-txt">active</strong>
          {:else}
            <span class="meta">not generated</span>
          {/if}
        </span>
      </div>
      <div class="btn-row">
        <button type="button" class="btn btn-primary" onclick={rotateToken} disabled={tokenBusy}>
          {tokenConfigured ? 'Rotate token' : 'Generate widget token'}
        </button>
        {#if tokenConfigured}
          <button type="button" class="btn btn-ghost btn-danger" onclick={revokeToken} disabled={tokenBusy}>Revoke</button>
        {/if}
      </div>
    </div>

    {#if freshToken}
      <div class="secret-box" role="status">
        <div class="head-row">
          <strong>New widget token (shown once — copy it now)</strong>
          <button type="button" class="btn btn-sm" onclick={() => copyText('token', freshToken)}>
            <Icon name="copy" /> {copiedKey === 'token' ? 'Copied' : 'Copy'}
          </button>
        </div>
        <code class="mono tok">{freshToken}</code>
      </div>
    {/if}
  </section>

  {#if loading}
    <section class="card card-pad"><SkeletonRows rows={5} /></section>
  {:else if summary}
    <section class="card card-pad builder">
      <h2 class="section-title">Widget Builder</h2>
      <div class="controls">
        <div class="ctrl">
          <span class="label">Sections &amp; order</span>
          <ul class="sec-list">
            {#each sections as sec, idx (sec.id)}
              <li class="sec-item">
                <label class="chk">
                  <input type="checkbox" checked={sec.enabled} onchange={() => toggleSection(sec.id)} />
                  <span>{sectionLabels[sec.id]}</span>
                </label>
                <span class="ord-btns">
                  <button type="button" class="btn btn-sm btn-ghost" aria-label="Move {sectionLabels[sec.id]} up" disabled={idx === 0} onclick={() => moveSection(idx, -1)}>
                    <Icon name="arrowUp" />
                  </button>
                  <button type="button" class="btn btn-sm btn-ghost" aria-label="Move {sectionLabels[sec.id]} down" disabled={idx === sections.length - 1} onclick={() => moveSection(idx, 1)}>
                    <Icon name="arrowDown" />
                  </button>
                </span>
              </li>
            {/each}
          </ul>
        </div>

        <div class="ctrl">
          <span class="label">Stacks filter <span class="meta">(empty = all)</span></span>
          <MultiSelect
            label="Filter stacks"
            items={stackChoices}
            bind:selected={pickedStacks}
            placeholder="All stacks"
          />

          <span class="label" style="margin-top:8px">Layout</span>
          <Select
            label="Widget layout"
            bind:value={layout}
            items={[
              { value: 'grid', label: 'Grid' },
              { value: 'list', label: 'List' },
              { value: 'compact', label: 'Compact numbers' },
            ]}
          />

          <label class="field-col" style="margin-top:8px">
            <span class="label">Moorage base URL</span>
            <input class="field mono" bind:value={baseUrl} spellcheck="false" />
          </label>
        </div>
      </div>

      <div class="preview-wrap">
        <span class="label">Live preview ({layout})</span>
        <div class="preview card-inset" class:is-compact={layout === 'compact'} class:is-grid={layout === 'grid'}>
          {#if activeSections.length === 0}
            <p class="meta">Select at least one section above.</p>
          {:else if layout === 'compact'}
            <div class="compact-row">
              {#if activeSections.includes('hosts')}<div class="kpi"><span class="meta">Hosts</span><strong>{summary.summary.hostsOnline}/{summary.summary.hostsTotal}</strong></div>{/if}
              {#if activeSections.includes('stacks')}<div class="kpi"><span class="meta">Stacks</span><strong>{summary.summary.stacksRunning}/{summary.summary.stacksTotal}</strong></div>{/if}
              {#if activeSections.includes('checks')}<div class="kpi"><span class="meta">Checks up</span><strong>{summary.summary.checksUp}/{summary.summary.checksTotal}</strong></div>{/if}
              {#if activeSections.includes('updates')}<div class="kpi"><span class="meta">Updates</span><strong>{summary.summary.updatesAvailable}</strong></div>{/if}
              {#if activeSections.includes('metrics')}<div class="kpi"><span class="meta">Avg CPU / RAM</span><strong>{summary.metrics.avgCpuPercent}% · {summary.metrics.avgRamPercent}%</strong></div>{/if}
            </div>
          {:else}
            <div class="pv-sections" class:pv-grid={layout === 'grid'}>
              {#each activeSections as sec (sec)}
                <div class="pv-box">
                  <strong class="pv-title">{sectionLabels[sec]}</strong>
                  {#if sec === 'hosts'}
                    <ul class="pv-ul">
                      {#each summary.hosts as h (h.id)}
                        <li><span>{h.name}</span><span class="mono meta">{h.online ? 'online' : 'offline'} · {h.runningStacks} stacks</span></li>
                      {/each}
                    </ul>
                  {:else if sec === 'stacks'}
                    <ul class="pv-ul">
                      {#each filteredStacks.slice(0, 6) as st (st.hostId + '/' + st.name)}
                        <li><span>{st.name}</span><span class="mono meta">{st.state}{st.updateAvailable ? ' · update' : ''}</span></li>
                      {/each}
                    </ul>
                  {:else if sec === 'checks'}
                    <ul class="pv-ul">
                      {#each filteredChecks.slice(0, 6) as ch (ch.id)}
                        <li><span>{ch.name}</span><span class="mono meta">{ch.status}</span></li>
                      {/each}
                    </ul>
                  {:else if sec === 'updates'}
                    <p class="mono">{summary.summary.updatesAvailable} pending image update(s)</p>
                  {:else if sec === 'metrics'}
                    <p class="mono">CPU {summary.metrics.avgCpuPercent}% · RAM {summary.metrics.avgRamPercent}% · Max disk {summary.metrics.maxDiskPercent}%</p>
                  {/if}
                </div>
              {/each}
            </div>
          {/if}
        </div>
      </div>

      <div class="tabs-bar" role="tablist" aria-label="Widget configuration output">
        <button type="button" role="tab" aria-selected={outputTab === 'homepage'} class:on={outputTab === 'homepage'} onclick={() => (outputTab = 'homepage')}>Homepage YAML</button>
        <button type="button" role="tab" aria-selected={outputTab === 'ha'} class:on={outputTab === 'ha'} onclick={() => (outputTab = 'ha')}>Home Assistant YAML</button>
        <button type="button" role="tab" aria-selected={outputTab === 'json'} class:on={outputTab === 'json'} onclick={() => (outputTab = 'json')}>JSON URL</button>
        <button type="button" role="tab" aria-selected={outputTab === 'badge'} class:on={outputTab === 'badge'} onclick={() => (outputTab = 'badge')}>Status SVG badge</button>
      </div>

      {#if outputTab === 'homepage'}
        <div class="code-box">
          <div class="head-row">
            <span class="meta">Paste into Homepage <span class="mono">services.yaml</span></span>
            <button type="button" class="btn btn-sm" onclick={() => copyText('hp', homepageYaml)}><Icon name="copy" /> {copiedKey === 'hp' ? 'Copied' : 'Copy'}</button>
          </div>
          <pre class="mono code">{homepageYaml}</pre>
        </div>
      {:else if outputTab === 'ha'}
        <div class="code-box">
          <div class="head-row">
            <span class="meta">Home Assistant Lovelace card (uses entities published by the Home Assistant MQTT add-on)</span>
            <button type="button" class="btn btn-sm" onclick={() => copyText('ha', haYaml)}><Icon name="copy" /> {copiedKey === 'ha' ? 'Copied' : 'Copy'}</button>
          </div>
          <pre class="mono code">{haYaml}</pre>
        </div>
      {:else if outputTab === 'json'}
        <div class="code-box">
          <div class="head-row">
            <span class="meta">Authenticated with <span class="mono">Authorization: Bearer &lt;widget-token&gt;</span></span>
            <button type="button" class="btn btn-sm" onclick={() => copyText('json', jsonSnippet)}><Icon name="copy" /> {copiedKey === 'json' ? 'Copied' : 'Copy'}</button>
          </div>
          <pre class="mono code">{jsonSnippet}</pre>
        </div>
      {:else}
        <div class="code-box">
          {#if statusPages.length === 0}
            <p class="meta">No published status pages yet. Publish a status page under Monitoring → Status pages to expose its <span class="mono">/status/&lt;slug&gt;/badge.svg</span> SVG badge.</p>
          {:else}
            <div class="head-row">
              <span class="meta">SVG badges work only for published status pages (no token in URL)</span>
              <button type="button" class="btn btn-sm" onclick={() => copyText('badge', badgeSnippets)}><Icon name="copy" /> {copiedKey === 'badge' ? 'Copied' : 'Copy'}</button>
            </div>
            <pre class="mono code">{badgeSnippets}</pre>
          {/if}
        </div>
      {/if}
    </section>
  {/if}
</div>

<style>
  .page {
    display: grid;
    gap: 14px;
    max-width: 960px;
  }
  .stack-col,
  .builder {
    display: grid;
    gap: 14px;
  }
  .title {
    font-size: 20px;
    font-weight: 600;
  }
  .section-title {
    font-size: 16px;
    font-weight: 600;
  }
  .head-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
  }
  .token-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    flex-wrap: wrap;
    gap: 10px;
  }
  .token-status,
  .btn-row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .ok-txt {
    color: var(--afloat-text);
  }
  .secret-box {
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--info-wash);
    box-shadow: inset 0 0 0 1px var(--info);
    display: grid;
    gap: 6px;
  }
  .tok {
    user-select: all;
    overflow-wrap: anywhere;
  }
  .controls {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
    gap: 16px;
    align-items: start;
  }
  .ctrl,
  .field-col {
    display: grid;
    gap: 6px;
  }
  .sec-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 4px;
  }
  .sec-item {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 4px 8px;
    border-radius: var(--r-sm);
    background: var(--well);
  }
  .chk {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    cursor: pointer;
  }
  .ord-btns {
    display: inline-flex;
    gap: 2px;
  }
  .preview {
    padding: 12px;
    border-radius: var(--r-md);
  }
  .compact-row {
    display: flex;
    flex-wrap: wrap;
    gap: 16px;
  }
  .kpi {
    display: grid;
    gap: 2px;
  }
  .pv-sections {
    display: grid;
    gap: 10px;
  }
  .pv-sections.pv-grid {
    grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  }
  .pv-box {
    padding: 10px;
    border-radius: var(--r-sm);
    background: var(--pier);
    display: grid;
    gap: 6px;
  }
  .pv-ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 4px;
    font-size: 12px;
  }
  .pv-ul li {
    display: flex;
    justify-content: space-between;
    gap: 8px;
  }
  .tabs-bar {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    border-bottom: 1px solid var(--rope);
    padding-bottom: 6px;
  }
  .tabs-bar button {
    border: 0;
    background: transparent;
    color: var(--mist);
    font: 500 13px var(--font);
    padding: 5px 10px;
    border-radius: var(--r-sm);
    cursor: pointer;
  }
  .tabs-bar button.on {
    background: var(--pier-raised);
    color: var(--foam);
  }
  .code-box {
    display: grid;
    gap: 6px;
  }
  .code {
    margin: 0;
    padding: 12px;
    border-radius: var(--r-md);
    background: var(--well);
    font-size: 12px;
    overflow: auto;
    line-height: 1.5;
  }
</style>
