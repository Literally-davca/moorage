// Shared state of the assistant chat (M19E): the docked panel and the #/assistant page
// show the same conversation, so moving between pages or expanding the panel keeps it.
// Patch 7: the transcript (user/assistant text only) is saved on the server per
// user after each answer and can be reopened from the history; attachments,
// thinking and tool results stay in the browser.

import { untrack } from 'svelte';
import { api, type AssistantAction, type AssistantChatSummary, type AssistantEffort, type AssistantEvent, type AssistantLink, type AssistantStatus, type AssistantCommand, type Attachment } from './api';
import { transcriptOf } from './assistantHistory';
import { isAssistantHash, panelReturnHash } from './assistantPanel';
import { app, currentHost } from './state.svelte';
import { currentNotices, type PageNotice } from './pageNotices.svelte';

export interface ReadEntry {
  tool: string;
  target: string;
  args?: unknown;
  result?: string;
  failed?: boolean;
  foreign: boolean;
  trimmed?: boolean;
  /** Patch 4: the step is shown live from the tool event, before its result. */
  callId?: string;
  label?: string;
  running?: boolean;
  ms?: number;
}

export type ChatItem =
  | { kind: 'user'; text: string; files?: Attachment[] }
  | {
      kind: 'assistant';
      text: string;
      streaming: boolean;
      incomplete?: boolean;
      stopped?: boolean;
      thinking: string;
      thinkingMs: number;
      reads: ReadEntry[];
      links: AssistantLink[];
      notices: PageNotice[];
      model?: string;
      tokens?: number;
    }
  | { kind: 'action'; action: AssistantAction; state: 'pending' | 'applied' | 'rejected' | 'done' | 'stale'; error?: string; result?: string }
  | { kind: 'permission'; what: string; granted: boolean }
  | {
      kind: 'memory';
      text: string;
      state: 'proposed' | 'saved' | 'forgotten' | 'kept' | 'dismissed';
      error?: string;
      scope?: 'global' | 'stack';
      hostId?: string;
      stack?: string;
    }
  | { kind: 'choice'; question: string; options: string[]; answered?: string }
  | { kind: 'error'; text: string; code?: string; detail?: string; model?: string }
  | { kind: 'note'; text: string };

type AssistantItem = Extract<ChatItem, { kind: 'assistant' }>;

/** Tools whose results quote container output (rendered as plain text, never Markdown). */
const foreignTools = new Set(['get_logs']);

export const MAX_MESSAGES = 40;
export const MAX_MESSAGE_BYTES = 32 * 1024;

export const chat = $state({
  items: [] as ChatItem[],
  files: [] as Attachment[], // attached to the message being written
  fileError: '',
  busy: false,
  status: '' as string, // "Reading stack immich…"
  statusSince: 0,
  phase: '' as '' | 'thinking' | 'tool' | 'writing',
  /** Thinking depth of this chat; '' = the server default. Remembered locally. */
  effort: (typeof localStorage !== 'undefined' ? (localStorage.getItem('moorage.assistantEffort') ?? '') : '') as '' | AssistantEffort,
  allow: [] as string[],
  input: '',
  editing: false,
  open: false,
  expanded: false,
  tokens: 0,
  info: null as AssistantStatus | null,
  pick: { provider: '', model: '' },
  commands: [] as AssistantCommand[],
  focusTick: 0,
  /** Patch 7: the saved conversation this chat continues, null for a new one. */
  chatId: null as number | null,
  history: [] as AssistantChatSummary[],
  historyError: '',
  /** Patch 9: last non-assistant hash, where "Back to the panel" returns to. */
  returnHash: '',
});

let ctrl: AbortController | null = null;

export async function loadStatus(models = false) {
  try {
    chat.info = await api.assistantStatus(models);
  } catch {
    chat.info = null;
  }
}

export async function loadCommands() {
  try {
    chat.commands = (await api.assistantCommands()).commands;
  } catch {
    chat.commands = [];
  }
}

export async function loadHistory() {
  try {
    chat.history = (await api.assistantChats()).chats;
    chat.historyError = '';
  } catch (e) {
    chat.history = [];
    chat.historyError = (e as Error).message;
  }
}

