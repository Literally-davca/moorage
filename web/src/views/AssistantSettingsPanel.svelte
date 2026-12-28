<script lang="ts">
  import { app } from '../lib/state.svelte';
  import { api, type AssistantModelInfo, type AssistantProvider, type AssistantProviderType, type AssistantSettings, type AssistantEffort } from '../lib/api';
  import Icon from '../lib/Icon.svelte';
  import Select from '../lib/Select.svelte';
  import Segmented from '../lib/Segmented.svelte';
  import ModelList from '../lib/ModelList.svelte';
  import { t } from '../lib/i18n/index.svelte';

  // Assistant settings (M18G, M19E): several providers with their own keys, models found
  // automatically (Ollama and OpenAI-compatible endpoints) or ticked (paid APIs), the
  // default pair, a connection test, the action and data levels and thinking (M19I).
  // Patch 7: provider cards with presets (OpenRouter primary) and segmented
  // switches instead of dropdowns wherever the whole scale fits; `section`
  // shows one part on the assistant page, 'all' is the add-on settings form.
  let { section = 'all' }: { section?: 'all' | 'providers' | 'permissions' | 'thinking' } = $props();
  const showProviders = $derived(section === 'all' || section === 'providers');
  const showPermissions = $derived(section === 'all' || section === 'permissions');
  const showThinking = $derived(section === 'all' || section === 'thinking');

  let s = $state<AssistantSettings | null>(null);
  let keys = $state<Record<string, string>>({});
  let clearKeys = $state<string[]>([]);
  let error = $state('');
  let saved = $state(false);
  let busy = $state(false);
  let found = $state<Record<string, { models: AssistantModelInfo[]; error?: string; at?: string; loading?: boolean; notChat?: string[] }>>({});
  let tests = $state<Record<string, { ok: boolean; text: string } | 'running'>>({});

  // Ollama containers already running on a connected host (image ollama/ollama with a
  // published port): offered as the endpoint. Read from the container lists, no network scan.
  let ollamaFound = $state<{ label: string; url: string }[]>([]);
  async function findOllama() {
    const out: { label: string; url: string }[] = [];
    for (const h of app.hosts.filter((x) => x.connected)) {
      try {
        for (const c of await api.containers(h.id)) {
          if (!/(^|\/)ollama\/ollama(:|$)/.test(c.image) || c.state !== 'running') continue;
          const raw = (c.urls ?? []).find((u) => /:11434(\/|$)/.test(u));
          if (!raw) continue;
          out.push({ label: `${c.project || c.name} on ${h.name}`, url: raw.replace(/\/+$/, '') + '/v1' });
        }
      } catch {
        /* host unreachable: no suggestion from it */
      }
    }
    ollamaFound = out;
  }
  void findOllama();

  const types = [
    { value: 'anthropic', label: 'Anthropic (Claude)' },
    { value: 'openai', label: 'OpenAI' },
    { value: 'gemini', label: 'Google Gemini' },
    { value: 'ollama', label: 'Ollama' },
    { value: 'openai-compatible', label: 'OpenAI-compatible (OpenRouter, Groq, LM Studio…)' },
  ];
  const paid = (t: string) => t === 'anthropic' || t === 'openai' || t === 'gemini';
  /** Paid APIs offer only ticked models; OpenAI-compatible when switched to Only ticked. */
  const ticksOnly = (p: AssistantProvider) => paid(p.type) || (p.type === 'openai-compatible' && !!p.onlyTicked);
  // Presets over OpenAI-compatible (Patch 7): only the endpoint and the key
  // header differ. OpenRouter is the primary preset; a new provider starts as
  // OpenRouter and any preset is one click, never a dropdown.
  const presets: { value: string; label: string; baseUrl: string; authHeader?: '' | 'api-key' }[] = [
    { value: 'openrouter', label: 'OpenRouter', baseUrl: 'https://openrouter.ai/api/v1' },
    { value: 'groq', label: 'Groq', baseUrl: 'https://api.groq.com/openai/v1' },
    { value: 'mistral', label: 'Mistral', baseUrl: 'https://api.mistral.ai/v1' },
    { value: 'deepseek', label: 'DeepSeek', baseUrl: 'https://api.deepseek.com/v1' },
    { value: 'lmstudio', label: 'LM Studio', baseUrl: 'http://localhost:1234/v1' },
    { value: 'vllm', label: 'vLLM', baseUrl: 'http://localhost:8000/v1' },
    { value: 'azure', label: 'Azure OpenAI', baseUrl: '', authHeader: 'api-key' },
    { value: 'bedrock', label: 'Amazon Bedrock', baseUrl: 'https://bedrock-runtime.us-east-1.amazonaws.com/openai/v1' },
    { value: 'custom', label: 'Custom endpoint', baseUrl: '' },
  ];
  const isBedrock = (u?: string) => /bedrock-runtime\./.test(u ?? '');
  const presetOf = (p: AssistantProvider) => {
    if (p.authHeader === 'api-key') return 'azure';
    if (isBedrock(p.baseUrl)) return 'bedrock';
    const hit = presets.find((x) => x.baseUrl && (p.baseUrl ?? '').replace(/\/+$/, '') === x.baseUrl);
    return hit?.value ?? 'custom';
  };
  function applyPreset(p: AssistantProvider, v: string) {
    const preset = presets.find((x) => x.value === v);
    if (!preset) return;
    const generic = !p.name || presets.some((x) => x.label === p.name) || p.name === 'OpenAI-compatible';
    p.authHeader = preset.authHeader ?? '';
    if (v === 'azure') {
      if (!/\.openai\.azure\.com/.test(p.baseUrl ?? '')) p.baseUrl = '';
    } else if (v === 'custom') {
      if (presets.some((x) => x.baseUrl && x.baseUrl === p.baseUrl)) p.baseUrl = '';
    } else {
      p.baseUrl = preset.baseUrl;
    }
    if (generic && v !== 'custom') p.name = preset.label;
  }
  /** One-line card summary: endpoint host, ticked models, key state. */
  function provSummary(p: AssistantProvider): string {
    const parts: string[] = [];
    if (p.baseUrl) parts.push(p.baseUrl.replace(/^https?:\/\//, '').replace(/\/+$/, ''));
    else parts.push(types.find((x) => x.value === p.type)?.label ?? p.type);
    if (ticksOnly(p)) parts.push(t('assistant.modelsTicked', { count: p.models?.length ?? 0 }));
    parts.push(s?.keysSet?.[p.id] ? t('assistant.keySaved') : t('assistant.noKey'));
    return parts.join(' · ');
  }
  const provReady = (p: AssistantProvider) =>
    !!s?.keysSet?.[p.id] || p.type === 'ollama' || (p.type === 'openai-compatible' && !!p.baseUrl);
  function endpointHint(p: AssistantProvider): string {
    if (p.type === 'ollama') return 'http://192.168.1.20:11434/v1';
    if (p.type !== 'openai-compatible') return 'Endpoint (default)';
    const preset = presetOf(p);
    if (preset === 'azure') return 'https://<resource>.openai.azure.com/openai/v1';
    if (preset === 'bedrock') return 'https://bedrock-runtime.<region>.amazonaws.com/openai/v1';
    return 'https://openrouter.ai/api/v1';
  }
  const offerItems = [
    { value: 'all', label: 'All models' },
    { value: 'ticked', label: 'Only ticked' },
  ];
  const catLabel = $derived<Record<string, string>>({
    stack: t('assistant.catStack'),
    compose: t('assistant.catCompose'),
    generate: t('assistant.catGenerate'),
  });
  const levels = $derived([
    { value: 'off', label: t('assistant.levelOff'), title: t('assistant.levelOff') },
    { value: 'advise', label: t('assistant.levelAdviseShort'), title: t('assistant.levelAdvise') },
    { value: 'propose', label: t('assistant.levelProposeShort'), title: t('assistant.levelPropose') },
    { value: 'auto', label: t('assistant.levelAutoShort'), title: t('assistant.levelAuto'), auto: true },
  ]);
  const neverList = $derived([
    t('assistant.neverDelete'),
    t('assistant.neverDown'),
    t('assistant.neverTerminal'),
    t('assistant.neverUsers'),
    t('assistant.neverSignIn'),
    t('assistant.neverRestore'),
    t('assistant.neverSelfUpdate'),
    t('assistant.neverEnv'),
    t('assistant.neverCleanup'),
  ]);
  const efforts = [
    { value: 'off', label: 'Off', title: 'Off (fastest)' },
    { value: 'low', label: 'Low' },
    { value: 'medium', label: 'Medium' },
    { value: 'high', label: 'High', title: 'High (slowest, most tokens)' },
  ];
  const thinkingDisplays = $derived([
    { value: 'live', label: t('assistant.thinkingLive') },
    { value: 'collapsed', label: t('assistant.thinkingCollapsed') },
    { value: 'off', label: t('assistant.thinkingOff') },
  ]);
  const dataLevels = $derived([
    { value: 'never', label: t('assistant.dataNever') },
    { value: 'ask', label: t('assistant.dataAskShort'), title: t('assistant.dataAsk') },
    { value: 'allowed', label: t('assistant.dataAllowed') },
  ]);
  const typeOptions = [
    { value: 'anthropic', label: 'Anthropic' },
    { value: 'openai', label: 'OpenAI' },
    { value: 'gemini', label: 'Gemini' },
    { value: 'ollama', label: 'Ollama' },
    { value: 'openai-compatible', label: 'OpenAI-compatible' },
  ];

  // type and endpoint as saved: Load models and Test send the form values only when they
  // differ, so the server cache (5 min) serves the common case (M20H)
  let savedProv: Record<string, string> = {};
  const provSig = (p: AssistantProvider) => p.type + '|' + (p.baseUrl ?? '').trim() + '|' + (p.authHeader ?? '');
  function remember() {
    savedProv = Object.fromEntries((s?.providers ?? []).map((p) => [p.id, provSig(p)]));
  }
  function unsaved(p: AssistantProvider) {
    const draft = savedProv[p.id] === provSig(p) ? undefined : { type: p.type, baseUrl: p.baseUrl, authHeader: p.authHeader };
    return { draft, key: keys[p.id]?.trim() || undefined };
  }

  async function load() {
    try {
      s = await api.assistantSettings();
      s.fallback ??= { provider: s.default.provider, model: '' };
      s.fallbackEnabled ??= false;
      remember();
      for (const p of s.providers) void detect(p, false);
    } catch (e) {
      error = (e as Error).message;
    }
  }
  load();

  async function detect(p: AssistantProvider, fresh: boolean) {
    found[p.id] = { ...(found[p.id] ?? { models: [] }), loading: true };
    try {
      const u = unsaved(p);
      const r = await api.assistantModels(p.id, fresh, u.draft, u.key);
      found[p.id] = { models: r.models, error: r.error, at: r.at, notChat: r.notChat };
    } catch (e) {
      found[p.id] = { models: found[p.id]?.models ?? [], error: (e as Error).message };
    }
  }

  async function save() {
    if (!s) return;
    busy = true;
    error = '';
    saved = false;
    try {
      const k: Record<string, string> = {};
      for (const [id, v] of Object.entries(keys)) if (v && v.trim()) k[id] = v.trim();
      s = await api.saveAssistantSettings({ ...s, keys: k, clearKeys });
      keys = {};
      clearKeys = [];
      remember();
      saved = true;
      window.dispatchEvent(new Event('moorage-assistant-changed'));
      for (const p of s.providers) void detect(p, true);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }

  function addProvider() {
    if (!s) return;
    let n = s.providers.length + 1;
    while (s.providers.some((p) => p.id === 'p' + n)) n++;
    s.providers.push({ id: 'p' + n, name: 'OpenRouter', type: 'openai-compatible', baseUrl: 'https://openrouter.ai/api/v1', models: [] });
  }
  function removeProvider(id: string) {
    if (!s || s.default.provider === id) return;
    s.providers = s.providers.filter((p) => p.id !== id);
    clearKeys = [...clearKeys, id];
  }
  function toggleModel(p: AssistantProvider, m: string) {
    const list = p.models ?? [];
    p.models = list.includes(m) ? list.filter((x) => x !== m) : [...list, m];
  }
  async function test(p: AssistantProvider) {
    if (!s) return;
    tests[p.id] = 'running';
    const model = s.default.provider === p.id ? s.default.model : (p.models?.[0] ?? found[p.id]?.models[0]?.id ?? '');
    try {
      const u = unsaved(p);
      const r = await api.assistantTest(p.id, model, u.draft, u.key);
      tests[p.id] = r.ok ? { ok: true, text: `Works (${model}).` } : { ok: false, text: r.error ?? 'Failed.' };
    } catch (e) {
      tests[p.id] = { ok: false, text: (e as Error).message };
    }
  }

  // default model: the found / ticked models of the default provider, or a custom name
  const defProvider = $derived(s?.providers.find((p) => p.id === s?.default.provider));
  const defModels = $derived.by(() => {
    if (!defProvider) return [];
    const list = ticksOnly(defProvider) ? (defProvider.models ?? []) : (found[defProvider.id]?.models ?? []).map((m) => m.id);
    return list.map((m) => ({ value: m, label: m }));
  });
  const fbProvider = $derived(s?.providers.find((p) => p.id === s?.fallback?.provider));
  const fbModels = $derived.by(() => {
    if (!fbProvider) return [];
    const list = ticksOnly(fbProvider) ? (fbProvider.models ?? []) : (found[fbProvider.id]?.models ?? []).map((m) => m.id);
    return list.map((m) => ({ value: m, label: m }));
  });
  const newPaid = (p: AssistantProvider) => (paid(p.type) ? (found[p.id]?.models ?? []).filter((m) => !(p.models ?? []).includes(m.id)).length : 0);
  function testResult(id: string) {
    const t = tests[id];
    return t && t !== 'running' ? t : null;
  }
</script>

<div class="apanel">
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}
  {#if s}
    {#if showProviders}
    <h4>{t('assistant.tabProviders')}</h4>
    <p class="meta">{t('assistant.providersHint')}</p>
    <p class="meta">Each card is one API account: its type/preset, endpoint, key and the models people may pick. Nothing here applies until you press Save at the bottom.</p>
    {#each s.providers as p (p.id)}
      <div class="prov">
        <div class="prov-head">
          <span class="dot" class:up={provReady(p)} aria-hidden="true"></span>
          <span class="prov-name">{p.name || 'Provider'}</span>
          {#if s.default.provider === p.id}<span class="primary-pill">{t('assistant.primary')}</span>{/if}
          <span class="meta prov-summary">{provSummary(p)}</span>
          <span class="sp"></span>
          <button type="button" class="btn btn-sm" onclick={() => test(p)} disabled={tests[p.id] === 'running'}>{tests[p.id] === 'running' ? 'Testing…' : 'Test'}</button>
        </div>
        <div class="row">
          <Segmented label="Type" value={p.type} options={typeOptions} onchange={(v) => { p.type = v as AssistantProviderType; if (v !== 'openai-compatible') p.authHeader = ''; }} />
        </div>
        {#if p.type === 'openai-compatible'}
          <div class="row presets" role="group" aria-label={t('assistant.presets')}>
            <span class="meta">{t('assistant.presets')}:</span>
            {#each presets as preset (preset.value)}
              <button type="button" class="preset" class:cur={presetOf(p) === preset.value} aria-pressed={presetOf(p) === preset.value} onclick={() => applyPreset(p, preset.value)}>{preset.label}</button>
            {/each}
          </div>
        {/if}
        <div class="grid">
          <label class="field-wrap">
            <span>Display name</span>
            <input class="field" bind:value={p.name} placeholder="Name" aria-label="Provider name" />
            <small class="meta">How this provider is labelled in the model picker.</small>
          </label>
          {#if p.type !== 'anthropic'}
            <label class="field-wrap">
              <span>Endpoint URL</span>
              <input class="field mono" bind:value={p.baseUrl}
                placeholder={endpointHint(p)}
                aria-label="Endpoint URL" />
              <small class="meta">{p.type === 'ollama' ? 'Address of your Ollama, as reachable from the Moorage container.' : 'Base URL of the API; presets above fill in the usual one.'}</small>
            </label>
          {/if}
          <label class="field-wrap">
            <span>API key</span>
            <input class="field mono" type="password" bind:value={keys[p.id]} autocomplete="new-password"
              placeholder={s.keysSet?.[p.id] ? 'API key saved – leave empty to keep' : p.type === 'ollama' ? 'API key (not needed for Ollama)' : 'API key'}
              aria-label="API key of {p.name}" />
            <small class="meta">Stored like other Moorage secrets, never sent back to the browser.</small>
          </label>
        </div>
        {#if p.type === 'openai-compatible' && presetOf(p) === 'bedrock'}
          <p class="meta">Use a Bedrock API key and put your region in the endpoint. Models are Bedrock model IDs.</p>
        {:else if p.type === 'openai-compatible' && presetOf(p) === 'azure'}
          <p class="meta">The key is sent in the api-key header. Models are your deployment names.</p>
        {/if}
        {#if p.type === 'ollama'}
          {#each ollamaFound.filter((o) => o.url !== p.baseUrl) as o (o.url)}
            <p class="meta">
              Ollama found: {o.label}
              <button type="button" class="btn btn-sm btn-ghost" onclick={() => (p.baseUrl = o.url)}>Use <span class="mono">{o.url}</span></button>
            </p>
          {/each}
        {/if}
        {#if p.type === 'ollama' && /localhost|127\.0\.0\.1/.test(p.baseUrl ?? '')}
          <p class="meta warn">In a container, localhost is Moorage itself: use the host's address or host.docker.internal.</p>
        {/if}
        <div class="models">
          {#if found[p.id]?.loading}
            <div class="models-skel" aria-busy="true" aria-label="Loading models">
              <span class="skeleton" style="height:12px;width:140px;display:inline-block"></span>
              <span class="skeleton" style="height:12px;width:96px;display:inline-block"></span>
            </div>
          {:else if found[p.id]?.error}
            <span class="meta warn">Couldn't load models: {found[p.id].error}</span>
          {/if}
          {#if p.type === 'openai-compatible'}
            <div class="row">
              <span class="meta">Models offered</span>
              <Segmented label="Models offered" value={p.onlyTicked ? 'ticked' : 'all'} options={offerItems} onchange={(v) => (p.onlyTicked = v === 'ticked')} />
            </div>
          {/if}
          {#if paid(p.type)}
            <span class="meta">Tick the models people can use (they differ in price){newPaid(p) ? ` · ${newPaid(p)} new models` : ''}.</span>
          {:else if !ticksOnly(p)}
            <span class="meta">Every model found is offered.</span>
          {/if}
          {#if found[p.id]?.models.length}
            <ModelList models={found[p.id].models} fallbackGroup={types.find((t) => t.value === p.type)?.label ?? p.type}
              ticked={p.models ?? []} tickable={ticksOnly(p)} ontoggle={(id) => toggleModel(p, id)} />
          {/if}
          <!-- M21A: ticked earlier, but the model can't chat (it isn't in the list any more) -->
          {#each (found[p.id]?.notChat ?? []).filter((m) => p.models?.includes(m)) as m (m)}
            <span class="meta notchat">
              <span class="mono">{m}</span> <span class="tag">not a chat model</span>
              <button type="button" class="btn btn-sm btn-ghost" onclick={() => toggleModel(p, m)}>Untick</button>
            </span>
          {/each}
        </div>
        <div class="acts">
          <button type="button" class="btn btn-sm" onclick={() => detect(p, true)}><Icon name="refresh" /> Load models</button>
          {#if s.keysSet?.[p.id]}<button type="button" class="btn btn-sm btn-ghost" onclick={() => (clearKeys = [...clearKeys, p.id])}>Remove key</button>{/if}
          {#if s.providers.length > 1}
            <button type="button" class="btn btn-sm btn-ghost" onclick={() => removeProvider(p.id)} disabled={s.default.provider === p.id}
              aria-label="Remove {p.name}" title={s.default.provider === p.id ? 'Choose another default first' : 'Remove'}><Icon name="trash" /></button>
          {/if}
          {#if testResult(p.id)}
            <span class={testResult(p.id)?.ok ? 'ok' : 'error-text'}>{testResult(p.id)?.text}</span>
          {/if}
        </div>
      </div>
    {/each}
    <div class="acts">
      <button type="button" class="btn btn-sm" onclick={addProvider} disabled={s.providers.length >= 10}><Icon name="plus" /> {t('assistant.addProvider')}</button>
      <span class="meta">Keys are stored like other Moorage secrets and never sent back to the browser. New models and keys apply after Save.</span>
    </div>

    <h4>Default model</h4>
    <p class="meta">What a new chat starts with, and what non-admins always use.</p>
    <div class="grid">
      <div class="row">
        <Segmented label="Default provider" value={s.default.provider} options={s.providers.map((p) => ({ value: p.id, label: p.name }))} onchange={(v) => (s!.default.provider = v)} />
      </div>
      <div class="sel-wrap">
        <Select label="Default model" value={s.default.model} items={defModels} allowCustom customPlaceholder="Model name" onchange={(v) => (s!.default.model = v)} />
      </div>
    </div>
    <p class="meta">Admins can switch between the allowed models in the assistant panel; others use the default. Pick a model that is ticked/offered above, or type its exact name.</p>

    <h4>{t('assistant.fallback')}</h4>
    <label class="check"><input type="checkbox" bind:checked={s.fallbackEnabled} /> {t('assistant.fallbackEnable')}</label>
    {#if s.fallbackEnabled && s.fallback}
      <div class="grid">
        <div class="row">
          <Segmented label={t('assistant.fallbackProvider')} value={s.fallback.provider} options={s.providers.map((p) => ({ value: p.id, label: p.name }))} onchange={(v) => (s!.fallback!.provider = v)} />
        </div>
        <div class="sel-wrap">
          <Select label={t('assistant.fallbackModel')} value={s.fallback.model} items={fbModels} allowCustom customPlaceholder="Model name" onchange={(v) => (s!.fallback!.model = v)} />
        </div>
      </div>
    {/if}
    <p class="meta">{t('assistant.fallbackHint')}</p>
    {/if}

    {#if showThinking}
    <h4>{t('assistant.tabThinking')}</h4>
    <p class="meta">Display only changes what the chat shows. Effort changes how long the model reasons before answering — higher is slower and uses more tokens, and only models with reasoning support it.</p>
    <div class="row">
      <span>{t('assistant.thinkingDisplay')}</span>
      <Segmented
        label={t('assistant.thinkingDisplay')}
        value={s.thinkingDisplay ?? (s.showThinking === false ? 'off' : 'live')}
        options={thinkingDisplays}
        onchange={(v) => { s!.thinkingDisplay = v as 'live' | 'collapsed' | 'off'; s!.showThinking = v !== 'off'; }}
      />
    </div>
    <div class="row">
      <span>{t('assistant.thinkingEffort')}</span>
      <Segmented label={t('assistant.thinkingEffort')} value={s.thinkingEffort ?? 'medium'} options={efforts} onchange={(v) => (s!.thinkingEffort = v as AssistantEffort)} />
    </div>
    <p class="meta">Thinking is shown in the chat only; it is never stored in the history.</p>
    {/if}

    {#if showPermissions}
    <h4>{t('assistant.permissions')}</h4>
    <p class="meta">These limits apply to everyone using the assistant, admins included. They are separate from MCP tokens, which govern external AI clients.</p>
    <h5>{t('assistant.permReading')}</h5>
    <p class="meta">{t('assistant.permAlwaysRead')}</p>
    <div class="row">
      <span>{t('assistant.permLogs')}</span>
      <Segmented label={t('assistant.permLogs')} value={s.data.logs} options={dataLevels} onchange={(v) => (s!.data.logs = v as 'ask')} />
    </div>
    <h5>{t('assistant.permActions')}</h5>
    <p class="meta">Per kind of change: <strong>Off</strong> = never, <strong>Advise</strong> = explain only, <strong>Propose</strong> = waits for approval in the chat, <strong>Auto</strong> = runs on its own (every action is audit-logged).</p>
    {#each s.categories ?? Object.keys(catLabel) as c (c)}
      <div class="row">
        <span>{catLabel[c] ?? c}</span>
        <Segmented label={catLabel[c] ?? c} value={s.levels[c] ?? 'propose'} options={levels} onchange={(v) => (s!.levels[c] = v as 'off')} />
      </div>
      {#if s.levels[c] === 'auto'}
        <p class="warn">Auto runs changes without asking. When the assistant read logs or other outside content in the same answer, it only proposes. Every action is in the audit log.</p>
        {#if c === 'compose'}
          <label class="check"><input type="checkbox" bind:checked={s.autoConfirmed[c]} /> I understand the assistant can change and deploy compose files on its own.</label>
        {/if}
      {/if}
    {/each}
    <h5>{t('assistant.permNever')}</h5>
    <p class="meta">{t('assistant.permNeverHint')}</p>
    <ul class="never">
      {#each neverList as item (item)}
        <li><Icon name="lock" /> <span>{item}</span></li>
      {/each}
    </ul>
    <p class="meta">A change of Moorage's own compose file is only proposed (never Auto) and never changes its image.</p>
    {/if}

    {#if showProviders}
    <h4>Usage &amp; monthly limit</h4>
    <p class="meta">A safety brake against runaway cost: once the month’s tokens reach the limit, the assistant refuses new answers until you raise it or the month turns. 0 = no limit.</p>
    <div class="row">
      <span>This month: {s.usageTokens.toLocaleString()} tokens</span>
      <label class="num">
        <span class="meta">Monthly token limit (0 = none)</span>
        <input class="field" type="number" min="0" bind:value={s.monthlyTokenLimit} />
      </label>
    </div>

    {/if}
    <div class="acts">
      <button type="button" class="btn btn-primary" onclick={save} disabled={busy}>Save</button>
      {#if saved}<span class="ok"><Icon name="check" /> Saved. Open the assistant with Ctrl+J.</span>{/if}
    </div>
  {/if}
</div>

<style>
  .apanel {
    display: grid;
    gap: 10px;
  }
  .apanel h4 {
    margin: 8px 0 0;
  }
  .apanel h5 {
    margin: 6px 0 0;
    font-size: 13px;
    color: var(--mist, inherit);
  }
  .never {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(220px, 100%), 1fr));
    gap: 4px 12px;
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .never li {
    display: flex;
    gap: 6px;
    align-items: center;
    color: var(--haze, inherit);
  }
  .prov {
    display: grid;
    gap: 8px;
    padding: 12px 14px;
    border-radius: 16px;
    background: var(--card);
    box-shadow: inset 0 0 0 1px var(--rope);
  }
  .prov-head {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .prov-name {
    font-weight: 600;
  }
  .prov-summary {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
  }
  .sp {
    flex: 1;
  }
  .dot {
    flex: none;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--becalmed);
  }
  .dot.up {
    background: var(--afloat);
  }
  .primary-pill {
    font-size: 11px;
    font-weight: 500;
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--asst-input);
    color: var(--asst-think-head);
  }
  .presets {
    justify-content: flex-start;
    gap: 5px;
  }
  .preset {
    appearance: none;
    border: 0;
    background: var(--asst-seg);
    color: var(--mist);
    font: 500 12px var(--font);
    padding: 4px 11px;
    border-radius: 999px;
    cursor: pointer;
    white-space: nowrap;
    transition: transform 120ms var(--ease-out);
  }
  .preset:active {
    transform: scale(0.97);
  }
  .preset.cur {
    background: var(--asst-seg-cur);
    color: var(--asst-seg-cur-ink);
    box-shadow: inset 0 0 0 1px var(--asst-bubble), var(--lift);
  }
  .preset:focus-visible {
    outline: 2px solid var(--buoy);
    outline-offset: 1px;
  }
  @media (prefers-reduced-motion: reduce) {
    .preset {
      transition: none;
    }
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(220px, 100%), 1fr));
    gap: 8px;
  }
  .field-wrap {
    display: grid;
    gap: 4px;
    align-content: start;
    font-size: 13px;
    color: var(--foam);
  }
  .field-wrap .field {
    width: 100%;
  }
  .models {
    display: grid;
    gap: 4px;
  }
  .row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .warn {
    color: var(--signal-text);
    margin: 0;
  }
  .check {
    display: inline-flex;
    gap: 6px;
    align-items: center;
  }
  .num {
    display: grid;
    gap: 4px;
  }
  .acts {
    display: flex;
    gap: 8px;
    align-items: center;
    flex-wrap: wrap;
  }
  .ok {
    display: inline-flex;
    gap: 6px;
    align-items: center;
    color: var(--afloat-text);
  }
  .notchat {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .notchat .tag {
    font-size: 11px;
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--signal-wash);
    color: var(--signal);
  }
</style>
