<script lang="ts">
  import { api, type HomeAssistantConfig } from '../lib/api';
  import Icon from '../lib/Icon.svelte';
  import SkeletonRows from '../lib/SkeletonRows.svelte';
  import { app } from '../lib/state.svelte';

  let loading = $state(true);
  let busy = $state(false);
  let error = $state('');
  let message = $state('');
  let cfg = $state<HomeAssistantConfig | null>(null);

  let brokerUrl = $state('');
  let username = $state('');
  let password = $state('');
  let prefix = $state('homeassistant');
  // Command buttons (Restart, Update images) for ticked stacks; off by default.
  let commands = $state(false);
  let commandStacks = $state<string[]>([]);
  let newSecret = $state(false);
  let hostStacks = $state<{ host: string; name: string; stacks: string[] }[]>([]);
  async function loadStacks() {
    const out: { host: string; name: string; stacks: string[] }[] = [];
    for (const h of app.hosts.filter((x) => x.connected && !x.readOnly)) {
      try {
        const r = await api.stacks(h.id);
        const names = r.stacks.filter((s) => s.managed && !s.self).map((s) => s.name);
        if (names.length) out.push({ host: h.id, name: h.name, stacks: names });
      } catch {
        /* host unreachable: no buttons for it now */
      }
    }
    hostStacks = out;
  }
  function toggleStack(key: string) {
    commandStacks = commandStacks.includes(key) ? commandStacks.filter((k) => k !== key) : [...commandStacks, key];
  }

  function fill(c: HomeAssistantConfig) {
    cfg = c;
    brokerUrl = c.brokerUrl ?? '';
    username = c.username ?? '';
    password = '';
    prefix = c.prefix || 'homeassistant';
    commands = !!c.commands;
    commandStacks = [...(c.commandStacks ?? [])];
    newSecret = false;
    if (commands) void loadStacks();
  }

  async function load() {
    loading = true;
    error = '';
    try {
      fill(await api.homeAssistant());
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }
  load();

  function input() {
    return {
      brokerUrl: brokerUrl.trim(),
      username: username.trim(),
      password,
      prefix: prefix.trim() || 'homeassistant',
      commands,
      commandStacks,
      newSecret,
    };
  }

  async function run(fn: () => Promise<void>) {
    busy = true;
    error = '';
    message = '';
    try {
      await fn();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }

  const save = (e: Event) => {
    e.preventDefault();
    return run(async () => {
      fill(await api.saveHomeAssistant(input()));
      message = 'Saved. Moorage will publish Home Assistant discovery and state every 60 s and on changes.';
    });
  };

  const test = () =>
    run(async () => {
      const r = await api.testHomeAssistant(input());
      message = `Connected cleanly to ${r.broker}.`;
    });

  const publish = () =>
    run(async () => {
      const l = await api.publishHomeAssistant();
      message = `Published ${l.entities ?? 0} discovery entities to ${l.broker ?? 'MQTT broker'}.`;
      fill(await api.homeAssistant());
    });
</script>

<div class="bpanel">
  {#if loading}
    <SkeletonRows rows={3} />
  {:else}
    {#if error}<p class="error-text" role="alert">{error}</p>{/if}
    {#if message}
      <div class="secret-box ok-msg" role="status">
        <Icon name="check" />
        <span>{message}</span>
      </div>
    {/if}

    {#if cfg?.last && cfg.last.status === 'error' && cfg.last.error}
      <p class="error-text" role="alert">Last MQTT error: {cfg.last.error}</p>
    {:else if cfg?.last?.ok && cfg.last.status === 'connected'}
      <p class="meta">
        Publishing {cfg.last.entities ?? 0} entities to <span class="mono">{cfg.last.broker}</span>
        {#if cfg.last.at} · updated {new Date(cfg.last.at).toLocaleString()}{/if}
      </p>
    {/if}

    <form class="ha-form" onsubmit={save}>
      <label class="full field-col">
        <span class="meta">MQTT broker URL</span>
        <input
          class="field mono"
          bind:value={brokerUrl}
          placeholder="tcp://192.168.1.10:1883 or tls://mqtt.example.com:8883"
          aria-label="MQTT broker URL"
          spellcheck="false"
          required
        />
      </label>

      <label class="field-col">
        <span class="meta">Username (optional)</span>
        <input
          class="field mono"
          bind:value={username}
          placeholder="moorage"
          aria-label="MQTT username"
          autocomplete="off"
          spellcheck="false"
        />
      </label>

      <label class="field-col">
        <span class="meta">Password (optional)</span>
        <input
          class="field mono"
          type="password"
          bind:value={password}
          placeholder={cfg?.passwordSet ? 'Password (saved – leave empty to keep)' : 'Password'}
          aria-label="MQTT password"
          autocomplete="new-password"
        />
      </label>

      <label class="field-col">
        <span class="meta">Discovery prefix</span>
        <input
          class="field mono"
          bind:value={prefix}
          placeholder="homeassistant"
          aria-label="Discovery prefix"
          spellcheck="false"
        />
      </label>

      <fieldset class="full cmds">
        <legend class="meta">Command buttons</legend>
        <label class="check">
          <input type="checkbox" bind:checked={commands} onchange={() => commands && void loadStacks()} />
          Allow Restart and Update images buttons in Home Assistant for the stacks ticked below
        </label>
        {#if commands}
          <p class="meta">
            Anyone who can publish to your broker can press them: give Moorage's broker user its own topic ACL (see docs/home-assistant.md).
            Moorage's own stack and read-only hosts never get buttons. Every press is in the audit log.
          </p>
          {#each hostStacks as hs (hs.host)}
            <div class="hs">
              <strong class="meta">{hs.name}</strong>
              {#each hs.stacks as name (name)}
                <label class="check">
                  <input type="checkbox" checked={commandStacks.includes(hs.host + '/' + name)} onchange={() => toggleStack(hs.host + '/' + name)} />
                  {name}
                </label>
              {/each}
            </div>
          {/each}
          <label class="check">
            <input type="checkbox" bind:checked={newSecret} /> Make a new secret topic when saving (the buttons are published again)
          </label>
        {/if}
      </fieldset>
      <div class="ractions full">
        <button type="submit" class="btn btn-primary" disabled={busy}>Save</button>
        <button type="button" class="btn" onclick={test} disabled={busy || !brokerUrl.trim()}>
          <Icon name="check" /> Test
        </button>
        <button type="button" class="btn" onclick={publish} disabled={busy || !cfg?.brokerUrl}>
          Publish now
        </button>
      </div>
      <p class="meta full">
        Exposes host, stack (via_device) and check sensors over MQTT discovery with LWT availability and retained cleanup on removal. Control buttons exist only when you turn them on above.
      </p>
    </form>
  {/if}
</div>

<style>
  .bpanel {
    display: grid;
    gap: 10px;
    padding: 10px 0;
  }
  .ha-form {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
    gap: 8px;
    align-items: end;
  }
  .full {
    grid-column: 1 / -1;
  }
  .field-col {
    display: grid;
    gap: 4px;
  }
  .cmds {
    display: grid;
    gap: 6px;
    border: 0;
    margin: 0;
    padding: 0;
  }
  .hs {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 14px;
    align-items: center;
  }
  .ractions {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }
  .secret-box {
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--info-wash);
    box-shadow: inset 0 0 0 1px var(--info);
    display: grid;
    gap: 6px;
  }
  .ok-msg {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--afloat-text);
  }
</style>
