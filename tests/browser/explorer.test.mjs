import assert from 'node:assert/strict';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {access, mkdtemp, readFile, rm, writeFile} from 'node:fs/promises';
import {createServer} from 'node:http';
import {tmpdir} from 'node:os';
import {dirname, join, resolve} from 'node:path';
import {setTimeout as delay} from 'node:timers/promises';
import {test} from 'node:test';
import './map-filter.test.mjs';
import './resource-identity.test.mjs';
import './pdf-format.test.mjs';
import './pdf-layout.test.mjs';
import './pdf-brief.test.mjs';
import './pdf-graph.test.mjs';
import './pdf-privacy.test.mjs';
import {componentEvidenceFacts} from '../../internal/server/static/map-evidence-facts.js';

test('verified path badge respects effective storage freshness', () => {
  const node = {kind: 'storage_path', attributes: {storage_resolution: 'verified'}};
  assert.ok(componentEvidenceFacts(node).badges.includes('Physically verified'));
  const stale = componentEvidenceFacts(node, [], true).badges;
  assert.ok(stale.includes('Physical backing unknown'));
  assert.ok(!stale.includes('Physically verified'));
});

const assets = new URL('../../internal/server/static/', import.meta.url);
const paths = [
  process.env.CHROME_PATH,
  process.env.PROGRAMFILES && join(process.env.PROGRAMFILES, 'Google', 'Chrome', 'Application', 'chrome.exe'),
  process.env['PROGRAMFILES(X86)'] && join(process.env['PROGRAMFILES(X86)'], 'Microsoft', 'Edge', 'Application', 'msedge.exe'),
  '/usr/bin/google-chrome', '/usr/bin/chromium', '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
].filter(Boolean);

async function until(probe, text, timeout = 7000) {
  const deadline = Date.now() + timeout;
  let failure;
  while (Date.now() < deadline) {
    try {
      const result = await probe();
      if (result) return result;
    } catch (error) {
      failure = error;
    }
    await delay(60);
  }
  throw new Error(text, {cause: failure});
}

async function launchBrowser(t) {
  let executable;
  for (const path of paths) {
    try {
      await access(path);
      executable = path;
      break;
    } catch {}
  }
  assert.ok(executable, 'Install Chromium or set CHROME_PATH to its executable.');
  const profile = await mkdtemp(join(tmpdir(), 'impactguard-browser-'));
  assert.equal(dirname(resolve(profile)), resolve(tmpdir()));
  const browser = spawn(executable, [
    '--headless=new', '--remote-debugging-port=0', `--user-data-dir=${profile}`,
    '--no-first-run', '--no-default-browser-check', '--disable-default-apps',
    '--disable-background-networking', '--disable-component-update', '--disable-sync',
    ...(process.platform === 'linux' ? ['--disable-dev-shm-usage'] : []),
  ], {stdio: ['ignore', 'ignore', 'pipe'], windowsHide: true});
  let browserError;
  let browserStderr = '';
  browser.stderr.setEncoding('utf8').on('data', data => { browserStderr = (browserStderr + data).slice(-4000); });
  const exited = once(browser, 'exit').catch(error => { browserError = error; });
  let socket;
  const pending = new Map();
  const runtimeErrors = [];
  let nextID = 0;
  function cdp(method, params) {
    const id = ++nextID;
    return new Promise((success, failure) => {
      pending.set(id, {success, failure});
      socket.send(JSON.stringify({id, method, params}));
    });
  }
  t.after(async () => {
    if (socket?.readyState === WebSocket.OPEN) {
      socket.send(JSON.stringify({id: ++nextID, method: 'Browser.close'}));
      socket.close();
    } else if (browser.exitCode === null) {
      browser.kill();
    }
    await Promise.race([exited, delay(3000).then(() => browser.kill())]).catch(() => {});
    await rm(profile, {recursive: true, force: true, maxRetries: 4, retryDelay: 100});
  });

  const devtools = await until(async () => {
    const data = await readFile(join(profile, 'DevToolsActivePort'), 'utf8');
    const targets = await fetch(`http://127.0.0.1:${data.split('\n')[0]}/json/list`).then(response => response.json());
    return targets.find(target => target.type === 'page')?.webSocketDebuggerUrl;
  }, 'Chromium DevTools endpoint never became ready', 15_000).catch(error => {
    throw new Error(`${error.message}. Browser output: ${browserStderr.trim() || '(empty)'}`, {cause: browserError ?? error});
  });
  socket = new WebSocket(devtools);
  await once(socket, 'open');
  socket.addEventListener('message', ({data}) => {
    const {id, result, error, method, params} = JSON.parse(data);
    if (method === 'Runtime.exceptionThrown') {
      const detail = params.exceptionDetails;
      runtimeErrors.push(detail.exception?.description ?? detail.text);
      return;
    }
    const listener = pending.get(id);
    if (!listener) return;
    pending.delete(id);
    if (error) listener.failure(new Error(error.message));
    else listener.success(result);
  });
  await cdp('Runtime.enable', {});

  async function evaluate(expression) {
    const result = await cdp('Runtime.evaluate', {expression, awaitPromise: true, returnByValue: true});
    if (result.exceptionDetails) throw new Error(result.exceptionDetails.exception?.description ?? result.exceptionDetails.text);
    return result.result.value;
  }
  const userAgent = await evaluate('navigator.userAgent');
  await cdp('Emulation.setUserAgentOverride', {userAgent, acceptLanguage: 'en-US'});
  return {cdp, evaluate, runtimeErrors};
}

const capture = '2026-12-07T19:20:00Z';
const hostileName = '<img src=x><b>Literal service name</b>';
const privateEvidence = 'Fixture-private example at host.internal.example and /mnt/user/secret';
const first = {id: 'pool:cache_apps', kind: 'pool', name: 'Cache apps'};
const second = {id: 'container:db', kind: 'container', name: hostileName};
const edge = {from: second.id, to: first.id, relation: 'mounts', confidence: 'observed',
  evidence: [{source: 'test collector', detail: '<svg>literal evidence</svg>', observed_at: capture}]};
const storageLimit = {source: 'storage-path-resolution', status: 'partial', reason: 'mountinfo_line_too_long'};
const coverage = [{source: 'Docker', status: 'complete'}, storageLimit,
  {source: 'libvirt', status: 'unavailable', reason: 'vm_manager_disabled'},
  {source: 'libvirt-dependencies', status: 'partial', stale: true}];
const initialGraph = {schema_version: '1.0', origin: 'fixture', collected_at: capture, nodes: [first, second], edges: [edge], coverage};
const diagnosticsSecret = 'PRIVATE_DIAGNOSTIC_SENTINEL';
const diagnosticFixtureDir = process.env.IMPACTGUARD_DIAGNOSTICS_FIXTURES;
const diagnosticSummary = {
  schema_version: '2.0', kind: 'impactguard-diagnostics', sanitized: true, unexpected: diagnosticsSecret,
  environment: {mode: 'unraid', plugin_version: '2026.12.07.01', unraid_version: '7.4.1', go_version: 'go1.26.8',
    os: 'linux', architecture: 'amd64', hostname: diagnosticsSecret},
  snapshot: {state: 'available', freshness: 'stale', capture_freshness: 'fresh', coverage_state: 'partial', age: 'under_1m', size: 'under_64kib', warning_count: 2,
    snapshot_id: 'c'.repeat(64), collected_at: capture, warning_types: {virtual_share_backing: 1, [diagnosticsSecret]: 7}},
  coverage: [
    {source: 'docker', status: 'partial', stale: true, age: '1h_to_1d', count: 3, reason: 'multiple', detail: diagnosticsSecret,
      reason_counts: {mountinfo_partial: 1, storage_path_limit: 1, not_reported: 1, [diagnosticsSecret]: 6},
      source_findings: {retained_last_complete: 1, [diagnosticsSecret]: 5}},
    {source: diagnosticsSecret, status: diagnosticsSecret, age: capture, count: 1, reason: diagnosticsSecret},
    {source: 'libvirt', status: 'unavailable', age: '1h_to_1d', count: 1, reason: 'vm_manager_disabled'},
    {source: 'storage-path-resolution', status: 'partial', age: '1h_to_1d', count: 1, reason: 'mountinfo_line_too_long'},
  ],
  inventory: {
    node_count: 2, edge_count: 1, resource_kinds: {container: 1, pool: 1, [diagnosticsSecret]: 2},
    relations: {mounts: 1}, confidence: {observed: 1}, evidence_sources: {storage_virtual_share: 1, operator_dependencies: 1, [diagnosticsSecret]: 1},
    evidence_age: {unknown: 1}, quality: {duplicate_name_groups: 1, [diagnosticsSecret]: 1},
    docker_state: {running: 1}, filesystems: {zfs: 1}, mount_type: {bind: 1},
    storage_resolution: {verified: 1, virtual_share: 2, missing: 1, unresolved: 3},
    storage_possible_backing: 1,
    storage_multiple_backing: 1,
    docker_template_status: {different: 1, [diagnosticsSecret]: 1},
    storage_mount_kind: {smb: 2, [diagnosticsSecret]: 1},
    storage_unresolved_reasons: {outside_managed_storage: 2, mount_scope_uncertain: 1, mount_not_found: diagnosticsSecret, [diagnosticsSecret]: 7},
    network_attachments: {none: 1}, vm_state: {},
  },
  inventory_detail: {
    available: true, graph: {incoming_degree: {one: 3, [diagnosticsSecret]: 2}},
    storage_paths: {share_backing_reasons: {multiple_locations: 2, [diagnosticsSecret]: 4},
      file_checks: {complete: 1, stale: 3, [diagnosticsSecret]: 8}},
    storage_devices: {pool_health: {healthy: 2, degraded: 1, [diagnosticsSecret]: 9}},
    workloads: {}, shares: {}, native_api: {}, raw_inventory: diagnosticsSecret,
  },
  discovery: {runtime_state: 'ready', journal_state: 'available', attempts: [
    {age: '1h_to_1d', duration: '100ms_to_1s', outcome: 'partial', history_outcome: 'saved', error: diagnosticsSecret,
      scope: {trigger: 'watcher', docker: 'targeted', libvirt: 'reuse_if_current', storage: 'deferred',
        docker_targets: 4, libvirt_targets: 0, event_kinds: ['docker', 'mover', diagnosticsSecret], target_ids: [diagnosticsSecret]},
      sources: [{source: 'docker', duration: 'under_100ms', outcome: 'partial', mode: 'targeted', retained: true,
        reason: {text: diagnosticsSecret}, stderr: diagnosticsSecret},
        {source: 'libvirt', duration: '5s_to_15s', outcome: 'timed_out', reason: 'vm_discovery_timeout'},
        {source: 'unraid-storage', duration: 'under_100ms', outcome: 'partial', reason: 'multiple'},
        {source: 'docker-templates', duration: 'under_100ms', outcome: 'complete', name: diagnosticsSecret}]},
    {age: '1h_to_1d', duration: 'under_100ms', outcome: 'succeeded', history_outcome: 'saved',
      sources: [{source: 'libvirt', duration: 'under_100ms', outcome: 'complete', reason: 'vm_no_domains'}]},
  ]},
  history: {state: 'available', snapshots: 3, unavailable: 0, path: '/private/snapshots'},
  runtime_detail: {
    watcher: {state: 'active', record_state: 'available', heartbeat_age: 'under_1m', last_change_age: '1m_to_15m',
      mover_state: 'active', mover_phase: 'tracking', storage_pending: true, refreshing: false,
      event_kinds: ['mover', 'configuration', diagnosticsSecret], pid: 41225, mount_digest: diagnosticsSecret},
    files: {capture_lock_file: 'available', watcher_lock_file: 'available', source_generation_file: 'available',
      rate_limit_file: 'available', last_accepted_capture_age: 'under_1m', rate_limited: true, path: diagnosticsSecret},
  },
};

function json(response, data, status = 200, headers = {}) {
  response.writeHead(status, {'Content-Type': 'application/json', ...headers});
  response.end(JSON.stringify(data));
}

const browserAssets = new Set([
  '/app.js', '/explorer.js', '/presentation.js', '/diagnostics.js', '/map.js', '/map-model.js', '/map-viewport.js', '/map-evidence-facts.js',
  '/resource-identity.js', '/map-legend.js',
  '/comparison.js', '/backend-text.js', '/i18n.js', '/result-filters.js', '/planner.js', '/planner-timeline.css', '/styles.css', '/impactguard.png',
  '/native-activity.js', '/aurora-heading.js', '/workspace-pdf.js', '/pdf-content.js', '/pdf-diagram.js', '/pdf-format.js',
  '/pdf-brief.js', '/pdf-graph.js', '/pdf-privacy.js',
  '/diagnostics-browser.js', '/diagnostics-inventory.js', '/diagnostics-runtime.js',
  '/storage-coverage-details.js', '/docker-template-issues.js', '/history.css', '/findings.js', '/findings.css',
]);
const nativeShieldPath = '/plugins/impactguard/images/impactguard.png';
const localeManifest = JSON.parse(await readFile(new URL('locales/manifest.json', assets), 'utf8'));
const localeAssets = new Set(['/locales/manifest.json',
  ...Object.values(localeManifest).map(({tag}) => `/locales/${tag}.json`)]);

async function serveBrowserAsset(pathname, response) {
  if (pathname === nativeShieldPath) pathname = '/impactguard.png';
  const isLocale = localeAssets.has(pathname);
  if (!isLocale && !browserAssets.has(pathname)) return false;
  const body = await readFile(new URL(pathname.slice(1), assets));
  const contentType = {
    '.json': 'application/json; charset=utf-8',
    '.css': 'text/css; charset=utf-8',
    '.js': 'text/javascript; charset=utf-8',
    '.png': 'image/png',
  }[pathname.slice(pathname.lastIndexOf('.'))];
  response.writeHead(200, {'Content-Type': contentType});
  response.end(body);
  return true;
}

function nativePage(html) {
  return html.replace('data-api-gateway=""', 'data-api-gateway="/gateway"')
    .replace('data-refresh-action=""', 'data-refresh-action="/gateway"')
    .replace('data-csrf-token=""', 'data-csrf-token="fixture-csrf-token"')
    .replace('src="./impactguard.png"', `src="${nativeShieldPath}"`);
}

test('native activity preserves a pinned plan and manual refresh reports direct capture outcomes', {timeout: 30_000}, async t => {
  const pool = {id: 'pool:cache', kind: 'pool', name: 'Fixture cache',
    attributes: {storage_health: 'healthy', storage_redundancy: 'mirror', storage_members: '2'}};
  const disk = {id: 'device:member', kind: 'disk', name: 'Fixture pool member',
    attributes: {storage_device_class: 'pool_member', storage_smart: 'passed', storage_smart_observed_at: capture}};
  const files = {id: 'path:files', kind: 'storage_path', name: '/mnt/user/example/files',
    attributes: {storage_resolution: 'virtual_share'}};
  const app = {id: 'container:app', kind: 'container', name: 'Fixture app'};
  const backing = {...edge, from: files.id, to: pool.id, relation: 'hosted_on', confidence: 'inferred'};
  const membership = {...edge, from: pool.id, to: disk.id, relation: 'pool_member'};
  const mount = {...edge, from: app.id, to: files.id, relation: 'mounts'};
  let graph = {...initialGraph, nodes: [pool, files, disk, app], edges: [backing, membership, mount]};
  const firstID = 'a'.repeat(64);
  let snapshotID = firstID;
  let mover = 'idle';
  let pending = false;
  let storageRechecking = false;
  let activityUnavailable = false;
  let poolSurvives = true;
  const streams = new Set();
  const signal = () => { for (const stream of streams) stream.write('data: ready\n\n'); };
  let captures = 0;
  let completeManualCapture;
  let taskRequests = 0;
  let diagnosticReads = 0;
  let historySnapshots = 1;
  let rateLimited = false;
  let placementRequests = 0;
  const html = nativePage(await readFile(new URL('index.html', assets), 'utf8'))
    .replace('data-activity-enabled=""', 'data-activity-enabled="true"')
    .replace('data-refresh-events=""', 'data-refresh-events="/sub/impactguard-capture"');
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    if (await serveBrowserAsset(url.pathname, response)) return;
    if (url.pathname === '/') {
      response.writeHead(200, {'Content-Type': 'text/html', 'Content-Security-Policy': "default-src 'self'"});
      return response.end(html);
    }
    if (url.pathname === '/sub/impactguard-capture') {
      response.writeHead(200, {'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache'});
      response.write(': connected\n\n');
      streams.add(response);
      response.on('close', () => streams.delete(response));
      return;
    }
    const headers = {'X-ImpactGuard-Snapshot-ID': snapshotID};
    switch (url.searchParams.get('route')) {
      case 'refresh': {
        if (request.method !== 'POST') return json(response, {}, 405);
        let body = '';
        for await (const chunk of request) body += chunk;
        if (new URLSearchParams(body).get('csrf_token') !== 'fixture-csrf-token') return json(response, {}, 403);
        captures++;
        if (rateLimited) return json(response, {error: 'Inventory refresh is busy or rate-limited.'}, 429);
        if (captures === 1) return json(response, {status: 'ok'});
        await new Promise(resolve => { completeManualCapture = resolve; });
        snapshotID = 'c'.repeat(64);
        return json(response, {status: 'ok', warning: 'Inventory refreshed. The history copy could not be saved.'});
      }
      case 'refresh-task':
        taskRequests++;
        return json(response, {}, 404);
      case 'planner-recheck': {
        if (request.method !== 'POST') return json(response, {}, 405);
        let body = '';
        for await (const chunk of request) body += chunk;
        if (new URLSearchParams(body).get('csrf_token') !== 'fixture-csrf-token') return json(response, {}, 403);
        if (url.searchParams.get('snapshot') !== snapshotID) return json(response, {code: 'snapshot_changed'}, 409);
        if (url.searchParams.get('node') !== files.id) return json(response, {code: 'invalid_selection'}, 400);
        placementRequests++;
        if (placementRequests === 1) return json(response, {code: 'storage_changing', error: 'private-fixture-error'}, 409);
        snapshotID = '2'.repeat(64);
        return json(response, {status: 'ok'});
      }
      case 'activity':
        if (activityUnavailable) return json(response, {}, 503);
        return json(response, {snapshot_id: snapshotID, mover, pending_storage: pending,
          storage_rechecking: storageRechecking, refreshing: storageRechecking});
      case 'graph':
        return json(response, {...graph, snapshot_id: snapshotID}, 200, headers);
      case 'status':
        return json(response, {snapshot_id: snapshotID, freshness: 'fresh', collected_at: capture, coverage}, 200, headers);
      case 'diagnostics':
        diagnosticReads++;
        return json(response, {...diagnosticSummary,
          inventory: {...diagnosticSummary.inventory, relations: {pool_member: 1}},
          history: {state: 'available', snapshots: historySnapshots, unavailable: 0},
        });
      case 'impact':
        return json(response, {selected: pool, scenario: 'failure', snapshot_id: snapshotID, impacts: []}, 200, headers);
      case 'planner': {
        if (url.searchParams.get('snapshot') !== snapshotID) return json(response, {code: 'snapshot_changed'}, 409, headers);
        if (url.searchParams.get('node') === disk.id) {
          if (!poolSurvives) {
            return json(response, {snapshot_id: snapshotID, action: 'fail_disk', storage_assessment: 'pool_expected_unavailable',
              report: {selected: disk, impacts: [], coverage_state: 'partial'},
              components: [{id: pool.id, state: 'affected'}, ...[files, app].map(({id}) => ({id, state: 'partial'}))],
              relationships: [{...membership, state: 'broken'}, {...backing, state: 'partial'}, {...mount, state: 'partial'}],
              explanations: [{id: app.id, target_id: disk.id, reason: 'verified_file_impact',
                path: [app.id, files.id, pool.id, disk.id], hops: [mount, backing, membership]}],
              storage_verification: [{path_id: files.id, observed_at: capture, files_on_pool: 2,
                files_elsewhere: 1, multiple_locations: 0, unverified: 0, complete: true}],
            }, 200, headers);
          }
          return json(response, {snapshot_id: snapshotID, action: 'fail_disk', storage_assessment: 'pool_expected_available',
            report: {selected: disk, impacts: [], coverage_state: 'complete'}, components: [], relationships: [],
          }, 200, headers);
        }
        const verified = snapshotID === firstID;
        return json(response, {snapshot_id: snapshotID, action: 'offline_pool',
          report: {selected: pool, impacts: [], coverage_state: 'partial'},
          components: [{id: files.id, state: verified ? 'partial' : 'uncertain'}],
          relationships: [{...backing, state: verified ? 'partial' : 'uncertain'}],
          storage_verification: verified ? [{path_id: files.id, observed_at: capture, files_on_pool: 2,
            files_elsewhere: 1, multiple_locations: 0, unverified: 0, complete: true}] : [],
        }, 200, headers);
      }
      default:
        return response.writeHead(404).end();
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.close(); server.closeAllConnections(); });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const text = id => evaluate(`document.getElementById(${JSON.stringify(id)}).textContent`);
  const click = selector => evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);
  await cdp('Emulation.setDeviceMetricsOverride', {width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false});
  await cdp('Page.navigate', {url: `http://127.0.0.1:${server.address().port}/`});
  await until(async () => streams.size > 0 && captures === 1 && (await text('node-count')) === '4', 'Native workspace did not start');
  await click('#diagnostics-tab');
  await until(async () => (await text('diagnostic-status')).includes('ready'), 'Initial diagnostics did not load');
  assert.match(await text('diagnostic-history'), /1 snapshot/);
  assert.deepEqual(JSON.parse(await text('diagnostic-preview')).server.inventory.relations, {pool_member: 1});
  await click('#planner-tab');
  await click('[data-planner-action=offline_pool]');
  await until(async () => (await text('planner-summary')).includes('1 path with verified file impact'), 'Initial storage proof missing');
  mover = 'active';
  pending = true;
  signal();
  await until(async () => (await text('planner-status')).includes('Storage evidence needs rechecking'), 'Mover did not invalidate displayed proof');
  assert.doesNotMatch(await text('planner-summary'), /path with verified file impact/);
  assert.match(await text('native-activity-status'), /Mover is active/);
  mover = 'idle';
  storageRechecking = true;
  signal();
  const activityStatus = () => text('native-activity-status');
  const bannerHidden = () => evaluate('document.getElementById("native-activity-status").hidden');
  await until(async () => (await activityStatus()).includes('waiting for new evidence'), 'Active storage refresh did not show a banner');
  storageRechecking = false;
  signal();
  await until(bannerHidden, 'Missing storage proof kept the completed refresh banner visible');
  assert.match(await text('planner-status'), /Storage evidence needs rechecking/);
  assert.doesNotMatch(await text('planner-summary'), /path with verified file impact/);
  storageRechecking = true;
  signal();
  await until(async () => (await activityStatus()).includes('waiting for new evidence'), 'Storage banner did not resume during a new recheck');
  activityUnavailable = true;
  signal();
  await until(bannerHidden, 'Failed activity poll left the previous banner visible');
  assert.match(await text('planner-status'), /Storage evidence needs rechecking/);
  activityUnavailable = false;
  storageRechecking = false;
  pending = false;
  historySnapshots = 2;
  snapshotID = 'b'.repeat(64);
  signal();
  await until(async () => (await text('planner-status')).includes('A newer snapshot is available'), 'New capture displaced or failed to reach the pinned plan');
  const previousDiagnostics = diagnosticReads;
  await click('#diagnostics-tab');
  await until(async () => (await text('diagnostic-history')).includes('2 snapshots'), 'Diagnostics did not reload after the native capture changed');
  assert.equal(diagnosticReads, previousDiagnostics + 1);
  await click('#planner-tab');
  await click('#planner-latest');
  await until(async () => (await text('planner-status')).includes('Simulation updated'), 'Planner did not rebase');
  await click('#refresh');
  await until(async () => completeManualCapture && await evaluate('document.getElementById("refresh").disabled'), 'In-flight capture did not disable Refresh');
  assert.match(await text('refresh'), /Refreshing/);
  await click('#refresh');
  completeManualCapture();
  await until(async () => (await text('planner-status')).includes('A newer snapshot is available'), 'Completed refresh did not offer the updated capture');
  await until(async () => (await text('refresh-status')).includes('history copy could not be saved'), 'Direct refresh lost the capture warning');
  await click('#planner-latest');
  await until(async () => (await text('planner-status')).includes('Simulation updated'), 'Planner did not accept the manual capture');
  await evaluate(`{
    const kind = document.getElementById('planner-kind');
    kind.value = 'disk';
    kind.dispatchEvent(new Event('change', {bubbles: true}));
  }`);
  await click('[data-planner-action=fail_disk]');
  await until(async () => (await text('planner-summary')).includes('expected to remain available'), 'Planner omitted the qualified pool member forecast');
  assert.match(await text('planner-map-evidence'), /Cached SMART status.*Passed.*SMART observed at/s);
  poolSurvives = false;
  await click('#planner-reset');
  await click('[data-planner-action=fail_disk]');
  await until(async () => (await text('planner-summary')).includes('expected to make the pool unavailable'), 'Planner omitted the pool-loss forecast');
  assert.match(await text('planner-summary'), /3 potentially affected components/);
  assert.match(await text('planner-summary'), /1 path with verified file impact/);
  const appCard = '#planner-network-plot [data-node-id="container:app"]';
  assert.equal(await evaluate(`document.querySelector(${JSON.stringify(appCard)}).dataset.simulationState`), 'partial');
  await evaluate(`document.querySelector(${JSON.stringify(appCard)}).dispatchEvent(new MouseEvent('click', {bubbles: true}))`);
  assert.match(await text('planner-map-evidence'), /Storage file verification.*\/mnt\/user\/example\/files.*Files found only on this pool2/s);
  assert.match(await text('planner-map-evidence'), /Simulation outcome.*Source of impact.*Fixture pool member.*Application health and behavior remain unverified/s);
  assert.equal(await evaluate('document.querySelectorAll("#planner-network-plot [data-active-path=true].map-edge").length'), 3);
  const recheckButton = '#planner-map-evidence [data-evidence-section=placement-recheck] button';
  await click(recheckButton);
  await until(async () => (await text('planner-map-evidence')).includes('Storage or Mover activity prevented verification'), 'Recheck failure was not explained');
  assert.doesNotMatch(await text('planner-map-evidence'), /private-fixture-error/);
  rateLimited = true;
  await click('#refresh');
  await until(async () => (await text('refresh-status')).includes('busy or rate-limited. Showing the latest saved capture'), 'Direct refresh lost the rate-limit outcome');
  assert.equal(captures, 3);
  assert.equal(taskRequests, 0);
  await click('#diagnostics-tab');
  await until(async () => (await text('diagnostic-status')).includes('ready'), 'Diagnostics did not reload after refresh');
  const nativeSupport = JSON.parse(await text('diagnostic-preview'));
  const refreshOperations = nativeSupport.browser.operations.filter(item => item.operation === 'refresh');
  assert.deepEqual(refreshOperations.map(({outcome, http_status: status}) => [outcome, status]), [['ok', 200], ['warning', 200], ['http_error', 429]]);
  const browserDetail = nativeSupport.browser.detail;
  assert.equal(browserDetail.planner.last_preview.storage_assessment, 'pool_expected_unavailable');
  assert.equal(browserDetail.planner.last_preview.component_states.partial, 2);
  assert.equal(browserDetail.planner.last_preview.file_verification.paths, 1);
  assert.equal(browserDetail.requests['planner-recheck'].last.response, '409');
  assert.deepEqual(browserDetail.last_capture, {trigger: 'manual', method: 'direct', outcome: 'busy', last_task_state: 'none'});
  assert.equal(browserDetail.last_capture.outcome, 'busy');
  assert.equal(browserDetail.native_activity.transport, 'connected');
  assert.doesNotMatch(JSON.stringify(browserDetail), /Fixture app|Fixture pool member|\/mnt\/user|123456789abcd|[b-c]{64}/);

  await click('#planner-tab');
  await click(recheckButton);
  await until(async () => (await text('planner-status')).includes('A newer snapshot is available'), 'Recheck did not expose new evidence for explicit rebasing');
  assert.match(await text('planner-map-evidence'), /Path recheck finished/);
  assert.equal(placementRequests, 2);
  await click('#planner-latest');
  await until(async () => (await text('planner-status')).includes('Simulation updated'), 'Planner did not accept the rechecked snapshot');

  await click('#explorer-tab');
  const focusOn = (selector) => evaluate(`{
    const control = document.querySelector(${JSON.stringify(selector)});
    control.focus();
    window.originalMapControl = control;
  }`);
  async function verifyMapFocus(id, expected) {
    snapshotID = id.repeat(64);
    signal();
    await until(async () => evaluate(`!window.originalMapControl.isConnected && document.activeElement.matches(${JSON.stringify(expected)})`),
      'The asynchronous capture replaced a focused control without restoring its focus');
  }
  const poolCard = '#network-plot [data-node-id="pool:cache"]';
  const backingArrow = '#network-plot [data-edge-from="path:files"][data-edge-to="pool:cache"]';
  await focusOn(backingArrow);
  await verifyMapFocus('d', backingArrow);
  await evaluate(`document.querySelector(${JSON.stringify(poolCard)}).dispatchEvent(new MouseEvent('click', {bubbles: true}))`);
  const inspectorLink = '#map-evidence [data-evidence-peer="path:files"]';
  await focusOn(inspectorLink);
  await verifyMapFocus('e', inspectorLink);
  await click('[data-map-mode=overview]');
  const overviewRow = '#map-overview-rows [data-overview-node="path:files"]';
  await focusOn(overviewRow);
  await verifyMapFocus('f', overviewRow);
  await click('[data-map-mode=diagram]');
  await focusOn(backingArrow);
  graph = {...graph, edges: graph.edges.filter(item => item !== backing)};
  await verifyMapFocus('1', poolCard);

  assert.equal(captures, 3, 'Change events should not initiate browser captures');
  assert.deepEqual(runtimeErrors, []);
});

test('same-capture activity and elapsed time invalidate evidence throughout the workspace', {timeout: 25_000}, async t => {
  const id = '6'.repeat(64);
  const capturedAt = new Date().toISOString();
  const path = {id: 'path:direct', kind: 'storage_path', name: '/mnt/cache/example',
    attributes: {storage_resolution: 'verified'}};
  const mount = {...edge, from: path.id, to: first.id, relation: 'hosted_on'};
  const sources = ['storage-path-resolution', 'unraid-storage']
    .map(source => ({source, status: 'complete', observed_at: capturedAt}));
  const graph = {...initialGraph, origin: 'unraid-host', snapshot_id: id, collected_at: capturedAt,
    nodes: [first, path], edges: [mount], coverage: sources};
  const streams = new Set();
  let moving = false;
  let plannerReportsFence = false;
  let expired = false;
  let reportedAge = 0;
  let statusMode = 'current';
  let releaseStatus;
  let releasePositiveStatus;
  let supersededStatusCanceled = false;
  let graphReads = 0;
  let statusFailures = 0;
  let transientStaleStatusReads = 0;
  let diagnosticsReads = 0;
  const signal = () => { for (const stream of streams) stream.write('data: ready\n\n'); };
  const html = nativePage(await readFile(new URL('index.html', assets), 'utf8'))
    .replace('data-activity-enabled=""', 'data-activity-enabled="true"')
    .replace('data-refresh-events=""', 'data-refresh-events="/sub/impactguard-capture"');
  const server = createServer(async (request, response) => {
    const {pathname, searchParams} = new URL(request.url, 'http://localhost');
    if (await serveBrowserAsset(pathname, response)) return;
    if (pathname === '/') return response.end(html);
    if (pathname === '/sub/impactguard-capture') {
      response.writeHead(200, {'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache'});
      response.write(': connected\n\n');
      streams.add(response);
      response.on('close', () => streams.delete(response));
      return;
    }
    const headers = {'X-ImpactGuard-Snapshot-ID': id};
    const captureFreshness = expired ? 'stale' : 'fresh';
    switch (searchParams.get('route')) {
      case 'refresh': return json(response, {status: 'ok'});
      case 'graph':
        graphReads++;
        return json(response, graph, 200, headers);
      case 'status': {
        if (statusMode === 'held') {
          await new Promise(resolve => { releaseStatus = resolve; });
          statusFailures++;
          return json(response, {}, 503);
        }
        if (statusMode === 'held-positive') {
          statusMode = 'current';
          response.on('close', () => { supersededStatusCanceled = !response.writableEnded; });
          await new Promise(resolve => { releasePositiveStatus = resolve; });
          return json(response, {snapshot_id: id, collected_at: capturedAt, capture_freshness: 'fresh',
            freshness: 'fresh', coverage: sources, age_seconds: reportedAge},
          200, headers);
        }
        const storageChanging = moving || statusMode === 'transient-stale';
        if (statusMode === 'transient-stale') transientStaleStatusReads++;
        return json(response, {snapshot_id: id, collected_at: capturedAt, capture_freshness: captureFreshness,
          freshness: expired || storageChanging ? 'stale' : 'fresh', age_seconds: reportedAge,
          coverage: sources.map(source => ({...source, stale: expired || storageChanging})),
          storage_changing: storageChanging,
        }, 200, headers);
      }
      case 'activity':
        return json(response, {snapshot_id: id, mover: moving ? 'active' : 'idle', pending_storage: moving});
      case 'impact': {
        const selected = graph.nodes.find(node => node.id === searchParams.get('node'));
        return json(response, {selected, snapshot_id: id, scenario: searchParams.get('scenario'), capture_freshness: captureFreshness,
          freshness: moving ? 'stale' : 'fresh', coverage: sources.map(source => ({...source, stale: expired || moving})),
          risk: 'low', coverage_state: moving ? 'partial' : 'complete', impacts: [],
        }, 200, headers);
      }
      case 'planner':
        // Deliberately deliver previously verified data if the browser asks
        // while activity or age makes the pinned proof unusable.
        return json(response, {snapshot_id: id, action: 'offline_pool', capture_freshness: 'fresh',
          storage_changing: plannerReportsFence && moving,
          report: {selected: first, coverage_state: 'complete', impacts: []},
          components: [{id: path.id, state: 'partial'}], relationships: [{...mount, state: 'partial'}],
          storage_verification: [{path_id: path.id, observed_at: capturedAt, files_on_pool: 3,
            files_elsewhere: 1, multiple_locations: 0, unverified: 0, complete: true}],
        }, 200, headers);
      case 'diagnostics':
        diagnosticsReads++;
        return json(response, {support: {...diagnosticSummary, snapshot: {...diagnosticSummary.snapshot,
          capture_freshness: captureFreshness, freshness: captureFreshness,
          age: expired ? '15m_to_1h' : reportedAge >= 60 ? '1m_to_15m' : 'under_1m'},
          coverage: sources.map(source => ({...source, age: 'under_1m', count: 1, stale: expired || moving})),
          inventory_detail: {...diagnosticSummary.inventory_detail,
            storage_paths: {file_checks: {complete: 1}, file_placements: {
              unique_on_pools: 'one', unique_elsewhere: 'none', multiple: 'none', unverified: 'none',
            }},
            storage_devices: {pool_census: {current: 1, stale: 2}, outcome_observation: {current: 1, not_captured: 2}},
          },
        }, coverage: sources, collected_at: capturedAt, age_seconds: reportedAge});
      default: return response.writeHead(404).end();
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { releaseStatus?.(); releasePositiveStatus?.(); server.close(); server.closeAllConnections(); });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const query = selector => `document.querySelector(${JSON.stringify(selector)})`;
  const text = selector => evaluate(`${query(selector)}.textContent`);
  const click = selector => evaluate(`${query(selector)}.click()`);
  const mapProof = async () => (await text('#map-evidence')).includes('Physically verified');
  const planProof = async () => (await text('#planner-summary')).includes('path with verified file impact');
  const bundle = async () => JSON.parse(await text('#diagnostic-preview'));
  const clock = Date.parse(capturedAt);
  await cdp('Emulation.setDeviceMetricsOverride', {width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false});
  await cdp('Page.navigate', {url: `http://127.0.0.1:${server.address().port}/`});
  await until(async () => streams.size && (await text('#node-count')) === '2' && (await text('#refresh')) === 'Refresh',
    'Initial capture did not load');
  await evaluate(`{
    const select = ${query('#component')};
    select.value = ${JSON.stringify(path.id)};
    select.dispatchEvent(new Event('change', {bubbles: true}));
  }`);
  await until(mapProof, 'The current path did not show its verified backing');
  await click('#diagnostics-tab');
  await until(async () => (await text('#diagnostic-status')).includes('ready'), 'Current diagnostics did not load');
  const beforeStorage = (await bundle()).server;
  assert.equal(beforeStorage.snapshot.capture_freshness, 'fresh');
  assert.deepEqual(beforeStorage.inventory_detail.storage_devices.pool_census, {current: 1, stale: 2});
  assert.ok(beforeStorage.inventory_detail.storage_paths.file_placements);
  await click('#planner-tab');
  await click('[data-planner-action="offline_pool"]');
  await until(planProof, 'Planner did not show verified file impact before storage activity');
  const initialGraphReads = graphReads;
  await click('#planner-reset');
  plannerReportsFence = moving = true;
  await click('[data-planner-action="offline_pool"]');
  await until(async () => (await text('#planner-status')).includes('needs rechecking'), 'Planner did not receive its native storage fence');
  assert.equal(await planProof(), false);
  await click('#explorer-tab');
  assert.equal(await mapProof(), false, 'A same-capture Planner warning must also fence the Map before an activity poll');
  assert.equal(graphReads, initialGraphReads);
  plannerReportsFence = moving = false;
  await evaluate(`Date.now = () => ${clock + 8_000}`);
  signal();
  await until(mapProof, 'Matching positive status did not reverse the Planner-reported fence');
  await until(planProof, 'Planner did not recover after matching storage status');
  await click('#explorer-tab');
  moving = true;
  await click('#run');
  await until(async () => (await text('#results-status')).includes('Analysis complete'), 'The same-capture Impact report did not load');
  assert.equal(await mapProof(), false, 'Impact flagged unusable physical backing');
  await evaluate(`{
    const scenario = ${query('#scenario')};
    scenario.value = 'migration';
    scenario.dispatchEvent(new Event('change', {bubbles: true}));
  }`);
  assert.match(await text('#results-status'), /Run an impact analysis/);
  assert.equal(await mapProof(), false, 'Changing the scenario must retain the latest storage fence');
  signal();
  await until(async () => (await text('#native-activity-status')).includes('Mover is active'), 'Native Mover activity did not arrive');
  await until(async () => (await text('#planner-status')).includes('needs rechecking'), 'Activity did not invalidate Planner proof');
  assert.equal(await mapProof(), false);
  assert.equal(await planProof(), false);
  moving = false;
  await click('#diagnostics-tab');
  await until(async () => diagnosticsReads > 1 && (await text('#diagnostic-status')).includes('ready'), 'Diagnostics did not refresh for Mover');
  const pendingStorage = await bundle();
  assert.ok(pendingStorage.checks.includes('storage_revalidation_pending'));
  assert.ok(pendingStorage.server.coverage.every(source => source.stale));
  assert.deepEqual(pendingStorage.server.inventory_detail.storage_devices.pool_census, {stale: 3});
  assert.deepEqual(pendingStorage.server.inventory_detail.storage_devices.outcome_observation, {stale: 1, not_captured: 2});
  assert.deepEqual(pendingStorage.server.inventory_detail.storage_paths.file_checks, {stale: 1});
  assert.equal(pendingStorage.server.inventory_detail.storage_paths.file_placements, undefined);
  await click('#explorer-tab');

  statusMode = 'held';
  moving = false;
  signal();
  await until(() => releaseStatus, 'Idle activity did not request same-ID status');
  assert.equal(await mapProof(), false, 'An idle hint alone cannot restore physical proof');
  assert.equal(await planProof(), false);
  releaseStatus();
  await until(() => statusFailures === 1, 'The fixture did not return the temporary status failure');
  assert.equal(await mapProof(), false, 'A failed status read cannot restore physical proof');
  statusMode = 'transient-stale';
  await evaluate(`Date.now = () => ${clock + 20_000}`);
  signal();
  await until(() => transientStaleStatusReads === 1, 'The idle status did not recheck the temporary storage fence');
  assert.equal(await mapProof(), false, 'A matching response that still fences storage cannot restore physical proof');
  statusMode = 'held-positive';
  await evaluate(`Date.now = () => ${clock + 30_000}`);
  signal();
  await until(() => releasePositiveStatus, 'The older positive status did not begin');
  moving = true;
  await click('#run');
  await until(() => supersededStatusCanceled, 'The newer adverse Impact reply did not cancel the previous status request');
  releasePositiveStatus();
  assert.equal(await mapProof(), false, 'An older positive status cannot undo a newer adverse response');
  moving = false;
  await evaluate(`Date.now = () => ${clock + 40_000}`);
  signal();
  await until(mapProof, 'The matching status did not restore current storage proof');
  await until(planProof, 'The pinned preview did not recover its proof');
  assert.equal(graphReads, initialGraphReads);

  reportedAge = 120;
  await evaluate(`Date.now = () => ${clock + 120_000}`);
  await click('#diagnostics-tab');
  await until(async () => (await text('#diagnostic-status')).includes('ready'), 'The expired support age band did not reload');
  assert.equal((await bundle()).server.snapshot.age, '1m_to_15m');
  assert.equal((await bundle()).server.snapshot.capture_freshness, 'fresh');
  await click('#explorer-tab');

  expired = true;
  reportedAge = 960;
  await evaluate(`Date.now = () => ${clock + 960_000}`);
  signal();
  await until(async () => (await text('#mode')) === 'Stale capture', 'An aged capture stayed labeled current');
  await until(async () => (await text('#planner-status')).includes('needs rechecking'), 'An aged plan kept current proof');
  assert.equal(await mapProof(), false);
  assert.equal(await planProof(), false);
  assert.equal(await evaluate(`${query('#planner-network-plot [data-node-id="path:direct"]')}?.dataset.simulationState`), 'uncertain');
  await click('#diagnostics-tab');
  await until(async () => (await text('#diagnostic-status')).includes('ready'), 'Aged diagnostics did not reload on reopen');
  assert.equal((await bundle()).server.snapshot.capture_freshness, 'stale');
  assert.equal((await bundle()).server.snapshot.age, '15m_to_1h');
  assert.equal((await bundle()).browser.detail.planner.pin, 'current');
  assert.equal(graphReads, initialGraphReads, 'The same snapshot should not need graph replacement');
  assert.deepEqual(runtimeErrors, []);
});

test('Planner edits and compares ordered synthetic plans on a pinned snapshot', async t => {
  const html = await readFile(new URL('index.html', assets), 'utf8');
  const main = '7'.repeat(64);
  const future = '8'.repeat(64);
  let snapshot = main;
  let staleStorageProof = false;
  const requests = [];
  const pool = first;
  const container = second;
  const detached = {id: 'container:detached', kind: 'container', name: 'Standalone fixture service'};
  const provider = {id: 'container:namespace-provider', kind: 'container', name: 'Fixture namespace provider'};
  const verifiedPath = {id: 'path:direct', kind: 'storage_path', name: '/mnt/cache_apps/test-data',
    attributes: {storage_resolution: 'verified'}};
  const graph = {...initialGraph, nodes: [...initialGraph.nodes, verifiedPath, detached, provider],
    edges: [...initialGraph.edges, {...edge, from: verifiedPath.id, to: pool.id, relation: 'hosted_on'},
      {...edge, from: container.id, to: provider.id, relation: 'shares_network_namespace'}]};
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    if (url.pathname === '/') return response.end(html);
    if (await serveBrowserAsset(url.pathname, response)) return;
    const headers = {'X-ImpactGuard-Snapshot-ID': snapshot};
    switch (url.pathname) {
      case '/api/v1/graph':
        return json(response, {...graph, snapshot_id: snapshot}, 200, headers);
      case '/api/v1/status':
        return json(response, {snapshot_id: snapshot,
          coverage: coverage.map(row => ({...row, stale: row.stale || staleStorageProof && row.source === 'storage-path-resolution'})),
          storage_changing: staleStorageProof, capture_freshness: 'fresh', collected_at: capture}, 200, headers);
      case '/api/v1/impact':
        return json(response, {snapshot_id: snapshot, selected: pool, impacts: []}, 200, headers);
      case '/api/v1/planner': {
        assert.equal(request.method, 'GET');
        const pinned = url.searchParams.get('snapshot');
        const encoded = url.searchParams.get('steps');
        const steps = encoded ? JSON.parse(encoded) : [{node: url.searchParams.get('node'), action: url.searchParams.get('action')}];
        const active = Number(url.searchParams.get('step'));
        requests.push({snapshot: pinned, steps, active});
        if (pinned !== snapshot) return json(response, {code: 'snapshot_changed'}, 409, headers);
        let containerStopped = false;
        let containerRemoved = false;
        let detachedStopped = false;
        let providerStopped = false;
        let poolOffline = false;
        const timeline = steps.map(item => {
          let blockers;
          switch (item.action) {
            case 'stop_container':
              if (item.node === detached.id) detachedStopped = true;
              else if (item.node === provider.id) providerStopped = true;
              else containerStopped = true;
              break;
            case 'offline_pool': poolOffline = true; break;
            case 'restore_pool': poolOffline = false; break;
            case 'remove_container': containerRemoved = true; break;
            case 'start_container':
              if (containerRemoved) blockers = [{id: item.node, reason: 'target_removed'}];
              else if (providerStopped) blockers = [{id: provider.id, reason: 'prerequisite_unavailable', provenance: 'plan'}];
              else if (poolOffline) blockers = [{id: pool.id, reason: 'prerequisite_unavailable'}];
              else if (snapshot === future) blockers = [{id: pool.id, reason: 'prerequisite_uncertain'}];
              else containerStopped = false;
              break;
            default: assert.fail(`Unexpected fixture action ${item.action}`);
          }
          const components = [];
          if (poolOffline && staleStorageProof) components.push({id: container.id, state: 'partial'});
          else if (containerStopped || containerRemoved) components.push({id: container.id, state: 'unavailable'});
          else if (poolOffline) components.push({id: container.id, state: 'affected'});
          if (poolOffline) components.push({id: pool.id, state: 'unavailable'});
          if (detachedStopped) components.push({id: detached.id, state: 'unavailable'});
          if (providerStopped) components.push({id: provider.id, state: 'unavailable'});
          const status = blockers?.[0]?.reason === 'prerequisite_uncertain' ? 'conditional' : blockers ? 'blocked' : 'applied';
          const keeps_access = poolOffline && staleStorageProof ? [{id: pool.id, state: 'keeps_access'}] : undefined;
          return {...item, components, status, blockers, keeps_access};
        });
        const current = timeline[active];
        const findings = current.blockers?.map(({id}) => ({kind: 'storage_path', severity: 'warning',
          component_ids: [id], manual_action: 'Confirm the selected component and its source coverage.'}));
        return json(response, {snapshot_id: snapshot, action: current.action,
          report: {selected: graph.nodes.find(node => node.id === current.node), impacts: [], coverage_state: 'partial', findings},
          storage_changing: staleStorageProof, keeps_access: current.keeps_access,
          storage_assessment: staleStorageProof ? 'pool_expected_available' : undefined,
          explanations: staleStorageProof ? [{id: container.id, target_id: pool.id, reason: 'verified_file_impact',
            path: [container.id, pool.id], hops: [edge]}] : current.components.some(item => item.id === detached.id)
            ? [{id: detached.id, target_id: detached.id, reason: 'simulated_unavailable', path: [detached.id], hops: []}] : undefined,
          components: current.components, relationships: [], ...(encoded ? {timeline, step: active} : {}),
        }, 200, headers);
      }
      default: return response.writeHead(404).end();
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.close(); server.closeAllConnections(); });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const query = selector => `document.querySelector(${JSON.stringify(selector)})`;
  const click = selector => evaluate(`${query(selector)}.click()`);
  const enabled = selector => evaluate(`!${query(selector)}.disabled && !${query(selector)}.closest('[hidden]')`);
  const read = selector => evaluate(`${query(selector)}.textContent`);
  const focus = selector => evaluate(`${query(selector)}.focus()`);
  const choose = (selector, value) => evaluate(`{
    const element = ${query(selector)};
    element.value = ${JSON.stringify(value)};
    element.dispatchEvent(new Event('change', {bubbles: true}));
  }`);
  const draft = action => click(`[data-planner-action="${action}"]`);
  const ready = () => until(async () => (await read('#planner-status')) === 'Simulation updated.', 'Expected an updated Planner step');
  const add = async action => {
    await draft(action);
    await ready();
    assert.equal(await enabled('#planner-add-step'), true);
    await click('#planner-add-step');
    await ready();
  };

  await cdp('Emulation.setDeviceMetricsOverride', {width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false});
  await cdp('Page.navigate', {url: `http://127.0.0.1:${server.address().port}/`});
  await until(async () => (await read('#node-count')) === '5', 'Synthetic Planner snapshot did not load');
  await click('#planner-tab');
  await choose('#planner-target', container.id);
  await add('stop_container');
  await choose('#planner-target', pool.id);
  await add('offline_pool');
  await choose('#planner-target', container.id);
  await add('start_container');
  assert.match(await read('#planner-summary'), /Step 3.*Blocked.*A required component is unavailable/s);
  assert.match(await read('#planner-preflight'), /Preflight checks.*Confirm the selected component/s);
  await choose('#planner-target', pool.id);
  await add('restore_pool');
  assert.match(await read('#planner-summary'), /Changes at this step.*Cache apps.*Previously.*Unavailable.*At this step.*No recorded impact/s);
  await click('[data-planner-step="0"]');
  await ready();
  assert.equal(await evaluate(`${query('[data-planner-step="0"]')}.getAttribute('aria-current')`), 'step');

  await click('#planner-fork');
  await ready();
  const moveRestore = '[data-timeline-control="up-3"]';
  await focus(moveRestore);
  await click(moveRestore);
  await ready();
  assert.match(await read('[data-planner-step="2"]'), /Bring pool online/);
  assert.equal(await evaluate('document.activeElement.dataset.timelineControl'), 'up-2');
  await click('[data-planner-step="3"]');
  await ready();
  assert.match(await read('#planner-summary'), /Step 4.*Start container.*Previewed/s);
  await click('#planner-compare');
  await until(async () => (await read('#planner-compare-status')).includes('same inventory snapshot'), 'Both comparison requests should use one snapshot');
  assert.match(await read('#planner-compare-results'), /Plan A.*Restore|Plan A.*Bring pool online/s);
  assert.match(await read('#planner-compare-results'), /Different component outcomes.*Literal service name.*Unavailable in the plan.*No recorded impact/s);
  assert.equal(await evaluate(`Boolean(${query('#planner-step-list')}.querySelector('img'))`), false);
  await choose('#planner-compare-step', '2');
  assert.match(await read('#planner-compare-results'), /Step blockers.*A required component is unavailable/s);

  snapshot = future;
  await click('#planner-compare');
  await until(() => enabled('#planner-latest'), 'A rejected comparison must request a rebase');
  assert.equal(await enabled('#planner-compare'), false);
  await click('#planner-latest');
  await ready();
  assert.match(await read('#planner-summary'), /Changes since accepting the latest snapshot.*No recorded impact.*Unavailable in the plan/s);
  assert.match(await read('[data-planner-step="2"]'), /Bring pool online/);
  assert.ok(requests.filter(value => value.snapshot === future).some(value => value.steps.length === 4));
  await click('#planner-plan-a');
  await ready();
  assert.match(await read('[data-planner-step="2"]'), /Start container/);

  await cdp('Emulation.setDeviceMetricsOverride', {width: 320, height: 820, deviceScaleFactor: 1, mobile: false});
  assert.equal(await evaluate('document.documentElement.scrollWidth'), await evaluate('document.documentElement.clientWidth'));
  await click('#planner-discard-b');
  assert.equal(await enabled('#planner-compare'), false);
  await click('#planner-undo');
  assert.equal(await enabled('#planner-compare'), true);
  await click('#planner-map-mode [data-map-mode="diagram"]');
  const inspectDirectPath = () => evaluate(`${query('#planner-network-plot [data-node-id="path:direct"]')}
    .dispatchEvent(new MouseEvent('click', {bubbles: true}))`);
  await click('[data-planner-step="1"]');
  await ready();
  await inspectDirectPath();
  assert.match(await read('#planner-map-evidence'), /Physically verified/);
  await click('[data-planner-step="0"]');
  await ready();
  staleStorageProof = true;
  await click('[data-planner-step="1"]');
  await until(async () => (await read('#planner-status')).includes('Storage evidence needs rechecking'), 'Timeline did not withhold stale storage claims');
  assert.doesNotMatch(await read('#planner-summary'), /expected to remain available|Verified file impact|verified access retained/i);
  await inspectDirectPath();
  assert.match(await read('#planner-map-evidence'), /Physical backing unknown/);
  assert.doesNotMatch(await read('#planner-map-evidence'), /Physically verified/);
  await click('#planner-compare');
  await until(async () => (await read('#planner-compare-status')).includes('same inventory snapshot'), 'Incomplete evidence should still allow comparison');
  await choose('#planner-compare-step', '1');
  assert.doesNotMatch(await read('#planner-compare-results'), /Verified file impact|Verified access retained/);
  staleStorageProof = false;
  const beforeReload = await evaluate('performance.timeOrigin');
  await cdp('Page.reload');
  await until(async () => await evaluate('performance.timeOrigin') !== beforeReload && (await read('#node-count')) === '5',
    'Fresh standalone capture did not reload');
  await click('#planner-tab');
  await click('#planner-map-mode [data-map-mode="diagram"]');
  await choose('#planner-target', detached.id);
  await add('stop_container');
  await choose('#planner-target', pool.id);
  await add('offline_pool');
  const detachedCard = '#planner-network-plot [data-node-id="container:detached"]';
  assert.equal(await evaluate(`${query(detachedCard)}?.dataset.simulationState`), 'unavailable');
  await click('[data-impact-id="container:detached"]');
  assert.match(await read('#planner-map-evidence'), /Standalone fixture service.*Simulated unavailability/s);
  assert.equal(await evaluate(`${query(detachedCard)}?.dataset.simulationState`), 'unavailable');
  await click('#planner-reset');
  await choose('#planner-target', container.id);
  await add('stop_container');
  await choose('#planner-target', provider.id);
  await add('stop_container');
  await choose('#planner-target', container.id);
  await add('start_container');
  const providerBlocker = /Step 3.*Blocked.*Fixture namespace provider.*A required component is unavailable/s;
  assert.match(await read('#planner-summary'), providerBlocker);
  await add('remove_container');
  await add('start_container');
  const definiteBlocker = /Step 5.*Blocked.*The plan already removed this component/s;
  assert.match(await read('#planner-summary'), definiteBlocker);
  await choose('#planner-target', pool.id);
  await add('offline_pool');
  const explicitOutage = /Step 6.*Take pool offline.*Previewed/s;
  assert.match(await read('#planner-summary'), explicitOutage);
  await evaluate(`{
    const futureTime = Date.now() + 960_000;
    Date.now = () => futureTime;
    window.dispatchEvent(new Event('pageshow'));
  }`);
  await until(async () => (await read('#planner-status')).includes('Storage evidence needs rechecking'),
    'The age fence did not recheck the plan');
  assert.match(await read('#planner-summary'), explicitOutage, 'Aging storage evidence must preserve an explicit pool outage');
  assert.match(await read('[data-planner-step="4"]'), /Blocked/);
  assert.match(await read('[data-planner-step="2"]'), /Blocked/);
  await click('[data-planner-step="4"]');
  await until(async () => definiteBlocker.test(await read('#planner-summary')), 'Age erased a blocker established by plan order');
  await click('[data-planner-step="2"]');
  await until(async () => providerBlocker.test(await read('#planner-summary')), 'Age erased a blocker established by a planned prerequisite outage');
  assert.deepEqual(runtimeErrors, []);
});

test('Pinned Planner keeps fresh Docker blockers and restores guarded storage evidence', async t => {
  const originalID = 'a'.repeat(64);
  const newerID = 'b'.repeat(64);
  const capturedAt = new Date().toISOString();
  const client = {id: 'container:namespace-client', kind: 'container', name: 'Fixture Client', attributes: {state: 'running'}};
  const provider = {id: 'container:namespace-provider', kind: 'container', name: 'Fixture Namespace', attributes: {state: 'exited'}};
  const path = {id: 'path:namespace-config', kind: 'storage_path', name: '/mnt/cache/fixture-config',
    attributes: {storage_resolution: 'missing'}};
  const sourceRows = ['docker', 'unraid-storage', 'storage-path-resolution']
    .map(source => ({source, status: 'complete', observed_at: capturedAt}));
  const graph = {...initialGraph, origin: 'unraid-host', collected_at: capturedAt, nodes: [client, provider, path],
    edges: [{...edge, from: client.id, to: provider.id, relation: 'shares_network_namespace'},
      {...edge, from: client.id, to: path.id, relation: 'mounts'}], coverage: sourceRows};
  let activeID = originalID;
  let moving = false;
  let plannerReads = 0;
  let statusReads = 0;
  const streams = new Set();
  const signal = () => { for (const stream of streams) stream.write('data: ready\n\n'); };
  const html = nativePage(await readFile(new URL('index.html', assets), 'utf8'))
    .replace('data-activity-enabled=""', 'data-activity-enabled="true"')
    .replace('data-refresh-events=""', 'data-refresh-events="/sub/impactguard-capture"');
  const server = createServer(async (request, response) => {
    const {pathname, searchParams} = new URL(request.url, 'http://localhost');
    if (await serveBrowserAsset(pathname, response)) return;
    if (pathname === '/') return response.end(html);
    if (pathname === '/sub/impactguard-capture') {
      response.writeHead(200, {'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache'});
      response.write(': connected\n\n');
      streams.add(response);
      response.on('close', () => streams.delete(response));
      return;
    }
    const headers = {'X-ImpactGuard-Snapshot-ID': activeID};
    switch (searchParams.get('route')) {
      case 'refresh': return json(response, {status: 'ok'});
      case 'activity': return json(response, {snapshot_id: activeID, mover: moving ? 'active' : 'idle', pending_storage: moving});
      case 'graph': return json(response, {...graph, snapshot_id: activeID,
        nodes: activeID === originalID ? graph.nodes : [...graph.nodes, first]}, 200, headers);
      case 'status':
        statusReads++;
        return json(response, {snapshot_id: activeID, collected_at: capturedAt, age_seconds: 0,
          capture_freshness: 'fresh', freshness: moving ? 'stale' : 'fresh', storage_changing: moving,
          coverage: sourceRows.map(row => ({...row, stale: moving && row.source !== 'docker'}))}, 200, headers);
      case 'impact': {
        const selected = [...graph.nodes, first].find(node => node.id === searchParams.get('node'));
        return json(response, {snapshot_id: activeID, selected, scenario: searchParams.get('scenario'),
          capture_freshness: 'fresh', risk: 'low', impacts: []}, 200, headers);
      }
      case 'planner': {
        plannerReads++;
        if (searchParams.get('snapshot') !== activeID) return json(response, {code: 'snapshot_changed'}, 409, headers);
        const encoded = searchParams.get('steps');
        const steps = encoded ? JSON.parse(encoded) : [{node: searchParams.get('node'), action: searchParams.get('action')}];
        const position = Number(searchParams.get('step'));
        const timeline = steps.map(item => ({
          ...item, components: [{id: client.id, state: 'unavailable'}],
          status: item.action === 'start_container' ? 'blocked' : 'applied',
          ...(item.action === 'start_container' ? {blockers: [
            {id: provider.id, provenance: 'capture', reason: 'prerequisite_unavailable'},
            {id: path.id, provenance: 'capture', reason: 'prerequisite_unavailable'},
          ]} : {}),
        }));
        return json(response, {snapshot_id: activeID, action: timeline[position].action, capture_freshness: 'fresh',
          storage_changing: moving, report: {selected: client, coverage_state: moving ? 'partial' : 'complete', impacts: []},
          components: timeline[position].components, relationships: [], ...(encoded ? {timeline, step: position} : {})}, 200, headers);
      }
      default: return response.writeHead(404).end();
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.close(); server.closeAllConnections(); });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const query = selector => `document.querySelector(${JSON.stringify(selector)})`;
  const read = selector => evaluate(`${query(selector)}.textContent`);
  const click = selector => evaluate(`${query(selector)}.click()`);
  const ready = () => until(async () => (await read('#planner-status')) === 'Simulation updated.', 'Planner preview was not ready');
  const add = async action => {
    await click(`[data-planner-action="${action}"]`);
    await ready();
    await click('#planner-add-step');
    await ready();
  };
  await cdp('Page.navigate', {url: `http://127.0.0.1:${server.address().port}/`});
  await until(async () => streams.size && (await read('#node-count')) === '3' && (await read('#refresh')) === 'Refresh', 'Initial graph did not load');
  await click('#planner-tab');
  await evaluate(`{
     const target = ${query('#planner-target')};
     target.value = ${JSON.stringify(client.id)};
     target.dispatchEvent(new Event('change', {bubbles: true}));
  }`);
  await add('stop_container');
  await add('start_container');
  const blocked = /Step 2.*Blocked.*Fixture Namespace.*A required component is unavailable/s;
  assert.match(await read('#planner-summary'), blocked);
  assert.match(await read('#planner-summary'), /fixture-config/);
  activeID = newerID;
  signal();
  await until(async () => (await read('#node-count')) === '4' && (await read('#planner-status')).includes('A newer snapshot'),
    'A newer capture did not leave the plan pinned');
  assert.match(await read('#planner-summary'), blocked, 'A newer capture alone preserves the earlier preview');
  const requestsBefore = plannerReads;
  moving = true;
  signal();
  await until(async () => (await read('#native-activity-status')).includes('Mover is active'), 'Storage-only activity did not load');
  assert.match(await read('#planner-summary'), blocked, 'Mover must preserve the fresh captured Docker blocker');
  assert.doesNotMatch(await read('#planner-summary'), /fixture-config/, 'Mover must withhold the captured storage blocker');
  assert.equal(plannerReads, requestsBefore, 'The pinned plan should be kept without a new API preview');
  const readsBefore = statusReads;
  moving = false;
  signal();
  await until(() => statusReads > readsBefore, 'Storage recovery did not fetch its newer capture status');
  await until(async () => /fixture-config/.test(await read('#planner-summary')), 'Storage recovery must restore the pinned assessment from its original preview');
  assert.match(await read('#planner-summary'), blocked);
  assert.equal(plannerReads, requestsBefore);
  assert.deepEqual(runtimeErrors, []);
});

test('PDF downloads preserve the filtered map and failed-disk preview, including safe sharing and vector evidence links', {timeout: 65_000}, async t => {
  const disk = {id: 'disk:test', kind: 'disk', name: 'Cache member'};
  const pool = {id: 'pool:test', kind: 'pool', name: 'Example pool'};
  const app = {id: 'container:test', kind: 'container', name: 'Résumé fixture 東京'};
  const iconApp = {id: 'container:icon', kind: 'container', name: 'icon-fixture'};
  const network = {id: 'docker-network:network-id-fixture', kind: 'network', name: 'private-network-fixture', attributes: {
    namespace: 'docker', docker_network_inventory: 'present', inventory_aliases: '["private-network-alias-fixture"]',
  }};
  const saved = {id: 'docker-template:network-fixture', kind: 'docker_template', name: app.name, attributes: {template_status: 'matches'}};
  const extra = {id: 'path:extra', kind: 'storage_path', name: '/mnt/user/inferred-fixture'};
  const earlierCapture = '2026-12-06T19:20:00Z';
  const member = {...edge, from: pool.id, to: disk.id, relation: 'pool_member'};
  const mount = {...edge, from: app.id, to: pool.id, relation: 'mounts', evidence: [
    {source: 'docker inspect', observed_at: capture, detail: 'private-credential-fixture in /mnt/private-host-fixture'},
    {source: 'docker inspect', observed_at: earlierCapture, detail: 'Secondary observation fixture'},
  ]};
  const inferred = {...edge, from: extra.id, to: pool.id, relation: 'hosted_on', confidence: 'inferred'};
  const branch = Array.from({length: 13}, (_, i) => ({id: `container:private-fixture-${i}`, kind: 'container', name: `Hidden workload ${i}`}));
  const graph = {...initialGraph, nodes: [disk, pool, app, iconApp, network, saved, extra, ...branch],
    edges: [member, mount, inferred, {...edge, from: iconApp.id, to: pool.id, relation: 'requires', evidence: []},
    {...edge, from: app.id, to: network.id, relation: 'attached_to', evidence: [
      {source: 'docker inspect', observed_at: capture, detail: 'Active Docker endpoint on private-network-fixture'},
    ]},
    {...edge, from: saved.id, to: network.id, relation: 'configured_for', evidence: [
      {source: 'Unraid Docker template', observed_at: earlierCapture, detail: 'Saved Docker network assignment.'},
    ]},
    {...edge, from: iconApp.id, to: network.id, relation: 'configured_for', evidence: [
      {source: 'Docker unresolved network reference', observed_at: capture, detail: 'The recorded Docker network ID is absent from the current inventory.'},
    ]},
    {...edge, from: app.id, to: extra.id, relation: 'mounts', evidence: [
      {source: 'docker inspect', observed_at: capture, detail: 'bind mount /private-installed-fixture from /mnt/user/inferred-fixture (writable: true)'},
    ]},
    {...edge, from: saved.id, to: extra.id, relation: 'configured_for', evidence: [
      {source: 'Unraid Docker template', observed_at: earlierCapture, detail: 'Saved bind mount /private-template-fixture (read only: true)'},
    ]},
    ...branch.map(node => ({...edge, from: node.id, to: pool.id, relation: 'requires', confidence: 'inferred'}))]};
  const snapshotID = 'e'.repeat(64);
  let previewRequests = 0;
  const html = nativePage(await readFile(new URL('index.html', assets), 'utf8'));
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    if (await serveBrowserAsset(url.pathname, response)) return;
    if (url.pathname === '/') {
      response.writeHead(200, {'Content-Type': 'text/html',
        'Content-Security-Policy': "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'"});
      return response.end(html);
    }
    const headers = {'X-ImpactGuard-Snapshot-ID': snapshotID};
    switch (url.searchParams.get('route')) {
      case 'refresh':
        return json(response, {status: 'ok'});
      case 'graph':
        return json(response, {...graph, snapshot_id: snapshotID}, 200, headers);
      case 'status':
        return json(response, {snapshot_id: snapshotID, freshness: 'fresh', collected_at: capture, coverage}, 200, headers);
      case 'container-icon':
        response.writeHead(200, {'Content-Type': 'image/png'});
        return response.end(await readFile(new URL('impactguard.png', assets)));
      case 'planner':
        previewRequests++;
        assert.equal(url.searchParams.get('node'), disk.id);
        assert.equal(url.searchParams.get('snapshot'), snapshotID);
        assert.equal(url.searchParams.get('action'), 'fail_disk');
        return json(response, {snapshot_id: snapshotID, action: 'fail_disk', capture_freshness: 'fresh',
          storage_assessment: 'pool_expected_unavailable',
          report: {selected: disk, impacts: [], coverage_state: 'complete'},
          components: [{id: pool.id, state: 'affected'}, {id: app.id, state: 'affected'}],
          relationships: [{...member, state: 'broken'}, {...mount, state: 'affected'}],
        }, 200, headers);
      default:
        return response.writeHead(404).end();
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.close(); server.closeAllConnections(); });
  const downloads = await mkdtemp(join(tmpdir(), 'impactguard-pdf-download-'));
  t.after(() => rm(downloads, {recursive: true, force: true, maxRetries: 4, retryDelay: 100}));
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  await cdp('Browser.setDownloadBehavior', {behavior: 'allow', downloadPath: downloads});
  await cdp('Emulation.setDeviceMetricsOverride', {width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false});
  const query = selector => `document.querySelector(${JSON.stringify(selector)})`;
  const click = selector => evaluate(`${query(selector)}.click()`);
  const choose = (selector, value) => evaluate(`{
    const select = ${query(selector)};
    select.value = ${JSON.stringify(value)};
    select.dispatchEvent(new Event('change', {bubbles: true}));
  }`);
  const figure = (prefix = '') => evaluate(`${query(`#${prefix}network-plot`)}.getAttribute('transform')`);
  await cdp('Page.navigate', {url: `http://127.0.0.1:${server.address().port}/`});
  await until(() => evaluate("!document.querySelector('#map-download-pdf').disabled"), 'Dependency Map export did not become available');
  await evaluate(`{
    window.pdfFixture = {pages: [], page: [], violations: []};
    document.addEventListener('securitypolicyviolation', event => pdfFixture.violations.push(event.violatedDirective));
    const {fillText} = CanvasRenderingContext2D.prototype;
    CanvasRenderingContext2D.prototype.fillText = function(text, x, y, ...args) {
      pdfFixture.page.push({text, x, y});
      return fillText.call(this, text, x, y, ...args);
    };
    const encode = HTMLCanvasElement.prototype.toBlob;
    HTMLCanvasElement.prototype.toBlob = function(...args) {
      pdfFixture.pages.push(pdfFixture.page);
      pdfFixture.page = [];
      return encode.apply(this, args);
    };
  }`);

  async function exportPDF(selector, filename, fixtureName) {
    await evaluate('pdfFixture.pages.length = pdfFixture.page.length = 0');
    const destination = join(downloads, filename);
    await rm(destination, {force: true});
    await click(selector);
    const file = await until(async () => {
      const bytes = await readFile(destination);
      // Chromium can create the destination before its contents are finalized.
      return /%%EOF\s*$/.test(bytes.subarray(-30).toString()) && bytes;
    }, `Missing or incomplete PDF download ${filename}`);
    assert.ok(file.subarray(0, 8).toString().startsWith('%PDF-1.'));
    assert.ok(file.includes(Buffer.from('/Filter /DCTDecode')));
    assert.ok(file.includes(Buffer.from('/Outlines')));
    assert.ok(file.includes(Buffer.from('/Info ')));
    assert.ok(file.includes(Buffer.from('/ActualText')));
    assert.match(file.subarray(-30).toString(), /%%EOF\s*$/);
    if (process.env.IMPACTGUARD_PDF_FIXTURES) {
      await writeFile(join(process.env.IMPACTGUARD_PDF_FIXTURES, fixtureName), file);
    }
    const recorded = await evaluate('pdfFixture');
    assert.deepEqual(recorded.violations, []);
    const pages = recorded.pages.map(page => page.map(item => item.text).join(' '));
    const syntax = file.toString('latin1');
    const searchable = [...syntax.matchAll(/<FEFF([0-9a-f]+)>/gi)].map(([, hex]) =>
      Buffer.from(hex, 'hex').swap16().toString('utf16le')).join(' ');
    return {text: pages.join(' '), pages, drawn: recorded.pages, syntax, searchable};
  }

  function drawnEvidenceRows(report, relationship) {
    return report.drawn.flatMap(page => {
      const header = page.find(run => run.text === 'Relationship' && page.some(evidence =>
        evidence.text === 'Evidence' && evidence.y === run.y && evidence.x > run.x));
      if (!header) return [];
      const columns = page.filter(run => run.y === header.y && run.x > header.x).sort((a, b) => a.x - b.x);
      const starts = page.filter(run => run.x === header.x && run.y > header.y && /^E\d+ · /.test(run.text));
      return starts.flatMap((start, index) => {
        if (!relationship.test(start.text)) return [];
        const end = starts[index + 1]?.y ?? Infinity;
        return [columns.map(column => {
          const lines = page.filter(run => run.x === column.x && run.y >= start.y && run.y < end);
          // Text can wrap differently with each system font. The first baseline must still align.
          return lines[0]?.y === start.y ? lines.map(run => run.text).join(' ') : '';
        })];
      });
    });
  }

  function assertEvidenceRow(report, relationship, evidence, timing) {
    const withoutSpaces = text => text.replace(/\s+/gu, '');
    assert.ok(drawnEvidenceRows(report, relationship).some(([detail, observed]) =>
      withoutSpaces(detail).includes(withoutSpaces(evidence)) && withoutSpaces(observed) === withoutSpaces(timing)),
    `Missing an aligned relationship, evidence and observation time for ${evidence}`);
  }

  const explorerDownload = 'impactguard-dependency-map.pdf';
  await choose('#component', pool.id);
  await choose('#map-confidence', 'observed');
  await until(() => evaluate(`${query('#network-plot [data-node-id="container:icon"] .map-node-icon-fallback')}?.getAttribute('visibility') === 'hidden'`),
    'The local container icon did not load');
  await click('#map-zoom-in');
  const poolCard = `#network-plot [data-node-id="${pool.id}"]`;
  await evaluate(`${query(poolCard)}.dispatchEvent(new KeyboardEvent('keydown', {key: 'ArrowDown', bubbles: true}))`);
  await evaluate(`${query('#map-diagram')}.dispatchEvent(new KeyboardEvent('keydown', {key: 'ArrowLeft', bubbles: true}))`);
  const camera = await figure();
  const cardPosition = await evaluate(`${query(poolCard)}.getAttribute('transform')`);
  await evaluate(`{
    const disclosure = document.createElement('details');
    const summary = document.createElement('summary');
    summary.textContent = 'Synthetic note';
    const hidden = document.createElement('p');
    hidden.textContent = 'fixture-closed-evidence';
    disclosure.append(summary, hidden);
    document.querySelector('#map-evidence').append(disclosure);
  }`);
  const diagram = await exportPDF('#map-download-pdf', explorerDownload, 'dependency-diagram.pdf');
  assert.match(diagram.syntax, /\/Subtype \/Link.*\/Dest/);
  assert.match(diagram.syntax, /[\d.-]+ [\d.-]+ [\d.-]+ [\d.-]+ [\d.-]+ [\d.-]+ c\n/);
  assert.match(diagram.syntax, /\/SMask/);
  assert.match(diagram.syntax, /\/Subtype \/Image \/Width 64 \/Height 64 .*\/SMask/);
  assert.match(diagram.searchable, /Résumé fixture 東京/);
  assert.doesNotMatch(diagram.searchable, /inferred-fixture/);
  assert.match(diagram.searchable, /private-credential-fixture/);
  const [firstTime, secondTime] = await evaluate(`import('/explorer.js').then(module =>
    [${JSON.stringify(capture)}, ${JSON.stringify(earlierCapture)}].map(time => module.dateText(time)))`);
  assertEvidenceRow(diagram, /^E\d+ · Résumé fixture 東京/, 'private-credential-fixture', firstTime);
  assertEvidenceRow(diagram, /^E\d+ · Résumé fixture 東京/, 'Secondary observation', secondTime);
  assert.ok(drawnEvidenceRows(diagram, /^E\d+ · icon-fixture → Example pool/)
    .some(([detail, observed, link]) => !detail && !observed && link === 'Back to diagram'));
  assert.match(diagram.text, /Synthetic note/);
  assert.doesNotMatch(diagram.text, /fixture-closed-evidence/);
  assert.match(diagram.pages[0], /Dependency Map.*Example pool.*Captured at/);
  assert.match(diagram.pages[1], /Diagram.*Current viewport at.*Page 2/);
  assert.doesNotMatch(diagram.pages[1], /Relationships in the viewport|Recorded evidence/);
  assert.equal(await figure(), camera);
  assert.equal(await evaluate(`${query(poolCard)}.getAttribute('transform')`), cardPosition);

  await click('.map-pdf-options > summary');
  assert.equal(await evaluate(`${query('#map-pdf-scope')}.offsetParent !== null`), true);
  await choose('#map-pdf-scope', 'full');
  await choose('#map-pdf-privacy', 'shared');
  const full = await exportPDF('#map-download-pdf', 'impactguard-dependency-map-full-map-share-safe.pdf', 'dependency-share-safe.pdf');
  assert.match(full.searchable, /container 1/i);
  assert.match(full.searchable, /pool 1/i);
  assert.match(full.searchable, /Filtered map overview.*Relationships in the filtered map/s);
  assert.match(full.searchable, /Age at capture.*Under 1 minute/s);
  assertEvidenceRow(full, /^E\d+ · container 1 → pool 1/i, 'Docker', 'Under 1 minute');
  assertEvidenceRow(full, /^E\d+ · container 1 → pool 1/i, 'Docker', '1 to 7 days');
  assert.match(full.searchable, /Back to diagram/);
  assert.match(full.syntax, /\/Subtype \/Link.*\/Dest/);
  assert.doesNotMatch(full.searchable + full.syntax, /Résumé fixture|Example pool|Cache member|inferred-fixture|private-(credential|host)-fixture|Synthetic note|container:test|icon-fixture/);
  assert.doesNotMatch(full.syntax, /\/SMask/);
  await choose('#map-confidence', '');
  const tiled = await exportPDF('#map-download-pdf', 'impactguard-dependency-map-full-map-share-safe.pdf', 'dependency-full-graph.pdf');
  assert.match(tiled.searchable, /Diagram detail 1 of \d.*Diagram detail 2 of \d/s);
  assert.match(tiled.searchable, /container 15/i);
  assert.doesNotMatch(tiled.searchable, /Hidden workload|inferred-fixture|private-fixture/);
  await choose('#component', network.id);
  assert.equal(await evaluate("document.querySelectorAll('#network-plot g[data-network-role=live]').length"), 1);
  const networkPDF = await exportPDF('#map-download-pdf', 'impactguard-dependency-map-full-map-share-safe.pdf', 'dependency-network-share-safe.pdf');
  assert.match(networkPDF.searchable, /Live network attachment/);
  assert.match(networkPDF.searchable, /Saved template network/);
  assert.match(networkPDF.searchable, /Unconfirmed network reference/);
  assert.match(networkPDF.searchable, /Docker dependencies/);
  assertEvidenceRow(networkPDF, /^E\d+ · container \d+ → network 1/i, 'Docker', 'Under 1 minute');
  assertEvidenceRow(networkPDF, /^E\d+ · container \d+ → network 1/i, 'Saved Docker templates', '1 to 7 days');
  assert.doesNotMatch(networkPDF.searchable + networkPDF.syntax, /private-network-(alias-)?fixture|network-id-fixture|Résumé fixture/);
  await choose('#component', extra.id);
  const storagePDF = await exportPDF('#map-download-pdf', 'impactguard-dependency-map-full-map-share-safe.pdf', 'dependency-storage-share-safe.pdf');
  const storageRelationship = /^E\d+ · container 1 → storage path 1/i;
  assertEvidenceRow(storagePDF, storageRelationship, 'Docker', 'Under 1 minute');
  assertEvidenceRow(storagePDF, storageRelationship, 'Saved Docker templates', '1 to 7 days');
  const storageReferences = [...storagePDF.searchable.matchAll(/(E\d+) · container 1 → storage path 1/gi)].map(([, ref]) => ref);
  assert.equal(new Set(storageReferences).size, 1, 'Both storage records should reference the same exported connector');
  assert.doesNotMatch(storagePDF.searchable + storagePDF.syntax, /private-(installed|template)-fixture|inferred-fixture|Résumé fixture/);
  await choose('#component', pool.id);
  await choose('#map-confidence', 'observed');
  await choose('#map-pdf-scope', 'current');
  await choose('#map-pdf-privacy', 'detailed');

  await click('#map-mode [data-map-mode=list]');
  const list = await exportPDF('#map-download-pdf', explorerDownload, 'dependency-list.pdf');
  assert.doesNotMatch(list.syntax, /\/SMask/);
  assert.match(list.text, /List .*From.*Relationship.*To.*Confidence.*Résumé fixture/);
  assert.doesNotMatch(list.text, /inferred-fixture/);
  assert.doesNotMatch(list.text, /Download PDF|Clear path highlight/);
  await click('#map-mode [data-map-mode=overview]');
  await click('#map-overview-types [data-overview-kind=container]');
  const overview = await exportPDF('#map-download-pdf', explorerDownload, 'system-overview.pdf');
  assert.doesNotMatch(overview.syntax, /\/SMask/);
  assert.match(overview.text, /System overview .*Résumé fixture/);
  assert.match(overview.text, /Resource type.*Prerequisites.*Dependents/);
  assert.doesNotMatch(overview.text, /inferred-fixture/);

  await click('#planner-tab');
  await choose('#planner-kind', 'disk');
  await click('[data-planner-action=fail_disk]');
  await until(() => evaluate(`${query('#planner-status')}.textContent === 'Simulation updated.'`), 'The disk failure fixture did not finish');
  const simulation = await exportPDF('#planner-map-download-pdf', 'impactguard-planner.pdf', 'planner-disk-failure.pdf');
  assert.equal(previewRequests, 1, 'Export should use the displayed preview without running it again');
  assert.match(simulation.text, /Maintenance Planner.*Cache member.*Simulate disk failure/s);
  assert.match(simulation.pages[0], /make the pool unavailable/);
  assert.match(simulation.text, /Simulation results/);
  assert.doesNotMatch(simulation.text, /Choose an action, then add it to the timeline/);
  const diagramPage = simulation.pages.find(page => /Simulated break.*Current viewport at/.test(page));
  assert.ok(diagramPage);
  assert.match(diagramPage, /Simulated unavailability/);
  assert.doesNotMatch(diagramPage, /Storage forecast|Simulation results|Relationships in the viewport/);
  assert.match(simulation.syntax, /\/Subtype \/Link.*\/Dest/);
  assert.match(simulation.pages[0], /Maintenance brief.*First disruption/);
  await evaluate(`{
    const original = HTMLCanvasElement.prototype.toBlob;
    HTMLCanvasElement.prototype.toBlob = function(callback) {
      HTMLCanvasElement.prototype.toBlob = original;
      callback(null);
    };
  }`);
  await click('#planner-map-download-pdf');
  await until(() => evaluate(`${query('#planner-map-pdf-status')}.textContent.includes('Could not create the PDF') &&
    !${query('#planner-map-download-pdf')}.disabled`), 'A failed PDF export should show a retryable error');
  assert.equal(previewRequests, 1);
  await click('#diagnostics-tab');
  await until(() => evaluate(`Boolean(${query('#diagnostic-preview')}.textContent)`), 'Browser-only PDF diagnostics did not load');
  const exportedDiagnostics = JSON.parse(await evaluate(`${query('#diagnostic-preview')}.textContent`));
  assert.equal(exportedDiagnostics.server_status, 'unavailable');
  assert.equal(exportedDiagnostics.browser.detail.event_counts.map_pdf_download_started, 7);
  assert.equal(exportedDiagnostics.browser.detail.event_counts.planner_pdf_download_started, 1);
  assert.equal(exportedDiagnostics.browser.detail.event_counts.planner_pdf_failed, 1);
  assert.deepEqual(runtimeErrors, []);
});

test('the Unraid navigation icon replaces fallback glyphs only for the ImpactGuard tab', {timeout: 25_000}, async t => {
  const assetPath = '/plugins/impactguard/assets/2026.12.08.99/';
  const navigationAssets = new Map(await Promise.all(['navigation.css', 'impactguard.svg'].map(async name =>
    [assetPath + name, await readFile(new URL(name, assets))],
  )));
  const visited = new Set();
  let iconRequests = 0;
  const neighboringLinks = ['/Dashboard', '/ImpactGuardStatus', '/Settings/ImpactGuard', '/ImpactGuard?status=yes'];
  const glyph = '•';
  const stockCSS = `#menu .nav-tile .nav-item { display: inline-block; }
    #menu .nav-tile .nav-item > a { display: inline-flex; align-items: center; gap: 8px; color: #373737; }
    #menu .nav-tile .nav-item.active > a { color: #7c3d12; }
    #menu .nav-tile .nav-item > a:focus-visible { outline: 2px solid currentColor; }
    #menu .nav-tile .nav-item > a::before, .outside > a::before { content: "${glyph}"; display: inline-block; font-family: Unraid;
      inline-size: .6em; block-size: .6em; border-radius: 50%; }
    html.Theme--sidebar .nav-item > a::before { font-size: 26px; }
    html.Theme--sidebar .nav-item > a[href="/ImpactGuard"]::before { content: "\\e97b"; }`;
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    const {pathname} = url;
    if (pathname === '/ImpactGuard') {
      visited.add(pathname);
      response.writeHead(200, {'Content-Type': 'text/html'});
      return response.end('<title>Native navigation destination</title>');
    }
    if (pathname === '/stock-navigation.css') {
      response.writeHead(200, {'Content-Type': 'text/css; charset=utf-8'});
      return response.end(stockCSS);
    }
    if (navigationAssets.has(pathname)) {
      const isIcon = pathname.endsWith('.svg');
      if (isIcon) iconRequests++;
      response.writeHead(200, {'Content-Type': isIcon ? 'image/svg+xml' : 'text/css'});
      return response.end(navigationAssets.get(pathname));
    }
    if (pathname !== '/nav-fixture') return response.writeHead(404).end();

    const sidebar = url.searchParams.get('layout') === 'sidebar';
    const items = ['/Dashboard', '/ImpactGuard', ...neighboringLinks.slice(1)].map(href => {
      const name = href.slice(1);
      return `<div class="nav-item${href === '/ImpactGuard' ? ' active' : ''}"><a href="${href}" onclick="initab('${href}')">${name}</a></div>`;
    }).join('');
    const tile = `<div class="nav-tile">${items}</div><div class="nav-tile right"><div class="impactguard-navigation-assets"></div></div>`;
    const theme = sidebar ? 'Theme--gray Theme--sidebar' : 'Theme--white Theme--nav-top';
    response.writeHead(200, {'Content-Type': 'text/html; charset=utf-8'});
    response.end(`<!doctype html><html class="${theme}"><head><title>Navigation fixture</title>
      <link rel="stylesheet" href="/stock-navigation.css"><link rel="stylesheet" href="${assetPath}navigation.css"></head><body>
      <div id="menu">${sidebar ? `<div id="nav-block">${tile}</div>` : tile}</div>
      <div class="outside"><a href="/ImpactGuard">ImpactGuard shortcut</a></div>
      <script>function initab(path) { window.lastNativeTask = path; }</script>
      </body></html>`);
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => {
    server.close();
    server.closeAllConnections();
  });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const address = `http://127.0.0.1:${server.address().port}`;
  const navigate = layout => cdp('Page.navigate', {url: `${address}/nav-fixture?layout=${layout}`});
  const keyboard = async (key, code) => {
    for (const type of ['keyDown', 'keyUp']) {
      await cdp('Input.dispatchKeyEvent', {type, key, code: key, windowsVirtualKeyCode: code});
    }
  };
  for (const layout of ['top', 'sidebar']) {
    await navigate(layout);
    await until(() => evaluate(`location.search === '?layout=${layout}' && document.readyState === 'complete'`), `${layout} navigation did not load`);
    const visual = await evaluate(`(() => {
      const anchor = document.querySelector('#menu a[href="/ImpactGuard"]');
      const pseudo = getComputedStyle(anchor, '::before');
      const other = [...document.querySelectorAll('a')].filter(item => item !== anchor).map(item => {
        const style = getComputedStyle(item, '::before');
        return {href: item.getAttribute('href'), content: style.content, maskImage: style.maskImage, radius: style.borderRadius};
      });
      return {maskImage: pseudo.maskImage, collapse: pseudo.display, content: pseudo.content,
        color: getComputedStyle(anchor).color, ink: pseudo.backgroundColor, width: parseFloat(pseudo.width),
        height: parseFloat(pseudo.height), radius: pseudo.borderRadius,
        assetHook: getComputedStyle(document.querySelector('.impactguard-navigation-assets')).display,
        nativeLabel: anchor.textContent, handler: anchor.getAttribute('onclick'), other};
    })()`);
    assert.ok(visual.maskImage.includes(`${address}${assetPath}impactguard.svg`), `${layout} displays the versioned SVG mask`);
    assert.notEqual(visual.collapse, 'none', `${layout} draws the masked icon`);
    assert.match(visual.content, /^"\s*"$/, `${layout} suppresses the previous font glyph`);
    assert.equal(visual.ink, visual.color, `${layout} follows the native active link color`);
    assert.ok(visual.width >= 14, `${layout} shows an icon large enough to recognize`);
    assert.equal(visual.height, visual.width, `${layout} preserves icon aspect ratio`);
    assert.equal(visual.radius, '0px', `${layout} keeps the dot styling from clipping the mask`);
    assert.equal(visual.assetHook, 'none', `${layout} hides the asset hook`);
    assert.equal(visual.nativeLabel, 'ImpactGuard');
    assert.equal(visual.handler, "initab('/ImpactGuard')");
    assert.deepEqual(visual.other, [...neighboringLinks, '/ImpactGuard'].map(href => ({href, content: `"${glyph}"`, maskImage: 'none', radius: '50%'})),
      `${layout} only styles the exact ImpactGuard menu link`);
    if (layout === 'top') {
      await until(() => iconRequests > 0, 'Chromium did not request the masked SVG');
      assert.equal(await evaluate(`(async () => {
        const icon = new Image();
        icon.src = ${JSON.stringify(assetPath + 'impactguard.svg')};
        await icon.decode();
        return icon.naturalWidth > 0 && icon.naturalHeight > 0;
      })()`), true, 'Chromium decodes the versioned icon asset');
    }
    await evaluate("document.querySelector('#menu a[href=\"/Dashboard\"]').focus()");
    await keyboard('Tab', 9);
    assert.equal(await evaluate("document.activeElement.getAttribute('href')"), '/ImpactGuard');
    assert.equal(await evaluate('document.activeElement.matches(\':focus-visible\')'), true);
    visited.delete('/ImpactGuard');
    await keyboard('Enter', 13);
    await until(() => visited.has('/ImpactGuard'), `${layout} link no longer activates with Enter`);
  }
  assert.deepEqual(runtimeErrors, []);
});

const themeCases = {
  white: {host: 'white', injected: 'black', browser: 'dark', scheme: 'light'},
  black: {host: 'black', injected: 'white', browser: 'light', scheme: 'dark'},
  azure: {host: 'azure', injected: 'gray', browser: 'dark', scheme: 'light'},
  gray: {host: 'gray', injected: 'azure', browser: 'light', scheme: 'dark'},
  fallback: {injected: 'black', browser: 'light', scheme: 'dark'},
  unknown: {injected: '', browser: 'dark'},
  invalid: {injected: 'fixture-private-theme', browser: 'light'},
  standaloneDark: {browser: 'dark', scheme: 'dark'},
  standaloneLight: {browser: 'light', scheme: 'light'},
};

// Neutral tokens exposed by the Unraid 7.4.1 palette and Black theme.
const hostThemeTokens = `:root {
  --black: #1d1b1b; --white: #ffffff;
  --gray-100: #f2f2f2; --gray-150: #e8e8e8; --gray-300: #cccccc;
  --gray-600: #404040; --gray-700: #303030; --gray-800: #212121; --gray-900: var(--black);
  --brand-orange: #ff8c2f;
}
.Theme--black { --theme-black--mild-gray-700: #262626; }`;

// Use computed colors so the assertions also cover inherited styles, SVG fill,
// and CSS color functions after the host's theme and browser preference resolve.
function readTheme() {
  const app = document.querySelector('#impactguard-app');
  const context = document.createElement('canvas').getContext('2d', {willReadFrequently: true});
  const rgb = value => {
    context.clearRect(0, 0, 1, 1);
    context.fillStyle = value;
    context.fillRect(0, 0, 1, 1);
    return Array.from(context.getImageData(0, 0, 1, 1).data, channel => channel / 255);
  };
  function background(element) {
    assertElement(element);
    const layers = [];
    for (let item = element; item; item = item.parentElement) {
      const value = rgb(getComputedStyle(item).backgroundColor);
      layers.push(value);
      if (value[3] === 1) break;
    }
    return layers.reverse().reduce((under, top) => under.map((channel, index) => top[index] * top[3] + channel * (1 - top[3])), [1, 1, 1]);
  }
  function assertElement(element) {
    if (!element) throw new Error('A required theme fixture element was missing');
  }
  const luminance = channels => channels.slice(0, 3).map(channel =>
    channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4,
  ).reduce((total, channel, index) => total + channel * [0.2126, 0.7152, 0.0722][index], 0);
  function contrast(foreground, surface) {
    const [bright, dark] = [luminance(foreground), luminance(surface)].sort((a, b) => b - a);
    return (bright + 0.05) / (dark + 0.05);
  }
  const surfaces = Object.fromEntries([
    '#impactguard-app', '.sidebar', '.main', '.topbar', '.metric', '.controls', '#node-search', '#component',
    '#map-workspace', '#map-diagram', '#graph-alternative', '#map-inspector', '#snapshot-comparison', '#comparison-base',
    '#impact-results', '.impact-row', '.impact-section', '.diagnostic-card', '#diagnostic-preview',
  ].map(selector => [selector, background(document.querySelector(selector))]));
  const list = !document.querySelector('#graph-alternative').hidden;
  const overview = !document.querySelector('#map-overview').hidden;
  const kinds = {};
  const listKinds = {};
  const overviewKinds = {};
  const checks = Object.fromEntries([
    ['.metric strong', '.metric'], ['#node-search', '#node-search'], ['#component', '#component'],
    ['#map-evidence-heading', '#map-inspector'], ['#comparison-heading', '#snapshot-comparison'],
    ['#results-heading', '#impact-results'], ['#impact-export-heading', '.impact-section'], ['#diagnostic-summary-heading', '.diagnostic-card'],
  ].map(([foreground, surface]) => [foreground, contrast(rgb(getComputedStyle(document.querySelector(foreground)).color), surfaces[surface])]));
  for (const selector of ['.diagnostic-group', '.coverage-source', '.diagnostic-preview']) {
    surfaces[selector] = background(document.querySelector(selector));
  }
  for (const label of document.querySelectorAll(
    '.diagnostic-group :is(dt, dd), .coverage-source-status, #diagnostic-download, .diagnostic-preview strong, #diagnostic-filename, #diagnostic-size',
  )) {
    checks[`${label.textContent} (${Object.keys(checks).length})`] = contrast(rgb(getComputedStyle(label).color), background(label));
  }
  if (!list && !overview) {
    const card = document.querySelector('#network-svg .map-node[data-anchor="false"]');
    assertElement(card);
    const cardSurface = rgb(getComputedStyle(card.querySelector('.map-node-box')).fill);
    surfaces['SVG node'] = cardSurface.slice(0, 3);
    const label = card.querySelector('.map-node-name');
    checks['Diagram node name'] = contrast(rgb(getComputedStyle(label).color), cardSurface);
    const selectedSurface = rgb(getComputedStyle(document.querySelector('.map-node[data-anchor="true"] .map-node-box')).fill);
    for (const node of document.querySelectorAll('#network-svg .map-node')) {
      const label = node.querySelector('.map-node-kind');
      const fill = rgb(getComputedStyle(label).fill);
      const marker = node.querySelector('.map-kind-dot');
      const nodeSurface = rgb(getComputedStyle(node.querySelector('.map-node-box')).fill);
      kinds[node.dataset.kind] = {
        color: fill,
        dot: marker ? rgb(getComputedStyle(marker).fill) : null,
        contrast: Math.min(contrast(fill, cardSurface), contrast(fill, selectedSurface)),
        surface: nodeSurface.slice(0, 3),
      };
    }
  } else if (list) {
    for (const label of document.querySelectorAll('.map-list-kind')) {
      const fill = rgb(getComputedStyle(label).color);
      listKinds[label.parentElement.dataset.kind] = {color: fill, contrast: contrast(fill, background(label))};
    }
  } else {
    for (const label of document.querySelectorAll('.map-overview-type > span')) {
      const fill = rgb(getComputedStyle(label).color);
      overviewKinds[label.parentElement.dataset.kind] = {color: fill, contrast: contrast(fill, background(label))};
    }
  }
  const links = [...document.querySelectorAll('.map-edge .edge-line')].map(line => {
    const style = getComputedStyle(line);
    return {
      confidence: line.parentElement.dataset.confidence,
      dash: style.strokeDasharray,
      contrast: contrast(rgb(style.stroke), surfaces['#map-diagram']),
    };
  });
  const logo = app.querySelector('.brand img.mark');
  assertElement(logo);
  const {width, height} = logo.getBoundingClientRect();
  return {
    scheme: getComputedStyle(app).colorScheme, surfaces, checks, links, kinds, listKinds, overviewKinds,
    logo: {path: new URL(logo.currentSrc).pathname, alt: logo.getAttribute('alt'), width, height, fit: getComputedStyle(logo).objectFit},
    browser: matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light',
    overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
    list,
  };
}

test('only active Aurora loses its injected heading on the native ImpactGuard page', {timeout: 25_000}, async t => {
  const enhancer = '/plugins/Aurora-Theme/scripts/enhance.js';
  const enhancerStyle = '/plugins/Aurora-Theme/styles/enhance.css';
  const nativeGateway = '/plugins/impactguard/api.php';
  const nativePage = await readFile(new URL('../../integrations/unraid7/web/ImpactGuard.page', import.meta.url), 'utf8');
  assert.match(nativePage, /<script defer src="<\?= \$igAssets \?>\/aurora-heading\.js"><\/script>/);
  const cases = {
    auroraDark: {theme: 'black tp-enhance', script: `${enhancer}?v=42`, gateway: nativeGateway, hidden: true},
    auroraLight: {theme: 'white tp-enhance', script: enhancer.replace('.js', '-42.js'), absolute: true,
      scriptInBody: true, gateway: nativeGateway, hidden: true},
    enhancementStyles: {theme: 'white', stylesheet: enhancerStyle, gateway: nativeGateway, hidden: true},
    disabled: {theme: 'black', gateway: nativeGateway},
    colorsOnly: {theme: 'white tp-on-impactguard', stylesheet: enhancerStyle.replace('enhance.css', 'theme.css'), gateway: nativeGateway},
    inactiveStyles: {theme: 'white', stylesheet: enhancerStyle, media: 'not all', gateway: nativeGateway},
    inactiveMarker: {theme: 'black', script: enhancer, gateway: nativeGateway},
    otherTheme: {theme: 'black tp-enhance', script: '/plugins/another-theme/scripts/enhance.js', gateway: nativeGateway},
    foreign: {theme: 'black tp-enhance', script: enhancer, foreign: true, gateway: nativeGateway},
    dashboard: {theme: 'black tp-enhance', script: enhancer, path: '/Dashboard', title: 'Dashboard'},
    standalone: {theme: 'black tp-enhance', script: enhancer, gateway: ''},
  };
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    if (await serveBrowserAsset(url.pathname, response)) return;
    if (/\/scripts\/enhance(?:-\d+)?\.js$/.test(url.pathname)) {
      response.writeHead(200, {'Content-Type': 'text/javascript'});
      return response.end('/* Synthetic host enhancer */');
    }
    if (url.pathname.startsWith('/plugins/Aurora-Theme/styles/')) {
      response.writeHead(200, {'Content-Type': 'text/css'});
      return response.end('#displaybox > .tp-heading {display: block}');
    }
    const fixture = cases[url.searchParams.get('fixture')];
    if (!fixture) return response.writeHead(404).end();
    const assetOrigin = fixture.absolute ? `http://127.0.0.1:${server.address().port}` : '';
    const script = fixture.script ? `<script defer ${fixture.foreign ? 'type="text/plain" ' : ''}src="${fixture.foreign ? 'https://example.invalid' : assetOrigin}${fixture.script}"></script>` : '';
    const stylesheet = fixture.stylesheet ? `<link rel="stylesheet" href="${fixture.stylesheet}?v=42" media="${fixture.media ?? 'all'}">` : '';
    const body = fixture.gateway === undefined ? '' : `<div id="impactguard-app" data-api-gateway="${fixture.gateway}">
      <div class="topbar"><button id="refresh" type="button">Refresh</button></div></div>`;
    response.writeHead(200, {'Content-Type': 'text/html'});
    response.end(`<!doctype html><html class="Theme--${fixture.theme}"><head>${stylesheet}${fixture.scriptInBody ? '' : script}</head><body>
      <div id="displaybox"><div class="tp-heading"><h1>${fixture.title ?? 'ImpactGuard'}</h1></div>
      <div class="content"><div class="title">Native ImpactGuard title</div><link rel="stylesheet" href="/styles.css">${body}
      <script defer src="/aurora-heading.js"></script></div></div>${fixture.scriptInBody ? script : ''}</body></html>`);
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.close(); server.closeAllConnections(); });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const isVisible = selector => evaluate(`Boolean(document.querySelector(${JSON.stringify(selector)})?.getClientRects().length)`);
  for (const [name, fixture] of Object.entries(cases)) {
    await cdp('Page.navigate', {url: `http://127.0.0.1:${server.address().port}${fixture.path ?? '/ImpactGuard'}?fixture=${name}`});
    await until(() => evaluate(`location.search === '?fixture=${name}' && document.readyState === 'complete'`), `${name} did not load`);
    assert.equal(await isVisible('#displaybox > .tp-heading'), !fixture.hidden, name);
    if (fixture.title) {
      assert.equal(await evaluate("document.querySelector('#displaybox > .tp-heading h1').textContent"), fixture.title);
    }
    assert.equal(await isVisible('#displaybox > .content > .title'), true, `${name} native title`);
    if (fixture.gateway !== undefined) assert.equal(await isVisible('#refresh'), true, `${name} refresh control`);
    if (fixture.hidden) {
      await evaluate(`{
        const heading = document.querySelector('#displaybox > .tp-heading');
        heading.replaceWith(heading.cloneNode(true));
      }`);
      assert.equal(await isVisible('#displaybox > .tp-heading'), false, `${name} reinserted heading`);
      await evaluate(fixture.stylesheet ? "document.querySelector('link[href*=\"Aurora-Theme\"]').media = 'not all'"
        : "document.documentElement.classList.remove('tp-enhance')");
      await until(() => isVisible('#displaybox > .tp-heading'), `${name} disabled without reload`);
    }
  }
  assert.deepEqual(runtimeErrors, []);
});

test('the four stock Unraid themes drive the complete workspace palette', {timeout: 45_000}, async t => {
  const html = await readFile(new URL('index.html', assets), 'utf8');
  const assetID = 'd'.repeat(64);
  const possible = {...edge, confidence: 'inferred', relation: 'requires'};
  const extraKinds = ['storage_path', 'network', 'share', 'disk', 'service'];
  const extraNodes = extraKinds.map(kind => ({id: `${kind}:fixture`, kind, name: `Fixture ${kind}`}));
  const graph = {
    ...initialGraph,
    nodes: [...initialGraph.nodes, ...extraNodes],
    edges: [edge, possible, ...extraNodes.map(node => ({...edge, from: first.id, to: node.id, relation: 'requires'}))],
  };
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    const route = url.pathname === '/gateway' ? url.searchParams.get('route') : url.pathname.split('/').at(-1);
    if (route === 'refresh') return json(response, {status: 'ok'});
    if (route === 'graph') return json(response, graph, 200, {'X-ImpactGuard-Snapshot-ID': assetID});
    if (route === 'status') return json(response, {snapshot_id: assetID, freshness: 'fresh', collected_at: capture, coverage});
    if (route === 'impact') return json(response, {snapshot_id: assetID, selected: first, scenario: 'failure',
      impacts: [{...second, classification: 'observed', depth: 1, path: [second.id, first.id], evidence: edge.evidence,
        hops: [{from: edge.from, to: edge.to, relation: edge.relation, confidence: edge.confidence}]}],
      risk: 'unknown', observed_count: 1, inferred_count: 0});
    if (route === 'diagnostics') return json(response, diagnosticSummary);
    if (url.pathname === '/native-theme.css') {
      response.writeHead(200, {'Content-Type': 'text/css'});
      return response.end(hostThemeTokens);
    }
    if (await serveBrowserAsset(url.pathname, response)) return;
    const name = url.pathname.slice(1);
    if (!Object.hasOwn(themeCases, name)) return response.writeHead(404).end();
    const fixture = themeCases[name];
    const marker = fixture.host ? `class="Theme--${fixture.host}"` : '';
    let page = Object.hasOwn(fixture, 'injected') ? nativePage(html)
      .replace('class="ig-standalone"', '').replace('data-unraid-theme=""', `data-unraid-theme="${fixture.injected}"`) : html;
    if (fixture.host) page = page.replace('<head>', '<head><link rel="stylesheet" href="/native-theme.css">');
    response.writeHead(200, {'Content-Type': 'text/html', 'Content-Security-Policy': "default-src 'self'; object-src 'none'"});
    response.end(page.replace('<html ', `<html ${marker} data-theme-fixture="${name}" `));
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => {
    server.close();
    server.closeAllConnections();
  });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const address = `http://127.0.0.1:${server.address().port}`;
  const measure = () => evaluate(`(${readTheme})()`);
  const resize = width => cdp('Emulation.setDeviceMetricsOverride', {width, height: 900, deviceScaleFactor: 1, mobile: false});
  const neutral = (surface, label) => assert.ok(Math.max(...surface) - Math.min(...surface) <= 0.045, `${label} has a tinted base surface (${surface})`);
  const openDiagnostics = async expected => {
    await evaluate("document.querySelector('#diagnostics-tab').click()");
    const environment = await until(() => evaluate(`(() => {
      const value = document.querySelector('#diagnostic-preview').textContent;
      return value ? JSON.parse(value).browser.environment : null;
    })()`), 'Diagnostics did not expose a browser environment');
    assert.equal(environment.theme, expected.scheme, 'Diagnostics follows the rendered theme');
    const theme = expected.host || expected.injected;
    assert.equal(environment.unraid_theme, ['white', 'black', 'azure', 'gray'].includes(theme) ? theme : undefined,
      'Diagnostics exports only a known stock theme');
  };
  const signatures = new Set();
  const titlePalettes = new Map();
  for (const [name, expected] of Object.entries(themeCases)) {
    await resize(1440);
    await cdp('Emulation.setEmulatedMedia', {features: [{name: 'prefers-color-scheme', value: expected.browser}]});
    await cdp('Page.navigate', {url: `${address}/${name}`});
    await until(() => evaluate(`document.documentElement.dataset.themeFixture === ${JSON.stringify(name)} &&
      document.querySelector('#selected-badge')?.textContent === 'Cache apps'`), `${name} workspace did not load`);
    await until(() => evaluate("document.querySelector('.brand img.mark')?.naturalWidth > 0"), `${name} sidebar shield did not load`);
    assert.equal(await evaluate("document.querySelector('#impactguard-app .brand').nextElementSibling?.tagName"), 'NAV',
      `${name} sidebar navigation should follow the logo directly`);
    assert.equal(await evaluate("Boolean(document.getElementById('workspace-name'))"), false, `${name} workspace badge should be absent`);
    await openDiagnostics({...expected, scheme: await evaluate("getComputedStyle(document.querySelector('#impactguard-app')).colorScheme")});
    const diagnosticDesktop = await measure();
    for (const selector of ['.diagnostic-group', '.coverage-source', '.diagnostic-preview']) {
      neutral(diagnosticDesktop.surfaces[selector], `${name} ${selector}`);
    }
    for (const [selector, ratio] of Object.entries(diagnosticDesktop.checks)) {
      assert.ok(ratio >= 4.5, `${name} ${selector} text has ${ratio.toFixed(2)}:1 contrast`);
    }
    await evaluate("document.querySelector('#explorer-tab').click()");
    const desktop = await measure();
    const logoPath = Object.hasOwn(expected, 'injected') ? nativeShieldPath : '/impactguard.png';
    assert.deepEqual(desktop.logo, {path: logoPath, alt: '', width: 30, height: 30, fit: 'contain'}, name);
    assert.equal(desktop.browser, expected.browser, name);
    if (expected.scheme) assert.equal(desktop.scheme, expected.scheme, name);
    else assert.match(desktop.scheme, /^(light|dark)$/, name);
    assert.equal(desktop.overflow, 0, `${name} overflows desktop`);
    assert.equal(desktop.list, false, `${name} opens desktop diagram`);
    for (const [selector, surface] of Object.entries(desktop.surfaces)) neutral(surface, `${name} ${selector}`);
    for (const [selector, ratio] of Object.entries(desktop.checks)) assert.ok(ratio >= 4.5, `${name} ${selector} text has ${ratio.toFixed(2)}:1 contrast`);
    const categoryColors = ['container', 'storage_path', 'network', 'share', 'pool', 'disk'].map(kind => {
      const sample = desktop.kinds[kind];
      assert.ok(sample, `${name} is missing the ${kind} title`);
      assert.ok(sample.contrast >= 4.5, `${name} ${kind} title has ${sample.contrast.toFixed(2)}:1 contrast`);
      if (sample.dot) assert.deepEqual(sample.dot, sample.color, `${name} ${kind} dot must match its title`);
      neutral(sample.surface, `${name} ${kind} card`);
      return sample.color.join(',');
    });
    assert.equal(new Set(categoryColors).size, 6, `${name} category titles must use six distinct colors`);
    assert.deepEqual(desktop.kinds.service.color, desktop.kinds.service.dot, `${name} unstyled kind retains its matching dot`);
    assert.ok(!categoryColors.includes(desktop.kinds.service.color.join(',')), `${name} unstyled kind keeps the neutral color`);
    const palette = categoryColors.join('|');
    if (titlePalettes.has(desktop.scheme)) assert.equal(palette, titlePalettes.get(desktop.scheme));
    else titlePalettes.set(desktop.scheme, palette);
    const observed = desktop.links.find(link => link.confidence === 'observed');
    const inferred = desktop.links.find(link => link.confidence === 'inferred');
    assert.equal(observed?.dash, 'none', `${name} observed links remain solid`);
    assert.ok(inferred && inferred.dash !== 'none', `${name} inferred links remain dashed`);
    for (const link of [observed, inferred]) assert.ok(link.contrast >= 3, `${name} ${link.confidence} link has ${link.contrast.toFixed(2)}:1 contrast`);
    if (expected.host) signatures.add(JSON.stringify(desktop.surfaces));
    if (expected.host) {
      await resize(390);
      await until(() => evaluate("!document.querySelector('#graph-alternative').hidden"), `${name} did not switch to List at phone width`);
      const phone = await measure();
      assert.deepEqual(phone.logo, {...desktop.logo, width: 24, height: 24}, name);
      assert.equal(phone.scheme, desktop.scheme, name);
      assert.equal(phone.overflow, 0, `${name} overflows phone`);
      for (const kind of ['container', 'storage_path', 'network', 'share', 'pool', 'disk']) {
        assert.deepEqual(phone.listKinds[kind]?.color, desktop.kinds[kind].color, `${name} must reuse the diagram color for ${kind}`);
        assert.ok(phone.listKinds[kind].contrast >= 4.5, `${name} ${kind} list label does not have 4.5:1 contrast`);
      }
      await evaluate("document.querySelector('[data-map-mode=overview]').click()");
      const inventory = await measure();
      assert.equal(inventory.overflow, 0, `${name} overview overflows phone`);
      for (const kind of ['container', 'storage_path', 'network', 'share', 'pool', 'disk']) {
        assert.deepEqual(inventory.overviewKinds[kind]?.color, desktop.kinds[kind].color, `${name} overview type color differs for ${kind}`);
        assert.ok(inventory.overviewKinds[kind].contrast >= 4.5, `${name} ${kind} overview label does not have 4.5:1 contrast`);
      }
    }
  }
  assert.equal(signatures.size, 4, 'The four stock theme palettes render distinctly');
  assert.notEqual(titlePalettes.get('light'), titlePalettes.get('dark'), 'Resource title colors adapt to light and dark themes');
  await resize(1440);
  await cdp('Emulation.setEmulatedMedia', {features: [{name: 'prefers-color-scheme', value: 'dark'}]});
  await cdp('Emulation.setScriptExecutionDisabled', {value: true});
  await cdp('Page.navigate', {url: `${address}/white`});
  const initialScheme = await until(() => evaluate(`document.documentElement.dataset.themeFixture === 'white' &&
    document.readyState === 'complete' && getComputedStyle(document.querySelector('#impactguard-app')).colorScheme`), 'Static white theme did not render');
  assert.equal(initialScheme, 'light', 'Host theme applies before app startup');
  assert.deepEqual(runtimeErrors, []);
});

test('missing storage paths show observed dependents and keep identities out of diagnostics', {timeout: 30_000}, async t => {
  const html = nativePage(await readFile(new URL('index.html', assets), 'utf8'));
  const capturedAt = new Date().toISOString();
  const running = {id: 'container:private-running', name: 'Private running <img>', kind: 'container', attributes: {state: 'running'}};
  const stopped = {id: 'container:private-stopped', name: 'Private stopped fixture', kind: 'container', attributes: {state: 'exited'}};
  const template = {id: 'template:private', name: 'Private restore fixture', kind: 'docker_template'};
  const guest = {id: 'vm:private-saved', name: 'Private guest fixture', kind: 'vm', attributes: {state: 'running'}};
  const pathNode = (id, name, attributes) => ({id: `path:${id}`, name: `/mnt/user/${name}`, kind: 'storage_path', attributes});
  const livePath = pathNode('live', 'private-live-fixture', {storage_resolution: 'missing'});
  const savedPath = pathNode('saved', 'private-saved-fixture', {storage_resolution: 'virtual_share', storage_share_backing_reason: 'path_missing'});
  const nextBootDisk = pathNode('saved-vm', 'private-next-boot.img', {storage_resolution: 'missing'});
  const unlinked = pathNode('unlinked', 'private-unlinked-fixture', {storage_resolution: 'missing'});
  const present = pathNode('present', 'private-present-fixture', {storage_resolution: 'virtual_share',
    storage_backing_reported: '1', storage_backing_candidates: '1'});
  const mount = (from, to, relation = 'mounts', confidence = 'observed') => ({...edge, from, to, relation, confidence});
  const edges = [
    mount(running.id, livePath.id), mount(stopped.id, livePath.id), mount(template.id, livePath.id, 'configured_for'),
    mount(template.id, savedPath.id, 'configured_for'), mount(running.id, unlinked.id, 'mounts', 'inferred'),
    mount(guest.id, nextBootDisk.id, 'configured_for'),
    mount(running.id, present.id),
  ];
  let dockerStatus = 'complete';
  let snapshotID = 'c'.repeat(64);
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    if (await serveBrowserAsset(url.pathname, response)) return;
    const rows = [{source: 'docker', status: dockerStatus}, {source: 'libvirt', status: 'complete'},
      {source: 'storage-path-resolution', status: 'partial'}];
    switch (url.searchParams.get('route')) {
      case 'refresh':
        return json(response, {status: 'ok'});
      case 'graph':
        return json(response, {...initialGraph, collected_at: capturedAt, coverage: rows,
          nodes: [livePath, savedPath, nextBootDisk, unlinked, present, running, stopped, template, guest], edges},
        200, {'X-ImpactGuard-Snapshot-ID': snapshotID});
      case 'status':
        return json(response, {snapshot_id: snapshotID, coverage: rows, captured_at: capturedAt, capture_freshness: 'fresh'});
      case 'diagnostics': {
        const templateBucket = dockerStatus === 'complete' ? 'saved_template_only' : 'saved_template_unverified';
        return json(response, {...diagnosticSummary, inventory_detail: {...diagnosticSummary.inventory_detail,
          storage_paths: {missing_path_consumers: {
            running_container: 1, [templateBucket]: 1, vm: 1, no_workload_reference: 1, 'private-counter-fixture': 3,
          }},
        }});
      }
      default:
        return response.writeHead(200, {'Content-Type': 'text/html'}).end(html);
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.close(); server.closeAllConnections(); });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const click = selector => evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);
  const pathRow = name => `[...document.querySelectorAll('#diagnostic-storage-path-details .diagnostic-coverage-detail-list > li')].find(row => row.querySelector('code').textContent.endsWith(${JSON.stringify(name)}))`;
  await cdp('Emulation.setDeviceMetricsOverride', {width: 1440, height: 900, deviceScaleFactor: 1, mobile: false});
  await cdp('Page.navigate', {url: `http://127.0.0.1:${server.address().port}/`});
  await until(() => evaluate("!document.querySelector('#diagnostic-storage-path-details').hidden"), 'Path findings did not load');
  await click('#diagnostics-tab');
  await click('#diagnostic-storage-path-details summary');
  await until(() => evaluate(`Boolean(${pathRow('private-live-fixture')})`), 'Missing paths did not render');
  assert.match(await evaluate(`${pathRow('private-live-fixture')}.textContent`), /Running container.*Stopped container.*Saved Docker template/);
  assert.equal(await evaluate(`${pathRow('private-live-fixture')}.querySelectorAll('button').length`), 3);
  assert.equal(await evaluate(`${pathRow('private-live-fixture')}.querySelector('img')`), null);
  assert.match(await evaluate(`${pathRow('private-saved-fixture')}.textContent`), /Saved template only/);
  assert.match(await evaluate(`${pathRow('private-next-boot.img')}.textContent`), /Saved VM disk assignment/);
  assert.match(await evaluate(`${pathRow('private-unlinked-fixture')}.textContent`), /No observed workload references/);
  await until(() => evaluate("Boolean(document.querySelector('#diagnostic-preview').textContent)"), 'Sanitized export did not load');
  const bundle = await evaluate("document.querySelector('#diagnostic-preview').textContent");
  assert.deepEqual(JSON.parse(bundle).server.inventory_detail.storage_paths.missing_path_consumers, {
    running_container: 1, saved_template_only: 1, vm: 1, no_workload_reference: 1,
  });
  assert.doesNotMatch(bundle, /(?:private-|Private running|Private stopped|Private restore|Private guest)/);

  await evaluate(`${pathRow('private-live-fixture')}.querySelector('button').click()`);
  assert.equal(await evaluate("document.querySelector('#explorer-tab').getAttribute('aria-selected')"), 'true');
  assert.equal(await evaluate("document.querySelector('#component').value"), running.id);
  assert.equal(await evaluate("document.activeElement.dataset.nodeId"), running.id);
  dockerStatus = 'partial';
  snapshotID = 'd'.repeat(64);
  await click('#refresh');
  await until(() => evaluate("!document.querySelector('#refresh').disabled"), 'Partial Docker capture did not reload');
  await click('#diagnostics-tab');
  assert.match(await evaluate(`${pathRow('private-saved-fixture')}.textContent`), /Saved Docker template/);
  assert.doesNotMatch(await evaluate(`${pathRow('private-saved-fixture')}.textContent`), /Saved template only/);
  assert.deepEqual(runtimeErrors, []);
});

test('Findings groups confirmed issues and updates storage evidence independently of Docker', {timeout: 30_000}, async t => {
  const capturedAt = new Date().toISOString();
  let id = 'a'.repeat(64);
  let storageChanging = false;
  let dockerStale = false;
  let graphReads = 0;
  let refreshes = 0;
  let activityReads = 0;
  const listeners = new Set();
  const signal = () => { for (const listener of listeners) listener.write('data: ready\n\n'); };
  const running = {id: 'container:finding-a', kind: 'container', name: 'Private finding <img src=x> workload',
    attributes: {state: 'running'}};
  const peer = {id: 'container:finding-b', kind: 'container', name: 'Private finding peer', attributes: {state: 'running'}};
  const stopped = {id: 'container:finding-c', kind: 'container', name: 'Stopped control service', attributes: {state: 'exited'}};
  const template = {id: 'template:finding-template', kind: 'docker_template', name: 'Saved control template'};
  const path = {id: 'path:finding-missing', kind: 'storage_path', name: '/mnt/user/appdata/private-finding-path',
    attributes: {storage_resolution: 'missing'}};
  const savedPath = {id: 'path:finding-saved', kind: 'storage_path', name: '/mnt/user/appdata/saved-only-control',
    attributes: {storage_resolution: 'missing'}};
  const shared = {id: 'path:finding-virtual', kind: 'storage_path', name: '/mnt/user/media/virtual-control',
    attributes: {storage_resolution: 'virtual_share', storage_share_backing_reason: 'multiple_locations'}};
  const missingNetwork = {id: 'docker-network:' + '1'.repeat(64), kind: 'network', name: 'private-finding-network',
    attributes: {namespace: 'docker', docker_network_inventory: 'missing', docker_network_observed_at: capturedAt}};
  const knownNetwork = {id: 'docker-network:' + '2'.repeat(64), kind: 'network', name: 'available-network-control',
    attributes: {namespace: 'docker', docker_network_inventory: 'present', docker_network_observed_at: capturedAt}};
  function connect(from, to, relation = 'mounts', confidence = 'observed') {
    const evidence = [{source: 'docker inspect', detail: 'Synthetic Docker configuration.', observed_at: capturedAt}];
    if (to === missingNetwork) {
      evidence.push({source: 'Docker unresolved network reference',
        detail: 'The stored network ID is absent from the current Docker network inventory.', observed_at: capturedAt});
    }
    return {from: from.id, to: to.id, relation, confidence, evidence};
  }
  const nodes = [running, peer, stopped, template, path, savedPath, shared, missingNetwork, knownNetwork];
  const edges = [
    connect(running, path), connect(peer, path), connect(stopped, savedPath), connect(template, savedPath, 'configured_for'),
    connect(running, shared), connect(running, missingNetwork, 'configured_for'), connect(peer, missingNetwork, 'configured_for'),
    connect(running, knownNetwork, 'configured_for'), connect(running, savedPath, 'mounts', 'inferred'),
  ];
  function sourceRows() {
    return [
      {source: 'docker', status: 'complete', stale: dockerStale, observed_at: capturedAt},
      {source: 'storage-path-resolution', status: 'complete', stale: storageChanging, observed_at: capturedAt},
      {source: 'unraid-storage', status: 'complete', stale: storageChanging, observed_at: capturedAt},
      {source: 'libvirt', status: 'unavailable', reason: 'vm_manager_disabled'},
    ];
  }
  const html = nativePage(await readFile(new URL('index.html', assets), 'utf8'))
    .replace('data-activity-enabled=""', 'data-activity-enabled="true"')
    .replace('data-refresh-events=""', 'data-refresh-events="/sub/impactguard-capture"');
  const server = createServer(async (request, response) => {
    const {pathname, searchParams} = new URL(request.url, 'http://localhost');
    if (await serveBrowserAsset(pathname, response)) return;
    if (pathname === '/') return response.writeHead(200, {'Content-Type': 'text/html'}).end(html);
    if (pathname === '/sub/impactguard-capture') {
      response.writeHead(200, {'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache'});
      response.write(': connected\n\n');
      listeners.add(response);
      response.on('close', () => listeners.delete(response));
      return;
    }
    const headers = {'X-ImpactGuard-Snapshot-ID': id};
    switch (searchParams.get('route')) {
      case 'refresh':
        refreshes++;
        return json(response, {status: 'ok'});
      case 'graph':
        graphReads++;
        return json(response, {schema_version: '1.0', origin: 'unraid-host', collected_at: capturedAt,
          nodes, edges, coverage: sourceRows()}, 200, headers);
      case 'status':
        return json(response, {snapshot_id: id, collected_at: capturedAt, capture_freshness: 'fresh',
          freshness: storageChanging || dockerStale ? 'stale' : 'fresh', age_seconds: 0,
          coverage: sourceRows(), storage_changing: storageChanging}, 200, headers);
      case 'activity':
        activityReads++;
        return json(response, {snapshot_id: id, mover: storageChanging ? 'active' : 'idle', pending_storage: storageChanging});
      case 'diagnostics': return json(response, diagnosticSummary);
      default: return response.writeHead(404).end();
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.close(); server.closeAllConnections(); });

  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const query = selector => `document.querySelector(${JSON.stringify(selector)})`;
  const click = selector => evaluate(`${query(selector)}.click()`);
  const content = selector => evaluate(`${query(selector)}.textContent`);
  const card = kind => `#findings-results .finding-card[data-finding-kind="${kind}"]`;
  const count = selector => evaluate(`document.querySelectorAll(${JSON.stringify(selector)}).length`);
  await cdp('Emulation.setDeviceMetricsOverride', {width: 1440, height: 950, deviceScaleFactor: 1, mobile: false});
  await cdp('Page.navigate', {url: `http://127.0.0.1:${server.address().port}/`});
  await until(async () => listeners.size && activityReads && Number(await content('#node-count')) === nodes.length,
    'Native Findings capture did not load');
  const startupGraphReads = graphReads;
  await click('#findings-tab');
  await until(() => count(card('storage')), 'Findings did not recognize the confirmed missing mount');
  assert.equal(await count(card('storage')), 1, 'A shared missing path should have one grouped card');
  assert.equal(await count(`${card('storage')} .finding-workload-link`), 2);
  assert.equal(await count(card('network')), 1, 'A verified absent network should have one grouped card');
  assert.equal(await count(`${card('network')} .finding-workload-link`), 2);
  assert.match(await content(card('storage')), /Missing storage path.*private-finding-path/s);
  assert.match(await content(card('network')), /Configured Docker network missing.*private-finding-network/s);
  assert.doesNotMatch(await content('#findings-results'), /saved-only-control|virtual-control|available-network-control|Stopped control|Saved control/);
  assert.match(await content('#findings-results'), /Private finding <img src=x> workload/);
  assert.equal(await count('#findings-results img[src="x"]'), 0);
  assert.equal(graphReads, startupGraphReads, 'Findings should use the capture already available in the workspace');
  assert.equal(refreshes, 1, 'Opening Findings must not start a native capture');

  const selectFindingType = value => evaluate(`{
    const select = ${query('.findings-filter select')};
    select.value = ${JSON.stringify(value)};
    select.dispatchEvent(new Event('change'));
  }`);
  await selectFindingType('network');
  assert.equal(await count(card('storage')), 0);
  assert.equal(await count(card('network')), 1);
  await selectFindingType('all');
  await click(`${card('storage')} .finding-target-link`);
  assert.equal(await evaluate(`${query('#explorer-tab')}.getAttribute('aria-selected')`), 'true');
  assert.equal(await evaluate(`${query('#component')}.value`), path.id);
  await click('#findings-tab');
  storageChanging = true;
  signal();
  await until(async () => (await count(card('storage'))) === 0, 'Mover proof invalidation did not withdraw missing path claim');
  assert.equal(await count(card('network')), 1, 'Storage maintenance should not invalidate current Docker inventory');
  storageChanging = false;
  signal();
  await until(() => count(card('storage')), 'A current storage report did not restore the verified path finding');
  assert.equal(graphReads, startupGraphReads, 'A same-capture status change should not load another graph');

  await cdp('Emulation.setDeviceMetricsOverride', {width: 320, height: 850, deviceScaleFactor: 1, mobile: false});
  assert.equal(await evaluate('document.documentElement.scrollWidth'), await evaluate('document.documentElement.clientWidth'));
  dockerStale = true;
  id = 'b'.repeat(64);
  await click('#refresh');
  await until(async () => graphReads > startupGraphReads && (await count('#findings-results .finding-card')) === 0,
    'Retained stale Docker evidence must not produce verified workload findings');
  await click('#diagnostics-tab');
  await until(async () => (await content('#diagnostic-status')).includes('ready'), 'Diagnostics did not load after Findings');
  assert.doesNotMatch(await content('#diagnostic-preview'), /private-finding-|Private finding |container:finding-|docker-network:[12]{64}/);
  assert.deepEqual(runtimeErrors, []);
});

test('Diagnostics keeps coverage, counts and age on one capture across a publication', async t => {
  const firstID = 'a'.repeat(64);
  const nextID = 'b'.repeat(64);
  const openedAt = Date.now();
  const views = [
    {id: firstID, collectedAt: new Date(openedAt - 51_000).toISOString(), age: 51, status: 'partial', nodes: 2},
    {id: nextID, collectedAt: new Date(openedAt).toISOString(), age: 0, status: 'complete', nodes: 3},
  ];
  let active = views[0];
  let statusReads = 0;
  let diagnosticsReads = 0;
  let sourceExpired = false;
  const html = nativePage(await readFile(new URL('index.html', assets), 'utf8'));
  const server = createServer(async (request, response) => {
    const {pathname, searchParams} = new URL(request.url, 'http://localhost');
    if (await serveBrowserAsset(pathname, response)) return;
    if (pathname === '/') return response.end(html);
    const headers = {'X-ImpactGuard-Snapshot-ID': active.id};
    const coverage = [{source: 'docker', status: active.status, observed_at: active.collectedAt}];
    switch (searchParams.get('route')) {
      case 'refresh': return json(response, {status: 'ok'});
      case 'graph': return json(response, {...initialGraph, origin: 'unraid-host', snapshot_id: active.id,
        collected_at: active.collectedAt, coverage}, 200, headers);
      case 'status':
        statusReads++;
        return json(response, {snapshot_id: active.id, collected_at: active.collectedAt, age_seconds: active.age,
          capture_freshness: 'fresh', coverage}, 200, headers);
      case 'impact': return json(response, {selected: first, snapshot_id: active.id, scenario: 'failure',
        capture_freshness: 'fresh', risk: 'low', impacts: []}, 200, headers);
      case 'diagnostics': {
        if (searchParams.get('workspace') !== '1') return json(response, {}, 400);
        const opened = active;
        active = views[1];
        diagnosticsReads++;
        if (opened.id === nextID) coverage.push({source: 'storage-path-resolution', status: 'complete',
          observed_at: new Date(openedAt - 897_000).toISOString(), stale: sourceExpired});
        return json(response, {support: {...diagnosticSummary,
          snapshot: {...diagnosticSummary.snapshot, freshness: sourceExpired ? 'stale' : 'fresh',
            coverage_state: sourceExpired ? 'partial' : opened.status, age: 'under_1m'},
          coverage: coverage.map(row => ({...row, age: 'under_1m', count: opened.nodes})),
          inventory: {...diagnosticSummary.inventory, node_count: opened.nodes},
          inventory_detail: {...diagnosticSummary.inventory_detail,
            storage_paths: {file_checks: sourceExpired ? {stale: 1} : {complete: 1},
              ...(!sourceExpired ? {file_placements: {unique_on_pools: 'one', unique_elsewhere: 'none',
                multiple: 'none', unverified: 'none'}} : {})},
          },
        }, collected_at: opened.collectedAt, age_seconds: sourceExpired ? 5 : opened.age, coverage, snapshot_id: opened.id});
      }
      default: return response.writeHead(404).end();
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.close(); server.closeAllConnections(); });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const read = selector => evaluate(`document.querySelector(${JSON.stringify(selector)}).textContent`);
  const click = selector => evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);
  const preview = async () => JSON.parse(await read('#diagnostic-preview'));
  await cdp('Page.navigate', {url: `http://127.0.0.1:${server.address().port}/`});
  await until(async () => (await read('#node-count')) === '2' && (await read('#refresh')) === 'Refresh',
    'Initial capture did not load');
  const initialStatusReads = statusReads;
  await click('#diagnostics-tab');
  await until(async () => (await read('#diagnostic-status')).includes('ready'), 'The paired diagnostics did not load');
  assert.equal(active.id, nextID);
  assert.equal(statusReads, initialStatusReads, 'Diagnostics must use its paired coverage');
  assert.match(await read('#coverage-list'), /Dockerpartial/);
  assert.match(await read('#diagnostic-inventory'), /Components2/);
  assert.equal((await preview()).server.coverage[0].status, 'partial');
  assert.equal((await preview()).server.inventory.node_count, 2);
  await click('#explorer-tab');
  await evaluate(`{ const future = Date.now() + 9_000; Date.now = () => future; }`);
  await click('#diagnostics-tab');
  await until(async () => diagnosticsReads === 2 && (await read('#diagnostic-status')).includes('ready'),
    'The first capture’s age did not expire its support preview');
  assert.equal(statusReads, initialStatusReads);
  assert.match(await read('#coverage-list'), /Dockercomplete/);
  assert.match(await read('#diagnostic-inventory'), /Components3/);
  assert.equal((await preview()).server.inventory.node_count, 3);
  assert.ok((await preview()).server.inventory_detail.storage_paths.file_placements);
  await evaluate(`{
    const createObjectURL = URL.createObjectURL;
    URL.createObjectURL = function (blob) {
      if (blob.type === 'application/json') window.fixtureSupportDownload = blob;
      return createObjectURL.call(this, blob);
    };
    const future = Date.now() + 5_000;
    Date.now = () => future;
  }`);
  sourceExpired = true;
  await click('#diagnostic-download');
  await until(() => evaluate('Boolean(window.fixtureSupportDownload)'), 'The support file did not download after rechecking its source');
  assert.equal(diagnosticsReads, 3, 'Source expiry must revalidate before the still-fresh capture expires');
  assert.equal(statusReads, initialStatusReads, 'Source expiry must still use the paired Diagnostic response');
  const downloaded = await evaluate('window.fixtureSupportDownload.text()');
  assert.equal(downloaded, await read('#diagnostic-preview'));
  const currentSupport = JSON.parse(downloaded).server;
  assert.ok(currentSupport.coverage.find(row => row.source === 'storage-path-resolution').stale);
  assert.equal(currentSupport.inventory_detail.storage_paths.file_placements, undefined);
  const text = await read('#diagnostic-preview');
  for (const view of views) {
    assert.ok(!text.includes(view.id));
    assert.ok(!text.includes(view.collectedAt));
  }
  assert.deepEqual(runtimeErrors, []);
});

test('An open Diagnostics preview rechecks paired evidence and downloads anonymous fallback if revalidation fails', async t => {
  const appID = 'a'.repeat(64);
  const captureTime = Date.now();
  const capturedAt = new Date(captureTime).toISOString();
  const observedAt = new Date(captureTime - 897_000).toISOString();
  const appCoverage = [{source: 'docker', status: 'complete', observed_at: capturedAt}];
  let diagnoseReads = 0;
  const html = nativePage(await readFile(new URL('index.html', assets), 'utf8'));
  const server = createServer(async (request, response) => {
    const {pathname, searchParams} = new URL(request.url, 'http://localhost');
    if (await serveBrowserAsset(pathname, response)) return;
    if (pathname === '/') return response.end(html);
    const headers = {'X-ImpactGuard-Snapshot-ID': appID};
    switch (searchParams.get('route')) {
      case 'refresh': return json(response, {status: 'ok'});
      case 'graph': return json(response, {...initialGraph, origin: 'unraid-host', snapshot_id: appID,
        collected_at: capturedAt, coverage: appCoverage}, 200, headers);
      case 'status': return json(response, {snapshot_id: appID, collected_at: capturedAt, age_seconds: 0,
        capture_freshness: 'fresh', coverage: appCoverage}, 200, headers);
      case 'impact': return json(response, {selected: first, snapshot_id: appID, scenario: 'failure',
        capture_freshness: 'fresh', risk: 'low', impacts: []}, 200, headers);
      case 'diagnostics': {
        diagnoseReads++;
        if (diagnoseReads > 1) return json(response, {}, 503);
        const storageCoverage = [{source: 'storage-path-resolution', status: 'complete', observed_at: observedAt}];
        return json(response, {support: {...diagnosticSummary, snapshot: {...diagnosticSummary.snapshot,
          freshness: 'fresh', capture_freshness: 'fresh', coverage_state: 'complete', age: 'under_1m'},
          inventory_detail: {...diagnosticSummary.inventory_detail, storage_paths: {
            file_checks: {complete: 1}, file_placements: {unique_on_pools: 'one', unique_elsewhere: 'none',
              multiple: 'none', unverified: 'none'},
          }},
          coverage: storageCoverage.map(row => ({...row, age: '1m_to_15m', count: 1})),
        }, coverage: storageCoverage, collected_at: capturedAt, age_seconds: 0});
      }
      default: return response.writeHead(404).end();
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.close(); server.closeAllConnections(); });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const read = selector => evaluate(`document.querySelector(${JSON.stringify(selector)}).textContent`);
  const click = selector => evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);
  const preview = async () => JSON.parse(await read('#diagnostic-preview'));
  await cdp('Page.navigate', {url: `http://127.0.0.1:${server.address().port}/`});
  await until(async () => (await read('#node-count')) === '2' && (await read('#refresh')) === 'Refresh', 'Initial capture failed');
  await click('#diagnostics-tab');
  await until(async () => (await read('#diagnostic-status')).includes('ready'), 'Initial support file failed');
  assert.match(await read('#snapshot-freshness'), /Fresh capture · Complete coverage/);
  assert.equal((await preview()).server.coverage[0].stale, false);
  assert.ok((await preview()).server.inventory_detail.storage_paths.file_placements);
  await evaluate(`{
    const original = URL.createObjectURL;
    URL.createObjectURL = function (blob) {
      if (blob.type === 'application/json') window.fixtureDownload = blob;
      return original.call(this, blob);
    };
  }`);
  await click('#diagnostic-file summary');
  await until(async () => diagnoseReads === 2 && (await read('#diagnostic-status')).includes('Server diagnostics are unavailable'),
    'The open preview did not recheck its independently expiring source');
  const fallback = await read('#diagnostic-preview');
  assert.equal((await preview()).server, null);
  assert.match(fallback, /server_diagnostics_unavailable/);
  assert.doesNotMatch(fallback, /file_placements|file_checks|snapshot_id/);
  assert.ok(!fallback.includes(capturedAt) && !fallback.includes(observedAt));
  await click('#diagnostic-download');
  assert.equal(await evaluate('window.fixtureDownload.text()'), fallback);
  assert.equal(diagnoseReads, 2, 'Fallback download must not silently serve or refetch the expired report');
  assert.deepEqual(runtimeErrors, []);
});

test('impact explorer works with Chromium and the native gateway contract', {timeout: 35_000}, async t => {
  const html = await readFile(new URL('index.html', assets), 'utf8');
  const gated = nativePage(html);
  let holdImpact = false;
  let staleResponse;
  let releaseStartupRefresh;
  let refreshRequests = 0;
  let refreshCount = 0;
  let refreshStatus = 200;
  let snapshotID = 'a'.repeat(64);
  let useChangedImpactID = false;
  let omitImpactID = false;
  let diagnosticMode = 'available';
  let diagnosticReads = 0;
  let coverageMode = 'available';
  const detail = 'Fixture local collector detail <b>unescaped text</b>';
  const privatePath = {id: 'storage-path:local-coverage', kind: 'storage_path', name: '/mnt/user/<img>private-path-fixture',
    attributes: {storage_resolution: 'virtual_share', storage_share_backing_reason: 'multiple_locations'}};
  const matchedPath = {id: 'storage-path:matched-coverage', kind: 'storage_path', name: '/mnt/user/matched-share-fixture',
    attributes: {storage_resolution: 'virtual_share', storage_backing_reported: '1', storage_backing_candidates: '1'}};
  const nonStoragePath = {id: 'storage-path:system-coverage', kind: 'storage_path', name: '/dev/system-path-fixture',
    attributes: {storage_resolution: 'unresolved', storage_unresolved_reason: 'outside_managed_storage'}};
  const privateTemplate = 'my-private-template-fixture.xml';
  const templateCoverage = {source: 'docker-templates', status: 'partial',
    template_issues: [{file: privateTemplate, reasons: ['docker_template_xml_invalid']}]};
  let failGraph = false;
  let noSavedGraph = false;
  let captureExpired = false;
  let additionalComponent;
  let scopedCoverageMode = 'legacy';
  const localCoverage = () => coverage.map(row => {
    if (row.source === 'Docker') return {source: 'docker', status: 'partial', stale: true, detail, last_success_at: capture};
    if (row.source === 'libvirt' && refreshCount >= 2) return {...row, reason: 'vm_service_unreachable'};
    return row;
  });
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    const route = url.searchParams.get('route');
    try {
      if (url.pathname === '/gateway') {
        if (route === 'graph') {
          if (failGraph) return json(response, {error: diagnosticsSecret}, 503);
          if (noSavedGraph) return json(response, {...initialGraph, origin: 'unavailable', nodes: [], edges: []});
          const graph = {...initialGraph, nodes: [...initialGraph.nodes, privatePath, matchedPath, nonStoragePath,
            ...(additionalComponent ? [additionalComponent] : [])],
            coverage: [...coverage, templateCoverage]};
          return json(response, graph, 200, {'X-ImpactGuard-Snapshot-ID': snapshotID});
        }
        if (route === 'status') {
          if (coverageMode === 'failure') return json(response, {error: diagnosticsSecret}, 503);
          if (coverageMode === 'no-capture') {
            return json(response, {origin: 'unavailable', collected_at: '1970-01-01T00:00:00Z', capture_freshness: 'unknown', coverage: []});
          }
          return json(response, {snapshot_id: snapshotID, freshness: 'stale', capture_freshness: refreshCount ? 'fresh' : 'stale',
            collected_at: capture, coverage: localCoverage()});
        }
        if (route === 'impact') {
          const selected = url.searchParams.get('node') === first.id ? first : second;
          const impacts = selected === first ? [{...second, classification: 'observed', depth: 1, path: [second.id, first.id],
            hops: [{from: edge.from, to: edge.to, relation: edge.relation, confidence: edge.confidence}], evidence: edge.evidence}] : null;
          const report = {
            ...(omitImpactID ? {} : {snapshot_id: useChangedImpactID ? 'external-update' : snapshotID}), selected, impacts, risk: 'low', risk_score: 0,
            scenario: url.searchParams.get('scenario'), collected_at: capture,
            freshness: 'stale', capture_freshness: !refreshCount || captureExpired ? 'stale' : 'fresh', coverage,
            observed_count: impacts?.length ?? 0, inferred_count: 0, warnings: [privateEvidence],
            assessment: {mechanism: 'availability_loss', assumption: 'A prerequisite becomes unavailable.', manual_checks: ['Review direct consumers.']},
            findings: [{rule_id: 'IG-STORAGE-002', kind: 'unverified_storage_path', severity: 'warning', check_status: 'unknown',
              component_ids: [second.id], evidence: [{source: 'Private source label', detail: privateEvidence, observed_at: capture}],
              manual_action: 'Verify path and backing storage.'}],
            recovery: {scope_id: 'private-scope', readiness: 'unknown', basis: privateEvidence,
              restore_order: [first.id], unresolved_order: [second.id],
              external_prerequisites: [], checks: ['Verify restoration before maintenance.']},
          };
          if (scopedCoverageMode === 'scoped') {
            report.coverage_state = selected === first ? 'partial' : 'complete';
            report.coverage_limits = selected === first ? [storageLimit] : [];
            report.warnings.push('Coverage incomplete: libvirt (unavailable)', 'Coverage incomplete: storage-path-resolution (partial)');
            if (selected === first) {
              report.warnings.push(report.warnings.at(-1));
              report.findings.push({...report.findings[0], component_ids: [first.id],
                evidence: [{source: 'Storage test', detail: 'Second path verification evidence', observed_at: capture}]});
            } else {
              report.findings = [];
            }
          } else if (scopedCoverageMode === 'blocker') {
            report.coverage_state = 'partial';
            report.coverage_limits = [storageLimit];
            report.risk = 'high';
            report.risk_score = 70;
            report.findings = [{...report.findings[0], rule_id: 'IG-STORAGE-001', severity: 'blocker', check_status: 'observed'}];
          } else if (scopedCoverageMode === 'malformed') {
            report.coverage_state = diagnosticsSecret;
          } else if (scopedCoverageMode === 'malformed-limits') {
            report.coverage_state = 'unknown';
            report.coverage_limits = [null, {source: {text: diagnosticsSecret}}];
            report.risk = 'unknown';
          }
          if (holdImpact && selected === first) {
            staleResponse = () => json(response, report);
            return;
          }
          return json(response, report);
        }
        if (route === 'refresh' && request.method === 'POST') {
          const chunks = [];
          for await (const chunk of request) chunks.push(chunk);
          if (new URLSearchParams(Buffer.concat(chunks).toString()).get('csrf_token') !== 'fixture-csrf-token') {
            return json(response, {error: 'Invalid test token'}, 403);
          }
          refreshRequests += 1;
          if (refreshStatus !== 200) {
            return json(response, {error: diagnosticsSecret}, refreshStatus, refreshStatus === 429 ? {'Retry-After': '2'} : {});
          }
          const publish = () => {
            refreshCount += 1;
            snapshotID = (10 + refreshCount).toString(16).repeat(64);
            return json(response, refreshCount === 1 ? {status: 'ok'} : {status: 'ok', warning: 'Inventory refreshed. The history copy could not be saved.'});
          };
          if (refreshRequests === 1) {
            releaseStartupRefresh = publish;
            return;
          }
          return publish();
        }
        if (route === 'diagnostics') {
          if (request.method === 'GET' && diagnosticMode === 'legacy') {
            if (url.searchParams.has('workspace')) return json(response, {error: 'Unknown selector'}, 400);
            return json(response, {...diagnosticSummary, schema_version: '1.0'});
          }
          if (request.method !== 'GET' || [...url.searchParams.keys()].join() !== 'route,workspace' ||
              url.searchParams.get('workspace') !== '1') return json(response, {error: 'Unexpected diagnostics request'}, 400);
          diagnosticReads += 1;
          if (diagnosticMode === 'failure') return json(response, {error: diagnosticsSecret, code: `worker_${diagnosticsSecret}`}, 503);
          if (diagnosticMode === 'worker') return json(response, {error: diagnosticsSecret, code: 'worker_permission_denied'}, 503);
          if (diagnosticMode === 'invalid') return json(response, {...diagnosticSummary, sanitized: false});
          if (diagnosticMode === 'invalid-backing') return json(response, {
            ...diagnosticSummary,
            inventory: {...diagnosticSummary.inventory, storage_possible_backing: diagnosticsSecret},
          });
          if (diagnosticMode === 'no-capture') return json(response, {...diagnosticSummary, coverage: [],
            snapshot: {state: 'absent'},
            inventory: {node_count: 0, edge_count: 0},
            inventory_detail: {...diagnosticSummary.inventory_detail, available: false},
          });
          const summary = refreshCount < 2 ? diagnosticSummary : {
            ...diagnosticSummary,
            coverage: diagnosticSummary.coverage.map(row => row.source === 'libvirt'
              ? {...row, reason: 'vm_service_unreachable'} : row),
          };
          const support = {...summary, coverage: [...summary.coverage, {source: 'docker-templates', status: 'partial',
            source_findings: {docker_template_xml_invalid: 1}, template_issues: templateCoverage.template_issues}]};
          return json(response, {support, ...(coverageMode === 'available' ? {
            coverage: localCoverage(), collected_at: capture, age_seconds: 2,
          } : {})});
        }
      }
      if (url.pathname === '/api/v1/graph') {
        return json(response, {...initialGraph, nodes: [], edges: []}, 200, {'X-ImpactGuard-Snapshot-ID': 'empty'});
      }
      if (url.pathname === '/api/v1/status') return json(response, {snapshot_id: 'empty', freshness: 'unknown', coverage: []});
      if (url.pathname === '/api/v1/diagnostics') {
        const inventory = {...diagnosticSummary.inventory, storage_resolution: {verified: 0, unknown: 1, [diagnosticsSecret]: 9}};
        delete inventory.storage_possible_backing;
        delete inventory.storage_unresolved_reasons;
        return json(response, {...diagnosticSummary, inventory, environment: {...diagnosticSummary.environment, mode: 'standalone'}});
      }
      if (await serveBrowserAsset(url.pathname, response)) return;
      if (['/ImpactGuard', '/', '/no-script'].includes(url.pathname)) {
        response.writeHead(200, {'Content-Type': 'text/html', 'Content-Security-Policy': "default-src 'self'; object-src 'none'"});
        return response.end(url.pathname === '/ImpactGuard' ? gated : html);
      }
      response.writeHead(404).end();
    } catch {
      response.destroy();
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => {
    server.close();
    server.closeAllConnections();
  });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const address = `http://127.0.0.1:${server.address().port}`;
  const state = expression => evaluate(`(() => ${expression})()`);
  const waitFor = (expression, explanation) => until(() => state(expression), explanation);
  await cdp('Emulation.setDeviceMetricsOverride', {width: 1440, height: 900, deviceScaleFactor: 1, mobile: false});
  await cdp('Page.navigate', {url: `${address}/ImpactGuard`});
  await until(() => releaseStartupRefresh, 'Opening ImpactGuard did not send a CSRF-protected refresh');
  assert.equal(await state("document.querySelector('#refresh').disabled"), true);
  assert.equal(await state("document.querySelector('#mode').textContent"), 'Loading snapshot');
  await evaluate("document.querySelector('#refresh').click()");
  releaseStartupRefresh();
  await waitFor("document.querySelector('#selected-badge')?.textContent === 'Cache apps'", 'Initial analysis did not load');
  assert.equal(refreshRequests, 1);
  assert.equal(await state("document.querySelector('#explorer-panel #coverage-heading')"), null);
  assert.equal(await state("document.querySelector('#coverage-list').getClientRects().length"), 0);
  assert.deepEqual(await state("Array.from(document.querySelectorAll('#impactguard-app img'), img => img.getAttribute('src'))"), [nativeShieldPath]);
  assert.equal(await state("document.querySelectorAll('#results-content svg').length"), 0);
  assert.match(await state("document.querySelector('.impact-row').textContent"), /<img src=x>/);
  assert.equal(await state("document.querySelectorAll('[marker-start]').length"), 1);
  await evaluate(`document.querySelector('[data-map-mode="list"]').click()`);
  assert.equal(await state("document.querySelectorAll('#graph-relations .map-list-row').length"), 1);
  await evaluate(`document.querySelector('[data-map-mode="diagram"]').click()`);
  assert.match(await state("document.querySelector('#results-content').textContent"), /Preflight checks.*Verify path and backing storage/i);
  assert.match(await state("document.querySelector('#results-content').textContent"), /Recovery checklist.*Restore readiness unknown/i);
  assert.match(await state("document.querySelector('#results-content').textContent"), /Resolve the dependency order manually .*Literal service name/);
  assert.equal(await state("document.querySelectorAll('#results-content :is(details, summary)').length"), 0);
  assert.deepEqual(await state(`[
    'impact-export-heading', 'impact-affected-heading', 'impact-preflight-heading', 'impact-recovery-heading', 'impact-warnings-heading',
  ].map(id => document.getElementById(id)?.getClientRects().length)`), [1, 1, 1, 1, 1]);
  assert.equal(await state("document.querySelector('.impact-row .impact-evidence').getClientRects().length"), 1);
  assert.match(await state("document.querySelector('.impact-row .impact-evidence').textContent"), /literal evidence/);
  assert.equal(await state("document.querySelector('.impact-finding .impact-evidence').getClientRects().length"), 1);
  assert.equal(await state("document.querySelector('.impact-export input').checked"), false);
  assert.deepEqual(await state("[...document.querySelectorAll('.impact-export button')].filter(button => button.getClientRects().length).map(button => button.textContent)"),
    ['Download JSON', 'Download Markdown']);

  await evaluate(`
    const create = URL.createObjectURL.bind(URL);
    URL.createObjectURL = blob => { window.downloadedReport = blob; return create(blob); };
    const click = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function () {
      if (this.download.startsWith('impactguard-report.') || this.download === 'impactguard-diagnostics.json') {
        window.downloadedName = this.download;
        return;
      }
      click.call(this);
    };
    Array.from(document.querySelectorAll('.impact-export button')).find(button => button.textContent === 'Download JSON').click();
  `);
  const exportedJSON = await evaluate('window.downloadedReport.text()');
  const exported = JSON.parse(exportedJSON);
  assert.equal(exported.redacted, true);
  assert.equal(Object.hasOwn(exported, 'snapshot_id'), false);
  assert.equal(Object.hasOwn(exported, 'collected_at'), false);
  assert.match(exported.impacts[0].evidence[0].age, /^(under_1m|1m_to_15m|15m_to_1h|1h_to_1d|1d_to_7d|over_7d|future)$/);
  assert.ok(!exportedJSON.includes(capture));
  assert.equal(exported.coverage[0].source, 'Source 1');
  assert.equal(exported.coverage[1].reason, 'mountinfo_line_too_long');
  assert.equal(exported.capture_freshness, 'fresh');
  assert.equal(exported.recovery.readiness, 'unknown');
  assert.equal(Object.hasOwn(exported.impacts[0], 'hops'), false);
  assert.doesNotMatch(exportedJSON, /host\.internal|\/mnt\/user|Private source|private-scope|container:db|pool:cache_apps|<img|<svg/);
  await evaluate(`
    [...document.querySelectorAll('#results-content button')].find(button => button.textContent === 'Download Markdown').click();
  `);
  const exportedMarkdown = await evaluate('window.downloadedReport.text()');
  assert.match(exportedMarkdown, /^# ImpactGuard change impact/);
  assert.doesNotMatch(exportedMarkdown, /host\.internal|\/mnt\/user|private-scope|container:db|<img|<svg/);
  await evaluate(`
    document.querySelector('#results-content input[type="checkbox"]').checked = true;
    [...document.querySelectorAll('#results-content button')].find(button => button.textContent === 'Download JSON').click();
  `);
  assert.match(await evaluate('window.downloadedReport.text()'), /host\.internal\.example/);

  assert.equal(diagnosticReads, 0);
  await evaluate(`
    const explorer = document.querySelector('#explorer-tab');
    explorer.focus();
    explorer.dispatchEvent(new KeyboardEvent('keydown', {key: 'ArrowRight', bubbles: true, cancelable: true}));
  `);
  assert.equal(await state("document.activeElement.id"), 'planner-tab');
  assert.equal(diagnosticReads, 0, 'Planner navigation must not load diagnostics');
  for (const id of ['history-tab', 'findings-tab', 'diagnostics-tab']) {
    await evaluate(`
      document.activeElement.dispatchEvent(new KeyboardEvent('keydown', {key: 'ArrowRight', bubbles: true, cancelable: true}));
    `);
    assert.equal(await state("document.activeElement.id"), id);
    assert.equal(await state(`document.getElementById(${JSON.stringify(id)}).getAttribute('aria-selected')`), 'true');
  }
  await waitFor("document.querySelector('#diagnostic-status').textContent.includes('ready')", 'Diagnostics did not load');
  assert.equal(await state("document.activeElement.id"), 'diagnostics-tab');
  assert.equal(await state("document.querySelector('#explorer-panel').hidden"), true);
  assert.equal(await state("document.querySelector('#explorer-tab').tabIndex"), -1);
  assert.equal(await state("document.querySelectorAll('#diagnostics-panel #coverage-list').length"), 1);
  assert.equal(await state("document.querySelector('#diagnostic-coverage')"), null);
  assert.equal(await state("document.querySelector('#diagnostic-activity-heading, #diagnostic-captures, #diagnostic-operations')"), null);
  assert.equal(await state("document.querySelector('#diagnostic-status').closest('section').getAttribute('aria-labelledby')"),
    'diagnostic-support-heading');
  assert.deepEqual(await state("[...document.querySelectorAll('#diagnostic-summary h3')].map(heading => heading.textContent)"),
    ['Environment', 'Inventory', 'Storage path coverage']);
  assert.deepEqual(await state("[...document.querySelectorAll('#diagnostic-inventory dd')].map(value => value.textContent)"), ['2', '1']);
  assert.match(await state("document.querySelector('#diagnostic-environment').textContent"), /7\.4\.1/);
  assert.match(await state("document.querySelector('#diagnostic-storage-counts').textContent"), /1 physically verified.*2 share-level \(1 with possible backing\).*1 missing.*3 unresolved/);
  assert.match(await state("document.querySelector('#diagnostic-storage-reasons').textContent"), /Outside managed storage2.*Mount scope uncertain1/);
  assert.doesNotMatch(await state("document.querySelector('#diagnostic-summary').textContent"), new RegExp(diagnosticsSecret));
  assert.match(await state("document.querySelector('#coverage-status').textContent"), /incomplete/i);
  assert.match(await state("document.querySelector('#snapshot-freshness').textContent"), /Fresh capture · Partial coverage · Captured/);
  assert.match(await state("document.querySelector('#coverage-list').textContent"), /Docker.*partial.*stale/);
  assert.equal(await state("document.querySelector('#coverage-list [data-state=disabled]').textContent"), 'Disabled');
  assert.match(await state("document.querySelector('#coverage-list').textContent"), /Stored VM definitions could not be checked/);
  assert.equal(await state("document.querySelector('#diagnostic-storage-path-details').hidden"), false);
  await evaluate("document.querySelector('#diagnostic-storage-path-details summary').click()");
  await waitFor("document.querySelector('#diagnostic-storage-path-details ul').textContent.includes('private-path-fixture')",
    'Diagnostics did not show the private storage path');
  assert.match(await state("document.querySelector('#diagnostic-storage-path-details ul').textContent"), /multiple storage locations/);
  assert.equal(await state("document.querySelector('#diagnostic-storage-path-details ul img')"), null);
  assert.equal(await state("document.querySelector('#diagnostic-storage-path-details li strong').textContent"), 'Share-level');
  assert.doesNotMatch(await state("document.querySelector('#diagnostic-storage-path-details ul').textContent"),
    /matched-share-fixture|system-path-fixture/);
  assert.deepEqual(await state("[...document.querySelector('#diagnostic-storage-path-group').options].map(option => option.textContent)"),
    ['Needs review (1)', 'Matched share locations (1)', 'Outside physical verification (1)']);
  for (const [group, expected] of [['matched', /matched-share-fixture.*Reported location matched.*1 of 1 reported locations matched/],
    ['outside', /system-path-fixture.*outside managed storage/]]) {
    await evaluate(`{
      const select = document.querySelector('#diagnostic-storage-path-group');
      select.value = ${JSON.stringify(group)};
      select.dispatchEvent(new Event('change', {bubbles: true}));
    }`);
    assert.match(await state("document.querySelector('#diagnostic-storage-path-details ul').textContent"), expected);
  }
  assert.match(await state("document.querySelector('#diagnostic-docker-template-issues').textContent"), /my-private-template-fixture\.xml/);
  assert.equal(await state(`document.querySelector('#coverage-list').textContent.includes(${JSON.stringify(detail)})`), true);
  assert.equal(await state("document.querySelector('#coverage-list b')"), null);
  assert.match(await state("document.querySelector('#coverage-list small').textContent"), /Last observed/);
  const groups = "[...document.querySelectorAll('#diagnostic-summary .diagnostic-group')].map(item => item.getBoundingClientRect().toJSON())";
  const desktopGroups = await state(groups);
  assert.equal(desktopGroups[0].top, desktopGroups[1].top, 'Environment and inventory must sit side by side at desktop width');
  assert.ok(desktopGroups[2].width > desktopGroups[0].width, 'Storage must span the full summary at desktop width');
  assert.equal(await state("document.querySelector('#diagnostic-file').open"), false, 'The preview starts collapsed');
  assert.equal(await state("document.querySelector('#diagnostic-filename').textContent"), 'impactguard-diagnostics.json');
  assert.ok(await state("document.querySelector('#diagnostic-size').textContent.trim().length > 0"));
  await cdp('Emulation.setDeviceMetricsOverride', {width: 320, height: 900, deviceScaleFactor: 1, mobile: false});
  assert.equal(await state("document.querySelector('#diagnostics-tab').getBoundingClientRect().width > 0"), true);
  assert.equal(await state("document.documentElement.scrollWidth"), await state("document.documentElement.clientWidth"));
  const mobileGroups = await state(groups);
  assert.equal(mobileGroups[0].width, mobileGroups[1].width);
  assert.ok(mobileGroups[0].bottom < mobileGroups[1].top, 'Summary groups must stack at phone width');
  const previewReads = await state("performance.getEntriesByType('resource').filter(entry => entry.initiatorType === 'fetch').length");
  await evaluate("document.querySelector('#diagnostic-file summary').focus()");
  for (const type of ['keyDown', 'keyUp']) {
    await cdp('Input.dispatchKeyEvent', {type, key: ' ', code: 'Space', windowsVirtualKeyCode: 32});
  }
  await waitFor("document.querySelector('#diagnostic-file').open", 'The preview did not open from the keyboard');
  assert.equal(await state("document.documentElement.scrollWidth"), await state("document.documentElement.clientWidth"));
  assert.equal(await state(`{
    const view = document.querySelector('#diagnostic-preview');
    return view.tabIndex === 0 && view.dir === 'ltr' && view.scrollHeight > view.clientHeight
      && view.scrollWidth === view.clientWidth && view.clientHeight < innerHeight;
  }`), true, 'The open preview must be a bounded, focusable viewer at phone width');
  assert.equal(await state("performance.getEntriesByType('resource').filter(entry => entry.initiatorType === 'fetch').length"), previewReads);
  const readsBeforeDownload = diagnosticReads;
  const fetchCountBeforeDownload = await state("performance.getEntriesByType('resource').filter(entry => entry.initiatorType === 'fetch').length");
  await evaluate("document.querySelector('#diagnostic-download').click()");
  const supportText = await evaluate('window.downloadedReport.text()');
  assert.equal(supportText, await state("document.querySelector('#diagnostic-preview').textContent"));
  assert.equal(await state('window.downloadedName'), 'impactguard-diagnostics.json');
  assert.equal(await state(`{
    const bytes = window.downloadedReport.size;
    const formatted = new Intl.NumberFormat('en-US', {
      style: 'unit', unit: bytes >= 1000 ? 'kilobyte' : 'byte', maximumFractionDigits: 1,
    }).format(bytes >= 1000 ? bytes / 1000 : bytes);
    return document.querySelector('#diagnostic-size').textContent === formatted;
  }`), true, 'The displayed file size must match the bytes offered for download');
  assert.equal(diagnosticReads, readsBeforeDownload);
  assert.equal(await state("performance.getEntriesByType('resource').filter(entry => entry.initiatorType === 'fetch').length"), fetchCountBeforeDownload);
  const support = JSON.parse(supportText);
  assert.equal(support.kind, 'impactguard-support-bundle');
  assert.equal(support.sanitized, true);
  assert.equal(support.schema_version, '2.0');
  assert.equal(support.privacy.profile, 'anonymous_aggregate');
  assert.equal(support.server_status, 'available');
  assert.ok(support.checks.includes('retained_observations_present'));
  assert.equal(support.server.inventory.evidence_sources.storage_virtual_share, 1);
  assert.equal(support.server.inventory.evidence_sources.operator_dependencies, 1);
  assert.equal(support.server.inventory.storage_possible_backing, 1);
  assert.equal(support.server.inventory.storage_multiple_backing, 1);
  assert.deepEqual(support.server.coverage.find(row => row.source === 'docker-templates').source_findings,
    {docker_template_xml_invalid: 1});
  assert.doesNotMatch(supportText, /private-path-fixture|private-template-fixture|matched-share-fixture|system-path-fixture/);
  assert.deepEqual(support.server.inventory.docker_template_status, {different: 1});
  assert.deepEqual(support.server.inventory.storage_mount_kind, {smb: 2});
  assert.deepEqual(support.server.inventory.storage_unresolved_reasons, {outside_managed_storage: 2, mount_scope_uncertain: 1});
  assert.equal(support.server.inventory.quality.duplicate_name_groups, 1);
  assert.equal(support.server.snapshot.coverage_state, 'partial');
  assert.equal(support.server.snapshot.capture_freshness, 'fresh');
  assert.equal(support.server.coverage[0].reason, 'multiple');
  assert.deepEqual(support.server.coverage[0].reason_counts, {mountinfo_partial: 1, storage_path_limit: 1, not_reported: 1});
  assert.deepEqual(support.server.coverage[0].source_findings, {retained_last_complete: 1});
  assert.deepEqual(support.server.snapshot.warning_types, {virtual_share_backing: 1});
  assert.deepEqual(support.server.inventory_detail.storage_paths.file_checks, {complete: 1, stale: 3});
  assert.deepEqual(support.server.inventory_detail.storage_devices.pool_health, {healthy: 2, degraded: 1});
  assert.equal(support.server.runtime_detail.watcher.mover_phase, 'tracking');
  assert.deepEqual(support.server.runtime_detail.watcher.event_kinds, ['configuration', 'mover']);
  assert.equal(support.server.coverage[1].source, 'unknown');
  assert.equal(Object.hasOwn(support.server.coverage[1], 'reason'), false);
  assert.equal(support.server.coverage[2].reason, 'vm_manager_disabled');
  assert.equal(Object.hasOwn(support.server.discovery.attempts[0].sources[0], 'reason'), false);
  assert.equal(support.server.discovery.attempts[0].duration, '100ms_to_1s');
  assert.equal(support.server.discovery.attempts[0].scope.docker_targets, 4);
  assert.deepEqual(support.server.discovery.attempts[0].scope.event_kinds, ['docker', 'mover']);
  assert.equal(support.server.discovery.attempts[0].sources[0].retained, true);
  assert.equal(support.server.discovery.attempts[0].sources[1].reason, 'vm_discovery_timeout');
  assert.equal(Object.hasOwn(support.server.discovery.attempts[0].sources[2], 'reason'), false);
  assert.equal(support.server.discovery.attempts[0].sources[3].source, 'docker-templates');
  assert.equal(support.browser.environment.viewport, 'compact');
  assert.match(support.browser.environment.browser_family, /^(chromium|edge)$/);
  assert.deepEqual(support.browser.scenario.findings_by_rule, {'IG-STORAGE-002': 1});
  assert.deepEqual(support.browser.scenario.findings_by_severity, {warning: 1});
  assert.deepEqual(support.browser.scenario.findings_by_check_status, {unknown: 1});
  assert.equal(support.browser.scenario.recovery.ordered_components, 1);
  assert.ok(['fresh', 'stale'].includes(support.browser.scenario.capture_freshness));
  assert.ok(support.browser.operations.some(event => event.operation === 'graph' && event.outcome === 'ok'));
  assert.doesNotMatch(supportText, new RegExp(diagnosticsSecret));
  assert.doesNotMatch(supportText, /Fixture local collector detail/);
  assert.doesNotMatch(supportText, /host\.internal|\/mnt\/user|\/private\/snapshots|fixture-csrf-token|container:db|pool:cache_apps|<img|<svg|[a-c]{64}|[0-9]{4}-[0-9]{2}-[0-9]{2}T/);
  assert.doesNotMatch(supportText, /private-scope|target_ids|mount_digest|41225/);
  if (diagnosticFixtureDir) await writeFile(join(diagnosticFixtureDir, 'support-full.json'), supportText);

  diagnosticMode = 'worker';
  await evaluate("document.querySelector('#diagnostic-reload').click()");
  await waitFor("document.querySelector('#diagnostic-status').textContent.includes('worker_permission_denied')", 'Worker code missing');
  const workerStatus = await state("document.querySelector('#diagnostic-status').textContent");
  assert.match(workerStatus, /Server diagnostics are unavailable/);
  assert.doesNotMatch(workerStatus, new RegExp(diagnosticsSecret));
  await evaluate("document.querySelector('#diagnostic-download').click()");
  const workerFallback = JSON.parse(await evaluate('window.downloadedReport.text()'));
  assert.equal(workerFallback.server_status, 'unavailable');
  assert.equal(workerFallback.server, null);
  assert.deepEqual(workerFallback.checks, ['server_diagnostics_unavailable', 'worker_permission_denied']);
  assert.deepEqual(workerFallback, JSON.parse(await state("document.querySelector('#diagnostic-preview').textContent")));
  assert.doesNotMatch(JSON.stringify(workerFallback), new RegExp(diagnosticsSecret));
  if (diagnosticFixtureDir) await writeFile(join(diagnosticFixtureDir, 'support-browser-only.json'), JSON.stringify(workerFallback));

  diagnosticMode = 'failure';
  await evaluate("document.querySelector('#diagnostic-reload').click()");
  await waitFor("document.querySelector('#diagnostic-status').textContent.includes('Server diagnostics are unavailable')", 'Diagnostics failure fallback did not render');
  await evaluate("document.querySelector('#diagnostic-download').click()");
  const fallback = JSON.parse(await evaluate('window.downloadedReport.text()'));
  assert.equal(fallback.server_status, 'unavailable');
  assert.equal(fallback.server, null);
  assert.equal(await state("document.querySelector('#diagnostic-status').classList.contains('sr-only')"), false);
  assert.equal(await state("document.querySelector('#diagnostic-file').hidden"), false);
  assert.equal(await state("document.querySelector('#diagnostic-file').open"), true);
  assert.deepEqual(fallback, JSON.parse(await state("document.querySelector('#diagnostic-preview').textContent")));
  assert.equal(await state("document.querySelector('#diagnostic-summary').hidden"), true);
  assert.match(await state("document.querySelector('#coverage-list').textContent"), /Source coverage is unavailable/);
  assert.ok(fallback.browser.operations.some(event => event.operation === 'diagnostics' && event.outcome === 'http_error' && event.http_status === 503));
  assert.doesNotMatch(JSON.stringify(fallback), new RegExp(diagnosticsSecret));
  assert.deepEqual(fallback.checks, ['server_diagnostics_unavailable']);
  assert.doesNotMatch(await state("document.querySelector('#diagnostic-status').textContent"), /worker_/);

  diagnosticMode = 'invalid';
  await evaluate("document.querySelector('#diagnostic-reload').click()");
  await waitFor("document.querySelector('#diagnostic-preview').textContent.includes('invalid_response')", 'Unsafe response was not rejected');
  diagnosticMode = 'invalid-backing';
  await evaluate("document.querySelector('#diagnostic-reload').click()");
  await waitFor("document.querySelector('#diagnostic-status').textContent.includes('ready')", 'Diagnostics could not recover after reload');
  const invalidBacking = JSON.parse(await state("document.querySelector('#diagnostic-preview').textContent"));
  assert.equal(invalidBacking.checks.some(check => check.startsWith('worker_')), false);
  assert.equal(Object.hasOwn(invalidBacking.server.inventory, 'storage_possible_backing'), false);
  assert.doesNotMatch(await state("document.querySelector('#diagnostic-summary').textContent"), /with possible backing/);
  diagnosticMode = 'legacy';
  await evaluate("document.querySelector('#diagnostic-reload').click()");
  await waitFor("document.querySelector('#diagnostic-status').textContent.includes('ready')", 'Diagnostics rejected the previous server format');
  const legacy = JSON.parse(await state("document.querySelector('#diagnostic-preview').textContent"));
  assert.equal(legacy.server.schema_version, '1.0');
  assert.equal(legacy.server.inventory_detail, undefined);
  diagnosticMode = 'available';
  coverageMode = 'failure';
  await evaluate("document.querySelector('#diagnostic-reload').click()");
  await waitFor("document.querySelector('#diagnostic-status').textContent.includes('ready')", 'Diagnostics did not recover with unavailable snapshot status');
  assert.match(await state("document.querySelector('#coverage-list').textContent"), /Docker.*partial.*Multiple recorded reasons/);
  assert.doesNotMatch(await state("document.querySelector('#coverage-list').textContent"), /Fixture local collector detail/);
  assert.match(await state("document.querySelector('#snapshot-freshness').textContent"), /Capture time unavailable/);
  coverageMode = 'no-capture';
  diagnosticMode = 'no-capture';
  await evaluate("document.querySelector('#diagnostic-reload').click()");
  await waitFor("document.querySelector('#diagnostic-status').textContent.includes('ready')", 'Diagnostics did not render missing inventory');
  assert.doesNotMatch(await state("document.querySelector('#snapshot-freshness').textContent"), /1970/);
  assert.deepEqual(await state("[...document.querySelectorAll('#diagnostic-inventory dd')].map(value => value.textContent)"), ['Unavailable', 'Unavailable']);
  assert.equal(await state("document.querySelector('#diagnostic-storage').hidden"), true);
  coverageMode = 'available';
  diagnosticMode = 'available';
  await evaluate(`
    (async () => {
      const reload = document.querySelector('#diagnostic-reload');
      for (let i = 0; i < 34; i += 1) {
        reload.click();
        while (reload.disabled) await new Promise(resolve => setTimeout(resolve, 5));
      }
    })()
  `);
  const boundedSupport = JSON.parse(await state("document.querySelector('#diagnostic-preview').textContent"));
  assert.equal(boundedSupport.browser.operations.length, 32);
  assert.deepEqual([...new Set(boundedSupport.browser.operations.map(event => event.operation))], ['diagnostics']);
  await evaluate(`
    const diagnostics = document.querySelector('#diagnostics-tab');
    diagnostics.dispatchEvent(new KeyboardEvent('keydown', {key: 'Home', bubbles: true, cancelable: true}));
  `);
  assert.equal(await state("document.activeElement.id"), 'explorer-tab');
  assert.equal(await state("document.querySelector('#diagnostics-panel').hidden"), true);
  assert.equal(await state("document.querySelector('#component').value"), first.id);
  assert.equal(refreshRequests, 1, 'Switching workspace views or reloading diagnostics ran another capture');

  for (const width of [320, 768, 1440]) {
    await cdp('Emulation.setDeviceMetricsOverride', {width, height: 900, deviceScaleFactor: 1, mobile: false});
    const viewport = await state("({scroll: document.documentElement.scrollWidth, layout: document.documentElement.clientWidth})");
    assert.equal(viewport.scroll, viewport.layout, `Overflow at ${width}px`);
  }

  await evaluate(`
    const choose = document.querySelector('#network-plot [data-node-id="${second.id}"]');
    choose.focus();
    choose.dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true}));
    document.querySelector('#map-inspector [data-focus-target]').click();
  `);
  assert.equal(await state("document.querySelector('#component').value"), second.id);
  await evaluate("document.querySelector('#run').click()");
  await waitFor("document.querySelector('#results-content').textContent.includes('No dependent components')", 'Null-impact state did not render');
  assert.equal(await state("document.querySelector('#risk').textContent"), 'Risk undetermined');

  holdImpact = true;
  await evaluate(`
    document.querySelector('#component').value = 'pool:cache_apps';
    document.querySelector('#component').dispatchEvent(new Event('change'));
    document.querySelector('#run').click();
  `);
  await until(() => staleResponse, 'Delayed analysis was not requested');
  await evaluate(`
    document.querySelector('#component').value = 'container:db';
    document.querySelector('#component').dispatchEvent(new Event('change'));
    document.querySelector('#run').click();
  `);
  await waitFor("document.querySelector('#results-content').textContent.includes('No dependent components')", 'New selection did not finish');
  staleResponse();
  holdImpact = false;
  await delay(150);
  assert.equal(await state("document.querySelector('#selected-badge').textContent"), hostileName);

  useChangedImpactID = true;
  await evaluate("document.querySelector('#run').click()");
  await waitFor("document.querySelector('#results-status').textContent.includes('snapshot changed')", 'Mismatched snapshot was not rejected');
  useChangedImpactID = false;
  omitImpactID = true;
  await evaluate(`{
    const component = document.querySelector('#component');
    component.value = '${first.id}';
    component.dispatchEvent(new Event('change'));
    document.querySelector('#run').click();
  }`);
  await waitFor("document.querySelector('#selected-badge')?.textContent === 'Cache apps'", 'An impact report without a capture identity did not render as text');
  assert.equal(await state("document.querySelectorAll('#network-plot [data-highlighted=\"true\"]').length"), 0);
  assert.doesNotMatch(await state("document.querySelector('#results-content').textContent"), /Trace on map/);
  omitImpactID = false;
  await evaluate(`{
    const component = document.querySelector('#component');
    component.value = '${second.id}';
    component.dispatchEvent(new Event('change'));
  }`);
  await evaluate("document.querySelector('#refresh').click()");
  await until(() => refreshCount === 2, 'Manual refresh did not submit a second CSRF-protected capture');
  await waitFor("document.querySelector('#selected-badge').textContent.includes('Literal service')", 'Refresh did not reload and analyze the snapshot');
  await waitFor("document.querySelector('#refresh-status').textContent.includes('history copy could not be saved')", 'Refresh warning did not appear');
  const readsAfterRefresh = diagnosticReads;
  await evaluate("document.querySelector('#diagnostics-tab').click()");
  await waitFor("document.querySelector('#coverage-list').textContent.includes('VM service could not be reached')", 'Diagnostics kept coverage from before the capture');
  assert.match(await state("document.querySelector('#snapshot-freshness').textContent"), /^Fresh capture · Partial coverage/);
  assert.equal(await state("document.querySelector('#refresh-status').hidden"), false);
  assert.match(await state("document.querySelector('#refresh-status').textContent"), /history copy could not be saved/);
  assert.equal(diagnosticReads, readsAfterRefresh + 1);
  assert.equal(refreshRequests, 2);
  await evaluate("document.querySelector('#explorer-tab').click()");

  scopedCoverageMode = 'scoped';
  await evaluate("document.querySelector('#run').click()");
  await waitFor("document.querySelector('.scope-coverage')?.textContent.includes('Complete coverage')", 'Scoped completeness did not render with unavailable VM inventory');
  assert.equal(await state("document.querySelector('#risk').textContent"), 'low · 0/100 heuristic');
  assert.match(await state("document.querySelector('#results-content').textContent"), /No dependent components were found for this scenario/);
  assert.equal(await state("document.querySelector('.impact-export input').checked"), false, 'A new analysis must default to anonymized downloads');
  assert.deepEqual(await state("[...document.querySelectorAll('.impact-metrics dd')].map(item => item.textContent)"), ['0', '0', '0']);

  scopedCoverageMode = 'blocker';
  await evaluate("document.querySelector('#run').click()");
  await waitFor("document.querySelector('#risk').textContent === 'high · 70/100 heuristic'", 'A verified blocker risk was hidden when there were no dependent components');

  scopedCoverageMode = 'malformed';
  await evaluate("document.querySelector('#run').click()");
  await waitFor("document.querySelector('#risk').textContent === 'Risk undetermined'", 'Malformed scoped state did not fall back safely');
  assert.equal(await state("document.querySelector('.scope-coverage')"), null);

  scopedCoverageMode = 'malformed-limits';
  await evaluate("document.querySelector('#run').click()");
  await waitFor("document.querySelector('.scope-coverage')?.textContent.includes('Coverage unknown')", 'Malformed source rows hid the scoped result');
  assert.match(await state("document.querySelector('.scope-coverage').textContent"), /Review the preflight checks/);
  assert.doesNotMatch(await state("document.querySelector('.scope-coverage').textContent"), new RegExp(diagnosticsSecret));

  scopedCoverageMode = 'scoped';
  await evaluate(`
    document.querySelector('#component').value = 'pool:cache_apps';
    document.querySelector('#component').dispatchEvent(new Event('change'));
    document.querySelector('#run').click();
  `);
  await waitFor("document.querySelector('.scope-coverage')?.textContent.includes('Partial coverage')", 'Scoped storage limit did not render');
  assert.match(await state("document.querySelector('.scope-coverage').textContent"), /entry exceeded the capture size limit/);
  assert.doesNotMatch(await state("document.querySelector('.scope-coverage').textContent"), /libvirt|VM Manager/);
  assert.match(await state("document.querySelector('#results-content').textContent"), /Source coverage warnings \(2\).*\(2 occurrences\)/);
  captureExpired = true;
  await evaluate("document.querySelector('#run').click()");
  await waitFor("document.querySelector('#mode').textContent === 'Stale capture'", 'Reanalysis did not detect an aged capture');
  const anchorStale = () => state("document.querySelector('#network-plot [data-anchor=true]').dataset.stale");
  assert.equal(await anchorStale(), 'true');
  await evaluate(`
    const scenario = document.querySelector('#scenario');
    scenario.value = 'remove';
    scenario.dispatchEvent(new Event('change'));
  `);
  assert.equal(await anchorStale(), 'true', 'Changing the scenario dropped known stale capture evidence');
  assert.equal(await state("document.querySelector('#selected-badge').hidden"), true);
  assert.equal(await state("document.querySelector('#mode').textContent"), 'Stale capture');
  await evaluate("document.querySelector('#run').click()");
  await waitFor("document.querySelector('#results-content').textContent.includes('Storage path verification warnings')", 'Changed scenario did not finish');
  captureExpired = false;
  const fallbackFreshness = await evaluate(`(async () => {
    const {snapshotFacts, staleAfterMilliseconds} = await import('/explorer.js');
    const now = Date.parse('2026-12-07T19:20:00Z');
    return [-1, staleAfterMilliseconds - 1, staleAfterMilliseconds].map(age => {
      const graph = {origin: 'fixture', collected_at: new Date(now - age).toISOString()};
      return snapshotFacts(graph, null, now).captureState;
    });
  })()`);
  assert.deepEqual(fallbackFreshness, ['unknown', 'fresh', 'stale']);
  await cdp('Emulation.setDeviceMetricsOverride', {width: 320, height: 900, deviceScaleFactor: 1, mobile: false});
  const preflight = "document.querySelector('[aria-labelledby=impact-preflight-heading]')";
  assert.match(await state(`${preflight}.querySelector('h4').textContent`), /Storage path verification warnings \(2\)/);
  const visibleEvidence = await state(`[...${preflight}.querySelectorAll('.impact-evidence')].filter(item => item.getClientRects().length).map(item => item.textContent)`);
  assert.equal(visibleEvidence.length, 2);
  assert.match(visibleEvidence.join(' '), /Second path verification evidence/);
  const warnings = "document.querySelector('[aria-labelledby=impact-warnings-heading]')";
  assert.match(await state(`${warnings}.innerText`), /Source coverage warnings.*\n.*Coverage incomplete/s);
  assert.match(await state(`${warnings}.innerText`), /2 occurrences/);
  await evaluate("document.querySelector('.impact-export input').focus()");
  await cdp('Input.dispatchKeyEvent', {type: 'keyDown', key: 'Tab', code: 'Tab', windowsVirtualKeyCode: 9});
  await cdp('Input.dispatchKeyEvent', {type: 'keyUp', key: 'Tab', code: 'Tab', windowsVirtualKeyCode: 9});
  assert.equal(await state('document.activeElement.textContent'), 'Download JSON');
  assert.equal(await state("document.querySelectorAll('#results-content :is(details, summary)').length"), 0);
  assert.equal(await state(`{
    const [total, observed, inferred] = [...document.querySelectorAll('.impact-metrics > div')].map(item => item.getBoundingClientRect());
    return total.bottom < observed.top && observed.top === inferred.top;
  }`), true);
  assert.equal(await state("document.documentElement.scrollWidth"), await state("document.documentElement.clientWidth"));
  await evaluate(`
    document.querySelector('#kind-filter').value = 'pool';
    document.querySelector('#kind-filter').dispatchEvent(new Event('change'));
    document.querySelector('#node-search').value = 'no such resource';
    document.querySelector('#node-search').dispatchEvent(new Event('input'));
  `);
  assert.equal(await state("document.querySelector('#component').disabled"), true);
  assert.equal(await state("document.querySelector('#run').disabled"), true);
  assert.equal(await state("document.querySelector('#network-svg').hasAttribute('hidden')"), true);
  assert.equal(await state("document.querySelector('#graph-empty').hidden"), false);

  refreshStatus = 429;
  await cdp('Page.navigate', {url: `${address}/ImpactGuard?visit=limited`});
  await waitFor("document.querySelector('#refresh-status').textContent.includes('Showing the latest saved capture')", 'Rate-limited startup did not fall back to saved inventory');
  assert.equal(await state("document.querySelector('#node-count').textContent"), '5');
  assert.equal(await state("document.querySelector('#refresh').disabled"), false);
  await waitFor("document.querySelector('#refresh-status').hidden", 'The rate-limit notice stayed visible after the retry window');
  assert.equal(refreshRequests, 3, 'Rate-limited startup retried the capture');
  assert.equal(await state("document.querySelector('#node-count').textContent"), '5', 'Dismissing the notice dropped the saved inventory');
  snapshotID = 'd'.repeat(64);
  additionalComponent = {id: 'network:later', kind: 'network', name: 'Another session’s new network'};
  await evaluate("document.querySelector('#refresh').click()");
  await until(() => refreshRequests === 4, 'Manual capture could not be requested after rate limiting');
  await waitFor("!document.querySelector('#refresh').disabled", 'Refresh did not finish after rate-limit response');
  assert.equal(await state("document.querySelector('#node-count').textContent"), '6', 'Manual rate limit kept the earlier saved capture');
  assert.match(await state("document.querySelector('#refresh-status').textContent"), /Showing the latest saved capture/);
  assert.equal(await state("document.querySelector('#selected-badge').textContent"), first.name);

  for (const missingCapture of [false, true]) {
    failGraph = !missingCapture;
    noSavedGraph = missingCapture;
    const expectedRequests = refreshRequests + 1;
    await evaluate("document.querySelector('#refresh').click()");
    await until(() => refreshRequests === expectedRequests, 'Saved-capture reload was not requested');
    await waitFor("!document.querySelector('#refresh').disabled", 'Saved-capture reload did not finish');
    assert.match(await state("document.querySelector('#refresh-status').textContent"), /Showing the previously loaded data/);
    assert.equal(await state("document.querySelector('#node-count').textContent"), '6');
    assert.equal(await state("document.querySelector('#selected-badge').textContent"), first.name);
  }
  await delay(2_100);
  assert.match(await state("document.querySelector('#refresh-status').textContent"), /Showing the previously loaded data/,
    'A previous rate-limit timer cleared a newer reload error');

  await cdp('Page.navigate', {url: `${address}/ImpactGuard?visit=limited-without-capture`});
  await waitFor("document.querySelector('#refresh-status').textContent.includes('Try again shortly')", 'No capture was available after rate limiting');
  await delay(2_100);
  assert.equal(await state("document.querySelector('#refresh-status').hidden"), false, 'The retry notice disappeared without saved inventory');
  assert.equal(await state("document.querySelector('#refresh').disabled"), false);

  failGraph = true;
  refreshStatus = 503;
  await cdp('Page.navigate', {url: `${address}/ImpactGuard?visit=unavailable`});
  await waitFor("document.querySelector('#mode')?.textContent === 'Snapshot unavailable'", 'Failed explorer capture did not render');
  await evaluate("document.querySelector('#diagnostics-tab').click()");
  await waitFor("document.querySelector('#diagnostic-status').textContent.includes('ready')", 'Diagnostics depended on a successful Explorer capture');
  const independent = JSON.parse(await state("document.querySelector('#diagnostic-preview').textContent"));
  assert.equal(Object.hasOwn(independent.browser, 'scenario'), false);
  assert.ok(independent.browser.operations.some(event => event.operation === 'refresh' && event.http_status === 503));
  assert.ok(independent.browser.operations.some(event => event.operation === 'graph' && event.http_status === 503));

  await cdp('Page.navigate', {url: `${address}/`});
  await waitFor("document.querySelector('#node-count')?.textContent === '0'", 'Empty graph did not load');
  assert.equal(await state("document.querySelector('#run').disabled"), true);
  assert.equal(await state("document.querySelector('#refresh').hidden"), true);
  await evaluate("document.querySelector('#history-tab').click()");
  assert.match(await state("document.querySelector('#comparison-status').textContent"), /available in Unraid/u);
  assert.equal(await state("document.querySelector('#comparison-base').disabled"), true);
  assert.equal(await state("document.querySelector('#comparison-reload').disabled"), true);
  assert.equal(await state("performance.getEntriesByType('resource').some(entry => entry.name.endsWith('/api/v1/history'))"), false);
  await evaluate("document.querySelector('#diagnostics-tab').click()");
  await waitFor("document.querySelector('#diagnostic-status').textContent.includes('ready')", 'Standalone diagnostics did not load');
  const standalone = JSON.parse(await state("document.querySelector('#diagnostic-preview').textContent"));
  assert.equal(standalone.server.environment.mode, 'standalone');
  assert.equal(standalone.browser.environment.mode, 'standalone');
  assert.equal(Object.hasOwn(standalone.server.inventory, 'storage_possible_backing'), false);
  assert.equal(Object.hasOwn(standalone.server.inventory, 'storage_unresolved_reasons'), false);
  assert.equal(await state("document.querySelector('#diagnostic-storage').hidden"), true);
  assert.equal(refreshRequests, 8, 'Standalone mode ran an inventory capture');
  await evaluate("document.querySelector('#explorer-tab').click(); document.querySelector('[data-map-mode=overview]').click()");
  assert.equal(await state("document.querySelector('#map-overview-empty').textContent"), 'No captured resources are available.');
  assert.equal(await state("document.querySelector('#map-overview-search').disabled"), true);
  assert.equal(await state("document.querySelector('#map-overview-results').hidden"), true);
  await cdp('Emulation.setScriptExecutionDisabled', {value: true});
  await cdp('Page.navigate', {url: `${address}/no-script`});
  await until(async () => {
    const frame = await cdp('Page.getFrameTree');
    if (!frame.frameTree.frame.url.endsWith('/no-script')) return false;
    const {root} = await cdp('DOM.getDocument', {depth: -1});
    const {outerHTML} = await cdp('DOM.getOuterHTML', {nodeId: root.nodeId});
    return outerHTML.includes('<noscript><p class="state-notice">Enable JavaScript');
  }, 'No-script fallback is absent');
  assert.deepEqual(runtimeErrors, []);
});

test('browser and Unraid locales drive the live workspace while diagnostics JSON stays stable', {timeout: 45_000}, async t => {
  const html = await readFile(new URL('index.html', assets), 'utf8');
  const name = `${hostileName} {kind}`;
  const workload = {...second, name};
  const dependent = {id: 'service:example', kind: 'service', name: 'Example service'};
  const prerequisite = {...edge, from: dependent.id, to: workload.id, relation: 'requires'};
  const graph = {...initialGraph, nodes: [first, workload, dependent], edges: [edge, prerequisite]};
  const snapshotID = 'f'.repeat(64);
  const timing = {
    ...diagnosticSummary.discovery.attempts[0],
    duration: '15s_to_30s',
  };
  const summary = {...diagnosticSummary, discovery: {...diagnosticSummary.discovery, attempts: [timing]}};
  const historyWarning = 'Inventory refreshed. The history copy could not be saved.';
  let refreshWarning = historyWarning;
  const server = createServer(async (request, response) => {
    try {
      const url = new URL(request.url, 'http://localhost');
      if (await serveBrowserAsset(url.pathname, response)) return;
      if (url.pathname === '/localized' || url.pathname === '/localized-native') {
        const requested = url.searchParams.get('locale') ?? '';
        const page = url.pathname === '/localized-native'
          ? nativePage(html).replace('data-locale=""', `data-locale="${/^[A-Za-z_-]{0,12}$/.test(requested) ? requested : ''}"`)
          : html;
        response.writeHead(200, {'Content-Type': 'text/html; charset=utf-8', 'Content-Security-Policy': "default-src 'self'; object-src 'none'"});
        return response.end(page);
      }
      const route = url.pathname === '/gateway' ? url.searchParams.get('route') : url.pathname.slice('/api/v1/'.length);
      switch (route) {
        case 'refresh':
          return json(response, {status: 'ok', warning: refreshWarning});
        case 'graph':
          return json(response, graph, 200, {'X-ImpactGuard-Snapshot-ID': snapshotID});
        case 'status':
          return json(response, {snapshot_id: snapshotID, freshness: 'fresh', capture_freshness: 'fresh', collected_at: capture, coverage});
        case 'impact': {
          const selected = graph.nodes.find(node => node.id === url.searchParams.get('node'));
          const traces = selected === first ? [[workload, [edge]], [dependent, [prerequisite, edge]]] : [[dependent, [prerequisite]]];
          const impacts = traces.map(([node, hops]) => ({
            ...node,
            classification: 'observed',
            depth: hops.length,
            path: [node.id, ...hops.map(hop => hop.to)],
            hops,
            evidence: edge.evidence,
          }));
          return json(response, {
            selected, impacts, observed_count: impacts.length, inferred_count: 0,
            scenario: url.searchParams.get('scenario'), collected_at: capture, snapshot_id: snapshotID,
            freshness: 'fresh', capture_freshness: 'fresh', coverage, risk: 'low', risk_score: 0,
          });
        }
        case 'planner':
          return json(response, {action: 'stop_container', snapshot_id: snapshotID, report: {selected: workload, impacts: []},
            components: [{id: dependent.id, state: 'affected'}], relationships: [{...prerequisite, state: 'broken'}]}, 200,
          {'X-ImpactGuard-Snapshot-ID': snapshotID});
        case 'diagnostics':
          return json(response, summary);
        default:
          return response.writeHead(404).end();
      }
    } catch {
      response.destroy();
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => {
    server.close();
    server.closeAllConnections();
  });

  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const address = `http://127.0.0.1:${server.address().port}`;
  const userAgent = await evaluate('navigator.userAgent');
  const cases = [
    {requested: '', browser: 'fr-FR', locale: 'en-US', dir: 'ltr'},
    {requested: 'fr_FR', browser: 'ar', locale: 'fr-FR', dir: 'ltr'},
    {requested: 'ar', browser: 'fr-FR', locale: 'ar', dir: 'rtl'},
    {browser: 'pl', locale: 'pl-PL', dir: 'ltr'},
    {browser: 'id', locale: 'id-ID', dir: 'ltr'},
  ];
  const byId = id => `document.getElementById(${JSON.stringify(id)})`;
  const read = id => evaluate(`${byId(id)}.textContent.trim()`);
  const click = id => evaluate(`${byId(id)}.click()`);
  const clean = value => value.replace(/[\u2066-\u2069]/gu, '');
  let baseline;
  for (const {requested, browser, locale, dir} of cases) {
    const native = requested !== undefined;
    const catalog = JSON.parse(await readFile(new URL(`locales/${locale}.json`, assets), 'utf8'));
    const msg = source => catalog.messages[source];
    const analysis = async count => {
      const key = 'Analysis complete. {count} potentially affected components.';
      const form = new Intl.PluralRules(locale).select(count);
      const expected = catalog.plurals[key][form].replace('{count}', new Intl.NumberFormat(locale).format(count));
      await until(async () => clean(await read('results-status')) === expected, `${locale} did not render the analysis plural form for ${count}`);
    };
    await cdp('Emulation.setUserAgentOverride', {userAgent, acceptLanguage: browser});
    const path = native ? `/localized-native?locale=${encodeURIComponent(requested)}` : '/localized';
    await cdp('Page.navigate', {url: address + path});
    await until(async () => await read('selected-badge') === first.name, `${locale} did not finish the initial analysis`);
    assert.equal(await evaluate('navigator.languages[0]'), browser);
    assert.deepEqual(await evaluate(`(() => {
      const root = ${byId('impactguard-app')};
      return [root.lang, root.dir, getComputedStyle(root).direction, document.documentElement.lang, document.documentElement.dir];
    })()`), [locale, dir, dir, native ? 'en' : locale, native ? '' : dir]);
    assert.equal(await read('explorer-tab'), msg('Dependency Map'));
    assert.equal(await read('mode'), msg('Read-only snapshot'));
    const sidebarLabel = await evaluate("document.querySelector('.sidebar').getAttribute('aria-label')");
    assert.equal(sidebarLabel, msg('About ImpactGuard'));
    if (locale !== 'en-US') {
      assert.notEqual(await read('explorer-tab'), 'Dependency Map');
      assert.notEqual(sidebarLabel, 'About ImpactGuard');
    }
    await analysis(2);
    assert.equal(await read('impact-affected-heading'), msg('Affected components'));
    assert.equal(await read('impact-export-heading'), msg('Download impact report'));
    assert.equal(await evaluate("document.querySelector('#results-content details')"), null);

    if (locale === 'fr-FR') {
      assert.ok((await read('refresh-status')).includes(msg(historyWarning)));
      refreshWarning = diagnosticsSecret;
      await click('refresh');
      await until(async () => (await read('refresh-status')).includes(msg('Inventory refreshed with a warning.')), 'French refresh did not render the safe fallback');
      assert.doesNotMatch(await read('refresh-status'), new RegExp(diagnosticsSecret));
      refreshWarning = historyWarning;
    }

    assert.equal(await evaluate(`Array.from(${byId('component')}.options).find(option => option.value === ${JSON.stringify(workload.id)}).textContent.includes(${JSON.stringify(name)})`), true);
    assert.equal(await evaluate("Boolean(document.querySelector('#impactguard-app img[src=\"x\"], #impactguard-app b'))"), false);
    await evaluate(`(() => {
      const choose = ${byId('component')};
      choose.value = ${JSON.stringify(workload.id)};
      choose.dispatchEvent(new Event('change'));
    })()`);
    assert.equal(await read('results-status'), msg('Run an impact analysis for the selected component.'));
    await click('run');
    await until(async () => await read('selected-badge') === name, `${locale} changed the literal component name`);
    await analysis(1);

    if (dir === 'rtl') {
      await evaluate(`(() => {
        const tab = ${byId('explorer-tab')};
        tab.focus();
        tab.dispatchEvent(new KeyboardEvent('keydown', {key: 'ArrowLeft', bubbles: true, cancelable: true}));
      })()`);
      assert.equal(await evaluate('document.activeElement.id'), 'planner-tab');
    } else {
      await click('planner-tab');
    }
    assert.equal(await read('planner-tab'), msg('Planner'));
    assert.equal(await read('planner-heading'), msg('Maintenance Planner'));
    assert.equal(await evaluate("document.querySelector('label[for=planner-kind]').textContent"), msg('Resource type'));
    assert.equal(await evaluate("document.querySelector('label[for=planner-target]').textContent"), msg('Component'));
    assert.equal(await evaluate(`${byId('planner-kind')}.options[0].text`), msg('All types'));
    const stop = 'document.querySelector(\'[data-planner-action="stop_container"]\')';
    assert.equal(await evaluate(`${stop}.textContent`), msg('Simulate container stop'));
    await evaluate(`${stop}.click()`);
    await until(async () => await read('planner-status') === msg('Simulation updated.'), `${locale} did not render the Planner preview`);
    const affected = '{count} potentially affected components';
    const affectsOne = catalog.plurals[affected][new Intl.PluralRules(locale).select(1)]
      .replace('{count}', new Intl.NumberFormat(locale).format(1));
    assert.ok(clean(await read('planner-summary')).includes(affectsOne), `${locale} did not format the Planner impact count`);
    for (const [tab, label] of [['history-tab', 'History'], ['findings-tab', 'Findings'], ['diagnostics-tab', 'Diagnostics']]) {
      if (dir === 'rtl') {
        await evaluate("document.activeElement.dispatchEvent(new KeyboardEvent('keydown', {key: 'ArrowLeft', bubbles: true, cancelable: true}))");
        assert.equal(await evaluate('document.activeElement.id'), tab);
      } else {
        await click(tab);
      }
      assert.equal(await read(tab), msg(label));
    }
    await until(async () => await read('diagnostic-status') === msg('The support file is ready to preview or download.'),
      `${locale} did not finish loading diagnostics`);
    assert.equal(await read('diagnostic-environment-heading'), msg('Environment'));
    assert.equal(await read('coverage-heading'), msg('Data coverage'));
    assert.equal(await evaluate('document.documentElement.scrollWidth'), await evaluate('document.documentElement.clientWidth'));
    assert.equal(await read('diagnostic-download'), msg('Download sanitized JSON'));
    assert.equal(await read('diagnostic-filename'), 'impactguard-diagnostics.json');
    assert.equal(await evaluate("document.querySelector('#diagnostic-file strong').textContent"), msg('Preview support file'));
    assert.equal(await evaluate("document.querySelector('#diagnostic-preview').getAttribute('aria-label')"), msg('Preview support file'));
    assert.equal(await read('diagnostic-reload'), msg('Reload diagnostics'));
    const preview = await read('diagnostic-preview');
    const bundle = JSON.parse(preview);
    assert.equal(bundle.sanitized, true);
    assert.equal(bundle.server.discovery.attempts[0].duration, timing.duration);
    assert.ok(bundle.browser.operations.some(event => event.operation === 'impact' && event.outcome === 'ok'));
    assert.doesNotMatch(preview, /PRIVATE_DIAGNOSTIC_SENTINEL|<img|\{kind\}|\/private\/snapshots|container:db/);
    if (!baseline) baseline = bundle;
    assert.deepEqual(bundle.server, baseline.server);
    assert.deepEqual(bundle.browser.scenario, baseline.browser.scenario);
  }
  assert.deepEqual(runtimeErrors, []);
});

test('verified identities unite network and template cards while preserving Docker, VM and storage evidence', {timeout: 25_000}, async t => {
  const installed = {id: 'container:app', name: 'Example-app', kind: 'container', attributes: {
    state: 'running', image: 'ghcr.io/example/long-container-image:1.0', network_mode: 'bridge',
    ports_configured: JSON.stringify({'7878/tcp': [{HostIP: '', HostPort: '7878'}]}),
    ports_live: JSON.stringify({'7878/tcp': [{HostIP: '', HostPort: '8787'}]}),
  }};
  const saved = {id: 'template:app', name: installed.name, kind: 'docker_template', attributes: {
    template_status: 'different', template_differences: 'paths,ports', network_mode: 'bridge',
    ports_configured: JSON.stringify({'7878/tcp': [{HostIP: '', HostPort: '8787'}]}),
  }};
  const savedOnly = {id: 'template:archive', name: 'Saved-only example', kind: 'docker_template', attributes: {template_status: 'saved_only'}};
  const stopped = {id: 'container:stopped', name: 'Stopped example', kind: 'container', attributes: {state: 'exited'}};
  const oldAssignment = {id: 'container:old', name: 'Old assignment', kind: 'container', attributes: {state: 'exited'}};
  const bridge = {id: 'docker-network:present', name: 'bridge', kind: 'network', attributes: {
    namespace: 'docker', inventory_aliases: '["docker-network-name:previous","docker-template-network:previous"]',
  }};
  const vmBridge = {id: 'libvirt-bridge:sample', name: 'bridge', kind: 'network', attributes: {manager: 'libvirt', network_type: 'bridge'}};
  const share = {id: 'share:sample', name: 'Example share', kind: 'share', attributes: {
    storage_primary_kind: 'pool', storage_primary: 'Example pool', storage_secondary_kind: 'array',
    storage_mover: 'primary_to_secondary',
  }};
  const path = {id: 'path:sample', name: '/mnt/user/example/<svg>', kind: 'storage_path', attributes: {
    storage_resolution: 'virtual_share', storage_backing_candidates: '1', storage_backing_reported: '2',
    storage_share_backing_reason: 'multiple_locations',
  }};
  const missing = {id: 'path:missing', name: '/mnt/pool/config/deep/leaf', kind: 'storage_path', attributes: {
    storage_resolution: 'missing', storage_existing_parent: '/mnt/pool/config', storage_missing_suffix: 'deep/leaf',
  }};
  const remote = {id: 'path:remote', name: '/mnt/remotes/media/example', kind: 'storage_path', attributes: {
    storage_resolution: 'unresolved', storage_unresolved_reason: 'external_mount',
    storage_mount_kind: 'smb', storage_mount_point: '/mnt/remotes/media',
  }};
  const engine = {id: 'service:docker-engine', name: 'Docker engine', kind: 'service', attributes: {
    docker_engine_state: 'active', docker_engine_storage: 'directory',
  }};
  const verified = {id: 'path:verified', name: '/mnt/cache_apps/system/docker/docker-xfs.img', kind: 'storage_path',
    attributes: {storage_resolution: 'verified', mount_type: 'file'}};
  const links = (from, to, relation, source, detail, confidence = 'observed') => ({
    from: from.id, to: to.id, relation, confidence, evidence: [{source, detail, observed_at: capture}],
  });
  const graph = {...initialGraph, nodes: [installed, saved, savedOnly, stopped, oldAssignment, bridge, vmBridge,
    share, path, missing, remote, engine, verified, first], edges: [
    links(installed, path, 'mounts', 'docker inspect', 'bind mount /live-config from /mnt/user/example/<svg> (writable: true)'),
    links(saved, path, 'configured_for', 'Unraid Docker template', 'Saved bind mount /config (read only: true)'),
    links(saved, missing, 'configured_for', 'Unraid Docker template', 'Saved bind mount /old-config (read only: true)'),
    links(installed, bridge, 'attached_to', 'docker inspect', 'Active Docker endpoint on bridge'),
    links(saved, bridge, 'configured_for', 'Unraid Docker template', 'Saved Docker network assignment.'),
    links(savedOnly, bridge, 'configured_for', 'Unraid Docker template', 'Saved Docker network assignment.'),
    links(stopped, bridge, 'configured_for', 'docker inspect', 'Stored Docker network assignment: bridge'),
    links(oldAssignment, bridge, 'configured_for', 'Docker unresolved network reference',
      'The recorded Docker network ID is absent from the current inventory.'),
    links(path, share, 'within_share', 'Unraid user share path', 'Configured path uses the user virtual share view.'),
    links(path, first, 'hosted_on', 'Unraid share entry location and kernel mount table', '', 'inferred'),
    links(installed, engine, 'requires', 'docker inspect', 'The inspected container uses the local Docker engine.'),
    links(engine, verified, 'hosted_on', 'Docker engine mount', 'The local Docker data root is backed by this loop image.'),
    links(verified, first, 'hosted_on', 'Unraid disks.ini and kernel mount table', 'The configured path is on the verified fixture pool.'),
  ], coverage: [...coverage, {source: 'docker-templates', status: 'complete'}]};
  const html = (await readFile(new URL('index.html', assets), 'utf8'))
    .replace('<head>', '<head><link rel="stylesheet" href="/native-definition-lists.css">');
  let templateRequests = 0;
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    if (url.pathname === '/api/v1/graph') return json(response, {...graph, snapshot_id: '9'.repeat(64)});
    if (url.pathname === '/api/v1/status') return json(response, {snapshot_id: '9'.repeat(64), freshness: 'fresh', age_seconds: 10, coverage: graph.coverage});
    if (url.pathname === '/api/v1/impact') {
      if (url.searchParams.get('node') === saved.id) templateRequests += 1;
      return json(response, {selected: installed, scenario: 'failure', impacts: [],
        risk: 'low', observed_count: 0, inferred_count: 0});
    }
    if (url.pathname === '/native-definition-lists.css') {
      // Unraid 7.4.1 default-base.css applies its desktop definition-list rules page-wide.
      response.writeHead(200, {'Content-Type': 'text/css'});
      return response.end(`@media (min-width: 769px) {
        dl { grid-template-columns: 35% 1fr; align-items: baseline; }
        dt { text-align: right; }
        dd { display: flex; flex-direction: column; gap: .5rem; }
      }`);
    }
    if (await serveBrowserAsset(url.pathname, response)) return;
    if (url.pathname !== '/') return response.writeHead(404).end();
    response.writeHead(200, {'Content-Type': 'text/html', 'Content-Security-Policy': "default-src 'self'; object-src 'none'"});
    response.end(html);
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => {
    server.close();
    server.closeAllConnections();
  });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const click = selector => evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);
  const evidence = () => evaluate("document.querySelector('#map-evidence').textContent");
  const evidenceSection = name => evaluate(`document.querySelector('#map-evidence [data-evidence-section="${name}"]').textContent`);
  const connections = (surface, target) => evaluate(`Array.from(document.querySelectorAll(${JSON.stringify(
    `${surface} [data-edge-from="${installed.id}"][data-edge-to="${target.id}"]`,
  )}), edge => edge.dataset.edgeRelation)`);
  const visibleLegend = attribute => evaluate(`Array.from(document.querySelectorAll('#map-legend [data-' + ${JSON.stringify(attribute)} + ']'))
    .filter(control => !control.closest('[hidden]')).map(control => control.getAttribute('data-' + ${JSON.stringify(attribute)})).sort()`);
  const legendButton = key => `#map-legend button[data-legend-key="${key}"]`;
  const pressed = key => evaluate(`document.querySelector(${JSON.stringify(legendButton(key))}).getAttribute('aria-pressed')`);
  const matchedNetworkRoles = () => evaluate(`Array.from(document.querySelectorAll('#network-plot .map-edge[data-legend-match="true"]'),
    line => line.dataset.networkRole)`);
  const diagramState = () => evaluate(`{
    const plot = document.querySelector('#network-plot');
    ({transform: plot.getAttribute('transform'), scope: document.querySelector('#graph-scope').textContent,
      confidence: document.querySelector('#map-confidence').value, relation: document.querySelector('#map-relation').value,
      nodes: Array.from(plot.querySelectorAll('.map-node'), node => node.getAttribute('transform')),
      connections: Array.from(plot.querySelectorAll('.edge-line'), line => line.getAttribute('d'))});
  }`);
  const assertStackedDetails = async () => {
    const {left, width, rows} = await evaluate(`{
      const facts = document.querySelector('#map-evidence .map-node-facts');
      const {left, width} = facts.getBoundingClientRect();
      const rows = [...facts.children].map(row => ({
        row: row.getBoundingClientRect().toJSON(),
        label: row.firstElementChild.getBoundingClientRect().toJSON(),
        value: row.lastElementChild.getBoundingClientRect().toJSON(),
        alignment: getComputedStyle(row.firstElementChild).textAlign,
        overflow: row.lastElementChild.scrollWidth - row.lastElementChild.clientWidth,
      }));
      ({left, width, rows});
    }`);
    assert.equal(rows.length, 4);
    for (const [index, {row, label, value, alignment, overflow}] of rows.entries()) {
      assert.ok(Math.abs(row.left - left) < 1 && Math.abs(row.width - width) < 1, 'Each detail must use the full row');
      assert.ok(index === 0 || row.top >= rows[index - 1].row.bottom, 'Details must be stacked without overlap');
      assert.equal(alignment, 'start');
      assert.ok(Math.abs(label.left - value.left) < 1 && value.top >= label.bottom, 'The value must start directly below its label');
      assert.ok(overflow <= 1, 'Long values must wrap inside the pane');
    }
  };
  const pick = id => evaluate(`{
    const select = document.querySelector('#component');
    select.value = ${JSON.stringify(id)};
    select.dispatchEvent(new Event('change'));
  }`);
  await cdp('Emulation.setDeviceMetricsOverride', {width: 1440, height: 920, deviceScaleFactor: 1, mobile: false});
  await cdp('Page.navigate', {url: `http://127.0.0.1:${server.address().port}/`});
  await until(() => evaluate("document.querySelector('#selected-badge')?.textContent === 'Example-app'"), 'Installed workload did not load');
  assert.match(await evidenceSection('details'), /Container imageghcr\.io\/example\/long-container-image:1\.0.*Published ports at capture8787 → 7878\/tcp/);
  await assertStackedDetails();
  await cdp('Emulation.setDeviceMetricsOverride', {width: 320, height: 920, deviceScaleFactor: 1, mobile: false});
  await assertStackedDetails();
  await cdp('Emulation.setDeviceMetricsOverride', {width: 1440, height: 920, deviceScaleFactor: 1, mobile: false});

  assert.match(await evidenceSection('saved-template'), /Configuration differs.*Paths and Ports.*bridge.*8787 → 7878\/tcp/);
  assert.equal(await evaluate("Array.from(document.querySelector('#component').options, option => option.value).includes('template:app')"), false);
  assert.deepEqual(await evaluate("Array.from(document.querySelector('#component').options, option => option.textContent).filter(text => text.startsWith('bridge · ')).sort()"),
    ['bridge · Docker network', 'bridge · VM bridge']);
  const search = (selector, value) => evaluate(`{
    const input = document.querySelector(${JSON.stringify(selector)});
    input.value = ${JSON.stringify(value)};
    input.dispatchEvent(new Event('input'));
  }`);
  await search('#node-search', 'VM bridge');
  assert.deepEqual(await evaluate("Array.from(document.querySelector('#component').options, option => option.value)"), [vmBridge.id]);
  await search('#node-search', '');
  await pick(installed.id);
  assert.equal(await evaluate("document.querySelector('#run').disabled"), false);
  assert.deepEqual(await visibleLegend('legend-group'), ['evidence', 'network']);
  assert.deepEqual(await visibleLegend('legend-key'), ['evidence:inferred', 'evidence:observed', 'network:live']);
  await pick(savedOnly.id);
  assert.equal(await evaluate("document.querySelector('#run').disabled && document.querySelector('#scenario').disabled"), true);
  assert.match(await evaluate("document.querySelector('#results-status').textContent"), /configuration review/);
  assert.equal(templateRequests, 0);

  await pick(bridge.id);
  assert.deepEqual(await evaluate(`[...document.querySelectorAll('#network-svg g[data-network-role]')].map(group => group.dataset.networkRole).sort()`),
    ['configured', 'live', 'template', 'unconfirmed']);
  assert.deepEqual(await evaluate(`Object.fromEntries([...document.querySelectorAll('#network-svg g[data-network-role]')]
    .map(group => [group.dataset.networkRole, getComputedStyle(group.querySelector('.edge-line')).strokeDasharray]))`),
    {live: 'none', configured: '10px, 4px', template: '2px, 4px', unconfirmed: '2px, 5px'});
  assert.equal(await evaluate("document.querySelector('#network-svg .map-network-role-glyph text').textContent"), '?');
  assert.deepEqual(await visibleLegend('legend-group'), ['network'], 'Network line styles should have their own group');
  assert.deepEqual(await visibleLegend('legend-key'), ['network:configured', 'network:live', 'network:template', 'network:unconfirmed']);
  assert.ok(await evaluate(`document.querySelector('#graph-scope').getBoundingClientRect().bottom
    <= document.querySelector('#map-legend').getBoundingClientRect().top`), 'Diagram totals should sit above the map key');
  const beforeHighlight = await diagramState();
  assert.match(beforeHighlight.scope, /5 components.*4 relationships/s);
  await click(legendButton('network:live'));
  assert.equal(await pressed('network:live'), 'true');
  assert.deepEqual(await matchedNetworkRoles(), ['live']);
  assert.deepEqual(await diagramState(), beforeHighlight, 'Highlighting should preserve relationships, geometry and filters');
  assert.ok(await evaluate(`{
    const style = role => getComputedStyle(document.querySelector('#network-plot .map-edge[data-network-role="' + role + '"]'));
    Number(style('configured').opacity) > 0 && Number(style('live').opacity) > Number(style('configured').opacity);
  }`), 'Other connectors should be dimmed while remaining visible');
  await evaluate(`document.querySelector('#network-plot .map-edge[data-network-role="configured"]')
    .dispatchEvent(new MouseEvent('click', {bubbles: true}))`);
  assert.match(await evidence(), /Stored Docker network assignment: bridge/);
  await click(legendButton('network:live'));
  assert.equal(await pressed('network:live'), 'false');
  assert.deepEqual(await matchedNetworkRoles(), []);
  await evaluate(`document.querySelector(${JSON.stringify(legendButton('network:live'))}).focus()`);
  for (const type of ['keyDown', 'keyUp']) {
    await cdp('Input.dispatchKeyEvent', {type, key: ' ', code: 'Space', windowsVirtualKeyCode: 32});
  }
  assert.equal(await pressed('network:live'), 'true');
  await cdp('Input.dispatchKeyEvent', {type: 'keyDown', key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27});
  assert.equal(await pressed('network:live'), 'false');
  assert.equal(await evaluate("document.activeElement.dataset.legendKey"), 'network:live');
  assert.deepEqual(await matchedNetworkRoles(), []);

  await click('[data-map-mode="diagram"]');
  await cdp('Emulation.setDeviceMetricsOverride', {width: 320, height: 920, deviceScaleFactor: 1, mobile: false});
  const mobileLegend = await evaluate(`{
    const legend = document.querySelector('#map-legend');
    const bounds = legend.getBoundingClientRect();
    const items = [...legend.querySelectorAll('button[data-legend-key]')].filter(item => !item.closest('[hidden]'))
      .map(item => item.getBoundingClientRect());
    ({fits: items.every(item => item.left >= bounds.left && item.right <= bounds.right),
      rows: new Set(items.map(item => Math.round(item.top))).size});
  }`);
  assert.ok(mobileLegend.fits && mobileLegend.rows > 1, 'Legend buttons should wrap within a narrow viewport');
  await cdp('Emulation.setDeviceMetricsOverride', {width: 1440, height: 920, deviceScaleFactor: 1, mobile: false});
  await click(legendButton('network:configured'));
  await evaluate(`document.querySelector(${JSON.stringify(legendButton('network:configured'))}).focus()`);
  const setRelationship = value => evaluate(`{
    const select = document.querySelector('#map-relation');
    select.value = ${JSON.stringify(value)};
    select.dispatchEvent(new Event('change'));
  }`);
  await setRelationship('attached_to');
  assert.deepEqual(await visibleLegend('legend-key'), ['network:live']);
  assert.deepEqual(await matchedNetworkRoles(), [], 'A filter that removes the selected line style should clear the highlight');
  assert.equal(await evaluate('document.activeElement.id'), 'map-diagram', 'A disappearing legend button should move focus to the diagram');
  assert.match((await diagramState()).scope, /2 components.*1 relationship.*3 components hidden by filters/s);
  await setRelationship('');
  assert.equal(await pressed('network:configured'), 'false', 'Restoring the line style should not resurrect the old highlight');
  await click('[data-map-mode="list"]');
  assert.deepEqual(await visibleLegend('legend-group'), [], 'List view should retain the totals without diagram line controls');
  await click('#graph-relations [data-network-role="live"]');
  assert.match(await evidence(), /Active Docker endpoint on bridge/);
  assert.match(await evidence(), /Saved Docker network assignment\./);
  await click('#graph-relations [data-network-role="unconfirmed"]');
  assert.match(await evidence(), /The recorded Docker network ID is absent from the current inventory\./);

  await pick(installed.id);
  await click('[data-map-mode="diagram"]');
  assert.deepEqual(await connections('#network-plot', path), ['mounts'], 'A matching installed mount and template should draw one connector');
  assert.deepEqual(await connections('#network-plot', missing), ['configured_for'], 'A different saved path should keep its own connector');
  await click('[data-map-mode="list"]');
  assert.deepEqual(await connections('#graph-relations', path), ['mounts']);
  await click(`#graph-relations [data-edge-from="${installed.id}"][data-edge-to="${path.id}"]`);
  let storageRecords = await evidenceSection('records');
  assert.match(storageRecords, /docker inspect.*\/live-config/);
  assert.match(storageRecords, /Unraid Docker template.*Saved bind mount \/config \(read only: true\)/);
  await setRelationship('mounts');
  assert.deepEqual(await connections('#graph-relations', path), ['mounts']);
  storageRecords = await evidenceSection('records');
  assert.match(storageRecords, /docker inspect.*\/live-config/);
  assert.doesNotMatch(storageRecords, /Unraid Docker template/);
  await setRelationship('configured_for');
  assert.deepEqual(await connections('#graph-relations', path), ['configured_for']);
  storageRecords = await evidenceSection('records');
  assert.match(storageRecords, /Unraid Docker template.*\/config/);
  assert.doesNotMatch(storageRecords, /docker inspect|\/live-config/);
  await setRelationship('');
  await click('#map-evidence .map-evidence-endpoints > div:last-child button');
  await click('#map-evidence [data-focus-target]');
  assert.equal(await evaluate("document.querySelector('#component').value"), path.id);
  assert.match(await evidence(), /1 of 2 reported locations matched/);
  assert.equal(await evaluate("document.querySelector('#map-evidence svg')"), null);
  assert.equal(await evaluate("document.querySelector('#run').disabled"), false);

  await pick(share.id);
  assert.match(await evidence(), /Primary storageExample poolSecondary storageArrayMover directionPrimary to secondary/);
  await pick(missing.id);
  assert.match(await evidence(), /Deepest verified parent\/mnt\/pool\/configMissing portiondeep\/leaf/);
  await pick(remote.id);
  assert.match(await evidence(), /SMB mountMount point\/mnt\/remotes\/media/);
  await pick(engine.id);
  assert.match(await evidence(), /Docker engine storage.*Active backing verified.*Saved storage format.*Directory/);
  await click('[data-map-mode="diagram"]');
  await pick(verified.id);
  assert.deepEqual(await visibleLegend('legend-group'), ['evidence']);
  assert.deepEqual(await visibleLegend('legend-key'), ['evidence:observed']);
  assert.match(await evidence(), /docker-xfs\.img.*Physically verified/);
  assert.match(await evidenceSection('prerequisites'), /Cache apps.*hosted on.*observed/);
  assert.match(await evidenceSection('dependents'), /Docker engine storage.*hosted on.*observed/);
  assert.match(await evidenceSection('records'), /Unraid disks\.ini and kernel mount table.*verified fixture pool/);
  assert.match(await evidenceSection('coverage'), /Storage paths.*partial/);
  await click('#map-evidence [data-evidence-peer="pool:cache_apps"]');
  assert.match(await evidenceSection('endpoints'), /From.*docker-xfs\.img.*To.*Cache apps/);
  assert.match(await evidenceSection('records'), /verified fixture pool/);
  await click('#map-evidence .map-evidence-endpoints > div:first-child button');
  assert.equal(await evaluate("document.querySelector('#map-evidence h4').textContent"), verified.name);
  assert.equal(await evaluate("document.activeElement.id"), 'map-evidence-heading');
  await click('[data-map-mode="overview"]');
  await click('[data-overview-kind="docker_template"]');
  assert.equal(await evaluate("document.querySelector('#map-overview-count').textContent"), '1 component');
  assert.match(await evaluate("document.querySelector('#map-overview-rows').textContent"), /Saved-only example.*Saved only/);
  await click('[data-overview-kind="network"]');
  await search('#map-overview-search', 'Docker network');
  assert.deepEqual(await evaluate("Array.from(document.querySelectorAll('#map-overview-rows [data-overview-node]'), row => row.dataset.overviewNode)"), [bridge.id]);
  assert.deepEqual(runtimeErrors, []);
});

test('Planner previews one action on a pinned capture and keeps the evidence and diagram interactive', {timeout: 35_000}, async t => {
  const container = {id: 'container:app', name: 'Test app', kind: 'container'};
  const peer = {id: 'service:client', name: 'Test client', kind: 'service'};
  const path = {id: 'path:config', name: '/mnt/disk1/test/appdata/containers/long-planner-fixture/configuration', kind: 'storage_path'};
  const sharePath = {id: 'path:files', name: '/mnt/user/example/files', kind: 'storage_path',
    attributes: {storage_resolution: 'virtual_share'}};
  const disk = {id: 'disk:1', name: 'Test disk', kind: 'disk', attributes: {storage_device_class: 'pool_member'}};
  const pool = {id: 'pool:cache', name: 'Test pool', kind: 'pool'};
  const network = {id: 'docker-network:planner', name: 'bridge', kind: 'network', attributes: {namespace: 'docker', docker_network_inventory: 'present'}};
  const saved = {id: 'template:planner', name: container.name, kind: 'docker_template', attributes: {template_status: 'matches'}};
  const relationship = (from, to, relation) => ({...edge, from: from.id, to: to.id, relation});
  const mount = {...relationship(container, path, 'mounts'), evidence: [{source: 'docker inspect', detail: 'Installed storage mount fixture'}]};
  const shareMount = relationship(container, sharePath, 'mounts');
  const client = relationship(peer, container, 'requires');
  const backing = relationship(path, disk, 'hosted_on');
  const poolBacking = {...relationship(sharePath, pool, 'hosted_on'), confidence: 'inferred'};
  const attachment = {...relationship(container, network, 'attached_to'), evidence: [{source: 'docker inspect', detail: 'Active endpoint fixture'}]};
  const savedAssignment = {...relationship(saved, network, 'configured_for'), evidence: [{source: 'Unraid Docker template', detail: 'Saved assignment fixture'}]};
  const savedMount = {...relationship(saved, path, 'configured_for'), evidence: [{source: 'Unraid Docker template', detail: 'Saved storage mount fixture'}]};
  const graph = {...initialGraph, nodes: [container, peer, path, sharePath, disk, pool, network, saved],
    edges: [mount, shareMount, client, backing, poolBacking, attachment, savedAssignment, savedMount]};
  const originalSnapshot = 'a'.repeat(64);
  const updatedSnapshot = 'b'.repeat(64);
  let captureID = originalSnapshot;
  let heldAction = 'stop_container';
  let releasePreview;
  let refreshes = 0;
  const requests = [];
  const html = nativePage(await readFile(new URL('index.html', assets), 'utf8'));
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    if (await serveBrowserAsset(url.pathname, response)) return;
    if (url.pathname === '/') {
      response.writeHead(200, {'Content-Type': 'text/html', 'Content-Security-Policy': "default-src 'self'; object-src 'none'"});
      return response.end(html);
    }
    const headers = {'X-ImpactGuard-Snapshot-ID': captureID};
    const node = graph.nodes.find(node => node.id === url.searchParams.get('node'));
    switch (url.searchParams.get('route')) {
      case 'refresh':
        refreshes += 1;
        return json(response, {status: 'ok'});
      case 'graph':
        return json(response, {...graph, snapshot_id: captureID}, 200, headers);
      case 'status':
        return json(response, {snapshot_id: captureID, freshness: 'fresh', collected_at: capture, coverage}, 200, headers);
      case 'impact':
        return json(response, {selected: node, scenario: url.searchParams.get('scenario'), snapshot_id: captureID, impacts: []}, 200, headers);
      case 'planner': {
        const snapshot = url.searchParams.get('snapshot');
        const action = url.searchParams.get('action');
        requests.push({method: request.method, node: node.id, snapshot, action});
        if (snapshot !== captureID) return json(response, {error: {code: 'snapshot_changed'}}, 409, headers);
        const isDisk = node === disk;
        const removal = action === 'remove_container' || action === 'remove_disk';
        const state = action === 'fail_disk' ? 'uncertain' : 'affected';
        const connection = (edge, state) => ({...edge, state});
        const report = {selected: node, scenario: removal ? 'remove' : 'failure', impacts: [], coverage_state: 'partial'};
        if (node === pool) {
          const verified = snapshot === originalSnapshot;
          const pathState = verified ? 'partial' : 'uncertain';
          const hops = [poolBacking].map(({from, to, relation, confidence}) => ({from, to, relation, confidence}));
          report.impacts.push({...sharePath, classification: 'inferred', depth: 1,
            path: [sharePath.id, pool.id], hops, evidence: poolBacking.evidence});
          const body = {action, snapshot_id: snapshot, report, storage_outcome_unknown: false,
            components: [{id: sharePath.id, state: pathState},
              {id: container.id, state: pathState}, {id: peer.id, state: 'uncertain'}],
            relationships: [connection(poolBacking, pathState), connection(shareMount, pathState), connection(client, 'uncertain')]};
          if (verified) body.storage_verification = [{path_id: sharePath.id, observed_at: capture,
            files_on_pool: 3, files_elsewhere: 4, multiple_locations: 2, unverified: 1, complete: false}];
          return json(response, {data: body}, 200, headers);
        }
        const components = isDisk ? [path, container, peer] : [peer];
        const relationships = isDisk
          ? [connection(backing, state === 'uncertain' ? state : 'broken'), connection(mount, state), connection(client, state)]
          : [connection(client, 'broken'), connection(attachment, 'broken'),
            ...(removal ? [connection(mount, 'broken'), connection(shareMount, 'broken')] : [])];
        const body = {action, snapshot_id: snapshot, report, storage_outcome_unknown: isDisk,
          components: components.map(({id}) => ({id, state})), relationships};
        if (action === heldAction) {
          heldAction = '';
          await new Promise(resolve => { releasePreview = resolve; });
        }
        return json(response, {data: body}, 200, headers);
      }
      default:
        return response.writeHead(404).end();
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { releasePreview?.(); server.close(); server.closeAllConnections(); });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const query = selector => `document.querySelector(${JSON.stringify(selector)})`;
  const click = selector => evaluate(`${query(selector)}.dispatchEvent(new MouseEvent('click', {bubbles: true}))`);
  const available = selector => evaluate(`Boolean(${query(selector)})`);
  const read = selector => evaluate(`${query(selector)}.textContent`);
  const attribute = (selector, name) => evaluate(`${query(selector)}.getAttribute(${JSON.stringify(name)})`);
  const action = key => `[data-planner-action="${key}"]`;
  const card = id => `#planner-network-plot [data-node-id="${id}"]`;
  const arrow = edge => `#planner-network-plot [data-edge-from="${edge.from}"][data-edge-to="${edge.to}"]`;
  const simulationLegend = state => `#planner-map-legend button[data-legend-key="simulation:${state}"]`;
  const visibleSimulationLegend = () => evaluate(`Array.from(document.querySelectorAll('#planner-map-legend [data-legend-group="simulation"] button'))
    .filter(control => !control.closest('[hidden]')).map(control => control.dataset.legendKey.split(':')[1]).sort()`);
  const pathWidth = () => evaluate(`${query(`${card(path.id)} .map-node-box`)}.width.baseVal.value`);
  const waitForPreview = () => until(async () => (await read('#planner-status')) === 'Simulation updated.', 'The Planner preview did not update');
  const choose = (selector, value) => evaluate(`{
    const target = ${query(selector)};
    target.value = ${JSON.stringify(value)};
    target.dispatchEvent(new Event('change', {bubbles: true}));
  }`);
  const selectValue = selector => evaluate(`${query(selector)}.value`);
  const optionValues = selector => evaluate(`Array.from(${query(selector)}.options, option => option.value)`);
  const bounds = selector => evaluate(`${query(selector)}.getBoundingClientRect().toJSON()`);
  const fileVerification = '#planner-map-evidence [data-evidence-section="file-verification"]';
  const fileCounts = () => evaluate(`Array.from(${query(fileVerification)}.querySelectorAll('dl > div'),
    row => [row.querySelector('dt').textContent, row.querySelector('dd').textContent]).slice(-5, -1)`);

  await cdp('Emulation.setDeviceMetricsOverride', {width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false});
  await cdp('Page.navigate', {url: `http://127.0.0.1:${server.address().port}/`});
  await until(async () => (await read('#node-count')) === '7', 'Planner fixture did not load');
  await click('#planner-tab');
  assert.deepEqual(await optionValues('#planner-kind'), ['', 'container', 'disk', 'pool']);
  assert.deepEqual(await optionValues('#planner-target'), [container.id, disk.id, pool.id]);
  await choose('#planner-kind', 'pool');
  assert.deepEqual(await optionValues('#planner-target'), [pool.id]);
  assert.equal(await available(card(pool.id)), true);
  assert.deepEqual(await visibleSimulationLegend(), [], 'An idle planner should omit simulation legend items');
  assert.equal(await evaluate(`${query(action('offline_pool'))}.hidden`), false);
  await click(action('offline_pool'));
  await waitForPreview();
  assert.equal(await attribute(card(sharePath.id), 'data-simulation-state'), 'partial');
  assert.equal(await attribute(arrow(poolBacking), 'data-simulation-state'), 'partial');
  assert.equal(await attribute(arrow(poolBacking), 'data-confidence'), 'inferred');
  assert.equal(await read(`${arrow(poolBacking)} .map-simulation-glyph text`), '◐');
  assert.equal(await available(`${arrow(poolBacking)} .edge-break-tail`), false);
  assert.equal(await attribute(card(container.id), 'data-simulation-state'), 'partial');
  assert.match(await read('#planner-summary'), /2 potentially affected components.*1 component with uncertain impact.*1 path with verified file impact/s);
  assert.deepEqual(await visibleSimulationLegend(), ['partial', 'unavailable', 'uncertain']);
  await click(simulationLegend('partial'));
  assert.equal(await attribute(simulationLegend('partial'), 'aria-pressed'), 'true');
  assert.equal(await attribute(arrow(poolBacking), 'data-legend-match'), 'true');
  assert.equal(await attribute(card(container.id), 'data-legend-match'), 'true');
  assert.notEqual(await attribute(arrow(client), 'data-legend-match'), 'true');
  assert.equal(await available('#network-plot [data-legend-match="true"]'), false);
  await click(arrow(poolBacking));
  assert.match(await read('#planner-map-evidence'), /hosted on/);
  await choose('#planner-map-confidence', 'observed');
  assert.equal(await available(arrow(poolBacking)), false);
  assert.doesNotMatch(await read('#planner-map-evidence'), /hosted on/,
    'Filtering out the selected connector should also clear its inspector details');
  await choose('#planner-map-confidence', '');
  await click(arrow(poolBacking));
  const expectedCounts = [
    ['Files found only on this pool', '3'],
    ['Files verified on other storage', '4'],
    ['Files with multiple reported locations', '2'],
    ['Entries with unverified backing', '1'],
  ];
  assert.deepEqual(await fileCounts(), expectedCounts);
  assert.match(await read(fileVerification), /Some files or folders could not be checked/);
  await click(card(sharePath.id));
  assert.deepEqual(await fileCounts(), expectedCounts);
  await click(`#planner-map-impacts [data-impact-id="${sharePath.id}"]`);
  assert.deepEqual(await fileCounts(), expectedCounts);
  await click('#planner-undo');
  assert.equal(await available(fileVerification), false);
  assert.equal(await attribute(card(sharePath.id), 'data-simulation-state'), null);
  assert.deepEqual(await visibleSimulationLegend(), []);
  assert.equal(await available('#planner-network-plot [data-legend-match="true"]'), false);
  await click('#planner-undo');
  assert.equal(await selectValue('#planner-kind'), '');
  assert.equal(await selectValue('#planner-target'), container.id);
  await choose('#planner-kind', 'container');
  assert.deepEqual(await optionValues('#planner-target'), [container.id]);
  await until(() => available(card(container.id)), 'Planner did not render a diagram card for the selected component');
  const [panel, heading, typeSelect, targetSelect, simulate, undo, reset, feedback] = await Promise.all(
    ['.planner-controls', '#planner-heading', '#planner-kind', '#planner-target', action('stop_container'),
      '#planner-undo', '#planner-reset', '#planner-status'].map(bounds),
  );
  assert.ok([heading, typeSelect, feedback].every(box => box.left - panel.left >= 12),
    'Planner heading, fields, and status need inset spacing from the panel border');
  assert.ok(panel.right - reset.right >= 12, 'Planner buttons need inset spacing from the right panel border');
  assert.ok([targetSelect, simulate, undo, reset].every(box => Math.abs(box.bottom - typeSelect.bottom) < 1),
    'Desktop Planner dropdowns and actions should align on one row');
  assert.equal(await evaluate(`{
    const ids = [...document.querySelectorAll('[id]')].map(element => element.id);
    new Set(ids).size === ids.length;
  }`), true, 'The map instances must have independent DOM IDs');

  for (let i = 0; i < 3; i++) await click('#planner-map-zoom-in');
  const zoom = await read('#planner-map-zoom-status');
  assert.ok(Number.parseInt(zoom) > 113, 'Manual zoom should work in the Planner map');
  await evaluate(`${query(card(path.id))}.dispatchEvent(new KeyboardEvent('keydown', {key: 'ArrowDown', bubbles: true, cancelable: true}))`);
  const moved = await attribute(card(path.id), 'transform');
  const originalWidth = await pathWidth();
  assert.ok(originalWidth > 300, 'Fixture should exercise a card wider than the default width');

  await click(action('stop_container'));
  await until(() => releasePreview, 'A change in action did not request a simulation automatically');
  await click(action('remove_container'));
  await waitForPreview();
  releasePreview();
  assert.equal(await attribute(card(container.id), 'data-simulation-state'), 'removed');
  assert.equal(await attribute(card(path.id), 'data-simulation-state'), null, 'Removing a container must keep its bind-mounted path');
  assert.equal(await attribute(card(path.id), 'transform'), moved, 'Live updates must keep the moved card in place');
  assert.equal(await read('#planner-map-zoom-status'), zoom, 'Live updates must preserve the zoom level');
  assert.equal(await evaluate(`document.querySelectorAll(${JSON.stringify(arrow(mount))}).length`), 1,
    'There should be one simulated connector for the mounted and saved versions of the same path');
  assert.equal(await attribute(arrow(mount), 'data-simulation-state'), 'broken');
  assert.equal(await read(`${arrow(mount)} .map-simulation-glyph text`), '×');
  assert.equal(await attribute(`${arrow(mount)} .edge-line`, 'marker-start'), 'url(#planner-ig-observed-arrow)');
  assert.deepEqual(await visibleSimulationLegend(), ['affected', 'broken', 'removed']);
  assert.equal(await evaluate(`Boolean(${query('#planner-map-legend button[data-legend-key="network:live"]')}?.offsetParent)`), false,
    'A simulated break takes precedence over the underlying live network appearance');
  await click(simulationLegend('broken'));
  assert.equal(await attribute(arrow(mount), 'data-legend-match'), 'true');
  assert.equal(await attribute(arrow(attachment), 'data-legend-match'), 'true');
  assert.equal(await attribute(card(path.id), 'transform'), moved);
  assert.equal(await read('#planner-map-zoom-status'), zoom);
  assert.ok(await evaluate(`{
    const connection = ${query(arrow(mount))};
    const line = connection.querySelector('.edge-line');
    const end = line.getPointAtLength(line.getTotalLength());
    const start = connection.querySelector('.edge-break-tail').getPointAtLength(0);
    Math.hypot(end.x - start.x, end.y - start.y) > 4;
  }`), 'A broken relationship must have a visible gap');
  assert.equal(await evaluate(`document.querySelectorAll(${JSON.stringify(arrow(attachment))}).length`), 1);
  assert.equal(await attribute(arrow(attachment), 'data-simulation-state'), 'broken');
  assert.equal(await read(`${arrow(attachment)} .map-simulation-glyph text`), '×');
  await click(arrow(attachment));
  assert.match(await read('#planner-map-evidence'), /Simulated break/);
  assert.match(await read('#planner-map-evidence'), /Saved assignment fixture/);
  await click(arrow(mount));
  assert.match(await read('#planner-map-evidence'), /Simulated break.*Simulate container removal.*interrupts this connection.*Recorded evidence/s);
  const [installedPlanRecord, savedPlanRecord] = await evaluate(`Array.from(
    document.querySelectorAll('#planner-map-evidence [data-evidence-section="records"] li'), row => row.textContent)`);
  assert.match(installedPlanRecord, /mounts.*Simulated break.*Installed storage mount fixture/);
  assert.match(savedPlanRecord, /configured for.*Saved storage mount fixture/);
  assert.doesNotMatch(savedPlanRecord, /Simulated break/);
  assert.equal(await available('#network-plot [data-simulation-state]'), false, 'Planner must leave the dependency map independent');

  releasePreview = undefined;
  heldAction = 'stop_container';
  await click('#planner-undo');
  await until(() => releasePreview, 'Undo did not restore the prior simulation');
  await click('#explorer-tab');
  releasePreview();
  await waitForPreview();
  await click('#planner-tab');
  assert.equal(await attribute(card(container.id), 'data-simulation-state'), 'unavailable');
  assert.equal(await attribute(arrow(mount), 'data-simulation-state'), null);
  assert.equal(await pathWidth(), originalWidth, 'Reopening Planner must size long cards after a hidden preview finished');
  assert.equal(await attribute(card(path.id), 'transform'), moved);
  await click('#planner-reset');
  assert.equal(await attribute(card(container.id), 'data-simulation-state'), null);
  assert.deepEqual(await visibleSimulationLegend(), []);

  await click(card(disk.id));
  await click(`#planner-map-evidence [data-focus-target="${disk.id}"]`);
  assert.equal(await selectValue('#planner-kind'), 'disk', 'Choosing a diagram component must reveal it in the matching dropdown');
  assert.deepEqual(await optionValues('#planner-target'), [disk.id]);
  await click(action('fail_disk'));
  await waitForPreview();
  assert.equal(await attribute(card(disk.id), 'data-simulation-state'), 'unavailable');
  assert.equal(await attribute(arrow(backing), 'data-simulation-state'), 'uncertain');
  assert.equal(await read(`${arrow(backing)} .map-simulation-glyph text`), '?');
  assert.match(await read('#planner-summary'), /3 components with uncertain impact.*emulation/s);

  const beforeFilterChange = requests.length;
  await choose('#planner-kind', '');
  assert.equal(await selectValue('#planner-target'), disk.id);
  assert.equal(await attribute(card(disk.id), 'data-simulation-state'), 'unavailable');
  await click('#planner-undo');
  assert.equal(await selectValue('#planner-kind'), 'disk');
  assert.equal(requests.length, beforeFilterChange, 'Changing only the filter must keep the current preview');

  captureID = updatedSnapshot;
  await click(action('remove_disk'));
  await until(() => evaluate(`!${query('#planner-latest')}.hidden`), 'The Planner did not ask to use the new snapshot');
  const beforeRebase = requests.length;
  assert.equal(await evaluate(`${query(action('remove_disk'))}.disabled`), true);
  assert.equal(await available('#planner-network-plot .edge-break-tail'), false);
  await click('#planner-latest');
  await waitForPreview();
  assert.equal(await selectValue('#planner-kind'), 'disk');
  assert.equal(await selectValue('#planner-target'), disk.id);
  assert.equal(await attribute(arrow(backing), 'data-simulation-state'), 'broken');
  assert.deepEqual(requests.slice(beforeRebase), [{method: 'GET', node: disk.id, snapshot: updatedSnapshot, action: 'remove_disk'}]);
  assert.match(await read('#planner-summary'), /Verify removal feasibility and capacity on the remaining storage/);
  assert.ok(requests.slice(0, beforeRebase).every(request => request.method === 'GET' && request.snapshot === originalSnapshot));
  assert.equal(refreshes, 1, 'Editing or rebasing a plan must not capture the server again');

  await cdp('Emulation.setDeviceMetricsOverride', {width: 768, height: 820, deviceScaleFactor: 1, mobile: false});
  const [tabletType, tabletTarget] = await Promise.all(['#planner-kind', '#planner-target'].map(bounds));
  assert.equal(tabletType.bottom, tabletTarget.bottom, 'Planner dropdowns should stay together at tablet widths');
  assert.equal(await evaluate('document.documentElement.scrollWidth'), await evaluate('document.documentElement.clientWidth'));

  await cdp('Emulation.setDeviceMetricsOverride', {width: 320, height: 820, deviceScaleFactor: 1, mobile: false});
  assert.ok(await evaluate(`${query('#planner-target')}.getBoundingClientRect().top
    > ${query('#planner-kind')}.getBoundingClientRect().bottom`), 'Planner dropdowns should stack on phones');
  await click('#planner-map-mode [data-map-mode="list"]');
  const listedBacking = `#planner-graph-relations [data-edge-from="${backing.from}"][data-edge-to="${backing.to}"]`;
  assert.match(await read(listedBacking), /Simulated break/);
  await click(listedBacking);
  assert.match(await read('#planner-map-evidence'), /Simulated break/);
  await choose('#planner-kind', 'pool');
  await click(action('offline_pool'));
  await waitForPreview();
  assert.doesNotMatch(await read('#planner-summary'), /verified file impact/i);
  const listedPoolBacking = `#planner-graph-relations [data-edge-from="${poolBacking.from}"][data-edge-to="${poolBacking.to}"]`;
  assert.equal(await attribute(listedPoolBacking, 'data-simulation-state'), 'uncertain');
  await click(listedPoolBacking);
  assert.equal(await available(fileVerification), false, 'A new capture without verification must not display earlier proof');
  assert.equal(await evaluate('document.documentElement.scrollWidth'), await evaluate('document.documentElement.clientWidth'));
  assert.deepEqual(runtimeErrors, []);
});

test('hide results filters inferred disks across the diagram, list, and impact report', {timeout: 25_000}, async t => {
  const anchor = {id: 'pool:filters', name: 'Filter pool', kind: 'pool'};
  const certain = {id: 'disk:certain', name: 'Observed member', kind: 'disk'};
  const possible = {id: 'disk:possible', name: 'Possible member', kind: 'disk'};
  const path = {id: 'path:filter', name: '/mnt/user/example', kind: 'storage_path'};
  const lastShare = {id: 'share:last', name: 'Z shared storage', kind: 'share'};
  const possibleDisks = Array.from({length: 15}, (_, i) => ({
    id: `disk:possible-${i}`, name: `Disk candidate ${i + 1}`, kind: 'disk',
  }));
  const relationship = (from, to, confidence) => ({
    from: from.id, to: to.id, confidence, relation: 'requires',
    evidence: [{source: 'docker inspect', detail: 'Fixture evidence', observed_at: capture}],
  });
  const edges = [relationship(certain, anchor, 'observed'), relationship(path, anchor, 'observed'),
    relationship(possible, path, 'inferred'), ...possibleDisks.map(disk => relationship(disk, path, 'inferred')),
    relationship(lastShare, path, 'observed')];
  const graph = {...initialGraph, nodes: [anchor, certain, possible, path, lastShare, ...possibleDisks], edges};
  const report = {selected: anchor, scenario: 'failure', risk: 'moderate', risk_score: 30,
    observed_count: 1, inferred_count: 1, coverage_state: 'complete',
    impacts: [{...certain, classification: 'observed', depth: 1, path: [certain.id, anchor.id], hops: edges.slice(0, 1)},
      {...possible, classification: 'inferred', depth: 2, path: [possible.id, path.id, anchor.id], hops: [edges[2], edges[1]]}]};
  const snapshot = 'd'.repeat(64);
  let requests = 0;
  const html = (await readFile(new URL('index.html', assets), 'utf8'))
    .replace('<html lang="en">', '<html lang="en" class="Theme--black">')
    .replace('<head>', '<head><link rel="stylesheet" href="/fixture-webgui.css">');
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    if (url.pathname === '/fixture-webgui.css') {
      // The Unraid 7.4.1 base styles set a 10px root and size table rows in rems.
      response.writeHead(200, {'Content-Type': 'text/css'});
      return response.end('html {font-size: 62.5%} tbody td {height: 2.6rem; line-height: 2.6rem}');
    }
    if (url.pathname === '/api/v1/graph') return json(response, graph, 200, {'X-ImpactGuard-Snapshot-ID': snapshot});
    if (url.pathname === '/api/v1/status') return json(response, {snapshot_id: snapshot, freshness: 'fresh', coverage});
    if (url.pathname === '/api/v1/impact') {
      requests += 1;
      return json(response, {...report, snapshot_id: snapshot});
    }
    if (await serveBrowserAsset(url.pathname, response)) return;
    if (url.pathname !== '/') return response.writeHead(404).end();
    response.writeHead(200, {'Content-Type': 'text/html', 'Content-Security-Policy': "default-src 'self'; object-src 'none'"});
    response.end(html);
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.close(); server.closeAllConnections(); });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const click = selector => evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);
  const textAt = selector => evaluate(`document.querySelector(${JSON.stringify(selector)}).textContent`);
  const summary = '#result-filters summary';
  const inferred = '#result-filter-options [data-kind="disk"][data-confidence="inferred"]';
  const observed = '#result-filter-options [data-kind="disk"][data-confidence="observed"]';
  const displayedTargets = () => evaluate("[...document.querySelectorAll('#network-plot .map-node')].map(node => node.dataset.nodeId)");
  const card = id => `#network-plot [data-node-id="${id}"]`;
  const position = id => evaluate(`{
    const {e, f} = document.querySelector(${JSON.stringify(card(id))}).transform.baseVal.getItem(0).matrix;
    [e, f];
  }`);
  const scale = () => evaluate("document.querySelector('#network-plot').getCTM().a");
  const rows = '#results-content .impact-list';
  const filterLayout = () => evaluate(`{
    const menu = document.querySelector('.result-filter-menu');
    const {left, right, width} = menu.getBoundingClientRect();
    const headingLines = ['#hide-observed', '#hide-inferred'].map(selector => {
      const text = document.createRange();
      text.selectNodeContents(document.querySelector(selector));
      return text.getClientRects().length;
    });
    const checkbox = document.querySelector('.result-filter-check').getBoundingClientRect();
    ({width, headingLines, checkboxHeight: checkbox.height,
      fits: left >= 0 && right <= document.documentElement.clientWidth && menu.scrollWidth <= menu.clientWidth});
  }`);

  await cdp('Emulation.setDeviceMetricsOverride', {width: 1440, height: 920, deviceScaleFactor: 1, mobile: false});
  await cdp('Page.navigate', {url: `http://127.0.0.1:${server.address().port}/`});
  await until(() => evaluate("document.querySelectorAll('.impact-row').length === 2"), 'Initial impact report did not load');
  const baselineRequests = requests;
  const originalTotals = await textAt('.impact-metrics');
  assert.ok((await displayedTargets()).includes(possible.id));
  const sharePosition = await position(lastShare.id);
  const pathPosition = await position(path.id);
  const originalSeparation = Math.hypot(sharePosition[0] - pathPosition[0], sharePosition[1] - pathPosition[1]);
  const initialScale = await scale();
  await evaluate(`document.querySelector(${JSON.stringify(card(certain.id))}).dispatchEvent(
    new KeyboardEvent('keydown', {key: 'ArrowDown', bubbles: true, cancelable: true}))`);
  const movedPosition = await position(certain.id);
  await click(summary);
  const desktopFilter = await filterLayout();
  assert.ok(desktopFilter.width >= 340, `WebGUI menu is only ${desktopFilter.width}px wide`);
  assert.deepEqual(desktopFilter.headingLines, [1, 1], 'Confidence headings must stay on one line');
  assert.ok(desktopFilter.checkboxHeight >= 40 && desktopFilter.fits, 'Checkbox rows need space and must fit the menu');
  await click(inferred);
  assert.equal(await textAt('#result-filter-count'), '1');
  assert.ok(!(await displayedTargets()).includes(possible.id));
  assert.ok((await displayedTargets()).includes(certain.id));
  assert.match(await textAt('#graph-scope'), /16 components hidden by filters/);
  const compactShare = await position(lastShare.id);
  const compactPath = await position(path.id);
  assert.ok(Math.hypot(compactShare[0] - compactPath[0], compactShare[1] - compactPath[1]) < originalSeparation,
    'The remaining share should move closer to its related path after removing the intervening cards');
  assert.ok(await scale() > initialScale, 'The compact diagram should be fitted to the same viewport immediately');
  assert.deepEqual(await position(certain.id), movedPosition, 'Keep a card where the user moved it');
  assert.doesNotMatch(await textAt(rows), /Possible member/);
  assert.match(await textAt(rows), /Observed member/);
  assert.equal(await textAt('.impact-metrics'), originalTotals);
  assert.match(await textAt('#risk'), /30\/100/);
  assert.equal(requests, baselineRequests, 'Checkbox changes must not rerun analysis');

  await click('[data-map-mode="list"]');
  assert.doesNotMatch(await textAt('#graph-relations'), /Possible member/);
  assert.match(await textAt('#graph-relations'), /Observed member/);
  await click(inferred);
  await click('[data-map-mode="diagram"]');
  assert.deepEqual(await position(lastShare.id), sharePosition, 'Returning to Diagram should reflow a filter change made in List');
  await click(inferred);
  await click('[data-map-mode="overview"]');
  assert.match(await textAt('#map-overview-rows'), /Possible member/);
  await cdp('Page.reload');
  await until(() => evaluate("document.querySelectorAll('.impact-row').length === 1"), 'Hide rules were lost on reload');
  await cdp('Emulation.setDeviceMetricsOverride', {width: 320, height: 820, deviceScaleFactor: 1, mobile: false});
  await click(summary);
  assert.equal(await evaluate(`document.querySelector(${JSON.stringify(inferred)}).checked`), true);
  const phoneFilter = await filterLayout();
  assert.ok(phoneFilter.fits, 'The filter menu must fit within the phone viewport without horizontal scrolling');
  assert.deepEqual(phoneFilter.headingLines, [1, 1], 'Confidence headings must stay on one line on a phone');
  await click(observed);
  assert.match(await textAt(rows), /No affected components match the current filters/);
  assert.equal(await textAt('.impact-metrics'), originalTotals);
  await click('#result-filter-reset');
  assert.match(await textAt(rows), /Possible member/);
  assert.equal(await evaluate("document.querySelector('#result-filter-count').hidden"), true);
  await evaluate(`{
    const box = document.querySelector(${JSON.stringify(inferred)});
    box.focus();
    box.dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true, cancelable: true}));
  }`);
  assert.equal(await evaluate("!document.querySelector('#result-filters').open && document.activeElement.matches('#result-filters summary')"), true);
  assert.deepEqual(runtimeErrors, []);
});

test('dense diagrams group resource kinds around the selected component and preserve all connections', {timeout: 25_000}, async t => {
  const network = {id: 'docker-network:dense', name: 'Dense fixture network', kind: 'network',
    attributes: {namespace: 'docker', docker_network_inventory: 'present'}};
  const members = Array.from({length: 48}, (_, index) => {
    const kind = ['container', 'docker_template', 'container', 'container', 'vm'][index % 5];
    return {id: `${kind}:member-${index}`, kind, name: `Fixture member ${index + 1}`};
  });
  const pathNodes = Array.from({length: 35}, (_, index) => ({id: `path:dense-${index}`, name: `/mnt/user/fixture/${index + 1}`,
    kind: 'storage_path'}));
  const disk = {id: 'disk:dense', name: 'Fixture member disk', kind: 'disk'};
  const link = (from, to, relation, confidence = 'observed') => ({from: from.id, to: to.id, relation, confidence,
    evidence: [{source: 'fixture collector', detail: `Evidence for ${from.name}`, observed_at: capture}]});
  const networkEdges = members.map((node, index) => link(node, network, node.kind === 'container' ? 'attached_to' : 'configured_for',
    index % 8 === 7 ? 'inferred' : 'observed'));
  const graph = {...initialGraph, nodes: [network, first, disk, ...members, ...pathNodes],
    edges: [...networkEdges, ...pathNodes.map(node => link(node, first, 'hosted_on')), link(first, disk, 'pool_member'),
      link(pathNodes[0], pathNodes[1], 'requires', 'inferred')]};
  const html = await readFile(new URL('index.html', assets), 'utf8');
  const server = createServer(async (request, response) => {
    const {pathname} = new URL(request.url, 'http://localhost');
    if (pathname === '/') return response.writeHead(200, {'Content-Type': 'text/html'}).end(html);
    if (pathname === '/api/v1/graph') return json(response, graph);
    if (pathname === '/api/v1/status') return json(response, {freshness: 'fresh', coverage});
    if (pathname === '/api/v1/impact') return json(response, {selected: network, impacts: []});
    if (!(await serveBrowserAsset(pathname, response))) response.writeHead(404).end();
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.close(); server.closeAllConnections(); });
  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const query = selector => `document.querySelector(${JSON.stringify(selector)})`;
  const click = selector => evaluate(`${query(selector)}.dispatchEvent(new MouseEvent('click', {bubbles: true}))`);
  const choose = (selector, value) => evaluate(`{
    const select = ${query(selector)};
    select.value = ${JSON.stringify(value)};
    select.dispatchEvent(new Event('change', {bubbles: true}));
  }`);
  const snapshot = () => evaluate(`{
    const canvas = document.querySelector('#network-svg');
    const plot = document.querySelector('#network-plot');
    const cards = [...plot.querySelectorAll('.map-node')].map(node => ({
      id: node.dataset.nodeId, kind: node.dataset.kind,
      ...node.querySelector('.map-node-box').getBoundingClientRect().toJSON(),
    }));
    ({scale: plot.getCTM().a, canvas: canvas.getBoundingClientRect().toJSON(), cards,
      edges: [...plot.querySelectorAll('.map-edge')].map(edge => [edge.dataset.edgeFrom, edge.dataset.edgeTo])});
  }`);
  const assertFits = ({canvas, cards}) => {
    for (const [i, card] of cards.entries()) {
      assert.ok(card.left >= canvas.left && card.right <= canvas.right && card.top >= canvas.top && card.bottom <= canvas.bottom,
        `${card.id} should fit inside the canvas`);
      assert.ok(cards.slice(i + 1).every(other => card.right <= other.left || card.left >= other.right
        || card.bottom <= other.top || card.top >= other.bottom), `${card.id} should not overlap another card`);
    }
  };
  const inspectEdge = id => `#network-plot .map-edge[data-edge-from="${id}"]`;
  const pathData = id => evaluate(`${query(`${inspectEdge(id)} .edge-line`)}.getAttribute('d')`);

  await cdp('Emulation.setDeviceMetricsOverride', {width: 1440, height: 1000, deviceScaleFactor: 1, mobile: false});
  await cdp('Page.navigate', {url: `http://127.0.0.1:${server.address().port}/`});
  await until(() => evaluate(`document.querySelectorAll('#component option').length === ${graph.nodes.length}`), 'Dense fixture did not load');
  await choose('#component', network.id);
  await click('[data-map-mode="diagram"]');
  await evaluate("document.querySelector('#map-diagram').scrollIntoView({block: 'center'})");
  await click('#map-fit');
  const fitted = await snapshot();
  assert.deepEqual(fitted.cards.map(card => card.id).sort(), [network.id, ...members.map(node => node.id)].sort());
  assert.deepEqual(fitted.edges.sort(), networkEdges.map(({from, to}) => [from, to]).sort());
  assertFits(fitted);
  const anchor = fitted.cards.find(card => card.id === network.id);
  assert.ok(fitted.cards.some(card => card.right < anchor.left), 'Expected cards to the left of the hub');
  assert.ok(fitted.cards.some(card => card.left > anchor.right), 'Expected cards to the right of the hub');
  assert.ok(fitted.cards.some(card => card.bottom < anchor.top), 'Expected cards above the hub');
  assert.ok(fitted.cards.some(card => card.top > anchor.bottom), 'Expected cards below the hub');
  assert.ok(fitted.scale > 0.25, `The dense hub should fit above 25% zoom (actual ${fitted.scale})`);
  const intersections = await evaluate(`{
    const boxes = ${JSON.stringify(fitted.cards)};
    const collisions = [];
    for (const edge of document.querySelectorAll('#network-plot .map-edge')) {
      const line = edge.querySelector('.edge-line');
      const matrix = line.getScreenCTM();
      const length = line.getTotalLength();
      const samples = Math.ceil(length * matrix.a / 2);
      const unrelated = boxes.filter(card => card.id !== edge.dataset.edgeFrom && card.id !== edge.dataset.edgeTo);
      for (let i = 1; i < samples; i++) {
        const {x, y} = line.getPointAtLength(length * i / samples).matrixTransform(matrix);
        const crossing = unrelated.find(card => x > card.left + 1 && x < card.right - 1 && y > card.top + 1 && y < card.bottom - 1);
        if (crossing) {
          collisions.push([edge.dataset.edgeFrom, edge.dataset.edgeTo, crossing.id]);
          break;
        }
      }
    }
    collisions;
  }`);
  assert.deepEqual(intersections, [], 'A hub connection should not cross the interior of an unrelated card');

  // A same-kind neighbor shares a row or column and is close enough to be in the same bank.
  const neighbors = fitted.cards.filter(card => card.id !== network.id && fitted.cards.some(other => card !== other && card.kind === other.kind
    && ((Math.abs(card.left - other.left) < 1 && Math.abs(card.top - other.top) < card.height * 2.3)
      || (Math.abs(card.top - other.top) < 1 && Math.abs(card.left - other.left) < card.width * 2.3))));
  assert.ok(neighbors.length >= members.length * 0.75, 'Most cards should have an adjacent card of the same resource kind');

  const moved = fitted.cards.find(card => card.id !== network.id && card.right < anchor.left && Math.abs(card.top - anchor.top) < 100);
  assert.ok(moved, 'Expected an accessible card in the left bank');
  await click(inspectEdge(moved.id));
  await until(() => evaluate("document.querySelector('#map-evidence').textContent.includes('Evidence for Fixture member')"),
    'A dense-map relationship did not open its original evidence');
  const before = await pathData(moved.id);
  const start = {x: moved.left + moved.width / 2, y: moved.top + moved.height / 2};
  const finish = {x: start.x + 24, y: start.y + 20};
  await cdp('Input.dispatchMouseEvent', {type: 'mousePressed', ...start, button: 'left', buttons: 1, clickCount: 1});
  await cdp('Input.dispatchMouseEvent', {type: 'mouseMoved', ...finish, button: 'left', buttons: 1});
  await until(async () => await pathData(moved.id) !== before, 'Dragging a densely grouped card did not move its line');
  await cdp('Input.dispatchMouseEvent', {type: 'mouseReleased', ...finish, button: 'left', buttons: 0, clickCount: 1});

  await choose('#map-confidence', 'inferred');
  const filtered = await snapshot();
  assert.equal(filtered.cards.length, 7);
  assert.equal(filtered.edges.length, 6);
  assert.match(await evaluate("document.querySelector('#graph-scope').textContent"), /42 components hidden by filters/);
  await choose('#map-confidence', '');
  assert.equal((await snapshot()).cards.length, fitted.cards.length);
  await choose('#component', first.id);
  await click('#map-fit');
  const storage = await snapshot();
  assert.equal(storage.cards.length, pathNodes.length + 2);
  assert.equal(storage.edges.length, pathNodes.length + 2);
  assertFits(storage);
  assert.ok(new Set(storage.cards.filter(card => card.kind === 'storage_path').map(card => Math.round(card.left))).size > 1,
    'A broad storage layer should use more than one column');
  await click('#map-zoom-in');
  await choose('#map-confidence', 'observed');
  const refitted = await snapshot();
  assert.equal(refitted.cards.length, storage.cards.length, 'Filtering the cross-link should keep every card');
  assert.equal(refitted.edges.length, storage.edges.length - 1);
  assertFits(refitted);
  await click('#map-fit');
  assert.deepEqual((await snapshot()).cards, refitted.cards, 'The switch from wrapped layers to a hub should automatically fit');
  assert.deepEqual(runtimeErrors, []);
});

test('dependency map explores exact scenario paths and History compares saved snapshots', {timeout: 35_000}, async t => {
  const pool = {id: 'pool:main', kind: 'pool', name: 'Main pool'};
  const disk = {id: 'disk:member', kind: 'disk', name: 'Member disk'};
  const workload = {id: 'container:web', kind: 'container', name: 'Example-Web_App.2',
    attributes: {image: '/fixture-untrusted-image'}};
  const peer = {id: 'container:peer', kind: 'container', name: 'Example-Peer'};
  const brokenIcon = {id: 'container:broken-icon', kind: 'container', name: 'Example-Broken-Icon'};
  const network = {id: 'network:lan', kind: 'network', name: 'Example network'};
  const backingPath = {id: 'path:backing', kind: 'storage_path', name: '/mnt/user/example/web',
    attributes: {storage_resolution: 'virtual_share'}};
  const multiPath = {id: 'path:multiple', kind: 'storage_path', name: '/mnt/user/example/library',
    attributes: {storage_resolution: 'virtual_share', storage_share_backing_reason: 'multiple_locations'}};
  const share = {id: 'share:example', kind: 'share', name: 'Example share'};
  const labelAnchor = {id: 'service:labels', kind: 'service', name: 'Label fixture'};
  const longPath = {id: 'path:long', kind: 'storage_path',
    name: '/mnt/user/example/メディア/' + 'W'.repeat(25) + '/<img src=x>/More folders/final-file.ext'};
  const shortPath = {id: 'path:short', kind: 'storage_path', name: '/mnt/user/short'};
  const longContainer = {id: 'container:long', kind: 'container', name: 'AnotherContainer' + 'W'.repeat(32)};
  const nextPath = {id: 'path:next-lane', kind: 'storage_path', name: '/mnt/user/example/second-column/' + 'X'.repeat(40)};
  const wideAnchor = {id: 'service:wide', kind: 'service', name: 'Wide diagram fixture'};
  const extra = Array.from({length: 68}, (_, index) => ({id: `service:extra-${index}`, kind: 'service',
    name: `Fixture dependent ${String(index).padStart(2, '0')}`}));
  const chains = Object.fromEntries(['dependent', 'prerequisite'].map(direction => [direction,
    Array.from({length: 7}, (_, index) => ({id: `service:${direction}-${index}`, kind: 'service',
      name: `Fixture ${direction} chain ${index + 1}`}))]));
  const offBranch = {id: 'service:off-branch', kind: 'service', name: 'Unrelated branch fixture'};
  function relationship(from, to, relation, confidence = 'observed', source = 'docker inspect', detail = 'Fixture evidence') {
    return {from: from.id, to: to.id, relation, confidence, evidence: [{source, detail, observed_at: capture}]};
  }
  const bind = relationship(workload, backingPath, 'mounts');
  const possible = relationship(backingPath, pool, 'hosted_on', 'inferred', 'Unraid share entry location and kernel mount table',
    '<img src=x> Fixture location evidence');
  const parallel = relationship(backingPath, pool, 'protected_by');
  const mapCoverage = [{source: 'docker', status: 'partial', stale: true},
    {source: 'unraid-shares', status: 'complete'}, {source: 'storage-path-resolution', status: 'complete'}];
  const wideNodes = [wideAnchor, ...extra, ...chains.dependent, ...chains.prerequisite];
  const wideEdges = [
    ...extra.flatMap(node => [relationship(node, wideAnchor, 'mounts'),
      relationship(node, wideAnchor, 'protected_by'), relationship(node, wideAnchor, 'requires', 'inferred')]),
    ...chains.dependent.map((node, index) => relationship(node, chains.dependent[index - 1] ?? extra[0], 'mounts')),
    ...chains.prerequisite.map((node, index) => relationship(chains.prerequisite[index - 1] ?? wideAnchor, node, 'requires',
      index === 1 ? 'inferred' : 'observed')),
    relationship(chains.prerequisite[3], chains.prerequisite[1], 'requires'),
    relationship(chains.dependent[3], chains.prerequisite[4], 'requires'),
  ];
  const graph = {schema_version: '1.0', origin: 'fixture', collected_at: capture,
    nodes: [pool, disk, workload, peer, brokenIcon, network, backingPath, multiPath, share,
      labelAnchor, longPath, shortPath, longContainer, nextPath, ...wideNodes, offBranch],
    edges: [bind, possible, parallel, relationship(pool, disk, 'requires'),
      relationship(backingPath, share, 'within_share'), relationship(multiPath, share, 'within_share'),
      relationship(workload, network, 'attached_to'), relationship(peer, network, 'attached_to'),
      relationship(brokenIcon, network, 'attached_to'),
      relationship(labelAnchor, longPath, 'mounts'), relationship(labelAnchor, shortPath, 'mounts'),
      relationship(labelAnchor, longContainer, 'requires'), relationship(longPath, nextPath, 'requires'),
      ...wideEdges, relationship(chains.dependent[0], offBranch, 'requires')], coverage: mapCoverage};
  const before = 'c'.repeat(64);
  const after = 'd'.repeat(64);
  const older = 'e'.repeat(64);
  const previousPath = {id: 'path:old', kind: 'storage_path', name: '/mnt/disk1/example/old'};
  const removed = relationship(workload, previousPath, 'mounts');
  const html = nativePage(await readFile(new URL('index.html', assets), 'utf8'));
  let impactMode = 'exact';
  let historyMode = 'unavailable';
  let historyReads = 0;
  let refreshes = 0;
  let releaseComparison;
  const comparisons = [];
  const iconRequests = new Set();
  let untrustedImageRequested = false;

  const server = createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    try {
      if (url.pathname === '/ImpactGuard') {
        response.writeHead(200, {'Content-Type': 'text/html', 'Content-Security-Policy': "default-src 'self'; object-src 'none'"});
        return response.end(html);
      }
      if (url.pathname === workload.attributes.image) untrustedImageRequested = true;
      if (await serveBrowserAsset(url.pathname, response)) return;
      if (url.pathname !== '/gateway') return response.writeHead(404).end();
      switch (url.searchParams.get('route')) {
      case 'refresh':
        if (request.method !== 'POST') return json(response, {error: 'Expected POST'}, 405);
        refreshes += 1;
        return json(response, {status: 'ok'});
      case 'graph':
        return json(response, graph, 200, {'X-ImpactGuard-Snapshot-ID': after});
      case 'status':
        return json(response, {snapshot_id: after, freshness: 'fresh', capture_freshness: 'fresh', coverage: mapCoverage});
      case 'diagnostics':
        return json(response, diagnosticSummary);
      case 'container-icon': {
        const name = url.searchParams.get('name');
        iconRequests.add(name);
        if (name === workload.name || name === longContainer.name) {
          return response.writeHead(200, {'Content-Type': 'image/svg+xml'}).end(
            '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="9" fill="green"/></svg>',
          );
        }
        if (name === brokenIcon.name) return response.writeHead(200, {'Content-Type': 'image/png'}).end('Invalid image bytes');
        return response.writeHead(204).end();
      }
      case 'impact': {
        const selected = graph.nodes.find(node => node.id === url.searchParams.get('node'));
        const impacts = selected === pool ? [{...workload, classification: 'inferred', depth: 2,
          path: [workload.id, backingPath.id, pool.id], evidence: [...bind.evidence, ...possible.evidence]}] : [];
        if (impacts.length && impactMode !== 'legacy') {
          impacts[0].hops = (impactMode === 'truncated' ? [bind] : [bind, possible]).map(({from, to, relation, confidence}) => ({from, to, relation, confidence}));
          if (impactMode === 'truncated') impacts[0].path_truncated = true;
        }
        return json(response, {snapshot_id: after, selected, impacts, risk: 'unknown', risk_score: 0,
          scenario: url.searchParams.get('scenario'), collected_at: capture, freshness: 'fresh', capture_freshness: 'fresh',
          coverage: mapCoverage, coverage_state: 'partial', coverage_limits: mapCoverage.slice(0, 1), observed_count: 0,
          inferred_count: impacts.length, details_limited: impactMode === 'truncated'});
      }
      case 'history':
        historyReads++;
        if (request.method !== 'GET') return json(response, {error: 'Expected GET'}, 405);
        if (historyMode === 'unavailable') return json(response, {error: diagnosticsSecret}, 503);
        return json(response, {snapshots: historyMode === 'empty' ? [] : [
          {id: after, collected_at: capture, origin: 'fixture', node_count: graph.nodes.length, edge_count: graph.edges.length, incomplete: historyMode === 'partial'},
          {id: before, collected_at: '2026-12-07T18:20:00Z', origin: 'fixture', node_count: graph.nodes.length, edge_count: graph.edges.length, incomplete: false},
          {id: older, collected_at: '2026-12-07T17:20:00Z', origin: 'fixture', node_count: graph.nodes.length, edge_count: graph.edges.length, incomplete: false},
        ], unavailable: 0});
      case 'compare': {
        if (request.method !== 'GET') return json(response, {error: 'Expected GET'}, 405);
        const pair = [url.searchParams.get('base'), url.searchParams.get('target')];
        comparisons.push(pair);
        if (![before, older].includes(pair[0]) || pair[1] !== after && !(pair[0] === older && pair[1] === before)) {
          return json(response, {error: diagnosticsSecret}, 400);
        }
        if (historyMode === 'pruned') return json(response, {error: diagnosticsSecret}, 404);
        const partial = historyMode === 'partial';
        const dependencyChanges = [{...bind, change: 'added'}];
        if (!partial) dependencyChanges.push({...removed, change: 'removed'});
        const report = {base_snapshot_id: pair[0], snapshot_id: pair[1],
          resources: [
            {id: backingPath.id, change: 'added'},
            {id: share.id, change: 'modified',
              before: {name: share.name, kind: share.kind, settings: {storage_primary: 'example_cache'}},
              after: {name: share.name, kind: share.kind, settings: {storage_primary: 'example_cache_apps'}}},
          ], resource_change_count: 2,
          dependencies: dependencyChanges.map(({from, to, relation, confidence, change}) => ({
            from, to, relation, confidence, change,
            [change === 'removed' ? 'before' : 'after']: {
              from_name: workload.name, to_name: change === 'removed' ? '<img src=x> Previous path' : backingPath.name,
              observations: [{source: 'docker inspect', observed_at: capture,
                mount_access: change === 'removed' ? 'read_only' : 'read_write'}],
            },
          })),
          dependency_change_count: dependencyChanges.length,
          resource_names: {[workload.id]: {name: workload.name, kind: workload.kind},
            [backingPath.id]: {name: backingPath.name, kind: backingPath.kind},
            [share.id]: {name: share.name, kind: share.kind},
            [previousPath.id]: {name: '<img src=x> Previous path', kind: previousPath.kind}},
          warnings: partial ? ['Source coverage was incomplete, stale, or changed. Missing observations cannot establish removals.'] : [],
          suppressed_removed_resources: 0, suppressed_removed_dependencies: partial ? 1 : 0, details_limited: false};
        if (historyMode === 'held') {
          releaseComparison = (status = 200) => status === 200
            ? json(response, report) : json(response, {error: diagnosticsSecret}, status);
          return;
        }
        return json(response, report);
      }
      default:
        response.writeHead(404).end();
      }
    } catch {
      response.destroy();
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => {
    server.close();
    server.closeAllConnections();
  });

  const {cdp, evaluate, runtimeErrors} = await launchBrowser(t);
  const address = `http://127.0.0.1:${server.address().port}`;
  const state = expression => evaluate(`(() => ${expression})()`);
  const waitFor = (expression, explanation) => until(() => state(expression), explanation);
  const selector = (attribute, value) => `[data-${attribute}="${value}"]`;
  const valueFor = (element, attribute) => state(`document.querySelector(${JSON.stringify(element)})?.getAttribute(${JSON.stringify(attribute)})`);
  const click = element => evaluate(`document.querySelector(${JSON.stringify(element)}).click()`);
  const textAt = element => state(`document.querySelector(${JSON.stringify(element)}).textContent`);
  const choose = id => evaluate(`{
    const component = document.querySelector('#component');
    component.value = ${JSON.stringify(id)};
    component.dispatchEvent(new Event('change'));
  }`);
  const filter = (id, value) => evaluate(`{
    const select = document.getElementById(${JSON.stringify(id)});
    select.value = ${JSON.stringify(value)};
    select.dispatchEvent(new Event('change'));
  }`);
  const shown = element => state(`Boolean(document.querySelector(${JSON.stringify(element)})?.getClientRects().length)`);
  const responsive = width => cdp('Emulation.setDeviceMetricsOverride', {width, height: 950, deviceScaleFactor: 1, mobile: false});
  const graphNode = id => `#network-plot ${selector('node-id', id)}`;
  const connectionBetween = (from, to) => `#network-plot ${selector('edge-from', from)}${selector('edge-to', to)}`;
  const graphEdge = relation => `${connectionBetween(backingPath.id, pool.id)}${selector('edge-relation', relation)}`;
  const trace = `#map-impacts ${selector('impact-id', workload.id)}`;
  const card = id => state(`document.querySelector(${JSON.stringify(`${graphNode(id)} .map-node-box`)}).getBoundingClientRect().toJSON()`);
  const connectionGeometry = edge => state(`{
    const group = document.querySelector(${JSON.stringify(edge)});
    const line = group.querySelector('.edge-line');
    const hit = group.querySelector('.edge-hit');
    const markerRef = line.getAttribute('marker-start');
    if (!markerRef) throw new Error('The arrowhead is missing from the rear attachment point');
    const marker = document.querySelector(markerRef.slice(4, -1));
    const matrix = line.getScreenCTM();
    const base = line.getPointAtLength(0);
    const next = line.getPointAtLength(0.05);
    const dx = base.x - next.x;
    const dy = base.y - next.y;
    const depth = marker.markerWidth.baseVal.value;
    const tip = new DOMPoint(base.x + dx / Math.hypot(dx, dy) * depth, base.y + dy / Math.hypot(dx, dy) * depth);
    const project = point => {
      const {x, y} = point.matrixTransform(matrix);
      return {x, y};
    };
    return {
      base: project(base),
      tip: project(tip),
      source: project(line.getPointAtLength(line.getTotalLength())),
      hitTip: project(hit.getPointAtLength(0)),
      fitsHit: hit.getAttribute('d').endsWith(line.getAttribute('d').slice(2)),
      scale: matrix.a,
      marker: [marker.id, marker.getAttribute('markerUnits'), marker.getAttribute('orient'),
        marker.refX.baseVal.value, marker.refY.baseVal.value, marker.markerHeight.baseVal.value, depth],
    };
  }`);
  const viewport = () => evaluate(`(() => {
    const rect = id => document.getElementById(id).getBoundingClientRect().toJSON();
    return {
      frame: rect('map-diagram'), svg: rect('network-svg'), toolbar: rect('map-zoom'), inspector: rect('map-inspector'),
      page: [scrollX, scrollY, document.documentElement.scrollWidth, document.documentElement.scrollHeight],
    };
  })()`);
  const mouse = (type, x, y, extra) => cdp('Input.dispatchMouseEvent', {type, x, y, ...extra});
  const press = (x, y) => mouse('mousePressed', x, y, {button: 'left', buttons: 1, clickCount: 1});
  const move = (x, y) => mouse('mouseMoved', x, y, {button: 'left', buttons: 1});
  const release = (x, y) => mouse('mouseReleased', x, y, {button: 'left', buttons: 0, clickCount: 1});
  const wheel = (x, y, deltaY) => mouse('mouseWheel', x, y, {deltaY, deltaX: 0});
  const key = async (key, code) => {
    for (const type of ['keyDown', 'keyUp']) {
      await cdp('Input.dispatchKeyEvent', {type, key, code: key, windowsVirtualKeyCode: code});
    }
  };
  const closeTo = (actual, expected, explanation) => {
    assert.ok(Math.abs(actual - expected) <= 1.25, `${explanation}: expected ${expected}, got ${actual}`);
  };
  const alignedArrow = async (edge, confidence) => {
    const geometry = await connectionGeometry(edge);
    assert.deepEqual(geometry.marker, [`ig-${confidence}-arrow`, 'userSpaceOnUse', 'auto-start-reverse', 0, 6, 12, 12]);
    assert.ok(geometry.fitsHit, 'The click target must cover the same curve');
    closeTo(geometry.tip.x, geometry.hitTip.x, 'The arrowhead must face the end of its click target horizontally');
    closeTo(geometry.tip.y, geometry.hitTip.y, 'The arrowhead must face the end of its click target vertically');
    return geometry;
  };

  await responsive(1440);
  await cdp('Page.navigate', {url: `${address}/ImpactGuard`});
  await waitFor(`document.querySelector('#node-count')?.textContent === '${graph.nodes.length}'`, 'Initial dependency map did not load');
  await choose(pool.id);
  await click('[data-map-mode="diagram"]');
  await click('#run');
  await waitFor("document.querySelector('#selected-badge')?.textContent === 'Main pool'", 'Scenario did not analyze the selected pool');
  assert.equal(await valueFor('[data-map-mode="diagram"]', 'aria-pressed'), 'true');
  const desktopDiagram = await viewport();
  assert.ok(desktopDiagram.frame.height >= 680, 'Desktop should give the diagram most of the viewport height');
  assert.ok(desktopDiagram.frame.width > desktopDiagram.inspector.width * 3.6, 'Evidence should leave more horizontal room for the diagram');
  const sectionHeadings = ['Dependents', 'Selected component', 'Prerequisites'];
  assert.deepEqual(await state(`[...document.querySelectorAll('#network-plot text')]
    .map(item => item.textContent).filter(text => ${JSON.stringify(sectionHeadings)}.includes(text))`), []);
  const x = await state(`['${backingPath.id}', '${pool.id}', '${disk.id}'].map(id => document.querySelector('#network-plot [data-node-id="' + id + '"]').getBoundingClientRect().x)`);
  assert.ok(x[0] < x[1] && x[1] < x[2], 'Expected dependents, selected component, and prerequisites in that order');

  await evaluate("document.querySelector('#map-diagram').scrollIntoView({block: 'center'})");
  await click('#map-fit');
  const initialFit = await textAt('#map-zoom-status');
  const fittedCard = await card(backingPath.id);
  const originalWidth = await state(`document.querySelector(${JSON.stringify(`${graphNode(backingPath.id)} .map-node-box`)}).width.baseVal.value`);
  await click('#map-zoom-out');
  await click('#map-zoom-out');
  const fixedViewport = await viewport();
  const startingCard = await card(backingPath.id);
  const wheelPoint = {x: startingCard.left + startingCard.width * 0.7, y: startingCard.top + startingCard.height * 0.35};
  await wheel(wheelPoint.x, wheelPoint.y, -120);
  const closerCard = await until(async () => {
    const bounds = await card(backingPath.id);
    return bounds.width > startingCard.width ? bounds : null;
  }, 'Wheel zoom did not enlarge the diagram content');
  const wheelRatio = closerCard.width / startingCard.width;
  closeTo(closerCard.x - wheelPoint.x, (startingCard.x - wheelPoint.x) * wheelRatio, 'Wheel zoom must keep its horizontal anchor');
  closeTo(closerCard.y - wheelPoint.y, (startingCard.y - wheelPoint.y) * wheelRatio, 'Wheel zoom must keep its vertical anchor');
  assert.deepEqual(await viewport(), fixedViewport, 'Zoom must leave the viewport, surrounding UI, and document scroll unchanged');

  await wheel(wheelPoint.x, wheelPoint.y, 120);
  await until(async () => (await card(backingPath.id)).width < closerCard.width, 'Reverse wheel movement did not zoom out');
  await wheel(wheelPoint.x, wheelPoint.y, -1800);
  await until(async () => (await card(backingPath.id)).width > originalWidth * 1.14, 'Wheel zoom did not pass 113%');
  await wheel(wheelPoint.x, wheelPoint.y, -1800);
  await waitFor("document.querySelector('#map-zoom-status').textContent === '300%'", 'Diagram did not stop at the 300% zoom limit');
  assert.equal(await state("document.querySelector('#map-zoom-in').disabled"), true);
  const maxCard = await card(backingPath.id);
  closeTo(maxCard.width, originalWidth * 3, 'Max zoom did not scale cards to 300%');
  const zoomedArrow = await alignedArrow(graphEdge('hosted_on'), 'inferred');
  closeTo(zoomedArrow.tip.x, (await card(pool.id)).left - 9, 'The arrowhead kept its target gap at 300% zoom');
  closeTo(zoomedArrow.tip.y, zoomedArrow.base.y, 'The dashed line enters the middle of the arrowhead at 300% zoom');
  await wheel(wheelPoint.x, wheelPoint.y, -120);
  assert.deepEqual(await card(backingPath.id), maxCard, 'Wheel movement at the zoom limit moved the scene');
  assert.deepEqual(await viewport(), fixedViewport);

  await click('#map-fit');
  assert.equal(await textAt('#map-zoom-status'), initialFit, 'Fit must return to the original framing after a close zoom');
  assert.deepEqual(await card(backingPath.id), fittedCard);
  for (let step = 0; step < 10; step += 1) await click('#map-zoom-in');
  assert.equal(await textAt('#map-zoom-status'), '300%', 'The Zoom in button did not reach 300%');
  assert.equal(await state("document.querySelector('#map-zoom-in').disabled"), true);
  await click('#map-zoom-out');
  assert.equal(await textAt('#map-zoom-status'), '240%');
  assert.equal(await state("document.querySelector('#map-zoom-in').disabled"), false);
  assert.deepEqual(await viewport(), fixedViewport);
  await click('#map-fit');
  const beforePan = await card(pool.id);
  const canvas = (await viewport()).frame;
  const background = {x: canvas.left + 14, y: canvas.bottom - 16};
  assert.ok(await evaluate(`(() => {
    const hit = document.elementFromPoint(${background.x}, ${background.y});
    return document.querySelector('#network-svg').contains(hit) && !hit.closest('.map-node, .map-edge');
  })()`), 'The pointer must start on the open diagram background');
  await mouse('mouseMoved', background.x, background.y, {buttons: 0});
  await press(background.x, background.y);
  await move(background.x + 16, background.y - 12);
  await move(canvas.right + 15, background.y - 45);
  const duringPan = await until(async () => {
    const bounds = await card(pool.id);
    return bounds.x > beforePan.x + canvas.width * 0.9 ? bounds : null;
  }, 'Dragging the background beyond the viewport did not pan the diagram');
  closeTo(duringPan.y, beforePan.y - 45, 'Background drag did not pan vertically');
  await release(canvas.right + 15, background.y - 45);
  assert.deepEqual(await viewport(), fixedViewport, 'Panning must leave the diagram frame and page scroll unchanged');
  await click('#map-fit');
  closeTo((await card(pool.id)).x, beforePan.x, 'Fit did not recover from panning');
  closeTo((await card(pool.id)).y, beforePan.y, 'Fit did not recover the vertical position');

  await evaluate("document.querySelector('#map-diagram').focus({preventScroll: true})");
  await key('ArrowRight', 39);
  assert.ok((await card(pool.id)).x < beforePan.x, 'With focus on the viewport, ArrowRight must pan the diagram');
  assert.deepEqual(await viewport(), fixedViewport, 'Keyboard panning scrolled the page');
  await evaluate(`
    const frame = document.querySelector('#map-diagram');
    for (let i = 0; i < 12; i += 1) {
      frame.dispatchEvent(new KeyboardEvent('keydown', {key: 'ArrowRight', shiftKey: true, bubbles: true, cancelable: true}));
    }
  `);
  assert.ok((await card(pool.id)).right < (await viewport()).svg.left, 'Keyboard pan did not move the diagram fully out of view');
  await key('Tab', 9);
  if (await state("document.activeElement.id === 'network-svg'")) await key('Tab', 9);
  const focusedEdge = await state(`{
    const viewport = document.querySelector('#network-svg').getBoundingClientRect();
    const control = document.activeElement;
    const bounds = control.getBoundingClientRect();
    return control.matches('.map-edge') && bounds.right > viewport.left && bounds.left < viewport.right;
  }`);
  assert.equal(focusedEdge, true, 'Tab must reveal the focused edge after keyboard panning');
  assert.deepEqual(await viewport(), fixedViewport, 'Revealing keyboard focus moved the document');
  await click('#map-fit');

  const beforeDrag = await card(backingPath.id);
  const unmovedPool = await card(pool.id);
  const unmovedDisk = await card(disk.id);
  const oldEvidence = await textAt('#map-inspector');
  const connections = [graphEdge('hosted_on'), graphEdge('protected_by')];
  const unrelated = `#network-plot ${selector('edge-from', pool.id)}${selector('edge-to', disk.id)}`;
  const oldLines = await Promise.all(connections.map(connection => valueFor(`${connection} .edge-line`, 'd')));
  const unrelatedLine = await valueFor(`${unrelated} .edge-line`, 'd');
  const center = {x: beforeDrag.x + beforeDrag.width / 2, y: beforeDrag.y + beforeDrag.height / 2};
  const destination = {x: center.x + 95, y: center.y + 45};
  await press(center.x, center.y);
  await move(destination.x, destination.y);
  await waitFor(`document.querySelector('#map-diagram').dataset.dragging === 'node'`, 'A pointer drag on a card did not start');
  const movedCard = await card(backingPath.id);
  closeTo(movedCard.x, beforeDrag.x + 95, 'Dragging the card did not move it horizontally');
  closeTo(movedCard.y, beforeDrag.y + 45, 'Dragging the card did not move it vertically');
  for (const [i, connection] of connections.entries()) {
    const line = await valueFor(`${connection} .edge-line`, 'd');
    assert.notEqual(line, oldLines[i], 'An incident arrow did not redraw before pointer release');
    await alignedArrow(connection, i === 0 ? 'inferred' : 'observed');
  }
  assert.equal(await valueFor(`${unrelated} .edge-line`, 'd'), unrelatedLine);
  assert.deepEqual(await card(pool.id), unmovedPool);
  assert.deepEqual(await card(disk.id), unmovedDisk);
  await release(destination.x, destination.y);
  assert.equal(await textAt('#map-inspector'), oldEvidence, 'Dragging a card must not inspect it on pointer release');
  assert.equal(await state("document.querySelector('#component').value"), pool.id);

  await press(destination.x, destination.y);
  await release(destination.x, destination.y);
  assert.match(await textAt('#map-inspector'), /\/mnt\/user\/example\/web/, 'A normal click should still inspect the moved card');
  await evaluate(`document.querySelector(${JSON.stringify(graphNode(disk.id))}).focus({preventScroll: true})`);
  await key('Enter', 13);
  assert.match(await textAt('#map-inspector'), /Member disk/, 'Enter should still inspect the focused card');
  await click('[data-map-mode="list"]');
  assert.equal(await textAt('#graph-components .map-list-name'), 'Main pool');
  assert.deepEqual(await state("[...document.querySelectorAll('#graph-relations h3')].map(heading => heading.textContent)"), ['Prerequisites', 'Dependents']);
  assert.equal(await state("document.querySelectorAll('#graph-components [data-node-id]').length"), 1);
  await click('[data-map-mode="diagram"]');
  closeTo((await card(backingPath.id)).x, movedCard.x, 'Changing map modes lost the moved card position');
  closeTo((await card(backingPath.id)).y, movedCard.y, 'Changing map modes lost the moved card position');
  await choose(disk.id);
  await choose(pool.id);
  await click('#run');
  await waitFor("document.querySelector('#selected-badge')?.textContent === 'Main pool'", 'Scenario did not reload after changing focus');

  await click('#map-fit');
  const fittedView = await textAt('#map-zoom-status');
  await click('#map-zoom-out');
  assert.notEqual(await textAt('#map-zoom-status'), fittedView);
  await click('#map-zoom-in');
  assert.equal(await textAt('#map-zoom-status'), fittedView);
  await click('#map-zoom-out');
  await click('#map-fit');
  assert.equal(await textAt('#map-zoom-status'), fittedView);

  await evaluate("[...document.querySelectorAll('#results-content button')].find(button => button.textContent === 'Trace on map').click()");
  assert.equal(await valueFor(graphEdge('hosted_on'), 'data-highlighted'), 'true');
  assert.equal(await valueFor(graphEdge('hosted_on'), 'data-active-path'), 'true');
  assert.equal(await valueFor(graphEdge('protected_by'), 'data-edge-relation'), 'protected_by');
  assert.notEqual(await valueFor(graphEdge('protected_by'), 'data-highlighted'), 'true');
  assert.notEqual(await valueFor(graphEdge('protected_by'), 'data-active-path'), 'true');
  assert.equal(await valueFor(graphEdge('hosted_on'), 'data-confidence'), 'inferred');
  const observedBind = `#network-plot ${selector('edge-from', workload.id)}${selector('edge-relation', 'mounts')}`;
  assert.equal(await valueFor(observedBind, 'data-highlighted'), 'true');
  assert.equal(await valueFor(observedBind, 'data-confidence'), 'observed');
  assert.equal(await valueFor(observedBind, 'data-stale'), 'true');

  await evaluate(`
      const link = document.querySelector(${JSON.stringify(graphEdge('hosted_on'))});
      link.focus();
      link.dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true, cancelable: true}));
  `);
  const diagramEvidence = await textAt('#map-evidence [data-evidence-section="records"]');
  assert.match(diagramEvidence, /Unraid share entry location and kernel mount table/);
  assert.match(diagramEvidence, /<img src=x> Fixture location evidence/);
  assert.equal(await state("document.querySelector('#map-inspector img')"), null);
  await click('[data-map-mode="list"]');
  assert.equal(await shown('#network-svg'), false);
  assert.equal(await shown('#graph-alternative'), true);
  assert.equal(await state("document.querySelector('#component').value"), pool.id);
  assert.equal(await textAt('#map-evidence [data-evidence-section="records"]'), diagramEvidence);
  assert.equal(await state("document.querySelector('#map-inspector').parentElement.id"), 'map-topology');
  const possibleListRow = `#graph-relations ${selector('edge-from', backingPath.id)}${selector('edge-to', pool.id)}${selector('edge-relation', 'hosted_on')}`;
  assert.equal(await state(`document.querySelector(${JSON.stringify(possibleListRow)}).closest('[data-depth]').dataset.depth`), 'direct');
  assert.equal(await valueFor(possibleListRow, 'data-active-path'), 'true');
  assert.match(await textAt(possibleListRow), /Possible backing/);
  await filter('map-confidence', 'inferred');
  assert.match(await textAt('#graph-relations'), /inferred/i);
  assert.doesNotMatch(await textAt('#graph-relations'), /observed/i);
  await filter('map-confidence', '');

  await click('[data-map-mode="diagram"]');
  impactMode = 'legacy';
  await click('#run');
  await waitFor("!document.querySelector('#impact-results').hasAttribute('aria-busy')", 'Legacy scenario did not load');
  await click(trace);
  assert.notEqual(await valueFor(graphEdge('hosted_on'), 'data-highlighted'), 'true');
  assert.notEqual(await valueFor(graphEdge('protected_by'), 'data-highlighted'), 'true');

  impactMode = 'truncated';
  await click('#run');
  await waitFor("document.querySelector('#results-content')?.textContent.includes('Some detail is abbreviated')", 'Abbreviated scenario did not load');
  await click(trace);
  assert.match(await textAt('#map-inspector'), /abbreviated|omitted|truncat/i);
  const shortcut = `#network-plot ${selector('edge-from', workload.id)}${selector('edge-to', pool.id)}`;
  assert.equal(await state(`document.querySelector(${JSON.stringify(shortcut)})`), null);

  await choose(multiPath.id);
  await click('[data-map-mode="list"]');
  await click(`#graph-components ${selector('node-id', multiPath.id)}`);
  assert.match(await textAt('#map-inspector'), /multiple (?:storage )?(?:locations|disks|volumes)|more than one/i);

  await click('[data-map-mode="overview"]');
  assert.equal(await valueFor('[data-map-mode="overview"]', 'aria-pressed'), 'true');
  assert.equal(await state("document.querySelectorAll('#map-overview details').length"), 0);
  assert.match(await textAt('#map-overview-capture'), /Captured/);
  assert.equal(await state("document.querySelectorAll('#map-overview-rows button').length"), 24);
  assert.equal(await textAt('#map-overview-count'), `1–24 of ${graph.nodes.length}`);
  const firstResource = await state("document.querySelector('#map-overview-rows button').dataset.overviewNode");
  await click('#map-overview-next');
  assert.equal(await textAt('#map-overview-count'), `25–48 of ${graph.nodes.length}`);
  assert.notEqual(await state("document.activeElement.dataset.overviewNode"), firstResource);
  assert.equal(await state("document.activeElement === document.querySelector('#map-overview-rows button')"), true);
  await click('#map-overview-previous');
  assert.equal(await state("document.activeElement.dataset.overviewNode"), firstResource);
  const overviewQuery = value => evaluate(`{
    const search = document.querySelector('#map-overview-search');
    search.value = ${JSON.stringify(value)};
    search.dispatchEvent(new Event('input'));
  }`);
  await overviewQuery(workload.name);
  await evaluate("document.querySelector('#map-overview-rows button').scrollIntoView({block: 'center'})");
  await waitFor("document.querySelector('#map-overview-rows img')?.naturalWidth > 0", 'Overview container artwork did not load');
  assert.equal(await textAt('#map-overview-rows .map-list-name'), workload.name);
  await overviewQuery('mAiN pOoL');
  assert.equal(await textAt('#map-overview-count'), '1 component');
  assert.deepEqual(await state("[...document.querySelectorAll('#map-overview-rows .map-overview-link-count strong')].map(item => item.textContent)"),
    ['1', '1'], 'Parallel edges must count as one directly linked resource on each side');
  const networkTile = '#map-overview-types [data-overview-kind=network]';
  assert.equal(await textAt(`${networkTile} strong`), '1');
  await click(networkTile);
  assert.equal(await valueFor(networkTile, 'aria-pressed'), 'true');
  assert.equal(await textAt('#map-overview-empty'), 'No matching components');
  assert.equal(await shown('#map-overview-results'), false);
  await overviewQuery('example network');
  assert.deepEqual(await state("[...document.querySelectorAll('#map-overview-rows .map-overview-link-count strong')].map(item => item.textContent)"),
    ['0', '3']);
  await click(`#map-overview ${selector('overview-node', network.id)}`);
  assert.equal(await state("document.querySelector('#component').value"), network.id);
  assert.notEqual(await valueFor('[data-map-mode="overview"]', 'aria-pressed'), 'true');
  await click('[data-map-mode="overview"]');
  assert.equal(await valueFor(networkTile, 'aria-pressed'), 'true');
  assert.equal(await state("document.querySelector('#map-overview-search').value"), 'example network');
  await click(`#map-overview ${selector('overview-node', network.id)}`);
  await click('[data-map-mode="diagram"]');
  assert.equal(await shown(graphNode(workload.id)), true);
  assert.equal(await shown(graphNode(peer.id)), true);
  assert.equal(await state(`document.querySelector('#network-plot [data-edge-from="${workload.id}"][data-edge-to="${peer.id}"]')`), null);
  const loadedIcon = `${graphNode(workload.id)} .map-node-icon`;
  const fallback = id => `${graphNode(id)} .map-node-icon-fallback`;
  await waitFor(`{
    const icon = document.querySelector(${JSON.stringify(loadedIcon)});
    const placeholder = document.querySelector(${JSON.stringify(fallback(workload.id))});
    return icon && (!placeholder || getComputedStyle(placeholder).visibility === 'hidden' || getComputedStyle(placeholder).display === 'none');
  }`, 'The Docker artwork did not replace the generic icon');
  const iconURL = new URL(await valueFor(loadedIcon, 'href'), address);
  assert.equal(iconURL.origin, address);
  assert.equal(iconURL.pathname, '/gateway');
  assert.equal(iconURL.searchParams.get('route'), 'container-icon');
  assert.equal(iconURL.searchParams.get('name'), workload.name);
  for (const node of [peer, brokenIcon]) {
    await waitFor(`{
      const card = document.querySelector(${JSON.stringify(graphNode(node.id))});
      const placeholder = card?.querySelector('.map-node-icon-fallback');
      return placeholder && getComputedStyle(placeholder).visibility === 'visible' && !card.querySelector('.map-node-icon');
    }`, `The generic icon did not appear after ${node.name}'s artwork was unavailable`);
    assert.ok(iconRequests.has(node.name), `No artwork request was made for ${node.name}`);
  }
  assert.equal(await state(`Boolean(document.querySelector(${JSON.stringify(graphNode(network.id))}).querySelector('.map-node-icon, .map-node-icon-fallback'))`), false);
  assert.equal(untrustedImageRequested, false);
  await evaluate("document.querySelector('#map-diagram').scrollIntoView({block: 'center'})");
  await click('#map-fit');
  const imageBounds = await state(`document.querySelector(${JSON.stringify(loadedIcon)}).getBoundingClientRect().toJSON()`);
  const nameBounds = await state(`document.querySelector(${JSON.stringify(`${graphNode(workload.id)} .map-node-name`)}).getBoundingClientRect().toJSON()`);
  assert.ok(imageBounds.width > 0 && imageBounds.right < nameBounds.left, 'Docker artwork must fit to the left of the container name');
  const iconCenter = {x: imageBounds.x + imageBounds.width / 2, y: imageBounds.y + imageBounds.height / 2};
  const cardBeforeIconDrag = await card(workload.id);
  await press(iconCenter.x, iconCenter.y);
  await move(iconCenter.x + 15, iconCenter.y + 10);
  await waitFor("document.querySelector('#map-diagram').dataset.dragging === 'node'", 'Dragging from the artwork did not start a card drag');
  closeTo((await card(workload.id)).x, cardBeforeIconDrag.x + 15, 'Dragging from the artwork did not move the card');
  await release(iconCenter.x + 15, iconCenter.y + 10);

  assert.equal(await state("document.querySelector('#map-workspace #snapshot-comparison, #comparison-toggle')"), null);
  await click('#history-tab');
  assert.equal(await state("document.querySelector('#history-panel').hidden"), false);
  assert.equal(await state("document.querySelector('#explorer-panel').hidden"), true);
  await waitFor("/unavailable|could not/i.test(document.querySelector('#comparison-status').textContent)", 'History error did not render');
  assert.equal(await state("document.querySelector('#comparison-base').disabled"), true);
  assert.doesNotMatch(await textAt('#snapshot-comparison'), new RegExp(diagnosticsSecret));
  historyMode = 'empty';
  await click('#comparison-reload');
  await waitFor("/no saved|at least two|need two|saved enough snapshot history/i.test(document.querySelector('#comparison-status').textContent)", 'Empty history did not render');
  assert.equal(await state("document.querySelector('#comparison-base').disabled"), true);
  historyMode = 'complete';
  await click('#comparison-reload');
  await waitFor("document.querySelector('#comparison-status').textContent.includes('Snapshot comparison ready')", 'History did not compare the two latest captures');
  assert.equal(comparisons.length, 1, 'Default comparison should run once when the pair becomes available');
  assert.equal(await state("document.querySelector('#comparison-base').value"), before);
  assert.deepEqual(await state("[...document.querySelector('#comparison-base').options].map(option => option.value)"), [before, older]);
  assert.deepEqual(await state("[...document.querySelectorAll('#history-captures [data-history-capture]')].map(button => button.dataset.historyCapture)"), [after, before, older]);
  const captureButton = id => `#history-captures [data-history-capture="${id}"]`;
  await click(captureButton(before));
  await until(() => comparisons.at(-1)?.join() === [older, before].join(), 'Selecting an older capture did not compare it automatically');
  await waitFor("document.querySelector('#comparison-status').textContent.includes('Snapshot comparison ready')", 'The older capture comparison did not finish');
  await click(captureButton(after));
  await waitFor("document.querySelector('#comparison-status').textContent.includes('Snapshot comparison ready')", 'Returning to the latest comparison did not finish');
  await waitFor("document.querySelector('#comparison-results')?.textContent.includes('Previous path')", 'Comparison did not render removed dependencies');
  assert.deepEqual(comparisons.at(-1), [before, after]);
  const changes = await textAt('#comparison-results');
  assert.match(changes, /added/i);
  assert.match(changes, /removed/i);
  assert.match(changes, /Example-Web_App\.2/);
  assert.match(changes, /<img src=x> Previous path/);
  assert.equal(await state("document.querySelector('#comparison-results img')"), null);
  const shareChange = "[...document.querySelectorAll('#comparison-results .history-change-group')].find(group => group.querySelector('h3').textContent.includes('Example share'))";
  await evaluate(`(${shareChange}).querySelector('.history-change-row').click()`);
  const shareVersions = await state(`Array.from((${shareChange}).querySelectorAll('.history-settings dd')).map(item => item.textContent)`);
  assert.deepEqual(shareVersions, ['example_cache', 'example_cache_apps']);
  assert.equal(await state(`(${shareChange}).querySelector('.history-open-planner')`), null);
  const removedChange = "[...document.querySelectorAll('#comparison-results .history-change-row')].find(button => button.textContent.includes('Previous path'))";
  await evaluate(`{ const row = ${removedChange}; if (row.getAttribute('aria-expanded') !== 'true') row.click(); }`);
  const currentChangeDetails = "document.getElementById((" + removedChange + ").getAttribute('aria-controls'))";
  assert.equal(await state(`(${currentChangeDetails}).hidden`), false);
  assert.match(await state(`(${currentChangeDetails}).querySelector('.history-version:first-child').textContent`),
    /Before.*Previous path.*docker inspect.*Read-only mount/is);
  assert.match(await state(`(${currentChangeDetails}).querySelector('.history-version:last-child').textContent`),
    /After.*Not present in this capture/is);
  await responsive(320);
  assert.equal(await state('document.documentElement.scrollWidth'), await state('document.documentElement.clientWidth'));
  await responsive(1440);
  await evaluate(`(${currentChangeDetails}).querySelector('.history-open-planner').click()`);
  assert.equal(await state("document.querySelector('#planner-tab').getAttribute('aria-selected')"), 'true');
  assert.equal(await state("document.querySelector('#planner-target').value"), workload.id);
  await click('#history-tab');
  await waitFor("document.querySelector('#comparison-status').textContent.includes('Snapshot comparison ready')", 'History did not restore the valid pair after opening Planner');
  await evaluate(`{ const row = ${removedChange}; if (row.getAttribute('aria-expanded') !== 'true') row.click(); }`);
  await evaluate(`(${currentChangeDetails}).querySelector('.history-open-map').click()`);
  assert.equal(await state("document.querySelector('#component').value"), workload.id);
  assert.equal(await state("document.querySelector('#history-panel').hidden"), true);

  historyMode = 'complete';
  await click('#history-tab');
  await waitFor("!document.querySelector('#comparison-reload').disabled", 'History did not reopen with saved choices');
  for (const [historyOutcome, comparisonStatus] of [['complete', 200], ['unavailable', 200], ['complete', 404]]) {
    historyMode = 'held';
    await click('#comparison-reload');
    await until(() => releaseComparison, 'Delayed comparison was not requested');
    const heldHistoryReads = historyReads;
    await click('#refresh');
    await waitFor("!document.querySelector('#refresh').disabled", 'Same-capture refresh did not finish');
    assert.equal(historyReads, heldHistoryReads, 'History reload must wait for the selected comparison');
    assert.match(await textAt('#comparison-status'), /Comparing snapshots/);
    historyMode = historyOutcome;
    releaseComparison(comparisonStatus);
    releaseComparison = undefined;
    await until(() => historyReads > heldHistoryReads, 'History was not refreshed after the comparison finished');
    await waitFor("!document.querySelector('#comparison-reload').disabled", 'Deferred history refresh did not finish');
    if (comparisonStatus === 200) {
      assert.match(await textAt('#comparison-status'), /Snapshot comparison ready/);
      assert.match(await textAt('#comparison-results'), /Previous path/);
    } else {
      assert.match(await textAt('#comparison-status'), /one of the selected captures is unavailable/);
      assert.equal(await textAt('#comparison-results'), '');
      assert.equal(await state("document.querySelector('#comparison-base').value"), before);
    }
  }
  historyMode = 'held';
  await click('#comparison-reload');
  await until(() => releaseComparison, 'Delayed comparison for the close test was not requested');
  await click('#explorer-tab');
  assert.equal(await state("document.querySelector('#history-panel').hidden"), true);
  historyMode = 'partial';
  await click('#history-tab');
  await waitFor("document.querySelector('#comparison-results')?.textContent.includes('Missing observations')", 'Incomplete coverage warning did not render');
  releaseComparison();
  await delay(100);
  assert.doesNotMatch(await textAt('#comparison-results'), /Previous path/);
  assert.match(await textAt('#comparison-results'), /suppressed|withheld|unconfirmed|could not (?:be )?confirm/i);

  historyMode = 'pruned';
  await click('#comparison-reload');
  await waitFor("/no longer|missing|unavailable|could not/i.test(document.querySelector('#comparison-status').textContent)", 'Pruned snapshot failure did not render');
  assert.doesNotMatch(await textAt('#snapshot-comparison'), new RegExp(diagnosticsSecret));
  assert.equal(refreshes, 4, 'Only startup and the explicit refreshes requested an inventory capture');
  await click('#diagnostics-tab');
  await waitFor("document.querySelector('#diagnostic-status').textContent.includes('ready')", 'Diagnostics did not load after comparing snapshots');
  const comparisonSupportText = await textAt('#diagnostic-preview');
  const comparisonSupport = JSON.parse(comparisonSupportText);
  assert.ok(comparisonSupport.browser.operations.some(event => event.operation === 'history' && event.outcome === 'ok'));
  assert.ok(comparisonSupport.browser.operations.some(event => event.operation === 'history' && event.http_status === 503));
  assert.ok(comparisonSupport.browser.detail.recent_events.some(event => event.name === 'history_failed'));
  assert.ok(comparisonSupport.browser.operations.some(event => event.operation === 'compare' && event.http_status === 404));
  assert.doesNotMatch(comparisonSupportText, /Example-Web_App\.2|fixture-untrusted-image|Previous path|\/[a-z]+\/example|[cde]{64}|PRIVATE_DIAGNOSTIC_SENTINEL/);

  await click('#explorer-tab');
  await choose(wideAnchor.id);
  await click('[data-map-mode="diagram"]');
  const mapItems = (nodes, edges) => state(`{
    const elements = selector => [...document.querySelectorAll(selector)];
    return {
      nodes: elements(${JSON.stringify(nodes)}).map(item => item.dataset.nodeId).sort(),
      edges: elements(${JSON.stringify(edges)}).map(item => {
        const {edgeFrom, edgeTo, edgeRelation, confidence} = item.dataset;
        return JSON.stringify([edgeFrom, edgeTo, edgeRelation, confidence]);
      }).sort(),
    };
  }`);
  const diagramItems = () => mapItems('#network-plot [data-node-id]', '#network-plot [data-edge-from]');
  const listItems = async () => {
    const {nodes, edges} = await mapItems('#graph-components [data-node-id]', '#graph-relations [data-edge-from]');
    for (const edge of edges) nodes.push(...JSON.parse(edge).slice(0, 2));
    return {nodes: [...new Set(nodes)].sort(), edges};
  };
  const expectedItems = (nodes, edges) => ({
    nodes: nodes.map(node => node.id).sort(),
    edges: edges.map(({from, to, relation, confidence}) => JSON.stringify([from, to, relation, confidence])).sort(),
  });
  const completeWideMap = expectedItems(wideNodes, wideEdges);
  const visibleWideMap = await diagramItems();
  assert.equal(visibleWideMap.nodes.length, wideNodes.length, 'Every directionally reachable component should appear immediately');
  assert.equal(visibleWideMap.edges.length, wideEdges.length, 'Every directionally reachable relationship should appear immediately');
  assert.deepEqual(visibleWideMap, completeWideMap);
  const wideCenter = (await card(wideAnchor.id)).x;
  assert.ok((await card(chains.dependent.at(-1).id)).x < wideCenter, 'Transitive dependents should be to the left of the selected component');
  assert.ok((await card(chains.prerequisite.at(-1).id)).x > wideCenter, 'Transitive prerequisites should be to the right of the selected component');
  const leftSource = chains.prerequisite[3].id;
  const leftTarget = chains.prerequisite[1].id;
  const leftArrow = await alignedArrow(connectionBetween(leftSource, leftTarget), 'observed');
  assert.ok(leftArrow.tip.x < leftArrow.base.x, 'A reverse relationship must point left');
  closeTo(leftArrow.tip.x, (await card(leftTarget)).right + 3 * leftArrow.scale, 'The reverse arrow must point to the card’s right border');
  assert.equal(await state(`Boolean(document.querySelector(${JSON.stringify(graphNode(offBranch.id))}))`), false,
    'The diagram must not traverse unrelated prerequisites of a dependent');
  assert.equal(await state("Boolean(document.querySelector('#map-branches'))"), false);
  await evaluate(`document.querySelector(${JSON.stringify(graphNode(chains.prerequisite.at(-1).id))})
    .dispatchEvent(new MouseEvent('click', {bubbles: true}))`);
  assert.match(await textAt('#map-inspector'), /Fixture prerequisite chain 7/);
  const hasBranchControls = await state(`[...document.querySelectorAll('#map-workspace button')]
    .some(button => /(?:show \\d+ more|collapse) (?:dependents|prerequisites)/i.test(button.textContent))`);
  assert.equal(hasBranchControls, false, 'The map and inspector must not offer branch expansion controls');

  await click('[data-map-mode="list"]');
  assert.deepEqual(await listItems(), completeWideMap, 'List view must include the same complete topology');
  assert.match(await textAt('#graph-components .map-list-counts'), /Dependents.*Direct \(204\).*Indirect \(7\)/);
  assert.equal(await state("document.querySelectorAll('[data-direction=other] .map-list-row').length"), 1);
  assert.match(await textAt('[data-direction=other] .map-list-route'), /dependent chain 4.*prerequisite chain 5/i);
  assert.equal(await state("document.querySelectorAll('[data-direction=prerequisites] [data-depth=indirect] .map-list-row').length"), 7);
  await filter('map-confidence', 'observed');
  const observedNodes = [wideAnchor, ...extra, ...chains.dependent, chains.prerequisite[0]];
  const observedNodeIDs = new Set(observedNodes.map(node => node.id));
  const observedEdges = wideEdges.filter(edge => edge.confidence === 'observed'
    && observedNodeIDs.has(edge.from) && observedNodeIDs.has(edge.to));
  const observedMap = expectedItems(observedNodes, observedEdges);
  assert.deepEqual(await listItems(), observedMap, 'Filtering out the inferred bridge must also remove the disconnected prerequisite branch');
  await click('[data-map-mode="diagram"]');
  assert.deepEqual(await diagramItems(), observedMap, 'Diagram and List must agree after filtering');
  await filter('map-confidence', '');
  await filter('map-relation', 'mounts');
  const mountedNodes = [wideAnchor, ...extra, ...chains.dependent];
  assert.deepEqual(await diagramItems(), expectedItems(mountedNodes, wideEdges.filter(edge => edge.relation === 'mounts')));
  await filter('map-relation', '');
  assert.deepEqual(await diagramItems(), completeWideMap, 'Clearing the filters must restore all relationships without expanding branches');
  await cdp('Emulation.setDeviceMetricsOverride', {width: 1440, height: 320, deviceScaleFactor: 1, mobile: false});
  await click('#map-fit');
  assert.ok(await state("document.querySelector('#network-plot').getCTM().a > 0.05"), 'A wide topology should fit more legibly than the former single stack');
  assert.equal(await state(`{
    const canvas = document.querySelector('#network-svg').getBoundingClientRect();
    return [...document.querySelectorAll('#network-plot .map-node-box')].filter(card => {
      const {left, right, top, bottom} = card.getBoundingClientRect();
      return left < canvas.left || right > canvas.right || top < canvas.top || bottom > canvas.bottom;
    }).length;
  }`), 0, 'Fit clipped cards in the expanded topology');
  await responsive(1440);

  await choose(labelAnchor.id);
  await click('[data-map-mode="diagram"]');
  await evaluate("document.querySelector('#map-diagram').scrollIntoView({block: 'center'})");
  await click('#map-fit');
  const shortCard = await card(shortPath.id);
  const labelBounds = id => state(`{
    const label = document.querySelector(${JSON.stringify(`${graphNode(id)} .map-node-name`)});
    const range = document.createRange();
    range.selectNodeContents(label);
    return {text: label.textContent, renderedMarkup: Boolean(label.querySelector('img')),
      rects: [...range.getClientRects()].map(rect => rect.toJSON())};
  }`);
  const assertSingleLine = (label, description) => {
    assert.equal(new Set(label.rects.map(rect => Math.round(rect.top))).size, 1, `${description} must stay on one line`);
  };
  for (const node of [longPath, longContainer, nextPath]) {
    const label = await labelBounds(node.id);
    assert.equal(label.text, node.name, `${node.kind} label must preserve the entire name`);
    assert.equal(label.renderedMarkup, false);
    assertSingleLine(label, node.kind);
    const box = await card(node.id);
    closeTo(box.height, shortCard.height, 'Long labels should keep the same card height');
    assert.ok(box.width > shortCard.width, 'The card did not grow wider to fit the label');
    assert.ok(label.rects.every(rect => rect.left >= box.left && rect.right <= box.right + 1
      && rect.top >= box.top && rect.bottom <= box.bottom), 'Some label text falls outside the card');
  }
  for (const node of [longPath, longContainer]) {
    const box = await card(node.id);
    closeTo(box.left, shortCard.left, 'Cards in a column must share a left edge');
    assert.ok(box.right > shortCard.right, 'Wider cards must extend to the right');
  }
  assert.ok((await card(longPath.id)).bottom < shortCard.top, 'Cards collided in the same column');
  const widestRight = Math.max(...(await Promise.all([shortPath, longPath, longContainer].map(node => card(node.id)))).map(box => box.right));
  assert.ok((await card(nextPath.id)).left > widestRight, 'Wide cards overlapped the next column');
  const longArtwork = `${graphNode(longContainer.id)} .map-node-icon`;
  await waitFor(`{
    const node = document.querySelector(${JSON.stringify(graphNode(longContainer.id))});
    return node.querySelector('.map-node-icon') && getComputedStyle(node.querySelector('.map-node-icon-fallback')).visibility === 'hidden';
  }`, 'Long container name did not receive its artwork');
  const artworkBounds = await state(`document.querySelector(${JSON.stringify(longArtwork)}).getBoundingClientRect().toJSON()`);
  assert.ok(artworkBounds.right < (await labelBounds(longContainer.id)).rects[0].left, 'Artwork overlapped the long container name');

  const oldPathBox = await card(longPath.id);
  const anchorBox = await card(labelAnchor.id);
  const horizontal = await alignedArrow(connectionBetween(longPath.id, nextPath.id), 'observed');
  closeTo(horizontal.source.x, oldPathBox.right, 'Horizontal connection must leave from the wide card’s right edge');
  closeTo(horizontal.tip.x, (await card(nextPath.id)).left - 3 * horizontal.scale, 'Arrow tip must point to the next column’s left edge');
  closeTo(horizontal.base.x, horizontal.tip.x - 12 * horizontal.scale, 'The horizontal shaft must meet the back of the arrowhead');
  closeTo(horizontal.base.y, horizontal.tip.y, 'The horizontal arrow and shaft must share a centerline');
  const widePathCenter = {x: oldPathBox.x + oldPathBox.width / 2, y: oldPathBox.y + oldPathBox.height / 2};
  const belowAnchor = {x: anchorBox.x + anchorBox.width / 2, y: anchorBox.bottom + oldPathBox.height / 2 + 42};
  await press(widePathCenter.x, widePathCenter.y);
  await move(belowAnchor.x, belowAnchor.y);
  await waitFor("document.querySelector('#map-diagram').dataset.dragging === 'node'", 'The wide storage card could not be dragged');
  const vertical = await alignedArrow(connectionBetween(labelAnchor.id, longPath.id), 'observed');
  closeTo(vertical.source.y, anchorBox.bottom, 'Vertical connection must leave from the source card border');
  closeTo(vertical.tip.y, (await card(longPath.id)).top - 3 * vertical.scale, 'Arrow tip must point to the wide card border before release');
  closeTo(vertical.base.y, vertical.tip.y - 12 * vertical.scale, 'The vertical shaft must meet the back of the arrowhead');
  closeTo(vertical.base.x, vertical.tip.x, 'The vertical arrow and shaft must share a centerline');
  await release(belowAnchor.x, belowAnchor.y);
  await click('#map-fit');
  const fittedPath = await card(longPath.id);
  const fittedCanvas = (await viewport()).svg;
  assert.ok(fittedPath.left >= fittedCanvas.left && fittedPath.right <= fittedCanvas.right
    && fittedPath.top >= fittedCanvas.top && fittedPath.bottom <= fittedCanvas.bottom, 'Fit clipped the moved wide card');

  await responsive(375);
  await cdp('Page.navigate', {url: `${address}/ImpactGuard?layout=mobile`});
  await waitFor("document.querySelector('#component')?.options.length > 10", 'Mobile dependency map did not load');
  assert.equal(await valueFor('[data-map-mode="list"]', 'aria-pressed'), 'true');
  const mobileOverviewComponent = await state("document.querySelector('#component').value");
  await click('[data-map-mode="overview"]');
  await overviewQuery(longPath.name);
  const longOverviewResource = `#map-overview ${selector('overview-node', longPath.id)}`;
  assert.equal(await textAt(`${longOverviewResource} .map-list-name`), longPath.name);
  assert.equal(await state('document.documentElement.scrollWidth'), await state('document.documentElement.clientWidth'));
  await click(longOverviewResource);
  assert.equal(await valueFor('[data-map-mode="list"]', 'aria-pressed'), 'true');
  assert.equal(await state("document.activeElement.dataset.nodeId"), longPath.id);
  await choose(mobileOverviewComponent);
  assert.equal(await shown('#graph-alternative'), true);
  assert.equal(await shown('#network-svg'), false);
  assert.equal(await state('document.documentElement.scrollWidth'), await state('document.documentElement.clientWidth'));
  const initialMobileComponent = await state("document.querySelector('#component').value");
  await choose(workload.id);
  await waitFor("document.querySelector('.map-list-artwork img')?.naturalWidth > 0", 'Selected container artwork did not load in List');
  assert.equal(await textAt('#graph-components .map-list-name'), workload.name);
  assert.match(await textAt('#graph-components .map-list-counts'), /Prerequisites.*Direct \(2\).*Indirect \(4\)/);
  assert.equal(await state(`document.querySelector(${JSON.stringify(possibleListRow)}).closest('[data-depth]').dataset.depth`), 'indirect');
  await click(possibleListRow);
  assert.equal(await state(`document.querySelector(${JSON.stringify(possibleListRow)}).nextElementSibling.id`), 'map-inspector');
  assert.equal(await state('document.activeElement.id'), 'map-evidence-heading');
  assert.match(await textAt('#map-evidence'), /Fixture location evidence/);
  const inspectEndpoint = "document.querySelector('#map-evidence .map-inspector-actions button')";
  await evaluate(`${inspectEndpoint}.click()`);
  assert.match(await textAt('#map-evidence'), /Share-level · possible backing/);
  assert.equal(await state(`document.querySelector(${JSON.stringify(possibleListRow)}).nextElementSibling.id`), 'map-inspector');
  await filter('map-confidence', 'observed');
  assert.equal(await shown(possibleListRow), false);
  assert.equal(await state("document.querySelector('#map-inspector').parentElement.id"), 'map-topology');
  await filter('map-confidence', '');
  await choose(brokenIcon.id);
  await waitFor("document.querySelector('.map-list-artwork svg') && !document.querySelector('.map-list-artwork img')",
    'A broken selected container image did not leave the List fallback');
  await choose(labelAnchor.id);
  const directLong = `#graph-relations ${selector('edge-from', labelAnchor.id)}${selector('edge-to', longPath.id)}`;
  assert.equal(await textAt(`${directLong} .map-list-name`), longPath.name);
  assert.equal(await state(`document.querySelector(${JSON.stringify(`${directLong} img`)})`), null);
  await click(directLong);
  assert.equal(await state(`document.querySelector(${JSON.stringify(directLong)}).nextElementSibling.id`), 'map-inspector');
  assert.match(await textAt('#map-evidence'), /final-file\.ext/);
  assert.equal(await state('document.documentElement.scrollWidth'), await state('document.documentElement.clientWidth'));
  await choose(initialMobileComponent);
  await click('[data-map-mode="diagram"]');
  assert.equal(await shown('#network-svg'), true);
  assert.equal(await state('document.documentElement.scrollWidth'), await state('document.documentElement.clientWidth'));

  await cdp('Emulation.setTouchEmulationEnabled', {enabled: true, maxTouchPoints: 1});
  await evaluate("document.querySelector('#map-diagram').scrollIntoView({block: 'center'})");
  const mobileCanvas = (await viewport()).frame;
  assert.ok(mobileCanvas.height >= 550 && mobileCanvas.height < 650, 'The taller phone diagram should leave room to scroll the page');
  const mobileComponent = await state("document.querySelector('#component').value");
  const beforeTouch = await card(mobileComponent);
  const mobileScroll = await state('scrollY');
  const touch = {x: mobileCanvas.left + 12, y: mobileCanvas.bottom - 12, id: 1};
  await cdp('Input.dispatchTouchEvent', {type: 'touchStart', touchPoints: [touch]});
  await cdp('Input.dispatchTouchEvent', {type: 'touchMove', touchPoints: [{...touch, x: touch.x + 36, y: touch.y - 25}]});
  const afterTouch = await until(async () => {
    const bounds = await card(mobileComponent);
    return bounds.x > beforeTouch.x ? bounds : null;
  }, 'Touch dragging the open diagram did not pan the map');
  closeTo(afterTouch.x, beforeTouch.x + 36, 'Touch drag did not move the canvas horizontally');
  closeTo(afterTouch.y, beforeTouch.y - 25, 'Touch drag did not move the canvas vertically');
  await cdp('Input.dispatchTouchEvent', {type: 'touchEnd', touchPoints: []});
  assert.equal(await valueFor('#map-diagram', 'data-dragging'), null);
  assert.equal(await state('scrollY'), mobileScroll, 'Touch panning scrolled the page');
  await choose(labelAnchor.id);
  await click('#map-fit');
  const mobileLabel = await labelBounds(longPath.id);
  assert.equal(mobileLabel.text, longPath.name, 'Mobile diagram did not preserve the full storage path');
  assertSingleLine(mobileLabel, 'Mobile storage path');
  const mobilePath = await card(longPath.id);
  const mobileViewport = (await viewport()).svg;
  assert.ok(mobilePath.left >= mobileViewport.left && mobilePath.right <= mobileViewport.right, 'Mobile Fit clipped the wide storage card');
  assert.equal(await state('document.documentElement.scrollWidth'), await state('document.documentElement.clientWidth'));
  assert.deepEqual(runtimeErrors, []);
});
