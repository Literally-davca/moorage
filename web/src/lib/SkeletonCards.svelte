<script lang="ts">
  let { count = 4, cols = 2 }: { count?: number; cols?: number } = $props();
</script>

<div class="skel-cards" style="--skel-cols:{cols}" aria-busy="true" aria-label="Loading">
  {#each Array.from({ length: count }, (_, i) => i) as i (i)}
    <div class="card card-pad skel-card">
      <div class="skel-top">
        <span class="skeleton skel-dot"></span>
        <span class="skeleton skel-name" style="width:{52 + (i % 3) * 14}%"></span>
        <span class="skeleton skel-badge"></span>
      </div>
      <span class="skeleton skel-meta"></span>
      <span class="skeleton skel-spark"></span>
    </div>
  {/each}
</div>

<style>
  .skel-cards {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
    gap: 12px;
  }
  .skel-card {
    display: grid;
    gap: 10px;
  }
  .skel-top {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .skel-dot {
    width: 10px;
    height: 10px;
    border-radius: 50%;
    flex: none;
  }
  .skel-name {
    height: 14px;
    flex: 1;
  }
  .skel-badge {
    width: 48px;
    height: 18px;
    border-radius: var(--r-md);
  }
  .skel-meta {
    height: 11px;
    width: 70%;
  }
  .skel-spark {
    height: 26px;
    width: 100%;
  }
</style>
