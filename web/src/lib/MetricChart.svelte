<script lang="ts">
  import { untrack } from 'svelte';
  import { api, formatBytes, type MetricPoint, type MetricRange } from './api';
  import { app } from './state.svelte';
  import Select from './Select.svelte';

  // M21I / M23 B: resource history as an interactive plain SVG line with points,
  // crosshair tooltip, keyboard navigation, and Variant E granularity.
  let { stack, services = [], compact = false }: { stack?: string; services?: string[]; compact?: boolean } = $props();

  let service = $state('');
  let containersOnly = $state(false);
  let range = $state<MetricRange>('24h');
  let points = $state<MetricPoint[] | null>(null);
  let error = $state('');
  let metric = $state<'mem' | 'cpu' | 'disk' | 'net'>('mem');
  // per service and host CPU / network are kept for 30 days at most
  const ranges = $derived<MetricRange[]>(
    service || (!stack && (metric === 'cpu' || metric === 'net')) ? ['1h', '24h', '7d', '30d'] : ['1h', '24h', '7d', '30d', '1y'],
  );

  let svgW = $state(320);
  let hoverIdx = $state<number | null>(null);
  let focusIdx = $state<number | null>(null);
  let nowMs = $state(Date.now());

  $effect(() => {
    if (!ranges.includes(range)) range = '30d';
    const r = range;
    void app.host;
    const s = stack;
    const extra = s ? { service } : { series: metric === 'cpu' || metric === 'net' ? metric : undefined };
    hoverIdx = null;
    focusIdx = null;
    nowMs = Date.now();
    untrack(() => {
      api.metrics(r, s, extra)
        .then((x) => {
          points = x.points;
          containersOnly = !!x.containers;
          error = '';
          nowMs = Date.now();
        })
        .catch((e) => (error = (e as Error).message));
    });
  });

  const padX = 6;
  const padY = 6;
  const vw = $derived(Math.max(120, svgW));
  const H = $derived(compact ? 54 : 96);
  // network has two lines: received (the main one) and sent (in place of the peak)
  const value = (p: MetricPoint) =>
    stack ? (metric === 'cpu' ? p.cpu : p.mem) : metric === 'net' ? p.mem : metric === 'cpu' ? p.cpu : metric === 'disk' ? p.diskPct : p.memPct;
  const peak = (p: MetricPoint) =>
    stack ? (metric === 'cpu' ? p.cpuMax : p.memMax) : metric === 'net' ? p.cpu : metric === 'cpu' ? p.cpuMax : metric === 'disk' ? p.diskPct : p.memPctMax;
  const second = $derived(metric === 'net' ? 'sent' : 'peak');
  const top = $derived.by(() => {
    if (!points?.length) return 1;
    const m = Math.max(...points.map(peak), ...points.map(value));
    return !stack && metric !== 'net' ? 100 : m > 0 ? m * 1.1 : 1;
  });
  const span = $derived(points && points.length > 1 ? points[points.length - 1].t - points[0].t || 1 : 1);
  const px = (p: MetricPoint) => padX + ((p.t - (points?.[0].t ?? 0)) / span) * (vw - padX * 2);
  const py = (v: number) => H - padY - (v / top) * (H - padY * 2);
  const coords = $derived(
    (points ?? []).map((p) => ({
      x: px(p),
      y: py(value(p)),
      yPeak: py(peak(p)),
      p,
    })),
  );
  const line = $derived(coords.map((c) => `${c.x.toFixed(1)},${c.y.toFixed(1)}`).join(' '));
  const peakLine = $derived(coords.map((c) => `${c.x.toFixed(1)},${c.yPeak.toFixed(1)}`).join(' '));

  const showAllDots = $derived.by(() => {
    if (coords.length < 2) return false;
    let minGap = Infinity;
    for (let i = 1; i < coords.length; i++) {
      const g = coords[i].x - coords[i - 1].x;
      if (g < minGap) minGap = g;
    }
    return minGap >= 6;
  });

  const activeIdx = $derived(hoverIdx ?? focusIdx);
  const activeCoord = $derived(activeIdx !== null && coords[activeIdx] ? coords[activeIdx] : null);

  const fmt = (v: number) => (metric === 'net' ? `${formatBytes(v)}/s` : stack && metric === 'mem' ? formatBytes(v) : `${Math.round(v)} %`);
  const last = $derived(points?.length ? points[points.length - 1] : null);
  const maxVal = $derived(points?.length ? Math.max(...points.map(peak)) : 0);
  const metrics = $derived<{ id: typeof metric; label: string }[]>(
    stack
      ? [{ id: 'mem', label: 'RAM' }, { id: 'cpu', label: 'CPU' }]
      : [{ id: 'mem', label: 'RAM' }, { id: 'cpu', label: 'CPU' }, { id: 'net', label: 'Network' }, { id: 'disk', label: 'Disk' }],
  );

  function fmtStamp(unixSec: number): string {
    const d = new Date(unixSec * 1000);
    if (range === '30d' || range === '1y') {
      return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' }) + ' ' +
        d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', hour12: false });
    }
    if (range === '7d') {
      return d.toLocaleDateString(undefined, { weekday: 'short' }) + ' ' +
        d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', hour12: false });
    }
    return d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', hour12: false });
  }

  function relAge(unixSec: number): string {
    const diff = Math.max(0, Math.round(nowMs / 1000 - unixSec));
    if (diff < 60) return 'just now';
    const mins = Math.floor(diff / 60);
    if (mins < 60) return `${mins} min ago`;
    const hours = Math.floor(mins / 60);
    const remMins = mins % 60;
    if (hours < 24) return remMins > 0 ? `${hours} h ${remMins} min ago` : `${hours} h ago`;
    const days = Math.floor(hours / 24);
    const remHours = hours % 24;
    return remHours > 0 ? `${days} d ${remHours} h ago` : `${days} d ago`;
  }

  function nearestIndex(clientX: number, rect: DOMRect): number | null {
    if (!coords.length || rect.width <= 0) return null;
    const x = ((clientX - rect.left) / rect.width) * vw;
    let best = 0;
    let bestDist = Infinity;
    for (let i = 0; i < coords.length; i++) {
      const d = Math.abs(coords[i].x - x);
      if (d < bestDist) {
        bestDist = d;
        best = i;
      }
    }
    return best;
  }

  function onPointerMove(e: PointerEvent) {
    const el = e.currentTarget as HTMLElement;
    hoverIdx = nearestIndex(e.clientX, el.getBoundingClientRect());
  }

  function onKeyDown(e: KeyboardEvent) {
    if (!coords.length) return;
    if (e.key === 'Escape') {
      hoverIdx = null;
      focusIdx = null;
      return;
    }
    const cur = focusIdx ?? hoverIdx ?? coords.length - 1;
    let next: number | null = null;
    if (e.key === 'ArrowLeft') next = Math.max(0, cur - 1);
    else if (e.key === 'ArrowRight') next = Math.min(coords.length - 1, cur + 1);
    else if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = coords.length - 1;
    if (next !== null) {
      e.preventDefault();
      hoverIdx = null;
      focusIdx = next;
    }
  }

  function onFocus() {
    if (coords.length && focusIdx === null && hoverIdx === null) {
      focusIdx = coords.length - 1;
    }
  }

  const activeText = $derived.by(() => {
    if (!activeCoord) return '';
    const p = activeCoord.p;
    const val = fmt(value(p));
    const pk = fmt(peak(p));
    const metricTxt = pk !== val ? `${val} (${second} ${pk})` : val;
    return `${metricTxt} · ${fmtStamp(p.t)} · ${relAge(p.t)}`;
  });

  // C8: draw-in key changes only on range/metric/stack change, never on routine data updates
  const drawKey = $derived(`${stack ?? ''}:${service}:${range}:${metric}`);

  const tipLeftPct = $derived.by(() => {
    if (!activeCoord) return 50;
    const raw = (activeCoord.x / vw) * 100;
    return Math.max(14, Math.min(86, raw));
  });
