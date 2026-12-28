import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// Patch 8 regression: dropdowns inside .ow-panel were see-through because the
// flat-panel rules in app.css overrode the popover background. Floating
// surfaces must keep the `menu` class and the flattening must exclude them.
const css = readFileSync(new URL('../src/app.css', import.meta.url), 'utf8');
const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

test('flat panel rules exclude floating surfaces', () => {
  assert.match(css, /\.ow-panel \.card:not\(\.menu\):not\(\.menu-pop\):not\(\.pop\)/);
  assert.match(css, /\.ow-panel \.panel:not\(\.menu\):not\(\.menu-pop\)/);
  assert.match(css, /\.card\.menu,[\s\S]*?background: var\(--pier-raised\)/);
});

// Patch 9 segment B regressions (source-level, same style as patch 8).
test('home All clear requires nothing outstanding and loaded counts', () => {
  const home = read('../src/views/Home.svelte');
  assert.match(home, /extrasReady && !extrasFailed && attentionCount === 0 && stoppedCount === 0 && updateCount === 0 && rollbacks\.length === 0/);
  assert.match(home, /notClearParts/);
  // a failed refresh keeps previous counts instead of resetting to zero
  assert.doesNotMatch(home, /catch \{\s*updateCount = 0/);
  assert.doesNotMatch(home, /catch \{\s*checks = \[\]/);
});

test('onboarding Decide later and Escape save nothing', () => {
  const ob = read('../src/views/ModeOnboarding.svelte');
  assert.match(ob, /Decide later/);
  assert.match(ob, /e\.key === 'Escape'/);
  const later = ob.slice(ob.indexOf('function decideLater'), ob.indexOf('function onKeydown'));
  assert.doesNotMatch(later, /savePreferences|choose\(/);
});

test('viewer editors: no Show value, read-only badge, live readonly', () => {
  assert.match(read('../src/lib/EnvEditor.svelte'), /secret && !readonly/);
  assert.match(read('../src/lib/ComposeEditor.svelte'), /ro-badge/);
  assert.match(read('../src/lib/CodeEditor.svelte'), /readOnlyComp\.reconfigure/);
});

test('stack overview empty attention is not a bare heading', () => {
  const ov = read('../src/views/StackOverview.svelte');
  assert.match(ov, /attentionVisible = \$derived\(editing \|\| hasProblems \|\| pendingImages\.length > 0\)/);
  assert.match(ov, /stack\.nothingNeedsAttention/);
});

test('dropdown components render a menu surface', () => {
  assert.match(read('../src/lib/Select.svelte'), /class="panel card menu menu-pop"/);
  assert.match(read('../src/lib/MultiSelect.svelte'), /class="panel card menu menu-pop"/);
  assert.match(read('../src/lib/QrLink.svelte'), /class="pop card menu"/);
});
