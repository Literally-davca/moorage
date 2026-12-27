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

test('dropdown components render a menu surface', () => {
  assert.match(read('../src/lib/Select.svelte'), /class="panel card menu menu-pop"/);
  assert.match(read('../src/lib/MultiSelect.svelte'), /class="panel card menu menu-pop"/);
  assert.match(read('../src/lib/QrLink.svelte'), /class="pop card menu"/);
});
