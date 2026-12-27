// Pure helpers for assistant chat history (Patch 7), kept framework-free so
// node --test can cover them (web/scripts/assistant.test.mjs). The store owns
// the reactive state; these only shape data.

export interface TranscriptMessage {
  role: 'user' | 'assistant';
  text: string;
}

/** The chat items the transcript reads; other kinds never reach the server. */
export type TranscriptItem =
  | { kind: 'user'; text: string }
  | { kind: 'assistant'; text: string }
  | { kind: string; text?: string };

/**
 * transcriptOf is what gets saved: user and assistant text only (no
 * attachments, thinking, tool results or cards). Consecutive same-role items
 * merge the way the model history does, and empty answers drop out.
 */
export function transcriptOf(items: readonly TranscriptItem[]): TranscriptMessage[] {
  const out: TranscriptMessage[] = [];
  for (const it of items) {
    if (it.kind !== 'user' && it.kind !== 'assistant') continue;
    const text = (it.text ?? '').trim();
    if (!text) continue;
    const role = it.kind;
    const last = out[out.length - 1];
    if (last?.role === role) last.text += '\n\n' + text;
    else out.push({ role, text });
  }
  return out;
}

export interface HistoryEntry {
  id: number;
  title: string;
  stack?: string;
  updated: string;
}

/** filterChats is the history search: title and stack, case-insensitive. */
export function filterChats<T extends HistoryEntry>(chats: readonly T[], query: string): T[] {
  const q = query.trim().toLowerCase();
  if (!q) return [...chats];
  return chats.filter((c) => c.title.toLowerCase().includes(q) || (c.stack ?? '').toLowerCase().includes(q));
}

/** chatDay groups a history timestamp for the list: today / yesterday / date. */
export function chatDay(iso: string, now: Date = new Date()): 'today' | 'yesterday' | string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const day = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const diff = Math.round((day(now) - day(d)) / 86_400_000);
  if (diff === 0) return 'today';
  if (diff === 1) return 'yesterday';
  return d.toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: d.getFullYear() === now.getFullYear() ? undefined : 'numeric' });
}
