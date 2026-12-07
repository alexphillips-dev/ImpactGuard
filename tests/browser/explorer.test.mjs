import assert from 'node:assert/strict';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {access, mkdtemp, readFile, rm} from 'node:fs/promises';
import {createServer} from 'node:http';
import {tmpdir} from 'node:os';
import {dirname, join, resolve} from 'node:path';
import {setTimeout as delay} from 'node:timers/promises';
import {test} from 'node:test';

const assets = new URL('../../internal/server/static/', import.meta.url);
const paths = [
  process.env.CHROME_PATH,
  process.env.PROGRAMFILES && join(process.env.PROGRAMFILES, 'Google', 'Chrome', 'Application', 'chrome.exe'),
  process.env['PROGRAMFILES(X86)'] && join(process.env['PROGRAMFILES(X86)'], 'Microsoft', 'Edge', 'Application', 'msedge.exe'),
  '/usr/bin/google-chrome', '/usr/bin/chromium', '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
].filter(Boolean);

async function until(probe, text) {
  const deadline = Date.now() + 7000;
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
  ], {stdio: 'ignore', windowsHide: true});
  browser.on('error', () => {});
  const exited = once(browser, 'exit');
  let socket;
  const pending = new Map();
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
  }, 'Chromium DevTools endpoint never became ready');
  socket = new WebSocket(devtools);
  await once(socket, 'open');
  socket.addEventListener('message', ({data}) => {
    const {id, result, error} = JSON.parse(data);
    const listener = pending.get(id);
    if (!listener) return;
    pending.delete(id);
    if (error) listener.failure(new Error(error.message));
    else listener.success(result);
  });

  async function evaluate(expression) {
    const result = await cdp('Runtime.evaluate', {expression, awaitPromise: true, returnByValue: true});
    if (result.exceptionDetails) throw new Error(result.exceptionDetails.exception?.description ?? result.exceptionDetails.text);
    return result.result.value;
  }
  return {cdp, evaluate};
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
const diagnosticSummary = {
  schema_version: '1.0', kind: 'impactguard-diagnostics', sanitized: true, unexpected: diagnosticsSecret,
  environment: {mode: 'unraid', plugin_version: '2026.12.07.01', unraid_version: '7.4.1', go_version: 'go1.26.8',
    os: 'linux', architecture: 'amd64', hostname: diagnosticsSecret},
  snapshot: {state: 'available', freshness: 'stale', capture_freshness: 'fresh', coverage_state: 'partial', age: 'under_1m', size: 'under_64kib', warning_count: 2,
    snapshot_id: 'c'.repeat(64), collected_at: capture},
  coverage: [
    {source: 'docker', status: 'partial', stale: true, age: '1h_to_1d', count: 1, reason: 'multiple', detail: diagnosticsSecret},
    {source: diagnosticsSecret, status: diagnosticsSecret, age: capture, count: 1, reason: diagnosticsSecret},
    {source: 'libvirt', status: 'unavailable', age: '1h_to_1d', count: 1, reason: 'vm_manager_disabled'},
    {source: 'storage-path-resolution', status: 'partial', age: '1h_to_1d', count: 1, reason: 'mountinfo_line_too_long'},
  ],
  inventory: {
    node_count: 2, edge_count: 1, resource_kinds: {container: 1, pool: 1, [diagnosticsSecret]: 2},
    relations: {mounts: 1}, confidence: {observed: 1}, evidence_sources: {storage_virtual_share: 1},
    evidence_age: {unknown: 1}, quality: {duplicate_name_groups: 1, [diagnosticsSecret]: 1},
    docker_state: {running: 1}, filesystems: {zfs: 1}, mount_type: {bind: 1},
    storage_resolution: {verified: 1, virtual_share: 2, missing: 1, unresolved: 3},
    storage_possible_backing: 1,
    storage_unresolved_reasons: {outside_managed_storage: 2, mount_scope_uncertain: 1, mount_not_found: diagnosticsSecret, [diagnosticsSecret]: 7},
    network_attachments: {none: 1}, vm_state: {},
  },
  discovery: {runtime_state: 'ready', journal_state: 'available', attempts: [
    {age: '1h_to_1d', duration: '100ms_to_1s', outcome: 'partial', history_outcome: 'saved', error: diagnosticsSecret,
      sources: [{source: 'docker', duration: 'under_100ms', outcome: 'partial', reason: {text: diagnosticsSecret}, stderr: diagnosticsSecret},
        {source: 'libvirt', duration: '5s_to_15s', outcome: 'timed_out', reason: 'vm_discovery_timeout'},
        {source: 'unraid-storage', duration: 'under_100ms', outcome: 'partial', reason: 'multiple'}]},
    {age: '1h_to_1d', duration: 'under_100ms', outcome: 'succeeded', history_outcome: 'saved',
      sources: [{source: 'libvirt', duration: 'under_100ms', outcome: 'complete', reason: 'vm_no_domains'}]},
  ]},
  history: {state: 'available', snapshots: 3, unavailable: 0, path: '/private/snapshots'},
};

