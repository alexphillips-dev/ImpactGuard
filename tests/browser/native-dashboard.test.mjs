import assert from 'node:assert/strict';
import {readFile} from 'node:fs/promises';
import test from 'node:test';

const source = await readFile(new URL('../../integrations/unraid7/web/dashboard.js', import.meta.url), 'utf8');
const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
const runDashboard = new AsyncFunction('document', 'fetch', source);

function dashboardFixture() {
  const elements = Object.fromEntries(['summary', 'coverage', 'components', 'dependencies', 'review']
    .map(name => [`[data-ig-${name}]`, {hidden: true, textContent: ''}]));
  const tile = {dataset: {statusUrl: '/plugins/impactguard/api.php?route=status', fresh: 'Fresh',
    stale: 'Stale', unavailable: 'Unavailable'}, querySelector: selector => elements[selector]};
  return {document: {documentElement: {lang: 'en-US'}, querySelectorAll: () => [tile]},
    field: name => elements[`[data-ig-${name}]`]};
}

test('native dashboard loads only authenticated summary counts', async () => {
  const {document, field} = dashboardFixture();
  await runDashboard(document, async (url, options) => {
    assert.equal(url, '/plugins/impactguard/api.php?route=status');
    assert.equal(options.credentials, 'same-origin');
    return {ok: true, json: async () => ({capture_freshness: 'fresh', freshness: 'stale',
      node_count: 1025, edge_count: 1337, coverage: [{status: 'complete'}, {status: 'complete', stale: true},
        {status: 'partial', detail: 'private fixture path'}]})};
  });
  assert.equal(field('summary').textContent, 'Stale');
  assert.equal(field('components').textContent, '1,025');
  assert.equal(field('dependencies').textContent, '1,337');
  assert.equal(field('review').textContent, '2');
  assert.equal(field('coverage').hidden, false);
});

test('native dashboard handles expired auth and malformed snapshots', async () => {
  for (const response of [{ok: false}, {ok: true, json: async () => ({capture_freshness: 'fresh', node_count: '<script>'})}]) {
    const {document, field} = dashboardFixture();
    await runDashboard(document, async () => response);
    assert.equal(field('summary').textContent, 'Unavailable');
    assert.equal(field('coverage').hidden, true);
  }
});
