<script lang="ts">
  let { rows = 4, compact = false }: { rows?: number; compact?: boolean } = $props();

  const widths = [58, 72, 46, 65, 52, 78];
</script>

<div class="skel-rows" class:compact aria-busy="true" aria-label="Loading">
  {#each Array.from({ length: rows }, (_, i) => i) as i (i)}
    <div class="skel-row">
      <span class="skeleton skel-dot"></span>
      <div class="skel-main">
        <span class="skeleton skel-title" style="width:{widths[i % widths.length]}%"></span>
        {#if !compact}
          <span class="skeleton skel-sub" style="width:{Math.max(28, widths[(i + 2) % widths.length] - 18)}%"></span>
        {/if}
      </div>
      <span class="skeleton skel-end"></span>
    </div>
  {/each}
</div>

<style>
  .skel-rows {
    display: grid;
    gap: 10px;
  }
  .skel-rows.compact {
    gap: 8px;
  }
  .skel-row {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 8px 4px;
  }
  .skel-rows.compact .skel-row {
    padding: 4px 2px;
  }
  .skel-dot {
    width: 10px;
    height: 10px;
    border-radius: 50%;
    flex: none;
  }
  .skel-main {
    flex: 1;
    min-width: 0;
    display: grid;
    gap: 6px;
  }
  .skel-title {
    display: block;
    height: 13px;
  }
  .skel-sub {
    display: block;
    height: 10px;
  }
  .skel-end {
    width: 56px;
    height: 12px;
    flex: none;
  }
</style>
