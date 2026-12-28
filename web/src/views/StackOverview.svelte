<script lang="ts">
  import { untrack } from 'svelte';
  import { flip } from 'svelte/animate';
  import { prefersReducedMotion } from '../lib/motion';
  import {
    api,
    formatBytes,
    type Anchor,
    type Check,
    type GitLink,
    type HostDeps,
    type ImageCheckRow,
    type ImagePolicy, type TagLevel,
    type ImageUpdate,
    type NodeUpdateStatus,
    type ServiceLink,
    type SetupCodeResult,
    type SnapshotManifest,
    type Stack,
    type StackImages,
    type StackOverviewLayout,
    type StackOverviewSectionId,
    type Stat,
    type TimelineEntry,
  } from '../lib/api';
  import { app, isAdmin, stackLabel, userPrefs } from '../lib/state.svelte';
  import Icon from '../lib/Icon.svelte';
  import SkeletonRows from '../lib/SkeletonRows.svelte';
  import AltUrls from '../lib/AltUrls.svelte';
  import QrLink from '../lib/QrLink.svelte';
  import Strip from '../lib/Strip.svelte';
  import MetricChart from '../lib/MetricChart.svelte';
  import ProblemsCard from './ProblemsCard.svelte';
  import { checkStatusLabel, pct } from '../lib/checks';
  import { refKey } from '../lib/deps';
  import { auditLabel } from '../lib/audit';
  import { t, type MessageKey } from '../lib/i18n/index.svelte';

  type TabId = 'overview' | 'compose' | 'logs' | 'deps' | 'history' | 'snapshots' | 'files';

  // Patch 7 default: problem first on the left, meta (resources, checks,
  // setup, dependencies) in the right column. Customize Overview stays –
  // a saved layout is never rewritten by this default.
  const DEFAULT_LAYOUT: StackOverviewLayout = {
    left: ['attention', 'services', 'activity'],
    right: ['resources', 'checks', 'setup', 'deps'],
    hidden: ['data'],
  };

  // The two columns switch on the room this page has, not on the window: a docked assistant
  // takes a third of the screen without changing the window width.
  let ovWidth = $state(0);

  const SECTION_META: Record<StackOverviewSectionId, { titleKey: MessageKey; defaultCol: 'left' | 'right' | 'hidden' }> = {
    attention: { titleKey: 'stack.sectionAttention', defaultCol: 'left' },
    services: { titleKey: 'stack.sectionServices', defaultCol: 'left' },
    activity: { titleKey: 'stack.sectionActivity', defaultCol: 'left' },
    resources: { titleKey: 'stack.sectionResources', defaultCol: 'right' },
    checks: { titleKey: 'stack.sectionChecks', defaultCol: 'right' },
    setup: { titleKey: 'stack.sectionSetup', defaultCol: 'right' },
    data: { titleKey: 'stack.sectionData', defaultCol: 'hidden' },
    deps: { titleKey: 'stack.sectionDependencies', defaultCol: 'hidden' },
  };
  const sectionTitle = (id: StackOverviewSectionId) => t(SECTION_META[id].titleKey);

  const ALL_SECTIONS = Object.keys(SECTION_META) as StackOverviewSectionId[];

  function normalizeLayout(raw?: StackOverviewLayout): StackOverviewLayout {
    if (!raw) {
      return {
        left: [...DEFAULT_LAYOUT.left],
        right: [...DEFAULT_LAYOUT.right],
        hidden: [...DEFAULT_LAYOUT.hidden],
      };
    }
    const seen = new Set<StackOverviewSectionId>();
    const pick = (arr?: unknown): StackOverviewSectionId[] => {
      if (!Array.isArray(arr)) return [];
      const out: StackOverviewSectionId[] = [];
      for (const item of arr) {
        if (typeof item === 'string' && item in SECTION_META && !seen.has(item as StackOverviewSectionId)) {
          const id = item as StackOverviewSectionId;
          seen.add(id);
          out.push(id);
        }
      }
      return out;
    };
    const left = pick(raw.left);
    const right = pick(raw.right);
    const hidden = pick(raw.hidden);
    const hasExplicitHidden = Array.isArray(raw.hidden);
    for (const id of ALL_SECTIONS) {
      if (seen.has(id)) continue;
      seen.add(id);
      if (!hasExplicitHidden) {
        hidden.push(id);
      } else {
        const col = SECTION_META[id].defaultCol;
        if (col === 'left') left.push(id);
        else if (col === 'right') right.push(id);
        else hidden.push(id);
      }
    }
    return { left, right, hidden };
  }

  let {
    stack,
    stats,
    statNote,
    health,
    imgInfo,
    selfNode,
    problemCounts = $bindable({}),
    editable,
    canTerminal,
    terminalHint,
    editing = $bindable(false),
    historyRefresh = 0,
    savedCompose,
    savedEnv,
    checkingImgs,
    updatingImgs,
    updatingSelf,
    rollingBack,
    changingTag,
    imgMsg,
    onTab,
    onReloadStack,
    onTerminal,
    onSetImgPolicy,
    onSetTagLevel,
    onCheckImages,
    onUpdateImages,
    onUpdateMoorage,
    onPullApplySelf,
    onChangeTag,
    onRollbackUpdate,
  }: {
    stack: Stack;
    stats: Record<string, Stat>;
    statNote: string;
    health: { checks: Check[]; anchors: Anchor[] } | null;
    imgInfo: StackImages | null;
    selfNode: NodeUpdateStatus | null;
    problemCounts: Record<string, number>;
    editable: boolean;
    canTerminal: boolean;
    terminalHint: string;
    editing: boolean;
    historyRefresh?: number;
    savedCompose: string;
    savedEnv: string;
    checkingImgs: boolean;
    updatingImgs: boolean;
    updatingSelf: boolean;
    rollingBack: boolean;
    changingTag: string;
    imgMsg: { ok: boolean; text: string } | null;
    onTab: (tab: TabId) => void;
    onReloadStack: () => void;
    onTerminal: (t: { containerId: string; containerName: string; service: string }) => void;
    onSetImgPolicy: (p: ImagePolicy) => void;
    onSetTagLevel: (l: TagLevel) => void;
    onCheckImages: () => void;
    onUpdateImages: () => void;
    onUpdateMoorage: () => void;
    onPullApplySelf: (svc: ImageCheckRow) => void;
    onChangeTag: (svc: ImageCheckRow, tag: string) => void;
    onRollbackUpdate: (upd: ImageUpdate) => void;
  } = $props();

  let layout = $state<StackOverviewLayout>(normalizeLayout(untrack(() => userPrefs().stackOverview)));
  let dragId = $state<StackOverviewSectionId | null>(null);
  let overCol = $state<'left' | 'right' | 'tray' | null>(null);
  function visibleSections(col: 'left' | 'right'): StackOverviewSectionId[] {
    return layout[col].filter((id) => id !== 'attention' || attentionVisible);
  }

  $effect(() => {
    const saved = userPrefs().stackOverview;
    if (!editing) {
      layout = normalizeLayout(saved);
    }
  });

  function moveSection(id: StackOverviewSectionId, col: 'left' | 'right' | 'hidden', at?: number) {
    const next = {
      left: layout.left.filter((x) => x !== id),
      right: layout.right.filter((x) => x !== id),
      hidden: layout.hidden.filter((x) => x !== id),
    };
    const dst = next[col];
    const idx = at === undefined ? dst.length : Math.max(0, Math.min(at, dst.length));
    dst.splice(idx, 0, id);
    layout = next;
  }

  export function resetLayout() {
    layout = normalizeLayout(undefined);
  }

  export async function saveAndClose() {
    editing = false;
    dragId = null;
    overCol = null;
    if (app.demo) return;
    try {
      const nextPrefs = { ...userPrefs(), stackOverview: layout };
      const saved = await api.savePreferences(nextPrefs);
      if (app.user) app.user = { ...app.user, preferences: saved };
    } catch {
      /* keep the layout in memory for this session */
    }
  }

  const isVisible = (id: StackOverviewSectionId) => layout.left.includes(id) || layout.right.includes(id);

  // First-run setup code (M23#14, admin-only, live last 500 log lines)
  let setupCode = $state<SetupCodeResult | null>(null);
  let revealSetupCode = $state(false);
  let copiedSetupCode = $state(false);
  let dismissingSetupCode = $state(false);
  $effect(() => {
    const n = stack.name;
    const st = stack.status;
    void app.host;
    if (!isAdmin() || st === 'stopped') {
      setupCode = null;
      revealSetupCode = false;
      return;
    }
    untrack(() => {
      api
        .setupCode(n)
        .then((res) => {
          setupCode = res.found ? res : null;
          revealSetupCode = false;
        })
        .catch(() => {
          setupCode = null;
        });
    });
  });

  async function copySetupCode() {
    if (!setupCode?.code) return;
    try {
      await navigator.clipboard.writeText(setupCode.code);
      copiedSetupCode = true;
      setTimeout(() => (copiedSetupCode = false), 1500);
    } catch {
      /* ignore */
    }
  }

  async function markSetupCodeDone() {
    if (!setupCode?.imageKey || dismissingSetupCode) return;
    dismissingSetupCode = true;
    try {
      await api.setupCodeDone(stack.name, setupCode.imageKey);
      setupCode = null;
    } finally {
      dismissingSetupCode = false;
    }
  }

  // Recent activity (5 items)
  let activity = $state<TimelineEntry[] | null>(null);
  let activityErr = $state('');
  $effect(() => {
    const n = stack.name;
    void app.host;
    void historyRefresh;
    if (!stack.managed && !stack.coolifyUuid) {
      activity = [];
      return;
    }
    untrack(() => {
      api
        .timeline(n, { limit: 5 })
        .then((p) => {
          activity = p.entries;
          activityErr = '';
        })
        .catch((e) => {
          activity = [];
          activityErr = (e as Error).message;
        });
    });
  });

  // Setup: Git link state
  let gitLink = $state<GitLink | null>(null);
  $effect(() => {
    const n = stack.name;
    void app.host;
    if (!stack.managed || stack.self) {
      gitLink = null;
      return;
    }
    untrack(() => {
      api
        .gitLink(n)
        .then((g) => (gitLink = g))
        .catch(() => (gitLink = null));
    });
  });

  // Data (Snapshots) — loaded only when visible
  let snapshots = $state<SnapshotManifest[] | null>(null);
  $effect(() => {
    if (!isVisible('data') || !stack.managed || stack.self) return;
    const n = stack.name;
    void app.host;
    untrack(() => {
      api
        .snapshots(n)
        .then((r) => (snapshots = r.snapshots))
        .catch(() => (snapshots = []));
    });
  });

  // Dependencies — loaded only when visible
  let depsData = $state<HostDeps | null>(null);
  $effect(() => {
    if (!isVisible('deps')) return;
    void stack.name;
    void app.host;
    untrack(() => {
      api
        .deps()
        .then((d) => (depsData = d))
        .catch(() => (depsData = null));
    });
  });

  const hereKey = $derived(`${app.host}/${stack.name}`);
  const depsNodes = $derived(new Map((depsData?.nodes ?? []).map((n) => [refKey(n), n])));
  const usesDeps = $derived((depsData?.edges ?? []).filter((e) => !e.ignored && refKey(e.from) === hereKey));
  const usedByDeps = $derived((depsData?.edges ?? []).filter((e) => !e.ignored && refKey(e.to) === hereKey));

  const linkByService = $derived.by(() => {
    const m = new Map<string, ServiceLink>();
    for (const l of stack.serviceLinks ?? []) {
      m.set(l.service, l);
    }
    return m;
  });

  // The signed release path (Moorage updates) exists only for the official image.
  const isOfficialMoorage = (ref: string) => /^ghcr\.io\/literally-davca\/moorage([:@]|$)/i.test(ref);

  const pendingImages = $derived(
    (imgInfo?.services ?? []).filter(
      (s) => s.status === 'update-available' || s.status === 'pulled-not-applied' || !!s.newerTag || !!s.newerMajor,
    ),
  );
  let hasProblems = $state(false);
  let showImageDetails = $state(false);
  // selfPending/selfResult are already shown in the head notes above the
  // overview; counting them here rendered an empty "Needs attention" box.
  const attentionVisible = $derived(editing || hasProblems || pendingImages.length > 0);
  const attentionEmpty = $derived(!hasProblems && pendingImages.length === 0);

  function shortUrlLabel(raw: string): string {
    try {
      const u = new URL(raw);
      const path = u.pathname === '/' ? '' : u.pathname.replace(/\/+$/, '');
      return u.host + path;
    } catch {
      return raw.replace(/^https?:\/\//, '');
    }
  }

  function relTime(iso: string): string {
    const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
    if (s < 60) return t('stack.relJustNow');
    if (s < 3600) return t('stack.relMinutes', { count: Math.round(s / 60) });
    if (s < 86400) return t('stack.relHours', { count: Math.round(s / 3600) });
    return t('stack.relDays', { count: Math.round(s / 86400) });
  }

  function shortDigest(d?: string): string {
    if (!d) return '';
    return d.replace(/^sha256:/, '').slice(0, 7);
  }

  function imgStatusLabel(s: ImageCheckRow): string {
    switch (s.status) {
      case 'up-to-date':
        return t('stack.imgUpToDate');
      case 'update-available':
        return t('stack.imgUpdateAvailable');
      case 'pulled-not-applied':
        return t('stack.imgPulledNotApplied');
      case 'pinned':
        return t('stack.imgPinned');
      case 'built':
        return t('stack.imgBuilt');
      case 'local-only':
        return t('stack.imgLocalOnly');
      case 'unsupported':
        return s.error || t('stack.imgUnsupported');
      case 'unreachable':
        return s.error ? t('stack.imgUnreachableError', { error: s.error }) : t('stack.imgUnreachable');
      default:
        return s.status || t('stack.imgNotChecked');
    }
  }

  function activityMark(e: TimelineEntry): string {
    if (e.kind === 'incident') return e.title.toLowerCase().includes('recover') ? 'ok' : 'alert';
    if (e.kind === 'event' || e.kind === 'version' || e.kind === 'update') return 'deploy';
    return '';
  }

  function activityText(e: TimelineEntry): string {
    if (e.kind === 'audit') {
      const lbl = auditLabel(e.title);
      return e.actor ? t('stack.byActor', { text: lbl, actor: e.actor }) : lbl;
    }
    const base = e.actor ? t('stack.byActor', { text: e.title, actor: e.actor }) : e.title;
    return e.detail ? `${base} · ${e.detail}` : base;
  }

  // Patch 7: repeated activity collapses into one row ("3× terminal session")
  const mergedActivity = $derived.by(() => {
    const out: { key: string; at: string; mark: string; text: string; count: number }[] = [];
    for (const e of activity ?? []) {
      const text = activityText(e);
      const last = out[out.length - 1];
      if (last && last.text === text && last.mark === activityMark(e)) last.count++;
      else out.push({ key: e.key, at: e.at, mark: activityMark(e), text, count: 1 });
    }
    return out;
  });

  function sourceLabel(src?: string): string {
    switch (src) {
      case 'tailscale':
        return t('stack.srcTailscale');
      case 'manual':
        return t('stack.srcManual');
      case 'proxy':
        return t('stack.srcProxy');
      case 'label':
        return t('stack.srcLabel');
      case 'expose':
        return t('stack.srcExpose');
      default:
        return '';
    }
  }

  function changedServices(u: ImageUpdate) {
    return (u.services ?? []).filter((s) => (s.oldDigest || s.oldId) !== (s.newDigest || s.newId));
  }

  function policyLabel(p?: ImagePolicy): string {
    if (p === 'auto') return t('stack.policyAuto');
    if (p === 'off') return t('stack.policyOff');
    return t('stack.policyNotifyOnly');
  }

  function networkSummary(): string {
    if (stack.containers.some((c) => c.hostNetwork)) return t('stack.networkHost');
    const ports = stack.containers.flatMap((c) => c.ports ?? []);
    if (ports.length) return t('stack.networkBridgePorts', { ports: ports.slice(0, 3).join(', ') });
    return t('stack.networkBridgeInternal');
  }

  function sizeLabel(bytes: number): string {
    if (bytes < 0) return t('stack.unknown');
    return formatBytes(bytes);
  }

  function depName(hostId: string, name: string): string {
    const n = depsNodes.get(`${hostId}/${name}`);
    const disp = stackLabel(hostId, name, n?.displayName);
    return hostId === app.host ? disp : `${disp} (${n?.hostName || hostId})`;
  }

  const normUrl = (u: string) => u.replace(/\/+$/, '').toLowerCase();
  const headerUrls = $derived(new Set((stack.urls ?? []).slice(0, 2).map(normUrl)));
  const ownUrls = (urls: string[] | undefined) => (urls ?? []).filter((u) => !headerUrls.has(normUrl(u)));

  function depHref(hostId: string, name: string): string {
    return `#/h/${encodeURIComponent(hostId)}/stacks/${encodeURIComponent(name)}`;
  }
</script>

<div class="ov-wrap" class:editing class:narrow={ovWidth > 0 && ovWidth < 760} bind:clientWidth={ovWidth}>
  {#if editing}
    <div
      class="tray"
      class:over={overCol === 'tray'}
      role="region"
      aria-label={t('stack.hiddenSections')}
      ondragover={(e) => {
        e.preventDefault();
        overCol = 'tray';
      }}
      ondragleave={() => {
        if (overCol === 'tray') overCol = null;
      }}
      ondrop={(e) => {
        e.preventDefault();
        overCol = null;
        if (dragId) {
          moveSection(dragId, 'hidden');
          dragId = null;
        }
      }}
    >
      <span class="meta">{t('stack.hiddenHint')}</span>
      {#if layout.hidden.length === 0}
        <span class="chip meta">{t('stack.nothingHidden')}</span>
      {:else}
        {#each layout.hidden as id (id)}
          <button
            type="button"
            class="chip"
            draggable="true"
            title={t('stack.addSectionTitle', { title: sectionTitle(id) })}
            onclick={() => moveSection(id, 'left')}
            ondragstart={() => (dragId = id)}
            ondragend={() => {
              dragId = null;
              overCol = null;
            }}
          >
            <Icon name="plus" /> {sectionTitle(id)}
          </button>
        {/each}
      {/if}
    </div>
  {/if}

  {#if isAdmin() && setupCode?.found && setupCode.code}
    <section class="first-setup" aria-label={t('stack.firstSetup')}>
      <div class="fs-head">
        <div class="fs-title">
          <Icon name="key" />
          <strong>{t('stack.firstSetup')}</strong>
          {#if setupCode.label}<span class="meta">· {setupCode.label}{setupCode.service ? ` (${setupCode.service})` : ''}</span>{/if}
        </div>
        <div class="fs-actions">
          {#if setupCode.url}
            <a class="btn btn-sm btn-primary" href={setupCode.url} target="_blank" rel="noopener noreferrer">
              <Icon name="external" /> {t('stack.openService')}
            </a>
          {/if}
          <button type="button" class="btn btn-sm" onclick={markSetupCodeDone} disabled={dismissingSetupCode}>
            <Icon name="check" /> {t('stack.done')}
          </button>
        </div>
      </div>
      <div class="fs-code-row">
        <code class="mono fs-code">{revealSetupCode ? setupCode.code : '••••••••••••'}</code>
        <button
          type="button"
          class="btn btn-sm btn-ghost"
          onclick={() => (revealSetupCode = !revealSetupCode)}
          aria-label={revealSetupCode ? t('stack.hideCode') : t('stack.showCode')}
        >
          <Icon name={revealSetupCode ? 'eyeOff' : 'eye'} /> {revealSetupCode ? t('stack.hide') : t('stack.show')}
        </button>
        <button type="button" class="btn btn-sm btn-ghost" onclick={copySetupCode}>
          <Icon name="copy" /> {copiedSetupCode ? t('stack.copied') : t('stack.copy')}
        </button>
      </div>
    </section>
  {/if}

  <div class="two">
    {#each ['left', 'right'] as const as col (col)}
      <div
        class="col"
        class:over={editing && overCol === col}
        data-col={col}
        role="region"
        aria-label={col === 'left' ? t('stack.leftColumn') : t('stack.rightColumn')}
        ondragover={(e) => {
          if (!editing) return;
          e.preventDefault();
          overCol = col;
        }}
        ondragleave={() => {
          if (overCol === col) overCol = null;
        }}
        ondrop={(e) => {
          if (!editing) return;
          e.preventDefault();
          overCol = null;
          if (dragId) {
            moveSection(dragId, col);
            dragId = null;
          }
        }}
      >
        {#each visibleSections(col) as id, idx (id)}
          <section
            animate:flip={{ duration: prefersReducedMotion() ? 0 : 200 }}
            class="w"
              class:drag={editing && dragId === id}
              draggable={editing}
              ondragstart={() => {
                if (!editing) return;
                dragId = id;
              }}
              ondragend={() => {
                dragId = null;
                overCol = null;
              }}
              ondragover={(e) => {
                if (editing) e.preventDefault();
              }}
              ondrop={(e) => {
                if (!editing) return;
                e.preventDefault();
                e.stopPropagation();
                overCol = null;
                if (dragId && dragId !== id) {
                  moveSection(dragId, col, idx);
                  dragId = null;
                }
              }}
              aria-label={sectionTitle(id)}
            >
              {#if editing}
                <div class="handle">
                  <Icon name="gripVertical" />
                  <span>{sectionTitle(id)}</span>
                </div>
                <div class="wtools">
                  <button type="button" class="btn btn-sm" title={t('stack.moveUp')} aria-label={t('stack.moveUp')} disabled={idx === 0} onclick={() => moveSection(id, col, idx - 1)}>
                    <Icon name="arrowUp" />
                  </button>
                  <button
                    type="button"
                    class="btn btn-sm"
                    title={t('stack.moveDown')} aria-label={t('stack.moveDown')}
                    disabled={idx === layout[col].length - 1}
                    onclick={() => moveSection(id, col, idx + 1)}
                  >
                    <Icon name="arrowDown" />
                  </button>
                  <button
                    type="button"
                    class="btn btn-sm"
                    title={col === 'left' ? t('stack.moveToRight') : t('stack.moveToLeft')} aria-label={col === 'left' ? t('stack.moveToRight') : t('stack.moveToLeft')}
                    onclick={() => moveSection(id, col === 'left' ? 'right' : 'left', 0)}
                  >
                    <Icon name={col === 'left' ? 'chevronRight' : 'chevronLeft'} />
                  </button>
                  <button type="button" class="btn btn-sm" title={t('stack.hideSection')} aria-label={t('stack.hideSection')} onclick={() => moveSection(id, 'hidden')}>
                    <Icon name="x" />
                  </button>
                </div>
              {/if}

              <div class="wbody">
                {#if id === 'attention'}
                  <div class="sec-head">
                    <h2 class="section-title">{sectionTitle('attention')}</h2>
                  </div>
                  <div class="attn-stack">
                    {#if stack.containers.length > 0}
                      <ProblemsCard
                        name={stack.name}
                        compose={savedCompose}
                        env={savedEnv}
                        editable={editable && !stack.self}
                        {onTab}
                        onSaved={onReloadStack}
                        onCount={(by) => {
                          problemCounts = by;
                          hasProblems = Object.keys(by).length > 0;
                        }}
                      />
                    {/if}
                    {#if pendingImages.length > 0}
                      <div class="attn-list">
                        {#each pendingImages as svc (svc.service)}
                          <div class="attn">
                            <Icon name="cloudDown" />
                            <span class="grow">
                              {#if svc.newerTag || svc.newerMajor}
                                {t('stack.imageUpdateTo')} <span class="mono">{svc.ref}</span> → <span class="mono">{svc.newerTag || svc.newerMajor}</span>
                              {:else}
                                {t('stack.newDigestFor')} <strong>{svc.service}</strong> (<span class="mono">{svc.ref}</span>)
                              {/if}
                            </span>
                            {#if stack.self}
                              {#if selfNode?.updateAvailable && selfNode.selfUpdate && selfNode.canUpdate}
                                <button type="button" class="btn btn-sm btn-primary" disabled={updatingSelf || stack.busy} onclick={onUpdateMoorage}>
                                  {updatingSelf ? t('stack.starting') : t('stack.updateTo', { version: selfNode.latest ?? '' })}
                                </button>
                              {:else if editable && !isOfficialMoorage(svc.ref) && (svc.status === 'update-available' || svc.status === 'pulled-not-applied')}
                                <button type="button" class="btn btn-sm btn-primary" disabled={stack.busy} onclick={() => onPullApplySelf(svc)}>
                                  {t('stack.pullApply')}
                                </button>
                              {:else}
                                <a class="btn btn-sm" href="#/settings/hosts">{t('stack.moorageUpdates')}</a>
                              {/if}
                            {:else if editable}
                              {#if svc.status === 'update-available' || svc.status === 'pulled-not-applied'}
                                <button type="button" class="btn btn-sm btn-primary" disabled={updatingImgs || stack.busy} onclick={onUpdateImages}>
                                  {updatingImgs ? t('stack.updating') : t('stack.update')}
                                </button>
                              {:else if svc.newerTag}
                                <button
                                  type="button"
                                  class="btn btn-sm"
                                  disabled={changingTag !== '' || stack.busy}
                                  onclick={() => onChangeTag(svc, svc.newerTag!)}
                                >
                                  {t('stack.changeTo', { tag: svc.newerTag })}
                                </button>
                              {/if}
                            {/if}
                          </div>
                        {/each}
                      </div>
                    {/if}
                    {#if attentionEmpty}
                      <p class="meta">{editing ? t('stack.attentionAutoHint') : t('stack.nothingNeedsAttention')}</p>
                    {/if}
                  </div>
                {:else if id === 'services'}
                  <div class="sec-head">
                    <h2 class="section-title">{sectionTitle('services')}</h2>
                  </div>
                  {#if stack.containers.length === 0}
                    <p class="meta">{editable ? t('stack.servicesEmptyEditable') : t('stack.servicesEmpty')}</p>
                  {:else}
                    <div class="svc-list">
                      {#each stack.containers as c (c.id)}
                        {@const st = stats[c.id]}
                        {@const svcName = c.service || c.name}
                        {@const sl = linkByService.get(svcName)}
                        {@const urls = ownUrls(c.urls)}
                        <div class="svc">
                          <span class="dot {c.state === 'running' ? (c.health === 'unhealthy' ? 'degraded' : 'up') : c.exitCode ? 'down' : ''}"></span>
                          <div class="svc-main">
                            <strong>{svcName}</strong>
                            {#if problemCounts[c.name]}
                              <span class="badge down">{t('stack.problems', { count: problemCounts[c.name] })}</span>
                            {/if}
                            <span class="meta mono svc-img" title={c.image}>{c.image}</span>
                          </div>
                          <div class="svc-acts">
                            <button type="button" class="btn btn-sm" onclick={() => onTab('logs')}><Icon name="logs" /> {t('stack.logs')}</button>
                            {#if isAdmin() && c.state === 'running'}
                              <button
                                type="button"
                                class="btn btn-sm"
                                disabled={!canTerminal}
                                title={canTerminal ? t('stack.openShell') : terminalHint}
                                onclick={() =>
                                  onTerminal({
                                    containerId: c.id,
                                    containerName: c.name || c.id,
                                    service: svcName,
                                  })}
                              >
                                <Icon name={canTerminal ? 'terminal' : 'lock'} /> {t('stack.terminal')}
                              </button>
                            {/if}
                          </div>
                          <div class="svc-sub meta">
                            {#if urls.length > 0}
                              {#each urls.slice(0, 2) as u (u)}
                                <a class="svc-url" href={u} target="_blank" rel="noopener noreferrer" title={u}>
                                  <Icon name="external" /> <span>{shortUrlLabel(u)}</span>
                                </a>
                                <QrLink url={u} />
                              {/each}
                              <AltUrls urls={c.altUrls} compact />
                              {#if sourceLabel(sl?.source)}
                                <span class="badge info">{sourceLabel(sl?.source)}</span>
                              {/if}
                            {:else if (c.urls?.length ?? 0) > 0}
                              {#if sourceLabel(sl?.source)}
                                <span class="badge info">{sourceLabel(sl?.source)}</span>
                              {/if}
                            {:else if sl?.note}
                              <span>{sl.note}</span>
                            {:else if c.ports?.length}
                              <span class="mono">{c.ports.join(', ')}</span>
                            {:else}
                              <span>{t('stack.noPublishedPort')}</span>
                            {/if}
                            {#if st && !st.memNote}
                              <span class="num">{st.memLimit ? t('stack.ramLimit', { used: formatBytes(st.memUsed), limit: formatBytes(st.memLimit) }) : t('stack.ram', { size: formatBytes(st.memUsed) })}</span>
                            {/if}
                            {#if st && !st.cpuNote}
                              <span class="num">{t('stack.cpu', { pct: st.cpu.toFixed(1) })}</span>
                            {/if}
                            <span>{c.status}</span>
                          </div>
                        </div>
                      {/each}
                    </div>
                    {#if statNote}<p class="meta" style="margin-top:5px">– {statNote}</p>{/if}
                  {/if}
                {:else if id === 'activity'}
                  <div class="sec-head">
                    <h2 class="section-title">{sectionTitle('activity')}</h2>
                    {#if stack.managed || stack.coolifyUuid}
                      <button type="button" class="linkish meta" onclick={() => onTab('history')}>{t('stack.openLogbook')}</button>
                    {/if}
                  </div>
                  {#if activity === null}
                    <SkeletonRows rows={3} compact />
                  {:else if activityErr}
                    <p class="meta">{activityErr}</p>
                  {:else if activity.length === 0}
                    <p class="meta">{t('stack.activityEmpty')}</p>
                  {:else}
                    <div class="tl">
                      {#each mergedActivity.slice(0, 4) as e (e.key)}
                        <div class="tl-row">
                          <span class="meta num when">{relTime(e.at)}</span>
                          <span class="mark {e.mark}"></span>
                          <span class="tl-txt">{e.count > 1 ? t('stack.activityRepeated', { count: e.count, text: e.text }) : e.text}</span>
                        </div>
                      {/each}
                    </div>
                  {/if}
                {:else if id === 'resources'}
                  <div class="sec-head">
                    <h2 class="section-title">{sectionTitle('resources')}</h2>
                  </div>
                  {#if stack.managed}
                    <MetricChart stack={stack.name} services={[...new Set(stack.containers.map((c) => c.service).filter(Boolean))].sort()} compact />
                  {:else}
                    <p class="meta">{t('stack.resourcesManagedOnly')}</p>
                  {/if}
                {:else if id === 'checks'}
                  <div class="sec-head">
                    <h2 class="section-title">{sectionTitle('checks')}</h2>
                    {#if editable}
                      <a href={`#/checks/new?host=${encodeURIComponent(app.host)}&stack=${encodeURIComponent(stack.name)}`}>{t('stack.checksAdd')}</a>
                    {/if}
                  </div>
                  {#if !health}
                    <SkeletonRows rows={2} compact />
                  {:else if health.checks.length === 0}
                    <p class="meta">{t('stack.checksEmpty')}</p>
                  {:else}
                    <div class="chk-list">
                      {#each health.checks as c (c.id)}
                        <a class="chk-item" href={'#/checks/' + c.id}>
                          <div class="chk-top">
                            <span class="dot {c.state.status}" title={checkStatusLabel[c.state.status]}></span>
                            <span class="chk-name">{c.name}</span>
                            <span class="meta num">{pct(c.uptime24h)}</span>
                          </div>
                          <Strip ticks={c.ticks} anchors={health.anchors} />
                        </a>
                      {/each}
                    </div>
                  {/if}
                {:else if id === 'setup'}
                  <div class="sec-head">
                    <h2 class="section-title">{sectionTitle('setup')}</h2>
                    {#if isAdmin() && imgInfo}
                      <button type="button" class="linkish meta" onclick={() => (showImageDetails = !showImageDetails)}>
                        {showImageDetails ? t('stack.hideImageOptions') : t('stack.imageOptions')}
                      </button>
                    {/if}
                  </div>
                  <dl class="kv">
                    <dt>{t('stack.metaHost')}</dt>
                    <dd>{app.hosts.find((h) => h.id === app.host)?.name ?? app.host}</dd>
                    <dt>{t('stack.metaPorts')}</dt>
                    <dd class="mono">{stack.containers.flatMap((c) => c.ports ?? []).join(', ') || '–'}</dd>
                    <dt>{t('stack.folder')}</dt>
                    <dd class="mono">{stack.location || (stack.managed ? stack.name : '–')}</dd>
                    <dt>{t('stack.source')}</dt>
                    <dd>
                      {#if gitLink?.linked}
                        {t('stack.gitBranch', { branch: gitLink.branch ?? '' })}
                        {#if editable}· <button type="button" class="linkish" onclick={() => onTab('compose')}>{t('stack.settings')}</button>{/if}
                      {:else if stack.managed && !stack.self}
                        {t('stack.localCompose')} {#if editable}· <button type="button" class="linkish" onclick={() => onTab('compose')}>{t('stack.followGit')}</button>{/if}
                      {:else if stack.coolifyUuid}
                        {t('stack.coolify')}
                      {:else}
                        {t('stack.external')}
                      {/if}
                    </dd>
                    <dt>{t('stack.updates')}</dt>
                    <dd>
                      {policyLabel(imgInfo?.policy)}
                      {#if isAdmin() && imgInfo}
                        · <button type="button" class="linkish" onclick={() => (showImageDetails = !showImageDetails)}>{t('stack.change')}</button>
                      {/if}
                    </dd>
                    <dt>{t('stack.network')}</dt>
                    <dd class="mono">{networkSummary()}</dd>
                  </dl>
                  {#if showImageDetails && imgInfo}
                    <div class="img-box">
                      {#if isAdmin()}
                        <div class="img-ctrl">
                          <div class="seg" role="group" aria-label={t('stack.imgPolicyLabel')}>
                            <button type="button" class:on={imgInfo.policy === 'off'} onclick={() => onSetImgPolicy('off')}>{t('stack.policyOff')}</button>
                            <button type="button" class:on={imgInfo.policy === 'notify'} onclick={() => onSetImgPolicy('notify')}>{t('stack.policyNotify')}</button>
                            <button
                              type="button"
                              class:on={imgInfo.policy === 'auto'}
                              disabled={Boolean(imgInfo.autoReason)}
                              title={imgInfo.autoReason || t('stack.policyAutoTitle')}
                              onclick={() => onSetImgPolicy('auto')}
                            >
                              {t('stack.policyAutoShort')}
                            </button>
                          </div>
                          <button type="button" class="btn btn-sm" onclick={onCheckImages} disabled={checkingImgs}>
                            <Icon name="refresh" /> {checkingImgs ? t('stack.checking') : t('stack.checkNow')}
                          </button>
                          {#if !stack.self && editable}
                            <button type="button" class="btn btn-sm" onclick={onUpdateImages} disabled={updatingImgs || stack.busy}>
                              <Icon name="cloudDown" /> {updatingImgs ? t('stack.updating') : t('stack.updateNow')}
                            </button>
                          {/if}
                        </div>
                      {/if}
                      {#if isAdmin() && !stack.self && imgInfo.policy !== 'off' && !imgInfo.autoReason}
                        <div class="img-ctrl">
                          <span class="meta">{t('stack.newerTags')}</span>
                          <div class="seg" role="radiogroup" aria-label={t('stack.newerTagsLabel')}>
                            {#each [['', t('stack.policyOff')], ['patch', t('stack.tagPatch')], ['minor', t('stack.tagMinor')]] as const as [level, label] (level)}
                              <button type="button" role="radio" aria-checked={(imgInfo.tagLevel ?? '') === level} class:on={(imgInfo.tagLevel ?? '') === level} onclick={() => onSetTagLevel(level)}>
                                {label}
                              </button>
                            {/each}
                          </div>
                        </div>
                        {#if imgInfo.tagLevel}
                          <p class="meta">{t('stack.newerTagsHint')}</p>
                        {/if}
                      {/if}
                      {#if imgMsg}
                        <p class={imgMsg.ok ? 'ok-txt' : 'error-text'}>{imgMsg.text}</p>
                      {/if}
                      {#if imgInfo.services.length > 0}
                        <ul class="img-rows">
                          {#each imgInfo.services as svc (svc.service)}
                            <li>
                              <span class="mono">{svc.service}</span>
                              <span class="meta">{imgStatusLabel(svc)}</span>
                              {#if svc.newerTag && editable}
                                <button type="button" class="btn btn-sm" disabled={changingTag !== '' || stack.busy} onclick={() => onChangeTag(svc, svc.newerTag!)}>
                                  → {svc.newerTag}
                                </button>
                              {/if}
                            </li>
                          {/each}
                        </ul>
                      {/if}
                      {#if imgInfo.lastUpdate}
                        {@const lu = imgInfo.lastUpdate}
                        <div class="lu-row meta">
                          <span>
                            {t('stack.lastUpdateBy', { result: lu.result, actor: lu.actor })}
                            {#if changedServices(lu).length}
                              · {changedServices(lu).map((s) => `${s.service} ${shortDigest(s.oldDigest || s.oldId)}→${shortDigest(s.newDigest || s.newId)}`).join(', ')}
                            {/if}
                          </span>
                          {#if editable && (lu.result === 'ok' || lu.result === 'up-failed') && lu.services?.some((s) => s.oldId || s.oldDigest)}
                            <button type="button" class="btn btn-sm" disabled={rollingBack || stack.busy} onclick={() => onRollbackUpdate(lu)}>
                              <Icon name="rollback" /> {t('stack.rollbackUpdate')}
                            </button>
                          {/if}
                        </div>
                      {/if}
                    </div>
                  {/if}
                {:else if id === 'data'}
                  <div class="sec-head">
                    <h2 class="section-title">{sectionTitle('data')}</h2>
                    {#if stack.managed && !stack.self}
                      <button type="button" class="linkish meta" onclick={() => onTab('snapshots')}>{t('stack.openSnapshots')}</button>
                    {/if}
                  </div>
                  {#if !stack.managed || stack.self}
                    <p class="meta">{t('stack.dataManagedOnly')}</p>
                  {:else if snapshots === null}
                    <SkeletonRows rows={2} compact />
                  {:else if snapshots.length === 0}
                    <p class="meta">{t('stack.dataEmpty')} <button type="button" class="linkish" onclick={() => onTab('snapshots')}>{t('stack.takeOne')}</button></p>
                  {:else}
                    {@const latest = snapshots[0]}
                    <dl class="kv">
                      <dt>{t('stack.snapshotsCount')}</dt>
                      <dd class="num">{snapshots.length}</dd>
                      <dt>{t('stack.latest')}</dt>
                      <dd>{relTime(latest.time)} · <span class="num">{sizeLabel(latest.size)}</span></dd>
                    </dl>
                  {/if}
                {:else if id === 'deps'}
                  <div class="sec-head">
                    <h2 class="section-title">{sectionTitle('deps')}</h2>
                    <button type="button" class="linkish meta" onclick={() => onTab('deps')}>{t('stack.depsManage')}</button>
                  </div>
                  {#if !depsData}
                    <SkeletonRows rows={2} compact />
                  {:else if usesDeps.length === 0 && usedByDeps.length === 0}
                    <p class="meta">{t('stack.depsEmpty')}</p>
                  {:else}
                    <dl class="kv">
                      <dt>{t('stack.depsUses')}</dt>
                      <dd>
                        {#if usesDeps.length === 0}{t('stack.depsNothing')}{:else}
                          {#each usesDeps as e, i (e.id)}{#if i > 0}, {/if}<a href={depHref(e.to.hostId, e.to.stack)}>{depName(e.to.hostId, e.to.stack)}</a>{/each}
                        {/if}
                      </dd>
                      <dt>{t('stack.depsUsedBy')}</dt>
                      <dd>
                        {#if usedByDeps.length === 0}{t('stack.depsNothing')}{:else}
                          {#each usedByDeps as e, i (e.id)}{#if i > 0}, {/if}<a href={depHref(e.from.hostId, e.from.stack)}>{depName(e.from.hostId, e.from.stack)}</a>{/each}
                        {/if}
                      </dd>
                    </dl>
                  {/if}
                {/if}
              </div>
            </section>
        {/each}
      </div>
    {/each}
  </div>
</div>

<style>
  .ov-wrap {
    display: grid;
    gap: 8px;
  }
  .tray {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
    padding: 10px 14px;
    border-radius: var(--r-card);
    background: var(--well);
  }
  .tray.over {
    outline: 2px dashed var(--primary);
    outline-offset: 2px;
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 4px 10px;
    border: 0;
    border-radius: 999px;
    background: var(--pier-raised);
    box-shadow: inset 0 0 0 1px var(--rope-stronger);
    color: var(--foam);
    font: 500 12px var(--font);
    cursor: grab;
  }
  .chip.meta {
    background: transparent;
    color: var(--haze);
    cursor: default;
  }
  .two {
    display: grid;
    grid-template-columns: minmax(0, 1.7fr) minmax(260px, 1fr);
    gap: 4px 30px;
    align-items: start;
  }
  .col {
    display: grid;
    gap: 2px;
    align-content: start;
    min-height: 60px;
  }
  .col.over {
    outline: 2px dashed var(--primary);
    outline-offset: 4px;
    border-radius: var(--r-card);
  }
  /* Patch 7: sections are flat rows inside the one panel – no cards, just a
     hairline between sections and denser padding. Short stagger on entry
     (the global reduced-motion rule in app.css turns it off). */
  .w {
    position: relative;
    padding: 14px 0 12px;
    border-top: 1px solid var(--rope);
    animation: m23-stagger 200ms var(--ease-out) backwards;
  }
  .col .w:first-child {
    border-top: 0;
    padding-top: 4px;
  }
  .col .w:nth-child(2) {
    animation-delay: 30ms;
  }
  .col .w:nth-child(3) {
    animation-delay: 60ms;
  }
  .col .w:nth-child(n + 4) {
    animation-delay: 90ms;
  }
  .editing .w {
    box-shadow: inset 0 0 0 1px var(--rope-stronger);
    border-radius: var(--r-card);
    padding: 14px;
    cursor: grab;
  }
  .editing .w .wbody {
    opacity: 0.45;
    pointer-events: none;
  }
  .w.drag {
    opacity: 0.4;
  }
  .handle {
    display: flex;
    align-items: center;
    gap: 6px;
    margin: -2px 0 8px;
    font-weight: 600;
    font-size: 13px;
    color: var(--foam);
  }
  .wtools {
    display: flex;
    gap: 4px;
    position: absolute;
    top: 10px;
    right: 12px;
  }
  .sec-head {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    justify-content: space-between;
    gap: 2px 10px;
    margin-bottom: 5px;
  }
  .w .section-title {
    font-size: 13px;
    font-weight: 500;
    color: var(--mist);
  }
  .sec-head .linkish {
    white-space: nowrap;
  }
  .attn-stack {
    display: grid;
    gap: 6px;
  }
  .attn-list {
    display: grid;
    gap: 5px;
  }
  .attn {
    display: flex;
    align-items: center;
    gap: 7px;
    flex-wrap: wrap;
    padding: 10px 14px;
    border-radius: var(--r-card);
    background: var(--signal-wash);
    color: var(--signal-text);
    font-size: 13px;
  }
  .attn .grow {
    flex: 1;
    min-width: 180px;
  }
  .svc-list {
    display: grid;
    container-type: inline-size;
  }
  /* a narrow card (340 px column, docked assistant): the buttons go under the name */
  @container (max-width: 440px) {
    .svc-acts {
      grid-column: 2 / -1;
    }
  }
  .svc {
    display: grid;
    grid-template-columns: 10px minmax(0, 1fr) auto;
    gap: 2px 9px;
    align-items: center;
    padding: 5px 2px;
    border-top: 1px solid var(--rope);
  }
  .svc:first-child {
    border-top: 0;
    padding-top: 2px;
  }
  .svc:last-child {
    padding-bottom: 2px;
  }
  .svc-main {
    display: flex;
    align-items: center;
    gap: 7px;
    font-size: 13px;
    flex-wrap: wrap;
    min-width: 0;
  }
  .svc-img {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 100%;
  }
  .svc-acts {
    display: flex;
    gap: 4px;
    flex-wrap: wrap;
  }
  .svc-acts .btn-sm {
    box-shadow: none;
    color: var(--haze);
  }
  .svc-acts .btn-sm:hover {
    color: var(--foam);
    background: var(--rope);
  }
  .svc-sub {
    grid-column: 2 / -1;
    display: flex;
    align-items: center;
    gap: 3px 10px;
    flex-wrap: wrap;
    font-size: 12px;
  }
  .svc-url {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--primary-text);
    text-decoration: none;
  }
  .svc-url:hover {
    text-decoration: underline;
  }
  .tl {
    display: grid;
    gap: 4px;
    font-size: 12.5px;
  }
  .tl-row {
    display: grid;
    grid-template-columns: 62px 8px minmax(0, 1fr);
    gap: 7px;
    align-items: baseline;
  }
  .when {
    font-size: 12px;
    white-space: nowrap;
  }
  .mark {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--haze);
  }
  .mark.deploy {
    background: var(--info);
  }
  .mark.alert {
    background: var(--adrift);
  }
  .mark.ok {
    background: var(--afloat);
  }
  .tl-txt {
    overflow-wrap: anywhere;
  }
  .chk-list {
    display: grid;
    gap: 6px;
  }
  .chk-item {
    display: grid;
    gap: 3px;
    color: inherit;
    text-decoration: none;
  }
  .chk-top {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .chk-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 13px;
    font-weight: 500;
  }
  .kv {
    display: grid;
    grid-template-columns: 78px minmax(0, 1fr);
    gap: 3px 10px;
    font-size: 12.5px;
    margin: 0;
  }
  .kv dt {
    color: var(--haze);
  }
  .kv dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .img-box {
    margin-top: 8px;
    padding-top: 8px;
    border-top: 1px solid var(--rope);
    display: grid;
    gap: 8px;
  }
  .img-ctrl {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .img-rows {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 4px;
    font-size: 12px;
  }
  .img-rows li {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .lu-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
    font-size: 12px;
  }
  .ok-txt {
    color: var(--afloat-text);
    font-size: 12px;
    margin: 0;
  }
  .linkish {
    border: 0;
    background: none;
    padding: 0;
    color: var(--primary-text);
    font: inherit;
    cursor: pointer;
  }
  .linkish:hover {
    text-decoration: underline;
  }
  @media (max-width: 1100px) {
    .two {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  .ov-wrap.narrow .two {
    grid-template-columns: minmax(0, 1fr);
  }
  .first-setup {
    display: grid;
    gap: 7px;
    padding: 12px 16px;
    border-radius: var(--r-card);
    background: var(--primary-wash);
  }
  .fs-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
  }
  .fs-title {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .fs-actions,
  .fs-code-row {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
  .fs-code {
    padding: 4px 10px;
    border-radius: var(--r-sm);
    background: var(--well);
    font-size: 13px;
    user-select: all;
  }
</style>