/** openChat replaces the current conversation with a saved one (Patch 7). */
export async function openChat(id: number) {
  if (chat.busy) return;
  const { chat: summary, messages } = await api.assistantChat(id);
  for (const it of chat.items) {
    if (it.kind === 'action' && it.state === 'pending' && it.action.draftId) void api.assistantReject(it.action.draftId).catch(() => {});
  }
  chat.items = messages.map((m): ChatItem =>
    m.role === 'user'
      ? { kind: 'user', text: m.text }
      : { kind: 'assistant', text: m.text, streaming: false, thinking: '', thinkingMs: 0, reads: [], links: [], notices: [] },
  );
  chat.chatId = summary.id;
  chat.allow = [];
  chat.tokens = 0;
  chat.input = '';
  chat.files = [];
  chat.fileError = '';
  chat.editing = false;
  chat.focusTick++;
}

export async function deleteChat(id: number) {
  await api.deleteAssistantChat(id);
  chat.history = chat.history.filter((c) => c.id !== id);
  if (chat.chatId === id) reset();
}

export async function clearHistory() {
  await api.clearAssistantChats();
  chat.history = [];
  if (chat.chatId !== null) reset();
}

/**
 * saveTranscript stores the readable transcript after an answer (Patch 7).
 * Best effort: a failed save never breaks the chat, the next answer retries
 * with the whole transcript again.
 */
async function saveTranscript() {
  const messages = transcriptOf(chat.items);
  if (!messages.some((m) => m.role === 'user')) return;
  const ctx = pageContext();
  try {
    const { chat: summary } = await api.saveAssistantChat(chat.chatId, ctx.hostId, ctx.stack, messages);
    chat.chatId = summary.id;
    chat.history = [summary, ...chat.history.filter((c) => c.id !== summary.id)];
    chat.historyError = '';
  } catch (e) {
    chat.historyError = (e as Error).message;
  }
}

function lastIndex(kind: ChatItem['kind']): number {
  for (let i = chat.items.length - 1; i >= 0; i--) if (chat.items[i].kind === kind) return i;
  return -1;
}

export function userMessageCount(): number {
  return chat.items.filter((i) => i.kind === 'user').length;
}

function history() {
  const out: { role: string; text: string; attachments?: Attachment[] }[] = [];
  const push = (role: string, text: string, files?: Attachment[]) => {
    const last = out[out.length - 1];
    if (last?.role === role) {
      last.text += '\n' + text;
      if (files?.length) last.attachments = [...(last.attachments ?? []), ...files];
    } else out.push({ role, text, attachments: files?.length ? [...files] : undefined });
  };
  for (const it of chat.items) {
    if (it.kind === 'user') push('user', it.text, it.files);
    else if (it.kind === 'assistant' && it.text) push('assistant', it.text);
    else if (it.kind === 'action') push('assistant', `[action ${it.action.title}: ${it.state}]`);
    else if (it.kind === 'choice') push('assistant', `[asked: ${it.question} – options: ${it.options.join(' / ')}]`);
  }
  return out;
}

export function setEffort(e: '' | AssistantEffort) {
  chat.effort = e;
  try {
    if (e) localStorage.setItem('moorage.assistantEffort', e);
    else localStorage.removeItem('moorage.assistantEffort');
  } catch {
    /* private mode */
  }
}

function pageContext() {
  const r = app.route as { page: string; name?: string };
  return { origin: location.origin, page: location.hash, hostId: app.host, stack: r.page === 'stack' ? (r.name ?? '') : '' };
}

/** expand fills {stack}, {host} and {container} from the page. */
export function expandVars(text: string): string {
  const r = app.route as { page: string; name?: string };
  const stack = r.page === 'stack' ? (r.name ?? '') : '';
  return text
    .replaceAll('{stack}', stack || 'the stack on this page')
    .replaceAll('{host}', currentHost()?.name ?? app.host)
    .replaceAll('{container}', stack ? stack + ' (its containers)' : 'the container on this page');
}

export const builtinCommands: { name: string; label: string; when?: (page: string) => boolean; text: () => string }[] = [
  {
    name: 'why',
    label: 'Why does it fail?',
    text: () => {
      const r = app.route as { page: string; name?: string };
      return r.page === 'stack' ? `Why is ${r.name} not working, and how do I fix it? Check its Problems first.` : 'Which stacks need attention and why?';
    },
  },
  {
    name: 'logs',
    label: 'Summarize recent errors in the logs',
    when: (page) => page === 'stack' || page === 'logs',
    text: () => expandVars('Summarize the recent errors in the logs of {stack}.'),
  },
  { name: 'explain', label: 'Explain what is on my screen', text: () => 'Explain the notices and errors on my screen and how to fix them.' },
  {
    name: 'link',
    label: 'Where does it run?',
    when: (page) => page === 'stack' || page === 'home',
    text: () => expandVars('Where does {stack} run? Give me its link.'),
  },
  {
    name: 'checks',
    label: 'Check monitoring status',
    when: (page) => page === 'monitoring' || page === 'check' || page === 'home' || page === 'help',
    text: () => 'Which uptime checks are down or pending and what should I check first?',
  },
  {
    name: 'setup',
    label: 'Where do I configure hosts or alerts?',
    when: (page) => page === 'settings' || page === 'help' || page === 'home',
    text: () => expandVars('Explain the main settings, host locks, and diagnostics on {host}, and link me to the relevant Settings tab.'),
  },
];

