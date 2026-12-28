<script lang="ts">
  import { untrack } from 'svelte';
  import { api, engineLabel, formatBytes, type Channel, type HostEntry, type JoinToken, type PrunePreview, type WatchdogAgent } from '../lib/api';
  import { app, isAdmin, setHost } from '../lib/state.svelte';
  import { lockTooltip } from '../lib/locks';
  import Icon from '../lib/Icon.svelte';
  import SkeletonRows from '../lib/SkeletonRows.svelte';
  import Confirm from '../lib/Confirm.svelte';
  import SystemUpdates from '../lib/SystemUpdates.svelte';
  import MultiSelect from '../lib/MultiSelect.svelte';
  import Select from '../lib/Select.svelte';
  import AgentSshInstall from './AgentSshInstall.svelte';
  import { composeYaml, defaultFields, dockerRun, fieldError, installCommand, noScriptCommand, type AgentFields, type AgentRuntime } from '../lib/agentInstall';
  import TerminalPanel from './TerminalPanel.svelte';
  import HostPorts from './HostPorts.svelte';
  import HostAddresses from './HostAddresses.svelte';

  // M17B: port map and named addresses of a host (panels below the list)
  let portsHost = $state<HostEntry | null>(null);
  let addrHost = $state<HostEntry | null>(null);

  let { onChanged }: { onChanged: () => void } = $props();

  let hosts = $state<HostEntry[] | null>(null);
  let agentPort = $state('5081');
  let acceptsAgents = $state(true);
  let error = $state('');

  // add host
  let showAdd = $state(false);
  // The form opens right under the page header; the name field gets the focus.
  let addCard = $state<HTMLElement | null>(null);
  $effect(() => {
    if (!addCard) return;
    addCard.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
    addCard.querySelector<HTMLInputElement>('#hname')?.focus({ preventScroll: true });
  });
  function toggleAdd() {
    if (showAdd || joined) {
      showAdd = false;
      joined = null;
    } else {
      showAdd = true;
    }
  }
  let newName = $state('');
  let adding = $state(false);
  let addError = $state('');
  let joined = $state<{ name: string; token: string; expires: string } | null>(null);
  // open join tokens: unused, or used by an agent that hasn't connected yet
  let pending = $state<JoinToken[]>([]);
  let cancelling = $state<number | null>(null);
  let pendingError = $state('');
  let hubAddr = $state('');
  let readOnly = $state(false);
  let tailscaleServe = $state(false);
  // M19F: the install fields and the chosen tab
  let runtime = $state<AgentRuntime>('docker');
  let stacksDir = $state('/opt/stacks');
  let network = $state<'bridge' | 'host'>('bridge');
  let agentHostIp = $state('');
  let dataDir = $state('');
  let imageTag = $state('');
  let installTab = $state<'install' | 'noscript' | 'compose' | 'run' | 'token'>('install');
  let copied = $state('');

  // rename / network / remove
  let editing = $state<string | null>(null);
  let editName = $state('');
  let editIp = $state('');
  let editDomain = $state('');
  let editDefaultDir = $state('');
  let removing = $state<HostEntry | null>(null);
  let confirmRemove = $state(false);
  let beszelUrl = $state('');
  let hostTermTarget = $state<HostEntry | null>(null);

  // disk cleanup
  let pruneHost = $state<HostEntry | null>(null);
  let pruneData = $state<PrunePreview | null>(null);
  let pruneLoading = $state(false);
  let pruneRunning = $state(false);
  let pruneMsg = $state('');
  let pruneError = $state('');
  let pruneOpts = $state({ images: true, containers: true, buildCache: true, volumes: false });

  async function openPrune(h: HostEntry) {
    pruneHost = h;
    pruneData = null;
    pruneMsg = '';
    pruneError = '';
    pruneLoading = true;
    try {
      pruneData = await api.prunePreview(h.id);
    } catch (e) {
      pruneError = (e as Error).message;
    } finally {
      pruneLoading = false;
    }
  }

  async function runPrune() {
    if (!pruneHost) return;
    pruneRunning = true;
    pruneError = '';
    pruneMsg = '';
    try {
      const res = await api.pruneDisk(pruneHost.id, pruneOpts);
      pruneMsg = `Reclaimed ${formatBytes(res.reclaimedBytes)}.`;
      pruneData = await api.prunePreview(pruneHost.id);
    } catch (e) {
      pruneError = (e as Error).message;
    } finally {
      pruneRunning = false;
    }
  }

  // hub watchdog
  let wdOpen = $state(false);
  let wdLoaded = $state(false);
  let wdDirty = $state(false);
  let wdEnabled = $state(false);
  let wdChannelId = $state(0);
  let wdGraceMin = $state(2);
  let wdMaintenanceUntil = $state('');
  let wdAgents = $state<WatchdogAgent[]>([]);
  let wdSelected = $state<Record<string, boolean>>({});
  let channels = $state<Channel[]>([]);
  let wdSaving = $state(false);
  let wdSaveOk = $state(false);
  let wdError = $state('');
  let wdTesting = $state(false);
  let wdTestMsg = $state('');
  let wdMaintBusy = $state(false);

  let sysUpdateAvail = $state(false);

  async function load() {
    try {
      const r = await api.hosts();
      hosts = r.hosts;
      app.hosts = r.hosts;
      agentPort = r.agentPort || '5081';
      acceptsAgents = r.acceptsAgents ?? false;
      if (!hubAddr) hubAddr = r.agentPublicAddr || `${location.hostname}:${agentPort}`;
      error = '';
    } catch (e) {
      error = (e as Error).message;
    }
    api.sisterLinks()
      .then((sl) => (beszelUrl = sl.beszelUrl))
      .catch(() => {});
    if (isAdmin()) {
      api.joinTokens()
        .then((r) => (pending = r.tokens))
        .catch(() => {});
      try {
        const [w, chs] = await Promise.all([
          api.watchdog(),
          api.channels(),
        ]);
        channels = chs.filter((c) => c.enabled);
        wdAgents = w.agents;
        wdMaintenanceUntil = w.maintenanceUntil && Date.parse(w.maintenanceUntil) > Date.now() ? w.maintenanceUntil : '';
        if (!wdLoaded || !wdDirty) {
          wdEnabled = w.enabled;
          wdChannelId = w.channelId || (channels[0]?.id ?? 0);
          wdGraceMin = Math.max(1, Math.round((w.grace || 120) / 60));
          wdSelected = Object.fromEntries(w.agents.map((a) => [a.id, a.participates]));
          wdLoaded = true;
        }
      } catch {
        /* watchdog is optional */
      }
    }
  }

  $effect(() => {
    untrack(load);
    const t = setInterval(() => !document.hidden && load(), 5000);
    return () => clearInterval(t);
  });

  async function add(e: SubmitEvent) {
    e.preventDefault();
    adding = true;
    addError = '';
    try {
      const r = await api.addAgent(newName.trim());
      joined = { name: newName.trim(), token: r.token, expires: r.expires };
      newName = '';
      await load();
      onChanged();
    } catch (err) {
      addError = (err as Error).message;
    } finally {
      adding = false;
    }
  }

  async function cancelToken(t: JoinToken) {
    cancelling = t.id;
    pendingError = '';
    try {
      await api.cancelJoinToken(t.id);
      pending = pending.filter((p) => p.id !== t.id);
      await load();
      onChanged();
    } catch (err) {
      pendingError = (err as Error).message;
    } finally {
      cancelling = null;
    }
  }

  function tokenState(t: JoinToken): string {
    if (t.redeemedAt) return 'Agent paired, waiting for its first connection';
    return 'Waiting for the agent';
  }

  function startEdit(h: HostEntry) {
    editing = h.id;
    editName = h.name;
    editIp = h.hostIp ?? '';
    editDomain = h.baseDomain ?? '';
    editDefaultDir = h.defaultStacksDir ?? h.stacksDir ?? h.stacksDirs?.[0]?.path ?? '';
  }

  async function saveHostEdit(h: HostEntry) {
    try {
      const patch: { name?: string; hostIp?: string; baseDomain?: string; defaultStacksDir?: string } = {};
      if (h.kind === 'agent') patch.name = editName.trim();
      if (!h.hostIpFromEnv) patch.hostIp = editIp.trim();
      if (!h.baseDomainFromEnv) patch.baseDomain = editDomain.trim();
      if ((h.stacksDirs?.length ?? 0) >= 2 && editDefaultDir) patch.defaultStacksDir = editDefaultDir;
      await api.updateHost(h.id, patch);
      editing = null;
      await load();
      onChanged();
    } catch (err) {
      error = (err as Error).message;
    }
  }

  function closeMenu(e: Event) {
    (e.currentTarget as HTMLElement).closest('details')?.removeAttribute('open');
  }

  async function remove() {
    if (!removing) return;
    try {
      await api.removeHost(removing.id);
      await load();
      onChanged();
    } catch (err) {
      error = (err as Error).message;
    }
  }

  // Agents should run the hub's release; a dev build of the hub falls back to :latest.
  const agentTag = $derived(/^\d+\.\d+\.\d+$/.test(app.version ?? '') ? app.version : 'latest');

  const fields = $derived<AgentFields | null>(
    joined
      ? {
          ...defaultFields(hubAddr, joined.token, app.version ?? ''),
          runtime,
          stacks: stacksDir,
          network,
          hostIp: agentHostIp,
          readOnly,
          tailscale: tailscaleServe,
          data: dataDir,
          ...(imageTag ? { tag: imageTag } : {}),
        }
      : null,
  );
  const fieldErr = $derived(fields ? fieldError(fields) : '');
  const tabText = $derived.by(() => {
    if (!fields) return '';
    switch (installTab) {
      case 'install':
        return installCommand(fields);
      case 'noscript':
        return noScriptCommand(fields);
      case 'compose':
        return composeYaml(fields);
      case 'run':
        return dockerRun(fields);
      default:
        return fields.token;
    }
  });

  async function copy(text: string, what: string) {
    try {
      await navigator.clipboard.writeText(text);
      copied = what;
      setTimeout(() => (copied = ''), 2000);
    } catch {
      copied = 'Select the text and copy it by hand.';
    }
  }

  function seen(h: HostEntry): string {
    if (h.connected) return 'Connected';
    if (!h.lastSeen) return 'Waiting for the agent';
    return 'Offline since ' + new Date(h.lastSeen).toLocaleString();
  }

  function fmtTermDuration() {}

  const wdSelectedCount = $derived(wdAgents.filter((a) => wdSelected[a.id]).length);
  const wdSelectedWithAddr = $derived(wdAgents.filter((a) => wdSelected[a.id] && a.addr).length);

  function agentWatchdogNote(a: WatchdogAgent): { canToggle: boolean; note: string } {
    const on = !!wdSelected[a.id];
    if (a.connected && !a.supported) {
      return { canToggle: on, note: 'Update the agent to use the watchdog' };
    }
    if (!a.connected && !a.supported) {
      return { canToggle: on, note: 'Offline · connect the agent to enable' };
    }
    if (!a.addr) {
      if (!on && (wdSelectedCount >= 1 || wdSelectedCount - wdSelectedWithAddr > 0)) {
        return { canToggle: false, note: 'No MOORAGE_WATCHDOG_ADDR (needed when 2+ agents watch)' };
      }
      return {
        canToggle: true,
        note: a.connected ? 'No peer address · can watch alone (1 agent)' : 'Offline · no peer address',
      };
    }
    return {
      canToggle: true,
      note: a.connected ? a.addr : `${a.addr} · currently offline`,
    };
  }

  async function saveWatchdog(e: SubmitEvent) {
    e.preventDefault();
    wdSaving = true;
    wdError = '';
    wdSaveOk = false;
    try {
      await api.saveWatchdog({
        enabled: wdEnabled,
        channelId: Number(wdChannelId) || 0,
        grace: Math.max(1, Math.min(60, Math.round(wdGraceMin || 2))) * 60,
        agents: wdSelected,
      });
      wdDirty = false;
      wdSaveOk = true;
      setTimeout(() => (wdSaveOk = false), 2500);
      await load();
    } catch (err) {
      wdError = (err as Error).message;
    } finally {
      wdSaving = false;
    }
  }

  async function testWatchdog() {
    wdTesting = true;
    wdTestMsg = '';
    wdError = '';
    try {
      const r = await api.testWatchdog(Number(wdChannelId) || undefined);
      wdTestMsg = `Sent via ${r.agent}.`;
    } catch (err) {
      wdError = (err as Error).message;
    } finally {
      wdTesting = false;
    }
  }

  async function setMaintenance(minutes: number) {
    wdMaintBusy = true;
    wdError = '';
    try {
      const r = await api.watchdogMaintenance(minutes);
      wdMaintenanceUntil = r.maintenanceUntil && Date.parse(r.maintenanceUntil) > Date.now() ? r.maintenanceUntil : '';
    } catch (err) {
      wdError = (err as Error).message;
    } finally {
      wdMaintBusy = false;
    }
  }
