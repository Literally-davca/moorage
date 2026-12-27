<script lang="ts">
  // Segmented switch (Patch 7, OW direction): the whole scale stays visible
  // instead of hiding behind a dropdown — Off / Advise / Propose / Auto and
  // friends. The current choice lifts out of the track; an option marked
  // `auto` fills blue when current, because it acts without asking.
  export interface SegmentOption {
    value: string;
    label: string;
    auto?: boolean;
    disabled?: boolean;
    title?: string;
  }
  let {
    label,
    value,
    options,
    onchange,
  }: {
    label: string;
    value: string;
    options: SegmentOption[];
    onchange: (value: string) => void;
  } = $props();
</script>

<div class="seg" role="radiogroup" aria-label={label}>
  {#each options as o (o.value)}
    <button
      type="button"
      role="radio"
      aria-checked={value === o.value}
      class:cur={value === o.value}
      class:auto={o.auto}
      disabled={o.disabled}
      title={o.title}
      onclick={() => onchange(o.value)}
    >
      {o.label}
    </button>
  {/each}
</div>

<style>
  .seg {
    display: inline-flex;
    flex-wrap: wrap;
    gap: 2px;
    padding: 3px;
    border-radius: 999px;
    background: var(--asst-seg);
    max-width: 100%;
  }
  .seg button {
    appearance: none;
    border: 0;
    background: transparent;
    color: var(--mist);
    font: 500 12px var(--font);
    padding: 4px 11px;
    border-radius: 999px;
    cursor: pointer;
    white-space: nowrap;
    transition:
      background 150ms var(--ease-out),
      color 150ms var(--ease-out),
      transform 120ms var(--ease-out);
  }
  .seg button:active:not(:disabled) {
    transform: scale(0.97);
  }
  .seg button:disabled {
    opacity: 0.55;
    cursor: default;
  }
  .seg button.cur {
    background: var(--asst-seg-cur);
    color: var(--asst-seg-cur-ink);
    box-shadow: 0 1px 2px oklch(0.3 0.02 var(--hue) / 0.2);
  }
  .seg button.cur.auto {
    background: var(--asst-seg-auto);
    color: #fff;
  }
  .seg button:focus-visible {
    outline: 2px solid var(--buoy);
    outline-offset: 1px;
  }
  @media (prefers-reduced-motion: reduce) {
    .seg button {
      transition: none;
    }
  }
</style>
