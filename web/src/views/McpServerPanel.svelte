<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type MCPACLRule, type MCPDraft, type MCPToken } from '../lib/api';
  import { app, stackLabel } from '../lib/state.svelte';
  import Icon from '../lib/Icon.svelte';
  import Select from '../lib/Select.svelte';
  import Confirm from '../lib/Confirm.svelte';
  import SkeletonRows from '../lib/SkeletonRows.svelte';
  import { absoluteEndpoint, mcpClients, type MCPClientId } from '../lib/mcpClients';

  // Patch 9 (segment D): MCP settings rewritten for clarity. The approval
  // wording below matches the backend (internal/api/addon_mcp.go): approval
  // only queues create_stack / update_stack / deploy_stack as drafts.
  // stack_action (restart/start/stop/pull) and rollback_stack run at once,
  // whatever the approval switch says — the scope is what limits them.

  let loading = $state(false);
  let error = $state('');
  let copied = $state('');
  let mcpEndpoint = $state('');
  let mcpTokens = $state<MCPToken[]>([]);
  let mcpDrafts = $state<MCPDraft[]>([]);
  let mcpName = $state('');
  let mcpHost = $state('*');
  let mcpStackPat = $state('*');
  let mcpScope = $state<'read' | 'operate' | 'deploy'>('read');
  let mcpRequireApproval = $state(true);
  let mcpExpiresDays = $state(0);
  let createdMCPSecret = $state('');
  let revokeTarget = $state<MCPToken | null>(null);
  let revokeOpen = $state(false);

  async function load() {
    loading = true;
    error = '';
    try {
      const [t, d] = await Promise.all([api.mcpTokens(), api.mcpDrafts()]);
      mcpEndpoint = t.endpoint;
      mcpTokens = t.tokens;
      mcpDrafts = d.drafts;
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    untrack(() => void load());
  });

  async function copy(text: string, what: string) {
    try {
      await navigator.clipboard.writeText(text);
      copied = what;
      setTimeout(() => {
        if (copied === what) copied = '';
      }, 2000);
    } catch {
      /* ignore */
    }
  }

  async function createToken(e: SubmitEvent) {
    e.preventDefault();
    error = '';
    createdMCPSecret = '';
    try {
      const acl: MCPACLRule[] = [{ hostId: mcpHost || '*', stackPattern: mcpStackPat.trim() || '*', scope: mcpScope }];
      const res = await api.createMCPToken({
        name: mcpName.trim(),
        acl,
        requireApproval: mcpRequireApproval,
        expiresDays: Number(mcpExpiresDays) || 0,
      });
      createdMCPSecret = res.secret;
      mcpName = '';
      await load();
    } catch (e) {
      error = (e as Error).message;
    }
  }

  async function deleteToken(id: number) {
    error = '';
    try {
      await api.deleteMCPToken(id);
      await load();
    } catch (e) {
      error = (e as Error).message;
    }
  }

  async function decideDraft(id: number, approve: boolean) {
    error = '';
    try {
      if (approve) await api.approveMCPDraft(id);
      else await api.rejectMCPDraft(id);
      await load();
    } catch (e) {
      error = (e as Error).message;
    }
  }

  // the badge counts MCP token drafts only; assistant proposals are decided in the chat (M20G)
  const pendingDrafts = $derived(mcpDrafts.filter((d) => d.status === 'pending' && !d.tokenName.startsWith('assistant:')));

  let mcpClient = $state<MCPClientId>('claude-code');
  const fullEndpoint = $derived(absoluteEndpoint(mcpEndpoint, location.origin));
  /** The API returns an absolute endpoint only when a Public URL is set. */
  const endpointFromPublicUrl = $derived(/^https?:\/\//.test(mcpEndpoint));
  const clients = $derived(mcpClients(fullEndpoint, createdMCPSecret));
  const client = $derived(clients.find((c) => c.id === mcpClient) ?? clients[0]);

  function downloadConfig() {
    const url = URL.createObjectURL(new Blob([client.json], { type: 'application/json' }));
    const a = document.createElement('a');
    a.href = url;
    a.download = client.file;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 10_000);
  }

  // ---- plain-language helpers -------------------------------------------------

  const hostName = (id: string) => (id === '*' || !id ? 'all hosts' : (app.hosts.find((h) => h.id === id)?.name ?? id));

  const scopeVerb = {
    read: 'look at stacks, logs, checks and problems (change nothing)',
    operate: 'look, and start / stop / restart / pull stacks',
    deploy: 'look, operate, and create, update, deploy and roll back stacks',
  } as const;

  const stacksPhrase = (pat: string) =>
    !pat || pat === '*' ? 'every stack' : `stacks matching “${pat}”`;

  function ruleSentence(rule: MCPACLRule): string {
    return `Can ${scopeVerb[rule.scope]} — ${stacksPhrase(rule.stackPattern)} on ${hostName(rule.hostId)}.`;
  }

  const isExpired = (tok: MCPToken) =>
    !!tok.expiresAt && new Date(tok.expiresAt).getFullYear() > 2000 && Date.parse(tok.expiresAt) < Date.now();
  const activeTokens = $derived(mcpTokens.filter((t) => !isExpired(t)).length);
  const expiredTokens = $derived(mcpTokens.length - activeTokens);

  const fmtDate = (iso?: string) =>
    iso && new Date(iso).getFullYear() > 2000 ? new Date(iso).toLocaleString() : '';

  /** What approving this draft will actually do (mirrors applyDraft). */
  function draftKind(d: MCPDraft): { label: string; detail: string; approveLabel: string } {
    if (d.tool === 'create_stack' || d.createNew)
      return {
        label: 'Create a new stack',
        detail: 'Approving saves the compose/.env below as a new stack. It is not started by approval itself.',
        approveLabel: 'Approve & create',
      };
    if (d.tool === 'deploy_stack' || d.deploy)
      return {
        label: d.compose ? 'Save files & deploy' : 'Deploy',
        detail: d.compose
          ? 'Approving saves the compose/.env below and then deploys (recreates) the stack.'
          : 'Approving deploys the stack with its current saved files.',
        approveLabel: 'Approve & deploy',
      };
    return {
      label: 'Update compose / .env',
      detail: 'Approving saves the files below. The running containers keep the old version until the next deploy or restart.',
      approveLabel: 'Approve & save',
    };
  }

  // Live one-sentence summary of the token being created.
  const summary = $derived.by(() => {
    const who = mcpName.trim() ? `“${mcpName.trim()}”` : 'This token';
    const days = Number(mcpExpiresDays) || 0;
    const life = days > 0 ? `It expires in ${days} day${days === 1 ? '' : 's'}.` : 'It never expires.';
    let approval = '';
    if (mcpScope === 'deploy') {
      approval = mcpRequireApproval
        ? ' Create, update and deploy wait for your approval below; start/stop/restart/pull and rollback run immediately.'
        : ' Nothing waits for approval: create, update, deploy and rollback all run immediately.';
    } else if (mcpScope === 'operate') {
      approval = ' Start/stop/restart/pull run immediately — approval does not hold them.';
    }
    return `${who} will be able to ${scopeVerb[mcpScope]} — ${stacksPhrase(mcpStackPat.trim())} on ${hostName(mcpHost)}.${approval} ${life}`;
  });

  const warnings = $derived.by<string[]>(() => {
    const out: string[] = [];
    const everywhere = mcpHost === '*' && (!mcpStackPat.trim() || mcpStackPat.trim() === '*');
    if (mcpScope === 'deploy' && everywhere)
      out.push('Deploy on every stack of every host: this client can change and redeploy anything Moorage manages (except Moorage itself and the add-ons stack). Narrow the host or stack pattern if you can.');
    if (mcpScope === 'deploy' && !mcpRequireApproval)
      out.push('Approval is off: create, update and deploy apply the moment the client asks, with nobody reviewing the compose file first.');
    if (mcpScope !== 'deploy' && mcpRequireApproval)
      out.push('Approval has no effect at this scope — it only holds create/update/deploy, which need the Deploy scope. Start/stop/restart/pull always run immediately.');
    if (!(Number(mcpExpiresDays) || 0))
      out.push('No expiry: the token works until you revoke it here. Prefer a lifetime (e.g. 90 days) for anything you might forget.');
    return out;
  });
