<script lang="ts" module>
  import type { IconName } from './Icon.svelte';
  export type SectionItem = {
    id: string;
    label: string;
    icon: IconName;
    href: string;
    /** one-line state shown on the right; only warn/bad are coloured as problems */
    note?: string;
    tone?: 'ok' | 'warn' | 'bad' | 'info';
    external?: boolean;
  };
  export type SectionGroup = { label?: string; items: SectionItem[] };
</script>

<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';

  // M21D (Settings mix A + C): the section list stays beside the page, so switching
  // sections needs no hub page, and each item says in one line whether it's fine.
  let { label, groups, current, children }: { label: string; groups: SectionGroup[]; current: string; children: Snippet } =
    $props();

  const problems = $derived(groups.flatMap((g) => g.items).filter((i) => i.tone === 'warn' || i.tone === 'bad'));
</script>

<div class="sec-page">
  <nav class="card sec-nav" aria-label={label}>
    {#if problems.length}
      <p class="attn">
        <strong>{problems.length} need{problems.length === 1 ? 's' : ''} attention</strong>
        · {problems.map((p) => p.label).join(', ')}
      </p>
    {/if}
    {#each groups as g, gi (gi)}
      {#if g.label}<div class="sect">{g.label}</div>{/if}
      {#each g.items as it (it.id)}
        <a class="item" href={it.href} aria-current={current === it.id ? 'page' : undefined}
          target={it.external ? '_blank' : undefined} rel={it.external ? 'noopener noreferrer' : undefined}>
          <Icon name={it.icon} />
          <span class="lbl">{it.label}</span>
          {#if it.external}<Icon name="external" />{/if}
          {#if it.note}<small class="note {it.tone ?? ''}">{it.note}</small>{/if}
        </a>
      {/each}
    {/each}
  </nav>
  <div class="sec-body">{@render children()}</div>
</div>

<style>
  .sec-page {
    display: grid;
    grid-template-columns: 240px minmax(0, 1fr);
    gap: 12px;
    align-items: start;
  }
  .sec-nav {
    position: sticky;
    top: 72px;
    display: grid;
    gap: 1px;
    padding: 8px;
  }
  .sec-body {
    min-width: 0;
    display: grid;
    gap: 12px;
    align-content: start;
  }
  .attn {
    margin: 0 0 6px;
    padding: 8px 10px;
    border-radius: var(--r-md);
    background: var(--well);
    color: var(--mist);
    font-size: 12px;
  }
  .attn strong {
    color: var(--signal);
    font-weight: 600;
  }
  .sect {
    padding: 10px 10px 4px;
    color: var(--murk);
    font: 600 11px var(--font);
    text-transform: uppercase;
    letter-spacing: 0.05em;
  }
  .item {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
    padding: 0 10px;
    border-radius: var(--r-md);
    color: var(--mist);
    font-size: 13px;
    text-decoration: none;
  }
  .item:hover {
    background: var(--rope);
    color: var(--foam);
    text-decoration: none;
  }
  .item[aria-current='page'] {
    background: var(--buoy-wash);
    color: var(--foam);
    font-weight: 500;
  }
  .lbl {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .note {
    flex: none;
    font-size: 11px;
    font-weight: 400;
    color: var(--haze);
  }
  .note.ok {
    color: var(--afloat);
  }
  .note.warn {
    color: var(--signal);
  }
  .note.bad {
    color: var(--adrift-text);
  }
  .note.info {
    color: var(--info-text);
  }
  @media (max-width: 1023px) {
    .sec-page {
      grid-template-columns: minmax(0, 1fr);
    }
    .sec-nav {
      position: static;
    }
  }
</style>
