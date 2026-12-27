// i18n layer (patch 1): English ships today; the layer is ready for more
// locales without touching components.
//
// How it works:
// - Messages live in flat catalogs next to this file (en.ts is the source of
//   truth; its keys define the MessageKey type, so t() typos fail typecheck).
// - t('nav.home') renders in the active locale, falling back per key to
//   English, then to the key itself. Templates use {name} placeholders;
//   plural messages are { one, other, ... } objects picked with
//   Intl.PluralRules from a numeric `count` param (see core.ts).
// - The active locale is reactive ($state): templates and $derived values
//   that call t() re-render when setLocale() switches it. It persists in
//   localStorage ('moorage-locale') and mirrors into <html lang>.
//
// Converting a page: import { t } from '../lib/i18n/index.svelte', add its
// strings to en.ts under a new namespace (e.g. 'logs.*'), and replace the
// literals with t('logs.key', { ... }). Server/user data (names, log lines,
// API error text) is never translated.
//
// Adding a language: create e.g. cs.ts exporting
// `export const cs: Partial<Record<MessageKey, Message>> = { ... }`
// (untranslated keys fall back to English), register it below with
// registerLocale('cs', cs), and offer it in a language picker calling
// setLocale('cs'). No component changes needed.
import { createTranslator, type Catalog, type Message, type MessageParams } from './core';
import { en, type MessageKey } from './en';

export type { MessageKey } from './en';
export type { Message, MessageParams } from './core';

export const DEFAULT_LOCALE = 'en';
const STORAGE_KEY = 'moorage-locale';

const catalogs: Record<string, Catalog> = { en };
const translate = createTranslator(catalogs, DEFAULT_LOCALE);

let saved = DEFAULT_LOCALE;
try {
  const v = localStorage.getItem(STORAGE_KEY);
  if (v && v in catalogs) saved = v;
} catch {
  /* storage unavailable (private mode): English */
}

const state = $state({ locale: saved });

function applyLang(locale: string) {
  if (typeof document !== 'undefined') document.documentElement.lang = locale;
}
applyLang(state.locale);

/** The active locale code ('en' until another catalog is registered). */
export function locale(): string {
  return state.locale;
}

/** Locale codes with a registered catalog, for a future language picker. */
export function availableLocales(): string[] {
  return Object.keys(catalogs);
}

/** Registers (or replaces) a catalog; see the header for adding a language. */
export function registerLocale(code: string, catalog: Partial<Record<MessageKey, Message>>): void {
  catalogs[code] = catalog as Catalog;
}

/** Switches the UI language; unknown codes are ignored. */
export function setLocale(code: string): void {
  if (!(code in catalogs)) return;
  state.locale = code;
  applyLang(code);
  try {
    localStorage.setItem(STORAGE_KEY, code);
  } catch {
    /* ignore */
  }
}

/** Translates a key in the active locale. Reactive: safe in templates/$derived. */
export function t(key: MessageKey, params: MessageParams = {}): string {
  return translate(state.locale, key, params);
}
