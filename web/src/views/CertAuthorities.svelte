<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type CertAuthority } from '../lib/api';
  import Icon from '../lib/Icon.svelte';
  import Confirm from '../lib/Confirm.svelte';

  let list = $state<CertAuthority[] | null>(null);
  let name = $state('');
  let pem = $state('');
  let busy = $state(false);
  let error = $state('');
  let removing = $state<CertAuthority | null>(null);
  let confirmOpen = $state(false);

  async function load() {
    try {
      list = await api.tlsCAs();
    } catch (e) {
      error = (e as Error).message;
    }
  }
  $effect(() => {
    untrack(() => void load());
  });

  async function add(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      await api.addTlsCA(name.trim(), pem);
      name = '';
      pem = '';
      await load();
    } catch (err) {
      error = (err as Error).message;
    } finally {
      busy = false;
    }
  }

  async function remove() {
    if (!removing) return;
    error = '';
    try {
      await api.deleteTlsCA(removing.id);
      await load();
    } catch (err) {
      error = (err as Error).message;
    }
  }
</script>

<section class="card card-pad cas" aria-label="Certificate authorities">
  <div>
    <h2 class="section-title">Certificate authorities</h2>
    <p class="meta">Your own CA certificates. HTTPS and TLS certificate checks can trust one of them in addition to the public ones.</p>
  </div>
  {#if list?.length}
    <ul>
      {#each list as ca (ca.id)}
        <li>
          <span class="name">{ca.name}</span>
          <span class="meta">{ca.subject || 'unnamed'} · valid until {new Date(ca.notAfter).toLocaleDateString()}</span>
          <button type="button" class="btn btn-ghost btn-danger btn-icon" aria-label={`Remove ${ca.name}`} title="Remove"
            onclick={() => { removing = ca; confirmOpen = true; }}><Icon name="trash" /></button>
        </li>
      {/each}
    </ul>
  {/if}
  <form onsubmit={add}>
    <label class="label" for="caname">Name</label>
    <input id="caname" class="field" bind:value={name} maxlength="60" placeholder="Home lab CA" required />
    <label class="label" for="capem">CA certificate (PEM, never the private key)</label>
    <textarea id="capem" class="field mono" rows="5" bind:value={pem} placeholder="-----BEGIN CERTIFICATE-----" spellcheck="false" required></textarea>
    {#if error}<p class="error-text" role="alert">{error}</p>{/if}
    <div class="row"><button class="btn" disabled={busy || !name.trim() || !pem.trim()} aria-busy={busy}><Icon name="plus" /> Add authority</button></div>
  </form>
</section>

<Confirm bind:open={confirmOpen} title="Remove this authority?" danger confirmLabel="Remove"
  body="Checks can't be using it. Certificates it signed are no longer trusted." onConfirm={remove} />

<style>
  .cas,
  form {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 10px;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    padding: 8px 0;
    border-top: 1px solid var(--rope-strong);
  }
  li .btn {
    margin-left: auto;
  }
  .name {
    font-weight: 600;
  }
  textarea {
    height: auto;
    resize: vertical;
  }
  .row {
    display: flex;
    justify-content: flex-end;
  }
</style>
