<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import Markdown from './Markdown.svelte';
  import QrLink from './QrLink.svelte';
  import { app, isKnownRoute } from './state.svelte';
  import { t } from './i18n/index.svelte';
  import type { LinkCheck } from './markdown';
  import {
    chat,
    send,
    attach,
    stop,
    regenerate,
    editLast,
    cancelEdit,
    grant,
    decide,
    decideMemory,
    answerChoice,
    reset,
    builtinCommands,
    quickPrompts,
    lastAnswerChanged,
    userMessageCount,
    MAX_MESSAGES,
    MAX_MESSAGE_BYTES,
    type ChatItem,
  } from './assistantStore.svelte';

  // The conversation (M19E): used by the docked panel and the #/assistant page.

  let log = $state<HTMLDivElement | null>(null);
  let box = $state<HTMLTextAreaElement | null>(null);
  let atBottom = $state(true);
  let newBelow = $state(false);
  let now = $state(Date.now());
  let openReads = $state<Record<string, boolean>>({});
  let openThinking = $state<Record<number, boolean>>({});
  let copiedIdx = $state(-1);
  let slashSel = $state(0);
  let announce = $state('');

  $effect(() => {
    if (!chat.busy) return;
    const t = setInterval(() => (now = Date.now()), 1000);
    return () => clearInterval(t);
  });

  // focus the box when asked (open, after an answer, Edit)
  $effect(() => {
    void chat.focusTick;
    tick().then(() => box?.focus());
  });

  // auto-scroll only when the user is at the end of the log
  $effect(() => {
    void chat.items.length;
    const last = chat.items[chat.items.length - 1];
    void (last && last.kind === 'assistant' ? last.text.length + last.thinking.length + last.reads.length : 0);
    tick().then(() => {
      if (!log) return;
      if (atBottom) log.scrollTop = log.scrollHeight;
      else newBelow = true;
    });
  });

  // screen readers hear finished answers only, not every token
  $effect(() => {
    if (chat.busy) return;
    const last = [...chat.items].reverse().find((i) => i.kind === 'assistant');
    if (last && last.kind === 'assistant') announce = last.text.slice(0, 400);
  });

  function onScroll() {
    if (!log) return;
    atBottom = log.scrollHeight - log.scrollTop - log.clientHeight < 40;
    if (atBottom) newBelow = false;
  }
  function toBottom() {
    if (log) log.scrollTop = log.scrollHeight;
    newBelow = false;
  }

  // ---- composer ----
  const bytes = $derived(new TextEncoder().encode(chat.input).length);
  const slashOptions = $derived.by(() => {
    const m = /^\/([a-z0-9-]*)$/.exec(chat.input);
    if (!m) return [];
    const all = [
      ...builtinCommands.map((c) => ({ name: c.name, label: c.label })),
      ...chat.commands.map((c) => ({ name: c.name, label: c.text.slice(0, 80) })),
    ];
    return all.filter((c) => c.name.startsWith(m[1])).slice(0, 8);
  });
  const count = $derived(userMessageCount());
  const atLimit = $derived(count >= MAX_MESSAGES);

  function autosize() {
    if (!box) return;
    box.style.height = 'auto';
    const line = 20;
    box.style.height = Math.min(Math.max(box.scrollHeight, line + 14), line * 8 + 14) + 'px';
  }
  $effect(() => {
    void chat.input;
    tick().then(autosize);
  });

  function onKey(e: KeyboardEvent) {
    if (slashOptions.length) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault();
        slashSel = (slashSel + (e.key === 'ArrowDown' ? 1 : slashOptions.length - 1)) % slashOptions.length;
        return;
      }
      if (e.key === 'Tab' || (e.key === 'Enter' && !e.shiftKey)) {
        e.preventDefault();
        chat.input = '/' + slashOptions[Math.min(slashSel, slashOptions.length - 1)].name + ' ';
        slashSel = 0;
        return;
      }
    }
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
      e.preventDefault();
      if (bytes <= MAX_MESSAGE_BYTES) void send();
      return;
    }
    if (e.key === 'ArrowUp' && !chat.input && !chat.busy) {
      e.preventDefault();
      editLast();
      return;
    }
    if (e.key === 'Escape') {
      if (chat.busy) {
        e.stopPropagation();
        stop();
      } else if (chat.editing) {
        e.stopPropagation();
        cancelEdit();
      }
    }
  }

  // ---- empty state (M23: derived from builtinCommands + user slash commands) ----
  const suggestions = $derived.by(() => {
    void app.route;
    void chat.commands;
    return quickPrompts();
  });

  // ---- memory (M20E) ----
  // the DOM holds the last 10 exchanges (a question and everything after it)
  let showAll = $state(false);
  $effect(() => {
    if (chat.items.length === 0) showAll = false;
  });
  const firstShown = $derived.by(() => {
    if (showAll) return 0;
    let users = 0;
    for (let i = chat.items.length - 1; i >= 0; i--) {
      if (chat.items[i].kind === 'user' && ++users === 10) return i;
    }
    return 0;
  });
  /** splitStable cuts a streaming answer at its last blank line outside a code block. */
  function splitStable(text: string): [string, string] {
    let cut = text.lastIndexOf('\n\n');
    if (cut < 0) return ['', text];
    const fences = (text.slice(0, cut).match(/^```/gm) ?? []).length;
    if (fences % 2) {
      // an open code block: cut before its fence
      const f = text.slice(0, cut).lastIndexOf('```');
      cut = text.lastIndexOf('\n\n', f);
      if (cut < 0) return ['', text];
    }
    return [text.slice(0, cut), text.slice(cut + 2)];
  }

  // ---- links ----
  // M20E: one checker per answer (until its links change), so Markdown isn't re-parsed
  // just because a new function was passed
  const checks = new WeakMap<object, { n: number; fn: LinkCheck }>();
  function checkFor(it: ChatItem): LinkCheck {
    const n = it.kind === 'assistant' ? it.links.length : 0;
    const hit = checks.get(it);
    if (hit && hit.n === n) return hit.fn;
    const fn = makeCheck(it);
    checks.set(it, { n, fn });
    return fn;
  }
  function makeCheck(it: ChatItem): LinkCheck {
    const allowed = new Set(it.kind === 'assistant' ? it.links.map((l) => l.url) : []);
    return (url: string) => {
      if (url.startsWith('#/')) return isKnownRoute(url) ? { href: url, external: false } : null;
      if (url.startsWith(location.origin + '/#/')) {
        const h = url.slice(location.origin.length + 1);
        return isKnownRoute(h) ? { href: h, external: false } : null;
      }
      if (allowed.has(url)) return { href: url, external: true };
      return null;
    };
  }
  function primaryLinks(it: ChatItem) {
    if (it.kind !== 'assistant') return [];
    const seen = new Set<string>();
    return it.links.filter((l) => l.primary && !seen.has(l.service + l.stack) && seen.add(l.service + l.stack)).slice(0, 4);
  }
  function altLinks(it: ChatItem, primary: { service: string; stack?: string }) {
    if (it.kind !== 'assistant') return [];
    return it.links.filter((l) => !l.primary && l.service === primary.service && l.stack === primary.stack);
  }

  // ---- errors ----
  const errorText: Record<string, string> = {
    unreachable: "Moorage can't reach the AI provider.",
    auth: 'The AI provider refused the API key.',
    forbidden: "The API key isn't allowed to use this model.",
    rate_limit: 'The AI provider is busy (rate limit). Try again in a moment.',
    quota: 'The AI provider account has no credit left.',
    model: "The AI provider doesn't know this model.",
    timeout: 'The AI provider took too long to answer.',
  };

  async function copyAnswer(text: string, i: number) {
    try {
      await navigator.clipboard.writeText(text);
      copiedIdx = i;
      setTimeout(() => (copiedIdx = -1), 1500);
    } catch {
      copiedIdx = -2;
    }
  }

  function lastAssistantIndex() {
    for (let i = chat.items.length - 1; i >= 0; i--) if (chat.items[i].kind === 'assistant') return i;
    return -1;
  }
  function lastUserIndex() {
    for (let i = chat.items.length - 1; i >= 0; i--) if (chat.items[i].kind === 'user') return i;
    return -1;
  }
  const changed = $derived(lastAnswerChanged());

  function diffLines(d: string) {
    return d.split('\n').filter((l, i, a) => l !== '' || i < a.length - 1);
  }
  let openDiff = $state<Record<number, boolean>>({});

  async function apply(it: ChatItem & { kind: 'action' }) {
    const res = await decide(it, true);
    if (res && res.selfApply) {
      it.result = res.ownHub
        ? 'Apply & restart started: Moorage restarts and this page reloads when it is back.'
        : 'Apply & restart started on the agent: it restarts and reconnects within a minute.';
    }
  }

  function args(a: unknown) {
    try {
      return JSON.stringify(a, null, 1);
    } catch {
      return '';
    }
  }
  /** One-line, truncated form for the live step rows. */
  function brief(text: string, max = 160) {
    const one = text.replace(/\s+/g, ' ').trim();
    return one.length > max ? one.slice(0, max) + '…' : one;
  }
  function argsBrief(a: unknown) {
    if (a === undefined || a === null) return '';
    try {
      const raw = JSON.stringify(a);
      return raw === '{}' ? '' : brief(raw, 140);
    } catch {
      return '';
    }
  }
  /**
   * Thinking is open while it streams (Patch 4), closed after; a click
   * overrides. Patch 7: with thinkingDisplay=collapsed it never auto-opens,
   * only the live last line shows in the head.
   */
  function thinkingOpen(it: ChatItem & { kind: 'assistant' }, i: number) {
    return openThinking[i] ?? (chat.info?.thinkingDisplay !== 'collapsed' && it.streaming && chat.phase === 'thinking');
  }
  // keep the live thinking tail in view while it grows
  let thinkBox = $state<HTMLPreElement | null>(null);
  $effect(() => {
    const last = chat.items[chat.items.length - 1];
    if (last?.kind === 'assistant') void last.thinking.length;
    if (thinkBox && chat.phase === 'thinking') thinkBox.scrollTop = thinkBox.scrollHeight;
  });
</script>

<div class="chat">
  <!-- aria-live off: screen readers get finished answers from the announce region (M20E) -->
  <div class="log" role="log" aria-live="off" aria-label="Conversation" bind:this={log} onscroll={onScroll}>
    {#if chat.items.length === 0}
      <div class="empty">
        <p class="meta">Ask about your stacks, why something fails, or where a setting is.</p>
        <div class="sugg">
          {#each suggestions as s (s.text)}
            <button type="button" class="btn btn-sm" onclick={() => { chat.input = s.text; chat.focusTick++; }}>{s.label}</button>
          {/each}
        </div>
        <!-- Patch 9: the model lives in the ModelPicker above the chat only;
             repeating it here made it look like two non-clickable labels. -->
        <p class="meta small">{t('assistant.savedOnServer')}</p>
      </div>
    {/if}
    {#if firstShown > 0}
      <button type="button" class="btn btn-ghost btn-sm" onclick={() => (showAll = true)}>Show {firstShown} earlier messages</button>
    {/if}
    {#each chat.items as it, i (i)}
      {#if i < firstShown}
        <!-- M20E: older exchanges stay in the chat (and go to the model) but not in the DOM -->
      {:else if it.kind === 'user'}
        <div class="row-user" class:faded={chat.editing && i >= lastUserIndex()}>
          <span class="sr">You:</span>
          {#if it.text.length > 4000}
            <details class="bubble user">
              <summary>Pasted text – {it.text.split('\n').length} lines</summary>
              <pre class="mono paste">{it.text}</pre>
            </details>
          {:else}
            <div class="bubble user">{it.text}</div>
          {/if}
          {#if it.files}<span class="meta">Attached: {it.files.map((f) => f.name).join(', ')}</span>{/if}
          {#if i === lastUserIndex() && !chat.busy && !chat.editing}
            <button type="button" class="btn btn-ghost btn-sm" onclick={editLast} disabled={changed}
              title={changed ? 'This answer already changed something – ask a new question.' : 'Edit your message (↑)'}>Edit</button>
          {/if}
        </div>
      {:else if it.kind === 'assistant'}
        <div class="answer" class:faded={chat.editing && i > lastUserIndex()}>
          <span class="sr">Assistant:</span>
          {#if it.thinking && chat.info?.showThinking !== false}
            {@const open = thinkingOpen(it, i)}
            <div class="thinking">
              <button type="button" class="think-head meta" aria-expanded={open} onclick={() => (openThinking[i] = !open)}>
                <span class="chev" class:open><Icon name="chevronRight" /></span>
                {#if it.streaming && chat.phase === 'thinking'}
                  <span class="pulse" aria-hidden="true"></span> Thinking… {Math.max(0, Math.round(it.thinkingMs / 1000))} s
                {:else}
                  Thought for {Math.max(1, Math.round(it.thinkingMs / 1000))} s
                {/if}
                {#if !open}<span class="think-live">{it.thinking.split('\n').filter(Boolean).at(-1)}</span>{/if}
              </button>
              {#if open}
                {#if it.streaming && chat.phase === 'thinking'}
                  <pre class="think-text" bind:this={thinkBox}>{it.thinking}</pre>
                {:else}
                  <pre class="think-text">{it.thinking}</pre>
                {/if}
              {/if}
            </div>
          {/if}
          {#if it.reads.length}
            <ol class="steps" aria-label="What the assistant read">
              {#each it.reads as r, j (j)}
                {@const key = i + ':' + j}
                <li class="step" class:failed={r.failed}>
                  <button type="button" class="step-head" aria-expanded={!!openReads[key]} onclick={() => (openReads[key] = !openReads[key])}>
                    {#if r.running}<span class="spin" aria-hidden="true"></span>
                    {:else if r.failed}<span class="step-ic bad"><Icon name="x" /></span>
                    {:else}<span class="step-ic"><Icon name="check" /></span>{/if}
                    <span class="step-title">{r.label ? r.label + ' · ' : ''}{r.target}</span>
                    {#if r.running}<span class="meta">running…</span>{/if}
                  </button>
                  {#if argsBrief(r.args)}<div class="step-args mono">{argsBrief(r.args)}</div>{/if}
                  {#if r.result && !openReads[key]}<div class="step-preview">{brief(r.result, 220)}</div>{/if}
                  {#if openReads[key]}
                    <div class="read-box">
                      {#if r.args}<pre class="mono read-args">{args(r.args)}</pre>{/if}
                      {#if r.result}<pre class="mono read-result">{r.result}</pre>{/if}
                    </div>
                  {/if}
                </li>
              {/each}
            </ol>
          {/if}
          {#if it.text && it.streaming}
            <!-- M20E: finished blocks parse once; only the block being written changes -->
            {@const [done, open] = splitStable(it.text)}
            {#if done}<Markdown text={done} check={checkFor(it)} />{/if}
            {#if open}<Markdown text={open} check={checkFor(it)} />{/if}
          {:else if it.text}
            <Markdown text={it.text} check={checkFor(it)} />
          {/if}
          {#if it.streaming && it.text}<span class="cursor" aria-hidden="true"></span>{/if}
          {#if it.stopped}<p class="meta">Stopped.</p>{/if}
          {#if it.incomplete && !it.stopped}<p class="meta">The answer is incomplete.</p>{/if}
          {#each primaryLinks(it) as l (l.url)}
            <div class="open-row">
              <a class="btn btn-sm btn-primary" href={l.url} target="_blank" rel="noopener noreferrer"><Icon name="world" /> Open {l.service}</a>
                {#if l.down}<span class="meta">not responding from the hub</span>{/if}
              <QrLink url={l.url} />
              {#if altLinks(it, l).length}
                <details class="alts">
                  <summary class="meta">Other addresses</summary>
                  {#each altLinks(it, l) as a (a.url)}
                    <div class="meta">{a.label} <a href={a.url} target="_blank" rel="noopener noreferrer">{a.url}</a></div>
                  {/each}
                </details>
              {/if}
            </div>
          {/each}
          {#if !it.streaming}
            <div class="answer-acts">
              {#if it.text}
                <button type="button" class="btn btn-ghost btn-sm" class:copy-pop={copiedIdx === i} onclick={() => copyAnswer(it.text, i)} title={it.tokens ? `${it.tokens.toLocaleString()} tokens · ${it.model ?? ''}` : it.model}>
                  <Icon name={copiedIdx === i ? 'check' : 'copy'} /> {copiedIdx === i ? 'Copied' : 'Copy'}
                </button>
              {/if}
              {#if i === lastAssistantIndex() && !chat.busy}
                <button type="button" class="btn btn-ghost btn-sm" onclick={regenerate} disabled={changed}
                  title={changed ? 'This answer already changed something – ask a new question.' : 'Answer again'}><Icon name="refresh" /> Regenerate</button>
              {/if}
            </div>
          {/if}
        </div>
      {:else if it.kind === 'action'}
        <div class="card-act" class:self={it.action.selfApply}>
          <div class="act-head">
            <strong>{it.action.title}</strong>
            {#if it.action.stack}<span class="meta">{it.action.stack}{it.action.host ? ' · host ' + it.action.host : ''}</span>{/if}
          </div>
          <p class="meta">
            {#if it.state === 'pending'}Proposal – nothing changes until you apply it.{#if it.action.demoted} (Proposed instead of done: outside content was read{it.action.selfApply ? ', or it is Moorage itself' : ''}.){/if}
            {:else if it.state === 'done'}Done by the assistant.
            {:else if it.state === 'applied'}Applied.
            {:else if it.state === 'rejected'}Rejected.
            {:else}Out of date – the stack changed since this was proposed.{/if}
          </p>
          {#if it.action.widens?.length}
            <div class="widen" role="alert">
              <Icon name="alert" />
              <div>
                <strong>This gives Moorage more access to the host:</strong>
                <ul>{#each it.action.widens as w (w)}<li>{w}</li>{/each}</ul>
              </div>
            </div>
          {/if}
          {#if it.action.removes?.length}
            <div class="widen" role="alert">
              <Icon name="alert" />
              <div>
                <strong>This takes away from Moorage's own configuration:</strong>
                <ul>{#each it.action.removes as w (w)}<li>{w}</li>{/each}</ul>
              </div>
            </div>
          {/if}
          {#if it.action.impact}<p class="meta">{it.action.impact}</p>{/if}
          {#if it.action.diff}
            {@const lines = diffLines(it.action.diff)}
            <!-- M20E: long diffs render only their first 10 lines until Expand -->
            <div class="diff mono">
              {#each openDiff[i] ? lines : lines.slice(0, 10) as l, k (k)}<div class:add={l.startsWith('+')} class:del={l.startsWith('-')} class:hunk={l.startsWith('@@')}>{l}</div>{/each}
            </div>
            {#if lines.length > 10}
              <button type="button" class="btn btn-ghost btn-sm" onclick={() => (openDiff[i] = !openDiff[i])}>{openDiff[i] ? 'Collapse' : `Expand (${lines.length - 10} more lines)`}</button>
            {/if}
          {/if}
          {#if it.state === 'pending' && it.action.draftId}
            <div class="acts">
              <button type="button" class="btn btn-sm btn-primary" onclick={() => apply(it)}>{it.action.selfApply ? 'Apply & restart' : 'Apply'}</button>
              <button type="button" class="btn btn-sm btn-ghost" onclick={() => decide(it, false)}>Reject</button>
            </div>
          {:else if it.state === 'applied' || it.state === 'done'}
            <p class="meta">
              {it.result ?? ''}
              {#if it.action.stack && it.action.hostId}
                <a href={`#/h/${encodeURIComponent(it.action.hostId)}/stacks/${encodeURIComponent(it.action.stack)}/history`}>Open History</a>
              {/if}
              {it.action.undo ?? ''}
            </p>
          {:else if it.state === 'stale'}
            <button type="button" class="btn btn-sm" onclick={() => send('The stack changed. Please look again and redo the proposal.')} disabled={chat.busy}>Ask to redo it</button>
          {/if}
          {#if it.error && it.state !== 'stale'}<p class="error-text">{it.error}</p>{/if}
        </div>
      {:else if it.kind === 'permission'}
        <div class="card-act">
          <span>The assistant wants to read <strong>{it.what}</strong> (secrets are masked).</span>
          {#if it.granted}
            <span class="meta">Allowed for this chat.</span>
          {:else}
            <button type="button" class="btn btn-sm btn-primary" onclick={() => grant(it.what)} disabled={chat.busy}>Allow for this chat</button>
          {/if}
        </div>
      {:else if it.kind === 'choice'}
        <div class="card-act">
          <strong>{it.question}</strong>
          {#if it.answered}
            <span class="meta">{it.answered === '(answered in the chat)' ? 'Answered in the chat.' : 'You chose: ' + it.answered}</span>
          {:else}
            <div class="acts wrap">
              {#each it.options as o, k (o)}
                <button type="button" class="btn btn-sm choice" class:btn-primary={k === 0} onclick={() => answerChoice(it, o)} disabled={chat.busy}>{o}</button>
              {/each}
            </div>
          {/if}
        </div>
      {:else if it.kind === 'memory'}
        <div class="card-act memory-card">
          <span class="mem-head"><Icon name="brain" />
            {#if it.state === 'proposed'}{t('assistant.memoryProposed')}
            {:else if it.state === 'saved' || it.state === 'kept'}{t('assistant.memorySaved')}
            {:else if it.state === 'forgotten'}{t('assistant.memoryForgotten')}
            {:else}{t('assistant.memoryDismiss')}{/if}
          </span>
          <span>{it.text}</span>
          <span class="scope-pill">{it.scope === 'stack' ? t('assistant.memoryScopeStackOf', { stack: it.stack ?? '' }) : t('assistant.memoryScopeGlobal')}</span>
          {#if it.state === 'proposed'}
            <div class="acts wrap">
              <button type="button" class="btn btn-sm btn-primary" onclick={() => decideMemory(it, true)}>{t('assistant.memoryRemember')}</button>
              <button type="button" class="btn btn-sm btn-ghost" onclick={() => decideMemory(it, false)}>{t('assistant.memoryDismiss')}</button>
            </div>
          {:else if it.state === 'kept'}
            <span class="meta">{t('assistant.memoryKept')}</span>
          {/if}
          {#if it.error}<p class="error-text">{it.error}</p>{/if}
        </div>
      {:else if it.kind === 'error'}
        <div class="bubble err" role="alert">
          <p>{(it.code && errorText[it.code]) || it.text}</p>
          {#if it.code === 'unreachable' && /localhost|127\.0\.0\.1/.test(it.text + (it.detail ?? ''))}
            <p class="meta">In a container, <code>localhost</code> is the container itself: use the host's address or <code>host.docker.internal</code>.</p>
          {/if}
          {#if it.detail || (it.code && errorText[it.code])}
            <details><summary class="meta">Details</summary><pre class="mono">{it.text}{it.detail ? '\n' + it.detail : ''}</pre></details>
          {/if}
          <div class="acts wrap">
            <button type="button" class="btn btn-sm" onclick={regenerate} disabled={chat.busy}>Retry</button>
            {#if chat.info?.admin}
              <a class="btn btn-sm btn-ghost" href="#/assistant">Assistant settings</a>
<span class="meta">or pick another model above.</span>
            {:else}
              <span class="meta">If it keeps failing, ask an admin.</span>
            {/if}
          </div>
        </div>
      {:else if it.kind === 'note'}
        <p class="meta note">{it.text}</p>
      {/if}
    {/each}
    {#if chat.busy}
      <div class="meta status" role="status">
        <span class="pulse" aria-hidden="true"></span>
        {chat.phase === 'tool' ? `Calling a tool — ${chat.status}` : chat.phase === 'writing' ? 'Writing' : 'Thinking'}… {Math.max(0, Math.round((now - chat.statusSince) / 1000))} s
      </div>
    {/if}
  </div>
  {#if newBelow}
    <button type="button" class="btn btn-sm new-below" onclick={toBottom}>New message ↓</button>
  {/if}
  <div class="sr" aria-live="polite">{announce}</div>

  {#if count >= 35 && !atLimit}
    <p class="meta limit">{MAX_MESSAGES - count} messages left – start a new chat for something else.</p>
  {/if}
  {#if atLimit}
    <div class="compose">
      <p class="meta">This chat is full.</p>
      <button type="button" class="btn btn-primary" onclick={reset}>New chat</button>
    </div>
  {:else}
    {#if chat.editing}
      <div class="editing"><span>Editing your message</span><button type="button" class="btn btn-ghost btn-sm" onclick={cancelEdit}>Cancel</button></div>
    {/if}
    {#if slashOptions.length}
      <div class="slash" role="listbox" aria-label="Commands">
        {#each slashOptions as c, k (c.name)}
          <button type="button" role="option" aria-selected={k === slashSel} class:sel={k === slashSel}
            onclick={() => { chat.input = '/' + c.name + ' '; chat.focusTick++; }}>
            <span class="mono">/{c.name}</span> <span class="meta">{c.label}</span>
          </button>
        {/each}
      </div>
    {/if}
    {#if chat.files.length || chat.fileError}
      <div class="files">
        {#each chat.files as f, k (k)}
          <button type="button" class="btn btn-sm btn-ghost" onclick={() => chat.files.splice(k, 1)} aria-label="Remove {f.name}">{f.name} <Icon name="x" /></button>
        {/each}
        {#if chat.files.some((f) => f.data)}<span class="meta">Nothing is hidden inside images: check them for secrets.</span>{/if}
        {#if chat.fileError}<span class="error-text" role="alert">{chat.fileError}</span>{/if}
      </div>
    {/if}
    <form
      class="compose"
      onsubmit={(e) => { e.preventDefault(); void send(); }}
      ondragover={(e) => e.preventDefault()}
      ondrop={(e) => { e.preventDefault(); void attach(e.dataTransfer?.files ?? []); }}
    >
      <label class="btn btn-ghost attach" title="Attach a text file or an image">
        Attach
        <input type="file" class="sr" multiple onchange={(e) => { void attach(e.currentTarget.files ?? []); e.currentTarget.value = ''; }} />
      </label>
      <textarea
        bind:this={box}
        class="input"
        rows="1"
        bind:value={chat.input}
        onkeydown={onKey}
        onpaste={(e) => {
          const files = e.clipboardData?.files;
          if (files?.length) { e.preventDefault(); void attach(files); }
        }}
        placeholder="Ask…  (Enter to send, / for commands)"
        aria-label="Message"
      ></textarea>
      {#if chat.busy}
        <button type="button" class="btn send" onclick={stop} title="Stop (Esc)">Stop</button>
      {:else}
        <button type="submit" class="btn btn-primary send" disabled={(!chat.input.trim() && !chat.files.length) || bytes > MAX_MESSAGE_BYTES}>Send</button>
      {/if}
    </form>
    {#if bytes > 4000}
      <p class="meta counter" class:over={bytes > MAX_MESSAGE_BYTES}>{(bytes / 1024).toFixed(1)} / 32 KiB</p>
    {/if}
  {/if}
</div>

<style>
  /* minmax(0, 1fr): wide content (code, diffs, choices) must not widen the panel (M20C) */
  .chat {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: 1fr auto;
    min-height: 0;
    height: 100%;
    position: relative;
    gap: 5px;
  }
  .log {
    overflow: auto;
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    align-content: start;
    gap: 10px;
    min-height: 0;
    padding-right: 3px;
  }
  .empty {
    display: grid;
    gap: 8px;
    padding: 6px 0;
  }
  .sugg {
    display: flex;
    flex-wrap: wrap;
    gap: 5px;
  }
  .sugg .btn {
    border-radius: 999px;
  }
  .small {
    font-size: 12px;
  }
  .row-user {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    gap: 2px;
  }
  .bubble {
    padding: 9px 14px;
    border-radius: 18px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  /* Patch 7 (OW): #d3e3fd bubble in light mode, same blue ratio in dark. */
  .user {
    background: var(--asst-bubble);
    color: var(--asst-bubble-ink);
    border-radius: 18px 18px 4px 18px;
    max-width: 85%;
    font-size: 13.5px;
  }
  .paste {
    max-height: 240px;
    overflow: auto;
    font-size: 12px;
    white-space: pre-wrap;
  }
  .answer {
    display: grid;
    gap: 5px;
    min-width: 0;
    font-size: 13.5px;
  }
  .faded {
    opacity: 0.45;
  }
  /* Patch 7 (OW): #f8fafd thinking box with a hairline and a blue head. */
  .thinking,
  .steps {
    max-width: calc(100% - 16px);
    justify-self: start;
    width: fit-content;
    min-width: min(240px, 100%);
    padding: 9px 12px;
    border-radius: 16px;
    background: var(--asst-think);
    box-shadow: inset 0 0 0 1px var(--asst-think-line);
  }
  .thinking {
    display: grid;
    gap: 2px;
    min-width: min(240px, calc(100% - 16px));
  }
  .think-head {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    border: 0;
    background: transparent;
    color: var(--asst-think-head);
    font: inherit;
    font-weight: 500;
    font-size: 12.5px;
    text-align: left;
    padding: 1px 0;
    cursor: pointer;
    max-width: 100%;
  }
  .chev {
    display: inline-flex;
    transition: transform 150ms ease-out;
  }
  .chev.open {
    transform: rotate(90deg);
  }
  .pulse {
    flex: none;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--asst-think-head);
    animation: pulse 1.2s ease-in-out infinite;
  }
  @keyframes pulse {
    50% {
      opacity: 0.25;
    }
  }
  .think-live {
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
    opacity: 0.8;
    min-width: 0;
  }
  .think-text {
    margin: 2px 0 1px 16px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    font: inherit;
    font-size: 12px;
    line-height: 1.45;
    color: var(--mist, inherit);
    max-height: 160px;
    overflow: auto;
    border-left: 2px solid var(--asst-bubble);
    padding-left: 8px;
  }
  .steps {
    list-style: none;
    margin: 0;
    display: grid;
    gap: 0;
  }
  .step {
    display: grid;
    gap: 1px;
    min-width: 0;
    padding: 3px 0;
  }
  .step + .step {
    border-top: 1px solid var(--rope);
  }
  .step-head {
    display: flex;
    align-items: center;
    gap: 6px;
    border: 0;
    background: transparent;
    color: inherit;
    font: inherit;
    font-size: 12px;
    text-align: left;
    padding: 1px 0;
    cursor: pointer;
    min-width: 0;
    max-width: 100%;
  }
  .step-title {
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  .step.failed .step-title {
    text-decoration: line-through;
  }
  .step-ic {
    display: inline-flex;
    flex: none;
    opacity: 0.75;
  }
  .step-ic.bad {
    color: var(--adrift-text, inherit);
    opacity: 1;
  }
  .spin {
    flex: none;
    width: 11px;
    height: 11px;
    border-radius: 50%;
    border: 2px solid var(--rope-stronger);
    border-top-color: var(--primary);
    animation: spin 0.8s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  .step-args {
    font-size: 11px;
    padding-left: 17px;
    opacity: 0.75;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  .step-preview {
    font-size: 11.5px;
    padding-left: 17px;
    opacity: 0.8;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
    overflow-wrap: anywhere;
  }
  .read-box {
    display: grid;
    gap: 3px;
    margin: 2px 0 1px 17px;
  }
  .read-args,
  .read-result {
    margin: 0;
    max-height: 320px;
    overflow: auto;
    font-size: 11px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    padding: 5px 7px;
    border-radius: var(--r-sm);
    background: var(--well);
  }
  @media (prefers-reduced-motion: reduce) {
    .pulse,
    .spin,
    .chev {
      animation: none;
      transition: none;
    }
  }
  .cursor {
    display: inline-block;
    width: 7px;
    height: 14px;
    background: currentColor;
    opacity: 0.6;
    animation: blink 1s steps(2) infinite;
  }
  @media (prefers-reduced-motion: reduce) {
    .cursor {
      animation: none;
    }
  }
  @keyframes blink {
    50% {
      opacity: 0;
    }
  }
  .open-row {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .alts summary {
    cursor: pointer;
  }
  .answer-acts {
    display: flex;
    gap: 4px;
  }
  .card-act {
    display: grid;
    gap: 5px;
    padding: 8px 10px;
    border-radius: var(--r-card);
    font-size: 13px;
    box-shadow: inset 0 0 0 1px var(--info);
  }
  .card-act.self {
    box-shadow: inset 0 0 0 1px var(--signal);
  }
  .memory-card {
    box-shadow: inset 0 0 0 1px var(--rope-strong);
    animation: mem-in 180ms ease-out;
  }
  .scope-pill {
    justify-self: start;
    font-size: 11px;
    font-weight: 500;
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--asst-input);
    color: var(--asst-think-head);
  }
  .mem-head {
    display: inline-flex;
    gap: 6px;
    align-items: center;
    font-weight: 600;
  }
  @keyframes mem-in {
    from {
      opacity: 0;
      transform: translateY(3px);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .memory-card {
      animation: none;
    }
  }
  .act-head {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: baseline;
  }
  .widen {
    display: flex;
    gap: 8px;
    padding: 8px;
    border-radius: var(--r-sm);
    background: var(--signal-wash);
    color: var(--signal-text);
  }
  .widen ul {
    margin: 4px 0 0;
    padding-left: 18px;
  }
  .diff {
    font-size: 12px;
    overflow-x: auto;
    white-space: pre;
    background: var(--well);
    border-radius: var(--r-sm);
    padding: 4px 0;
  }
  .diff div {
    padding: 0 8px;
    width: max-content;
    min-width: 100%;
  }
  .diff .hunk {
    color: var(--haze);
  }
  .diff .add {
    background: var(--afloat-wash);
    color: var(--afloat-text);
  }
  .diff .del {
    background: var(--adrift-wash);
    color: var(--adrift-text);
  }
  .acts {
    display: flex;
    gap: 6px;
  }
  .wrap {
    flex-wrap: wrap;
  }
  .choice {
    width: 100%;
    white-space: normal;
    text-align: left;
    justify-content: flex-start;
    height: auto;
  }
  .err {
    color: var(--adrift-text);
    background: var(--adrift-wash);
    display: grid;
    gap: 6px;
    white-space: normal;
  }
  .err pre {
    white-space: pre-wrap;
    font-size: 11.5px;
    margin: 4px 0 0;
  }
  .note {
    font-style: italic;
  }
  .status {
    font-size: 12px;
    display: flex;
    align-items: center;
    gap: 7px;
  }
  .new-below {
    position: absolute;
    bottom: 62px;
    left: 50%;
    transform: translateX(-50%);
  }
  .limit {
    font-size: 12px;
  }
  .editing {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 2px 8px;
    border-radius: var(--r-sm);
    background: var(--info-wash);
    font-size: 12.5px;
  }
  .slash {
    display: grid;
    border-radius: var(--r-card);
    box-shadow: var(--lift-raised);
    background: var(--pier-raised);
    max-height: 240px;
    overflow-y: auto;
  }
  .slash button {
    text-align: left;
    border: 0;
    background: transparent;
    color: inherit;
    padding: 6px 10px;
    font: inherit;
    cursor: pointer;
  }
  .slash button.sel,
  .slash button:hover {
    background: var(--rope-strong);
  }
  .files {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .attach:focus-within {
    outline: 2px solid var(--primary);
  }
  /* Patch 7 (OW): #f0f4f9 composer, radius 18. */
  .compose {
    display: flex;
    gap: 4px;
    align-items: end;
    padding: 5px;
    border-radius: 18px;
    background: var(--asst-input);
    box-shadow: inset 0 0 0 1px var(--rope);
    transition: box-shadow 140ms var(--ease-out);
  }
  .compose:focus-within {
    box-shadow:
      inset 0 0 0 1px var(--asst-think-head),
      0 0 0 3px var(--info-wash);
  }
  .compose > p {
    flex: 1;
    padding: 6px 8px;
  }
  .compose .attach {
    height: 28px;
    padding: 0 8px;
    border-radius: 999px;
    font-size: 12px;
    color: var(--haze);
    flex: none;
  }
  .compose .send {
    height: 30px;
    padding: 0 14px;
    border-radius: 999px;
    flex: none;
  }
  .input {
    flex: 1;
    min-width: 0;
    resize: none;
    font: 400 13.5px/20px var(--font);
    padding: 6px 6px;
    border: 0;
    border-radius: 10px;
    background: transparent;
    color: inherit;
    min-height: 34px;
  }
  .input::placeholder {
    color: var(--murk);
  }
  .input:focus-visible {
    outline: none;
  }
  .counter {
    font-size: 11.5px;
    text-align: right;
  }
  .counter.over {
    color: var(--adrift-text);
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
  }
</style>