</script>

<div class="mc">
  <div class="mc-head">
    <div class="seg" role="group" aria-label="Metric">
      {#each metrics as m (m.id)}
        <button type="button" class:on={metric === m.id} aria-pressed={metric === m.id} onclick={() => (metric = m.id)}>{m.label}</button>
      {/each}
    </div>
    <div class="seg" role="group" aria-label="Range">
      {#each ranges as r (r)}
        <button type="button" class:on={range === r} aria-pressed={range === r} onclick={() => (range = r)}>{r}</button>
      {/each}
    </div>
  </div>
  {#if services.length > 1}
    <Select label="Service" value={service} onchange={(v) => (service = v)}
      items={[{ value: '', label: 'Whole stack' }, ...services.map((s) => ({ value: s, label: s }))]} />
  {/if}
  {#if containersOnly && metric === 'net'}
    <p class="meta">Traffic of the containers: the host's own interfaces aren't visible from Moorage's container network.</p>
  {/if}
  {#if error}
    <p class="meta">{error}</p>
  {:else if points === null}
    <div class="skeleton" aria-busy="true" style="height:{H}px"></div>
  {:else if points.length === 0 && !stack && (metric === 'cpu' || metric === 'net')}
    <p class="meta">Nothing recorded yet. It takes two minutes to start; an older agent doesn't send it at all.</p>
  {:else if points.length < 2}
    <p class="meta">No history yet – Moorage records it every minute.</p>
  {:else}
    <div
      class="mc-plot"
      tabindex="0"
      role="slider"
      aria-label="{metrics.find((m) => m.id === metric)?.label} history over {range}. Use left and right arrows to inspect points."
      aria-valuemin={0}
      aria-valuemax={Math.max(0, coords.length - 1)}
      aria-valuenow={activeIdx ?? Math.max(0, coords.length - 1)}
      aria-valuetext={activeText || `${fmt(last ? value(last) : 0)}`}
      bind:clientWidth={svgW}
      onpointermove={onPointerMove}
      onpointerleave={() => (hoverIdx = null)}
      onfocus={onFocus}
      onblur={() => (focusIdx = null)}
      onkeydown={onKeyDown}
    >
      <svg viewBox="0 0 {vw} {H}" style="height:{H}px" aria-hidden="true">
        <polyline class="peak" points={peakLine} />
        {#key drawKey}
          <polyline class="avg draw-in" pathLength="1" points={line} />
        {/key}
        {#if showAllDots}
          {#each coords as c, i (c.p.t)}
            {#if i !== activeIdx}
              <circle class="dot" cx={c.x} cy={c.y} r="2.2" />
            {/if}
          {/each}
        {/if}
        {#if activeCoord}
          <line class="crosshair" x1={activeCoord.x} y1={2} x2={activeCoord.x} y2={H - 2} />
          <circle class="dot-active" cx={activeCoord.x} cy={activeCoord.y} r="4" />
        {/if}
      </svg>
      {#if activeCoord}
        <div class="mc-tip num" style="left:{tipLeftPct}%">
          <div class="mc-tip-val">
            <strong>{fmt(value(activeCoord.p))}</strong>
            {#if fmt(peak(activeCoord.p)) !== fmt(value(activeCoord.p))}
              <span class="mc-tip-peak">{second} {fmt(peak(activeCoord.p))}</span>
            {/if}
          </div>
          <div class="mc-tip-time">{fmtStamp(activeCoord.p.t)} · {relAge(activeCoord.p.t)}</div>
        </div>
      {/if}
      <div class="sr-only" aria-live="polite">{activeText}</div>
    </div>
    <p class="meta num mc-foot">
      {#if activeCoord}
        {fmtStamp(activeCoord.p.t)} · {relAge(activeCoord.p.t)} · {fmt(value(activeCoord.p))}
      {:else}
        {#if metric === 'net'}
          received {fmt(last ? value(last) : 0)} · sent {fmt(last ? peak(last) : 0)}
        {:else}
          now {fmt(last ? value(last) : 0)} · peak {fmt(maxVal)}
        {/if}
      {/if}
    </p>
  {/if}
</div>

<style>
  .mc {
    display: grid;
    gap: 6px;
  }
  .mc-head {
    display: flex;
    justify-content: space-between;
    gap: 6px;
    flex-wrap: wrap;
  }
  .mc-plot {
    position: relative;
    outline: none;
    border-radius: var(--r-sm);
    touch-action: pan-y;
  }
  .mc-plot:focus-visible {
    box-shadow: 0 0 0 2px var(--afloat);
  }
  svg {
    width: 100%;
    display: block;
    overflow: visible;
  }
  polyline {
    fill: none;
  }
  .avg {
    stroke: var(--afloat);
    stroke-width: 1.5;
  }
  .avg.draw-in {
    stroke-dasharray: 1;
    stroke-dashoffset: 0;
    animation: mc-draw 240ms var(--ease-out);
  }
  @keyframes mc-draw {
    from {
      stroke-dashoffset: 1;
    }
  }
  .peak {
    stroke: var(--rope-stronger);
    stroke-width: 1;
  }
  .dot {
    fill: var(--afloat);
  }
  .crosshair {
    stroke: var(--rope-stronger);
    stroke-width: 1;
    stroke-dasharray: 2 2;
  }
  .dot-active {
    fill: var(--afloat);
    stroke: var(--pier);
    stroke-width: 2;
  }
  .mc-tip {
    position: absolute;
    bottom: calc(100% + 4px);
    transform: translateX(-50%);
    padding: 4px 8px;
    border-radius: var(--r-sm);
    background: var(--pier-raised);
    border: 1px solid var(--rope-stronger);
    box-shadow: var(--shadow-sm, 0 2px 8px rgb(0 0 0 / 0.25));
    color: var(--foam);
    font-size: 11px;
    line-height: 1.3;
    white-space: nowrap;
    pointer-events: none;
    z-index: 4;
  }
  .mc-tip-val {
    display: flex;
    gap: 6px;
    align-items: baseline;
  }
  .mc-tip-peak,
  .mc-tip-time {
    color: var(--haze);
    font-size: 10px;
  }
  .mc-foot {
    margin: 0;
  }
  .seg {
    display: inline-flex;
    padding: 2px;
    border-radius: var(--r-md);
    background: var(--well);
  }
  .seg button {
    height: 22px;
    padding: 0 7px;
    border: 0;
    border-radius: var(--r-sm);
    background: transparent;
    color: var(--haze);
    font: 500 11px var(--font);
    cursor: pointer;
  }
  .seg button.on {
    background: var(--pier-raised);
    color: var(--foam);
  }
</style>
