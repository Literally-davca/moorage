<script lang="ts">
  import Icon, { type IconName } from '../lib/Icon.svelte';
  import { ask, chat } from '../lib/assistantStore.svelte';
  import { isAdmin, link } from '../lib/state.svelte';

  const assistantOn = $derived(!!chat.info?.enabled && !!chat.info?.configured);

  interface Topic {
    id: string;
    icon: IconName;
    title: string;
    summary: string;
    linkLabel: string;
    href: string;
    prompt: string;
  }

  const topics = $derived<Topic[]>([
    {
      id: 'start-crash',
      icon: 'alert',
      title: 'Stack won’t start or keeps crashing',
      summary: 'Restart loops and unhealthy services appear in the stack’s Problems card with exit codes and recent log lines. Check missing environment variables, mounted volumes, or container healthchecks before redeploying.',
      linkLabel: 'Open host stacks',
      href: link(''),
      prompt: 'Which stacks on my current host are down or degraded, what does their Problems card show, and how do I fix them?',
    },
    {
      id: 'ports',
      icon: 'plug',
      title: 'Ports and collisions',
      summary: 'Only one container on a host can bind a host port at a time. When Docker fails with address-already-in-use, inspect the host port map and switch the conflicting service to a free port.',
      linkLabel: 'Open Hosts & port map',
      href: '#/settings/hosts',
      prompt: 'Check for port collisions on this host and tell me how to resolve them safely in compose.yaml.',
    },
    {
      id: 'links-tailscale',
      icon: 'world',
      title: 'Service links and Tailscale',
      summary: 'Moorage derives service links from published ports, reverse proxy labels, and Tailscale Serve when the tailscaled socket is mounted. Set MOORAGE_TAILSCALE_SERVE=false if you want to keep Tailscale Serve off.',
      linkLabel: 'Open General settings',
      href: '#/settings/general',
      prompt: 'Where are my services reachable on this host and how does Moorage configure service links and Tailscale Serve?',
    },
    {
      id: 'updates',
      icon: 'cloudDown',
      title: 'Image updates and rollback',
      summary: 'Moorage tracks newer container tags on your configured schedule and runs post-update checks before keeping an auto-update. Failed checks automatically roll back and switch the stack policy to notify.',
      linkLabel: 'Open Image updates',
      href: '#/updates',
      prompt: 'Show me which stacks have pending updates or recent rollbacks and how I should apply them safely.',
    },
    {
      id: 'backups',
      icon: 'download',
      title: 'Backups and restore',
      summary: 'Scheduled backups package Moorage configuration, database state, and compose stacks locally or to S3/WebDAV. Verify archives regularly and test restore steps without leaving MOORAGE_RESTORE_FILE enabled afterwards.',
      linkLabel: 'Open Backups settings',
      href: '#/settings/backups',
      prompt: 'Review my backup status and explain the exact steps to verify or restore a Moorage backup.',
    },
    {
      id: 'sso',
      icon: 'shield',
      title: 'SSO and sign-in',
      summary: 'OIDC and trusted proxy forward-auth require matching PUBLIC_URL and valid provider metadata. Diagnostics warns when OIDC discovery fails or when HTTPS is used without secure session cookies.',
      linkLabel: 'Open Connections settings',
      href: '#/settings/connections',
      prompt: 'Explain how SSO, PUBLIC_URL, and trusted proxy headers work in Moorage and check whether Diagnostics reports any sign-in issues.',
    },
    {
      id: 'agents',
      icon: 'server',
      title: 'Agents and pairing',
      summary: 'Remote Docker hosts connect to the hub via paired Moorage agents over authenticated tunnels. Watchdog checks require MOORAGE_AGENT_PUBLIC_ADDR, and restoring a hub without CA keys requires re-pairing.',
      linkLabel: 'Open Hosts settings',
      href: '#/settings/hosts',
      prompt: 'Check the status of my hub and agents and tell me how to pair or troubleshoot a disconnected agent.',
    },
    {
      id: 'locks',
      icon: 'lock',
      title: 'Host locks (terminal, exec, read-only)',
      summary: 'Security switches such as MOORAGE_READ_ONLY, MOORAGE_TERMINAL, and MOORAGE_HOST_TERMINAL come strictly from environment variables. Check tooltips or moorage hosts info to see whether a switch is unset, false, or overridden by read-only mode.',
      linkLabel: 'Open Environment locks',
      href: '#/settings/general',
      prompt: 'Explain what the host locks mean (MOORAGE_HOST_TERMINAL, MOORAGE_TERMINAL, MOORAGE_READ_ONLY, MOORAGE_MANAGE_EXTERNAL) and how each one affects Moorage.',
    },
    {
      id: 'folders',
      icon: 'columns',
      title: 'Stacks folders and volumes',
      summary: 'Identical host:container bind mounts are detected as managed stack folders automatically, preferring /opt/stacks or the UI default. Set MOORAGE_STACKS_DIR or MOORAGE_EXTRA_STACKS_DIRS only when overriding detection, and keep stack names unique across folders.',
      linkLabel: 'Open Stacks folders',
      href: '#/settings/general',
      prompt: 'Check my stacks folders and bind mounts in Diagnostics and explain how Moorage detects or overrides compose directories.',
    },
    {
      id: 'checks',
      icon: 'pulse',
      title: 'Alerts and uptime checks',
      summary: 'Uptime checks probe HTTP, TCP, DNS, TLS, or log patterns across hub and agent locations and feed public status pages. Undelivered alerts stay visible at warning severity until notification channels succeed.',
      linkLabel: 'Open Monitoring checks',
      href: '#/monitoring/checks',
      prompt: 'Which uptime checks or alert channels need attention right now, and how do I configure them?',
    },
  ]);
