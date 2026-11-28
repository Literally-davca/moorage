<script lang="ts">
  import { dismiss } from '../lib/dismiss';
  import ProblemsCard from './ProblemsCard.svelte';
  import SnapshotsPanel from './SnapshotsPanel.svelte';
  import {
    api,
    formatBytes,
    statusLabel,
    type Anchor,
    type AutoRollback,
    type Check,
    type ImageCheckRow,
    type ImagePolicy,
    type ImageStatus,
    type ImageUpdate,
    type NodeUpdateStatus,
    type Op,
    type Stack,
    type StackImages,
    type Stat,
  } from '../lib/api';
  import { app, canEdit, currentHost, go, isAdmin, userPrefs } from '../lib/state.svelte';
  import Icon from '../lib/Icon.svelte';
  import AltUrls from '../lib/AltUrls.svelte';
  import ComposeEditor from '../lib/ComposeEditor.svelte';
  import EnvEditor from '../lib/EnvEditor.svelte';
  import Confirm from '../lib/Confirm.svelte';
  import SetupHint from '../lib/SetupHint.svelte';
  import QrLink from '../lib/QrLink.svelte';
  import StackFiles from './StackFiles.svelte';
  import { chat as assistantChat, ask as askAssistant } from '../lib/assistantStore.svelte';
  import { notice } from '../lib/pageNotices.svelte';
  import LogViewer from './LogViewer.svelte';
  import OpPanel from './OpPanel.svelte';
  import TerminalPanel from './TerminalPanel.svelte';
  import HistoryView from './HistoryView.svelte';
  import StackDeps from './StackDeps.svelte';
  import Strip from '../lib/Strip.svelte';
  import MetricChart from '../lib/MetricChart.svelte';
  import GitPanel from './GitPanel.svelte';
  import MovePanel from './MovePanel.svelte';
  let moveOpen = $state(false); // M21K
  // M21G: compose comes from Git, so the editor is read-only (.env stays editable)
  let gitLinked = $state(false);
  import { checkStatusLabel, pct } from '../lib/checks';
  import { untilText } from '../lib/maintenance';
  import type { ActiveMaintenance, DeployStrategy, LintIssue, LintResult } from '../lib/api';
  import { untrack } from 'svelte';

  let { name, onChanged }: { name: string; onChanged: () => void } = $props();

  let stack = $state<Stack | null>(null);
  let loadError = $state('');
  let autoRollbacks = $state<AutoRollback[]>([]);

  $effect(() => {
    const h = app.host;
    const st = name;
    api.autoRollbacks()
      .then((list) => {
        autoRollbacks = list.filter((r) => r.hostId === h && r.stack === st);
      })
      .catch(() => (autoRollbacks = []));
  });

  async function ackAutoRollback(id: number) {
    try {
      await api.ackAutoRollback(id);
      autoRollbacks = autoRollbacks.filter((r) => r.id !== id);
    } catch {
      /* ignore */
    }
  }
  // A link to the timeline (#/h/<host>/stacks/<name>/history?at=…) opens the History tab.
  const routeTab = $derived(app.route.page === 'stack' ? app.route.tab : undefined);
  const routeAt = $derived(app.route.page === 'stack' ? app.route.at : undefined);
  // M21D (stack D, "Logbook first"): the Logbook opens by default; stacks without one
  // (not managed by Moorage) fall back to Containers once loaded.
  let tab = $state<'overview' | 'compose' | 'logs' | 'deps' | 'history' | 'snapshots' | 'files'>('history');
  $effect(() => {
    // primitives only: the effect re-runs when the link changes, never on a poll
    if (routeTab === 'history' || routeAt) untrack(() => (tab = 'history'));
  });
  let stats = $state<Record<string, Stat>>({});
  // One line under the table says why some values show "–" (the same reason for every row on a host).
  const statNote = $derived(
    [...new Set(Object.values(stats).flatMap((s) => [s.cpuNote, s.memNote]).filter(Boolean))].join(' '),
  );
  let op = $state<Op | null>(null);
  let actionError = $state('');
  let menuOpen = $state(false);

  // editor drafts are separate from the polled stack so polling never overwrites typing
  let draftCompose = $state('');
  let draftEnv = $state('');
  let savedCompose = $state('');
  let savedEnv = $state('');
  let saving = $state(false);
  let saveError = $state('');
  let saveOk = $state(false);
  // Problems card (M18F): problem count per container name for the row badges
  let problemCounts = $state<Record<string, number>>({});
  // M18E: what the last save generated into .env (names and kinds, no secrets)
  let generatedNote = $state(untrackNote());
  function untrackNote() {
    const n = app.generatedNote;
    app.generatedNote = '';
    return n;
  }
  let validation = $state('');
  let issues = $state<LintIssue[]>([]);
  // Literal environment values move to .env on save; keys .env has with another value wait
  // for the admin's answer.
  let envConflicts = $state<LintResult | null>(null);
  let strategy = $state<DeployStrategy>('standard');
  let deployMenu = $state(false);

  let health = $state<{ checks: Check[]; anchors: Anchor[] } | null>(null);
  let imgInfo = $state<StackImages | null>(null);
  let checkingImgs = $state(false);
  let updatingImgs = $state(false);
  let rollingBack = $state(false);
  let changingTag = $state('');
  let imgMsg = $state<{ ok: boolean; text: string } | null>(null);
  let confirmDown = $state(false);
  let confirmDelete = $state(false);
  let confirmMoveAddons = $state(false);
  let confirmActionOpen = $state(false);
  let confirmAction = $state<{ title: string; confirmLabel: string; body: string; fn: () => Promise<void> } | null>(null);
  let movingAddons = $state(false);
  let coolifyBusy = $state(false);
  let coolifyEnvLoaded = $state(false);
  let coolifyEnvText = $state('');
  let coolifyEnvSaving = $state(false);
  let coolifyEnvMsg = $state('');

  const isCoolify = $derived(!!stack?.coolifyUuid);
  const canCoolifyControl = $derived(isCoolify && isAdmin() && !currentHost()?.readOnly);

  async function runCoolify(action: string, force = false) {
    if (!stack?.coolifyUuid) return;
    coolifyBusy = true;
    actionError = '';
    try {
      await api.coolifyAction(stack.coolifyUuid, action, { force, type: stack.coolifyType });
      await load();
      onChanged();
    } catch (e) {
      actionError = (e as Error).message;
    } finally {
      coolifyBusy = false;
    }
  }

  async function loadCoolifyEnvs() {
    if (!stack?.coolifyUuid || coolifyEnvLoaded) return;
    try {
      const r = await api.coolifyGetEnvs(stack.coolifyUuid);
      coolifyEnvText = r.env;
      coolifyEnvLoaded = true;
    } catch {
      /* ignore if API not configured */
    }
  }

  async function saveCoolifyEnvs(redeploy: boolean) {
    if (!stack?.coolifyUuid) return;
    coolifyEnvSaving = true;
    coolifyEnvMsg = '';
    actionError = '';
    try {
      await api.coolifyPutEnvs(stack.coolifyUuid, coolifyEnvText, redeploy);
      coolifyEnvMsg = redeploy ? 'Saved and triggered Coolify redeploy.' : 'Variables saved in Coolify.';
    } catch (e) {
      actionError = (e as Error).message;
    } finally {
      coolifyEnvSaving = false;
    }
  }
  let historyRefresh = $state(0); // bumped when an operation ends, so History shows it
  let activeTerm = $state<{ containerId: string; containerName: string; service: string } | null>(null);

  const dirty = $derived(draftCompose !== savedCompose || draftEnv !== savedEnv);
  const editable = $derived(!!stack?.managed && canEdit());
  const canTerminal = $derived(isAdmin() && !!currentHost()?.terminal && !currentHost()?.readOnly);
  const terminalHint = $derived(
    currentHost()?.readOnly
      ? 'Host is read-only (MOORAGE_READ_ONLY=true)'
      : 'Set MOORAGE_TERMINAL=true on this host to enable container terminal',
  );
  const exitInfo = $derived.by(() => {
    const failed = stack?.containers.find((c) => c.exitCode !== undefined && c.exitCode !== 0);
    return failed ? `exit ${failed.exitCode}` : '';
  });

  async function load(first = false) {
    try {
      const s = await api.stack(name);
      stack = s;
      loadError = '';
      if (first && tab === 'history' && !s.managed && !s.coolifyUuid) tab = 'overview';
      if (first || (!dirty && (s.compose !== savedCompose || s.env !== savedEnv))) {
        draftCompose = savedCompose = s.compose;
        draftEnv = savedEnv = s.env;
      }
    } catch (e) {
      loadError = (e as Error).message;
    }
  }

  async function loadStats() {
    if (!stack || stack.running === 0) {
      stats = {};
      return;
    }
    try {
      const list = await api.stats(name);
      stats = Object.fromEntries(list.map((s) => [s.id, s]));
    } catch {
      /* stats are best effort */
    }
  }

  let maint = $state<ActiveMaintenance | null>(null);
  async function loadMaint() {
    try {
      maint = (await api.stackMaintenance(name)).active ?? null;
    } catch {
      maint = null; // older hub API or offline: no pill
    }
  }

  async function loadHealth() {
    try {
      health = await api.health(name);
    } catch {
      health = null;
    }
  }

  async function loadImages() {
    try {
      imgInfo = await api.stackImages(name);
    } catch {
      /* best effort */
    }
    if (stack?.self && isAdmin()) void loadSelfNode();
  }

  const assistantOn = $derived(!!assistantChat.info?.enabled && !!assistantChat.info?.configured);

  // M19C: Moorage's own stack updates through Moorage updates (signed release, helper
  // with rollback), so its image row offers Update Moorage instead of Update now.
  let selfNode = $state<NodeUpdateStatus | null>(null);
  let updatingSelf = $state(false);
  async function loadSelfNode() {
    try {
      const ov = await api.systemUpdates();
      const h = currentHost();
      const id = !h || h.kind === 'local' ? 'hub' : h.id;
      selfNode = ov.nodes.find((n) => n.id === id || (id === 'hub' && n.kind !== 'agent')) ?? null;
    } catch {
      selfNode = null;
    }
  }
  const selfPendingImage = $derived(
    !!imgInfo?.services.some((s) => s.status === 'update-available' || s.status === 'pulled-not-applied'),
  );
  async function updateMoorage() {
    if (!selfNode) return;
    updatingSelf = true;
    imgMsg = null;
    try {
      const res = await api.applySystemUpdates([selfNode.id]);
      if (res.restartingHub || ownHub) void waitForMoorage();
      else selfMsg = `Updating Moorage on this host to ${selfNode.latest}: the agent restarts and reconnects within a minute.`;
    } catch (e) {
      imgMsg = { ok: false, text: (e as Error).message };
    } finally {
      updatingSelf = false;
    }
  }

  async function setImgPolicy(policy: ImagePolicy) {
    if (!imgInfo) return;
    imgMsg = null;
    try {
      await api.saveStackImagePolicy(name, policy);
      imgInfo.policy = policy;
    } catch (e) {
      imgMsg = { ok: false, text: (e as Error).message };
    }
  }

  async function checkImagesNow() {
    checkingImgs = true;
    imgMsg = null;
    try {
      await api.checkStackImages(name);
      await loadImages();
    } catch (e) {
      imgMsg = { ok: false, text: (e as Error).message };
    } finally {
      checkingImgs = false;
    }
  }

  async function updateImagesNow() {
    updatingImgs = true;
    imgMsg = null;
    try {
      // The hub returns the operation at once; its output shows in the op panel, and the
      // update record + re-check land a moment after it ends (see the op panel's onDone).
      op = await api.updateStackImages(name);
      onChanged();
    } catch (e) {
      imgMsg = { ok: false, text: (e as Error).message };
    } finally {
      updatingImgs = false;
    }
  }

  async function changeTagTo(svc: ImageCheckRow, newTag: string) {
    changingTag = `${svc.service}:${newTag}`;
    imgMsg = null;
    try {
      const res = await api.changeStackImageTag(name, svc.service, svc.ref, newTag);
      await load(true);
      await loadImages();
      if (res.op) {
        op = res.op;
      }
      onChanged();
    } catch (e) {
      const msg = (e as Error).message;
      imgMsg = { ok: false, text: msg };
      if (msg.includes('Edit compose.yaml manually')) {
        tab = 'compose';
        saveError = msg;
      }
    } finally {
      changingTag = '';
    }
  }

  async function rollbackUpdate(upd: ImageUpdate) {
    rollingBack = true;
    imgMsg = null;
    try {
      op = await api.rollbackStackImages(name, upd.id);
      await loadImages();
      onChanged();
    } catch (e) {
      imgMsg = { ok: false, text: (e as Error).message };
    } finally {
      rollingBack = false;
    }
  }

  function imgStatusLabel(s: ImageCheckRow): string {
    switch (s.status) {
      case 'up-to-date':
        return 'Up to date';
      case 'update-available':
        return 'Update available';
      case 'pulled-not-applied':
        return 'Pulled, not applied';
      case 'pinned':
        return 'Pinned digest';
      case 'built':
        return 'Built locally';
      case 'local-only':
        return 'Local image only';
      case 'unsupported':
        return s.error || 'Update the agent to check images';
      case 'unreachable':
        return s.error ? `Unreachable (${s.error})` : 'Unreachable';
      default:
        return s.status || 'Not checked';
    }
  }

  function imgBadgeClass(st: ImageStatus): string {
    switch (st) {
      case 'up-to-date':
        return 'ok';
      case 'update-available':
      case 'pulled-not-applied':
        return 'warn';
      case 'unreachable':
      case 'unsupported':
        return 'bad';
      default:
        return 'neutral';
    }
  }

  // Services whose image changed; an update lists every service of the stack.
  function changedServices(u: ImageUpdate) {
    return (u.services ?? []).filter((s) => (s.oldDigest || s.oldId) !== (s.newDigest || s.newId));
  }

  function shortDigest(d?: string): string {
    if (!d) return '';
    return d.replace(/^sha256:/, '').slice(0, 7);
  }

  function shortUrlLabel(raw: string): string {
    try {
      const u = new URL(raw);
      const path = u.pathname === '/' ? '' : u.pathname.replace(/\/+$/, '');
      return u.host + path;
    } catch {
      return raw.replace(/^https?:\/\//, '');
    }
  }

  $effect(() => {
    load(true).then(loadStats);
    loadHealth();
    loadImages();
    loadMaint();
    let n = 0;
    const t = setInterval(() => {
      if (document.hidden) return;
      load();
      if (tab === 'overview' || tab === 'history') loadStats();
      if (++n % 3 === 0) {
        loadHealth();
        loadImages();
        loadMaint();
      }
    }, 5000);
    return () => clearInterval(t);
  });

  // live validation and lint while editing (debounced); the saved file is linted too
  $effect(() => {
    const c = draftCompose;
    const e = draftEnv;
    if (!editable || !c) {
      validation = '';
      issues = [];
      return;
    }
    const unchanged = c === savedCompose && e === savedEnv;
    const t = setTimeout(async () => {
      try {
        const r = await api.validate(name, c, e);
        issues = r.issues ?? [];
        validation = r.ok || unchanged ? '' : (r.error ?? '');
      } catch {
        /* ignore while typing */
      }
    }, unchanged ? 50 : 600);
    return () => clearTimeout(t);
  });

  $effect(() => {
    const n = name;
    void app.host;
    api.stackStrategy(n).then((r) => (strategy = r.strategy)).catch(() => (strategy = 'standard'));
  });
  async function setStrategy(v: DeployStrategy) {
    deployMenu = false;
    try {
      await api.setStackStrategy(name, v);
      strategy = v;
    } catch (e) {
      actionError = (e as Error).message;
    }
  }
  async function deploy(once?: DeployStrategy) {
    deployMenu = false;
    actionError = '';
    try {
      op = await api.action(name, 'up', once);
      onChanged();
    } catch (e) {
      actionError = (e as Error).message;
    }
  }
  // Docker outside the stacks folder (MOORAGE_MANAGE_EXTERNAL on the host)
  const manageExternal = $derived(!!currentHost()?.locks?.manageExternal && isAdmin() && !currentHost()?.readOnly);
  // MOORAGE_MANAGE_EXTERNAL is on but the compose folder isn't mounted into Moorage: the
  // sandbox stays, so the stack keeps Start/Stop/Restart only. The hint names the exact
  // bind mount (same path inside and outside) to add to Moorage's compose.yaml.
  const externalMountLine = $derived.by(() => {
    const dir = stack?.location?.trim() ?? '';
    if (!dir) return '';
    const vol = `${dir}:${dir}`;
    return /[\s:#"']/.test(dir) || dir.startsWith('-') ? `- "${vol.replace(/"/g, '\\"')}"` : `- ${vol}`;
  });
  async function runExternal(action: string) {
    actionError = '';
    try {
      op = await api.externalAction(name, action);
      onChanged();
    } catch (e) {
      actionError = (e as Error).message;
    }
  }

  async function run(action: string) {
    actionError = '';
    menuOpen = false;
    try {
      op = await api.action(name, action);
      onChanged();
    } catch (e) {
      actionError = (e as Error).message;
    }
  }

  function maybeConfirm(title: string, confirmLabel: string, body: string, fn: () => Promise<void>) {
    if (userPrefs().confirmActions === 'all') {
      confirmAction = { title, confirmLabel, body, fn };
      confirmActionOpen = true;
    } else {
      void fn();
    }
  }

  // Moorage's own stack: Restart and Apply & restart take this node down for a moment.
  // On the hub's own host the page waits for Moorage to answer again and reloads.
  let selfMsg = $state('');
  const ownHub = $derived(currentHost()?.kind === 'local');
  async function waitForMoorage() {
    selfMsg = 'Moorage is restarting… this page reloads when it is back.';
    let sawDown = false;
    const initialBoot = app.bootId;
    const until = Date.now() + 3 * 60 * 1000;
    while (Date.now() < until) {
      await new Promise((r) => setTimeout(r, 2000));
      try {
        const s = await api.session();
        if (s.bootId && initialBoot && s.bootId !== initialBoot) {
          location.reload();
          return;
        }
        if (sawDown) {
          location.reload();
          return;
        }
      } catch {
        sawDown = true;
      }
    }
    selfMsg = sawDown
      ? 'Moorage did not come back within 3 minutes. Check the host; a failed change is rolled back automatically.'
      : 'Moorage kept running: nothing needed a restart.';
  }
  async function selfRestart() {
    await run('restart');
    if (!actionError && ownHub) void waitForMoorage();
    else if (!actionError) selfMsg = 'The agent restarts and reconnects within a minute.';
  }
  async function selfApply() {
    actionError = '';
    saveError = '';
    try {
      await api.selfApply(name, draftCompose, draftEnv);
      savedCompose = draftCompose;
      savedEnv = draftEnv;
      if (ownHub) void waitForMoorage();
      else selfMsg = 'Applying: the agent restarts and reconnects within a minute. A change that breaks it is rolled back.';
    } catch (e) {
      actionError = (e as Error).message;
    }
  }

  async function save(overwrite?: boolean) {
    saving = true;
    saveError = '';
    saveOk = false;
    try {
      if (overwrite === undefined) {
        const moved = await api.extractEnv(name, draftCompose, draftEnv);
        if (moved.changed) {
          draftCompose = moved.compose;
          draftEnv = moved.env;
        }
        if (moved.conflicts?.length) {
          envConflicts = moved;
          return;
        }
      } else if (overwrite) {
        const moved = await api.extractEnv(name, draftCompose, draftEnv, true);
        draftCompose = moved.compose;
        draftEnv = moved.env;
      }
      envConflicts = null;
      const saved = await api.save(name, draftCompose, draftEnv);
      generatedNote = saved?.generatedNote ?? '';
      if (saved?.generatedNote) {
        draftCompose = saved.compose;
        draftEnv = saved.env;
      }
      savedCompose = draftCompose;
      savedEnv = draftEnv;
      saveOk = true;
      setTimeout(() => (saveOk = false), 2500);
    } catch (e) {
      saveError = (e as Error).message;
    } finally {
      saving = false;
    }
  }

  async function del() {
    try {
      await api.remove(name);
      onChanged();
      go('');
    } catch (e) {
      actionError = (e as Error).message;
    }
  }

  async function moveToAddons() {
    movingAddons = true;
    actionError = '';
    try {
      await api.moveStackToAddons(name);
      onChanged();
      go('stacks/add-ons');
    } catch (e) {
      actionError = (e as Error).message;
    } finally {
      movingAddons = false;
    }
  }

  function since(unix: number): string {
    const s = Math.max(0, Date.now() / 1000 - unix);
    if (s < 3600) return `${Math.round(s / 60)} min`;
    if (s < 86400) return `${Math.round(s / 3600)} h`;
    return `${Math.round(s / 86400)} d`;
  }
</script>

<svelte:window onkeydown={(e) => {
  if ((e.ctrlKey || e.metaKey) && e.key === 's' && tab === 'compose' && editable) { e.preventDefault(); if (dirty && !validation) save(); }
}} />

{#if loadError && !stack}
  <section class="card card-pad">
    <h1 class="title">{name}</h1>
    <p class="error-text" style="margin-top:8px">{loadError}</p>
  </section>
{:else if !stack}
  <section class="card card-pad" aria-busy="true">
    <div class="skeleton" style="height:22px;width:220px"></div>
    <div class="skeleton" style="height:12px;width:140px;margin-top:12px"></div>
  </section>
{:else}
  <div class="stackview">
    {#if autoRollbacks.length > 0}
      <section class="card card-pad" style="box-shadow:inset 3px 0 0 var(--signal)" role="alert">
        {#each autoRollbacks as rb (rb.id)}
          <div style="display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap">
            <div style="display:flex;align-items:flex-start;gap:10px">
              <Icon name="alert" />
              <div>
                <strong>Auto-rollback triggered ({new Date(rb.at).toLocaleString()})</strong>
                <div class="meta">Check <code>{rb.checkName}</code> failed after auto-update ({rb.reason}). Rolled back and switched update policy to notify.</div>
              </div>
            </div>
            {#if canEdit()}
              <button type="button" class="btn" onclick={() => ackAutoRollback(rb.id)}>Acknowledge</button>
            {/if}
          </div>
        {/each}
      </section>
    {/if}

    <section class="card card-pad head">
      <div class="head-row">
        <div class="ident">
          <h1 class="title">{stack.displayName || stack.name}</h1>
          <div class="sub">
            <span class="badge {stack.status}">
              <span class="dot {stack.status}"></span>{stack.coolifyDeploying ? 'Deploying (Coolify)…' : statusLabel[stack.status]}{exitInfo && stack.status !== 'up' ? ` · ${exitInfo}` : ''}
            </span>
            <span class="meta num">{stack.running}/{stack.total} running</span>
            {#if stack.coolifyType}
              <span class="badge info">{stack.coolifyType}{stack.coolifyPr ? ` · ${stack.coolifyPr}` : ''}</span>
            {/if}
            {#if stack.coolifyProject}
              <span class="meta">{stack.coolifyProject}{stack.coolifyEnv ? ` (${stack.coolifyEnv})` : ''}</span>
            {/if}
            {#if stack.displayName && stack.displayName !== stack.name}
              <span class="meta mono" title="Immutable UUID">{stack.name}</span>
            {/if}
            {#if stack.coolifyUrl}
              <a class="head-url" href={stack.coolifyUrl} target="_blank" rel="noopener noreferrer">
                <Icon name="external" /> <span>Open in Coolify</span>
              </a>
            {/if}
            {#if maint}
              <a class="badge maintenance" href={`#/maintenance/${maint.id}`} title={maint.title}>
                <Icon name="tool" /> Maintenance until {untilText(maint.until)}
              </a>
            {/if}

            {#if !stack.managed}
              <span class="meta ro"><Icon name="lock" /> Read-only</span>
            {/if}
            {#if stack.urls?.length}
              {#each stack.urls.slice(0, 3) as u (u)}
                <a class="head-url" href={u} target="_blank" rel="noopener noreferrer" title={u}>
                  <Icon name="external" /> <span>{shortUrlLabel(u)}</span>
                </a>
                <QrLink url={u} />
              {/each}
              <AltUrls urls={stack.altUrls} />
            {/if}
          </div>
        </div>

        {#if editable && stack.self}
          <div class="actions">
            <button
              class="btn"
              onclick={() =>
                maybeConfirm(
                  `Restart ${stack?.displayName || stack?.name}?`,
                  'Restart',
                  'This restarts Moorage temporarily and reloads the page once it reconnects.',
                  selfRestart,
                )}
              disabled={stack.busy || stack.running === 0}><Icon name="refresh" /> Restart</button
            >
            <button
              class="btn btn-primary"
              class:pulse-attention={stack.selfPending}
              onclick={() =>
                maybeConfirm(
                  'Apply changes & restart Moorage?',
                  'Apply & restart',
                  stack?.selfRollback === false
                    ? 'Saves compose.yaml/.env and recreates Moorage. Rollback is not available: the saved files differ from what runs and no earlier working configuration is known, so a change that breaks Moorage stays until you fix it on the host (docs/self-stack.md).'
                    : 'Saves compose.yaml/.env and recreates Moorage. If Moorage fails to come back healthy, the configuration it runs now is put back.',
                  selfApply,
                )}
              disabled={stack.busy || !!validation}
              title="Save the files and recreate Moorage; rolled back if it doesn't come back"><Icon name="play" /> Apply & restart</button
            >
            <div class="more" use:dismiss={() => (menuOpen = false)}>
              <button class="btn btn-icon" onclick={() => (menuOpen = !menuOpen)} aria-label="More actions" aria-expanded={menuOpen}><Icon name="dots" /></button>
              {#if menuOpen}
                <div class="menu card" role="menu">
                  <button role="menuitem" onclick={() => run('pull')}><Icon name="download" /> Pull images only</button>
                </div>
              {/if}
            </div>
          </div>
        {:else if editable}
          <div class="actions">
            <button
              class="btn"
              onclick={() =>
                maybeConfirm(
                  `Restart ${stack?.displayName || stack?.name}?`,
                  'Restart',
                  'Restarts all containers in this stack.',
                  () => run('restart'),
                )}
              disabled={stack.busy || stack.running === 0}><Icon name="refresh" /> Restart</button
            >
            <button
              class="btn"
              onclick={() =>
                maybeConfirm(
                  `Stop ${stack?.displayName || stack?.name}?`,
                  'Stop',
                  'Stops running containers in this stack (networks and containers stay until started again).',
                  () => run('stop'),
                )}
              disabled={stack.busy || stack.running === 0}><Icon name="stop" /> Stop</button
            >
            <div class="split" use:dismiss={() => (deployMenu = false)}>
              <button class="btn {dirty && tab === 'compose' ? '' : 'btn-primary'} split-main" onclick={() => deploy()} disabled={stack.busy}
                title={dirty ? 'Save your changes first to deploy them' : strategy === 'rolling' ? 'Rolling / safe-swap deploy' : 'Recreate what changed'}>
                <Icon name="play" /> Deploy{#if strategy === 'rolling'}<span class="strat">rolling</span>{/if}
              </button>
              <button class="btn {dirty && tab === 'compose' ? '' : 'btn-primary'} split-arrow" aria-label="Deploy options" aria-expanded={deployMenu}
                onclick={() => (deployMenu = !deployMenu)} disabled={stack.busy}><Icon name="chevronDown" /></button>
              {#if deployMenu}
                <div class="menu card" role="menu">
                  <button role="menuitem" onclick={() => deploy('standard')}><Icon name="play" /> Deploy once: standard recreate</button>
                  <button role="menuitem" onclick={() => deploy('rolling')}><Icon name="swap" /> Deploy once: rolling / safe-swap</button>
                  <hr />
                  <span class="menu-label">Strategy of this stack (also for image updates)</span>
                  <button role="menuitemradio" aria-checked={strategy === 'standard'} onclick={() => setStrategy('standard')}>
                    <Icon name={strategy === 'standard' ? 'check' : 'x'} /> Standard recreate
                  </button>
                  <button role="menuitemradio" aria-checked={strategy === 'rolling'} onclick={() => setStrategy('rolling')}>
                    <Icon name={strategy === 'rolling' ? 'check' : 'x'} /> Rolling / safe-swap with auto-rollback
                  </button>
                </div>
              {/if}
            </div>
            <div class="more" use:dismiss={() => (menuOpen = false)}>
              <button class="btn btn-icon" onclick={() => (menuOpen = !menuOpen)} aria-label="More actions" aria-expanded={menuOpen}><Icon name="dots" /></button>
              {#if menuOpen}
                <div class="menu card" role="menu">
                  <button role="menuitem" onclick={() => run('update')}><Icon name="cloudDown" /> Update images</button>
                  <button role="menuitem" onclick={() => run('pull')}><Icon name="download" /> Pull images only</button>
                  {#if !stack.self && stack.name !== 'add-ons'}
                    <button role="menuitem" onclick={() => { menuOpen = false; confirmMoveAddons = true; }} disabled={movingAddons || stack.busy}>
                      <Icon name="puzzle" /> Move to add-ons
                    </button>
                  {/if}
                  {#if !stack.self && stack.name !== 'add-ons' && app.hosts.length > 1}
                    <button role="menuitem" onclick={() => { menuOpen = false; moveOpen = true; }} disabled={stack.busy}>
                      <Icon name="swap" /> Move to host…
                    </button>
                  {/if}
                  <hr />
                  <button role="menuitem" class="danger" onclick={() => { menuOpen = false; confirmDown = true; }}><Icon name="power" /> Down</button>
                  <button role="menuitem" class="danger" onclick={() => { menuOpen = false; confirmDelete = true; }}><Icon name="trash" /> Delete stack</button>
                </div>
              {/if}
            </div>
          </div>
        {:else if canCoolifyControl}
          <div class="actions">
            <button class="btn" onclick={() => runCoolify('restart')} disabled={coolifyBusy}><Icon name="refresh" /> Restart</button>
            <button class="btn" onclick={() => runCoolify('stop')} disabled={coolifyBusy || stack.running === 0}><Icon name="stop" /> Stop</button>
            <button class="btn" onclick={() => runCoolify('start')} disabled={coolifyBusy}><Icon name="play" /> Start</button>
            <button class="btn btn-primary" onclick={() => runCoolify('redeploy', false)} disabled={coolifyBusy}>
              <Icon name="cloudDown" /> {coolifyBusy ? 'Working…' : 'Redeploy'}
            </button>
            {#if stack.coolifyType === 'application'}
              <button class="btn" onclick={() => runCoolify('redeploy', true)} disabled={coolifyBusy} title="Force rebuild without Docker cache">Force rebuild</button>
            {/if}
          </div>
        {:else if !stack.managed && manageExternal && !stack.self}
          <div class="actions">
            <button class="btn" onclick={() => runExternal('restart')} disabled={stack.busy || stack.running === 0}><Icon name="refresh" /> Restart</button>
            <button class="btn" onclick={() => runExternal('stop')} disabled={stack.busy || stack.running === 0}><Icon name="stop" /> Stop</button>
            <button class="btn" onclick={() => runExternal('start')} disabled={stack.busy}><Icon name="play" /> Start</button>
          </div>
        {/if}
      </div>
      {#if stack.self}
        <p class="note">
          Moorage runs from this stack, so it can't be stopped, taken down or deleted here. <strong>Apply & restart</strong> saves your
          changes and recreates Moorage from a helper container; if Moorage doesn't come back within 2 minutes, the configuration it
          ran with is put back. To update Moorage itself, use <a href="#/settings/hosts">Moorage updates</a>.
        </p>
        {#if stack.selfPending}
          <p class="self-pending" role="status">
            <Icon name="alert" /> <strong>Saved, not applied</strong> – Moorage still runs the previous configuration. Use
            <strong>Apply & restart</strong> to use it.
          </p>
        {/if}
        {#if selfMsg}<p class="note" role="status">{selfMsg}</p>{/if}
        {#if stack.selfResult && !stack.selfResult.ok}
          <p class="error-text" role="alert"
            use:notice={{ id: 'self-result', severity: 'error', title: 'Last Apply & restart of Moorage failed', text: stack.selfResult.message, stack: name, hostId: app.host }}>
            Last Apply & restart ({new Date(stack.selfResult.at).toLocaleString()}): {stack.selfResult.message}
          </p>
        {:else if stack.selfResult?.unverified}
          <p class="self-pending" role="status">
            <Icon name="alert" /> Last Apply & restart ({new Date(stack.selfResult.at).toLocaleString()}): {stack.selfResult.message}
          </p>
        {/if}
      {/if}
      {#if !stack.managed && !isCoolify && manageExternal && !stack.self && externalMountLine}
        <div
          style="margin-top:10px"
          use:notice={{
            id: 'ext-mount:' + name,
            severity: 'warning',
            title: "Moorage can't reach this stack's files",
            text: `MOORAGE_MANAGE_EXTERNAL is on, but the compose folder ${stack.location} isn't mounted into the Moorage container, so only Start, Stop and Restart work. Add the fix line under volumes of the Moorage service in Moorage's own compose.yaml and recreate Moorage.`,
            stack: name,
            hostId: app.host,
            fix: externalMountLine,
          }}
        >
          <SetupHint
            tone="warn"
            title="Moorage can't reach this stack's files"
            detail={`MOORAGE_MANAGE_EXTERNAL is on, but the compose folder ${stack.location} isn't mounted into the Moorage container, so only Start, Stop and Restart work here. To edit and deploy this stack from Moorage, add this line under volumes of the Moorage service in its compose.yaml and recreate Moorage.`}
            snippet={externalMountLine}
          />
          {#if assistantOn}
            <button type="button" class="btn btn-ghost btn-sm" style="margin-top:6px"
              onclick={() => askAssistant(`Moorage can't reach the files of ${name}. Add the mount to Moorage's own compose.yaml for me.`)}>
              <Icon name="message" /> Ask the assistant
            </button>
          {/if}
        </div>
      {/if}
      {#if !stack.managed && !isCoolify && !manageExternal && !stack.self && userPrefs().guidesMode === 'extended'}
        <div style="margin-top:10px">
          <SetupHint
            title="External stack (read-only)"
            detail="This stack runs outside Moorage's stacks directory. You can inspect logs and stats, or enable external Start/Stop/Restart controls on the host agent."
            snippet="MOORAGE_MANAGE_EXTERNAL=true"
            actionLabel="Check host locks"
            actionHref="#/settings/general"
          />
        </div>
      {/if}
      {#if !canTerminal && isAdmin() && stack.containers.length > 0 && !currentHost()?.readOnly && userPrefs().guidesMode === 'extended'}
        <div style="margin-top:10px">
          <SetupHint
            title="Interactive container terminal is disabled"
            detail="Enable the container shell on this host's environment configuration to attach directly from the browser."
            snippet="MOORAGE_TERMINAL=true"
            actionLabel="Environment locks"
            actionHref="#/settings/general"
          />
        </div>
      {/if}
      {#if actionError}
        <div class="err-row" use:notice={{ id: 'action-error:' + name, severity: 'error', title: 'Action failed on ' + name, text: actionError, stack: name, hostId: app.host }}>
          <p class="error-text" role="alert">{actionError}</p>
          {#if assistantOn}
            <button type="button" class="btn btn-ghost btn-sm" onclick={() => askAssistant(`Why did this fail on ${name}, and how do I fix it?\n${actionError}`)}>
              <Icon name="message" /> Ask the assistant
            </button>
          {/if}
        </div>
      {/if}

      <div class="tabs" role="tablist">
        {#if stack.managed || isCoolify}
          <button class="tab" role="tab" aria-selected={tab === 'history'} onclick={() => (tab = 'history')}>Logbook</button>
        {/if}
        <button class="tab" role="tab" aria-selected={tab === 'overview'} onclick={() => (tab = 'overview')}>Containers</button>
        {#if stack.managed || isCoolify}
          <button class="tab" role="tab" aria-selected={tab === 'compose'} onclick={() => { tab = 'compose'; if (isCoolify) void loadCoolifyEnvs(); }}>
            {isCoolify ? 'Variables & Compose' : 'Compose'}{#if dirty}<span class="unsaved" title="Unsaved changes"></span>{/if}
          </button>
        {/if}
        <button class="tab" role="tab" aria-selected={tab === 'logs'} onclick={() => (tab = 'logs')}>Logs</button>
        <button class="tab" role="tab" aria-selected={tab === 'deps'} onclick={() => (tab = 'deps')}>Dependencies</button>
        {#if stack.managed && !stack.self}
          <button class="tab" role="tab" aria-selected={tab === 'snapshots'} onclick={() => (tab = 'snapshots')}>Snapshots</button>
        {/if}
        {#if stack.managed && isAdmin()}
          <button class="tab" role="tab" aria-selected={tab === 'files'} onclick={() => (tab = 'files')}>Files</button>
        {/if}
      </div>
    </section>

    {#if moveOpen}
      <MovePanel {name} onClose={() => (moveOpen = false)} />
    {/if}

    {#if op}
      {#key op.id}
        <OpPanel {op} onDone={() => { load(); loadImages(); setTimeout(loadImages, 2500); onChanged(); loadStats(); historyRefresh++; }} onClose={() => (op = null)} />
      {/key}
    {/if}

    {#if activeTerm && canTerminal}
      {#key activeTerm.containerId || activeTerm.containerName}
        <TerminalPanel
          mode={stack.managed ? 'stack' : 'container'}
          stack={stack.name}
          containerId={activeTerm.containerId}
          containerName={activeTerm.containerName}
          service={activeTerm.service}
          onClose={() => (activeTerm = null)}
        />
      {/key}
    {/if}

    {#if tab === 'overview' && stack.managed && health}
      <section class="card health" aria-label="Checks of this stack">
        {#if health.checks.length}
          {#each health.checks as c (c.id)}
            <a class="hrow" href={'#/checks/' + c.id}>
              <span class="dot {c.state.status}" title={checkStatusLabel[c.state.status]}></span>
              <span class="hname">{c.name}</span>
              <span class="hstrip"><Strip ticks={c.ticks} anchors={health.anchors} /></span>
              <span class="hup num">{pct(c.uptime24h)}</span>
            </a>
          {/each}
        {:else if editable}
          <p class="meta hempty">
            No check watches this stack yet.
            <a href={`#/checks/new?host=${encodeURIComponent(app.host)}&stack=${encodeURIComponent(stack.name)}`}>Add a check</a>
            to get alerts with its last log lines when it goes down.
          </p>
        {/if}
      </section>
    {/if}

    {#if tab === 'overview'}
      {#if stack.containers.length > 0}
        <ProblemsCard {name} compose={savedCompose} env={savedEnv} editable={editable && !stack.self} onTab={(t) => (tab = t)} onSaved={() => load()} onCount={(c) => (problemCounts = c)} />
      {/if}
      <section class="card">
        {#if stack.containers.length === 0}
          <div class="empty">
            <p class="section-title">Not deployed</p>
            <p class="meta">{editable ? 'This stack has no containers yet. Deploy it to start them.' : 'This stack has no containers yet.'}</p>
          </div>
        {:else}
          <div class="table-wrap">
          <table>
            <thead>
              <tr>
                <th>Container</th>
                <th>State</th>
                <th class="r">CPU</th>
                <th class="r">Memory</th>
                <th>Ports</th>
                {#if isAdmin()}<th class="r"></th>{/if}
              </tr>
            </thead>
            <tbody>
              {#each stack.containers as c (c.id)}
                {@const st = stats[c.id]}
                <tr>
                  <td>
                    <div class="cname">{c.service || c.name}{#if problemCounts[c.name]}<span class="badge down pbadge">{problemCounts[c.name]} {problemCounts[c.name] === 1 ? 'problem' : 'problems'}</span>{/if}</div>
                    <div class="meta mono img" title={c.image}>{c.image}</div>
                    {#if c.urls?.length}
                      <div class="curls" class:muted={c.state !== 'running'}>
                        {#each c.urls as u (u)}
                          <a class="curl" href={u} target="_blank" rel="noopener noreferrer" title={u}>
                            <Icon name="external" />
                            <span>{shortUrlLabel(u)}</span>
                          </a>
                        {/each}
                        <AltUrls urls={c.altUrls} compact />
                      </div>
                    {/if}
                  </td>
                  <td>
                    <span class="state">
                      <span class="dot {c.state === 'running' ? (c.health === 'unhealthy' ? 'degraded' : 'up') : c.exitCode ? 'down' : ''}"></span>
                      <span>{c.status}</span>
                    </span>
                    {#if c.health && c.health !== 'none'}<div class="meta">{c.health}</div>{/if}
                  </td>
                  <td class="r mono">
                    {#if st?.cpuNote}<span title={st.cpuNote} aria-label="CPU not reported: {st.cpuNote}">–</span>{:else}{st ? st.cpu.toFixed(1) + '%' : '–'}{/if}
                  </td>
                  <td class="r mono">
                    {#if st?.memNote}<span title={st.memNote} aria-label="Memory not reported: {st.memNote}">–</span>
                    {:else if st}{formatBytes(st.memUsed)}{#if st.memLimit}<span class="lim"> / {formatBytes(st.memLimit)}</span>{/if}
                    {:else}–{/if}
                  </td>
                  <td class="mono ports">{c.ports?.join(', ') || '–'}</td>
                  {#if isAdmin()}
                    <td class="r">
                      {#if c.state === 'running'}
                        <button
                          type="button"
                          class="btn btn-sm"
                          disabled={!canTerminal}
                          title={canTerminal ? 'Open container shell' : terminalHint}
                          onclick={() =>
                            (activeTerm = {
                              containerId: c.id,
                              containerName: c.name || c.id,
                              service: c.service || c.name,
                            })}
                        >
                          <Icon name={canTerminal ? 'terminal' : 'lock'} /> Terminal
                        </button>
                      {/if}
                    </td>
                  {/if}
                </tr>
              {/each}
            </tbody>
          </table>
          </div>
          {#if statNote}<p class="meta foot">– {statNote}</p>{/if}
          <p class="meta foot">Created {since(Math.min(...stack.containers.map((c) => c.created)))} ago · refreshes every 5 s</p>
        {/if}
      </section>

      {#if imgInfo}
        <section class="card card-pad images-card" aria-label="Images">
          <div class="img-head">
            <div class="img-title-row">
              <span class="section-title">Images</span>
              {#if imgInfo.checkedAt && !imgInfo.checkedAt.startsWith('0001-')}
                <span class="meta">Checked {new Date(imgInfo.checkedAt).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}</span>
              {/if}
            </div>

            <div class="img-controls">
              {#if isAdmin()}
                <div class="seg" role="group" aria-label="Image update policy">
                  <button type="button" class:active={imgInfo.policy === 'off'} onclick={() => setImgPolicy('off')}>Off</button>
                  <button type="button" class:active={imgInfo.policy === 'notify'} onclick={() => setImgPolicy('notify')}>Notify</button>
                  <button
                    type="button"
                    class:active={imgInfo.policy === 'auto'}
                    disabled={Boolean(imgInfo.autoReason)}
                    title={imgInfo.autoReason || 'Auto-apply same-tag digest updates inside the apply window'}
                    onclick={() => setImgPolicy('auto')}
                  >Auto</button>
                </div>
                <button
                  type="button"
                  class="btn"
                  onclick={checkImagesNow}
                  disabled={checkingImgs}
                  aria-busy={checkingImgs}
                >
                  <Icon name="refresh" /> {checkingImgs ? 'Checking…' : 'Check now'}
                </button>
                {#if stack.self}
                  {#if selfNode?.updateAvailable && selfNode.selfUpdate && selfNode.canUpdate}
                    <button
                      type="button"
                      class="btn btn-primary"
                      onclick={() =>
                        maybeConfirm(
                          `Update Moorage to ${selfNode?.latest}?`,
                          'Update Moorage',
                          'Installs the signed release through Moorage updates. Moorage restarts and rolls back if the new version does not come up.',
                          updateMoorage,
                        )}
                      disabled={updatingSelf || stack.busy}
                      aria-busy={updatingSelf}
                    >
                      <Icon name="cloudDown" /> {updatingSelf ? 'Starting…' : `Update Moorage to ${selfNode.latest}`}
                    </button>
                  {/if}
                {:else if editable}
                  <button
                    type="button"
                    class="btn"
                    onclick={updateImagesNow}
                    disabled={updatingImgs || stack.busy}
                    aria-busy={updatingImgs}
                  >
                    <Icon name="cloudDown" /> {updatingImgs ? 'Updating…' : 'Update now'}
                  </button>
                {/if}
              {:else}
                <span class="img-badge neutral">Policy: {imgInfo.policy}</span>
              {/if}
            </div>
          </div>
          {#if stack.self && isAdmin() && selfPendingImage}
            <p class="meta self-update-note">
              {#if selfNode && !selfNode.selfUpdate}
                <Icon name="lock" /> <strong>Manual updates only</strong> on this host (MOORAGE_SELF_UPDATE=false). Update it on the
                host: <code>docker compose pull && docker compose up -d</code>
              {:else if selfNode?.updateAvailable}
                Moorage {selfNode.latest} is available. It installs through
                <a href="#/settings/hosts">Moorage updates</a> (signed release, automatic rollback).
              {:else}
                This image isn't a newer Moorage release (own build, fork or another registry). Change the tag in compose.yaml and use
                <strong>Apply & restart</strong>.
              {/if}
            </p>
          {/if}

          {#if imgMsg}
            <div class="img-msg {imgMsg.ok ? 'ok' : 'bad'}" role="status">
              <Icon name={imgMsg.ok ? 'check' : 'alert'} />
              <span>{imgMsg.text}</span>
            </div>
          {/if}

          {#if imgInfo.services.length === 0}
            <p class="meta">Click <strong>Check now</strong> to inspect local and remote digests and version tags.</p>
          {:else}
            <div class="img-list">
              {#each imgInfo.services as svc (svc.service)}
                <div class="img-row">
                  <div class="img-ident">
                    <span class="svc-name mono">{svc.service}</span>
                    <span class="svc-ref mono">{svc.ref || '—'}</span>
                  </div>
                  <div class="img-badges">
                    <span class="img-badge {imgBadgeClass(svc.status)}">{imgStatusLabel(svc)}</span>
                    {#if svc.localDigest || svc.remoteDigest}
                      <span class="meta mono">
                        {#if svc.localDigest && svc.remoteDigest && svc.localDigest !== svc.remoteDigest}
                          {shortDigest(svc.localDigest)} → {shortDigest(svc.remoteDigest)}
                        {:else}
                          {shortDigest(svc.remoteDigest || svc.localDigest)}
                        {/if}
                      </span>
                    {/if}
                    {#if svc.newerTag}
                      {#if editable}
                        <button
                          type="button"
                          class="btn btn-sm"
                          disabled={changingTag !== '' || stack.busy}
                          onclick={() => changeTagTo(svc, svc.newerTag!)}
                        >
                          Change to <span class="mono">{svc.newerTag}</span>
                        </button>
                      {:else}
                        <span class="img-badge warn">New tag: <span class="mono">{svc.newerTag}</span></span>
                      {/if}
                    {/if}
                    {#if svc.newerMajor}
                      {#if editable}
                        <button
                          type="button"
                          class="btn btn-sm"
                          disabled={changingTag !== '' || stack.busy}
                          title="Major version upgrade"
                          onclick={() => changeTagTo(svc, svc.newerMajor!)}
                        >
                          Change to <span class="mono">{svc.newerMajor}</span> (major)
                        </button>
                      {:else}
                        <span class="img-badge warn">Major tag: <span class="mono">{svc.newerMajor}</span></span>
                      {/if}
                    {/if}
                  </div>
                </div>
              {/each}
            </div>
          {/if}

          {#if imgInfo.lastUpdate}
            {@const lu = imgInfo.lastUpdate}
            <div class="last-update">
              <div class="lu-info meta">
                <span>
                  Last update ({lu.result}) by <strong class="mono">{lu.actor}</strong> ·
                  {new Date(lu.startedAt).toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })}
                </span>
                {#if changedServices(lu).length}
                  <span class="mono">
                    {#each changedServices(lu) as us, idx (us.service)}
                      {#if idx > 0}, {/if}{us.service} ({shortDigest(us.oldDigest || us.oldId)} → {shortDigest(us.newDigest || us.newId)})
                    {/each}
                  </span>
                {/if}
              </div>
              {#if editable && (lu.result === 'ok' || lu.result === 'up-failed') && lu.services?.some((s) => s.oldId || s.oldDigest)}
                <button
                  type="button"
                  class="btn"
                  disabled={rollingBack || stack.busy}
                  aria-busy={rollingBack}
                  onclick={() => rollbackUpdate(lu)}
                >
                  <Icon name="rollback" /> {rollingBack ? 'Rolling back…' : 'Roll back update'}
                </button>
              {/if}
            </div>
            {#if lu.logTail && (lu.result === 'up-failed' || lu.result === 'pull-failed')}
              <pre class="lu-tail mono">{lu.logTail}</pre>
            {/if}
          {/if}
        </section>
      {/if}
    {:else if tab === 'compose' && isCoolify}
      <section class="card card-pad compose">
        <div class="ed-head env">
          <span class="section-title">Environment variables (Coolify API)</span>
          {#if stack.coolifyUrl}
            <a class="btn btn-sm" href={stack.coolifyUrl} target="_blank" rel="noopener noreferrer">Edit Compose in Coolify <Icon name="external" /></a>
          {/if}
        </div>
        <EnvEditor bind:value={coolifyEnvText} readonly={!canCoolifyControl} label="Coolify environment variables" />
        {#if coolifyEnvMsg}<p class="ok" role="status"><Icon name="check" /> {coolifyEnvMsg}</p>{/if}
        {#if canCoolifyControl}
          <div class="btn-row">
            <button type="button" class="btn" onclick={() => saveCoolifyEnvs(false)} disabled={coolifyEnvSaving}>Save</button>
            <button type="button" class="btn btn-primary" onclick={() => saveCoolifyEnvs(true)} disabled={coolifyEnvSaving}>Save &amp; Redeploy</button>
          </div>
        {/if}
        {#if stack.compose}
          <div class="ed-head env">
            <span class="section-title">Compose preview (read-only)</span>
            <span class="meta">Managed by Coolify</span>
          </div>
          <ComposeEditor value={stack.compose} readonly={true} title="docker-compose.yaml (read-only)" />
        {/if}
      </section>
    {:else if tab === 'compose'}
      <section class="card card-pad compose">
        {#if stack.managed && !stack.self}<GitPanel {name} onLinked={(l) => (gitLinked = l)} />{/if}
        <ComposeEditor bind:value={draftCompose} bind:env={draftEnv} {name} {issues} readonly={!editable || gitLinked} title={stack.composeFile ?? 'compose.yaml'}>
          {#snippet actions()}
            {#if editable}
              <div class="save">
                {#if saveOk}<span class="ok"><Icon name="check" /> Saved</span>{/if}
                {#if generatedNote}<span class="meta gen-note" title="Values are in .env"><Icon name="info" /> {generatedNote}</span>{/if}
                {#if dirty}<button class="btn btn-ghost" onclick={() => { draftCompose = savedCompose; draftEnv = savedEnv; }}>Discard</button>{/if}
                <button class="btn {dirty ? 'btn-primary' : ''}" onclick={() => save()} disabled={!dirty || saving || !!validation} aria-busy={saving}>Save</button>
              </div>
            {/if}
          {/snippet}
        </ComposeEditor>
        {#if envConflicts?.conflicts?.length}
          <div class="invalid" role="alert">
            <Icon name="alert" />
            <div>
              <p>Moving values into .env: {envConflicts.conflicts.length === 1 ? 'this key is' : 'these keys are'} already in .env with another value.</p>
              <ul class="mono">
                {#each envConflicts.conflicts as c (c.key + c.service)}
                  <li>{c.key} ({c.service}): .env has <b>{c.envValue}</b>, compose has <b>{c.composeValue}</b></li>
                {/each}
              </ul>
              <div class="btn-row">
                <button class="btn btn-primary" onclick={() => save(true)}>Overwrite .env and save</button>
                <button class="btn" onclick={() => save(false)}>Keep .env, leave them in compose.yaml</button>
              </div>
            </div>
          </div>
        {/if}
        {#if validation}
          <div class="invalid" role="alert"><Icon name="alert" /><span class="mono">{validation}</span></div>
        {/if}
        {#if saveError}<p class="error-text">{saveError}</p>{/if}

        <div class="ed-head env">
          <span class="section-title">.env</span>
          <span class="meta">Variables for <code>$&#123;VAR&#125;</code> in the compose file. Leave empty to remove the file.</span>
        </div>
        <EnvEditor bind:value={draftEnv} compose={draftCompose} readonly={!editable} />
        {#if dirty}<p class="meta">Save, then Deploy to apply the changes.</p>{/if}
      </section>
    {:else if tab === 'snapshots'}
      <SnapshotsPanel {name} {editable} onChanged={() => load()} />
    {:else if tab === 'deps'}
      <StackDeps name={stack.name} />
    {:else if tab === 'files'}
      <StackFiles name={stack.name} editable={editable && !stack.self} />
    {:else if tab === 'history'}
      <!-- M21D: "what changed?" is the main column, the current state sits in the rail -->
      <div class="logbook-page">
        <div class="lb-main">
          {#if stack.containers.length > 0}
            <ProblemsCard {name} compose={savedCompose} env={savedEnv} editable={editable && !stack.self} onTab={(t) => (tab = t)} onSaved={() => load()} onCount={(c) => (problemCounts = c)} />
          {/if}
          <HistoryView name={stack.name} coolifyUuid={stack.coolifyUuid} at={routeAt} {editable} {dirty} refresh={historyRefresh} onRestored={(o) => { if (o) op = o; load(true); onChanged(); }} />
        </div>
        <aside class="lb-rail">
          <section class="card card-pad">
            <div class="rail-head">
              <h2 class="section-title">Services</h2>
              <button type="button" class="linkish meta" onclick={() => (tab = 'overview')}>Manage</button>
            </div>
            {#if stack.containers.length === 0}
              <p class="meta">Not deployed.</p>
            {:else}
              <ul class="rail-list">
                {#each stack.containers as c (c.id)}
                  {@const st = stats[c.id]}
                  {@const failed = c.state !== 'running' && !!c.exitCode}
                  <li>
                    <span class="dot {c.state === 'running' ? (c.health === 'unhealthy' ? 'degraded' : 'up') : failed ? 'down' : 'stopped'}"></span>
                    <span class="rname">{c.service || c.name}</span>
                    <span class="meta num" class:bad={failed}>{failed ? `exit ${c.exitCode}` : c.state !== 'running' ? c.state : st && !st.memNote ? formatBytes(st.memUsed) : ''}</span>
                  </li>
                {/each}
              </ul>
            {/if}
          </section>
          {#if stack.managed}
            <section class="card card-pad">
              <h2 class="section-title">Resources</h2>
              <MetricChart stack={stack.name} compact />
            </section>
          {/if}
          {#if health?.checks.length}
            <section class="card card-pad">
              <h2 class="section-title">Checks · 24 h</h2>
              <ul class="rail-list">
                {#each health.checks as c (c.id)}
                  <li>
                    <span class="dot {c.state.status}" title={checkStatusLabel[c.state.status]}></span>
                    <a class="rname" href={'#/checks/' + c.id}>{c.name}</a>
                    <span class="meta num">{pct(c.uptime24h)}</span>
                  </li>
                {/each}
              </ul>
            </section>
          {/if}
        </aside>
      </div>
    {:else}
      <section class="card card-pad">
        <LogViewer stack={stack.name} containers={stack.containers} />
      </section>
    {/if}
  </div>

  <Confirm bind:open={confirmDown} title="Take {stack.name} down?" danger confirmLabel="Down"
    body="Stops and removes the containers and networks. Volumes and the compose file stay." onConfirm={() => run('down')} />
  <Confirm bind:open={confirmDelete} title="Delete {stack.name}?" danger confirmLabel="Delete stack"
    body="Removes the stack folder, including any data stored inside it. The compose and .env files stay in the version history. Take the stack down first."
    onConfirm={del} />
  <Confirm bind:open={confirmMoveAddons} title="Move {stack.name} to add-ons?" confirmLabel="Move to add-ons"
    body="Merges this stack into add-ons on the same host. Named Docker volumes keep their existing data (name: {stack.name}_<vol>) and relative bind mounts move under add-ons/{stack.name}/ without copying."
    onConfirm={moveToAddons} />
  <Confirm
    bind:open={confirmActionOpen}
    title={confirmAction?.title ?? 'Confirm action'}
    confirmLabel={confirmAction?.confirmLabel ?? 'Confirm'}
    body={confirmAction?.body ?? ''}
    onConfirm={() => {
      const fn = confirmAction?.fn;
      confirmAction = null;
      if (fn) void fn();
    }}
  />
{/if}

<style>
  .stackview {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 12px;
  }
  .head {
    padding-bottom: 12px;
  }
  .err-row {
    display: flex;
    gap: 8px;
    align-items: center;
    flex-wrap: wrap;
    margin-top: 12px;
  }
  .self-pending {
    display: flex;
    gap: 6px;
    align-items: center;
    flex-wrap: wrap;
    margin: 8px 0 0;
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--signal-wash);
    color: var(--signal-text);
  }
  .pulse-attention {
    box-shadow: 0 0 0 2px var(--signal);
  }
  .head-row {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 16px;
    flex-wrap: wrap;
  }
  .title {
    font-size: 22px;
    font-weight: 600;
    letter-spacing: -0.015em;
    word-break: break-word;
  }
  .sub {
    display: flex;
    align-items: center;
    gap: 10px;
    margin-top: 8px;
    flex-wrap: wrap;
  }
  .badge .dot {
    width: 6px;
    height: 6px;
  }
  .ro {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .head-url {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 2px 9px;
    border-radius: 999px;
    background: var(--buoy-wash);
    color: var(--buoy-text);
    font-size: 12px;
    font-weight: 500;
    text-decoration: none;
    max-width: 240px;
  }
  .head-url span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .head-url:hover {
    text-decoration: underline;
  }
  .actions {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }
  .btn:disabled {
    opacity: 0.45;
    cursor: not-allowed;
    transform: none;
  }
  .more,
  .split {
    position: relative;
  }
  .split {
    display: inline-flex;
  }
  .split-main {
    border-top-right-radius: 0;
    border-bottom-right-radius: 0;
  }
  .split-arrow {
    border-top-left-radius: 0;
    border-bottom-left-radius: 0;
    padding: 0 8px;
    margin-left: 1px;
  }
  .split .menu {
    min-width: 300px;
  }
  .strat {
    margin-left: 6px;
    font-size: 11px;
    font-weight: 500;
    opacity: 0.8;
  }
  .menu-label {
    display: block;
    padding: 6px 10px 2px;
    font-size: 11px;
    color: var(--haze);
  }
  .btn-row {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    margin-top: 8px;
  }
  .menu {
    position: absolute;
    right: 0;
    top: 38px;
    z-index: 10;
    min-width: 200px;
    padding: 4px;
    background: var(--pier-raised);
    box-shadow: var(--lift-raised);
    transform-origin: top right;
    animation: menu 160ms var(--ease-out);
  }
  @keyframes menu {
    from {
      opacity: 0;
      transform: scale(0.96);
    }
  }
  .menu button {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    height: 34px;
    padding: 0 10px;
    border: 0;
    border-radius: var(--r-sm);
    background: transparent;
    color: var(--mist);
    font: 400 13px var(--font);
    cursor: pointer;
    text-align: left;
  }
  .menu button:hover {
    background: var(--rope-strong);
    color: var(--foam);
  }
  .menu .danger {
    color: var(--adrift-text);
  }
  .menu hr {
    border: 0;
    border-top: 1px solid var(--rope);
    margin: 4px 0;
  }
  .note {
    margin-top: 14px;
    color: var(--mist);
    font-size: 13px;
    max-width: 70ch;
  }
  .logbook-page {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 280px;
    gap: 12px;
    align-items: start;
  }
  .lb-main {
    min-width: 0;
    display: grid;
    gap: 12px;
    align-content: start;
  }
  .lb-rail {
    display: grid;
    gap: 12px;
    position: sticky;
    top: 72px;
  }
  .rail-head {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
  }
  .rail-list {
    list-style: none;
    margin: 8px 0 0;
    padding: 0;
    display: grid;
    gap: 6px;
    font-size: 13px;
  }
  .rail-list li {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .rname {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--foam);
  }
  .rail-list .bad {
    color: var(--adrift-text);
  }
  .linkish {
    border: 0;
    background: none;
    padding: 0;
    color: var(--buoy-text);
    font: inherit;
    cursor: pointer;
  }
  @media (max-width: 1023px) {
    .logbook-page {
      grid-template-columns: minmax(0, 1fr);
    }
    .lb-rail {
      position: static;
      order: -1;
    }
  }
  .tabs {
    margin-top: 18px;
    margin-left: -4px;
  }
  .unsaved {
    display: inline-block;
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--buoy);
    margin-left: 6px;
    vertical-align: middle;
  }
  table {
    width: 100%;
    border-collapse: collapse;
  }
  th {
    text-align: left;
    font-size: 11px;
    font-weight: 500;
    letter-spacing: 0.04em;
    color: var(--haze);
    padding: 14px 12px 8px;
  }
  td {
    padding: 10px 12px;
    border-top: 1px solid var(--rope);
    vertical-align: top;
  }
  th:first-child,
  td:first-child {
    padding-left: 20px;
  }
  th:last-child,
  td:last-child {
    padding-right: 20px;
  }
  .r {
    text-align: right;
  }
  td.mono {
    font-size: 12px;
    padding-top: 12px;
  }
  .cname {
    font-weight: 500;
  }
  .curls {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 10px;
    margin-top: 4px;
  }
  .curl {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 12px;
    color: var(--buoy-text);
    text-decoration: none;
    max-width: 280px;
  }
  .curl span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .curl:hover {
    text-decoration: underline;
  }
  .curls.muted .curl {
    color: var(--haze);
  }
  .img {
    max-width: 280px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .state {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--mist);
  }
  .lim {
    color: var(--haze);
  }
  .ports {
    color: var(--mist);
  }
  .foot {
    padding: 10px 20px 14px;
    border-top: 1px solid var(--rope);
  }
  .empty {
    padding: 24px 20px;
    display: grid;
    gap: 4px;
  }
  .compose {
    display: grid;
    gap: 10px;
  }
  .ed-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    min-height: 32px;
  }
  .ed-head.env {
    margin-top: 10px;
    justify-content: flex-start;
  }
  .save {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .ok {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--afloat-text);
    font-size: 13px;
  }
  .invalid {
    display: flex;
    gap: 10px;
    align-items: flex-start;
    padding: 10px 14px;
    border-radius: var(--r-md);
    background: var(--adrift-wash);
    color: var(--adrift-text);
    font-size: 12px;
    white-space: pre-wrap;
  }
  .invalid .icon {
    margin-top: 2px;
  }

  .table-wrap {
    overflow-x: auto;
  }
  .health {
    padding: 6px 0;
  }
  .hrow {
    display: grid;
    grid-template-columns: 8px minmax(100px, 200px) minmax(0, 1fr) 64px;
    gap: 14px;
    align-items: center;
    padding: 8px 20px;
    color: inherit;
    text-decoration: none;
  }
  .hrow:hover {
    background: var(--rope);
    text-decoration: none;
  }
  .hname {
    font-weight: 500;
    color: var(--foam);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .hstrip {
    min-width: 0;
  }
  .hup {
    text-align: right;
    font-weight: 600;
    color: var(--foam);
  }
  .hempty {
    padding: 8px 20px;
  }
  td.mono {
    white-space: nowrap;
  }
  .images-card {
    display: grid;
    gap: 12px;
  }
  .img-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
  }
  .img-title-row {
    display: flex;
    align-items: baseline;
    gap: 10px;
  }
  .img-controls {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .seg {
    display: inline-flex;
    background: var(--well);
    border-radius: var(--r-md);
    padding: 2px;
    box-shadow: inset 0 0 0 1px var(--rope);
  }
  .seg button {
    border: 0;
    background: transparent;
    color: var(--mist);
    font: 500 12px var(--font);
    padding: 4px 10px;
    border-radius: var(--r-sm);
    cursor: pointer;
  }
  .seg button.active {
    background: var(--buoy-wash);
    color: var(--foam);
  }
  .seg button:disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
  .img-msg {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    border-radius: var(--r-md);
    font-size: 13px;
  }
  .img-msg.ok {
    background: var(--afloat-wash);
    color: var(--afloat-text);
  }
  .img-msg.bad {
    background: var(--adrift-wash);
    color: var(--adrift-text);
  }
  .img-list {
    display: grid;
    gap: 8px;
  }
  .img-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 8px 12px;
    border-radius: var(--r-md);
    background: var(--well);
    flex-wrap: wrap;
  }
  .img-ident {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .svc-name {
    font-weight: 600;
    color: var(--foam);
  }
  .svc-ref {
    color: var(--mist);
    font-size: 13px;
  }
  .img-badges {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .img-badge {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 11px;
    font-weight: 500;
    padding: 2px 8px;
    border-radius: 999px;
  }
  .img-badge.ok {
    background: var(--afloat-wash);
    color: var(--afloat-text);
  }
  .img-badge.warn {
    background: var(--signal-wash);
    color: var(--signal-text);
  }
  .img-badge.bad {
    background: var(--adrift-wash);
    color: var(--adrift-text);
  }
  .img-badge.neutral {
    background: var(--rope);
    color: var(--mist);
  }
  .btn-sm {
    height: 26px;
    padding: 0 10px;
    font-size: 12px;
  }
  .last-update {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding-top: 10px;
    border-top: 1px solid var(--rope);
    flex-wrap: wrap;
  }
  .lu-info {
    display: grid;
    gap: 2px;
    font-size: 12px;
  }
  .lu-tail {
    margin: 0;
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--well);
    color: var(--adrift-text);
    font-size: 11px;
    overflow-x: auto;
    max-height: 180px;
  }

  @media (max-width: 767px) {
    th:nth-child(5),
    td:nth-child(5),
    .lim {
      display: none;
    }
    th,
    td {
      padding-left: 8px;
      padding-right: 8px;
    }
    .img {
      max-width: 140px;
    }
  }
  .pbadge {
    margin-left: 6px;
    font-size: 11px;
  }
</style>