/** quickPrompts derives 4–6 page-aware empty-state prompts from builtinCommands and user slash commands. */
export function quickPrompts(): { label: string; text: string }[] {
  const r = app.route as { page: string; name?: string };
  const page = r.page;
  const out: { label: string; text: string }[] = [];
  const seen = new Set<string>();
  const add = (label: string, text: string) => {
    if (!text || seen.has(text) || out.length >= 6) return;
    seen.add(text);
    out.push({ label, text });
  };
  for (const b of builtinCommands) {
    if (!b.when || b.when(page)) {
      const text = b.text();
      const label = b.name === 'why' && page !== 'stack' ? 'Which stacks need attention?' : b.label;
      add(label, text);
    }
  }
  for (const c of chat.commands) {
    add(`/${c.name}`, expandVars(c.text));
  }
  if (out.length < 4) {
    for (const b of builtinCommands) add(b.label, b.text());
  }
  return out;
}

/** resolveSlash turns "/name rest" into the command's text; null when not a command. */
export function resolveSlash(input: string): string | null {
  const m = /^\/([a-z0-9-]+)\s*(.*)$/s.exec(input.trim());
  if (!m) return null;
  const extra = m[2] ? '\n' + m[2] : '';
  const b = builtinCommands.find((c) => c.name === m[1]);
  if (b) return b.text() + extra;
  const c = chat.commands.find((c) => c.name === m[1]);
  return c ? expandVars(c.text) + extra : null;
}

export function open(focus = true) {
  // untrack: `focusTick++` also reads it, so an effect calling open() (#/assistant) would
  // re-run itself forever, re-fetching status and commands until the browser runs out of memory
  untrack(() => {
    chat.open = true;
    if (focus) chat.focusTick++;
  });
}

/** noteRoute remembers the last page that is not the assistant page (Patch 9). */
export function noteRoute(hash: string) {
  if (hash && !isAssistantHash(hash)) chat.returnHash = hash;
}

/** toggle opens or closes the panel (top-bar button and Ctrl+J, Patch 9). */
export function toggle() {
  if (chat.open && !isAssistantHash(location.hash)) chat.open = false;
  else backToPanel();
}

/**
 * backToPanel actually opens the panel (Patch 9): from the #/assistant page
 * it first navigates back to the page the user came from (home when there is
 * none), because the panel is hidden while the assistant page is shown.
 * The old history.back() landed wherever the browser history pointed —
 * Settings, when the user had come from there — with no panel at all.
 */
export function backToPanel() {
  open();
  if (isAssistantHash(location.hash)) location.hash = panelReturnHash(chat.returnHash);
}

/** ask opens the panel with a prefilled question; the user sends it (M19I). */
export function ask(question: string) {
  chat.input = question;
  chat.editing = false;
  open();
}

/** attach adds dropped, pasted or picked files, with the same limits as the hub. */
export async function attach(list: Iterable<File>) {
  chat.fileError = '';
  for (const f of list) {
    const image = /^image\/(png|jpeg|webp)$/.test(f.type);
    if (chat.files.length >= 4) chat.fileError = 'At most 4 files per message.';
    else if (f.size > (image ? 5 << 20 : 256 << 10)) chat.fileError = `${f.name} is larger than ${image ? '5 MB' : '256 KB'}.`;
    else if (image) {
      const url = await new Promise<string>((done, fail) => {
        const r = new FileReader();
        r.onload = () => done(r.result as string);
        r.onerror = () => fail(r.error);
        r.readAsDataURL(f);
      });
      chat.files.push({ name: f.name, data: url.slice(url.indexOf(',') + 1) });
    } else {
      try {
        const text = new TextDecoder('utf-8', { fatal: true }).decode(await f.arrayBuffer());
        if (text.includes('\0')) throw new Error('binary');
        chat.files.push({ name: f.name, text });
      } catch {
        chat.fileError = `${f.name} is neither a text file nor a PNG, JPEG or WebP image.`;
      }
    }
  }
}