</script>

<div class="help-page">
  <header class="card card-pad help-head">
    <div>
      <h1 class="h-title">Help &amp; troubleshooting</h1>
      <p class="meta">Common Moorage workflows, configuration rules, and quick links to the right settings page.</p>
    </div>
    {#if assistantOn}
      <button type="button" class="btn btn-primary btn-sm" onclick={() => ask('Review any problems or diagnostics in Moorage right now and list what I should fix first.')}>
        <Icon name="wand" /> Ask AI for a quick check
      </button>
    {:else if isAdmin()}
      <a class="btn btn-sm" href="#/settings/addon/assistant"><Icon name="wand" /> Set up AI</a>
    {/if}
  </header>

  <div class="help-grid">
    {#each topics as t (t.id)}
      <section class="card card-pad help-card">
        <div class="help-card-head">
          <span class="help-ico"><Icon name={t.icon} /></span>
          <h2>{t.title}</h2>
        </div>
        <p class="help-body">{t.summary}</p>
        <div class="help-actions">
          <a class="btn btn-ghost btn-sm" href={t.href}>{t.linkLabel}</a>
          {#if assistantOn}
            <button type="button" class="btn btn-sm" onclick={() => ask(t.prompt)}>
              <Icon name="wand" /> Ask AI
            </button>
          {:else if isAdmin()}
            <a class="btn btn-ghost btn-sm" href="#/settings/addon/assistant">Set up AI</a>
          {/if}
        </div>
      </section>
    {/each}
  </div>
</div>

<style>
  .help-page {
    display: grid;
    gap: 12px;
  }
  .help-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
  }
  .h-title {
    margin: 0;
    font-size: 18px;
    font-weight: 600;
    color: var(--foam);
  }
  .help-head p {
    margin: 4px 0 0;
  }
  .help-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
    gap: 12px;
  }
  .help-card {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .help-card-head {
    display: flex;
    align-items: center;
    gap: 9px;
  }
  .help-ico {
    display: inline-grid;
    place-items: center;
    width: 28px;
    height: 28px;
    border-radius: var(--r-md);
    background: var(--well);
    color: var(--primary-text);
    flex-shrink: 0;
  }
  .help-card-head h2 {
    margin: 0;
    font-size: 13px;
    font-weight: 600;
    color: var(--foam);
  }
  .help-body {
    margin: 0;
    font-size: 13px;
    line-height: 1.5;
    color: var(--mist);
    flex: 1;
  }
  .help-actions {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    padding-top: 2px;
  }
</style>
