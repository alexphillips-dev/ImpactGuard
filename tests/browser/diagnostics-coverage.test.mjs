import assert from 'node:assert/strict';
import {test} from 'node:test';
import {snapshotFacts} from '../../internal/server/static/explorer.js';
import {renderCoverage} from '../../internal/server/static/presentation.js';

const docker = {source: 'docker', status: 'complete'};
const disabledVMs = {source: 'libvirt', status: 'unavailable', reason: 'vm_manager_disabled'};
const capturedAt = '2026-12-09T15:00:00Z';

function render(t, coverage, extra) {
  function createElement() {
    return {
      children: [], dataset: {}, textContent: '',
      append(...nodes) { this.children.push(...nodes); },
      replaceChildren() { this.children = []; },
    };
  }
  const saved = globalThis.document;
  globalThis.document = {createElement};
  t.after(() => { globalThis.document = saved; });
  const view = {freshness: createElement(), coverageList: createElement(), coverageStatus: createElement()};
  const facts = snapshotFacts({origin: 'unraid', collected_at: capturedAt, coverage}, null, Date.parse(capturedAt));
  renderCoverage(view, {...facts, ...extra});
  return {view, facts, badge: view.coverageList.children[1].children[0].children[1]};
}

test('inventory distinguishes disabled VM Manager without certifying VM evidence', t => {
  const {view, facts, badge} = render(t, [docker, disabledVMs]);
  assert.equal(facts.coverageState, 'partial');
  assert.equal(facts.coverage[1].status, 'unavailable');
  assert.equal(badge.dataset.state, 'disabled');
  assert.equal(badge.textContent, 'Disabled');
  assert.match(view.freshness.textContent, /Complete coverage for enabled sources/);
  assert.match(view.coverageStatus.textContent, /VM Manager is disabled\. Stored VM definitions could not be checked\./);
  assert.doesNotMatch(view.coverageStatus.textContent, /Inventory coverage is incomplete/);
});

test('disabled VM Manager preserves the retained evidence label and other coverage warnings', t => {
  const older = {...disabledVMs, status: 'partial', stale: true, observed_at: '2026-12-08T15:00:00Z'};
  const {view, badge} = render(t, [docker, older, {source: 'unraid-storage', status: 'partial'}]);
  assert.equal(badge.dataset.state, 'disabled');
  const row = view.coverageList.children[1];
  assert.equal(row.children[1].textContent, 'retained stale data');
  assert.match(row.children[2].textContent, /Stored VM definitions could not be checked/);
  assert.match(row.children[3].textContent, /Last observed/);
  assert.match(view.freshness.textContent, /Partial coverage/);
  assert.match(view.coverageStatus.textContent, /Inventory coverage is incomplete/);
});

test('an unreachable collector and a mixed diagnostic row remain coverage errors', async t => {
  const cases = [
    {...disabledVMs, reason: 'vm_service_unreachable'},
    {...disabledVMs, reason_counts: {vm_manager_disabled: 1, not_reported: 1}},
  ];
  for (const row of cases) {
    await t.test(row.reason, subtest => {
      const {view, badge} = render(subtest, [docker, row]);
      assert.equal(badge.dataset.state, 'unavailable');
      assert.match(view.freshness.textContent, /Partial coverage/);
      assert.doesNotMatch(view.coverageStatus.textContent, /VM Manager is disabled/);
    });
  }
});
