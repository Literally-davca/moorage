<script lang="ts">
  import { untrack } from 'svelte';
  import { api } from '../lib/api';

  let { hostId }: { hostId: string } = $props();

  let on = $state(false);
  let why = $state('');
  let loaded = $state(false);
  let busy = $state(false);
  let error = $state('');

  $effect(() => {
    untrack(() => {
      api
        .resticSnapshots(hostId)
        .then((r) => {
          on = r.on;
          why = r.why ?? '';
          loaded = true;
        })
        .catch((e) => (error = (e as Error).message));
    });
  });

  async function change(next: boolean) {
    busy = true;
    error = '';
    try {
      await api.setResticSnapshots(hostId, next);
      on = next;
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
</script>

{#if loaded}
  <label class="check">
    <input type="checkbox" checked={on} disabled={busy || (!!why && !on)} onchange={(e) => change(e.currentTarget.checked)} />
    Also back up stack snapshots
  </label>
  {#if why && !on}<p class="meta">{why}</p>{/if}
{/if}
{#if error}<p class="error-text" role="alert">{error}</p>{/if}

<style>
  .check {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 13px;
  }
</style>
