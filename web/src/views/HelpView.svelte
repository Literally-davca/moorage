<script lang="ts">
  import Icon, { type IconName } from '../lib/Icon.svelte';
  import { ask, chat } from '../lib/assistantStore.svelte';
  import { isAdmin, link } from '../lib/state.svelte';

  const assistantOn = $derived(!!chat.info?.enabled && !!chat.info?.configured);

  // Patch 9 (segment D): help grouped by the job you are doing, not by which
  // settings page happens to own it. Each card says where the thing lives
  // (1–3 links), the few steps that matter, and whether it needs an admin.
  interface TopicLink {
    label: string;
    href: string;
  }
  interface Topic {
    id: string;
    icon: IconName;
    title: string;
    summary: string;
    steps: string[];
    links: TopicLink[];
    /** Settings behind this topic are admin-only. */
    admin?: boolean;
    keywords: string;
    prompt: string;
  }
  interface Group {
    id: string;
    title: string;
    hint: string;
    topics: Topic[];
  }

  let query = $state('');

  const groups = $derived<Group[]>([
    {
      id: 'stacks',
      title: 'Stacks & everyday use',
      hint: 'Creating, editing and fixing the stacks themselves.',
      topics: [
        {
          id: 'create-stack',
          icon: 'plus',
          title: 'Create a stack',
          summary: 'A stack is one compose project on one host. Start from a template when one fits — secrets and variables are filled in for you — or paste your own compose file.',
          steps: [
            'Pick the host first (top bar); the new stack is created on that host.',
            'New stack → choose a template, paste compose.yaml, or convert a docker run command.',
            'Fill the variables, check the preview, then deploy and watch the logs.',
          ],
          links: [
            { label: 'New stack', href: link('new') },
            { label: 'Templates', href: link('templates') },
            { label: 'Stacks on this host', href: link('') },
          ],
          keywords: 'new deploy create compose docker run convert',
          prompt: 'How do I create a new stack in Moorage, and should I use a template or my own compose file?',
        },
        {
          id: 'templates',
          icon: 'template',
          title: 'Templates & template sources',
          summary: 'Templates are ready-made stacks with questions instead of raw YAML. Extra template repositories are added by an admin; everyone can then deploy from them.',
          steps: [
            'Templates lists everything available on the current host.',
            'Deploy asks for the variables the template declares and generates secrets where marked.',
            'Admins add or remove template repositories in Settings → Extensions → Template sources.',
          ],
          links: [
            { label: 'Templates', href: link('templates') },
            { label: 'Template sources', href: '#/settings/templates' },
          ],
          keywords: 'catalog repository curated deploy variables',
          prompt: 'Which templates are available and how do template sources work in Moorage?',
        },
        {
          id: 'compose-env',
          icon: 'code',
          title: 'compose.yaml, .env & shared variables',
          summary: 'Each stack has a compose file and an .env file next to it. Shared variables (TZ, PUID, your domain…) prefill template fields and can be inserted into any stack’s .env in one click, so you set them once.',
          steps: [
            'Open the stack → Files to edit compose.yaml and .env; saving is atomic and linted.',
            'Values in .env are referenced from compose as ${NAME}; secrets belong in .env, not in compose.',
            'Admins maintain the shared defaults in Settings → Data → Shared variables (global or per host, optionally secret).',
          ],
          links: [
            { label: 'Stacks on this host', href: link('') },
            { label: 'Shared variables', href: '#/settings/shared-vars' },
          ],
          keywords: 'yaml environment variables secrets TZ PUID interpolation lint',
          prompt: 'Explain how compose.yaml, .env and shared variables fit together in Moorage.',
        },
        {
          id: 'start-crash',
          icon: 'alert',
          title: 'Stack won’t start or keeps crashing',
          summary: 'Restart loops and unhealthy services appear in the stack’s Problems card with exit codes and recent log lines — start there before changing anything.',
          steps: [
            'Open the stack and read the Problems card: exit code and last log lines usually name the cause.',
            'Check the usual suspects: missing .env values, a volume path that does not exist, a taken host port, a failing healthcheck.',
            'Fix, save, redeploy; if it still loops, compare with the previous version in History and roll back.',
          ],
          links: [
            { label: 'Stacks on this host', href: link('') },
            { label: 'Logs', href: link('logs') },
          ],
          keywords: 'crash restart loop unhealthy exit code down degraded problems',
          prompt: 'Which stacks on my current host are down or degraded, what does their Problems card show, and how do I fix them?',
        },
        {
          id: 'logs-terminal',
          icon: 'terminal',
          title: 'Logs & terminal',
          summary: 'Logs show what a container prints; the terminal runs commands inside it. The terminal can be switched off for a host by an environment lock — then the button explains why instead of failing.',
          steps: [
            'Stack → Logs tails all services; filter by service or text, or open Logs for the whole host.',
            'Stack → Terminal opens a shell in a running container (sessions are recorded in the audit log).',
            'If the terminal is unavailable, an admin checks the host locks in Settings → Basics → General.',
          ],
          links: [
            { label: 'Logs', href: link('logs') },
            { label: 'Environment locks', href: '#/settings/general' },
          ],
          keywords: 'shell exec console tail output debug container',
          prompt: 'How do logs and the container terminal work in Moorage, and why might the terminal be unavailable?',
        },
      ],
    },
    {
      id: 'hosts',
      title: 'Hosts & network',
      hint: 'The machines Moorage manages and how services are reached.',
      topics: [
        {
          id: 'agents',
          icon: 'server',
          title: 'Hosts & agents (pairing a remote machine)',
          summary: 'The hub manages its own Docker directly. Other machines connect as paired agents over an authenticated tunnel; the host switcher in the top bar picks which one you are looking at.',
          steps: [
            'Settings → Basics → Hosts shows every host, its connection state and its locks.',
            'Add host there to get the pairing command for the new machine; run it on that machine.',
            'A disconnected agent keeps its stacks — they are just unreachable until it reconnects. Watchdog checks need MOORAGE_AGENT_PUBLIC_ADDR.',
          ],
          links: [{ label: 'Hosts', href: '#/settings/hosts' }],
          admin: true,
          keywords: 'agent pairing remote hub tunnel connect machine watchdog',
          prompt: 'Check the status of my hub and agents and tell me how to pair or troubleshoot a disconnected agent.',
        },
        {
          id: 'ports',
          icon: 'plug',
          title: 'Ports & collisions',
          summary: 'Only one container on a host can bind a host port at a time. When Docker fails with “address already in use”, the port map shows who holds the port.',
          steps: [
            'Settings → Basics → Hosts → port map lists every taken host port and its stack.',
            'Change the conflicting service to a free host port in compose.yaml (left side of "host:container").',
            'Services behind the reverse proxy do not need a published port at all — see Domains & proxy.',
          ],
          links: [
            { label: 'Hosts & port map', href: '#/settings/hosts' },
            { label: 'Domains & tunnel', href: '#/settings/proxy' },
          ],
          keywords: 'port collision address already in use bind published',
          prompt: 'Check for port collisions on this host and tell me how to resolve them safely in compose.yaml.',
        },
        {
          id: 'links-tailscale',
          icon: 'world',
          title: 'Service links & Tailscale',
          summary: 'Moorage derives the “open” links on a stack from published ports, reverse-proxy labels and Tailscale Serve (when the tailscaled socket is mounted). A missing link usually means none of the three applies.',
          steps: [
            'Publish a port, give the service a domain, or enable Tailscale Serve — the link appears on the stack.',
            'Set MOORAGE_TAILSCALE_SERVE=false if Tailscale Serve must stay off.',
            'The Public URL in General settings is the address links and sign-in redirects are built from.',
          ],
          links: [
            { label: 'General settings', href: '#/settings/general' },
            { label: 'Domains & tunnel', href: '#/settings/proxy' },
          ],
          keywords: 'url open link tailscale serve public url reachable address',
          prompt: 'Where are my services reachable on this host and how does Moorage configure service links and Tailscale Serve?',
        },
        {
          id: 'proxy-domains',
          icon: 'link',
          title: 'Domains, reverse proxy & tunnel',
          summary: 'A domain on a service gets HTTPS through the host’s reverse proxy (Caddy or Traefik, or your own proxy via labels). One proxy per host; it needs ports 80 and 443 unless you use a Cloudflare Tunnel.',
          steps: [
            'Settings → Network & integrations → Domains & tunnel picks the proxy kind for the current host.',
            'Give a service a domain on its stack page; certificates are issued automatically.',
            'Wildcard domains need the DNS challenge and a DNS provider token.',
          ],
          links: [{ label: 'Domains & tunnel', href: '#/settings/proxy' }],
          admin: true,
          keywords: 'https certificate lets encrypt caddy traefik cloudflare tunnel domain reverse proxy labels',
          prompt: 'Explain how domains, the reverse proxy and the Cloudflare tunnel work in Moorage and what is configured on this host.',
        },
        {
          id: 'locks',
          icon: 'lock',
          title: 'Host locks (read-only, terminal, external stacks)',
          summary: 'Safety switches such as MOORAGE_READ_ONLY, MOORAGE_TERMINAL and MOORAGE_HOST_TERMINAL come only from environment variables, so the UI can show them but never override them.',
          steps: [
            'Settings → Basics → General → Environment locks shows each switch and where its value comes from.',
            'Read-only wins over the others: a read-only host refuses every change, including the terminal.',
            'To change a lock, edit the environment of the Moorage (or agent) container and restart it.',
          ],
          links: [
            { label: 'Environment locks', href: '#/settings/general' },
            { label: 'Hosts', href: '#/settings/hosts' },
          ],
          admin: true,
          keywords: 'read only terminal exec manage external environment variable security switch',
          prompt: 'Explain what the host locks mean (MOORAGE_HOST_TERMINAL, MOORAGE_TERMINAL, MOORAGE_READ_ONLY, MOORAGE_MANAGE_EXTERNAL) and how each one affects Moorage.',
        },
      ],
    },
    {
      id: 'updates',
      title: 'Updates & automation',
      hint: 'Keeping images and Moorage itself current, and scheduled work.',
      topics: [
        {
          id: 'image-updates',
          icon: 'cloudDown',
          title: 'Image updates & rollback',
          summary: 'Moorage checks registries on a schedule. Per stack you choose: only notify, or update automatically inside a time window. A failed post-update check rolls the stack back and switches it to notify.',
          steps: [
            'Image updates lists pending updates per stack with the version change.',
            'Apply one stack, or set its policy to auto with a window (e.g. Sunday night).',
            'Every deploy keeps the previous version; History on the stack page rolls back to it.',
          ],
          links: [{ label: 'Image updates', href: '#/updates' }],
          keywords: 'upgrade new version registry tag auto update policy window rollback',
          prompt: 'Show me which stacks have pending updates or recent rollbacks and how I should apply them safely.',
        },
        {
          id: 'self-update',
          icon: 'refresh',
          title: 'Updating Moorage itself',
          summary: 'The hub and connected agents update themselves with signed releases; each node verifies the signature and checksum before switching. The update channel (stable or pre-release) is a General setting.',
          steps: [
            'When an update is available, the top bar offers it; “Update all” updates agents first, then the hub.',
            'The page reconnects by itself after the hub restarts — give it a minute.',
            'Settings → Basics → General → Hub network & updates sets the channel and the Public URL.',
          ],
          links: [{ label: 'General settings', href: '#/settings/general' }],
          admin: true,
          keywords: 'self update upgrade hub agent version channel stable pre-release signed',
          prompt: 'How does Moorage update itself and its agents, and which channel am I on?',
        },
        {
          id: 'automation',
          icon: 'calendar',
          title: 'Scheduled tasks & registry webhooks',
          summary: 'Two add-ons automate routine work: the Scheduler runs restart/start/stop/pull or a container command on a cron schedule, and Registry Webhooks react when a registry pushes a new image.',
          steps: [
            'Enable the add-on in Settings → Extensions → Add-ons; its settings then appear in the same Extensions group.',
            'Scheduler tasks use 5-field cron (minute hour day month weekday), e.g. 0 4 * * * for 04:00 daily.',
            'A webhook receiver gives you a URL (shown once) to paste into GHCR, Docker Hub or Gitea; add the HMAC secret there too.',
          ],
          links: [
            { label: 'Add-ons', href: '#/settings/addons' },
            { label: 'Scheduler settings', href: '#/settings/addon/stack-scheduler' },
            { label: 'Registry webhooks', href: '#/settings/addon/registry-webhooks' },
          ],
          admin: true,
          keywords: 'cron schedule restart nightly webhook registry push automation',
          prompt: 'What automation is set up (scheduled tasks, registry webhooks) and how do I add more?',
        },
      ],
    },
    {
      id: 'monitoring',
      title: 'Monitoring & alerts',
      hint: 'Knowing a service is down before someone tells you.',
      topics: [
        {
          id: 'checks',
          icon: 'pulse',
          title: 'Uptime checks & status pages',
          summary: 'Checks probe HTTP, TCP, DNS, TLS expiry or log patterns, from the hub and from agents, and feed public status pages. A check tied to a stack knows when the stack itself is the cause.',
          steps: [
            'Monitoring → Checks creates a probe; give it the URL or host:port a user would use.',
            'Monitoring → Status pages publishes selected checks on a public page.',
            'Monitoring → Maintenance silences alerts for planned downtime.',
          ],
          links: [
            { label: 'Checks', href: '#/monitoring/checks' },
            { label: 'Status pages', href: '#/monitoring/status-pages' },
            { label: 'Maintenance', href: '#/monitoring/maintenance' },
          ],
          keywords: 'uptime monitor probe http tcp dns tls expiry incident status page maintenance',
          prompt: 'Which uptime checks or alert channels need attention right now, and how do I configure them?',
        },
        {
          id: 'notifications',
          icon: 'bell',
          title: 'Notification channels',
          summary: 'Alerts go to the channels you configure — ntfy, Telegram, Discord, Slack, e-mail, a generic webhook and more. An alert that could not be delivered stays visible until a channel succeeds.',
          steps: [
            'Settings → Alerts → Notifications adds a channel; send the test message before relying on it.',
            'Undelivered alerts are listed at the top of the same page with the failure reason.',
            'Checks decide when to alert; channels only decide where it lands.',
          ],
          links: [
            { label: 'Notifications', href: '#/settings/notifications' },
            { label: 'Checks', href: '#/monitoring/checks' },
          ],
          admin: true,
          keywords: 'alert notify telegram discord slack ntfy email smtp webhook push undelivered',
          prompt: 'Review my notification channels and any undelivered alerts, and tell me what to fix.',
        },
      ],
    },
    {
      id: 'data',
      title: 'Data & backups',
      hint: 'Where stack files live, backups, and moving in from other tools.',
      topics: [
        {
          id: 'backups',
          icon: 'download',
          title: 'Backups & restore',
          summary: 'Backups package Moorage configuration, its database and the compose stacks — locally, or scheduled and encrypted to S3/WebDAV. A backup you never tested is a hope, not a backup.',
          steps: [
            'Settings → Data → Backups: export manually, or schedule remote encrypted backups and note the passphrase.',
            'Verify an archive after creating it; restore steps are shown next to the export.',
            'Restoring a hub without its agent CA keys means re-pairing agents afterwards.',
          ],
          links: [{ label: 'Backups', href: '#/settings/backups' }],
          admin: true,
          keywords: 'backup restore export archive s3 webdav encrypted schedule passphrase',
          prompt: 'Review my backup status and explain the exact steps to verify or restore a Moorage backup.',
        },
        {
          id: 'import',
          icon: 'swap',
          title: 'Importing from other tools',
          summary: 'Coming from Portainer, Dockge, Uptime Kuma or Gatus? The importer converts stacks, monitors, notification channels and status pages, and shows a preview of what it will create — and what it cannot convert — before anything is written.',
          steps: [
            'Settings → Data → Import, pick the source and upload or paste its export.',
            'Read the preview, especially “Not converted”, then confirm.',
            'Imported stacks land as normal stacks you can edit and deploy.',
          ],
          links: [{ label: 'Import', href: '#/settings/import' }],
          admin: true,
          keywords: 'portainer dockge uptime kuma gatus migrate convert move',
          prompt: 'How do I import stacks or monitors from Portainer, Dockge, Uptime Kuma or Gatus into Moorage?',
        },
        {
          id: 'folders',
          icon: 'columns',
          title: 'Stacks folders & volumes',
          summary: 'Stack files live in a folder on each host (often /opt/stacks). Moorage detects it from its own bind mounts; MOORAGE_STACKS_DIR overrides detection. Stack names must be unique across folders on a host.',
          steps: [
            'Settings → Basics → General → Stacks folders shows what was detected and what is overridden.',
            'A bind mount in compose (./data:/data) is relative to the stack’s folder — that is where its data lives.',
            'Named Docker volumes survive redeploys; deleting a stack asks before removing its volumes.',
          ],
          links: [{ label: 'Stacks folders', href: '#/settings/general' }],
          admin: true,
          keywords: 'folder directory volume bind mount data path opt stacks dir',
          prompt: 'Check my stacks folders and bind mounts in Diagnostics and explain how Moorage detects or overrides compose directories.',
        },
      ],
    },
    {
      id: 'accounts',
      title: 'Accounts & security',
      hint: 'Who can sign in, what they may do, and the record of what happened.',
      topics: [
        {
          id: 'users-roles',
          icon: 'users',
          title: 'Users & roles',
          summary: 'Two roles: Admin can change everything; Viewer can look but not change. Invites are one-time links — the invited person sets their own password and two-factor code.',
          steps: [
            'Settings → People & security → Users & sign-in invites, disables and re-roles accounts.',
            'For SSO/proxy users the role comes from their identity-provider groups at every sign-in; disabling still wins.',
            'A password reset link also removes the person’s passkeys and ends their sessions when they finish it.',
          ],
          links: [{ label: 'Users & sign-in', href: '#/settings/users' }],
          admin: true,
          keywords: 'invite role admin viewer permission account disable reset',
          prompt: 'Explain the user roles in Moorage and review who has access.',
        },
        {
          id: 'totp-passkeys-tokens',
          icon: 'key',
          title: 'Two-factor (TOTP), passkeys & API tokens',
          summary: 'Your own sign-in security lives on your Account page: authenticator-app codes (TOTP), passkeys (optionally passwordless) and — for admins — API tokens for scripts.',
          steps: [
            'Account → Two-factor re-enrols your authenticator app; keep the recovery codes somewhere safe.',
            'Passkeys are bound to the Public URL — register and use them at that exact address.',
            'API tokens are shown once, carry a role and an expiry; revoke any you no longer recognise.',
          ],
          links: [{ label: 'Your account', href: '#/account' }],
          keywords: 'totp authenticator passkey webauthn passwordless api token recovery codes 2fa',
          prompt: 'Explain TOTP, passkeys and API tokens in Moorage and what I should set up on my account.',
        },
        {
          id: 'sso',
          icon: 'shield',
          title: 'SSO & sign-in problems',
          summary: 'OIDC and trusted-proxy forward-auth need a correct Public URL and valid provider metadata. Diagnostics warns when OIDC discovery fails or HTTPS is used without secure session cookies.',
          steps: [
            'Settings → Network & integrations → Connections holds OIDC and the trusted-proxy settings.',
            'Set the Public URL (General settings) to the address users actually open, including https.',
            'If sign-in loops, check Diagnostics in General settings before changing the provider.',
          ],
          links: [
            { label: 'Connections', href: '#/settings/connections' },
            { label: 'General settings & Diagnostics', href: '#/settings/general' },
          ],
          admin: true,
          keywords: 'oidc sso single sign on forward auth proxy headers authentik keycloak login loop',
          prompt: 'Explain how SSO, PUBLIC_URL, and trusted proxy headers work in Moorage and check whether Diagnostics reports any sign-in issues.',
        },
        {
          id: 'audit',
          icon: 'clipboardList',
          title: 'Audit log',
          summary: 'Every change — by a person, the assistant, an MCP token or a schedule — lands in the audit log with who, what, which host/stack and whether it succeeded. Terminal sessions are listed there too.',
          steps: [
            'Settings → People & security → Audit log filters by actor, action and outcome.',
            'Assistant and MCP actions appear under their own actor names, so you can tell them apart from yours.',
            'Start here when something changed and nobody remembers doing it.',
          ],
          links: [{ label: 'Audit log', href: '#/settings/audit' }],
          admin: true,
          keywords: 'audit history who changed log terminal sessions record',
          prompt: 'What does the audit log show recently, especially assistant or MCP actions?',
        },
      ],
    },
    {
      id: 'addons',
      title: 'Add-ons & AI',
      hint: 'Optional features: turn them on first, then configure them.',
      topics: [
        {
          id: 'addons',
          icon: 'plug',
          title: 'Add-ons: enable first, then configure',
          summary: 'Optional features (assistant, MCP server, scheduler, socket-proxy auditor…) are add-ons. Enabling one in the Add-ons list is what makes its settings page appear under Extensions — if you cannot find a setting, the add-on is probably off.',
          steps: [
            'Settings → Extensions → Add-ons lists built-in and sidecar add-ons with an on/off switch each.',
            'Once enabled, configurable add-ons get their own entry in the Extensions group.',
            'Turning an add-on off hides its UI and stops its endpoint, but keeps its settings and tokens.',
          ],
          links: [{ label: 'Add-ons', href: '#/settings/addons' }],
          admin: true,
          keywords: 'addon plugin enable disable extension sidecar catalog missing setting',
          prompt: 'Which add-ons are enabled, which are available, and where is each one configured?',
        },
        {
          id: 'assistant',
          icon: 'wand',
          title: 'AI assistant',
          summary: 'The assistant answers questions about your hosts and stacks and can propose — or, if you allow it, apply — changes. You decide per kind of change: advise only, propose for your approval, or act on its own. Some things it can never do (delete, terminal, users, sign-in, restore, self-update…).',
          steps: [
            'Admins configure providers and models in Settings → Extensions → AI Assistant (OpenRouter and other OpenAI-compatible APIs, Anthropic, OpenAI, Gemini, Ollama).',
            'The same page sets what it may read (logs) and what it may change, plus thinking display and effort.',
            'Open it with Ctrl+J or the wand icon; memory is kept per scope (global / per stack) in its settings.',
          ],
          links: [
            { label: 'AI Assistant settings', href: '#/settings/addon/assistant' },
            { label: 'Assistant', href: '#/assistant' },
          ],
          admin: true,
          keywords: 'ai assistant chat provider openrouter model permissions approve memory thinking',
          prompt: 'Explain what the assistant is allowed to read and change with my current settings.',
        },
        {
          id: 'mcp',
          icon: 'robot',
          title: 'MCP server (AI clients like Claude Code)',
          summary: 'The MCP add-on lets an external AI client inspect and — within a token’s scope — operate stacks. Read tokens only look; operate can start/stop/restart/pull; deploy can create, update, deploy and roll back. Approval, when on, holds only create/update/deploy drafts for you; start/stop/restart/pull and rollback run immediately.',
          steps: [
            'Enable MCP Server in Add-ons, then open Settings → Extensions → MCP Server.',
            'Create a token scoped to one host and stack pattern, with an expiry; the secret is shown once.',
            'Paste the generated client config into Claude Code, Cursor or VS Code and restart the client.',
          ],
          links: [
            { label: 'MCP Server settings', href: '#/settings/addon/mcp-server' },
            { label: 'Add-ons', href: '#/settings/addons' },
          ],
          admin: true,
          keywords: 'mcp claude cursor vscode token scope approval deploy ai client endpoint',
          prompt: 'Explain the MCP server, token scopes and exactly what approval does and does not hold back.',
        },
      ],
    },
  ]);

  const needle = $derived(query.trim().toLowerCase());
  const visible = $derived(
    groups
      .map((g) => ({
        ...g,
        topics: g.topics.filter(
          (t) =>
            !needle ||
            `${g.title} ${t.title} ${t.summary} ${t.steps.join(' ')} ${t.keywords}`.toLowerCase().includes(needle),
        ),
      }))
      .filter((g) => g.topics.length > 0),
  );
  const total = $derived(groups.reduce((n, g) => n + g.topics.length, 0));
  const shown = $derived(visible.reduce((n, g) => n + g.topics.length, 0));
