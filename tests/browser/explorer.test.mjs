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
const coverage = [{source: 'Docker', status: 'partial', detail: 'One source is incomplete.'}];
const initialGraph = {schema_version: '1.0', origin: 'fixture', collected_at: capture, nodes: [first, second], edges: [edge], coverage};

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
  let refreshCount = 0;
  let snapshotID = 'a'.repeat(64);
  let useChangedImpactID = false;
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, 'http://localhost');
    const route = url.searchParams.get('route');
    try {
      if (url.pathname === '/gateway') {
        if (route === 'graph') return json(response, initialGraph, 200, {'X-ImpactGuard-Snapshot-ID': snapshotID});
        if (route === 'status') {
          return json(response, {snapshot_id: snapshotID, freshness: refreshCount ? 'fresh' : 'stale', collected_at: capture, coverage});
        }
        if (route === 'impact') {
          const selected = url.searchParams.get('node') === first.id ? first : second;
          const impacts = selected === first ? [{...second, classification: 'observed', depth: 1, path: [second.id, first.id], evidence: edge.evidence}] : null;
          const report = {
            snapshot_id: useChangedImpactID ? 'external-update' : snapshotID, selected, impacts, risk: 'low', risk_score: 0,
            scenario: url.searchParams.get('scenario'), collected_at: capture,
            freshness: refreshCount ? 'fresh' : 'stale', coverage,
            observed_count: impacts?.length ?? 0, inferred_count: 0, warnings: [privateEvidence],
            assessment: {mechanism: 'availability_loss', assumption: 'A prerequisite becomes unavailable.', manual_checks: ['Review direct consumers.']},
            findings: [{rule_id: 'IG-STORAGE-002', kind: 'unverified_storage_path', severity: 'warning', check_status: 'unknown',
              component_ids: [second.id], evidence: [{source: 'Private source label', detail: privateEvidence, observed_at: capture}],
              manual_action: 'Verify path and backing storage.'}],
            recovery: {scope_id: 'private-scope', readiness: 'unknown', basis: privateEvidence,
              restore_order: [first.id], unresolved_order: [second.id],
              external_prerequisites: [], checks: ['Verify restoration before maintenance.']},
          };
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
          refreshCount += 1;
          snapshotID = 'b'.repeat(64);
          return json(response, {status: 'ok', warning: 'History could not be saved.'});
        }
      }
      if (url.pathname === '/api/v1/graph') {
        return json(response, {...initialGraph, nodes: [], edges: []}, 200, {'X-ImpactGuard-Snapshot-ID': 'empty'});
      }
      if (url.pathname === '/api/v1/status') return json(response, {snapshot_id: 'empty', freshness: 'unknown', coverage: []});
      if (['/app.js', '/explorer.js', '/presentation.js', '/styles.css'].includes(url.pathname)) {
        const contentType = url.pathname.endsWith('.css') ? 'text/css' : 'text/javascript';
        response.writeHead(200, {'Content-Type': contentType});
        return response.end(await readFile(new URL(url.pathname.slice(1), assets)));
      }
      if (['/native', '/', '/no-script'].includes(url.pathname)) {
        response.writeHead(200, {'Content-Type': 'text/html', 'Content-Security-Policy': "default-src 'self'; object-src 'none'"});
        return response.end(url.pathname === '/native' ? gated : html);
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
  await cdp('Page.navigate', {url: `${address}/native`});
  await waitFor("document.querySelector('#selected-badge')?.textContent === 'Cache apps'", 'Initial analysis did not load');
  assert.match(await state("document.querySelector('#coverage-status').textContent"), /stale/i);
  assert.match(await state("document.querySelector('#coverage-list').textContent"), /partial/);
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
      if (!this.download.startsWith('impactguard-report.')) click.call(this);
    };
    const download = Array.from(document.querySelectorAll('#results-content details')).find(detail => detail.firstChild.textContent === 'Download impact report');
    download.open = true;
    Array.from(download.querySelectorAll('button')).find(button => button.textContent === 'Download JSON').click();
  `);
  const exportedJSON = await evaluate('window.downloadedReport.text()');
  const exported = JSON.parse(exportedJSON);
  assert.equal(exported.redacted, true);
  assert.equal(exported.snapshot_id, 'a'.repeat(64));
  assert.equal(exported.impacts[0].evidence[0].observed_at, capture);
  assert.equal(exported.coverage[0].source, 'Source 1');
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
  await until(() => refreshCount === 1, 'Native refresh POST did not send its CSRF token');
  await waitFor("document.querySelector('#selected-badge').textContent.includes('Literal service')", 'Refresh did not reload and analyze the snapshot');
  assert.match(await state("document.querySelector('#coverage-status').textContent"), /incomplete/i);
  assert.match(await state("document.querySelector('#coverage-status').textContent"), /History could not be saved/);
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

  await cdp('Page.navigate', {url: `${address}/`});
  await waitFor("document.querySelector('#node-count')?.textContent === '0'", 'Empty graph did not load');
  assert.equal(await state("document.querySelector('#run').disabled"), true);
  assert.equal(await state("document.querySelector('#refresh').hidden"), true);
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