</script>

{#if error}<p class="error-text" role="alert">{error}</p>{/if}

<section class="card card-pad panel-card">
  <h3 class="section-title">What this is</h3>
  <p class="body">
    The MCP server lets an external AI client — Claude Code, Claude Desktop, Cursor, VS Code — work with your stacks
    over HTTP. The client signs in with a <strong>token</strong> you create here; the token’s <strong>scope</strong>
    (read / operate / deploy), host and stack pattern decide what it may touch. Every call is written to the
    <a href="#/settings/audit">audit log</a> as <span class="mono">mcp:&lt;token name&gt;</span>.
  </p>
  <div class="secret-box">
    <span class="meta">Endpoint (Streamable HTTP) — paste this address into the client, with the token as its Bearer header:</span>
    <div class="ractions">
      <code class="mono">{fullEndpoint}</code>
      <button type="button" class="btn btn-sm" onclick={() => copy(fullEndpoint, 'mcpep')}>
        <Icon name="copy" /> {copied === 'mcpep' ? 'Copied' : 'Copy URL'}
      </button>
    </div>
    {#if !endpointFromPublicUrl}
      <span class="meta">
        This address is built from the one you opened Moorage at, because no Public URL is set. If the client connects
        from elsewhere, set the <a href="#/settings/general">Public URL in General settings</a> to the address it should use.
      </span>
    {/if}
  </div>
  <ul class="facts">
    <li>
      <strong>Status:</strong>
      {#if loading && mcpTokens.length === 0}
        checking…
      {:else if activeTokens > 0}
        endpoint is live — {activeTokens} active token{activeTokens === 1 ? '' : 's'}{expiredTokens
          ? `, ${expiredTokens} expired`
          : ''}, {pendingDrafts.length} waiting for approval.
      {:else}
        endpoint answers <strong>404</strong> until the first token exists{#if expiredTokens}
          (all {expiredTokens} token{expiredTokens === 1 ? ' is' : 's are'} expired){/if}. That is deliberate: with no
        token, there is nothing to sign in with.
      {/if}
    </li>
    <li>Turning the MCP Server add-on off (Settings → Extensions → Add-ons) also makes the endpoint answer 404. Tokens and settings are kept, so turning it back on restores access as it was.</li>
    <li>.env secret values are never sent to MCP clients — keys are shown masked, logs are masked too.</li>
  </ul>
</section>

<section class="card card-pad panel-card">
  <h3 class="section-title">Pending approvals ({pendingDrafts.length})</h3>
  <p class="body">
    When a token with approval on asks to <strong>create, update or deploy</strong>, nothing runs yet — the request
    waits here as a draft. Approving carries it out; rejecting discards it.
  </p>
  {#if pendingDrafts.length === 0}
    <p class="meta">Nothing is waiting. Drafts appear here when an approval-token client proposes a create, update or deploy.</p>
  {:else}
    <div class="rows">
      {#each pendingDrafts as d (d.id)}
        {@const kind = draftKind(d)}
        <div class="row-item">
          <div class="rmain">
            <div class="rtitle">
              <span class="badge degraded">Pending</span>
              <strong>{kind.label}</strong>
              <span class="mono">{hostName(d.hostId)} / {d.stackDisplayName || stackLabel(d.hostId, d.stack)}</span>
              <span class="meta">asked by mcp:{d.tokenName}{fmtDate(d.createdAt) ? ` · ${fmtDate(d.createdAt)}` : ''}</span>
            </div>
            <p class="body">{kind.detail}</p>
            {#if d.note}<p class="body">Client’s note: “{d.note}”</p>{/if}
            {#if d.envKeys?.length}
              <div class="rtitle">
                <span class="meta">.env keys it sets (names only — values are not shown):</span>
                {#each d.envKeys as k (k)}<span class="badge mono">{k}</span>{/each}
              </div>
            {/if}
            {#if d.compose}
              <details>
                <summary class="meta">Proposed compose.yaml</summary>
                <pre class="code mono">{d.compose}</pre>
              </details>
            {/if}
          </div>
          <div class="ractions">
            <button type="button" class="btn btn-primary btn-sm" onclick={() => decideDraft(d.id, true)}>{kind.approveLabel}</button>
            <button type="button" class="btn btn-sm btn-ghost btn-danger" onclick={() => decideDraft(d.id, false)}>Reject</button>
          </div>
        </div>
      {/each}
    </div>
  {/if}
</section>

<section class="card card-pad panel-card">
  <h3 class="section-title">New token</h3>
  <p class="body">One token per client. The secret is shown once, right after creation — Moorage keeps only its hash.</p>
  <form class="token-form" onsubmit={createToken}>
    <fieldset>
      <legend>1 · Identity</legend>
      <label class="field-wrap">
        <span>Token name</span>
        <input class="field" bind:value={mcpName} placeholder="e.g. Claude Code on my laptop" required />
        <small class="meta">Who or what this token is for. It appears in the audit log as mcp:&lt;name&gt;, so make it recognisable.</small>
      </label>
    </fieldset>

    <fieldset>
      <legend>2 · Access — where, and how much</legend>
      <div class="form-grid">
        <div class="field-wrap">
          <span>Host</span>
          <Select
            label="MCP token host"
            value={mcpHost}
            items={[{ value: '*', label: 'All hosts (*)' }, ...app.hosts.map((h) => ({ value: h.id, label: h.name }))]}
            onchange={(v) => (mcpHost = v)}
          />
          <small class="meta">Limit the token to one machine unless the client really needs them all.</small>
        </div>
        <label class="field-wrap">
          <span>Stack pattern</span>
          <input class="field mono" bind:value={mcpStackPat} placeholder="* or media-*" />
          <small class="meta">A glob matched against stack names: <span class="mono">*</span> = every stack, <span class="mono">media-*</span> = names starting with media-, or one exact name.</small>
        </label>
        <div class="field-wrap">
          <span>Scope</span>
          <Select
            label="MCP token scope"
            value={mcpScope}
            items={[
              { value: 'read', label: 'Read only — look, change nothing' },
              { value: 'operate', label: 'Operate — also start/stop/restart/pull' },
              { value: 'deploy', label: 'Deploy — also create/update/deploy/roll back' },
            ]}
            onchange={(v) => (mcpScope = v as typeof mcpScope)}
          />
          <small class="meta">Each scope includes the ones above it. The table below lists the exact tools.</small>
        </div>
      </div>
    </fieldset>

    <fieldset>
      <legend>3 · Approval &amp; lifetime</legend>
      <label class="check">
        <input type="checkbox" bind:checked={mcpRequireApproval} />
        <span>
          <strong>Require my approval before create / update / deploy</strong>
          <small class="meta block">
            Those three wait above as drafts until you approve them. Approval does <em>not</em> hold
            start/stop/restart/pull or rollback — those run immediately whenever the scope allows them.
          </small>
        </span>
      </label>
      <label class="field-wrap expiry">
        <span>Expires after (days)</span>
        <input class="field" type="number" min="0" bind:value={mcpExpiresDays} />
        <small class="meta">0 = never expires. An expired token is refused; you can revoke any token below at any time.</small>
      </label>
    </fieldset>

    <p class="summary" role="status">{summary}</p>
    {#each warnings as w (w)}
      <p class="warn"><Icon name="alert" /> <span>{w}</span></p>
    {/each}
    <div class="ractions">
      <button type="submit" class="btn btn-primary">Generate token</button>
    </div>
  </form>

  {#if createdMCPSecret}
    <div class="secret-box">
      <span class="meta">Bearer token (shown once — copy it into the client config below, then it is gone):</span>
      <div class="ractions">
        <code class="mono">{createdMCPSecret}</code>
        <button type="button" class="btn btn-sm" onclick={() => copy(createdMCPSecret, 'mcptok')}>
          <Icon name="copy" /> {copied === 'mcptok' ? 'Copied' : 'Copy token'}
        </button>
      </div>
    </div>
  {/if}

  <details class="scope-table-wrap">
    <summary>What each scope can do — the exact tools</summary>
    <div class="table-scroll">
      <table class="scope-table">
        <thead>
          <tr><th>Scope</th><th>Tools it unlocks</th><th>Held by approval?</th></tr>
        </thead>
        <tbody>
          <tr>
            <td><strong>Read</strong></td>
            <td>
              list hosts/stacks/checks/dependencies, read a stack (compose + masked .env keys), tail masked logs,
              lint compose, service links, port map, problems, incidents, stored update results, CPU/memory stats
            </td>
            <td>— (nothing changes)</td>
          </tr>
          <tr>
            <td><strong>Operate</strong><br /><span class="meta">includes Read</span></td>
            <td><span class="mono">stack_action</span>: restart, start, stop, pull · check a stack for image updates</td>
            <td><strong>No</strong> — runs immediately</td>
          </tr>
          <tr>
            <td><strong>Deploy</strong><br /><span class="meta">includes Operate</span></td>
            <td>create a stack, update compose/.env, deploy, roll back to a previous version</td>
            <td>Create/update/deploy: <strong>yes</strong>, if approval is on.<br />Rollback: <strong>no</strong> — runs immediately</td>
          </tr>
          <tr>
            <td><strong>Never</strong><br /><span class="meta">any scope</span></td>
            <td>
              down/delete a stack, control the add-ons stack, read .env secret values, or touch users, settings,
              backups and add-ons — there are no MCP tools for those
            </td>
            <td>—</td>
          </tr>
        </tbody>
      </table>
    </div>
  </details>
</section>

<section class="card card-pad panel-card">
  <h3 class="section-title">Tokens ({mcpTokens.length})</h3>
  {#if loading && mcpTokens.length === 0}
    <SkeletonRows rows={2} />
  {:else if mcpTokens.length === 0}
    <p class="meta">No tokens yet — the endpoint stays 404 until you create the first one above.</p>
  {:else}
    <div class="rows">
      {#each mcpTokens as tok (tok.id)}
        <div class="row-item">
          <div class="rmain">
            <div class="rtitle">
              <strong>{tok.name}</strong>
              {#if isExpired(tok)}<span class="badge down">Expired</span>{/if}
              {#if tok.requireApproval}
                <span class="badge info" title="Create/update/deploy wait for approval; operate actions and rollback do not">Approval for create/update/deploy</span>
              {:else}
                <span class="badge degraded" title="Everything in scope runs immediately">No approval</span>
              {/if}
            </div>
            {#each tok.acl as rule, i (i)}
              <div class="body">{ruleSentence(rule)}</div>
            {/each}
            <div class="meta">
              Created {fmtDate(tok.createdAt)} by {tok.createdBy} ·
              {#if fmtDate(tok.expiresAt)}expires {fmtDate(tok.expiresAt)}{:else}never expires{/if} ·
              {#if fmtDate(tok.lastUsedAt)}last used {fmtDate(tok.lastUsedAt)}{:else}never used yet{/if}
            </div>
          </div>
          <button type="button" class="btn btn-sm btn-ghost btn-danger" onclick={() => { revokeTarget = tok; revokeOpen = true; }}>
            <Icon name="trash" /> Revoke
          </button>
        </div>
      {/each}
    </div>
  {/if}
</section>

<section class="card card-pad panel-card">
  <h3 class="section-title">Connect a client</h3>
  <ol class="steps">
    <li><strong>Create a token</strong> above and copy the secret — it is shown only once.</li>
    <li><strong>Pick your client</strong> below and copy or download its config file{createdMCPSecret ? ' (the new token is already filled in)' : ' (replace PASTE-YOUR-MOORAGE-MCP-TOKEN with the secret)'}, then put the file where the client expects it.</li>
    <li><strong>Restart the client</strong> and ask it to list your stacks. A 404 means the add-on is off or no active token exists; a 401 means the token is wrong or expired.</li>
  </ol>
  <div class="tabs" role="tablist">
    {#each clients as c (c.id)}
      <button type="button" class="tab" role="tab" aria-selected={mcpClient === c.id} onclick={() => (mcpClient = c.id)}>{c.label}</button>
    {/each}
  </div>
  <ul class="where meta">
    {#each client.where as w (w)}<li>{w}</li>{/each}
  </ul>
  <pre class="code mono">{client.json}</pre>
  <div class="ractions">
    <button type="button" class="btn btn-sm" onclick={() => copy(client.json, 'mcpcfg')}>
      <Icon name="copy" /> {copied === 'mcpcfg' ? 'Copied' : 'Copy JSON'}
    </button>
    <button type="button" class="btn btn-sm" onclick={downloadConfig}><Icon name="download" /> Download {client.file}</button>
  </div>
  <p class="meta">
    Already have this file? Add only the <code>moorage</code> entry to its <code>{mcpClient === 'vscode' ? 'servers' : 'mcpServers'}</code>.
    The file holds the token: keep it out of git (a project <code>.mcp.json</code> or <code>.vscode/mcp.json</code> is often committed).
  </p>
</section>

<Confirm
  bind:open={revokeOpen}
  title="Revoke this token?"
  body={revokeTarget
    ? `“${revokeTarget.name}” stops working immediately and cannot be restored — the client using it will need a new token. Pending drafts from it stay listed above until you decide them.`
    : ''}
  confirmLabel="Revoke token"
  danger
  onConfirm={() => {
    if (revokeTarget) void deleteToken(revokeTarget.id);
    revokeTarget = null;
  }}
/>

<style>
  .panel-card {
    display: grid;
    gap: 10px;
    min-width: 0;
  }
  .panel-card h3 {
    margin: 0;
  }
  .body {
    margin: 0;
    font-size: 13px;
    line-height: 1.5;
    color: var(--mist);
  }
  .facts {
    margin: 0;
    padding-left: 18px;
    display: grid;
    gap: 4px;
    font-size: 13px;
    line-height: 1.5;
    color: var(--mist);
  }
  .token-form {
    display: grid;
    gap: 14px;
  }
  .token-form fieldset {
    margin: 0;
    padding: 12px;
    border: 0;
    border-radius: var(--r-md);
    background: var(--well);
    box-shadow: inset 0 0 0 1px var(--rope);
    display: grid;
    gap: 10px;
    min-width: 0;
  }
  .token-form legend {
    padding: 0 4px;
    font-size: 12px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    line-height: 1.6;
    color: var(--murk);
  }
  .form-grid {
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
  .expiry {
    max-width: 260px;
  }
  .check {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    font-size: 13px;
    color: var(--foam);
  }
  .check input {
    margin-top: 2px;
  }
  .block {
    display: block;
    margin-top: 2px;
    line-height: 1.45;
  }
  .summary {
    margin: 0;
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--info-wash);
    box-shadow: inset 0 0 0 1px var(--info);
    font-size: 13px;
    line-height: 1.5;
    color: var(--foam);
  }
  .warn {
    margin: 0;
    display: flex;
    gap: 7px;
    align-items: flex-start;
    padding: 9px 12px;
    border-radius: var(--r-md);
    background: var(--signal-wash);
    color: var(--signal-text);
    font-size: 13px;
    line-height: 1.5;
  }
  .warn :global(.icon) {
    flex: none;
    margin-top: 1px;
  }
  .secret-box {
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--info-wash);
    box-shadow: inset 0 0 0 1px var(--info);
    display: grid;
    gap: 6px;
    overflow-wrap: anywhere;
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
    gap: 6px;
    flex: 1;
    min-width: min(320px, 100%);
  }
  .rtitle,
  .ractions {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .steps {
    margin: 0;
    padding-left: 20px;
    display: grid;
    gap: 5px;
    font-size: 13px;
    line-height: 1.5;
    color: var(--mist);
  }
  .where {
    margin: 0;
    padding-left: 18px;
    overflow-wrap: anywhere;
  }
  .code {
    margin: 0;
    padding: 10px 12px;
    max-height: 260px;
    overflow: auto;
    border-radius: var(--r-md);
    background: var(--well);
    box-shadow: inset 0 0 0 1px var(--rope);
    font-size: 12px;
    white-space: pre;
  }
  details summary {
    cursor: pointer;
  }
  .scope-table-wrap summary {
    font-size: 13px;
    font-weight: 500;
    color: var(--primary-text);
  }
  .table-scroll {
    overflow-x: auto;
    margin-top: 8px;
  }
  .scope-table {
    border-collapse: collapse;
    width: 100%;
    min-width: 560px;
    font-size: 13px;
    line-height: 1.45;
    color: var(--mist);
  }
  .scope-table th,
  .scope-table td {
    text-align: left;
    vertical-align: top;
    padding: 8px 10px;
    box-shadow: inset 0 -1px 0 var(--rope);
  }
  .scope-table th {
    color: var(--murk);
    font-size: 11.5px;
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }
  .scope-table td:first-child {
    white-space: nowrap;
    color: var(--foam);
  }
</style>
