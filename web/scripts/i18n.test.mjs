// i18n core tests. The frontend has no test runner dependency; Node >= 22
// strips types natively, so `node --test` can import the .ts sources directly.
// Run via `npm test` (also wired into scripts/dev/check.sh).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createTranslator, formatMessage, pluralForm } from '../src/lib/i18n/core.ts';
import { en } from '../src/lib/i18n/en.ts';

test('formatMessage replaces known placeholders, keeps unknown ones', () => {
  assert.equal(formatMessage('Hi {name}, {count} new', { name: 'Ada', count: 3 }), 'Hi Ada, 3 new');
  assert.equal(formatMessage('Hi {name}'), 'Hi {name}');
  assert.equal(formatMessage('No placeholders'), 'No placeholders');
});

test('pluralForm picks the Intl category and falls back to other', () => {
  const msg = { one: '{count} stack', other: '{count} stacks' };
  assert.equal(pluralForm(msg, 'en', 1), '{count} stack');
  assert.equal(pluralForm(msg, 'en', 0), '{count} stacks');
  assert.equal(pluralForm(msg, 'en', 5), '{count} stacks');
  // Czech has one/few/other; a catalog without `few` falls back to `other`.
  assert.equal(pluralForm(msg, 'cs', 3), '{count} stacks');
  assert.equal(pluralForm({ few: '{count} stacky', other: '{count} stacků' }, 'cs', 3), '{count} stacky');
  // Unknown locale: root plural rules still answer, never throw.
  assert.ok(['{count} stack', '{count} stacks'].includes(pluralForm(msg, 'xx', 1)));
});

test('translator: active locale, English fallback, then the key itself', () => {
  const t = createTranslator({ en, cs: { 'nav.home': 'Domů' } });
  assert.equal(t('cs', 'nav.home'), 'Domů');
  assert.equal(t('cs', 'nav.logs'), 'Logs'); // untranslated key falls back to en
  assert.equal(t('de', 'nav.home'), 'Home'); // unregistered locale falls back to en
  assert.equal(t('en', 'no.such.key'), 'no.such.key'); // gap stays visible
});

test('translator: interpolation and plurals through the real catalog', () => {
  const t = createTranslator({ en });
  assert.equal(t('en', 'shell.stackCount', { count: 1 }), '1 stack');
  assert.equal(t('en', 'shell.stackCount', { count: 12 }), '12 stacks');
  assert.equal(t('en', 'shell.needAttention', { count: 1 }), '1 needs attention');
  assert.equal(t('en', 'nav.accountTitle', { username: 'ada' }), 'ada – account, theme, sign out');
  assert.equal(t('en', 'shell.updateAvailable', { version: 'v1.2.3' }), 'Moorage v1.2.3 is available.');
  assert.equal(t('en', 'home.updatePill', { count: 1 }), '1 update');
  assert.equal(t('en', 'home.updatePill', { count: 3 }), '3 updates');
  assert.equal(t('en', 'home.svcWithoutLink', { count: 2 }), '2 services without a link');
  assert.equal(t('en', 'home.upOfTotal', { up: 9, total: 12 }), '9/12 up');
});

test('catalog hygiene: keys are namespaced, templates well-formed', () => {
  for (const [key, message] of Object.entries(en)) {
    assert.match(key, /^[a-z]+\.[a-zA-Z]+$/, `key ${key} is not namespaced camelCase`);
    const templates = typeof message === 'string' ? [message] : Object.values(message);
    if (typeof message !== 'string') assert.ok(message.other, `${key} plural needs an other form`);
    for (const tpl of templates) {
      assert.ok(tpl.length > 0, `${key} is empty`);
      // every { must close, every } must open
      assert.equal(tpl.replace(/\{\w+\}/g, '').includes('{'), false, `${key}: unclosed placeholder`);
      assert.equal(tpl.replace(/\{\w+\}/g, '').includes('}'), false, `${key}: stray closing brace`);
    }
  }
});

test('translator: stack detail keys interpolate and pluralize', () => {
  const t = createTranslator({ en });
  assert.equal(t('en', 'stack.running', { running: 2, total: 2 }), '2/2 running');
  assert.equal(t('en', 'stack.confirmRestartTitle', { name: 'beszel' }), 'Restart beszel?');
  assert.equal(t('en', 'stack.problems', { count: 1 }), '1 problem');
  assert.equal(t('en', 'stack.problems', { count: 3 }), '3 problems');
  assert.equal(t('en', 'stack.tabDependencies'), 'Dependencies');
  assert.equal(t('en', 'stack.ramLimit', { used: '64 MB', limit: '512 MB' }), 'RAM 64 MB / 512 MB');
});