</script>

<div class="hosts">
  <section class="head">
    <div class="head-bar">
      <h1 class="title">Hosts</h1>
      {#if isAdmin()}
        <button type="button" class="btn {showAdd || joined ? '' : 'btn-primary'}" onclick={toggleAdd}>
          <Icon name={showAdd || joined ? 'x' : 'plus'} /> {showAdd || joined ? 'Close' : 'Add host'}
        </button>
      {/if}
    </div>
  </section>

  {#if isAdmin() && (showAdd || joined)}
  <section class="add" bind:this={addCard}>
    <h2 class="section-title">Add a host</h2>
    {#if !acceptsAgents}
      <p class="meta">The agent port is off on this hub. Set <code>MOORAGE_AGENT_LISTEN</code> (for example <code>:5081</code>) and restart Moorage.</p>
    {:else if !joined}
      <form class="addform" onsubmit={add}>
        <label class="lbl" for="hname">Name</label>
        <div class="addrow">
          <input id="hname" class="field" bind:value={newName} maxlength="40" placeholder="Raspberry Pi" autocomplete="off" />
          <button class="btn {sysUpdateAvail || wdDirty || editing !== null ? '' : 'btn-primary'}" disabled={!newName.trim() || adding} aria-busy={adding}><Icon name="plug" /> Create join token</button>
        </div>
        <p class="meta">The token pairs one agent, works once and expires in 24 hours.</p>
        {#if addError}<p class="error-text" role="alert">{addError}</p>{/if}
      </form>
    {:else}
      <div class="joined">
        <p>Run the agent on <strong>{joined.name}</strong>. The token is shown only now.</p>

        <label class="lbl" for="hub">Hub address the agent connects to</label>
        <input id="hub" class="field mono" bind:value={hubAddr} spellcheck="false" />
        <p class="meta">Port {agentPort} of this server must be reachable from the host. Don't put it behind your HTTPS proxy: the agent needs a direct TLS connection.</p>
        <p class="meta">Moorage in Docker: publish the port in its compose file (<code>- "{agentPort}:{agentPort}"</code> under <code>ports</code>) and allow it in the firewall. Behind a reverse proxy, use this server's own address or IP here, not the proxy's domain.</p>

        <label class="check">
          <input type="checkbox" bind:checked={readOnly} />
          <span>Read-only: Moorage can watch this host but never change it</span>
        </label>
        <label class="check">
          <input type="checkbox" bind:checked={tailscaleServe} />
          <span>Tailscale Serve: admins can publish this host's services in your tailnet (needs Tailscale on the host; mounts its tailscaled socket)</span>
        </label>

        <div class="fields">
          <div><span class="lbl">Runtime</span><Select label="Runtime" value={runtime} items={[{ value: 'docker', label: 'Docker' }, { value: 'podman', label: 'Podman' }, { value: 'podman-rootless', label: 'Podman rootless' }]} onchange={(v) => (runtime = v as AgentRuntime)} /></div>
          <div><span class="lbl">Stacks folder</span><Select label="Stacks folder" value={stacksDir} allowCustom items={[{ value: '/opt/stacks', label: '/opt/stacks' }, { value: '/srv/stacks', label: '/srv/stacks' }]} onchange={(v) => (stacksDir = v)} /></div>
          <div><span class="lbl">Network</span><Select label="Network" value={network} items={[{ value: 'bridge', label: 'Bridge' }, { value: 'host', label: 'Host (sees the host\'s addresses and ports)' }]} onchange={(v) => (network = v as 'bridge' | 'host')} /></div>
          <label><span class="lbl">Host address (optional)</span><input class="field mono" bind:value={agentHostIp} placeholder="192.168.1.11" /></label>
          <label><span class="lbl">Data folder (empty = volume)</span><input class="field mono" bind:value={dataDir} placeholder="/opt/moorage-agent/data" /></label>
          <div><span class="lbl">Image tag</span><Select label="Image tag" value={imageTag || fields?.tag || 'latest'} allowCustom items={[{ value: fields?.tag ?? 'latest', label: (fields?.tag ?? 'latest') + ' (hub)' }, { value: 'latest', label: 'latest' }]} onchange={(v) => (imageTag = v)} /></div>
        </div>
        <div class="tabs" role="tablist">
          {#each [['install', 'Install command'], ['noscript', 'Command without script'], ['compose', 'compose.yaml'], ['run', runtime === 'docker' ? 'docker run' : 'podman run'], ['token', 'Token only']] as [id, label] (id)}
            <button type="button" class="tab" role="tab" aria-selected={installTab === id} onclick={() => (installTab = id as typeof installTab)}>{label}</button>
          {/each}
        </div>
        {#if fieldErr}
          <p class="error-text" role="alert">{fieldErr}</p>
        {:else}
          <div class="snip-head">
            <span class="meta">{installTab === 'install' ? 'Checks Docker or Podman (asks before installing it), writes compose.yaml and starts the agent.' : installTab === 'noscript' ? 'Writes compose.yaml and starts it; nothing else is downloaded.' : installTab === 'token' ? 'For an agent you configure yourself.' : ''}</span>
            <button class="btn btn-ghost" onclick={() => copy(tabText, 'Copied')}><Icon name="copy" /> Copy</button>
          </div>
          <pre class="snip" class:token={installTab === 'token'}>{tabText}</pre>
        {/if}
        {#if copied}<p class="meta ok" role="status">{copied}</p>{/if}

        <AgentSshInstall command={fields ? installCommand(fields) : ''} disabled={!fields || !!fieldErr} />

        <p class="meta">Valid until {new Date(joined.expires).toLocaleString()}. The host appears above as connected once the agent starts.</p>
        <button class="btn" onclick={() => { joined = null; showAdd = false; }}>Done</button>
      </div>
    {/if}
  </section>
  {/if}

  {#if error}<p class="error-text" role="alert">{error}</p>{/if}

  <section class="list" aria-label="Hosts">
    {#if !hosts}
      <div class="row"><SkeletonRows rows={3} /></div>
    {:else if hosts.length === 0}
      <p class="meta row">No hosts yet. Add the first one below.</p>
    {:else}
      {#each hosts as h (h.id)}
        <div class="row">
          <span class="dot {h.connected ? 'up' : 'offline'}"></span>
          <div class="info">
            {#if editing === h.id}
              <form class="rename" onsubmit={(e) => { e.preventDefault(); saveHostEdit(h); }}>
                {#if h.kind === 'agent'}
                  <input class="field" bind:value={editName} maxlength="40" placeholder="Host name" aria-label="Host name" />
                {/if}
                <input
                  class="field mono"
                  bind:value={editIp}
                  placeholder="Primary IP / hostname (e.g. 100.87.100.2)"
                  aria-label="Primary IP or hostname"
                  disabled={h.hostIpFromEnv}
                  title={h.hostIpFromEnv ? 'Set via MOORAGE_HOST_IP environment variable' : 'Used for container port links'}
                />
                <input
                  class="field mono"
                  bind:value={editDomain}
                  placeholder="Base domain (e.g. apps.example.com)"
                  aria-label="Base domain"
                  disabled={h.baseDomainFromEnv}
                  title={h.baseDomainFromEnv ? 'Set via MOORAGE_BASE_DOMAIN environment variable' : 'Prefills template domains on this host'}
                />
                {#if (h.stacksDirs?.length ?? 0) >= 2}
                  <Select
                    label="Default stacks folder"
                    value={editDefaultDir}
                    items={(h.stacksDirs ?? []).map((d) => ({ value: d.path, label: d.path }))}
                    onchange={(v) => (editDefaultDir = v)}
                  />
                {/if}
                <button class="btn btn-primary" disabled={h.kind === 'agent' && !editName.trim()}>Save</button>
                <button type="button" class="btn btn-ghost" onclick={() => (editing = null)}>Cancel</button>
              </form>
            {:else}
              <div class="name">
                <a href={'#/h/' + encodeURIComponent(h.id)} onclick={(e) => { e.preventDefault(); setHost(h.id); }}>{h.name}</a>
                {#if h.kind === 'local'}<span class="tag">This server</span>{/if}
                {#if h.readOnly}<span class="tag ro"><Icon name="lock" /> Read-only</span>{/if}
                {#if h.terminal && !h.readOnly}<span class="tag" title="Shell inside containers; the host shell is the Host terminal action"><Icon name="terminal" /> Container terminal</span>{/if}
              </div>
            {/if}
            <div class="meta details">
              <span class:ok={h.connected}>{seen(h)}</span>
              {#if h.hostIp}<span class="mono">{h.hostIp}</span>{/if}
              {#if (h.addresses?.length ?? 0) > 1}<span title={h.addresses?.map((a) => `${a.label}: ${a.address}`).join('\n')}>+{(h.addresses?.length ?? 1) - 1} more addresses</span>{/if}
              {#if h.baseDomain}<span class="mono">*.{h.baseDomain}</span>{/if}
              {#if h.hostname && h.hostname !== h.name}<span>{h.hostname}</span>{/if}
              {#if engineLabel(h)}<span>{engineLabel(h)}</span>{/if}
              <span title={h.version || (h.kind === 'local' && app.version) ? undefined : 'This host has not reported its version'}>{h.kind === 'local' ? 'Moorage' : 'Agent'} {h.version || (h.kind === 'local' ? app.version : '') || 'unknown'}</span>
              {#if beszelUrl}
                <a class="ext-link" href={beszelUrl} target="_blank" rel="noopener noreferrer">Open in Beszel <Icon name="external" /></a>
              {/if}
              {#if h.stacksDir}
                <span class="mono path" title={h.stacksDirs?.map((d) => `${d.path} (${d.source})`).join('\n') || h.stacksDir}>
                  {h.defaultStacksDir && h.defaultStacksDir !== h.stacksDir ? h.defaultStacksDir : h.stacksDir}{(h.stacksDirs?.length ?? 0) > 1 ? ` (+${(h.stacksDirs?.length ?? 1) - 1})` : ''}
                </span>
              {/if}
            </div>
          </div>
          {#if isAdmin() && editing !== h.id}
            <div class="row-actions">
              {#if h.connected}
                {@const hostTermOk = !!h.locks?.hostTerminal && !h.readOnly}
                <button
                  type="button"
                  class="btn btn-ghost"
                  disabled={!hostTermOk}
                  title={
                    hostTermOk
                      ? 'Open interactive shell in this host OS'
                      : lockTooltip('hostTerminal', 'MOORAGE_HOST_TERMINAL', false, h.locks?.reasons, h.readOnly)
                  }
                  onclick={() => (hostTermTarget = h)}
                >
                  <Icon name={hostTermOk ? 'terminal' : 'lock'} /> Host terminal
                </button>
              {/if}
              <button class="btn btn-ghost" onclick={() => startEdit(h)}>Edit</button>
              <details class="more">
                <summary class="btn btn-ghost" aria-label="More actions for {h.name}">More</summary>
                <div class="menu">
                  {#if h.connected && !h.readOnly}
                    <button class="btn btn-ghost" onclick={(e) => { closeMenu(e); openPrune(h); }}>Disk cleanup</button>
                  {/if}
                  {#if h.connected}<button class="btn btn-ghost" onclick={(e) => { closeMenu(e); portsHost = h; }}>Ports</button>{/if}
                  <button class="btn btn-ghost" onclick={(e) => { closeMenu(e); addrHost = h; }}>Addresses</button>
                  {#if h.kind === 'agent'}
                    <button class="btn btn-ghost danger" onclick={(e) => { closeMenu(e); removing = h; confirmRemove = true; }}>Remove</button>
                  {/if}
                </div>
              </details>
            </div>
          {:else if !isAdmin() && h.connected}
            <div class="row-actions"><button class="btn btn-ghost" onclick={() => (portsHost = h)}>Ports</button></div>
          {/if}
        </div>
      {/each}
    {/if}
  </section>

  {#if portsHost}
    {#key portsHost.id}
      <HostPorts hostId={portsHost.id} hostName={portsHost.name} onClose={() => (portsHost = null)} />
    {/key}
  {/if}
  {#if isAdmin() && addrHost}
    {#key addrHost.id}
      <HostAddresses hostId={addrHost.id} hostName={addrHost.name} onClose={() => (addrHost = null)} onSaved={() => { load(); onChanged(); }} />
    {/key}
  {/if}

  {#if isAdmin() && hostTermTarget}
    {#key hostTermTarget.id}
      <TerminalPanel
        mode="host"
        hostId={hostTermTarget.id}
        hostName={hostTermTarget.name}
        onClose={() => (hostTermTarget = null)}
      />
    {/key}
  {/if}

  {#if isAdmin() && pruneHost}
    <section class="prune-card">
      <div class="head-bar">
        <h2 class="section-title">Disk cleanup · {pruneHost.name}</h2>
        <button type="button" class="btn btn-ghost" onclick={() => (pruneHost = null)}><Icon name="x" /> Close</button>
      </div>
      {#if pruneLoading}
        <SkeletonRows rows={3} compact />
      {:else if pruneData}
        <div class="prune-grid">
          <label class="check">
            <input type="checkbox" bind:checked={pruneOpts.images} />
            <span>Unused images ({pruneData.imagesCount}) · <span class="mono">{formatBytes(pruneData.imagesBytes)}</span></span>
          </label>
          <label class="check">
            <input type="checkbox" bind:checked={pruneOpts.containers} />
            <span>Stopped containers ({pruneData.containersCount}) · <span class="mono">{formatBytes(pruneData.containersBytes)}</span></span>
          </label>
          <label class="check">
            <input type="checkbox" bind:checked={pruneOpts.buildCache} />
            <span>Build cache · <span class="mono">{formatBytes(pruneData.buildCacheBytes)}</span></span>
          </label>
          <label class="check">
            <input type="checkbox" bind:checked={pruneOpts.volumes} />
            <span>Unused volumes ({pruneData.volumesCount}) · <span class="mono">{formatBytes(pruneData.volumesBytes)}</span></span>
          </label>
        </div>
        <div class="wd-actions">
          <span class="meta">Estimated total: <strong class="mono">{formatBytes(pruneData.totalBytes)}</strong></span>
          <span class="grow"></span>
          {#if pruneMsg}<span class="meta ok">{pruneMsg}</span>{/if}
          <button
            type="button"
            class="btn btn-primary"
            disabled={pruneRunning || (!pruneOpts.images && !pruneOpts.containers && !pruneOpts.buildCache && !pruneOpts.volumes)}
            onclick={runPrune}
          >
            {pruneRunning ? 'Cleaning…' : 'Clean up selected'}
          </button>
        </div>
      {/if}
      {#if pruneError}<p class="error-text" role="alert">{pruneError}</p>{/if}
    </section>
  {/if}

  {#if isAdmin()}
    <SystemUpdates primaryBusy={wdDirty || editing !== null} onUpdateAvail={(v) => (sysUpdateAvail = v)} />

    {#if pending.length}
      <section class="pending" aria-label="Open join tokens">
        <h2 class="section-title">Open join tokens</h2>
        <ul class="pending-list">
          {#each pending as t (t.id)}
            <li>
              <div class="pending-copy">
                <strong>{t.name}</strong>
                <span class="meta">{tokenState(t)} · expires {new Date(t.expiresAt).toLocaleString()}</span>
              </div>
              <button type="button" class="btn btn-ghost" disabled={cancelling === t.id} aria-busy={cancelling === t.id}
                aria-label="Cancel join token for {t.name}" onclick={() => cancelToken(t)}>Cancel</button>
            </li>
          {/each}
        </ul>
        <p class="meta">An agent that doesn't connect usually can't reach port {agentPort} of this server: publish it (<code>- "{agentPort}:{agentPort}"</code>) and check the hub address in <code>MOORAGE_HUB</code>. A token whose answer got lost can be used again for 15 minutes, until the agent first connects.</p>
        {#if pendingError}<p class="error-text" role="alert">{pendingError}</p>{/if}
      </section>
    {/if}

    <form class="watchdog" onsubmit={saveWatchdog}>
      <div class="wd-head">
        <div class="wd-summary">
          <h2 class="section-title">Hub watchdog</h2>
          <span class="tag {wdEnabled ? 'ok-tag' : ''}">{wdEnabled ? 'Enabled' : 'Off'}</span>
          {#if wdEnabled}
            <span class="meta">{wdSelectedCount} {wdSelectedCount === 1 ? 'agent' : 'agents'}</span>
          {/if}
        </div>
        <div class="wd-summary">
          <label class="check wd-switch">
            <input type="checkbox" bind:checked={wdEnabled} onchange={() => { wdDirty = true; wdOpen = true; }} />
            <span>{wdEnabled ? 'On' : 'Off'}</span>
          </label>
          <button type="button" class="btn btn-ghost" onclick={() => (wdOpen = !wdOpen)}>
            {wdOpen || wdDirty || wdError ? 'Hide' : 'Configure'}
          </button>
        </div>
      </div>

      {#if wdOpen || wdDirty || wdError}

      <div class="wd-grid">
        <div>
          <span class="lbl">Notification channel</span>
          {#if channels.length === 0}
            <p class="meta">No enabled notification channels yet. <a href="#/notifications">Add one</a> first.</p>
          {:else}
            <Select
              label="Watchdog notification channel"
              value={String(wdChannelId)}
              items={channels.map((ch) => ({ value: String(ch.id), label: `${ch.name} (${ch.kind})` }))}
              onchange={(v) => {
                wdChannelId = Number(v);
                wdDirty = true;
              }}
            />
          {/if}
          <p class="meta">
            This channel's credentials are copied to the watching agents so they can send when the hub is down. Other channels stay on the hub.
          </p>
        </div>
        <div>
          <label class="lbl" for="wd-grace">Alert after hub is unreachable for</label>
          <div class="grace-row">
            <input
              id="wd-grace"
              type="number"
              class="field mono grace-in"
              min="1"
              max="60"
              bind:value={wdGraceMin}
              oninput={() => (wdDirty = true)}
            />
            <span class="meta">minutes (1–60)</span>
          </div>
          <p class="meta">Long enough to ignore a normal hub restart.</p>
        </div>
      </div>

      <div class="wd-agents">
        <span class="lbl">Watching agents</span>
        {#if wdAgents.length === 0}
          <p class="meta">Pair at least one agent above to watch this hub.</p>
        {:else}
          <MultiSelect label="Watching agents" placeholder="No agent watches"
            items={wdAgents.map((a) => {
              const info = agentWatchdogNote(a);
              return { value: a.id, label: a.name, meta: info.canToggle ? info.note : undefined, disabled: info.canToggle ? undefined : info.note };
            })}
            selected={wdAgents.filter((a) => wdSelected[a.id]).map((a) => a.id)}
            onchange={(ids) => {
              wdSelected = Object.fromEntries(wdAgents.map((a) => [a.id, ids.includes(a.id)]));
              wdDirty = true;
            }} />
        {/if}
      </div>

      <div class="wd-maint">
        <span class="lbl">Planned maintenance</span>
        <div class="wd-maint-row">
          {#if wdMaintenanceUntil}
            <span class="tag ro">Paused until {new Date(wdMaintenanceUntil).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}</span>
            <button type="button" class="btn" onclick={() => setMaintenance(0)} disabled={wdMaintBusy}>End pause</button>
          {:else}
            <button type="button" class="btn" onclick={() => setMaintenance(60)} disabled={wdMaintBusy}>Pause for 1 h</button>
            <span class="meta">Silences the watchdog while you upgrade or reboot the hub.</span>
          {/if}
        </div>
      </div>

      {#if wdTestMsg}<p class="meta ok" role="status">{wdTestMsg}</p>{/if}
      {#if wdError}<p class="error-text" role="alert">{wdError}</p>{/if}

      <div class="wd-actions">
        <button
          type="button"
          class="btn"
          onclick={testWatchdog}
          disabled={wdTesting || !wdChannelId || wdAgents.length === 0}
          aria-busy={wdTesting}
        >
          Send test via agent
        </button>
        <span class="grow"></span>
        {#if wdSaveOk}<span class="meta ok"><Icon name="check" /> Saved</span>{/if}
        <button class="btn {wdDirty ? 'btn-primary' : ''}" disabled={wdSaving} aria-busy={wdSaving}>Save watchdog</button>
      </div>

      <p class="meta wd-foot">
        Quorum: majority of watching agents (1 decides alone, 2 require both). Single-agent disconnect sends a normal host-offline alert.
      </p>
      {/if}
    </form>
  {/if}
</div>

<Confirm bind:open={confirmRemove} title="Remove {removing?.name}?" danger confirmLabel="Remove host"
  body="The agent is disconnected and its certificate stops working. Stacks on that host keep running. To add it again, create a new join token and set it as MOORAGE_JOIN_TOKEN on the agent: it pairs again on its own."
  onConfirm={remove} />

<style>
  .hosts {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 18px;
  }
  /* patch 7: sections are flat rows in the panel, split by hairlines */
  .hosts > section + section,
  .hosts > form {
    border-top: 1px solid var(--rope);
    padding-top: 16px;
  }
  .hosts > .head {
    border-top: 0;
    padding-top: 0;
  }
  .ext-link {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 12px;
    font-weight: 500;
    color: var(--primary-text);
  }
  .head {
    padding: 2px 2px 0;
  }
  .head-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
  }
  .wd-summary {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .ok-tag {
    background: color-mix(in srgb, var(--afloat) 16%, transparent);
    color: var(--afloat);
  }
  .prune-card {
    display: grid;
    gap: 8px;
  }
  .prune-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(220px, 100%), 1fr));
    gap: 8px;
  }
  .title {
    font-size: 21px;
    font-weight: 500;
    letter-spacing: -0.01em;
  }
  .list {
    padding: 0;
  }
  /* one compact row per host — status, name, meta, quiet actions right */
  .row {
    display: flex;
    align-items: center;
    gap: 11px;
    min-height: 46px;
    padding: 7px 10px;
    margin: 0 -10px;
    border-radius: var(--r-md);
  }
  .row:hover {
    background: var(--well);
  }
  .more {
    position: relative;
  }
  .more summary {
    list-style: none;
    cursor: pointer;
  }
  .more summary::-webkit-details-marker {
    display: none;
  }
  .menu {
    position: absolute;
    right: 0;
    top: 100%;
    z-index: 5;
    display: grid;
    min-width: min(160px, calc(100vw - 32px));
    max-width: min(320px, calc(100vw - 32px));
    padding: 4px;
    background: var(--pier-raised);
    border-radius: var(--r-card);
    box-shadow: var(--lift-raised);
  }
  .menu .btn {
    justify-content: flex-start;
  }
  .row + .row {
    border-top: 1px solid var(--rope);
  }
  .dot.offline {
    background: var(--becalmed);
  }
  .info {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .name {
    display: flex;
    align-items: center;
    gap: 6px;
    flex: 0 1 auto;
    min-width: 0;
    font-weight: 500;
    white-space: nowrap;
  }
  .name a {
    color: var(--foam);
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .tag {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 20px;
    font-size: 11px;
    font-weight: 500;
    padding: 0 7px;
    border-radius: 999px;
    background: var(--becalmed-wash);
    color: var(--mist);
  }
  .tag.ro {
    background: var(--signal-wash);
    color: var(--signal-text);
  }
  .details {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 2px 12px;
    font-size: 12px;
    white-space: nowrap;
    flex-wrap: wrap;
  }
  .details > * {
    flex: none;
  }
  .details .mono.path {
    flex: 0 1 auto;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .details .ok {
    color: var(--afloat-text);
  }
  .row-actions {
    display: flex;
    flex: none;
    gap: 2px;
  }
  .row-actions .btn {
    height: 29px;
    padding: 0 11px;
    font-size: 12.5px;
  }
  .danger {
    color: var(--adrift-text);
  }
  .rename {
    display: flex;
    flex: 1;
    gap: 6px;
    flex-wrap: wrap;
  }
  .rename .field {
    max-width: 240px;
  }
  .add {
    display: grid;
    gap: 10px;
  }
  .pending {
    display: grid;
    gap: 8px;
  }
  .pending-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 1px;
  }
  .pending-list li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 6px 0;
    border-bottom: 1px solid var(--rope);
    flex-wrap: wrap;
  }
  .pending-list li:last-child {
    border-bottom: 0;
  }
  .pending-copy {
    display: grid;
    gap: 2px;
    min-width: 0;
  }
  .addform,
  .joined {
    display: grid;
    gap: 8px;
  }
  .addrow {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }
  .addrow .field {
    flex: 1;
    min-width: 180px;
    max-width: 320px;
  }
  .lbl {
    font-size: 12px;
    font-weight: 500;
    color: var(--mist);
  }
  .joined .lbl {
    margin-top: 6px;
  }
  .check {
    display: flex;
    gap: 10px;
    align-items: center;
    font-size: 13px;
    color: var(--mist);
    margin-top: 4px;
    cursor: pointer;
  }
  .check input {
    accent-color: var(--primary);
    width: 16px;
    height: 16px;
  }
  .fields {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(200px, 100%), 1fr));
    gap: 8px;
    margin: 8px 0;
  }
  .fields label,
  .fields > div {
    display: grid;
    gap: 4px;
  }
  .snip-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-top: 6px;
  }
  .snip {
    margin: 0;
    padding: 10px 12px;
    background: var(--well);
    border-radius: var(--r-md);
    font: 12px/1.6 var(--mono);
    color: var(--mist);
    overflow-x: auto;
    white-space: pre;
  }
  .snip.token {
    white-space: pre-wrap;
    word-break: break-all;
  }
  .ok {
    color: var(--afloat-text);
  }
  .joined .btn:last-child {
    justify-self: start;
    margin-top: 4px;
  }
  .watchdog {
    display: grid;
    gap: 12px;
  }
  .wd-head {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 16px;
    flex-wrap: wrap;
  }
  .wd-head .meta {
    max-width: 64ch;
    margin-top: 4px;
  }
  .wd-switch {
    font-weight: 500;
    color: var(--foam);
    margin-top: 0;
  }
  .wd-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 14px;
  }
  .wd-grid > div,
  .wd-agents,
  .wd-maint {
    display: grid;
    gap: 6px;
    align-content: start;
  }
  .grace-row {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .grace-in {
    width: 88px;
  }
  .wd-maint-row {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .wd-actions {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .grow {
    flex: 1;
  }
  .wd-foot {
    border-top: 1px solid var(--rope);
    padding-top: 12px;
  }

  @media (max-width: 900px) {
    /* meta drops to its own line instead of squeezing the name/actions */
    .info {
      flex-wrap: wrap;
      row-gap: 2px;
    }
    .details {
      flex-basis: 100%;
      flex-wrap: wrap;
      white-space: normal;
      row-gap: 2px;
    }
  }
  @media (max-width: 767px) {
    .wd-grid {
      grid-template-columns: minmax(0, 1fr);
    }
    .row {
      flex-wrap: wrap;
      padding: 8px 12px;
    }
    .row-actions {
      width: 100%;
      padding-left: 18px;
    }
  }
</style>