function json(response, data, status = 200, headers = {}) {
  response.writeHead(status, {'Content-Type': 'application/json', ...headers});
  response.end(JSON.stringify(data));
}

test('impact explorer works with Chromium and the native gateway contract', {timeout: 35_000}, async t => {
  const html = await readFile(new URL('index.html', assets), 'utf8');
  const gated = html.replace('data-api-gateway=""', 'data-api-gateway="/gateway"')
    .replace('data-refresh-action=""', 'data-refresh-action="/gateway"')
    .replace('data-csrf-token=""', 'data-csrf-token="fixture-csrf-token"');
  let holdImpact = false;
  let staleResponse;
  let releaseStartupRefresh;
  let refreshRequests = 0;
  let refreshCount = 0;
  let refreshStatus = 200;
  let snapshotID = 'a'.repeat(64);
  let useChangedImpactID = false;
  let diagnosticMode = 'available';
  let diagnosticReads = 0;
  let failGraph = false;
  let scopedCoverageMode = 'legacy';
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    const route = url.searchParams.get('route');
    try {
      if (url.pathname === '/gateway') {
        if (route === 'graph') {
          if (failGraph) return json(response, {error: diagnosticsSecret}, 503);
          return json(response, initialGraph, 200, {'X-ImpactGuard-Snapshot-ID': snapshotID});
        }
        if (route === 'status') {
          return json(response, {snapshot_id: snapshotID, freshness: 'stale', capture_freshness: refreshCount ? 'fresh' : 'stale', collected_at: capture, coverage});
        }
        if (route === 'impact') {
          const selected = url.searchParams.get('node') === first.id ? first : second;
          const impacts = selected === first ? [{...second, classification: 'observed', depth: 1, path: [second.id, first.id], evidence: edge.evidence}] : null;
          const report = {
            snapshot_id: useChangedImpactID ? 'external-update' : snapshotID, selected, impacts, risk: 'low', risk_score: 0,
            scenario: url.searchParams.get('scenario'), collected_at: capture,
            freshness: 'stale', capture_freshness: refreshCount ? 'fresh' : 'stale', coverage,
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
          if (refreshStatus !== 200) return json(response, {error: diagnosticsSecret}, refreshStatus);
          const publish = () => {
            refreshCount += 1;
            snapshotID = (10 + refreshCount).toString(16).repeat(64);
            return json(response, refreshCount === 1 ? {status: 'ok'} : {status: 'ok', warning: 'History could not be saved.'});
          };
          if (refreshRequests === 1) {
            releaseStartupRefresh = publish;
            return;
          }
          return publish();
        }
        if (route === 'diagnostics') {
          if (request.method !== 'GET' || [...url.searchParams.keys()].join() !== 'route') return json(response, {error: 'Unexpected diagnostics request'}, 400);
          diagnosticReads += 1;
          if (diagnosticMode === 'failure') return json(response, {error: diagnosticsSecret}, 503);
          if (diagnosticMode === 'invalid') return json(response, {...diagnosticSummary, sanitized: false});
          if (diagnosticMode === 'invalid-backing') return json(response, {
            ...diagnosticSummary,
            inventory: {...diagnosticSummary.inventory, storage_possible_backing: diagnosticsSecret},
          });
          const summary = refreshCount < 2 ? diagnosticSummary : {
            ...diagnosticSummary,
            coverage: diagnosticSummary.coverage.map(row => row.source === 'libvirt'
              ? {...row, reason: 'vm_service_unreachable'} : row),
          };
          return json(response, summary);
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
      if (['/app.js', '/explorer.js', '/presentation.js', '/diagnostics.js', '/styles.css'].includes(url.pathname)) {
        const contentType = url.pathname.endsWith('.css') ? 'text/css' : 'text/javascript';
        response.writeHead(200, {'Content-Type': contentType});
        return response.end(await readFile(new URL(url.pathname.slice(1), assets)));
      }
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
  const {cdp, evaluate} = await launchBrowser(t);
  const address = `http://127.0.0.1:${server.address().port}`;
  const state = expression => evaluate(`(() => ${expression})()`);
  const waitFor = (expression, explanation) => until(() => state(expression), explanation);
  await cdp('Page.navigate', {url: `${address}/ImpactGuard`});
  await until(() => releaseStartupRefresh, 'Opening ImpactGuard did not send a CSRF-protected refresh');
  assert.equal(await state("document.querySelector('#refresh').disabled"), true);
  assert.equal(await state("document.querySelector('#mode').textContent"), 'Loading snapshot');
  await evaluate("document.querySelector('#refresh').click()");
  releaseStartupRefresh();
  await waitFor("document.querySelector('#selected-badge')?.textContent === 'Cache apps'", 'Initial analysis did not load');
  assert.equal(refreshRequests, 1);
  assert.match(await state("document.querySelector('#coverage-status').textContent"), /incomplete/i);
  assert.match(await state("document.querySelector('#coverage-list').textContent"), /partial/);
  assert.match(await state("document.querySelector('#coverage-list').textContent"), /VM Manager disabled/);
  assert.match(await state("document.querySelector('#snapshot-freshness').textContent"), /Captured/);
  assert.equal(await state("document.querySelectorAll('#impactguard-app img, #results-content svg').length"), 0);
  assert.match(await state("document.querySelector('.impact-row').textContent"), /<img src=x>/);
  assert.equal(await state("document.querySelectorAll('#graph-relations li').length"), 1);
  assert.equal(await state("document.querySelectorAll('[marker-end]').length"), 1);
  assert.match(await state("document.querySelector('#results-content').textContent"), /Preflight checks.*Verify path and backing storage/i);
  assert.match(await state("document.querySelector('#results-content').textContent"), /Recovery checklist.*Restore readiness unknown/i);
  assert.match(await state("document.querySelector('#results-content').textContent"), /Resolve the dependency order manually .*Literal service name/);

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
    const download = Array.from(document.querySelectorAll('#results-content details')).find(detail => detail.firstChild.textContent === 'Download impact report');
    download.open = true;
    Array.from(download.querySelectorAll('button')).find(button => button.textContent === 'Download JSON').click();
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
  assert.doesNotMatch(exportedJSON, /host\.internal|\/mnt\/user|Private source|private-scope|container:db|pool:cache_apps|<img|<svg/);
  await evaluate(`
    const buttons = document.querySelectorAll('#results-content .secondary');
    buttons[1].click();
  `);
  const exportedMarkdown = await evaluate('window.downloadedReport.text()');
  assert.match(exportedMarkdown, /^# ImpactGuard change impact/);
  assert.doesNotMatch(exportedMarkdown, /host\.internal|\/mnt\/user|private-scope|container:db|<img|<svg/);
  await evaluate(`
    document.querySelector('#results-content input[type="checkbox"]').checked = true;
    document.querySelector('#results-content .secondary').click();
  `);
  assert.match(await evaluate('window.downloadedReport.text()'), /host\.internal\.example/);

  assert.equal(diagnosticReads, 0);
  await evaluate(`
    const explorer = document.querySelector('#explorer-tab');
    explorer.focus();
    explorer.dispatchEvent(new KeyboardEvent('keydown', {key: 'ArrowRight', bubbles: true, cancelable: true}));
  `);
  await waitFor("document.querySelector('#diagnostic-status').textContent.includes('ready')", 'Diagnostics did not load');
  assert.equal(await state("document.activeElement.id"), 'diagnostics-tab');
  assert.equal(await state("document.querySelector('#explorer-panel').hidden"), true);
  assert.equal(await state("document.querySelector('#explorer-tab').tabIndex"), -1);
  assert.match(await state("document.querySelector('#diagnostic-summary').textContent"), /7\.4\.1/);
  assert.match(await state("document.querySelector('#diagnostic-summary').textContent"), /Fresh capture · Partial coverage/);
  const summaryText = await state("document.querySelector('#diagnostic-summary').textContent");
  assert.match(summaryText, /Storage path coverage\s*1 physically verified · 2 share-level \(1 with possible backing\) · 1 missing · 3 unresolved/);
  assert.match(summaryText, /Unresolved storage paths.*Outside managed storage \(2\).*Mount scope uncertain \(1\)/);
  assert.doesNotMatch(summaryText, new RegExp(diagnosticsSecret));
  assert.match(await state("document.querySelector('#diagnostic-coverage').textContent"), /Docker.*partial.*stale/);
  assert.match(await state("document.querySelector('#diagnostic-coverage').textContent"), /VM Manager disabled/);
  assert.match(await state("document.querySelector('#diagnostic-captures').textContent"), /partial.*100ms to 1s/);
  assert.match(await state("document.querySelector('#diagnostic-captures').textContent"), /VM discovery timed out.*No VM domains were configured/);
  await cdp('Emulation.setDeviceMetricsOverride', {width: 320, height: 900, deviceScaleFactor: 1, mobile: false});
  assert.equal(await state("document.querySelector('#diagnostics-tab').getBoundingClientRect().width > 0"), true);
  assert.equal(await state("document.documentElement.scrollWidth"), await state("document.documentElement.clientWidth"));
  await evaluate("document.querySelector('.diagnostic-preview').open = true");
  const readsBeforeDownload = diagnosticReads;
  const fetchCountBeforeDownload = await state("performance.getEntriesByType('resource').filter(entry => entry.initiatorType === 'fetch').length");
  await evaluate("document.querySelector('#diagnostic-download').click()");
  const supportText = await evaluate('window.downloadedReport.text()');
  assert.equal(supportText, await state("document.querySelector('#diagnostic-preview').textContent"));
  assert.equal(await state('window.downloadedName'), 'impactguard-diagnostics.json');
  assert.equal(diagnosticReads, readsBeforeDownload);
  assert.equal(await state("performance.getEntriesByType('resource').filter(entry => entry.initiatorType === 'fetch').length"), fetchCountBeforeDownload);
  const support = JSON.parse(supportText);
  assert.equal(support.kind, 'impactguard-support-bundle');
  assert.equal(support.sanitized, true);
  assert.equal(support.server_status, 'available');
  assert.equal(support.server.inventory.evidence_sources.storage_virtual_share, 1);
  assert.equal(support.server.inventory.storage_possible_backing, 1);
  assert.deepEqual(support.server.inventory.storage_unresolved_reasons, {outside_managed_storage: 2, mount_scope_uncertain: 1});
  assert.equal(support.server.inventory.quality.duplicate_name_groups, 1);
  assert.equal(support.server.snapshot.coverage_state, 'partial');
  assert.equal(support.server.snapshot.capture_freshness, 'fresh');
  assert.equal(support.server.coverage[0].reason, 'multiple');
  assert.equal(support.server.coverage[1].source, 'unknown');
  assert.equal(Object.hasOwn(support.server.coverage[1], 'reason'), false);
  assert.equal(support.server.coverage[2].reason, 'vm_manager_disabled');
  assert.equal(Object.hasOwn(support.server.discovery.attempts[0].sources[0], 'reason'), false);
  assert.equal(support.server.discovery.attempts[0].sources[1].reason, 'vm_discovery_timeout');
  assert.equal(Object.hasOwn(support.server.discovery.attempts[0].sources[2], 'reason'), false);
  assert.equal(support.browser.environment.viewport, 'compact');
  assert.match(support.browser.environment.browser_family, /^(chromium|edge)$/);
  assert.deepEqual(support.browser.scenario.findings_by_rule, {'IG-STORAGE-002': 1});
  assert.deepEqual(support.browser.scenario.findings_by_severity, {warning: 1});
  assert.ok(['fresh', 'stale'].includes(support.browser.scenario.capture_freshness));
  assert.ok(support.browser.operations.some(event => event.operation === 'graph' && event.outcome === 'ok'));
  assert.doesNotMatch(supportText, new RegExp(diagnosticsSecret));
  assert.doesNotMatch(supportText, /host\.internal|\/mnt\/user|\/private\/snapshots|fixture-csrf-token|container:db|pool:cache_apps|<img|<svg|[a-c]{64}|[0-9]{4}-[0-9]{2}-[0-9]{2}T/);

  diagnosticMode = 'failure';
  await evaluate("document.querySelector('#diagnostic-reload').click()");
  await waitFor("document.querySelector('#diagnostic-status').textContent.includes('Server diagnostics are unavailable')", 'Diagnostics failure fallback did not render');
  await evaluate("document.querySelector('#diagnostic-download').click()");
  const fallback = JSON.parse(await evaluate('window.downloadedReport.text()'));
  assert.equal(fallback.server_status, 'unavailable');
  assert.equal(fallback.server, null);
  assert.ok(fallback.browser.operations.some(event => event.operation === 'diagnostics' && event.outcome === 'http_error' && event.http_status === 503));
  assert.doesNotMatch(JSON.stringify(fallback), new RegExp(diagnosticsSecret));
  assert.match(await state("document.querySelector('#diagnostic-operations').textContent"), /Server diagnostics.*HTTP 503/);

  diagnosticMode = 'invalid';
  await evaluate("document.querySelector('#diagnostic-reload').click()");
  await waitFor("document.querySelector('#diagnostic-preview').textContent.includes('invalid_response')", 'Unsafe response was not rejected');
  diagnosticMode = 'invalid-backing';
  await evaluate("document.querySelector('#diagnostic-reload').click()");
  await waitFor("document.querySelector('#diagnostic-status').textContent.includes('ready')", 'Diagnostics could not recover after reload');
  const invalidBacking = JSON.parse(await state("document.querySelector('#diagnostic-preview').textContent"));
  assert.equal(Object.hasOwn(invalidBacking.server.inventory, 'storage_possible_backing'), false);
  assert.doesNotMatch(await state("document.querySelector('#diagnostic-summary').textContent"), /with possible backing/);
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
  assert.ok(boundedSupport.browser.operations.every(event => event.operation === 'diagnostics'));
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
    document.querySelector('#graph-alternative').open = true;
    const choose = document.querySelectorAll('#network-plot [role="button"]')[1];
    choose.focus();
    choose.dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true}));
  `);
  assert.equal(await state("document.activeElement.getAttribute('aria-pressed')"), 'true');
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
  await evaluate("document.querySelector('#refresh').click()");
  await until(() => refreshCount === 2, 'Manual refresh did not submit a second CSRF-protected capture');
  await waitFor("document.querySelector('#selected-badge').textContent.includes('Literal service')", 'Refresh did not reload and analyze the snapshot');
  assert.match(await state("document.querySelector('#coverage-status').textContent"), /incomplete/i);
  assert.match(await state("document.querySelector('#coverage-status').textContent"), /History could not be saved/);
  assert.match(await state("document.querySelector('#snapshot-freshness').textContent"), /^Fresh capture · Partial coverage/);
  const readsAfterRefresh = diagnosticReads;
  await evaluate("document.querySelector('#diagnostics-tab').click()");
  await waitFor("document.querySelector('#diagnostic-coverage').textContent.includes('VM service could not be reached')", 'Diagnostics kept the summary from before the capture');
  assert.equal(diagnosticReads, readsAfterRefresh + 1);
  assert.equal(refreshRequests, 2);
  await evaluate("document.querySelector('#explorer-tab').click()");

  scopedCoverageMode = 'scoped';
  await evaluate("document.querySelector('#run').click()");
  await waitFor("document.querySelector('.scope-coverage')?.textContent.includes('Complete coverage')", 'Scoped completeness did not render with unavailable VM inventory');
  assert.equal(await state("document.querySelector('#risk').textContent"), 'low · 0/100 heuristic');
  assert.match(await state("document.querySelector('#results-content').textContent"), /No dependent components were found for this scenario/);
  assert.match(await state("document.querySelector('#coverage-list').textContent"), /VM Manager disabled/);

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
  await cdp('Emulation.setDeviceMetricsOverride', {width: 320, height: 900, deviceScaleFactor: 1, mobile: false});
  await evaluate(`
    const summaries = [...document.querySelectorAll('#results-content summary')];
    summaries.find(item => item.textContent.startsWith('Preflight checks')).parentElement.open = true;
    summaries.find(item => item.textContent === 'Storage path verification warnings (2)').focus();
  `);
  assert.equal(await state('document.activeElement.textContent'), 'Storage path verification warnings (2)');
  await cdp('Input.dispatchKeyEvent', {type: 'keyDown', key: 'Enter', code: 'Enter', windowsVirtualKeyCode: 13, text: '\r', unmodifiedText: '\r'});
  await cdp('Input.dispatchKeyEvent', {type: 'keyUp', key: 'Enter', code: 'Enter', windowsVirtualKeyCode: 13});
  assert.equal(await state('document.activeElement.parentElement.open'), true);
  assert.match(await state('document.activeElement.parentElement.textContent'), /Second path verification evidence/);
  assert.equal(await state("document.activeElement.parentElement.querySelectorAll('details').length"), 2);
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
  await waitFor("document.querySelector('#coverage-status').textContent.includes('Showing the latest saved capture')", 'Rate-limited startup did not fall back to saved inventory');
  assert.equal(await state("document.querySelector('#node-count').textContent"), '2');
  assert.equal(await state("document.querySelector('#refresh').disabled"), false);
  assert.equal(refreshRequests, 3, 'Rate-limited startup retried the capture');
  await evaluate("document.querySelector('#refresh').click()");
  await until(() => refreshRequests === 4, 'Manual capture could not be requested after rate limiting');
  await waitFor("!document.querySelector('#refresh').disabled", 'Refresh did not finish after rate-limit response');
  assert.equal(await state("document.querySelector('#coverage-status').textContent.match(/rate-limited/g).length"), 1);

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
  await evaluate("document.querySelector('#diagnostics-tab').click()");
  await waitFor("document.querySelector('#diagnostic-status').textContent.includes('ready')", 'Standalone diagnostics did not load');
  const standalone = JSON.parse(await state("document.querySelector('#diagnostic-preview').textContent"));
  assert.equal(standalone.server.environment.mode, 'standalone');
  assert.equal(standalone.browser.environment.mode, 'standalone');
  assert.equal(Object.hasOwn(standalone.server.inventory, 'storage_possible_backing'), false);
  assert.equal(Object.hasOwn(standalone.server.inventory, 'storage_unresolved_reasons'), false);
  assert.doesNotMatch(await state("document.querySelector('#diagnostic-summary').textContent"), /Storage path coverage|Unresolved storage paths/);
  assert.equal(refreshRequests, 5, 'Standalone mode ran an inventory capture');
  await cdp('Emulation.setScriptExecutionDisabled', {value: true});
  await cdp('Page.navigate', {url: `${address}/no-script`});
  await until(async () => {
    const frame = await cdp('Page.getFrameTree');
    if (!frame.frameTree.frame.url.endsWith('/no-script')) return false;
    const {root} = await cdp('DOM.getDocument', {depth: -1});
    const {outerHTML} = await cdp('DOM.getOuterHTML', {nodeId: root.nodeId});
    return outerHTML.includes('<noscript><p class="state-notice">Enable JavaScript');
  }, 'No-script fallback is absent');
});
