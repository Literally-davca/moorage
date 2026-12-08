<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type ScheduledTask } from '../lib/api';
  import { app, stackLabel } from '../lib/state.svelte';
  import Icon from '../lib/Icon.svelte';
  import Select from '../lib/Select.svelte';
  import SkeletonRows from '../lib/SkeletonRows.svelte';

  let loading = $state(false);
  let error = $state('');
  let tasks = $state<ScheduledTask[]>([]);
  let taskName = $state('');
  let taskHost = $state(untrack(() => app.host));
  let taskStack = $state('');
  let taskCron = $state('0 4 * * *');
  let taskAction = $state<'restart' | 'start' | 'stop' | 'pull-up' | 'exec'>('restart');
  let taskService = $state('');
  let taskCommand = $state('');

  async function load() {
    loading = true;
    error = '';
    try {
      const r = await api.schedulerTasks();
      tasks = r.tasks;
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    untrack(() => void load());
  });

  async function createTask(e: SubmitEvent) {
    e.preventDefault();
    error = '';
    try {
      await api.saveSchedulerTask({
        name: taskName.trim(),
        hostId: taskHost,
        stack: taskStack.trim(),
        cron: taskCron.trim(),
        action: taskAction,
        service: taskService.trim(),
        command: taskCommand.trim(),
        enabled: true,
        channels: [],
      });
      taskName = '';
      taskStack = '';
      taskService = '';
      taskCommand = '';
      await load();
    } catch (e) {
      error = (e as Error).message;
    }
  }

  async function toggleTask(t: ScheduledTask) {
    error = '';
    try {
      await api.saveSchedulerTask({ ...t, enabled: !t.enabled });
      await load();
    } catch (e) {
      error = (e as Error).message;
    }
  }

  async function runTaskNow(id: number) {
    error = '';
    try {
      await api.runSchedulerTask(id);
      setTimeout(() => void load(), 1200);
    } catch (e) {
      error = (e as Error).message;
    }
  }

  async function deleteTask(id: number) {
    error = '';
    try {
      await api.deleteSchedulerTask(id);
      await load();
    } catch (e) {
      error = (e as Error).message;
    }
  }
</script>

<section class="card card-pad panel-card">
  <div class="card-head">
    <h3 class="section-title">New scheduled task</h3>
    <p class="meta">Uses 5-field cron syntax (minute hour day month weekday).</p>
  </div>
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}
  <form class="grid-form" onsubmit={createTask}>
    <input class="field" bind:value={taskName} placeholder="Task name (e.g. Nightly Nextcloud cron)" required />
    <div class="sel-wrap">
      <Select
        label="Task host"
        value={taskHost}
        items={app.hosts.map((h) => ({ value: h.id, label: h.name }))}
        onchange={(v) => (taskHost = v)}
      />
    </div>
    <input class="field mono" bind:value={taskStack} placeholder="Stack name" required />
    <input class="field mono" bind:value={taskCron} placeholder="0 4 * * *" title="5-field cron: min hour day month weekday" required />
    <div class="sel-wrap">
      <Select
        label="Task action"
        value={taskAction}
        items={[
          { value: 'restart', label: 'Restart' },
          { value: 'pull-up', label: 'Pull + Up' },
          { value: 'start', label: 'Start' },
          { value: 'stop', label: 'Stop' },
          { value: 'exec', label: 'Container exec' },
        ]}
        onchange={(v) => (taskAction = v as typeof taskAction)}
      />
    </div>
    {#if taskAction === 'exec'}
      <input class="field mono" bind:value={taskService} placeholder="Service (optional)" />
      <input class="field mono" bind:value={taskCommand} placeholder="Command (e.g. php occ cron:run)" required />
    {/if}
    <button type="submit" class="btn btn-primary">Add task</button>
  </form>
</section>

<section class="card card-pad panel-card">
  <h3 class="section-title">Scheduled tasks</h3>
  {#if loading && tasks.length === 0}
    <SkeletonRows rows={3} />
  {:else if tasks.length === 0}
    <p class="meta">No scheduled tasks configured yet.</p>
  {:else}
    <div class="rows">
      {#each tasks as t (t.id)}
        <div class="row-item">
          <div class="rmain">
            <div class="rtitle">
              <strong>{t.name}</strong>
              <span class="badge mono">{t.cron}</span>
              <span class="badge">{t.action}</span>
              <span class="badge {t.enabled ? 'up' : ''}">{t.enabled ? 'Enabled' : 'Disabled'}</span>
              <span class="meta mono">{t.hostId}/{t.stackDisplayName || stackLabel(t.hostId, t.stack)}</span>
            </div>
            {#if t.lastStatus}
              <div class="meta mono">Last: {t.lastStatus}{t.lastRunAt ? ` · ${new Date(t.lastRunAt).toLocaleString()}` : ''}</div>
            {/if}
          </div>
          <div class="ractions">
            <button type="button" class="btn btn-sm" onclick={() => t.id != null && runTaskNow(t.id)}><Icon name="play" /> Run now</button>
            <button type="button" class="btn btn-sm" onclick={() => toggleTask(t)}>{t.enabled ? 'Disable' : 'Enable'}</button>
            <button type="button" class="btn btn-sm btn-ghost btn-danger" onclick={() => t.id != null && deleteTask(t.id)} aria-label="Delete task"><Icon name="trash" /></button>
          </div>
        </div>
      {/each}
    </div>
  {/if}
</section>

<style>
  .panel-card {
    display: grid;
    gap: 10px;
  }
  .card-head {
    display: grid;
    gap: 2px;
  }
  .card-head h3,
  .card-head p {
    margin: 0;
  }
  .grid-form {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    align-items: center;
  }
  .grid-form .field {
    flex: 1 1 160px;
  }
  .rows {
    display: grid;
    gap: 8px;
  }
  .row-item {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 10px;
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--well);
    box-shadow: inset 0 0 0 1px var(--rope);
    flex-wrap: wrap;
  }
  .rmain {
    display: grid;
    gap: 4px;
    min-width: 0;
  }
  .rtitle,
  .ractions {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
</style>
