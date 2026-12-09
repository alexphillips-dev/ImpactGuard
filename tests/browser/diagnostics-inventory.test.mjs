import assert from 'node:assert/strict';
import test from 'node:test';

import {projectInventoryDetail} from '../../internal/server/static/diagnostics-inventory.js';

function inventory(available = true) {
  return {available, graph: {}, storage_paths: {}, storage_devices: {}, workloads: {}, shares: {}, native_api: {}};
}

test('projects diagnostic inventory through closed fields, categories and ranges', () => {
  const input = inventory();
  input.graph.incoming_degree = JSON.parse('{"one": 2, "fixture-private": 5, "__proto__": 1}');
  input.graph.relations_by_confidence = {
    observed: {hosted_on: 2, 'fixture-private': 6},
    inferred: {mounts: -1, hosted_on: 1},
    'fixture-private': {mounts: 5},
  };
  input.storage_paths.file_checks = {complete: 1, stale: 'fixture-private', malformed: 1};
  input.storage_paths.missing_path_consumers = JSON.parse(`{
    "running_container": 2, "container_other_state": 1, "vm": 1, "stopped_container": 1,
    "saved_template_only": 3, "saved_template_unverified": 1, "no_workload_reference": "fixture-private",
    "/mnt/user/fixture-private": 2, "container:fixture-private": 1, "__proto__": 2
  }`);
  input.storage_paths.file_placements = {
    unique_on_pools: '2_to_4', unique_elsewhere: 'none', multiple: 'one', unverified: '5_to_16',
    pool_id: 'fixture-private',
  };
  input.workloads.vm_autostart = {enable: 1, disable: 1.25};
  input.shares.exclusive = {unknown: 1000001, yes: 1};
  input.native_api.disks = {disk_ok: 2, 'whatever': 5};
  input.native_api.raw_result = 'fixture-private';
  input.unknown = 'fixture-private';
  const result = projectInventoryDetail(input);
  assert.deepEqual(result, {
    ...inventory(),
    graph: {incoming_degree: {one: 2}, relations_by_confidence: {observed: {hosted_on: 2}, inferred: {hosted_on: 1}}},
    storage_paths: {
      missing_path_consumers: {running_container: 2, container_other_state: 1, vm: 1, stopped_container: 1,
        saved_template_only: 3, saved_template_unverified: 1},
      file_checks: {complete: 1, malformed: 1},
      file_placements: {unique_on_pools: '2_to_4', unique_elsewhere: 'none', multiple: 'one', unverified: '5_to_16'},
    },
    native_api: {disks: {disk_ok: 2}},
    shares: {exclusive: {yes: 1}},
    workloads: {vm_autostart: {enable: 1}},
  });
  assert.doesNotMatch(JSON.stringify(result), /fixture-private|pool_id|__proto__/);

  input.storage_paths.file_placements.unique_elsewhere = 'fixture-private';
  assert.equal(projectInventoryDetail(input).storage_paths.file_placements, undefined);
  input.available = false;
  assert.deepEqual(projectInventoryDetail(input), inventory(false));
  assert.equal(projectInventoryDetail({...inventory(), workloads: []}), undefined);
  assert.equal(projectInventoryDetail(undefined), undefined);
});
