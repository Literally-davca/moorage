<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type MCPACLRule, type MCPDraft, type MCPToken } from '../lib/api';
  import { app, stackLabel } from '../lib/state.svelte';
  import Icon from '../lib/Icon.svelte';
  import Select from '../lib/Select.svelte';
  import SkeletonRows from '../lib/SkeletonRows.svelte';
  import { absoluteEndpoint, mcpClients, type MCPClientId } from '../lib/mcpClients';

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
</script>

{#if error}<p class="error-text" role="alert">{error}</p>{/if}

{#if pendingDrafts.length > 0}
  <section class="card card-pad panel-card">
    <h3 class="section-title">Pending approval drafts ({pendingDrafts.length})</h3>
    <div class="rows">
      {#each pendingDrafts as d (d.id)}
        <div class="row-item">
          <div class="rmain">
            <div class="rtitle">
              <span class="badge degraded">Pending</span>
              <strong>{d.tool}</strong>
              <span class="mono">{d.hostId}/{d.stackDisplayName || stackLabel(d.hostId, d.stack)}</span>
              <span class="meta">by mcp:{d.tokenName}</span>
            </div>
            {#if d.compose}
              <pre class="code mono">{d.compose}</pre>
            {/if}
          </div>
          <div class="ractions">
            <button type="button" class="btn btn-primary btn-sm" onclick={() => decideDraft(d.id, true)}>Approve &amp; Deploy</button>
            <button type="button" class="btn btn-sm btn-ghost btn-danger" onclick={() => decideDraft(d.id, false)}>Reject</button>
          </div>
        </div>
      {/each}
    </div>
  </section>
{/if}

<section class="card card-pad panel-card">
  <h3 class="section-title">Endpoint &amp; client tokens</h3>
  <div class="secret-box">
    <span class="meta">Streamable HTTP MCP endpoint:</span>
    <div class="ractions">
      <code class="mono">{fullEndpoint}</code>
      <button type="button" class="btn btn-sm" onclick={() => copy(fullEndpoint, 'mcpep')}>
        <Icon name="copy" /> {copied === 'mcpep' ? 'Copied' : 'Copy URL'}
      </button>
    </div>
  </div>

  <form class="grid-form" onsubmit={createToken}>
    <input class="field" bind:value={mcpName} placeholder="Client name (e.g. Claude Desktop)" required />
    <div class="sel-wrap">
      <Select
        label="MCP ACL Host"
        value={mcpHost}
        items={[{ value: '*', label: 'All hosts (*)' }, ...app.hosts.map((h) => ({ value: h.id, label: h.name }))]}
        onchange={(v) => (mcpHost = v)}
      />
    </div>
    <input class="field mono" bind:value={mcpStackPat} placeholder="Stack glob (* or media-*)" />
    <div class="sel-wrap">
      <Select
        label="MCP ACL Scope"
        value={mcpScope}
        items={[
          { value: 'read', label: 'Read only' },
          { value: 'operate', label: 'Operate (start/stop/restart/pull)' },
          { value: 'deploy', label: 'Deploy (create/update/deploy)' },
        ]}
        onchange={(v) => (mcpScope = v as typeof mcpScope)}
      />
    </div>
    <input class="field" type="number" min="0" bind:value={mcpExpiresDays} placeholder="Expiry days (0 = never)" />
    <label class="check">
      <input type="checkbox" bind:checked={mcpRequireApproval} />
      <span class="meta">Require human approval before deploy</span>
    </label>
    <button type="submit" class="btn btn-primary">Generate token</button>
  </form>

  {#if createdMCPSecret}
    <div class="secret-box">
      <span class="meta">Bearer token (shown once — copy into your AI client config):</span>
      <div class="ractions">
        <code class="mono">{createdMCPSecret}</code>
        <button type="button" class="btn btn-sm" onclick={() => copy(createdMCPSecret, 'mcptok')}>
          <Icon name="copy" /> {copied === 'mcptok' ? 'Copied' : 'Copy token'}
        </button>
      </div>
    </div>
  {/if}

  {#if loading && mcpTokens.length === 0}
    <SkeletonRows rows={2} />
  {:else if mcpTokens.length > 0}
    <div class="rows">
      {#each mcpTokens as tok (tok.id)}
        <div class="row-item">
          <div class="rmain">
            <div class="rtitle">
              <strong>{tok.name}</strong>
              {#if tok.requireApproval}<span class="badge info">Approval required</span>{/if}
              {#each tok.acl as rule, i (i)}
                <span class="badge mono">{rule.hostId}/{rule.stackPattern}:{rule.scope}</span>
              {/each}
            </div>
            <div class="meta">
              Created by {tok.createdBy}{#if tok.lastUsedAt} · Last used {new Date(tok.lastUsedAt).toLocaleString()}{/if}
            </div>
          </div>
          <button type="button" class="btn btn-sm btn-ghost btn-danger" onclick={() => deleteToken(tok.id)} aria-label="Revoke token"><Icon name="trash" /></button>
        </div>
      {/each}
    </div>
  {/if}
</section>

<section class="card card-pad panel-card">
  <h3 class="section-title">Client config file</h3>
  <span class="meta">
    {createdMCPSecret ? 'With the new token filled in:' : 'Generate a token above to fill it in, or replace PASTE-YOUR-MOORAGE-MCP-TOKEN:'}
  </span>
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

<style>
  .panel-card {
    display: grid;
    gap: 10px;
    min-width: 0;
  }
  .panel-card h3 {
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
  .check {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  .secret-box {
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--info-wash);
    box-shadow: inset 0 0 0 1px var(--info);
    display: grid;
    gap: 6px;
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
    min-width: 0;
  }
  .rtitle,
  .ractions {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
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
</style>
