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

  const actionLabel: Record<string, string> = {
    restart: 'Restart the stack',
    'pull-up': 'Pull new images & redeploy',
    start: 'Start the stack',
    stop: 'Stop the stack',
    exec: 'Run a command in a container',
  };
  const summary = $derived(
    taskStack.trim()
      ? `${actionLabel[taskAction]} “${taskStack.trim()}” on ${app.hosts.find((h) => h.id === taskHost)?.name ?? taskHost} whenever cron “${taskCron.trim()}” matches (hub local time).`
      : 'Pick a stack, a schedule and an action — the task then runs by itself, and every run lands in the audit log.',
  );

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
    <p class="meta">
      Runs one action on one stack on a cron schedule — e.g. restart a stack nightly, pull fresh images weekly,
      or run a maintenance command inside a container. Times are the hub’s local time.
    </p>
  </div>
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}
  <form class="grid-form" onsubmit={createTask}>
    <label class="field-wrap">
      <span>Task name</span>
      <input class="field" bind:value={taskName} placeholder="e.g. Nightly Nextcloud cron" required />
      <small class="meta">Shown in the list below and in the audit log.</small>
    </label>
    <div class="field-wrap">
      <span>Host</span>
      <Select
        label="Task host"
        value={taskHost}
        items={app.hosts.map((h) => ({ value: h.id, label: h.name }))}
        onchange={(v) => (taskHost = v)}
      />
      <small class="meta">The machine the stack runs on.</small>
    </div>
    <label class="field-wrap">
      <span>Stack</span>
      <input class="field mono" bind:value={taskStack} placeholder="Stack name, e.g. nextcloud" required />
      <small class="meta">Exact stack name on that host.</small>
    </label>
    <label class="field-wrap">
      <span>Schedule (cron)</span>
      <input class="field mono" bind:value={taskCron} placeholder="0 4 * * *" title="5-field cron: min hour day month weekday" required />
      <small class="meta">5 fields: minute hour day month weekday. <span class="mono">0 4 * * *</span> = daily 04:00 · <span class="mono">30 3 * * 0</span> = Sundays 03:30 · <span class="mono">*/15 * * * *</span> = every 15 minutes.</small>
    </label>
    <div class="field-wrap">
      <span>Action</span>
      <Select
        label="Task action"
        value={taskAction}
        items={[
          { value: 'restart', label: 'Restart the stack' },
          { value: 'pull-up', label: 'Pull new images & redeploy' },
          { value: 'start', label: 'Start the stack' },
          { value: 'stop', label: 'Stop the stack (stays down)' },
          { value: 'exec', label: 'Run a command in a container' },
        ]}
        onchange={(v) => (taskAction = v as typeof taskAction)}
      />
      <small class="meta">Pull &amp; redeploy updates the stack to the newest images, like Image updates.</small>
    </div>
    {#if taskAction === 'exec'}
      <label class="field-wrap">
        <span>Service (optional)</span>
        <input class="field mono" bind:value={taskService} placeholder="e.g. app — empty = first service" />
        <small class="meta">Which service’s container runs the command.</small>
      </label>
      <label class="field-wrap">
        <span>Command</span>
        <input class="field mono" bind:value={taskCommand} placeholder="e.g. php occ cron:run" required />
        <small class="meta">Runs inside the container, not on the host. A non-zero exit code marks the run failed.</small>
      </label>
    {/if}
    <p class="summary" role="status">{summary}</p>
    <div class="ractions">
      <button type="submit" class="btn btn-primary">Add task</button>
      <span class="meta">New tasks start enabled; disable or delete them below at any time.</span>
    </div>
  </form>
</section>

<section class="card card-pad panel-card">
  <h3 class="section-title">Scheduled tasks ({tasks.length})</h3>
  <p class="meta">“Run now” executes immediately without changing the schedule. Disabled tasks stay listed but never fire.</p>
  {#if loading && tasks.length === 0}
    <SkeletonRows rows={3} />
  {:else if tasks.length === 0}
    <p class="meta">No scheduled tasks yet — add the first one above.</p>
  {:else}
    <div class="rows">
      {#each tasks as t (t.id)}
        <div class="row-item">
          <div class="rmain">
            <div class="rtitle">
              <strong>{t.name}</strong>
              <span class="badge mono">{t.cron}</span>
              <span class="badge">{actionLabel[t.action] ?? t.action}</span>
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
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(230px, 100%), 1fr));
    gap: 10px;
  }
  .field-wrap {
    display: grid;
    gap: 4px;
    align-content: start;
    font-size: 13px;
    color: var(--foam);
  }
  .field-wrap .field {
    width: 100%;
  }
  .summary {
    grid-column: 1 / -1;
    margin: 0;
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--info-wash);
    box-shadow: inset 0 0 0 1px var(--info);
    font-size: 13px;
    line-height: 1.5;
    color: var(--foam);
  }
  .grid-form .ractions {
    grid-column: 1 / -1;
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
    padding: 7px 12px;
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
