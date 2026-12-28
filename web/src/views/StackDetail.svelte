<script lang="ts">
  import { dismiss } from '../lib/dismiss';
  import SnapshotsPanel from './SnapshotsPanel.svelte';
  import StackOverview from './StackOverview.svelte';
  import {
    api,
    type Anchor,
    type AutoRollback,
    type Check,
    type ImageCheckRow,
    type ImagePolicy, type TagLevel,
    type ImageUpdate,
    type NodeUpdateStatus,
    type Op,
    type Stack,
    type StackImages,
    type Stat,
  } from '../lib/api';
  import { app, canEdit, currentHost, go, isAdmin, userPrefs } from '../lib/state.svelte';
  import { lockTooltip } from '../lib/locks';
  import Icon from '../lib/Icon.svelte';
  import SkeletonRows from '../lib/SkeletonRows.svelte';
  import AltUrls from '../lib/AltUrls.svelte';
  import ComposeEditor from '../lib/ComposeEditor.svelte';
  import EnvEditor from '../lib/EnvEditor.svelte';
  import Confirm from '../lib/Confirm.svelte';
  import SetupHint from '../lib/SetupHint.svelte';
  import QrLink from '../lib/QrLink.svelte';
  import StackFiles from './StackFiles.svelte';
  import { chat as assistantChat, ask as askAssistant } from '../lib/assistantStore.svelte';
  import { notice } from '../lib/pageNotices.svelte';
  import { t } from '../lib/i18n/index.svelte';
  import LogViewer from './LogViewer.svelte';
  import OpPanel from './OpPanel.svelte';
  import TerminalPanel from './TerminalPanel.svelte';
  import HistoryView from './HistoryView.svelte';
  import StackDeps from './StackDeps.svelte';
  import GitPanel from './GitPanel.svelte';
  import MovePanel from './MovePanel.svelte';
  let moveOpen = $state(false); // M21K
  // M21G: compose comes from Git, so the editor is read-only (.env stays editable)
  let gitLinked = $state(false);
  import { untilText } from '../lib/maintenance';
  import type { ActiveMaintenance, DeployStrategy, LintIssue, LintResult } from '../lib/api';
  import { untrack } from 'svelte';

  let { name, onChanged }: { name: string; onChanged: () => void } = $props();

  let stack = $state<Stack | null>(null);
  let loadError = $state('');
  let autoRollbacks = $state<AutoRollback[]>([]);
  // C5: sliding active tab underline
  let tablistEl = $state<HTMLDivElement | null>(null);
  let tabBar = $state<{ left: number; top: number; width: number; show: boolean }>({ left: 0, top: 0, width: 0, show: false });
  function syncTabBar() {
    if (!tablistEl) return;
    const el = tablistEl.querySelector<HTMLElement>('.tab[aria-selected="true"]');
    if (!el) {
      tabBar = { left: 0, top: 0, width: 0, show: false };
      return;
    }
    tabBar = { left: el.offsetLeft, top: el.offsetTop + el.offsetHeight - 2, width: el.offsetWidth, show: true };
  }
  $effect(() => {
    void tab;
    void stack?.name;
    queueMicrotask(syncTabBar);
  });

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
  // A link to the timeline (#/h/<host>/stacks/<name>/history?at=…) opens the Logbook tab.
  const routeTab = $derived(app.route.page === 'stack' ? app.route.tab : undefined);
  const routeAt = $derived(app.route.page === 'stack' ? app.route.at : undefined);
  // M22: Overview is the default first tab; deep-links to /history open Logbook.
  let tab = $state<'overview' | 'compose' | 'logs' | 'deps' | 'history' | 'snapshots' | 'files'>('overview');
  let editingOverview = $state(false);
  let overviewRef = $state<{ resetLayout: () => void; saveAndClose: () => Promise<void> } | null>(null);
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
      coolifyEnvMsg = redeploy ? t('stack.savedRedeploy') : t('stack.savedCoolify');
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
    lockTooltip(
      'terminal',
      'MOORAGE_TERMINAL',
      !!currentHost()?.terminal && !currentHost()?.readOnly,
      currentHost()?.locks?.reasons,
      currentHost()?.readOnly,
    ),
  );
  const exitInfo = $derived.by(() => {
    const failed = stack?.containers.find((c) => c.exitCode !== undefined && c.exitCode !== 0);
    return failed ? `exit ${failed.exitCode}` : '';
  });

  // Patch 7: Deploy is the primary action only when there is something to
  // deploy. The API has no "saved but not deployed" flag for regular stacks
  // (only selfPending for Moorage's own stack), so pending is derived from
  // what exists: an unsaved compose/.env draft, selfPending, an image update
  // waiting (update-available / pulled-not-applied / newer tag), or a stack
  // that is not running at all. Saving without deploying therefore does not
  // light Deploy up – that state is not in the data yet.
  const pendingImages = $derived(
    (imgInfo?.services ?? []).filter(
      (x) => x.status === 'update-available' || x.status === 'pulled-not-applied' || !!x.newerTag || !!x.newerMajor,
    ).length,
  );
  const pendingChanges = $derived(
    dirty ||
      !!stack?.selfPending ||
      pendingImages > 0 ||
      stack?.status === 'stopped' ||
      stack?.status === 'inactive',
  );
  // Contextual primary action: down -> Restart, degraded -> Logs,
  // pending changes -> Deploy, otherwise none (actions stay quiet).
  const primaryKind = $derived<'restart' | 'logs' | 'deploy' | 'none'>(
    !stack
      ? 'none'
      : stack.status === 'down'
        ? 'restart'
        : stack.status === 'degraded'
          ? 'logs'
          : pendingChanges
            ? 'deploy'
            : 'none',
  );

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
  async function updateMoorage() {
    if (!selfNode) return;
    updatingSelf = true;
    imgMsg = null;
    try {
      const res = await api.applySystemUpdates([selfNode.id]);
      if (res.restartingHub || ownHub) void waitForMoorage();
      else selfMsg = t('stack.updatingMoorageOnHost', { version: selfNode.latest ?? '' });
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

  async function setTagLevel(tagLevel: TagLevel) {
    if (!imgInfo) return;
    imgMsg = null;
    try {
      await api.saveStackTagLevel(name, tagLevel);
      imgInfo.tagLevel = tagLevel;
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
      if (tab === 'overview') loadStats();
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
  // Patch 6: notes/hints/errors live in their own card under the sticky head,
  // so the sticky bar stays one compact block (name, status, actions, tabs).
  const hasHeadNotes = $derived(
    !!stack &&
      (stack.self ||
        !!actionError ||
        (!stack.managed && !isCoolify && manageExternal && !stack.self && !!externalMountLine) ||
        (!stack.managed && !isCoolify && !manageExternal && !stack.self && userPrefs().guidesMode === 'extended') ||
        (!canTerminal && isAdmin() && stack.containers.length > 0 && !currentHost()?.readOnly && userPrefs().guidesMode === 'extended')),
  );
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
    selfMsg = t('stack.moorageRestarting');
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
    selfMsg = sawDown ? t('stack.moorageNotBack') : t('stack.moorageKeptRunning');
  }
  // Own builds (fork, own registry): no signed release to verify, so Moorage updates cannot
  // install them. Pull the newer image, then Apply & restart the saved files; the helper
  // rolls back if Moorage does not come back. Admins can already edit the image by hand.
  let pullApplyPending = $state(false);
  async function pullApplySelf(svc: ImageCheckRow) {
    const short = (d?: string) => (d ? d.replace(/^sha256:/, '').slice(0, 12) : t('stack.unknown'));
    const signed = !!(await api.selfImageKey().catch(() => null))?.publicKey;
    confirmAction = {
      title: t('stack.pullApplyTitle'),
      confirmLabel: t('stack.pullApplyConfirm'),
      body: t('stack.pullApplyBody', {
        ref: svc.ref,
        from: short(svc.localDigest),
        to: short(svc.remoteDigest),
        signed: signed ? t('stack.pullApplySigned') : t('stack.pullApplyUnsigned'),
      }),
      fn: async () => {
        pullApplyPending = true;
        await run('pull');
        if (actionError) pullApplyPending = false;
      },
    };
    confirmActionOpen = true;
  }
  async function afterSelfPull(ok: boolean) {
    pullApplyPending = false;
    if (!ok) {
      imgMsg = { ok: false, text: t('stack.pullFailed') };
      return;
    }
    try {
      await api.selfApply(name, savedCompose, savedEnv);
      if (ownHub) void waitForMoorage();
      else selfMsg = t('stack.applyingAgent');
    } catch (e) {
      actionError = (e as Error).message;
    }
  }
  async function selfRestart() {
    await run('restart');
    if (!actionError && ownHub) void waitForMoorage();
    else if (!actionError) selfMsg = t('stack.agentRestarts');
  }
  async function selfApply() {
    actionError = '';
    saveError = '';
    try {
      await api.selfApply(name, draftCompose, draftEnv);
      savedCompose = draftCompose;
      savedEnv = draftEnv;
      if (ownHub) void waitForMoorage();
      else selfMsg = t('stack.applyingAgent');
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
      if (saved && typeof saved.compose === 'string') {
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
</script>

<svelte:window onresize={syncTabBar} onkeydown={(e) => {
  if ((e.ctrlKey || e.metaKey) && e.key === 's' && tab === 'compose' && editable) { e.preventDefault(); if (dirty && !validation) save(); }
}} />

{#if loadError && !stack}
  <section>
    <h1 class="title">{name}</h1>
    <p class="error-text" style="margin-top:8px">{loadError}</p>
  </section>
{:else if !stack}
  <div class="stackview" aria-busy="true" aria-label={t('stack.loading')}>
    <section style="display:grid;gap:12px">
      <div style="display:flex;justify-content:space-between;align-items:center;gap:12px">
        <div style="display:grid;gap:8px;flex:1">
          <span class="skeleton" style="height:22px;width:210px"></span>
          <span class="skeleton" style="height:12px;width:140px"></span>
        </div>
        <div style="display:flex;gap:8px">
          <span class="skeleton" style="height:30px;width:76px;border-radius:var(--r-md)"></span>
          <span class="skeleton" style="height:30px;width:76px;border-radius:var(--r-md)"></span>
        </div>
      </div>
      <div style="display:flex;gap:8px;border-top:1px solid var(--rope);padding-top:10px">
        <span class="skeleton" style="height:26px;width:82px;border-radius:var(--r-md)"></span>
        <span class="skeleton" style="height:26px;width:82px;border-radius:var(--r-md)"></span>
        <span class="skeleton" style="height:26px;width:64px;border-radius:var(--r-md)"></span>
        <span class="skeleton" style="height:26px;width:84px;border-radius:var(--r-md)"></span>
      </div>
    </section>
    <section><SkeletonRows rows={4} /></section>
  </div>
{:else}
  <div class="stackview fade-content">
    {#if autoRollbacks.length > 0}
      <section class="rollback-note" role="alert">
        {#each autoRollbacks as rb (rb.id)}
          <div style="display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap">
            <div style="display:flex;align-items:flex-start;gap:10px">
              <Icon name="alert" />
              <div>
                <strong>{t('stack.autoRollbackTitle', { when: new Date(rb.at).toLocaleString() })}</strong>
                <div class="meta">{t('stack.autoRollbackBody', { check: rb.checkName, reason: rb.reason })}</div>
              </div>
            </div>
            {#if canEdit()}
              <button type="button" class="btn" onclick={() => ackAutoRollback(rb.id)}>{t('stack.acknowledge')}</button>
            {/if}
          </div>
        {/each}
      </section>
    {/if}

    <section class="head">
      <div class="head-row">
        <div class="ident">
          <h1 class="title">{stack.displayName || stack.name}</h1>
          <div class="sub">
            <span class="badge {stack.status}">
              <span class="dot {stack.status}"></span>{stack.coolifyDeploying ? t('stack.deployingCoolify') : t(`status.${stack.status}`)}{exitInfo && stack.status !== 'up' ? ` · ${exitInfo}` : ''}
            </span>
            <span class="meta num">{t('stack.running', { running: stack.running, total: stack.total })}</span>
            {#if stack.coolifyType}
              <span class="badge info">{stack.coolifyType}{stack.coolifyPr ? ` · ${stack.coolifyPr}` : ''}</span>
            {/if}
            {#if stack.coolifyProject}
              <span class="meta">{stack.coolifyProject}{stack.coolifyEnv ? ` (${stack.coolifyEnv})` : ''}</span>
            {/if}
            {#if stack.displayName && stack.displayName !== stack.name}
              <span class="meta mono" title={t('stack.immutableUuid')}>{stack.name}</span>
            {/if}
            {#if stack.coolifyUrl}
              <a class="head-url" href={stack.coolifyUrl} target="_blank" rel="noopener noreferrer">
                <Icon name="external" /> <span>{t('stack.openInCoolify')}</span>
              </a>
            {/if}
            {#if maint}
              <a class="badge maintenance" href={`#/maintenance/${maint.id}`} title={maint.title}>
                <Icon name="tool" /> {t('stack.maintenanceUntil', { until: untilText(maint.until) })}
              </a>
            {/if}

            {#if !stack.managed}
              <span class="meta ro"><Icon name="lock" /> {t('stack.readOnly')}</span>
            {/if}
            {#if stack.urls?.length}
              {#each stack.urls.slice(0, 2) as u (u)}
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
                  t('stack.confirmRestartTitle', { name: stack?.displayName || stack?.name || '' }),
                  t('stack.restart'),
                  t('stack.confirmRestartSelfBody'),
                  selfRestart,
                )}
              disabled={stack.busy || stack.running === 0}><Icon name="refresh" /> {t('stack.restart')}</button
            >
            <button
              class="btn {stack.selfPending ? 'btn-primary' : ''}"
              class:pulse-attention={stack.selfPending}
              onclick={() =>
                maybeConfirm(
                  t('stack.confirmApplyTitle'),
                  t('stack.applyRestart'),
                  stack?.selfRollback === false ? t('stack.confirmApplyBodyNoRollback') : t('stack.confirmApplyBody'),
                  selfApply,
                )}
              disabled={stack.busy || !!validation}
              title={t('stack.applyRestartTitle')}><Icon name="play" /> {t('stack.applyRestart')}</button
            >
            <div class="more" use:dismiss={() => (menuOpen = false)}>
              <button class="btn btn-icon" onclick={() => (menuOpen = !menuOpen)} aria-label={t('stack.moreActions')} title={t('stack.moreActions')} aria-expanded={menuOpen}><Icon name="dots" /></button>
              {#if menuOpen}
                <div class="menu card" role="menu">
                  <button role="menuitem" onclick={() => run('pull')}><Icon name="download" /> {t('stack.pullImagesOnly')}</button>
                </div>
              {/if}
            </div>
          </div>
        {:else if editable}
          <div class="actions">
            {#if primaryKind === 'none'}<span class="meta pending-note">{t('stack.noPendingChanges')}</span>{/if}
            <button type="button" class="btn {primaryKind === 'logs' ? 'btn-primary' : 'btn-ghost'}" onclick={() => { editingOverview = false; tab = 'logs'; }}>
              <Icon name="logs" /> {t('stack.logs')}
            </button>
            <button
              class="btn {primaryKind === 'restart' ? 'btn-primary' : ''}"
              onclick={() =>
                maybeConfirm(
                  t('stack.confirmRestartTitle', { name: stack?.displayName || stack?.name || '' }),
                  t('stack.restart'),
                  t('stack.confirmRestartBody'),
                  () => run('restart'),
                )}
              disabled={stack.busy || stack.running === 0}><Icon name="refresh" /> {t('stack.restart')}</button
            >
            <button
              class="btn btn-quiet"
              onclick={() =>
                maybeConfirm(
                  t('stack.confirmStopTitle', { name: stack?.displayName || stack?.name || '' }),
                  t('stack.stop'),
                  t('stack.confirmStopBody'),
                  () => run('stop'),
                )}
              disabled={stack.busy || stack.running === 0}><Icon name="stop" /> {t('stack.stop')}</button
            >
            <div class="split" use:dismiss={() => (deployMenu = false)}>
              <button class="btn {primaryKind === 'deploy' && !(dirty && tab === 'compose') ? 'btn-primary' : ''} split-main" onclick={() => deploy()} disabled={stack.busy}
                title={dirty ? t('stack.deployTitleDirty') : strategy === 'rolling' ? t('stack.deployTitleRolling') : t('stack.deployTitleStandard')}>
                <Icon name="play" /> {t('stack.deploy')}{#if strategy === 'rolling'}<span class="strat">{t('stack.deployRollingTag')}</span>{/if}
              </button>
              <button class="btn {primaryKind === 'deploy' && !(dirty && tab === 'compose') ? 'btn-primary' : ''} split-arrow" aria-label={t('stack.deployOptions')} title={t('stack.deployOptions')} aria-expanded={deployMenu}
                onclick={() => (deployMenu = !deployMenu)} disabled={stack.busy}><Icon name="chevronDown" /></button>
              {#if deployMenu}
                <div class="menu card" role="menu">
                  <button role="menuitem" onclick={() => deploy('standard')}><Icon name="play" /> {t('stack.deployOnceStandard')}</button>
                  <button role="menuitem" onclick={() => deploy('rolling')}><Icon name="swap" /> {t('stack.deployOnceRolling')}</button>
                  <hr />
                  <span class="menu-label">{t('stack.strategyLabel')}</span>
                  <button role="menuitemradio" aria-checked={strategy === 'standard'} onclick={() => setStrategy('standard')}>
                    <Icon name={strategy === 'standard' ? 'check' : 'x'} /> {t('stack.strategyStandard')}
                  </button>
                  <button role="menuitemradio" aria-checked={strategy === 'rolling'} onclick={() => setStrategy('rolling')}>
                    <Icon name={strategy === 'rolling' ? 'check' : 'x'} /> {t('stack.strategyRolling')}
                  </button>
                </div>
              {/if}
            </div>
            <div class="more" use:dismiss={() => (menuOpen = false)}>
              <button class="btn btn-icon" onclick={() => (menuOpen = !menuOpen)} aria-label={t('stack.moreActions')} title={t('stack.moreActions')} aria-expanded={menuOpen}><Icon name="dots" /></button>
              {#if menuOpen}
                <div class="menu card" role="menu">
                  <button role="menuitem" onclick={() => run('update')}><Icon name="cloudDown" /> {t('stack.updateImages')}</button>
                  <button role="menuitem" onclick={() => run('pull')}><Icon name="download" /> {t('stack.pullImagesOnly')}</button>
                  {#if !stack.self && stack.name !== 'add-ons'}
                    <button role="menuitem" onclick={() => { menuOpen = false; confirmMoveAddons = true; }} disabled={movingAddons || stack.busy}>
                      <Icon name="puzzle" /> {t('stack.moveToAddons')}
                    </button>
                  {/if}
                  {#if !stack.self && stack.name !== 'add-ons' && app.hosts.length > 1}
                    <button role="menuitem" onclick={() => { menuOpen = false; moveOpen = true; }} disabled={stack.busy}>
                      <Icon name="swap" /> {t('stack.moveToHost')}
                    </button>
                  {/if}
                  <hr />
                  <button role="menuitem" class="danger" onclick={() => { menuOpen = false; confirmDown = true; }}><Icon name="power" /> {t('stack.down')}</button>
                  <button role="menuitem" class="danger" onclick={() => { menuOpen = false; confirmDelete = true; }}><Icon name="trash" /> {t('stack.deleteStack')}</button>
                </div>
              {/if}
            </div>
          </div>
        {:else if canCoolifyControl}
          <div class="actions">
            <button class="btn" onclick={() => runCoolify('restart')} disabled={coolifyBusy}><Icon name="refresh" /> {t('stack.restart')}</button>
            <button class="btn btn-quiet" onclick={() => runCoolify('stop')} disabled={coolifyBusy || stack.running === 0}><Icon name="stop" /> {t('stack.stop')}</button>
            <button class="btn" onclick={() => runCoolify('start')} disabled={coolifyBusy}><Icon name="play" /> {t('stack.start')}</button>
            <button class="btn {stack.status === 'stopped' || stack.status === 'inactive' ? 'btn-primary' : ''}" onclick={() => runCoolify('redeploy', false)} disabled={coolifyBusy}>
              <Icon name="cloudDown" /> {coolifyBusy ? t('stack.working') : t('stack.redeploy')}
            </button>
            {#if stack.coolifyType === 'application'}
              <button class="btn btn-quiet" onclick={() => runCoolify('redeploy', true)} disabled={coolifyBusy} title={t('stack.forceRebuildTitle')}>{t('stack.forceRebuild')}</button>
            {/if}
          </div>
        {:else if !stack.managed && manageExternal && !stack.self}
          <div class="actions">
            <button class="btn" onclick={() => runExternal('restart')} disabled={stack.busy || stack.running === 0}><Icon name="refresh" /> {t('stack.restart')}</button>
            <button class="btn btn-quiet" onclick={() => runExternal('stop')} disabled={stack.busy || stack.running === 0}><Icon name="stop" /> {t('stack.stop')}</button>
            <button class="btn {stack.running === 0 ? 'btn-primary' : ''}" onclick={() => runExternal('start')} disabled={stack.busy}><Icon name="play" /> {t('stack.start')}</button>
          </div>
        {/if}
      </div>
      <div class="tabs" role="tablist" bind:this={tablistEl}>
        {#if tabBar.show}
          <span class="tab-underline" aria-hidden="true" style="transform:translate({tabBar.left}px,{tabBar.top}px);width:{tabBar.width}px"></span>
        {/if}
        <button class="tab" role="tab" aria-selected={tab === 'overview'} onclick={() => (tab = 'overview')}>{t('stack.tabOverview')}</button>
        {#if stack.managed || isCoolify}
          <button class="tab" role="tab" aria-selected={tab === 'history'} onclick={() => { editingOverview = false; tab = 'history'; }}>{t('stack.tabLogbook')}</button>
        {/if}
        {#if stack.managed || isCoolify}
          <button class="tab" role="tab" aria-selected={tab === 'compose'} onclick={() => { editingOverview = false; tab = 'compose'; if (isCoolify) void loadCoolifyEnvs(); }}>
            {isCoolify ? t('stack.tabVariablesCompose') : t('stack.tabCompose')}{#if dirty}<span class="unsaved" title={t('stack.unsavedChanges')}></span>{/if}
          </button>
        {/if}
        <button class="tab" role="tab" aria-selected={tab === 'logs'} onclick={() => { editingOverview = false; tab = 'logs'; }}>{t('stack.tabLogs')}</button>
        {#if stack.managed && isAdmin()}
          <button class="tab" role="tab" aria-selected={tab === 'files'} onclick={() => { editingOverview = false; tab = 'files'; }}>{t('stack.tabFiles')}</button>
        {/if}
        <button class="tab" role="tab" aria-selected={tab === 'deps'} onclick={() => { editingOverview = false; tab = 'deps'; }}>{t('stack.tabDependencies')}</button>
        {#if stack.managed && !stack.self}
          <button class="tab" role="tab" aria-selected={tab === 'snapshots'} onclick={() => { editingOverview = false; tab = 'snapshots'; }}>{t('stack.tabSnapshots')}</button>
        {/if}
        {#if tab === 'overview'}
          <span class="tab-right">
            {#if editingOverview}
              <button type="button" class="btn btn-ghost btn-sm" onclick={() => overviewRef?.resetLayout()}>{t('stack.resetDefault')}</button>
              <button type="button" class="btn btn-primary btn-sm" onclick={() => void overviewRef?.saveAndClose()}>{t('stack.done')}</button>
            {:else}
              <button type="button" class="btn btn-ghost btn-sm" onclick={() => (editingOverview = true)}>
                <Icon name="settings" /> {t('stack.customize')}
              </button>
            {/if}
          </span>
        {/if}
      </div>
    </section>

    {#if hasHeadNotes}
      <section class="head-notes">
        {#if stack.self}
          <p class="note">
            {t('stack.selfNoteBefore')} <strong>{t('stack.applyRestart')}</strong> {t('stack.selfNoteAfter')}
            <a href="#/settings/hosts">{t('stack.selfNoteLink')}</a>.
          </p>
          {#if stack.selfPending}
            <p class="self-pending" role="status">
              <Icon name="alert" /> <strong>{t('stack.savedNotApplied')}</strong> {t('stack.savedNotAppliedBody')}
              <strong>{t('stack.applyRestart')}</strong> {t('stack.savedNotAppliedAfter')}
            </p>
          {/if}
          {#if selfMsg}<p class="note" role="status">{selfMsg}</p>{/if}
          {#if stack.selfResult && !stack.selfResult.ok}
            <p class="error-text" role="alert"
              use:notice={{ id: 'self-result', severity: 'error', title: t('stack.lastApplyFailed'), text: stack.selfResult.message, stack: name, hostId: app.host }}>
              {t('stack.lastApplyAt', { when: new Date(stack.selfResult.at).toLocaleString(), message: stack.selfResult.message })}
            </p>
          {:else if stack.selfResult?.unverified}
            <p class="self-pending" role="status">
              <Icon name="alert" /> {t('stack.lastApplyAt', { when: new Date(stack.selfResult.at).toLocaleString(), message: stack.selfResult.message })}
            </p>
          {/if}
        {/if}
        {#if !stack.managed && !isCoolify && manageExternal && !stack.self && externalMountLine}
          <div

            use:notice={{
              id: 'ext-mount:' + name,
              severity: 'warning',
              title: t('stack.extMountTitle'),
              text: t('stack.extMountNotice', { dir: stack.location ?? '' }),
              stack: name,
              hostId: app.host,
              fix: externalMountLine,
            }}
          >
            <SetupHint
              tone="warn"
              title={t('stack.extMountTitle')}
              detail={t('stack.extMountDetail', { dir: stack.location ?? '' })}
              snippet={externalMountLine}
            />
            {#if assistantOn}
              <button type="button" class="btn btn-ghost btn-sm" style="margin-top:6px"
                onclick={() => askAssistant(t('stack.askAssistantMount', { name }))}>
                <Icon name="message" /> {t('stack.askAssistant')}
              </button>
            {/if}
          </div>
        {/if}
        {#if !stack.managed && !isCoolify && !manageExternal && !stack.self && userPrefs().guidesMode === 'extended'}
          <div>
            <SetupHint
              title={t('stack.externalTitle')}
              detail={t('stack.externalDetail')}
              snippet="MOORAGE_MANAGE_EXTERNAL=true"
              actionLabel={t('stack.checkHostLocks')}
              actionHref="#/settings/general"
            />
          </div>
        {/if}
        {#if !canTerminal && isAdmin() && stack.containers.length > 0 && !currentHost()?.readOnly && userPrefs().guidesMode === 'extended'}
          <div>
            <SetupHint
              title={t('stack.terminalDisabledTitle')}
              detail={t('stack.terminalDisabledDetail')}
              snippet="MOORAGE_TERMINAL=true"
              actionLabel={t('stack.envLocks')}
              actionHref="#/settings/general"
            />
          </div>
        {/if}
        {#if actionError}
          <div class="err-row" use:notice={{ id: 'action-error:' + name, severity: 'error', title: t('stack.actionFailed', { name }), text: actionError, stack: name, hostId: app.host }}>
            <p class="error-text" role="alert">{actionError}</p>
            {#if assistantOn}
              <button type="button" class="btn btn-ghost btn-sm" onclick={() => askAssistant(t('stack.askAssistantWhy', { name, error: actionError }))}>
                <Icon name="message" /> {t('stack.askAssistant')}
              </button>
            {/if}
          </div>
        {/if}
      </section>
    {/if}

    {#if moveOpen}
      <MovePanel {name} onClose={() => (moveOpen = false)} />
    {/if}

    {#if op}
      {#key op.id}
        <OpPanel {op} onDone={(ok) => { load(); loadImages(); setTimeout(loadImages, 2500); onChanged(); loadStats(); historyRefresh++; if (pullApplyPending) void afterSelfPull(ok); }} onClose={() => (op = null)} />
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

    {#if tab === 'overview'}
      <StackOverview
        bind:this={overviewRef}
        bind:editing={editingOverview}
        bind:problemCounts
        {stack}
        {stats}
        {statNote}
        {health}
        {imgInfo}
        {selfNode}
        {editable}
        {canTerminal}
        {terminalHint}
        {historyRefresh}
        {savedCompose}
        {savedEnv}
        {checkingImgs}
        {updatingImgs}
        {updatingSelf}
        {rollingBack}
        {changingTag}
        {imgMsg}
        onTab={(t) => { editingOverview = false; tab = t; }}
        onReloadStack={() => void load()}
        onTerminal={(t) => (activeTerm = t)}
        onSetImgPolicy={(p) => void setImgPolicy(p)}
      onSetTagLevel={(l) => void setTagLevel(l)}
        onCheckImages={() => void checkImagesNow()}
        onUpdateImages={() => void updateImagesNow()}
        onUpdateMoorage={() => void updateMoorage()}
        onPullApplySelf={(svc) => pullApplySelf(svc)}
        onChangeTag={(svc, tag) => void changeTagTo(svc, tag)}
        onRollbackUpdate={(upd) => void rollbackUpdate(upd)}
      />
    {:else if tab === 'compose' && isCoolify}
      <section class="compose">
        <div class="ed-head env">
          <span class="section-title">{t('stack.envVarsCoolify')}</span>
          {#if stack.coolifyUrl}
            <a class="btn btn-sm" href={stack.coolifyUrl} target="_blank" rel="noopener noreferrer">{t('stack.editComposeCoolify')} <Icon name="external" /></a>
          {/if}
        </div>
        <EnvEditor bind:value={coolifyEnvText} readonly={!canCoolifyControl} label={t('stack.coolifyEnvLabel')} />
        {#if coolifyEnvMsg}<p class="ok" role="status"><Icon name="check" /> {coolifyEnvMsg}</p>{/if}
        {#if canCoolifyControl}
          <div class="btn-row">
            <button type="button" class="btn" onclick={() => saveCoolifyEnvs(false)} disabled={coolifyEnvSaving}>{t('stack.save')}</button>
            <button type="button" class="btn btn-primary" onclick={() => saveCoolifyEnvs(true)} disabled={coolifyEnvSaving}>{t('stack.saveRedeploy')}</button>
          </div>
        {/if}
        {#if stack.compose}
          <div class="ed-head env">
            <span class="section-title">{t('stack.composePreview')}</span>
            <span class="meta">{t('stack.managedByCoolify')}</span>
          </div>
          <ComposeEditor value={stack.compose} readonly={true} title={t('stack.composeReadonlyTitle')} />
        {/if}
      </section>
    {:else if tab === 'compose'}
      <section class="compose">
        {#if stack.managed && !stack.self}<GitPanel {name} onLinked={(l) => (gitLinked = l)} />{/if}
        <ComposeEditor bind:value={draftCompose} bind:env={draftEnv} {name} {issues} readonly={!editable || gitLinked} title={stack.composeFile ?? 'compose.yaml'}>
          {#snippet actions()}
            {#if editable}
              <div class="save">
                {#if saveOk}<span class="ok"><Icon name="check" /> {t('stack.saved')}</span>{/if}
                {#if generatedNote}<span class="meta gen-note" title={t('stack.generatedTitle')}><Icon name="info" /> {generatedNote}</span>{/if}
                {#if dirty}<button class="btn btn-ghost" onclick={() => { draftCompose = savedCompose; draftEnv = savedEnv; }}>{t('stack.discard')}</button>{/if}
                <button class="btn {dirty ? 'btn-primary' : ''}" onclick={() => save()} disabled={!dirty || saving || !!validation} aria-busy={saving}>{t('stack.save')}</button>
              </div>
            {/if}
          {/snippet}
        </ComposeEditor>
        {#if envConflicts?.conflicts?.length}
          <div class="invalid" role="alert">
            <Icon name="alert" />
            <div>
              <p>{envConflicts.conflicts.length === 1 ? t('stack.envMoveOne') : t('stack.envMoveMany')}</p>
              <ul class="mono">
                {#each envConflicts.conflicts as c (c.key + c.service)}
                  <li>{t('stack.envConflict', { key: c.key, service: c.service })} <b>{c.envValue}</b>{t('stack.envConflictCompose')} <b>{c.composeValue}</b></li>
                {/each}
              </ul>
              <div class="btn-row">
                <button class="btn btn-primary" onclick={() => save(true)}>{t('stack.overwriteEnv')}</button>
                <button class="btn" onclick={() => save(false)}>{t('stack.keepEnv')}</button>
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
          <span class="meta">{t('stack.envHint')}</span>
        </div>
        <EnvEditor bind:value={draftEnv} compose={draftCompose} readonly={!editable} />
        {#if dirty}<p class="meta">{t('stack.saveThenDeploy')}</p>{/if}
      </section>
    {:else if tab === 'snapshots'}
      <SnapshotsPanel {name} {editable} onChanged={() => load()} />
    {:else if tab === 'deps'}
      <StackDeps name={stack.name} />
    {:else if tab === 'files'}
      <StackFiles name={stack.name} editable={editable && !stack.self} />
    {:else if tab === 'history'}
      <HistoryView name={stack.name} coolifyUuid={stack.coolifyUuid} at={routeAt} {editable} {dirty} refresh={historyRefresh} onRestored={(o) => { if (o) op = o; load(true); onChanged(); }} />
    {:else}
      <section>
        <LogViewer stack={stack.name} containers={stack.containers} />
      </section>
    {/if}
  </div>

  <Confirm bind:open={confirmDown} title={t('stack.confirmDownTitle', { name: stack.name })} danger confirmLabel={t('stack.down')}
    body={t('stack.confirmDownBody')} onConfirm={() => run('down')} />
  <Confirm bind:open={confirmDelete} title={t('stack.confirmDeleteTitle', { name: stack.name })} danger confirmLabel={t('stack.deleteStack')}
    body={t('stack.confirmDeleteBody')}
    onConfirm={del} />
  <Confirm bind:open={confirmMoveAddons} title={t('stack.confirmMoveTitle', { name: stack.name })} confirmLabel={t('stack.moveToAddons')}
    body={t('stack.confirmMoveBody', { name: stack.name })}
    onConfirm={moveToAddons} />
  <Confirm
    bind:open={confirmActionOpen}
    title={confirmAction?.title ?? t('stack.confirmAction')}
    confirmLabel={confirmAction?.confirmLabel ?? t('common.confirm')}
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
    gap: 14px;
  }
  /* Patch 7: the head sticks to the top of the white panel so name, status,
     the contextual action and the one-row tab bar stay reachable while the
     overview scrolls. */
  .head {
    position: sticky;
    top: 0;
    z-index: 15;
    margin: -6px -6px 0;
    padding: 6px 6px 0;
    background: var(--card);
  }
  .head-notes {
    display: grid;
    gap: 8px;
  }
  .rollback-note {
    padding: 12px 16px;
    border-radius: var(--r-card);
    background: var(--signal-wash);
    color: var(--signal-text);
  }
  .pending-note {
    margin-right: 4px;
  }
  .head-notes .note,
  .head-notes .self-pending,
  .head-notes .err-row {
    margin-top: 0;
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
    align-items: center;
    gap: 8px 14px;
    flex-wrap: wrap;
  }
  /* name and status share one line; URLs/badges wrap under only if needed */
  .ident {
    display: flex;
    align-items: center;
    gap: 4px 10px;
    flex-wrap: wrap;
    min-width: 0;
  }
  .title {
    font-size: 21px;
    line-height: 1.25;
    font-weight: 500;
    letter-spacing: -0.01em;
    word-break: break-word;
  }
  .sub {
    display: flex;
    align-items: center;
    gap: 4px 7px;
    flex-wrap: wrap;
    min-width: 0;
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
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--primary-wash);
    color: var(--primary-text);
    font-size: 12px;
    font-weight: 500;
    text-decoration: none;
    max-width: 200px;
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
    gap: 7px;
    flex-wrap: wrap;
    align-items: center;
    margin-left: auto;
  }
  /* Action hierarchy (patch 7): one contextual filled primary at most
     (Restart when down, Logs when degraded, Deploy only with pending
     changes); everything else is a quiet outline or ghost pill. */
  .btn-quiet {
    box-shadow: none;
    color: var(--haze);
  }
  .btn-quiet:hover {
    background: var(--adrift-wash);
    color: var(--adrift-text);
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
    min-width: min(300px, calc(100vw - 32px));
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
    top: calc(100% + 6px);
    border-radius: var(--r-card);
    z-index: 10;
    min-width: min(200px, calc(100vw - 32px));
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
    background: var(--well);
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
    margin-top: 10px;
    color: var(--mist);
    font-size: 13px;
    max-width: 70ch;
  }
  .tabs {
    position: relative;
    margin-top: 12px;
    align-items: center;
  }
  .tabs .tab {
    flex: none;
  }
  /* the sliding underline replaces the static one from app.css */
  .tabs .tab[aria-selected='true'] {
    box-shadow: none;
  }
  .tab-underline {
    position: absolute;
    left: 0;
    top: 0;
    height: 3px;
    border-radius: 2px;
    background: var(--primary);
    pointer-events: none;
    transition: transform 180ms var(--ease-out), width 180ms var(--ease-out);
  }
  .tab-right {
    position: sticky;
    right: 0;
    margin-left: auto;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: none;
    padding-left: 12px;
    background: linear-gradient(90deg, transparent, var(--card) 12px);
  }
  .unsaved {
    display: inline-block;
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--primary);
    margin-left: 6px;
    vertical-align: middle;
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
  @media (max-width: 767px) {
    .head {
      padding-top: 4px;
    }
    .actions {
      margin-left: 0;
    }
  }
</style>