export async function send(text?: string) {
  let msg = (text ?? chat.input).trim();
  if (!msg && text === undefined && chat.files.length) msg = 'Look at the attached file.';
  if (!msg || chat.busy) return;
  const slash = msg.startsWith('/') ? resolveSlash(msg) : null;
  if (slash) msg = slash;
  if (chat.editing) {
    // Edit: the last question and everything after it are replaced
    const i = lastIndex('user');
    if (i >= 0) {
      await dropFrom(i);
    }
    chat.editing = false;
  }
  let files: Attachment[] | undefined;
  if (text === undefined) {
    chat.input = '';
    files = chat.files.length ? chat.files : undefined;
    chat.files = [];
    chat.fileError = '';
  }
  // a pending choice card answered by typing
  for (const it of chat.items) if (it.kind === 'choice' && !it.answered) it.answered = '(answered in the chat)';
  chat.items.push({ kind: 'user', text: msg, files });
  await run();
}

/** dropFrom removes items from index i on; pending proposals among them are rejected. */
async function dropFrom(i: number) {
  const removed = chat.items.slice(i);
  chat.items = chat.items.slice(0, i);
  for (const it of removed) {
    if (it.kind === 'action' && it.state === 'pending' && it.action.draftId) {
      try {
        await api.assistantReject(it.action.draftId);
      } catch {
        /* already decided */
      }
    }
  }
}

/** changedSince: an answer after the last question already changed something. */
export function lastAnswerChanged(): boolean {
  const i = lastIndex('user');
  return chat.items.slice(i + 1).some((it) => it.kind === 'action' && (it.state === 'done' || it.state === 'applied'));
}

export async function regenerate() {
  if (chat.busy || lastAnswerChanged()) return;
  const i = lastIndex('user');
  if (i < 0) return;
  await dropFrom(i + 1);
  await run();
}

export function editLast() {
  if (chat.busy || lastAnswerChanged()) return;
  const i = lastIndex('user');
  if (i < 0) return;
  const last = chat.items[i] as { text: string; files?: Attachment[] };
  chat.input = last.text;
  chat.files = [...(last.files ?? [])];
  chat.editing = true;
  chat.focusTick++;
}

export function cancelEdit() {
  chat.editing = false;
  chat.input = '';
  chat.files = [];
}

export function stop() {
  ctrl?.abort();
}

export function reset() {
  ctrl?.abort();
  for (const it of chat.items) {
    if (it.kind === 'action' && it.state === 'pending' && it.action.draftId) void api.assistantReject(it.action.draftId).catch(() => {});
  }
  chat.items = [];
  chat.chatId = null;
  chat.allow = [];
  chat.tokens = 0;
  chat.input = '';
  chat.files = [];
  chat.fileError = '';
  chat.editing = false;
  chat.focusTick++;
}

export async function grant(what: string) {
  if (!chat.allow.includes(what)) chat.allow = [...chat.allow, what];
  for (const it of chat.items) if (it.kind === 'permission' && it.what === what) it.granted = true;
  // ask the last question again: the "I need permission" answer is replaced
  const i = lastIndex('user');
  if (i >= 0 && !chat.busy) {
    await dropFrom(i + 1);
    await run();
  }
}

export type MemoryItem = Extract<ChatItem, { kind: 'memory' }>;

/** Patch 5: confirm or dismiss a proposed memory from its card in the chat. */
export async function decideMemory(it: MemoryItem, keep: boolean) {
  if (it.state !== 'proposed') return;
  if (!keep) {
    it.state = 'dismissed';
    return;
  }
  it.error = undefined;
  try {
    await api.addAssistantMemory({ text: it.text, scope: it.scope ?? 'global', hostId: it.hostId, stack: it.stack });
    it.state = 'kept';
  } catch (e) {
    it.error = (e as Error).message;
  }
}

export function revoke(what: string) {
  chat.allow = chat.allow.filter((a) => a !== what);
}

export async function answerChoice(it: ChatItem & { kind: 'choice' }, option: string) {
  if (it.answered || chat.busy) return;
  it.answered = option;
  chat.items.push({ kind: 'user', text: option });
  await run();
}

