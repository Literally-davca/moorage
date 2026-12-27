// i18n core: pure, framework-free message lookup. Kept separate from the Svelte
// wrapper (index.svelte.ts) so it can be unit-tested with plain `node --test`
// (web/scripts/i18n.test.mjs) and reused outside components.
//
// A catalog maps a flat dot key ("nav.home") to either a template string with
// {name} placeholders, or a plural object keyed by Intl plural category
// ({ one: "{count} stack", other: "{count} stacks" }). English is the source
// catalog and the fallback for every other locale: a key missing from the
// active locale renders in English, and a key missing everywhere renders as
// the key itself so the gap is visible instead of blank.

export type MessageParams = Record<string, string | number>;
export type PluralMessage = Partial<Record<Intl.LDMLPluralRule, string>> & { other: string };
export type Message = string | PluralMessage;
export type Catalog = Record<string, Message>;

/** Replaces {name} placeholders; an unknown placeholder stays as-is. */
export function formatMessage(template: string, params: MessageParams = {}): string {
  return template.replace(/\{(\w+)\}/g, (whole, name: string) =>
    name in params ? String(params[name]) : whole,
  );
}

/** Picks the plural form for `count` in `locale`, falling back to `other`. */
export function pluralForm(message: PluralMessage, locale: string, count: number): string {
  let category: Intl.LDMLPluralRule = 'other';
  try {
    category = new Intl.PluralRules(locale).select(count);
  } catch {
    /* unknown locale tag: the `other` form is the safe default */
  }
  return message[category] ?? message.other;
}

/**
 * Builds a translator over a set of catalogs. `t(locale, key, params)` looks
 * the key up in `locale`, then in `fallbackLocale`, then returns the key.
 * Plural messages need a numeric `count` param; without one they use `other`.
 */
export function createTranslator(catalogs: Record<string, Catalog>, fallbackLocale = 'en') {
  return function translate(locale: string, key: string, params: MessageParams = {}): string {
    const message = catalogs[locale]?.[key] ?? catalogs[fallbackLocale]?.[key];
    if (message === undefined) return key;
    const template =
      typeof message === 'string'
        ? message
        : pluralForm(message, locale, typeof params.count === 'number' ? params.count : 0);
    return formatMessage(template, params);
  };
}
