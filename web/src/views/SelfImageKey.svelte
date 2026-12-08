<script lang="ts">
  import { untrack } from 'svelte';
  import { api } from '../lib/api';

  let key = $state('');
  let saved = $state('');
  let busy = $state(false);
  let error = $state('');

  $effect(() => {
    untrack(() => {
      api
        .selfImageKey()
        .then((r) => (key = saved = r.publicKey))
        .catch((e) => (error = (e as Error).message));
    });
  });

  async function save(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      await api.setSelfImageKey(key.trim());
      key = saved = key.trim();
    } catch (err) {
      error = (err as Error).message;
    } finally {
      busy = false;
    }
  }
</script>

<form class="card card-pad key" onsubmit={save} aria-label="Signature key for your own build">
  <div>
    <h2 class="section-title">Signature key for your own build</h2>
    <p class="meta">
      Only for a fork or your own registry. With a cosign public key here, <em>Pull + Apply &amp; restart</em> installs only an image signed with it. Official Moorage
      releases are verified on their own.
    </p>
  </div>
  <label class="label" for="selfkey">Public key (cosign.pub, never the private key)</label>
  <textarea id="selfkey" class="field mono" rows="5" bind:value={key} placeholder="-----BEGIN PUBLIC KEY-----" spellcheck="false"></textarea>
  <p class="meta">Sign with <code class="mono">cosign sign --key cosign.key --new-bundle-format=false --use-signing-config=false image@sha256:…</code></p>
  {#if error}<p class="error-text" role="alert">{error}</p>{/if}
  <div class="row">
    <span class="meta">{saved ? 'Signature check is on.' : 'Off.'}</span>
    <button class="btn" disabled={busy || key.trim() === saved} aria-busy={busy}>Save key</button>
  </div>
</form>

<style>
  .key {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 10px;
  }
  textarea {
    height: auto;
    resize: vertical;
  }
  code {
    overflow-wrap: anywhere;
  }
  .row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
  }
</style>
