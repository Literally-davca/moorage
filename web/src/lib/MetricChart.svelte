<script lang="ts">
  import { untrack } from 'svelte';
  import { api, formatBytes, type MetricPoint, type MetricRange } from './api';
  import { app } from './state.svelte';

  // M21I: resource history as a plain SVG line (no chart library, like the check strips).
  // Without a stack it's the host: memory and the fullest disk in percent; with a stack
  // its CPU and memory.
  let { stack, compact = false }: { stack?: string; compact?: boolean } = $props();

  const ranges: MetricRange[] = ['1h', '24h', '7d', '30d', '1y'];
  let range = $state<MetricRange>('24h');
  let points = $state<MetricPoint[] | null>(null);
  let error = $state('');
  let metric = $state<'mem' | 'cpu' | 'disk'>('mem');

  $effect(() => {
    const r = range;
    void app.host;
    const s = stack;
    untrack(() => {
      api.metrics(r, s)
        .then((x) => ((points = x.points), (error = '')))
        .catch((e) => (error = (e as Error).message));
    });
  });

  const W = 300;
  const H = $derived(compact ? 48 : 90);
  const value = (p: MetricPoint) => (stack ? (metric === 'cpu' ? p.cpu : p.mem) : metric === 'disk' ? p.diskPct : p.memPct);
  const peak = (p: MetricPoint) => (stack ? (metric === 'cpu' ? p.cpuMax : p.memMax) : metric === 'disk' ? p.diskPct : p.memPctMax);
  const top = $derived.by(() => {
    if (!points?.length) return 1;
    const m = Math.max(...points.map(peak));
    return !stack ? 100 : m > 0 ? m * 1.1 : 1;
  });
  const span = $derived(points && points.length > 1 ? points[points.length - 1].t - points[0].t || 1 : 1);
  const xy = (p: MetricPoint, v: number) =>
    `${(((p.t - (points?.[0].t ?? 0)) / span) * W).toFixed(1)},${(H - (v / top) * (H - 4) - 2).toFixed(1)}`;
  const line = $derived((points ?? []).map((p) => xy(p, value(p))).join(' '));
  const peakLine = $derived((points ?? []).map((p) => xy(p, peak(p))).join(' '));
  const fmt = (v: number) => (stack && metric === 'mem' ? formatBytes(v) : `${Math.round(v)} %`);
  const last = $derived(points?.length ? points[points.length - 1] : null);
  const max = $derived(points?.length ? Math.max(...points.map(peak)) : 0);
  const metrics = $derived<{ id: typeof metric; label: string }[]>(
    stack ? [{ id: 'mem', label: 'RAM' }, { id: 'cpu', label: 'CPU' }] : [{ id: 'mem', label: 'RAM' }, { id: 'disk', label: 'Disk' }],
  );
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
  {#if error}
    <p class="meta">{error}</p>
  {:else if points === null}
    <div class="skeleton" style="height:{H}px"></div>
  {:else if points.length < 2}
    <p class="meta">No history yet – Moorage records it every 5 minutes.</p>
  {:else}
    <svg viewBox="0 0 {W} {H}" preserveAspectRatio="none" style="height:{H}px" role="img"
      aria-label="{metrics.find((m) => m.id === metric)?.label} over {range}: now {fmt(last ? value(last) : 0)}, peak {fmt(max)}">
      <polyline class="peak" points={peakLine} />
      <polyline class="avg" points={line} />
    </svg>
    <p class="meta num mc-foot">now {fmt(last ? value(last) : 0)} · peak {fmt(max)}</p>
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
  svg {
    width: 100%;
    display: block;
  }
  polyline {
    fill: none;
    vector-effect: non-scaling-stroke;
  }
  .avg {
    stroke: var(--afloat);
    stroke-width: 1.5;
  }
  .peak {
    stroke: var(--rope-stronger);
    stroke-width: 1;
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
