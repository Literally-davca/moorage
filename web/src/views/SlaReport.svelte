<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type Channel } from '../lib/api';
  import { isAdmin } from '../lib/state.svelte';
  import Select from '../lib/Select.svelte';

  const now = new Date();
  const lastMonth = new Date(now.getFullYear(), now.getMonth() - 1, 1);
  let month = $state(`${lastMonth.getFullYear()}-${String(lastMonth.getMonth() + 1).padStart(2, '0')}`);
  let channels = $state<Channel[]>([]);
  let channelId = $state(0);
  let error = $state('');

  $effect(() => {
    untrack(async () => {
      if (!isAdmin()) return;
      try {
        channels = await api.channels();
        channelId = (await api.reportSchedule()).channelId;
      } catch (e) {
        error = (e as Error).message;
      }
    });
  });

  async function setChannel(v: string) {
    error = '';
    try {
      await api.saveReportSchedule(Number(v));
      channelId = Number(v);
    } catch (e) {
      error = (e as Error).message;
    }
  }
</script>

<section class="card card-pad report" aria-label="Monthly report">
  <h2 class="section-title">Monthly report</h2>
  <div class="row">
    <input class="field mono" type="month" bind:value={month} aria-label="Month" />
    <a class="btn" href={`/api/reports/sla?month=${month}&format=md`} download>Markdown</a>
    <a class="btn btn-ghost" href={`/api/reports/sla?month=${month}`} download={`moorage-report-${month}.json`}>JSON</a>
  </div>
  {#if isAdmin() && channels.length}
    <div class="row">
      <span class="meta">Send a summary on the 1st of each month to</span>
      <Select label="Monthly summary channel" value={String(channelId)}
        items={[{ value: '0', label: 'Nobody' }, ...channels.map((c) => ({ value: String(c.id), label: c.name }))]}
        onchange={(v) => void setChannel(v)} />
    </div>
  {/if}
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}
</section>

<style>
  .report {
    display: grid;
    gap: 10px;
  }
  .row {
    display: flex;
    gap: 8px;
    align-items: center;
    flex-wrap: wrap;
  }
  .row .field {
    width: auto;
  }
</style>