export async function decide(it: ChatItem & { kind: 'action' }, apply: boolean): Promise<{ selfApply?: boolean; ownHub?: boolean } | void> {
  if (!it.action.draftId) return;
  it.error = undefined;
  try {
    if (apply) {
      const res = await api.assistantApply(it.action.draftId);
      it.state = 'applied';
      return res;
    }
    await api.assistantReject(it.action.draftId);
    it.state = 'rejected';
  } catch (e) {
    const msg = (e as Error).message;
    if (/changed since this was proposed/i.test(msg)) it.state = 'stale';
    it.error = msg;
  }
}

/** M20E: results of earlier answers keep their first 4 KiB; the model got them whole. */
function compactOlder() {
  for (const it of chat.items) {
    if (it.kind !== 'assistant') continue;
    for (const r of it.reads) {
      if (r.result && r.result.length > 4096 && !r.trimmed) {
        r.result = r.result.slice(0, 4096) + `\n…(${Math.ceil((r.result.length - 4096) / 1024)} KiB more, shown to the model)`;
        r.trimmed = true;
      }
    }
  }
}

async function run() {
  compactOlder();
  chat.busy = true;
  chat.status = 'Thinking';
  chat.phase = 'thinking';
  chat.statusSince = Date.now();
  ctrl = new AbortController();
  const notices = currentNotices();
  const answer: AssistantItem = { kind: 'assistant', text: '', streaming: true, thinking: '', thinkingMs: 0, reads: [], links: [], notices };
  chat.items.push(answer);
  // the reactive proxy of the pushed item
  const cur = chat.items[chat.items.length - 1] as AssistantItem;
  if (notices.length) cur.reads.push({ tool: 'screen', target: `screen notices (${notices.length})`, result: notices.map((n) => `[${n.severity}] ${n.title}: ${n.text}`).join('\n'), foreign: notices.some((n) => n.foreign) });
  let thinkStart = 0; // start of the current thinking segment
  let thinkDone = 0; // ms of finished thinking segments of this answer
  const closeThink = () => {
    if (thinkStart) {
      thinkDone += Date.now() - thinkStart;
      thinkStart = 0;
    }
  };
  let finished = false;
  // M20E: deltas are merged into at most ~15 writes a second; every write re-renders
  let thinking = '';
  let pendingText: string | null = null;
  let flushTimer = 0;
  const flush = () => {
    flushTimer = 0;
    if (pendingText !== null) cur.text = pendingText;
    pendingText = null;
    if (thinking !== cur.thinking) cur.thinking = thinking;
    cur.thinkingMs = thinkDone + (thinkStart ? Date.now() - thinkStart : 0);
  };
  const later = () => {
    if (!flushTimer) flushTimer = window.setTimeout(flush, 66);
  };
  const body: Record<string, unknown> = { messages: history(), context: pageContext(), allow: chat.allow, notices };
  if (chat.effort) body.effort = chat.effort;
  if (chat.info?.admin && chat.pick.provider) {
    body.provider = chat.pick.provider;
    body.model = chat.pick.model;
  }
  try {
    const res = await fetch('/api/assistant/chat', {
      method: 'POST',
      headers: { 'X-Moorage': '1', 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
      signal: ctrl.signal,
      credentials: 'same-origin',
    });
    if (!res.ok || !res.body) {
      const data = await res.json().catch(() => ({}));
      // a refused attachment goes back to the composer, or every later message would fail too
      const last = chat.items.at(-1);
      if (res.status === 400 && last?.kind === 'user' && last.files) {
        chat.items.pop();
        chat.input = last.text;
        chat.files = last.files;
      }
      chat.items.push({ kind: 'error', text: data.error ?? `Request failed (${res.status}).` });
      return;
    }
    const reader = res.body.getReader();
    const dec = new TextDecoder();
    let buf = '';
    let segment = ''; // text of the current model step
    let base = ''; // text of the finished steps
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      buf += dec.decode(value, { stream: true });
      let i;
      while ((i = buf.indexOf('\n\n')) >= 0) {
        const chunk = buf.slice(0, i);
        buf = buf.slice(i + 2);
        if (!chunk.startsWith('data: ')) continue;
        const ev = JSON.parse(chunk.slice(6)) as AssistantEvent;
        switch (ev.type) {
          case 'model':
            cur.model = ev.model;
            if (ev.text) chat.items.splice(chat.items.length - 1, 0, { kind: 'note', text: ev.text });
            break;
          case 'thinking':
            if (!thinkStart) thinkStart = Date.now();
            thinking += ev.text ?? '';
            later();
            chat.phase = 'thinking';
            if (chat.status !== 'Thinking') {
              chat.status = 'Thinking';
              chat.statusSince = Date.now();
            }
            break;
          case 'delta':
            closeThink();
            segment += ev.text ?? '';
            pendingText = joinText(base, segment);
            later();
            chat.phase = 'writing';
            if (chat.status !== 'Writing') {
              chat.status = 'Writing';
              chat.statusSince = Date.now();
            }
            break;
          case 'note':
            if (ev.text && chat.items.at(-2)?.kind !== 'note') chat.items.splice(chat.items.length - 1, 0, { kind: 'note', text: ev.text });
            break;
          case 'text':
            closeThink();
            // final text of a step: replaces the streamed part (or arrives whole)
            base = joinText(base, ev.text ?? '');
            pendingText = base;
            flush();
            segment = '';
            if (ev.incomplete) cur.incomplete = true;
            break;
          case 'tool': {
            closeThink();
            chat.phase = 'tool';
            chat.status = ev.label || 'Working';
            if (ev.target) chat.status += ': ' + ev.target;
            chat.statusSince = Date.now();
            // the step appears now, with its arguments; the result fills in live
            cur.reads.push({
              tool: ev.tool ?? '',
              target: ev.target || ev.tool || '',
              args: ev.args,
              foreign: foreignTools.has(ev.tool ?? ''),
              callId: ev.callId,
              label: ev.label,
              running: true,
            });
            break;
          }
          case 'tool_done': {
            const entry =
              cur.reads.find((r) => r.running && ev.callId && r.callId === ev.callId) ??
              [...cur.reads].reverse().find((r) => r.running && r.tool === ev.tool);
            if (entry) {
              entry.running = false;
              entry.result = ev.result;
              entry.failed = ev.failed;
              if (ev.args !== undefined) entry.args = ev.args;
              if (ev.target) entry.target = ev.target;
            } else {
              cur.reads.push({ tool: ev.tool ?? '', target: ev.target || ev.tool || '', args: ev.args, result: ev.result, failed: ev.failed, foreign: foreignTools.has(ev.tool ?? '') });
            }
            if (ev.links?.length) cur.links.push(...ev.links);
            if (!cur.reads.some((r) => r.running)) {
              chat.phase = 'thinking';
              chat.status = 'Thinking';
              chat.statusSince = Date.now();
            }
            break;
          }
          case 'action':
            if (ev.action) chat.items.push({ kind: 'action', action: ev.action, state: ev.action.done ? 'done' : 'pending' });
            break;
          case 'memory':
            if (ev.memory) chat.items.push({ kind: 'memory', text: ev.memory.text, state: ev.memory.state, scope: ev.memory.scope, hostId: ev.memory.hostId, stack: ev.memory.stack });
            break;
          case 'permission':
            if (ev.permission && !chat.allow.includes(ev.permission) && !chat.items.some((x) => x.kind === 'permission' && x.what === ev.permission && !x.granted))
              chat.items.push({ kind: 'permission', what: ev.permission, granted: false });
            break;
          case 'choice':
            if (ev.choice) chat.items.push({ kind: 'choice', question: ev.choice.question, options: ev.choice.options });
            break;
          case 'error':
            chat.items.push({ kind: 'error', text: ev.text ?? 'Error', code: ev.code, detail: ev.detail, model: ev.model });
            break;
          case 'done':
            finished = true;
            cur.tokens = (ev.inTokens ?? 0) + (ev.outTokens ?? 0);
            chat.tokens += cur.tokens;
            break;
        }
      }
    }
    if (!finished) cur.incomplete = true;
  } catch (e) {
    if ((e as Error).name === 'AbortError') cur.stopped = true;
    else chat.items.push({ kind: 'error', text: (e as Error).message, code: 'unreachable' });
  } finally {
    clearTimeout(flushTimer);
    flush();
    // M20E: only the end of long thinking stays in memory
    if (cur.thinking.length > 8192) cur.thinking = '…' + cur.thinking.slice(-8192);
    cur.streaming = false;
    if (!cur.text && !cur.reads.length && !cur.thinking && !cur.stopped) {
      const idx = chat.items.indexOf(cur);
      if (idx >= 0) chat.items.splice(idx, 1);
    }
    closeThink();
    cur.thinkingMs = thinkDone;
    for (const r of cur.reads) r.running = false;
    chat.busy = false;
    chat.status = '';
    chat.phase = '';
    ctrl = null;
    chat.focusTick++;
    void saveTranscript();
  }
}

function joinText(base: string, add: string): string {
  if (!add) return base;
  if (!base) return add;
  return base + '\n\n' + add;
}
