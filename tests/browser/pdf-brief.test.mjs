import assert from 'node:assert/strict';
import test from 'node:test';
import {impactPDFBrief, plannerPDFBrief} from '../../internal/server/static/pdf-brief.js';

const names = new Map([['pool:private-pool', 'Pool 1'], ['container:private-container', 'Container 1'],
  ['path:/mnt/private-appdata', 'Storage path 1']]);
const report = {
  selected: {id: 'pool:private-pool', name: 'private-pool'}, coverage_state: 'partial',
  findings: [{severity: 'blocker', check_status: 'observed', manual_action: 'Restore /mnt/private-appdata'}],
  assessment: {assumption: 'Private note'},
};

function briefOptions() {
  const pool = 'pool:private-pool';
  const container = 'container:private-container';
  const path = 'path:/mnt/private-appdata';
  const first = {position: 0, entry: {node: pool, action: 'Take pool offline', status: 'applied'},
    rows: new Map([[pool, 'unavailable'], [container, 'uncertain'], [path, 'partial']])};
  const reviewed = {position: 1, entry: {node: container, action: 'Start container', status: 'blocked',
    blockers: [{id: pool, reason: 'prerequisite_unavailable'}]}, rows: first.rows};
  const alternate = {position: 0, entry: {node: container, action: 'Stop container', status: 'applied'},
    rows: new Map([[container, 'unavailable'], [path, 'keeps_access']])};
  const alias = id => names.get(id);
  return {
    preview: {report, timeline: [first.entry, reviewed.entry], storage_verification: [{files_on_pool: 3}, {files_on_pool: 0}]},
    reviewed, timeline: [first, reviewed], comparison: {timelines: [[first, reviewed], [alternate]], views: [reviewed, alternate]},
    alias, labelAction: entry => `${entry.action} · ${alias(entry.node)}`, labelStatus: status => status,
    labelOutcome: state => state ?? 'No recorded impact', labelBlocker: blocker => `${alias(blocker.id)} · Required component unavailable`,
  };
}

test('impact brief scopes counts to filters and summarizes preflight without raw fields', () => {
  const detailed = {...report, observed_count: 10, inferred_count: 5, details_limited: true, impacts: [
    {kind: 'container', classification: 'observed', name: 'private-container'},
    {kind: 'storage_path', classification: 'inferred', name: '/mnt/private-appdata'},
  ]};
  const complete = impactPDFBrief(detailed).blocks[0].rows;
  assert.deepEqual(complete.slice(0, 3).map(([, value]) => value), ['15', '10', '5']);
  const filtered = impactPDFBrief(detailed, kind => kind === 'storage_path');
  assert.deepEqual(filtered.blocks[0].rows.slice(0, 3).map(([, value]) => value), ['1', '1', '0']);
  assert.match(JSON.stringify(filtered), /1 observed preflight blocker/);
  assert.doesNotMatch(JSON.stringify(filtered), /private/);
  assert.equal(impactPDFBrief(undefined), undefined);
});

test('planner brief reports the first disruption, reviewed step, file proof, blockers and paired outcomes', () => {
  const brief = plannerPDFBrief(briefOptions());
  const rows = brief.blocks[0].rows;
  assert.deepEqual(rows[0], ['First disruption', 'Step 1 · Take pool offline · Pool 1']);
  assert.match(rows[1][1], /Step 2 · Start container · Container 1 · blocked/);
  assert.match(rows[2][1], /2 potentially affected components/);
  assert.match(rows[3][1], /1 path with verified file impact/);
  assert.match(rows[4][1], /1 blocker at this step/);
  assert.match(brief.blocks[1].text, /Pool 1 · Required component unavailable/);
  const [steps, outcomes] = brief.sections;
  assert.match(steps.blocks[1].rows[0][2], /1 component with verified access retained/);
  assert.equal(steps.blocks[1].rows[1][2], 'No additional step');
  assert.equal(outcomes.blocks[0].text, 'Plan A · Step 2 / Plan B · Step 1');
  assert.deepEqual(outcomes.blocks[1].rows, [
    ['Container 1', 'uncertain', 'unavailable'], ['Pool 1', 'unavailable', 'No recorded impact'],
    ['Storage path 1', 'partial', 'keeps_access'],
  ]);
  assert.doesNotMatch(JSON.stringify(brief), /private/);
});

test('pending evidence and an unrequested comparison remain explicitly unverified', () => {
  const options = briefOptions();
  const brief = plannerPDFBrief({...options, comparison: undefined, evidencePending: true});
  assert.deepEqual(brief.sections, []);
  assert.match(JSON.stringify(brief), /Storage evidence needs rechecking/);
  assert.doesNotMatch(JSON.stringify(brief), /1 path with verified file impact/);
  assert.equal(plannerPDFBrief({...options, preview: undefined}), undefined);
});
