<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon, { type IconName } from './Icon.svelte';
  import { ADDON_GUIDES } from './addonSettings';

  let {
    addonId,
    title,
    icon,
    description,
    category,
    statusLabel = 'Enabled',
    statusTone = 'up',
    docsUrl,
    headerActions,
    children,
  }: {
    addonId: string;
    title: string;
    icon: IconName;
    description: string;
    category?: string;
    statusLabel?: string;
    statusTone?: 'up' | 'degraded' | 'info' | '';
    docsUrl?: string;
    headerActions?: Snippet;
    children: Snippet;
  } = $props();

  let guideOpen = $state(false);
  const guide = $derived(ADDON_GUIDES[addonId]);
</script>

<div class="addon-shell">
  <section class="card card-pad shell-head">
    <div class="head-top">
      <div class="head-main">
        <a class="back-link meta" href="#/settings/addons">
          <Icon name="chevronLeft" /> Add-ons
        </a>
        <div class="title-row">
          <h2 class="section-title title">
            <Icon name={icon} /> {title}
          </h2>
          {#if category}<span class="badge">{category}</span>{/if}
          {#if statusLabel}<span class="badge {statusTone}">{statusLabel}</span>{/if}
        </div>
        {#if description}<p class="meta desc">{description}</p>{/if}
      </div>
      <div class="head-actions">
        {#if headerActions}{@render headerActions()}{/if}
        {#if guide || docsUrl}
          <button
            type="button"
            class="btn btn-sm btn-ghost"
            onclick={() => (guideOpen = !guideOpen)}
            aria-expanded={guideOpen}
          >
            <Icon name="info" /> {guideOpen ? 'Hide guide' : 'Guide'}
          </button>
        {/if}
        {#if docsUrl && !guide}
          <a class="btn btn-sm btn-ghost" href={docsUrl} target="_blank" rel="noopener noreferrer">
            Docs <Icon name="external" />
          </a>
        {/if}
      </div>
    </div>

    {#if guideOpen && (guide || docsUrl)}
      <div class="guide-box">
        <div class="guide-head">
          <strong>{guide?.title ?? `${title} Docs`}</strong>
          {#if docsUrl}
            <a class="meta" href={docsUrl} target="_blank" rel="noopener noreferrer">
              Full docs <Icon name="external" />
            </a>
          {/if}
        </div>
        {#if guide}
          <ol class="guide-steps">
            {#each guide.steps as step, si (si)}
              <li>{step}</li>
            {/each}
          </ol>
          {#if guide.envNote}
            <p class="meta mono">{guide.envNote}</p>
          {/if}
        {/if}
      </div>
    {/if}
  </section>

  <div class="shell-body">
    {@render children()}
  </div>
</div>

<style>
  .addon-shell {
    display: grid;
    gap: 12px;
    min-width: 0;
  }
  .shell-head {
    display: grid;
    gap: 12px;
  }
  .head-top {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 12px;
    flex-wrap: wrap;
  }
  .head-main {
    display: grid;
    gap: 4px;
    min-width: 0;
    flex: 1 1 260px;
  }
  .back-link {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    text-decoration: none;
    width: fit-content;
  }
  .back-link:hover {
    color: var(--ink);
  }
  .title-row {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .title {
    margin: 0;
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .desc {
    margin: 2px 0 0;
  }
  .head-actions {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .guide-box {
    padding: 12px 14px;
    border-radius: var(--r-md);
    background: var(--well);
    box-shadow: inset 0 0 0 1px var(--rope);
    display: grid;
    gap: 8px;
  }
  .guide-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .guide-steps {
    margin: 0;
    padding-left: 20px;
    display: grid;
    gap: 4px;
    font-size: 13px;
  }
  .shell-body {
    display: grid;
    gap: 12px;
    min-width: 0;
  }
</style>