</script>

<div class="help-page">
  <header class="card card-pad help-head">
    <div class="help-head-text">
      <h1 class="h-title">Help &amp; troubleshooting</h1>
      <p class="meta">
        Grouped by the job you are doing. Each card says where the thing lives and the steps that matter;
        <span class="badge info">Admin</span> marks topics whose settings only admins can change.
      </p>
    </div>
    {#if assistantOn}
      <button type="button" class="btn btn-primary btn-sm" onclick={() => ask('Review any problems or diagnostics in Moorage right now and list what I should fix first.')}>
        <Icon name="wand" /> Ask AI for a quick check
      </button>
    {:else if isAdmin()}
      <a class="btn btn-sm" href="#/settings/addon/assistant"><Icon name="wand" /> Set up AI</a>
    {/if}
  </header>

  <div class="help-search">
    <Icon name="search" />
    <input
      class="field"
      type="search"
      bind:value={query}
      placeholder="Search help — try “port”, “backup”, “passkey”, “mcp”…"
      aria-label="Search help topics"
    />
    {#if needle}
      <span class="meta" role="status">{shown} of {total} topics</span>
      <button type="button" class="btn btn-ghost btn-sm" onclick={() => (query = '')}>Clear</button>
    {/if}
  </div>

  {#if visible.length === 0}
    <section class="card card-pad help-empty">
      <p>No help topic matches “{query.trim()}”.</p>
      <p class="meta">Try a shorter word, or browse the groups — Settings is organised the same way as this page.</p>
      <button type="button" class="btn btn-sm" onclick={() => (query = '')}>Show all topics</button>
    </section>
  {/if}

  {#each visible as g (g.id)}
    <section class="help-group" aria-labelledby="help-{g.id}">
      <div class="help-group-head">
        <h2 id="help-{g.id}">{g.title}</h2>
        <p class="meta">{g.hint}</p>
      </div>
      <div class="help-grid">
        {#each g.topics as t (t.id)}
          <article class="card card-pad help-card">
            <div class="help-card-head">
              <span class="help-ico"><Icon name={t.icon} /></span>
              <h3>{t.title}</h3>
              {#if t.admin}<span class="badge info" title="The settings for this topic are admin-only">Admin</span>{/if}
            </div>
            <p class="help-body">{t.summary}</p>
            <ol class="help-steps">
              {#each t.steps as step (step)}<li>{step}</li>{/each}
            </ol>
            <div class="help-actions">
              {#each t.links as l (l.href + l.label)}
                <a class="btn btn-ghost btn-sm" href={l.href}>{l.label}</a>
              {/each}
              {#if assistantOn}
                <button type="button" class="btn btn-sm" onclick={() => ask(t.prompt)}>
                  <Icon name="wand" /> Ask AI
                </button>
              {/if}
            </div>
          </article>
        {/each}
      </div>
    </section>
  {/each}
</div>

<style>
  .help-page {
    display: grid;
    gap: 16px;
  }
  .help-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
  }
  .help-head-text {
    min-width: min(520px, 100%);
    flex: 1;
  }
  .h-title {
    margin: 0;
    font-size: 18px;
    font-weight: 600;
    color: var(--foam);
  }
  .help-head p {
    margin: 4px 0 0;
    line-height: 1.5;
  }
  .help-search {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .help-search .field {
    flex: 1 1 280px;
    max-width: 520px;
  }
  .help-empty {
    display: grid;
    gap: 6px;
    justify-items: start;
  }
  .help-empty p {
    margin: 0;
  }
  .help-group {
    display: grid;
    gap: 10px;
  }
  .help-group-head {
    display: flex;
    align-items: baseline;
    gap: 10px;
    flex-wrap: wrap;
    padding-top: 4px;
  }
  .help-group-head h2 {
    margin: 0;
    font-size: 15px;
    font-weight: 600;
    color: var(--foam);
  }
  .help-group-head p {
    margin: 0;
  }
  .help-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(320px, 100%), 1fr));
    gap: 12px;
    align-items: start;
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
  .help-card-head h3 {
    margin: 0;
    font-size: 13.5px;
    font-weight: 600;
    color: var(--foam);
    flex: 1;
    min-width: 0;
  }
  .help-body {
    margin: 0;
    font-size: 13px;
    line-height: 1.5;
    color: var(--mist);
  }
  .help-steps {
    margin: 0;
    padding-left: 18px;
    display: grid;
    gap: 4px;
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
