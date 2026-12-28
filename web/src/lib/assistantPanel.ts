// Pure helpers for the assistant panel (Patch 9), kept framework-free so
// node --test can cover them (web/scripts/assistant.test.mjs). The store owns
// the state; this only decides what the model picker may do and where
// "Back to the panel" goes.

export interface ModelPickerInfo {
  enabled: boolean;
  configured: boolean;
  admin: boolean;
}

export type ModelPickerBlock = '' | 'loading' | 'off' | 'notConfigured' | 'adminOnly';

/**
 * modelPickerBlock says why the model picker is disabled, '' when it can be
 * used. The API only lets an admin pick the model of a chat (pickModel in
 * internal/api/assistant_providers.go silently gives everyone else the
 * default, and the model list is only sent to admins), so a viewer gets a
 * visible but disabled picker with the reason instead of plain text.
 */
export function modelPickerBlock(info: ModelPickerInfo | null): ModelPickerBlock {
  if (!info) return 'loading';
  if (!info.enabled) return 'off';
  if (!info.configured) return 'notConfigured';
  if (!info.admin) return 'adminOnly';
  return '';
}

/** isAssistantHash reports whether a hash is the assistant page itself. */
export function isAssistantHash(hash: string): boolean {
  return hash.replace(/^#\/?/, '').split('?')[0] === 'assistant';
}

/**
 * panelReturnHash is where "Back to the panel" navigates: the last page the
 * user was on before the assistant page, so the panel opens over it. The
 * assistant page itself (or nothing remembered, e.g. a direct load of
 * #/assistant) falls back to the home page — never history.back(), which
 * landed on Settings when the user came from there.
 */
export function panelReturnHash(remembered: string): string {
  if (!remembered || isAssistantHash(remembered)) return '#/';
  return remembered.startsWith('#') ? remembered : '#' + remembered;
}
