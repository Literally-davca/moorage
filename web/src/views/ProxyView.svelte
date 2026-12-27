<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type Check, type ProxyCert, type ProxyConfig, type ProxyInfo } from '../lib/api';
  import { app, currentHost, link } from '../lib/state.svelte';
  import Icon from '../lib/Icon.svelte';
  import Confirm from '../lib/Confirm.svelte';
  import Select from '../lib/Select.svelte';

  // M21E + M21F: the reverse proxy of the current host (one managed proxy per host, since
  // only one program can hold 80/443) and the Cloudflare tunnel that leads to it.
  let info = $state<ProxyInfo | null>(null);
  let error = $state('');
  let busy = $state(false);
  let saved = $state('');
  let form = $state<ProxyConfig>({ kind: 'caddy', challenge: 'http' });
  let dns = $state<Record<string, string>>({});
  const providers: Record<string, { label: string; fields: { name: string; label: string; secret?: boolean; optional?: boolean }[] }> = {
    cloudflare: { label: 'Cloudflare', fields: [{ name: 'CF_DNS_API_TOKEN', label: 'API token (Zone · DNS · Edit)', secret: true }] },
    desec: { label: 'deSEC', fields: [{ name: 'DESEC_TOKEN', label: 'API token', secret: true }] },
    hetzner: { label: 'Hetzner', fields: [{ name: 'HETZNER_API_TOKEN', label: 'Hetzner Cloud API token (read & write)', secret: true }] },
    route53: {
      label: 'Route 53',
      fields: [
        { name: 'AWS_ACCESS_KEY_ID', label: 'Access key ID' },
        { name: 'AWS_SECRET_ACCESS_KEY', label: 'Secret access key', secret: true },
        { name: 'AWS_REGION', label: 'Region', optional: true },
        { name: 'AWS_HOSTED_ZONE_ID', label: 'Hosted zone ID', optional: true },
      ],
    },
  };
  let tunnelToken = $state('');
  let confirmRemove = $state(false);
  let confirmPublic = $state(false);
  let publicDomain = $state('');
  // Certificate state per domain, checked on demand (each check dials the domain).
  let certs = $state<Record<string, ProxyCert | 'loading' | { failed: string }>>({});
  let checks = $state<Check[]>([]);
  void api.checks().then((r) => (checks = r)).catch(() => {});
  async function checkCert(domain: string, fresh = false) {
    certs[domain] = 'loading';
    try {
      certs[domain] = await api.proxyCert(domain, fresh);
    } catch (e) {
      certs[domain] = { failed: e instanceof Error ? e.message : String(e) };
    }
  }
  const certLabel = { ok: 'Certificate OK', warn: 'Certificate warning', error: 'Certificate problem', unknown: 'Certificate unknown' };

  async function load() {
    error = '';
    try {
      info = await api.proxy();
      if (info.configured) form = { ...info.config };
    } catch (e) {
      error = (e as Error).message;
    }
  }
  $effect(() => {
    void app.host;
    untrack(() => void load());
  });

  async function save() {
    busy = true;
    error = '';
    saved = '';
    try {
      await api.setProxy({ ...form, dns });
      dns = {};
      saved = form.kind === 'external' ? 'Saved. Moorage writes labels for your proxy.' : 'The proxy is running.';
      await load();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
  async function remove() {
    busy = true;
    try {
      await api.removeProxy();
      form = { kind: 'caddy', challenge: 'http' };
      await load();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
  async function saveTunnel() {
    busy = true;
    error = '';
    try {
      await api.setTunnel(tunnelToken.trim());
      tunnelToken = '';
      await load();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
  async function removeTunnel() {
    busy = true;
    try {
      await api.removeTunnel();
      await load();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busy = false;
    }
  }
  async function setPublic(domain: string, on: boolean, confirmed = false) {
    try {
      await api.setTunnelPublic(domain, on, confirmed);
      await load();
    } catch (e) {
      error = (e as Error).message;
    }
  }
</script>

<section class="card card-pad grid">
  <div>
    <h2 class="section-title">Reverse proxy on {currentHost()?.name ?? 'this host'}</h2>
    <p class="meta">A domain on a service (Home → Services, or the stack's links) gets HTTPS through this proxy. One proxy per host: it needs ports 80 and 443.</p>
  </div>
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}
  {#if info}
    {#if info.portsTaken.length && form.kind !== 'external'}
      <p class="warn"><Icon name="alert" /> Ports {info.portsTaken.join(', ')} are in use. Pick External to keep that proxy, or stop it first.</p>
    {/if}
    <div class="kinds" role="radiogroup" aria-label="Proxy">
      {#each [{ k: 'caddy', t: 'Caddy', d: 'Simplest; certificates by itself (HTTP challenge).' }, { k: 'traefik', t: 'Traefik', d: 'HTTP or DNS challenge, wildcards, no open ports needed for certificates.' }, { k: 'external', t: 'External', d: 'Your own proxy (NPM, Traefik, Caddy…): Moorage only writes labels.' }] as o (o.k)}
        <label class="kind" class:on={form.kind === o.k}>
          <input type="radio" name="kind" value={o.k} bind:group={form.kind} />
          <strong>{o.t}</strong><span class="meta">{o.d}</span>
        </label>
      {/each}
    </div>
    {#if form.kind === 'external'}
      <div class="row2">
        <label>Label style
          <Select label="Label style" value={form.style ?? ''} onchange={(v) => (form.style = v as 'caddy' | 'traefik')}
            items={[{ value: 'traefik', label: 'Traefik' }, { value: 'caddy', label: 'Caddy (caddy-docker-proxy)' }]} />
        </label>
        <label>Proxy's Docker network
          <input class="field mono" bind:value={form.network} placeholder="proxy" />
        </label>
      </div>
    {:else}
      <div class="row2">
        <label>E-mail for Let's Encrypt <span class="meta">(optional)</span>
          <input class="field" type="email" bind:value={form.email} placeholder="you@example.com" />
        </label>
        {#if form.kind === 'traefik'}
          <label>Certificates
            <Select label="Certificates" value={form.challenge} onchange={(v) => (form.challenge = v as 'http' | 'dns')}
              items={[{ value: 'http', label: 'HTTP challenge (ports 80/443 open to the internet)' }, { value: 'dns', label: 'DNS challenge (no open ports, wildcards)' }]} />
          </label>
        {/if}
      </div>
      {#if form.kind === 'traefik' && form.challenge === 'dns'}
        {@const provider = form.dnsProvider || 'cloudflare'}
        {@const kept = !!info.config?.dnsTokenSet && (info.config.dnsProvider || 'cloudflare') === provider}
        <label>DNS provider
          <Select label="DNS provider" value={provider} onchange={(v) => ((form.dnsProvider = v), (dns = {}))}
            items={Object.entries(providers).map(([value, p]) => ({ value, label: p.label }))} />
        </label>
        {#each providers[provider]?.fields ?? [] as f (f.name)}
          <label>{f.label} {#if f.optional}<span class="meta">(optional)</span>{/if}
            <input class="field mono" type={f.secret ? 'password' : 'text'} bind:value={() => dns[f.name] ?? '', (v) => (dns[f.name] = v)} placeholder={kept && !f.optional ? '•••••••• (kept)' : ''} autocomplete="off" spellcheck="false" />
          </label>
        {/each}
        <p class="meta">Stored in the add-ons .env, never in compose.</p>
      {/if}
      <p class="meta">Domains ending in .lan, .home.arpa or .internal get a certificate from the proxy's own CA; browsers warn about it.</p>
    {/if}
    {#if saved}<p class="ok-text">{saved}</p>{/if}
    <div class="acts">
      <button type="button" class="btn btn-primary" onclick={save} disabled={busy} aria-busy={busy}>{info.configured ? 'Save' : 'Set up'}</button>
      {#if info.configured}<button type="button" class="btn btn-ghost" onclick={() => (confirmRemove = true)} disabled={busy}>Remove proxy</button>{/if}
    </div>
  {:else if !error}
    <div class="skeleton" style="height:120px"></div>
  {/if}
</section>

{#if info?.configured}
  <section class="card card-pad grid">
    <h2 class="section-title">Domains</h2>
    {#if info.domains.length === 0}
      <p class="meta">No domains yet. Add one at a service: Home → Services → Set link / Domain.</p>
    {:else}
      <ul class="rows">
        {#each info.domains as d (d.domain)}
          {@const watched = checks.find((c) => c.kind === 'tls' && (c.target === d.domain || c.target === d.domain + ':443'))}
          {@const reg = checks.find((c) => c.kind === 'domain' && (d.domain === c.target || d.domain.endsWith('.' + c.target)))}
          <li>
            <a class="mono" href={'https://' + d.domain} target="_blank" rel="noopener noreferrer">{d.domain}</a>
            <a class="meta" href={link('stacks/' + encodeURIComponent(d.stack))}>{d.stack} · {d.service}</a>
            {#if info.config.tunnel}
              {#if d.public}
                <span class="pub">Public via tunnel</span>
                <button type="button" class="btn btn-sm btn-ghost" onclick={() => setPublic(d.domain, false)}>Make private</button>
              {:else}
                <button type="button" class="btn btn-sm" onclick={() => ((publicDomain = d.domain), (confirmPublic = true))}>Public via tunnel…</button>
              {/if}
            {/if}
            <a class="btn btn-sm btn-ghost" href={watched ? `#/checks/${watched.id}` : '#/checks/new?kind=tls&target=' + encodeURIComponent(d.domain)}>{watched ? 'Certificate watched' : 'Watch expiry'}</a>
            <a class="btn btn-sm btn-ghost" href={reg ? `#/checks/${reg.id}` : '#/checks/new?kind=domain&target=' + encodeURIComponent(d.domain)}>{reg ? 'Registration watched' : 'Watch registration'}</a>
            {#if certs[d.domain] === undefined}
              <button type="button" class="btn btn-sm btn-ghost" onclick={() => checkCert(d.domain)}>Check certificate</button>
            {:else if certs[d.domain] === 'loading'}
              <span class="meta" role="status">Checking certificate…</span>
            {/if}
            {#if certs[d.domain] && typeof certs[d.domain] === 'object'}
              {@const c = certs[d.domain] as ProxyCert & { failed?: string }}
              <div class="cert" role="status">
                {#if c.failed}
                  <span class="cert-badge error">Check failed</span> <span class="meta">{c.failed}</span>
                {:else}
                  <span class="cert-badge {c.state}">{certLabel[c.state]}</span>
                  <span class="meta">{c.message}{c.issuer ? ` · ${c.issuer}` : ''}</span>
                  {#if c.logError}
                    <span class="log mono" title={c.logAt}>Proxy log: {c.logError}</span>
                  {/if}
                {/if}
                <button type="button" class="btn btn-sm btn-ghost" onclick={() => checkCert(d.domain, true)}>Check again</button>
              </div>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
  </section>

  {#if info.config.kind !== 'external'}
    <section class="card card-pad grid">
      <h2 class="section-title">Cloudflare Tunnel</h2>
      <p class="meta">
        Reach services without opening ports. The tunnel leads to this proxy: in Cloudflare, add one public hostname
        <code>*.your-domain</code> → <code>https://reverse-proxy:443</code> with <em>No TLS Verify</em>. Tailscale Funnel stays off.
      </p>
      {#if info.config.tunnel}
        <p class="ok-text"><Icon name="check" /> cloudflared runs on this host.</p>
        <div class="acts"><button type="button" class="btn btn-ghost" onclick={removeTunnel} disabled={busy}>Remove tunnel</button></div>
      {:else}
        <label>Tunnel token <span class="meta">(Zero Trust → Networks → Tunnels → your tunnel → Docker)</span>
          <input class="field mono" type="password" bind:value={tunnelToken} autocomplete="off" />
        </label>
        <div class="acts"><button type="button" class="btn btn-primary" onclick={saveTunnel} disabled={busy || !tunnelToken.trim()}>Start tunnel</button></div>
      {/if}
    </section>
  {/if}
{/if}

<Confirm bind:open={confirmRemove} title="Remove the proxy?" danger confirmLabel="Remove"
  body={`${info?.domains.length ?? 0} domains stop working (${info?.domains.map((d) => d.domain).join(', ') || 'none'}). Their labels stay in the stacks.`}
  onConfirm={remove} />
<Confirm bind:open={confirmPublic} title="Make {publicDomain} public?" danger confirmLabel="Make public"
  body="Anyone on the internet can reach it through the tunnel, as soon as the hostname is set in Cloudflare. Use the service's own login."
  onConfirm={() => setPublic(publicDomain, true, true)} />

<style>
  .grid {
    display: grid;
    gap: 12px;
  }
  .kinds {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
    gap: 8px;
  }
  .kind {
    display: grid;
    gap: 4px;
    padding: 12px;
    border-radius: var(--r-md);
    box-shadow: inset 0 0 0 1px var(--rope-strong);
    cursor: pointer;
  }
  .kind.on {
    box-shadow: inset 0 0 0 2px var(--primary);
  }
  .kind input {
    position: absolute;
    opacity: 0;
  }
  .row2 {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
    gap: 10px;
  }
  label {
    display: grid;
    gap: 4px;
    font-size: 13px;
  }
  .acts {
    display: flex;
    gap: 8px;
  }
  .rows {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 6px;
  }
  .rows li {
    display: flex;
    gap: 10px;
    align-items: center;
    flex-wrap: wrap;
  }
  .cert {
    flex-basis: 100%;
    display: flex;
    flex-wrap: wrap;
    gap: 6px 10px;
    align-items: center;
  }
  .cert .log {
    flex-basis: 100%;
    font-size: 12px;
    color: var(--adrift-text);
    overflow-wrap: anywhere;
  }
  .cert-badge {
    font-size: 11px;
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--becalmed-wash);
  }
  .cert-badge.ok {
    background: var(--afloat-wash);
    color: var(--afloat-text);
  }
  .cert-badge.warn {
    background: var(--primary-wash);
    color: var(--primary-text);
  }
  .cert-badge.error {
    background: var(--adrift-wash);
    color: var(--adrift-text);
  }
  .pub {
    font-size: 11px;
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--signal-wash);
    color: var(--signal);
  }
  .warn {
    color: var(--signal);
    display: flex;
    gap: 6px;
    align-items: center;
  }
  .ok-text {
    color: var(--afloat);
  }
</style>
