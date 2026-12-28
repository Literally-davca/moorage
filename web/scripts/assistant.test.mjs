// Assistant history helpers (Patch 7): what of a chat is saved on the server,
// the history search and its day grouping. Pure module, node --test.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { transcriptOf, filterChats, chatDay } from '../src/lib/assistantHistory.ts';
import { modelPickerBlock, isAssistantHash, panelReturnHash } from '../src/lib/assistantPanel.ts';

test('transcriptOf keeps user/assistant text only and merges same-role runs', () => {
  const items = [
    { kind: 'user', text: 'Why is beszel down?' },
    { kind: 'note', text: 'fallback took over' },
    { kind: 'assistant', text: 'OOM-killed.' },
    { kind: 'action', text: undefined },
    { kind: 'assistant', text: 'Raise the limit.' },
    { kind: 'memory', text: 'beszel needs 1 GB' },
    { kind: 'error', text: 'provider busy' },
    { kind: 'user', text: '  Do it.  ' },
    { kind: 'assistant', text: '   ' },
  ];
  assert.deepEqual(transcriptOf(items), [
    { role: 'user', text: 'Why is beszel down?' },
    { role: 'assistant', text: 'OOM-killed.\n\nRaise the limit.' },
    { role: 'user', text: 'Do it.' },
  ]);
  assert.deepEqual(transcriptOf([]), []);
});

test('filterChats searches title and stack, case-insensitively', () => {
  const chats = [
    { id: 1, title: 'Why is Beszel down?', stack: 'beszel', updated: '' },
    { id: 2, title: 'Disk space', stack: 'immich', updated: '' },
    { id: 3, title: 'Links', updated: '' },
  ];
  assert.deepEqual(filterChats(chats, '').map((c) => c.id), [1, 2, 3]);
  assert.deepEqual(filterChats(chats, 'BESZEL').map((c) => c.id), [1]);
  assert.deepEqual(filterChats(chats, 'immich').map((c) => c.id), [2]);
  assert.deepEqual(filterChats(chats, 'nope'), []);
});

test('chatDay groups today, yesterday and older dates', () => {
  const now = new Date(2026, 11, 27, 20, 30);
  assert.equal(chatDay(new Date(2026, 11, 27, 9, 0).toISOString(), now), 'today');
  assert.equal(chatDay(new Date(2026, 11, 26, 23, 59).toISOString(), now), 'yesterday');
  assert.match(chatDay(new Date(2026, 11, 20).toISOString(), now), /20/);
  assert.equal(chatDay('not a date', now), '');
});

// Patch 9: the model picker is always visible; only an admin may change the
// model (the API ignores a viewer's pick), everyone else gets the reason.
test('modelPickerBlock: admin can pick, viewer/off/unconfigured/loading cannot', () => {
  assert.equal(modelPickerBlock({ enabled: true, configured: true, admin: true }), '');
  assert.equal(modelPickerBlock({ enabled: true, configured: true, admin: false }), 'adminOnly');
  assert.equal(modelPickerBlock({ enabled: false, configured: true, admin: true }), 'off');
  assert.equal(modelPickerBlock({ enabled: true, configured: false, admin: true }), 'notConfigured');
  assert.equal(modelPickerBlock(null), 'loading');
});

// Patch 9: "Back to the panel" returns to the page before the assistant
// page, never to the assistant page itself or an empty history entry.
test('panelReturnHash falls back home and keeps the remembered page', () => {
  assert.equal(panelReturnHash('#/settings/addon/assistant'), '#/settings/addon/assistant');
  assert.equal(panelReturnHash('#/h/local/stacks/immich'), '#/h/local/stacks/immich');
  assert.equal(panelReturnHash('#/assistant'), '#/');
  assert.equal(panelReturnHash(''), '#/');
  assert.equal(isAssistantHash('#/assistant?x=1'), true);
  assert.equal(isAssistantHash('#/settings/addon/assistant'), false);
});
