import {backendText} from './backend-text.js';
import {componentName, coverageReasonLabel, coverageSourceLabel, coverageStateLabel, dateText, displayLabel, evidenceSourceLabel, filterNodes, indexGraph} from './explorer.js';
import {direction, locale, number, p, t} from './i18n.js';
import {componentEvidenceFacts, dockerTemplateStatusLabel, isComparableDockerTemplate} from './map-evidence-facts.js';
import {element, kindLabel} from './presentation.js';
import {createMapLegend, edgeLegendKey, mapLegendGroups} from './map-legend.js';
import {cardHeight, compareNodes, edgeKey, exactEdgeIndex, groupConnections, groupRelationships, isDirectHub, layoutMap, liveNetworkIDs, minCardWidth, networkLinkRoles, projectMap} from './map-model.js';
import {createMapViewport, maxMapScale} from './map-viewport.js';
import {pdfSectionBlocks, pdfSections} from './pdf-content.js';
import {buildPDFGraph, capturePDFViewport} from './pdf-graph.js';
import {createPDFPrivacy} from './pdf-privacy.js';
import {componentKindLabel, componentOptionLabels, displayGraph} from './resource-identity.js';
import {bindWorkspacePDF} from './workspace-pdf.js';

const svgNS = 'http://www.w3.org/2000/svg';
const narrowScreen = '(max-width: 760px)';
const stackedInspector = '(max-width: 1100px)';
const containerOutline = 'M10 2l8 4.5v8.5l-8 4.5-8-4.5V6.5z M2 6.5l8 4.5 8-4.5 M10 11v8.5';
const labelTop = 22;
const labelRightPadding = 10;
const arrowLength = 12;
const arrowGap = 3;
const arrowClearance = arrowLength + arrowGap;
const impactPageSize = 8;
const overviewPageSize = 24;
const kindGroups = new Map([
  ['container', t('Containers')], ['docker_template', t('Saved Docker templates')],
  ['vm', t('Virtual machines')], ['pool', t('Pools')], ['disk', t('Disks')],
  ['share', t('Shares')], ['storage_path', t('Storage paths')], ['network', t('Networks')], ['service', t('Services')],
  ['backup', t('Backups')], ['filesystem', t('Filesystems')], ['device', t('Devices')], ['host', t('Hosts')],
]);
const evidenceSources = new Map([
  ['docker inspect', ['docker']], ['libvirt domain XML', ['libvirt', 'libvirt-dependencies']],
  ['Docker unresolved network reference', ['docker', 'docker-dependencies']],
  ['Unraid Docker template', ['docker-templates']],
  ['Unraid Docker configuration', ['docker-engine']],
  ['Docker engine mount', ['docker-engine']],
  ['Operator declaration', ['operator-dependencies']],
  ['Caddy route configuration', ['operator-dependencies']],
  ['Unraid user share path', ['unraid-shares']],
  ['Unraid disks.ini and kernel mount table', ['unraid-storage', 'storage-path-resolution']],
  ['Unraid exclusive share and kernel mount table', ['unraid-shares', 'unraid-storage', 'storage-path-resolution']],
  ['Unraid share entry location and kernel mount table', ['unraid-shares', 'unraid-storage', 'storage-path-resolution']],
  ['Native filesystem topology', ['unraid-storage', 'storage-path-resolution']],
]);
const confidenceValues = new Set(['observed', 'inferred']);
const pathLabels = {observed: t('observed path'), inferred: t('inferred path'), unknown: t('unknown path')};
const sourceStates = new Set(['complete', 'partial', 'unavailable', 'demo']);
const networkStyles = {
  live: {label: t('Live network attachment'), style: 'solid', tone: 'success'},
  configured: {label: t('Configured network assignment'), style: 'network-configured', tone: 'info'},
  template: {label: t('Saved template network'), style: 'dotted', tone: 'neutral'},
  unconfirmed: {label: t('Unconfirmed network reference'), style: 'unconfirmed', tone: 'warning'},
};
const statePriority = ['broken', 'partial', 'uncertain', 'affected'];
const simulationStates = {
  broken: {symbol: '×', label: t('Simulated break')},
  affected: {symbol: '!', label: t('Potentially affected')},
  partial: {symbol: '◐', label: t('Verified file impact')},
  uncertain: {symbol: '?', label: t('Uncertain impact')},
  removed: {symbol: '⊘', label: t('Simulated removal')},
  unavailable: {symbol: '⊘', label: t('Simulated unavailability')},
  keeps_access: {symbol: '✓', label: t('Verified files stay accessible')},
};
const simulationReasons = new Map([
  ['simulated_unavailable', t('The selected action takes this component out of service in the preview.')],
  ['recorded_dependency', t('Recorded configuration shows this component depends on the simulated change.')],
  ['verified_file_impact', t('Recorded file locations show which checked files would become inaccessible.')],
  ['placement_verified_elsewhere', t('The checked files reside on other storage and retain their backing in this preview.')],
  ['storage_changing', t('Storage or Mover activity prevented verification. Try again after it finishes.')],
  ['storage_evidence_stale', t('The captured storage evidence is too old or could not be matched to the current mount state.')],
  ['pool_outcome_unknown', t('The captured pool layout or health cannot establish whether the pool would stay online.')],
  ['disk_access_unverified', t('The captured evidence cannot establish whether this disk path would stay accessible after failure.')],
  ['file_placement_not_captured', t('File placement for this share path was not verified in the capture.')],
  ['file_placement_incomplete', t('Some files or folders could not be checked.')],
  ['inferred_dependency', t('This path contains an inferred relationship. Confirm the dependency before acting.')],
]);

function evidenceFacts(fields) {
  const facts = element('dl', undefined, 'map-node-facts');
  for (const [label, value] of fields) {
    if (!value) continue;
    const row = element('div');
    const detail = element('dd', value);
    detail.dir = 'auto';
    row.append(element('dt', label), detail);
    facts.append(row);
  }
  return facts;
}

function evidenceSection(key, title, ...children) {
  const section = element('section', undefined, 'map-evidence-section');
  section.dataset.evidenceSection = key;
  section.append(element('h5', title), ...children);
  return section;
}

function fileVerificationSection(verification, pathName, cumulative = false) {
  const fields = [
    [kindLabel('storage_path'), pathName],
    [cumulative ? t('Files found only on simulated unavailable storage') : t('Files found only on this pool'), number(verification.files_on_pool)],
    [t('Files verified on other storage'), number(verification.files_elsewhere)],
    [t('Files with multiple reported locations'), number(verification.multiple_locations)],
    [t('Entries with unverified backing'), number(verification.unverified)],
    [t('Observed'), dateText(verification.observed_at)],
  ];
  const section = evidenceSection('file-verification', t('Storage file verification'), evidenceFacts(fields));
  if (!verification.complete) {
    section.append(element('p', t('Some files or folders could not be checked.'), 'map-evidence-note'));
  }
  return section;
}

function evidenceIdentity(title, kind, badges, label = kindLabel(kind)) {
  const identity = element('div', undefined, 'map-evidence-identity');
  const heading = element('h4', title);
  heading.dir = 'auto';
  const tags = element('div', undefined, 'map-evidence-badges');
  if (kind) {
    identity.dataset.kind = kind;
    tags.append(element('span', label, 'map-evidence-kind'));
  }
  tags.append(...badges);
  identity.append(heading, tags);
  return identity;
}

function confidenceOf(edge) {
  return confidenceValues.has(edge.confidence) ? edge.confidence : 'unknown';
}

function button(label, click, className = 'secondary') {
  const item = element('button', label, className);
  item.type = 'button';
  item.addEventListener('click', click);
  return item;
}

function svgElement(tag, attributes, label) {
  const item = document.createElementNS(svgNS, tag);
  for (const [name, value] of Object.entries(attributes)) item.setAttribute(name, String(value));
  if (label !== undefined) item.textContent = label;
  return item;
}

function svgControl(attributes, title, click) {
  const control = svgElement('g', {role: 'button', tabindex: 0, 'aria-label': title, ...attributes});
  control.append(svgElement('title', {}, title));
  control.addEventListener('click', click);
  control.addEventListener('keydown', event => {
    if (!['Enter', ' '].includes(event.key)) return;
    event.preventDefault();
    click();
  });
  return control;
}

function cubic(points) {
  return `M ${points[0].join(' ')} C ${points.slice(1).map(point => point.join(' ')).join(', ')}`;
}

function splitCubic([start, control1, control2, end], fraction) {
  const mix = ([x, y], [otherX, otherY]) => [x + (otherX - x) * fraction, y + (otherY - y) * fraction];
  const a = mix(start, control1);
  const b = mix(control1, control2);
  const c = mix(control2, end);
  const d = mix(a, b);
  const e = mix(b, c);
  const midpoint = mix(d, e);
  return [[start, a, d, midpoint], [midpoint, e, c, end]];
}

function connectionPaths(tip, points, broken) {
  // Drawing from the arrow base starts every dashed stroke flush against the arrowhead.
  const [start, control1, control2, end] = points;
  const path = cubic(points);
  const geometry = {
    path,
    hitPath: `M ${tip.join(' ')} L ${path.slice(2)}`,
    badgeX: (start[0] + 3 * (control1[0] + control2[0]) + end[0]) / 8,
    badgeY: (start[1] + 3 * (control1[1] + control2[1]) + end[1]) / 8,
  };
  if (broken) {
    const tangent = 0.75 * Math.hypot(end[0] + control2[0] - start[0] - control1[0], end[1] + control2[1] - start[1] - control1[1]);
    const gap = Math.min(0.22, 10 / Math.max(1, tangent));
    geometry.path = cubic(splitCubic(points, 0.5 - gap)[0]);
    geometry.tail = cubic(splitCubic(points, 0.5 + gap)[1]);
  }
  return geometry;
}

function connection(from, to, offset, broken = false) {
  const fromRight = from.x + from.width;
  const toRight = to.x + to.width;
  const fromCenter = from.x + from.width / 2;
  const toCenter = to.x + to.width / 2;
  const peer = from.side ? from : to.side ? to : null;
  const anchor = peer === from ? to : from;
  const verticalSpace = Math.abs(to.y - from.y) > cardHeight + arrowClearance;
  const verticalBank = verticalSpace && (peer?.side === 'top' && peer.y < anchor.y
    || peer?.side === 'bottom' && peer.y > anchor.y);
  if (!verticalBank && Math.max(to.x - fromRight, from.x - toRight) > arrowClearance) {
    const towardRight = to.x > from.x;
    const direction = towardRight ? 1 : -1;
    const start = towardRight ? fromRight : from.x;
    const target = towardRight ? to.x : toRight;
    const tip = target - direction * arrowGap;
    const base = target - direction * arrowClearance;
    const middle = (start + base) / 2;
    const port = peer?.side === 'left' || peer?.side === 'right' ? peer.port * cardHeight : 0;
    const limit = cardHeight / 2 - 4;
    const anchorOffset = Math.max(-limit, Math.min(limit, offset + port));
    const y1 = from.y + (peer && anchor === from ? anchorOffset : offset);
    const y2 = to.y + (peer && anchor === to ? anchorOffset : offset);
    return connectionPaths([tip, y2], [[base, y2], [middle, y2], [middle, y1], [start, y1]], broken);
  }
  if (verticalSpace) {
    const direction = Math.sign(to.y - from.y);
    const start = from.y + direction * cardHeight / 2;
    const target = to.y - direction * cardHeight / 2;
    const tip = target - direction * arrowGap;
    const base = target - direction * arrowClearance;
    const middle = (start + base) / 2;
    const port = verticalBank ? peer.port * anchor.width : 0;
    const x1 = fromCenter + offset + (anchor === from ? port : 0);
    const x2 = toCenter + offset + (anchor === to ? port : 0);
    return connectionPaths([x2, tip], [[x2, base], [x2, middle], [x1, middle], [x1, start]], broken);
  }

  // When there is no room between the cards, route around their right sides.
  const sameRow = from.y === to.y;
  const base = toRight + arrowClearance;
  const bend = Math.max(fromRight, toRight) + (sameRow ? 45 : 23) + Math.abs(offset);
  const y1 = from.y + (sameRow ? offset / 2 - 8 : offset);
  const y2 = to.y + (sameRow ? offset / 2 + 8 : offset);
  const sourceBend = sameRow ? y1 - 30 : y1;
  return connectionPaths([toRight + arrowGap, y2], [[base, y2], [bend, y2], [bend, sourceBend], [fromRight, y1]], broken);
}

function simulationGlyph(state, radius = 8) {
  const badge = svgElement('g', {class: 'map-simulation-glyph', 'aria-hidden': true});
  badge.append(svgElement('circle', {r: radius}), svgElement('text', {y: 0}, simulationStates[state].symbol));
  return badge;
}

function uncertainNetworkGlyph() {
  const badge = svgElement('g', {class: 'map-network-role-glyph', 'aria-hidden': true});
  badge.append(svgElement('circle', {r: 8}), svgElement('text', {y: 0}, '?'));
  return badge;
}

function simulationBadge(state) {
  const badge = element('span', simulationStates[state].label, 'map-status map-simulation-status');
  badge.dataset.simulationState = state;
  return badge;
}

export function createDependencyMap(root, {
  selectComponent, containerIconURL, pdf, detail, idPrefix = '', canFocusComponent = () => true, focusLabel = t('Focus component'),
  recheckEvidence,
}) {
  const find = id => root.querySelector(`#${idPrefix}${id}`);
  const topology = find('map-topology');
  const diagram = find('map-diagram');
  const svg = find('network-svg');
  const plot = find('network-plot');
  const evidence = find('map-evidence');
  const inspector = find('map-inspector');
  const evidenceHeading = find('map-evidence-heading');
  const graphList = find('graph-alternative');
  const peerList = find('graph-components');
  const relationshipList = find('graph-relations');
  const overview = find('map-overview');
  const overviewCapture = find('map-overview-capture');
  const overviewTypes = find('map-overview-types');
  const overviewSearch = find('map-overview-search');
  const overviewCount = find('map-overview-count');
  const overviewPages = find('map-overview-pages');
  const overviewPrevious = find('map-overview-previous');
  const overviewNext = find('map-overview-next');
  const overviewResults = find('map-overview-results');
  const overviewRows = find('map-overview-rows');
  const overviewEmpty = find('map-overview-empty');
  const impactPanel = find('map-impacts');
  const confidence = find('map-confidence');
  const relation = find('map-relation');
  const zoomOut = find('map-zoom-out');
  const zoomIn = find('map-zoom-in');
  const zoomStatus = find('map-zoom-status');
  const media = window.matchMedia(narrowScreen);
  const compactList = window.matchMedia(stackedInspector);
  const modeButtons = [...find('map-mode').querySelectorAll('[data-map-mode]')];
  const legend = createMapLegend(find('map-legend'), plot, mapLegendGroups(networkStyles, simulationStates), () => {
    const target = diagram.hidden ? modeButtons.find(button => button.getAttribute('aria-pressed') === 'true') : diagram;
    target?.focus({preventScroll: true});
  });
  topology.addEventListener('keydown', event => {
    if (!event.defaultPrevented && event.key === 'Escape' && legend.clear()) event.preventDefault();
  });
  const slots = new Map();
  const controls = new Map();
  const movedCards = new Map();
  const diagramCards = new Map();
  const diagramConnections = new Map();
  let index = {nodes: new Map(), connected: new Map()};
  let edges = new Map();
  let liveNetworks = new Set();
  let resourceAliases = new Map();
  let savedTemplates = new Map();
  let overviewNodes = [];
  let overviewKind = '';
  let overviewStart = 0;
  let overviewMatches = 0;
  let facts = {coverage: []};
  let coverage = new Map();
  let selection = '';
  let inspection = null;
  let renderedInspection;
  let report = null;
  let simulation = null;
  let simulatedNodes = new Map();
  let simulatedEdges = new Map();
  const simulatedPaths = new Map();
  const simulatedEdgePaths = new Map();
  let recheck;
  const verifiedPaths = new Map();
  let trace = null;
  let highlights = new Set();
  let highlightedNodes = new Set();
  let impactPage = impactPageSize;
  let projection;
  let connectionView;
  let resourceLabels = new Map();
  let isResultHidden;
  let layout;
  let mode;
  let display = media.matches ? 'list' : 'diagram';
  let zoom;
  const viewport = createMapViewport(diagram, svg, plot, {moveNode, onScale: updateZoomControls});
  const diagnosticScope = idPrefix ? 'planner' : 'dependency_map';
  const diagnosticEvent = idPrefix ? 'planner' : 'map';
  const pdfScope = find('map-pdf-scope');
  const pdfPrivacy = find('map-pdf-privacy');
  const pdfDownload = find('map-download-pdf');
  pdfPrivacy.addEventListener('change', () => {
    pdfDownload.title = pdfPrivacy.value === 'shared' ? t('The PDF uses aliases and keeps the dependency structure.')
      : t('The PDF includes the names and paths shown in this view.');
  });
  const setPDFReady = bindWorkspacePDF(pdfDownload, find('map-pdf-status'), capturePDF, pdf.filename,
    outcome => detail?.event(`${diagnosticEvent}_pdf_${outcome}`));

  function publishDiagnostics() {
    if (!detail) return;
    const view = mode ?? display;
    const overviewOpen = view === 'overview';
    detail.map(diagnosticScope, {
      view, explicit: Boolean(mode), selectedKind: overviewOpen ? undefined : index.nodes.get(selection)?.kind,
      confidence: confidence.value, relation: relation.value, overviewKind,
      overviewSearchActive: Boolean(overviewSearch.value.trim()), overviewMatches,
      exclusionsActive: Boolean(isResultHidden),
      visibleComponents: overviewOpen ? overviewRows.children.length : projection?.nodes.size,
      visibleRelationships: overviewOpen ? 0 : connectionView?.edges.length,
      hiddenComponents: overviewOpen ? 0 : projection?.hiddenCount,
      movedCards: movedCards.size, inspectType: overviewOpen ? undefined : inspection?.type,
      traceActive: !overviewOpen && Boolean(activeTrace()),
      zoom: view === 'diagram' && !diagram.hidden ? zoom : undefined,
    });
  }

  function capturePDF() {
    const showingOverview = !overview.hidden;
    const shared = pdfPrivacy.value === 'shared';
    const full = !showingOverview && pdfScope.value === 'full';
    const privacy = createPDFPrivacy(index.nodes, {shared});
    const viewLabel = modeButtons.find(button => button.getAttribute('aria-pressed') === 'true')?.textContent;
    const selected = showingOverview ? undefined : index.nodes.get(selection);
    const summary = [
      {label: t('Snapshot'), value: privacy.captureState(facts.captureState)},
      {label: t('Report privacy'), value: shared ? t('Share-safe PDF') : t('Detailed PDF')},
      {label: t('Resource type'), value: selected && privacy.kind(selected.kind)},
    ];
    if (!shared) summary.push(
      {label: t('Captured at'), value: privacy.time(facts.capturedAt) || t('Capture time unavailable')},
      {label: t('Simulated action'), value: simulation?.label},
      ...pdf.facts(),
    );
    const sections = [];
    const metrics = [];
    const brief = pdf.brief?.({alias: privacy.alias, shared, report: showingOverview ? null : report, isHidden: isResultHidden});
    if (showingOverview) {
      summary.push(
        {label: t('Resource type'), value: overviewKind && privacy.kind(overviewKind)},
        {label: t('Search by name or type'), value: !shared && overviewSearch.value.trim()},
        {label: t('Displayed range'), value: overviewCount.textContent},
      );
      if (overviewRows.children.length) {
        metrics.push({label: t('Matching components'), value: number(overviewMatches), tone: 'info'},
          {label: t('Components shown'), value: number(overviewRows.children.length)});
      }
      sections.push({title: viewLabel, blocks: overviewPDF(privacy)});
    } else {
      summary.push(
        {label: t('Diagram scope'), value: full ? t('Full filtered map') : t('Current view')},
        {label: t('Confidence'), value: confidence.value && privacy.confidence(confidence.value)},
        {label: t('Relationship'), value: relation.value && privacy.relation(relation.value)},
      );
      metrics.push(...graphPDFMetrics());
      if (projection.hiddenCount) summary.push({label: t('Components hidden by filters'), value: number(projection.hiddenCount)});
      const {graph, nodes, connections} = reportGraph(privacy);
      const returns = new Map();
      let shownNodes = new Set(graph.nodes.map(node => node.id));
      let shownEdges = new Set(graph.edges.map(edge => edge.id));
      if (full) {
        for (const [i, page] of buildPDFGraph(graph).entries()) {
          const id = page.id || 'diagram';
          sections.push({id, title: page.title, figure: {diagram: page.diagram, note: page.note,
            legend: i === 0 ? diagramPDFLegend(page.diagram, graph) : []}});
          for (const key of [...(page.nodeIDs ?? []), ...(page.edgeIDs ?? [])]) {
            if (i > 0 && returns.get(key) === 'diagram-overview') returns.set(key, id);
            else if (!returns.has(key)) returns.set(key, id);
          }
        }
      } else if (!diagram.hidden) {
        const current = capturePDFViewport(svg, graph);
        if (current) {
          shownNodes = current.visibleNodeIDs;
          shownEdges = current.visibleEdgeIDs ?? new Set(graph.edges.filter(edge => shownNodes.has(edge.from)
            && shownNodes.has(edge.to)).map(edge => edge.id));
          sections.push({id: 'diagram', title: viewLabel, figure: {
            diagram: current,
            note: current.trimmed
              ? t('Current viewport at {zoom} zoom with empty margins trimmed.', {zoom: zoomStatus.textContent})
              : t('Current viewport at {zoom} zoom.', {zoom: zoomStatus.textContent}),
            legend: diagramPDFLegend(current, graph),
          }});
          for (const key of [...shownNodes, ...shownEdges]) returns.set(key, 'diagram');
        }
      }
      const relationships = connectionView.edges.filter(([key]) => shownEdges.has(connections.get(key).id));
      if (full || (!diagram.hidden && sections.some(section => section.figure))) {
        if (relationships.length) sections.push({
          title: full ? t('Relationships in the filtered map') : t('Relationships in the viewport'),
          blocks: [relationshipPDF(relationships, privacy, connections)],
        });
      } else {
        sections.push({title: t('List'), blocks: relationshipListPDF(privacy, connections)});
      }
      if (brief?.sections) sections.push(...brief.sections);
      if (!shared) sections.push(...pdfSections([{element: inspector}, {element: impactPanel}]));
      sections.push(...pdfEvidence(privacy, nodes, connections, shownNodes, shownEdges, returns));
    }
    if (!shared) sections.push(...pdfSections([...pdf.sections, {element: find('snapshot-comparison')}]));
    return {title: pdf.title, subject: selected && privacy.alias(selected.id), facts: summary.filter(item => item.value),
      metrics, brief, highlights: shared ? [] : pdf.highlights?.(), sections,
      filename: shared || full ? pdf.filename.replace(/\.pdf$/, `${full ? '-full-map' : ''}${shared ? '-share-safe' : ''}.pdf`) : pdf.filename};
  }

  function reportGraph(privacy) {
    const nodes = new Map();
    const connections = new Map();
    for (const [key, {node, layer}] of projection.nodes) {
      const ref = `N${nodes.size + 1}`;
      nodes.set(key, {id: ref, label: privacy.shared ? privacy.alias(key) : visibleResourceName(node),
        kind: privacy.kindCode(node.kind), kindLabel: privacy.shared ? privacy.kind(node.kind) : componentKindLabel(node),
        layer, state: simulatedNodes.get(key), stale: stale(nodeSources(node)), ref, target: `evidence-${ref}`,
        artwork: !privacy.shared && node.kind === 'container' ? containerArtwork(node) : undefined});
    }
    for (const [key, edge] of connectionView.edges) {
      const ref = `E${connections.size + 1}`;
      const confidence = confidenceOf(edge);
      connections.set(key, {id: ref, from: nodes.get(edge.from).id, to: nodes.get(edge.to).id,
        label: relationshipLabel(edge, privacy.relation), confidence, state: connectionState(key, edge),
        networkRole: edge.networkRole, networkRoles: edge.networkRoles,
        stale: stale(edgeSources(edge)), ref, target: `evidence-${ref}`});
    }
    return {nodes, connections, graph: {
      nodes: [...nodes.values()], edges: [...connections.values()], selected: nodes.get(selection)?.id,
      viewportNodeID: key => nodes.get(key)?.id, viewportEdgeID: key => connections.get(key)?.id,
    }};
  }

  function pdfEvidence(privacy, nodes, connections, shownNodes, shownEdges, returns) {
    const link = record => returns.has(record.id) ? {text: t('Back to diagram'), target: returns.get(record.id)} : '';
    const sections = [];
    const components = [];
    for (const [key, record] of nodes) {
      if (!shownNodes.has(record.id)) continue;
      const outcome = simulationStates[record.state]?.label;
      const sources = nodeSources(index.nodes.get(key));
      const labels = sources.map(source => {
        const observed = privacy.time(source.last_success_at ?? source.observed_at);
        const state = sourceStates.has(source.status) ? source.status : 'unknown';
        return [privacy.source(source.source), displayLabel(state), observed].filter(Boolean).join(' · ');
      });
      components.push([{anchor: record.target, text: `${record.ref} · ${record.label}`},
        [record.kindLabel, outcome, record.stale && t('Stale evidence')].filter(Boolean).join(' · '),
        labels.join(' / ') || t('Source unavailable'), link(record)]);
    }
    if (components.length) sections.push({title: t('Component evidence'), blocks: [{
      type: 'table', columns: [
        {label: t('Component'), weight: 2.5}, {label: t('Status'), weight: 1.25},
        {label: t('Source coverage'), weight: 2}, {label: t('Diagram')},
      ], rows: components,
    }]});
    const relationships = [];
    for (const [key, edge] of connectionView.edges) {
      const record = connections.get(key);
      if (!shownEdges.has(record.id)) continue;
      let first = true;
      for (const member of edge.members ?? [{key, edge}]) {
        const records = privacy.evidence(member.edge, facts.capturedAt);
        const identity = t('{from} → {to} · {relation} · {confidence}', {
          from: pdfEvidenceEndpoint(edge.from, nodes, privacy), to: pdfEvidenceEndpoint(edge.to, nodes, privacy),
          relation: relationshipLabel(member.edge, privacy.relation),
          confidence: privacy.confidence(confidenceOf(member.edge)),
        });
        const description = [record.ref, identity, simulationStates[simulatedEdges.get(member.key)]?.label,
          stale(edgeSources(member.edge)) && t('Stale evidence')].filter(Boolean).join(' · ');
        for (const item of records.length ? records : [null]) {
          relationships.push([first ? {anchor: record.target, text: description} : description,
            item ? [item.source, item.detail].filter(Boolean).join(' · ') : '', item?.timing ?? '', link(record)]);
          first = false;
        }
      }
    }
    if (relationships.length) sections.push({title: t('Relationship evidence'), blocks: [{
      type: 'table', columns: [
        {label: t('Relationship'), weight: 2.7}, {label: t('Evidence'), weight: 2.65},
        {label: privacy.shared ? t('Age at capture') : t('Observed at'), weight: 1.65}, {label: t('Diagram'), weight: 1.2},
      ], rows: relationships,
    }]});
    return sections;
  }

  function pdfEvidenceEndpoint(id, nodes, privacy) {
    const node = index.nodes.get(id);
    return !privacy.shared && node.kind === 'network' ? nodeName(node) : nodes.get(id).label;
  }

  function graphPDFMetrics() {
    if (simulation) {
      const affected = simulation.components.filter(item => ['affected', 'partial', 'unavailable'].includes(item.state)).length;
      const uncertain = simulation.components.filter(item => item.state === 'uncertain').length;
      const broken = connectionView.edges.filter(([key, edge]) => connectionState(key, edge) === 'broken').length;
      return [
        {label: t('Potentially affected components'), value: number(affected), tone: affected ? 'info' : 'neutral'},
        {label: t('Uncertain impact'), value: number(uncertain), tone: uncertain ? 'warning' : 'neutral'},
        {label: t('Broken relationships'), value: number(broken), tone: broken ? 'danger' : 'neutral'},
      ];
    }
    const observed = connectionView.edges.filter(([, edge]) => confidenceOf(edge) === 'observed').length;
    const inferred = connectionView.edges.filter(([, edge]) => confidenceOf(edge) === 'inferred').length;
    return [
      {label: t('Components in graph'), value: number(projection.nodes.size), tone: 'info'},
      {label: t('Observed relationships'), value: number(observed)},
      {label: t('Inferred relationships'), value: number(inferred), tone: inferred ? 'warning' : 'neutral'},
    ];
  }

  function diagramPDFLegend({visibleNodeIDs, visibleEdgeIDs}, {nodes, edges}) {
    const legend = [{label: t('Observed'), style: 'solid'}, {label: t('Inferred'), style: 'dashed'}];
    const shown = [...nodes.filter(node => !visibleNodeIDs || visibleNodeIDs.has(node.id)),
      ...edges.filter(edge => !visibleEdgeIDs || visibleEdgeIDs.has(edge.id))];
    const states = new Set(shown.map(record => record.state));
    for (const role of new Set(shown.map(record => record.networkRole).filter(Boolean))) legend.push(networkStyles[role]);
    if (states.has('broken')) legend.push({label: simulationStates.broken.label, style: 'broken', tone: 'danger'});
    if (states.has('uncertain')) legend.push({label: simulationStates.uncertain.label, style: 'warning', tone: 'warning'});
    if (states.has('partial')) legend.push({label: simulationStates.partial.label, style: 'solid', tone: 'danger'});
    if (states.has('keeps_access')) legend.push({label: simulationStates.keeps_access.label, style: 'check', tone: 'success'});
    if (states.has('affected')) legend.push({label: simulationStates.affected.label, style: 'solid', tone: 'info'});
    for (const state of ['removed', 'unavailable']) {
      if (states.has(state)) legend.push({label: simulationStates[state].label, style: 'unavailable'});
    }
    if (shown.some(record => record.stale)) {
      legend.push({label: t('Stale evidence'), style: 'dot', tone: 'warning'});
    }
    return legend;
  }

  function pdfResource(id, privacy) {
    const node = index.nodes.get(id);
    return {text: privacy.shared ? t('{name} · {kind}', {name: privacy.alias(id), kind: privacy.kind(node?.kind)}) : nodeName(node),
      mono: !privacy.shared && node?.kind === 'storage_path'};
  }

  function relationshipPDF(entries, privacy, connections) {
    const columns = [
      {label: t('Evidence'), weight: 0.85},
      {label: t('From'), weight: 2.5},
      {label: t('Relationship'), weight: 1.4},
      {label: t('To'), weight: 2.5},
      {label: t('Confidence'), weight: 1.3},
    ];
    if (simulation) columns.push({label: t('Simulation outcome'), weight: 1.5});
    const rows = entries.map(([key, edge]) => {
      const record = connections.get(key);
      const confidence = confidenceOf(edge);
      const isStale = stale(edgeSources(edge));
      const label = displayLabel(confidence);
      const possibleBacking = confidence === 'inferred' && edge.relation === 'hosted_on'
        && index.nodes.get(edge.from)?.attributes?.storage_resolution === 'virtual_share';
      const relation = [record.label, possibleBacking && t('Possible backing')].filter(Boolean).join(' · ');
      const row = [{text: record.ref, target: record.target}, pdfResource(edge.from, privacy), relation, pdfResource(edge.to, privacy), {
        text: isStale ? t('{label} · stale', {label}) : label,
        tone: isStale || confidence === 'inferred' ? 'warning' : 'neutral',
      }];
      if (simulation) {
        const state = record.state;
        row.push({
          text: simulationStates[state]?.label ?? '—',
          tone: state === 'broken' || state === 'partial' ? 'danger' : state === 'uncertain' ? 'warning' : 'neutral',
        });
      }
      return row;
    });
    return {type: 'table', columns, rows};
  }

  function relationshipListPDF(privacy, connections) {
    const groups = groupRelationships(connectionView, selection);
    const blocks = [];
    for (const [key, label] of [['prerequisites', t('Prerequisites')], ['dependents', t('Dependents')]]) {
      for (const [depth, scope] of [['direct', t('Direct')], ['indirect', t('Indirect')]]) {
        const entries = groups[key][depth];
        if (entries.length) blocks.push({type: 'heading', text: t('{label} · {scope}', {label, scope})},
          relationshipPDF(entries, privacy, connections));
      }
    }
    if (groups.other.length) blocks.push({type: 'heading', text: t('Other relationships')},
      relationshipPDF(groups.other, privacy, connections));
    return blocks.length ? blocks : [{type: 'paragraph', text: t('None shown')}];
  }

  function overviewPDF(privacy) {
    if (!overviewRows.children.length) return privacy.shared ? [{type: 'paragraph', text: t('No matching components')}]
      : pdfSectionBlocks(overviewEmpty);
    const columns = [
      {label: t('Resource'), weight: 3.5}, {label: t('Resource type'), weight: 1.7},
      {label: t('Prerequisites'), weight: 1.2}, {label: t('Dependents'), weight: 1.2},
    ];
    const rows = [...overviewRows.querySelectorAll('[data-overview-node]')].map(entry => {
      const node = index.nodes.get(entry.dataset.overviewNode);
      const status = !privacy.shared && node.kind === 'docker_template' ? dockerTemplateStatusLabel(node.attributes?.template_status) : undefined;
      const label = [privacy.shared ? privacy.alias(node.id) : visibleResourceName(node), status].filter(Boolean).join(' · ');
      const kind = privacy.shared ? privacy.kind(node.kind) : componentKindLabel(node);
      return [{text: label, mono: !privacy.shared && node.kind === 'storage_path'}, kind,
        ...[...entry.querySelectorAll('.map-overview-link-count strong')].map(count => count.textContent)];
    });
    return [{type: 'table', columns, rows}];
  }

  function edgeSources(edge) {
    const ids = new Set();
    for (const item of edge.evidence ?? []) {
      if (coverage.has(item.source)) ids.add(item.source);
      for (const source of evidenceSources.get(item.source) ?? []) ids.add(source);
    }
    return [...ids].map(id => coverage.get(id)).filter(Boolean);
  }

  function nodeSources(node) {
    const networkManager = node.attributes?.namespace || node.attributes?.manager;
    const sources = {
      container: ['docker', 'docker-dependencies'], docker_template: ['docker-templates'],
      network: networkManager === 'libvirt' ? ['libvirt', 'libvirt-dependencies']
        : networkManager === 'docker-template' ? ['docker-templates'] : ['docker', 'docker-dependencies'],
      vm: ['libvirt'], share: ['unraid-shares'], pool: ['unraid-storage'], disk: ['unraid-storage'],
      storage_path: ['storage-path-resolution'],
    };
    if (node.id === 'service:docker-engine') return [coverage.get('docker-engine')].filter(Boolean);
    const ids = Object.hasOwn(sources, node.kind) ? sources[node.kind] : [];
    return [...ids, ...(savedTemplates.has(node.id) ? ['docker-templates'] : [])].map(id => coverage.get(id)).filter(Boolean);
  }

  function stale(sources) {
    return facts.captureState === 'stale' || sources.some(source => source.stale === true);
  }

  function connectionKey(key) {
    return connectionView?.aliases.get(key) ?? key;
  }

  function connectionFor(key) {
    return connectionView?.byKey.get(connectionKey(key)) ?? edges.get(key);
  }

  function connectionKeys(key, edge) {
    return edge.members?.map(member => member.key) ?? [key];
  }

  function connectionSimulationKey(key, edge) {
    const keys = connectionKeys(key, edge);
    for (const state of statePriority) {
      const match = keys.find(candidate => simulatedEdges.get(candidate) === state);
      if (match) return match;
    }
    return keys.find(candidate => simulatedEdgePaths.has(candidate)) ?? key;
  }

  function connectionState(key, edge) {
    return simulatedEdges.get(connectionSimulationKey(key, edge));
  }

  function relationshipLabel(edge, relationLabel = kindLabel) {
    const roles = edge.networkRoles ?? networkLinkRoles(edge, index.nodes, liveNetworks);
    if (roles.length) return roles.map(value => networkStyles[value].label).join(' · ');
    if (edge.members?.length > 1) {
      return [...new Set(edge.members.map(({edge}) => relationshipLabel(edge, relationLabel)))].join(' · ');
    }
    const label = relationLabel(edge.relation);
    return edge.savedTemplateId ? [label, t('Saved Docker template')].join(' · ') : label;
  }

  function edgeName(edge) {
    return t('{from} → {to} · {relation} · {confidence}', {
      from: visibleResourceName(index.nodes.get(edge.from)), to: visibleResourceName(index.nodes.get(edge.to)),
      relation: relationshipLabel(edge), confidence: displayLabel(confidenceOf(edge)),
    });
  }

  function nodeName(node) {
    return resourceLabels.get(node.id) ?? t('{name} · {kind}', {name: componentName(node), kind: componentKindLabel(node)});
  }

  function visibleResourceName(node) {
    const name = componentName(node);
    const standardLabel = t('{name} · {kind}', {name, kind: componentKindLabel(node)});
    const label = resourceLabels.get(node.id);
    return label && label !== standardLabel ? label : name;
  }

  function containerArtwork(node) {
    if (containerIconURL && /^[A-Za-z0-9][A-Za-z0-9_.-]{0,245}$/.test(node.name)) return containerIconURL(node.name);
  }

  function controlsFor(type, key, control) {
    const id = `${type}:${key}`;
    if (!controls.has(id)) controls.set(id, []);
    controls.get(id).push(control);
  }

  function focusedMapControl() {
    const focused = document.activeElement;
    if (!focused || focused.closest('[hidden]')) return;
    const {nodeId, edgeKey, inspectorFocus, overviewKind, overviewNode, impactId} = focused.dataset;
    if (inspector.contains(focused)) return {surface: 'inspector', key: inspectorFocus};
    if (overview.contains(focused)) {
      if (overviewKind !== undefined) return {surface: 'overview', attribute: 'overviewKind', key: overviewKind};
      if (overviewNode !== undefined) return {surface: 'overview', attribute: 'overviewNode', key: overviewNode};
    }
    if (impactPanel.contains(focused) && impactId !== undefined) return {surface: 'impact', key: impactId};
    if (plot.contains(focused) || peerList.contains(focused) || relationshipList.contains(focused)) {
      const key = nodeId ? `node:${nodeId}` : `edge:${edgeKey}`;
      return {surface: 'topology', key};
    }
  }

  function restoreMapControl(focus) {
    if (!focus || document.activeElement !== document.body) return;
    const match = (container, selector, attribute) => [...container.querySelectorAll(selector)]
      .find(control => control.dataset[attribute] === focus.key);
    let candidates;
    switch (focus.surface) {
    case 'inspector':
      candidates = [match(evidence, '[data-inspector-focus]', 'inspectorFocus'), evidenceHeading];
      break;
    case 'overview':
      candidates = [match(overview, '[data-overview-kind], [data-overview-node]', focus.attribute), overviewSearch];
      break;
    case 'impact':
      candidates = [match(impactPanel, '[data-impact-id]', 'impactId'), controls.get(`node:${selection}`)?.[0]];
      break;
    default:
      candidates = [controls.get(focus.key)?.[0], controls.get(`node:${selection}`)?.[0]];
    }
    candidates.push(modeButtons.find(control => control.getAttribute('aria-pressed') === 'true'));
    candidates.find(control => control && !control.disabled && !control.closest('[hidden]'))?.focus({preventScroll: true});
  }

  function syncInspection() {
    const inspectedKey = inspection?.type === 'edge' ? connectionKey(inspection.key) : inspection?.key;
    for (const [key, matches] of controls) {
      const pressed = inspection && (key === `${inspection.type}:${inspectedKey}`
        || (!graphList.hidden && inspection.listRow && key === `edge:${connectionKey(inspection.listRow)}`));
      for (const match of matches) match.setAttribute('aria-pressed', String(Boolean(pressed)));
    }
  }

  function activeTrace() {
    if (inspection?.type === 'edge') {
      const {key} = inspection;
      const edge = connectionFor(key);
      return simulatedEdgePaths.get(key) ?? (edge && simulatedEdgePaths.get(connectionSimulationKey(key, edge))) ?? trace;
    }
    if (inspection?.type === 'node') return simulatedPaths.get(inspection.key) ?? trace;
    return trace;
  }

  function inspect(type, key, moveFocus = false, listRow) {
    const previousTrace = activeTrace();
    inspection = {type, key, listRow};
    if (simulation && previousTrace !== activeTrace()) renderTopology();
    else {
      syncInspection();
      renderEvidence();
    }
    detail?.event(`${diagnosticEvent}_evidence_selected`);
    publishDiagnostics();
    if (moveFocus) evidenceHeading.focus();
  }

  function focusComponent(id, restoreFocus) {
    if (mode === 'overview') {
      mode = display;
      setVisibility();
    }
    selectComponent(resourceAliases.get(id) ?? id, restoreFocus || display);
  }

  function drawEdge(key, edge, offset) {
    const isStale = stale(edgeSources(edge));
    const confidence = confidenceOf(edge);
    const state = connectionState(key, edge);
    const keys = connectionKeys(key, edge);
    const label = state ? [edgeName(edge), simulationStates[state].label].join(' · ') : edgeName(edge);
    const group = svgControl({
      class: 'map-edge', 'data-edge-from': edge.from, 'data-edge-to': edge.to, 'data-edge-relation': edge.relation,
      'data-edge-key': key, 'data-legend-key': edgeLegendKey({confidence, networkRole: edge.networkRole, state}),
      'data-confidence': confidence, 'data-stale': isStale, 'data-highlighted': keys.some(candidate => highlights.has(candidate)),
      'data-active-path': keys.some(candidate => projection.active.has(candidate)),
    }, isStale ? t('{label} · stale evidence', {label}) : label, () => inspect('edge', key, media.matches));
    if (edge.networkRole) group.dataset.networkRole = edge.networkRole;
    const hit = svgElement('path', {class: 'edge-hit', 'aria-hidden': true});
    const arrow = !state && edge.networkRole ? `network-${edge.networkRole}` : confidence;
    const line = svgElement('path', {class: 'edge-line', 'marker-start': `url(#${idPrefix}ig-${arrow}-arrow)`, 'aria-hidden': true});
    const tail = state === 'broken' ? svgElement('path', {class: 'edge-line edge-break-tail', 'aria-hidden': true}) : null;
    const marker = ['broken', 'uncertain', 'partial'].includes(state) ? simulationGlyph(state)
      : !state && edge.networkRole === 'unconfirmed' ? uncertainNetworkGlyph() : null;
    const badge = isStale && !marker ? svgElement('circle', {r: 4, class: 'map-stale-edge', 'aria-hidden': true}) : null;
    group.append(hit, line);
    if (state) group.dataset.simulationState = state;
    if (tail) group.append(tail);
    if (marker) group.append(marker);
    if (badge) group.append(badge);
    const update = () => {
      const geometry = connection(layout.positions.get(edge.from), layout.positions.get(edge.to), offset, Boolean(tail));
      hit.setAttribute('d', geometry.hitPath);
      line.setAttribute('d', geometry.path);
      tail?.setAttribute('d', geometry.tail);
      marker?.setAttribute('transform', `translate(${geometry.badgeX} ${geometry.badgeY})`);
      badge?.setAttribute('cx', geometry.badgeX);
      badge?.setAttribute('cy', geometry.badgeY);
    };
    for (const id of new Set([edge.from, edge.to])) {
      if (!diagramConnections.has(id)) diagramConnections.set(id, []);
      diagramConnections.get(id).push(update);
    }
    update();
    controlsFor('edge', key, group);
    return group;
  }

  function drawNode(id, node, label) {
    const position = layout.positions.get(id);
    const isStale = stale(nodeSources(node));
    const active = activeTrace()?.path?.includes(id) === true;
    const state = simulatedNodes.get(id);
    const title = state ? [nodeName(node), simulationStates[state].label].join(' · ') : nodeName(node);
    const group = svgControl({
      class: 'map-node', 'data-node-id': id, 'data-layer': position.layer, 'data-anchor': id === selection,
      'data-highlighted': highlightedNodes.has(id), 'data-active-path': active, 'data-stale': isStale, 'data-kind': node.kind,
    }, isStale ? t('{label} · stale evidence', {label: title}) : title, () => inspect('node', id, media.matches));
    group.append(svgElement('rect', {width: position.width, height: cardHeight, rx: 7, class: 'map-node-box', 'aria-hidden': true}));
    if (node.kind === 'container') {
      const fallback = svgElement('path', {
        class: 'map-node-icon-fallback', transform: 'translate(10 14)', d: containerOutline, 'aria-hidden': true,
      });
      group.append(fallback);
      const artwork = containerArtwork(node);
      if (artwork) {
        const icon = svgElement('image', {x: 10, y: 14, width: 21, height: 21, class: 'map-node-icon', 'aria-hidden': true});
        icon.addEventListener('load', () => fallback.setAttribute('visibility', 'hidden'), {once: true});
        icon.addEventListener('error', () => icon.remove(), {once: true});
        icon.setAttribute('href', artwork);
        group.append(icon);
      }
    } else {
      group.append(svgElement('circle', {cx: 12, cy: 13.5, r: 3, class: 'map-kind-dot', 'aria-hidden': true}));
    }
    label.kind.setAttribute('x', direction === 'rtl' ? position.width - labelRightPadding : label.kindX);
    group.append(label.kind);
    const name = svgElement('foreignObject', {
      x: label.x, y: labelTop, width: position.width - label.x - labelRightPadding,
      height: cardHeight - labelTop, overflow: 'visible', 'aria-hidden': true,
    });
    name.append(label.element);
    group.append(name);
    if (state) {
      group.dataset.simulationState = state;
      group.dataset.legendKey = `simulation:${state}`;
      const marker = simulationGlyph(state, 8);
      marker.setAttribute('transform', `translate(${position.width - 1} 1)`);
      group.append(marker);
    }
    controlsFor('node', id, group);
    diagramCards.set(id, group);
    positionCard(group, position);
    return group;
  }

  function positionCard(card, {x, y}) {
    card.setAttribute('transform', `translate(${x} ${y - cardHeight / 2})`);
  }

  function moveNode(id, dx, dy) {
    const position = layout?.positions.get(id);
    if (!position) return;
    position.x += dx;
    position.y += dy;
    const firstMove = !movedCards.has(id);
    movedCards.set(id, {x: position.x, y: position.y});
    positionCard(diagramCards.get(id), position);
    for (const update of diagramConnections.get(id) ?? []) update();
    if (firstMove) publishDiagnostics();
  }

  function diagramBounds() {
    const bounds = {left: layout.left, top: layout.top, right: layout.left + layout.width, bottom: layout.top + layout.height};
    for (const {x, y, width} of layout.positions.values()) {
      bounds.left = Math.min(bounds.left, x);
      bounds.right = Math.max(bounds.right, x + width);
      bounds.top = Math.min(bounds.top, y - cardHeight / 2);
      bounds.bottom = Math.max(bounds.bottom, y + cardHeight / 2);
    }
    return bounds;
  }

  function measureLabels(nodes) {
    const labels = new Map();
    if (!nodes.size) return labels;
    // Measure each unbroken label in one batch before positioning the cards.
    const probe = element('div', undefined, 'map-label-measure');
    probe.setAttribute('aria-hidden', 'true');
    const kindProbe = svgElement('svg', {});
    probe.append(kindProbe);
    for (const [id, {node}] of nodes) {
      const x = node.kind === 'container' ? 38 : 11;
      const kindX = node.kind === 'container' ? x : 21;
      // A legal filename can contain a line break. Keep its card on one line.
      const name = element('div', visibleResourceName(node).replaceAll('\n', '␊').replaceAll('\r', '␍'), 'map-node-name');
      name.dir = 'auto';
      const kindName = componentKindLabel(node);
      const kind = svgElement('text', {y: 17, class: 'map-node-kind', direction, 'aria-hidden': true},
        stale(nodeSources(node)) ? t('{kind} · stale', {kind: kindName}) : kindName);
      kindProbe.append(kind);
      labels.set(id, {x, kindX, element: name, kind});
      probe.append(name);
    }
    root.append(probe);
    for (const label of labels.values()) {
      const nameEnd = label.x + label.element.offsetWidth;
      const kindEnd = label.kindX + Math.ceil(label.kind.getComputedTextLength());
      label.cardWidth = Math.max(minCardWidth, Math.max(nameEnd, kindEnd) + labelRightPadding + 1);
    }
    probe.remove();
    return labels;
  }

  function drawDiagram() {
    const content = document.createDocumentFragment();
    const labels = measureLabels(projection.nodes);
    const widths = new Map([...labels].map(([id, label]) => [id, label.cardWidth]));
    layout = layoutMap(projection.nodes, slots, widths, {hub: connectionView.hub});
    for (const [id, position] of layout.positions) Object.assign(position, movedCards.get(id));
    const pairs = new Map();
    for (const pair of connectionView.edges) {
      const [, edge] = pair;
      const endpoints = JSON.stringify([edge.from, edge.to].sort());
      if (!pairs.has(endpoints)) pairs.set(endpoints, []);
      pairs.get(endpoints).push(pair);
    }
    for (const samePair of pairs.values()) {
      for (const [i, [key, edge]] of samePair.entries()) {
        content.append(drawEdge(key, edge, (i - (samePair.length - 1) / 2) * Math.min(8, 33 / samePair.length)));
      }
    }
    for (const [id, {node}] of projection.nodes) content.append(drawNode(id, node, labels.get(id)));
    plot.replaceChildren(content);
    plot.classList.toggle('map-links-muted', Boolean(activeTrace()?.hops?.length));
    if (layout.positions.size) viewport.setBounds(diagramBounds());
  }

  function listResource(node) {
    const resource = element('span', undefined, 'map-list-resource');
    resource.dataset.kind = node.kind;
    const name = element('bdi', visibleResourceName(node), 'map-list-name');
    resource.append(name, element('span', componentKindLabel(node), 'map-list-kind'));
    const status = node.kind === 'docker_template' ? dockerTemplateStatusLabel(node.attributes?.template_status) : undefined;
    if (status) resource.append(element('span', status, 'map-list-caption'));
    return resource;
  }

  function resourceArtwork(node, lazy = false) {
    const logo = element('span', undefined, 'map-list-artwork');
    logo.setAttribute('aria-hidden', 'true');
    const fallback = svgElement('svg', {viewBox: '0 0 20 20'});
    fallback.append(svgElement('path', {class: 'map-node-icon-fallback', d: containerOutline}));
    logo.append(fallback);
    const artwork = containerArtwork(node);
    if (artwork) {
      const image = element('img');
      image.alt = '';
      image.width = image.height = 32;
      if (lazy) image.loading = 'lazy';
      image.addEventListener('load', () => fallback.setAttribute('hidden', ''), {once: true});
      image.addEventListener('error', () => image.remove(), {once: true});
      image.src = artwork;
      logo.append(image);
    }
    return logo;
  }

  function listHeader(groups) {
    const node = index.nodes.get(selection);
    const header = element('div', undefined, 'map-list-header');
    const selected = button(undefined, () => inspect('node', node.id, compactList.matches, null), 'component-button map-list-anchor');
    Object.assign(selected.dataset, {nodeId: selection, anchor: 'true', layer: '0'});
    selected.setAttribute('aria-controls', inspector.id);
    controlsFor('node', selection, selected);
    if (node.kind === 'container') selected.append(resourceArtwork(node));
    const identity = element('span', undefined, 'map-list-identity');
    identity.append(element('span', t('Selected component'), 'map-list-caption'), listResource(node));
    if (stale(nodeSources(node))) identity.append(element('span', t('Stale evidence'), 'map-status map-status-stale'));
    const state = simulatedNodes.get(node.id);
    if (state) {
      selected.dataset.simulationState = state;
      identity.append(simulationBadge(state));
    }
    selected.append(identity);
    const counts = element('dl', undefined, 'map-list-counts');
    for (const [label, {direct, indirect}] of [[t('Prerequisites'), groups.prerequisites], [t('Dependents'), groups.dependents]]) {
      const metric = element('div');
      metric.append(element('dt', label), element('dd', [
        t('{label} ({count})', {label: t('Direct'), count: direct.length}),
        t('{label} ({count})', {label: t('Indirect'), count: indirect.length}),
      ].join(' · ')));
      counts.append(metric);
    }
    header.append(selected, counts);
    return header;
  }

  function listRelationship([key, edge], direct) {
    const isStale = stale(edgeSources(edge));
    const state = connectionState(key, edge);
    const keys = connectionKeys(key, edge);
    const label = state ? [edgeName(edge), simulationStates[state].label].join(' · ') : edgeName(edge);
    const confidence = confidenceOf(edge);
    const entry = button(undefined, () => inspect('edge', key, compactList.matches), 'component-button map-list-row');
    entry.setAttribute('aria-label', isStale ? t('{label} · stale', {label}) : label);
    entry.setAttribute('aria-controls', inspector.id);
    Object.assign(entry.dataset, {
      edgeKey: key, edgeFrom: edge.from, edgeTo: edge.to, edgeRelation: edge.relation, confidence,
      stale: String(isStale), highlighted: String(keys.some(candidate => highlights.has(candidate))),
      activePath: String(keys.some(candidate => projection.active.has(candidate))),
    });
    if (edge.networkRole) entry.dataset.networkRole = edge.networkRole;
    const from = index.nodes.get(edge.from);
    const to = index.nodes.get(edge.to);
    if (direct) entry.append(listResource(edge.from === selection ? to : from));
    else {
      const route = element('span', undefined, 'map-list-route');
      const arrow = element('span', direction === 'rtl' ? '←' : '→', 'map-list-arrow');
      arrow.setAttribute('aria-hidden', 'true');
      route.append(listResource(from), arrow, listResource(to));
      entry.append(route);
    }
    entry.append(element('span', relationshipLabel(edge), 'map-list-relation'));
    const status = element('span', undefined, 'map-list-confidence');
    status.append(element('span', displayLabel(confidence), `map-status confidence-${confidence}`));
    if (state) {
      entry.dataset.simulationState = state;
      status.append(simulationBadge(state));
    }
    if (confidence === 'inferred' && edge.relation === 'hosted_on' && from.kind === 'storage_path'
      && from.attributes?.storage_resolution === 'virtual_share') status.append(element('span', t('Possible backing'), 'map-list-caption'));
    if (isStale) status.append(element('span', t('Stale evidence'), 'map-status map-status-stale'));
    entry.append(status);
    controlsFor('edge', key, entry);
    const row = element('li');
    row.append(entry);
    return row;
  }

  function listRows(entries, depth, label) {
    const group = element('div', undefined, 'map-list-group');
    group.dataset.depth = depth;
    if (label) group.append(element('h4', t('{label} ({count})', {label, count: entries.length})));
    const list = element('ul', undefined, 'map-list-rows');
    list.setAttribute('role', 'list');
    for (const entry of entries) list.append(listRelationship(entry, depth === 'direct'));
    group.append(list);
    return group;
  }

  function renderList() {
    const groups = groupRelationships(connectionView, selection);
    peerList.replaceChildren(listHeader(groups));
    const relationships = document.createDocumentFragment();
    const columnLabels = () => {
      const labels = element('div', undefined, 'map-list-columns');
      labels.setAttribute('aria-hidden', 'true');
      for (const text of [t('Resource'), t('Relationship'), t('Confidence')]) labels.append(element('span', text));
      return labels;
    };
    for (const [key, label] of [['prerequisites', t('Prerequisites')], ['dependents', t('Dependents')]]) {
      const {direct, indirect} = groups[key];
      const section = element('section', undefined, 'map-list-section');
      section.dataset.direction = key;
      section.append(element('h3', label));
      if (direct.length || indirect.length) {
        section.append(columnLabels());
        if (direct.length) section.append(listRows(direct, 'direct', t('Direct')));
        if (indirect.length) section.append(listRows(indirect, 'indirect', t('Indirect')));
      } else section.append(element('p', t('None shown'), 'map-list-caption'));
      relationships.append(section);
    }
    if (groups.other.length) {
      const other = element('section', undefined, 'map-list-section');
      other.dataset.direction = 'other';
      other.append(element('h3', t('Other relationships')), columnLabels(), listRows(groups.other, 'other'));
      relationships.append(other);
    }
    relationshipList.replaceChildren(relationships);
  }

  function sourceDetails(parent, sources) {
    if (!sources.length) return;
    const list = element('ul', undefined, 'map-evidence-list');
    list.setAttribute('role', 'list');
    for (const source of sources) {
      const row = element('li');
      const state = sourceStates.has(source.status) ? source.status : 'unknown';
      const header = element('div', undefined, 'map-evidence-row-heading');
      const badge = element('span', displayLabel(state), 'map-status');
      badge.dataset.state = state;
      header.append(element('strong', coverageSourceLabel(source.source)), badge);
      if (source.stale) header.append(element('span', t('Stale evidence'), 'map-status map-status-stale'));
      row.append(header);
      const reason = coverageReasonLabel(source.reason);
      const detail = typeof source.detail === 'string' ? backendText(source.detail) : '';
      if (reason) row.append(element('p', reason));
      if (detail && detail !== reason) row.append(element('p', detail));
      const observedAt = dateText(source.last_success_at ?? source.observed_at);
      if (observedAt) row.append(element('small', t('Last observed {time}', {time: observedAt})));
      list.append(row);
    }
    parent.append(evidenceSection('coverage', t('Source coverage'), list));
  }

  function evidenceRecords(parent, records, limit) {
    if (!records.length) return;
    const list = element('ul', undefined, 'map-evidence-list');
    list.setAttribute('role', 'list');
    for (const {item, context} of records.slice(0, limit)) {
      const row = element('li');
      const source = element('strong', item.source ? evidenceSourceLabel(item.source) : t('Source unavailable'));
      const detail = element('p', item.detail ? backendText(item.detail) : t('No evidence detail was recorded.'));
      source.dir = detail.dir = 'auto';
      if (context) {
        const label = element('span', context, 'map-evidence-context');
        label.dir = 'auto';
        row.append(label);
      }
      row.append(source, detail, element('small', dateText(item.observed_at) || t('Observation time unavailable')));
      list.append(row);
    }
    const section = evidenceSection('records', t('Recorded evidence'), list);
    if (records.length > limit) {
      section.append(element('p', p('{count} additional evidence record.', '{count} additional evidence records.', records.length - limit), 'map-evidence-note'));
    }
    parent.append(section);
  }

  function relationshipEvidenceRecords(key, edge, peer) {
    return (edge.members ?? [{key, edge}]).flatMap(member => {
      const context = edge.members || peer ? [relationshipLabel(member.edge), peer && visibleResourceName(peer),
        edge.members && displayLabel(confidenceOf(member.edge)), simulationStates[simulatedEdges.get(member.key)]?.label,
      ].filter(Boolean).join(' · ') : undefined;
      return (member.edge.evidence ?? []).map(item => ({item, context}));
    });
  }

  function renderEdgeEvidence(key, edge) {
    const content = document.createDocumentFragment();
    const confidence = confidenceOf(edge);
    const sources = edgeSources(edge);
    const badges = [element('span', displayLabel(confidence), `confidence confidence-${confidence}`)];
    if (stale(sources)) badges.push(element('span', t('Stale evidence'), 'map-status map-status-stale'));
    const simulationKey = simulatedEdgePaths.has(key) ? key : connectionSimulationKey(key, edge);
    const state = simulatedEdges.get(simulationKey);
    if (state) badges.push(simulationBadge(state));
    content.append(evidenceIdentity(relationshipLabel(edge), null, badges));
    if (state && state !== 'partial') {
      const description = state === 'broken' ? t('The selected action interrupts this connection in the preview.')
        : state === 'uncertain' ? t('The captured evidence leaves the outcome of this connection uncertain.')
          : t('This connection carries a dependency on the simulated change.');
      content.append(evidenceSection('simulation', simulation.label, element('p', description, 'map-evidence-note')));
    }
    const backing = edge.relation === 'hosted_on' && (state === 'partial' || edge.to === selection) && verifiedPaths.get(edge.from);
    const consumption = state === 'partial' && verifiedPaths.get(edge.to);
    if (backing || consumption) {
      const proof = backing || consumption;
      content.append(fileVerificationSection(proof, nodeName(index.nodes.get(proof.path_id)), Boolean(simulation?.timeline)));
    }
    appendSimulationEvidence(content, simulatedEdgePaths.get(simulationKey), [edge.from, edge.to]);
    const endpoints = element('dl', undefined, 'map-evidence-endpoints map-inspector-actions');
    for (const [label, id] of [[t('From'), edge.from], [t('To'), edge.to]]) {
      const row = element('div');
      const value = element('dd');
      const control = button(nodeName(index.nodes.get(id)), () => inspect('node', id, true, key), 'component-button');
      control.dataset.inspectorFocus = JSON.stringify(['endpoint', label, id]);
      control.dir = 'auto';
      value.append(control);
      row.append(element('dt', label), value);
      endpoints.append(row);
    }
    content.append(evidenceSection('endpoints', t('Connection'), endpoints));
    const records = relationshipEvidenceRecords(key, edge);
    evidenceRecords(content, records, edge.networkRoles || edge.members?.length > 1 ? records.length : 12);
    sourceDetails(content, sources);
    return content;
  }

  function evidenceLinks(parent, title, section, links, side) {
    if (!links.length) return;
    const entries = [...links].sort(([, a], [, b]) => compareNodes(index.nodes.get(a[side]), index.nodes.get(b[side]))
      || a.relation.localeCompare(b.relation));
    const list = element('ul', undefined, 'map-evidence-links');
    list.setAttribute('role', 'list');
    for (const [key, edge] of entries) {
      const peer = index.nodes.get(edge[side]);
      const confidence = confidenceOf(edge);
      const row = element('li');
      const control = button(undefined, () => inspect('edge', key, true), 'component-button map-evidence-link');
      control.dataset.inspectorFocus = JSON.stringify(['edge', key]);
      control.dataset.evidencePeer = peer.id;
      control.dataset.evidenceRelation = edge.relation;
      control.setAttribute('aria-label', edgeName(edge));
      const name = element('strong', visibleResourceName(peer));
      name.dir = 'auto';
      const meta = element('span', undefined, 'map-evidence-link-meta');
      meta.append(element('span', relationshipLabel(edge)),
        element('span', displayLabel(confidence), `confidence confidence-${confidence}`));
      control.append(name, meta);
      row.append(control);
      list.append(row);
    }
    parent.append(evidenceSection(section, t('{label} ({count})', {label: title, count: links.length}), list));
  }

  function appendFileEvidence(content, id) {
    const direct = verifiedPaths.get(id);
    if (direct) content.append(fileVerificationSection(direct, undefined, Boolean(simulation?.timeline)));
    const listed = new Set();
    for (const edge of index.connected.get(id) ?? []) {
      if (edge.from !== id || listed.has(edge.to) || simulatedEdges.get(edgeKey(edge)) !== 'partial') continue;
      const verification = verifiedPaths.get(edge.to);
      if (verification) {
        listed.add(edge.to);
        content.append(fileVerificationSection(verification, nodeName(index.nodes.get(edge.to)), Boolean(simulation?.timeline)));
      }
    }
  }

  function renderRecheckStatus(focus) {
    renderEvidence();
    restoreMapControl(focus);
  }

  function recheckControl(id) {
    const control = button(t('Recheck file placement'), async () => {
      if (recheck?.pending || !recheckEvidence || !simulation?.snapshot_id) return;
      const focus = focusedMapControl();
      const snapshot = simulation.snapshot_id;
      const request = {id, snapshot, pending: true, message: t('Checking file placement…')};
      recheck = request;
      renderRecheckStatus(focus);
      try {
        request.message = await recheckEvidence(id, snapshot);
      } catch {
        request.message = t('Could not recheck this path. The plan still uses the previous evidence.');
      }
      request.pending = false;
      renderRecheckStatus(focusedMapControl());
    });
    control.dataset.inspectorFocus = JSON.stringify(['recheck', id]);
    if (recheck?.pending) control.setAttribute('aria-disabled', 'true');
    return control;
  }

  function appendSimulationEvidence(content, explanation, ids) {
    if (!simulation) return;
    const hops = Array.isArray(explanation?.hops) ? explanation.hops : [];
    if (explanation) {
      const cause = index.nodes.get(explanation.target_id);
      const section = evidenceSection('simulation-outcome', t('Simulation outcome'));
      if (cause) section.append(evidenceFacts([[t('Source of impact'), nodeName(cause)]]));
      const reason = simulationReasons.get(explanation.reason);
      if (reason) section.append(element('p', reason));
      const steps = element('ol', undefined, 'map-path-steps');
      for (const hop of hops) {
        const key = edgeKey(hop);
        const edge = edges.get(key);
        if (!edge) continue;
        const item = element('li');
        const control = button(edgeName(edge), () => inspect('edge', key, true), 'component-button');
        control.dataset.inspectorFocus = JSON.stringify(['simulation-path', key]);
        item.append(control);
        steps.append(item);
      }
      if (steps.childElementCount) section.append(steps);
      if (explanation.path_truncated) section.append(element('p', t('… The report abbreviated this path. Only recorded links are shown.'), 'map-evidence-note'));
      if (index.nodes.get(explanation.id)?.kind === 'container' && ['affected', 'partial', 'uncertain'].includes(simulatedNodes.get(explanation.id))) {
        section.append(element('p', t('Application health and behavior remain unverified.'), 'map-evidence-note'));
      }
      if (section.childElementCount > 1) content.append(section);
    }
    if (!recheckEvidence || !simulation.snapshot_id) return;
    const candidates = new Set([...ids, ...(explanation?.path ?? [])]);
    const paths = [...candidates].filter(id => {
      const node = index.nodes.get(id);
      return node?.kind === 'storage_path' && node.attributes?.storage_resolution === 'virtual_share' && node.name?.startsWith('/mnt/user/');
    });
    if (paths.length === 0) return;
    const actions = element('div', undefined, 'map-inspector-actions');
    for (const id of paths) {
      const row = element('div', undefined, 'map-path-recheck');
      if (paths.length > 1 || !ids.includes(id)) row.append(element('span', nodeName(index.nodes.get(id))));
      row.append(recheckControl(id));
      actions.append(row);
    }
    content.append(evidenceSection('placement-recheck', t('File placement'), actions));
  }

  function renderNodeEvidence(node) {
    const content = document.createDocumentFragment();
    const connected = index.connected.get(node.id) ?? [];
    const related = connectionView.edges.filter(([, edge]) => edge.from === node.id || edge.to === node.id);
    const prerequisites = related.filter(([, edge]) => edge.from === node.id);
    const dependents = related.filter(([, edge]) => edge.to === node.id);
    const sources = [...new Map([...nodeSources(node), ...related.flatMap(([, edge]) => edgeSources(edge))]
      .map(source => [source.source, source])).values()];
    const storageStale = facts.storageEvidenceStale === true || facts.storageChanging === true
      || simulation?.storage_changing === true || coverage.get('storage-path-resolution')?.stale === true;
    const {badges, fields, notes} = componentEvidenceFacts(node, connected, storageStale);
    const tags = badges.map(label => element('span', label, 'map-status'));
    if (stale(sources)) tags.push(element('span', t('Stale evidence'), 'map-status map-status-stale'));
    const state = simulatedNodes.get(node.id);
    if (state) tags.push(simulationBadge(state));
    content.append(evidenceIdentity(visibleResourceName(node), node.kind, tags, componentKindLabel(node)));
    appendFileEvidence(content, node.id);
    appendSimulationEvidence(content, simulatedPaths.get(node.id), [node.id]);
    const actions = element('div', undefined, 'map-inspector-actions');
    if (node.kind === 'container' || node.kind === 'docker_template') {
      const relatedKind = node.kind === 'container' ? 'docker_template' : 'container';
      const matches = overviewNodes.filter(item => item.kind === relatedKind && item.name === node.name);
      const template = node.kind === 'docker_template' ? node : matches[0];
      if (matches.length === 1 && canFocusComponent(matches[0]) && isComparableDockerTemplate(template.attributes?.template_status)) {
        const label = node.kind === 'container' ? t('View saved template') : t('View installed container');
        const control = button(label, () => focusComponent(matches[0].id), 'component-button');
        control.dataset.focusTarget = matches[0].id;
        control.dataset.inspectorFocus = JSON.stringify(['template', matches[0].id]);
        actions.append(control);
      }
    }
    if (node.id !== selection && canFocusComponent(node)) {
      const focus = button(focusLabel, () => focusComponent(node.id));
      focus.dataset.focusTarget = node.id;
      focus.dataset.inspectorFocus = JSON.stringify(['focus', node.id]);
      actions.append(focus);
    }
    if (actions.children.length) content.append(actions);
    const details = evidenceFacts(fields);
    if (details.children.length || notes.length) {
      const section = evidenceSection('details', t('Component details'));
      if (details.children.length) section.append(details);
      for (const text of notes) section.append(element('p', text, 'map-evidence-note'));
      content.append(section);
    }
    const template = savedTemplates.get(node.id);
    if (template) {
      const {badges, fields} = componentEvidenceFacts(template);
      content.append(evidenceSection('saved-template', t('Saved Docker template'),
        ...badges.map(label => element('span', label, 'map-status')), evidenceFacts(fields)));
    }
    evidenceLinks(content, t('Prerequisites'), 'prerequisites', prerequisites, 'to');
    evidenceLinks(content, t('Dependents'), 'dependents', dependents, 'from');
    const allDirect = new Map(connected.map(edge => [edgeKey(edge), edge]));
    const omitted = groupConnections(allDirect, index.nodes, liveNetworks).edges.length - related.length;
    if (omitted > 0) {
      content.append(element('p', p('{count} direct relationship outside this view.', '{count} direct relationships outside this view.', omitted), 'map-evidence-note'));
    }
    const records = [...prerequisites, ...dependents].flatMap(([key, edge]) => {
      const peer = index.nodes.get(edge.from === node.id ? edge.to : edge.from);
      return relationshipEvidenceRecords(key, edge, peer);
    });
    evidenceRecords(content, records, 4);
    sourceDetails(content, sources);
    return content;
  }

  function renderImpactEvidence(impact) {
    const content = document.createDocumentFragment();
    const affected = index.nodes.get(impact.id);
    const name = componentName(impact) ?? componentName(affected) ?? t('Affected component');
    const confidence = confidenceOf({confidence: impact.classification});
    const badges = [element('span', pathLabels[confidence], `confidence confidence-${confidence}`)];
    const state = simulatedNodes.get(impact.id);
    if (state) badges.push(simulationBadge(state));
    content.append(evidenceIdentity(name, affected?.kind, badges));
    appendFileEvidence(content, impact.id);
    if (simulation && simulatedPaths.has(impact.id)) {
      appendSimulationEvidence(content, simulatedPaths.get(impact.id), [impact.id]);
      return content;
    }
    if (impact.mechanism || impact.assumption) {
      const details = evidenceSection('assessment', t('Potential impact'));
      if (impact.mechanism) details.append(element('p', kindLabel(impact.mechanism)));
      if (impact.assumption) details.append(element('p', backendText(impact.assumption)));
      content.append(details);
    }
    const steps = element('ol', undefined, 'map-path-steps');
    const hops = Array.isArray(impact.hops) ? impact.hops : [];
    let recorded = 0;
    for (const hop of hops) {
      if (!hop) continue;
      const key = edgeKey(hop);
      const edge = edges.get(key);
      if (!edge) continue;
      recorded += 1;
      if (projection.hidden.has(edge.from) || projection.hidden.has(edge.to)) continue;
      const step = element('li');
      const control = button(edgeName(edge), () => inspect('edge', key, true), 'component-button');
      control.dataset.inspectorFocus = JSON.stringify(['hop', key]);
      step.append(control);
      steps.append(step);
    }
    const path = evidenceSection('path', t('Dependency path'));
    if (steps.childElementCount) path.append(steps);
    if (impact.path_truncated === true) path.append(element('p', t('… The report abbreviated this path. Only recorded links are shown.'), 'map-evidence-note'));
    if (!recorded) path.append(element('p', t('Link-by-link evidence is unavailable for this path.'), 'map-evidence-note'));
    else if (projection.active.size < recorded) path.append(element('p', t('The diagram filters hide some of these links.'), 'map-evidence-note'));
    content.append(path);
    return content;
  }

  function placeInspector() {
    let host = topology;
    if (!graphList.hidden && compactList.matches) {
      // Keep the same inspector with the activated row, including when inspecting either endpoint.
      const key = inspection?.type === 'edge' ? inspection.key : inspection?.listRow;
      const [row] = controls.get(`edge:${connectionKey(key)}`) ?? [];
      if (row) host = row.parentElement;
      else if (inspection?.listRow === null) host = peerList;
    }
    if (inspector.parentElement !== host) {
      const focused = inspector.contains(document.activeElement) ? document.activeElement : null;
      host.append(inspector);
      focused?.focus({preventScroll: true});
    }
  }

  function renderEvidence() {
    placeInspector();
    const node = inspection?.type === 'node' ? index.nodes.get(inspection.key) : null;
    const edge = inspection?.type === 'edge' ? connectionFor(inspection.key) : null;
    const inspectionChanged = renderedInspection?.type !== inspection?.type || renderedInspection?.key !== inspection?.key;
    evidence.replaceChildren(node ? renderNodeEvidence(node) : edge ? renderEdgeEvidence(inspection.key, edge)
      : inspection?.type === 'impact' && trace ? renderImpactEvidence(trace) : element('p', t('Select a component or a relationship.'), 'map-evidence-note'));
    if (recheck?.message && (node?.id === recheck.id || edge?.from === recheck.id
      || edge?.to === recheck.id || activeTrace()?.path?.includes(recheck.id))) {
      const notice = element('p', recheck.message, 'map-evidence-note');
      notice.setAttribute('role', 'status');
      evidence.prepend(notice);
    }
    if (inspectionChanged) inspector.scrollTop = 0;
    renderedInspection = inspection;
  }

  function renderImpacts() {
    const impacts = simulation ? simulationImpacts() : Array.isArray(report?.impacts) ? report.impacts : [];
    const shown = impacts.filter(impact => !isResultHidden?.(impact.kind, impact.classification));
    impactPanel.hidden = !report;
    impactPanel.replaceChildren();
    if (!report) return;
    const actions = element('div', undefined, 'map-impact-buttons');
    for (const impact of shown.slice(0, impactPage)) {
      if (!index.nodes.has(impact.id)) continue;
      const control = button(componentName(index.nodes.get(impact.id)), () => focusImpact(impact.id), 'component-button');
      control.dir = 'auto';
      control.dataset.impactId = impact.id;
      const state = simulatedNodes.get(impact.id);
      if (state) control.append(simulationBadge(state));
      control.setAttribute('aria-pressed', String(trace?.id === impact.id));
      actions.append(control);
    }
    if (shown.length > impactPage) actions.append(button(t('Show more affected components'), () => {
      const firstNew = shown[impactPage]?.id;
      impactPage += impactPageSize;
      renderImpacts();
      [...impactPanel.querySelectorAll('[data-impact-id]')].find(item => item.dataset.impactId === firstNew)?.focus();
    }));
    if (trace) actions.append(button(t('Clear path highlight'), () => {
      const id = trace.id;
      trace = null;
      inspection = {type: 'node', key: selection};
      renderTopology();
      [...impactPanel.querySelectorAll('[data-impact-id]')].find(item => item.dataset.impactId === id)?.focus();
    }));
    const count = Number.isSafeInteger(report.observed_count) && Number.isSafeInteger(report.inferred_count) ? report.observed_count + report.inferred_count : impacts.length;
    impactPanel.append(element('h3', simulation ? t('Affected components') : t('Change impact · {count} potentially affected', {count: number(count)})), actions);
    const hidden = impacts.length - shown.length;
    if (hidden) impactPanel.append(element('p', p('{count} component hidden by filters', '{count} components hidden by filters', hidden)));
    if (report.coverage_state) impactPanel.append(element('p', coverageStateLabel(report.coverage_state)));
    if (report.details_limited === true) impactPanel.append(element('p', t('The report includes a limited number of detailed paths.')));
  }

  function renderOverviewTypes() {
    const counts = new Map();
    for (const node of overviewNodes) counts.set(node.kind, (counts.get(node.kind) ?? 0) + 1);
    overviewTypes.replaceChildren();
    if (!counts.has(overviewKind)) overviewKind = '';
    overviewSearch.disabled = !overviewNodes.length;
    if (!overviewNodes.length) return;
    const kinds = ['', ...new Set([...kindGroups.keys(), ...counts.keys()])];
    for (const kind of kinds) {
      if (kind && !counts.has(kind)) continue;
      const label = kind ? kindGroups.get(kind) ?? kindLabel(kind) : t('All types');
      const total = kind ? counts.get(kind) : overviewNodes.length;
      const tile = button(undefined, () => {
        overviewKind = kind;
        overviewStart = 0;
        for (const filter of overviewTypes.children) filter.setAttribute('aria-pressed', String(filter === tile));
        renderOverviewRows();
      }, 'component-button map-overview-type');
      tile.dataset.overviewKind = kind;
      tile.dataset.kind = kind;
      tile.setAttribute('aria-pressed', String(kind === overviewKind));
      tile.setAttribute('aria-controls', overviewResults.id);
      tile.append(element('span', label), element('strong', number(total)));
      overviewTypes.append(tile);
    }
  }

  function overviewRow(node) {
    const prerequisites = new Set();
    const dependents = new Set();
    for (const edge of index.connected.get(node.id) ?? []) {
      if (edge.from === node.id) prerequisites.add(edge.to);
      else dependents.add(edge.from);
    }
    const entry = button(undefined, () => focusComponent(node.id), 'component-button map-overview-row');
    entry.dataset.overviewNode = node.id;
    const identity = element('span', undefined, 'map-overview-identity');
    if (node.kind === 'container') identity.append(resourceArtwork(node, true));
    identity.append(listResource(node));
    entry.append(identity);
    const accessible = [nodeName(node)];
    const status = node.kind === 'docker_template' ? dockerTemplateStatusLabel(node.attributes?.template_status) : undefined;
    if (status) accessible.push(status);
    for (const [label, count] of [[t('Prerequisites'), prerequisites.size], [t('Dependents'), dependents.size]]) {
      const metric = element('span', undefined, 'map-overview-link-count');
      metric.append(element('span', label), element('strong', number(count)));
      entry.append(metric);
      accessible.push(t('{label} ({count})', {label, count}));
    }
    entry.setAttribute('aria-label', accessible.join(' · '));
    const row = element('li');
    row.append(entry);
    return row;
  }

  function renderOverviewRows() {
    const matches = filterNodes(overviewNodes, overviewSearch.value, overviewKind, resourceLabels);
    overviewMatches = matches.length;
    const end = Math.min(overviewStart + overviewPageSize, matches.length);
    overviewRows.replaceChildren(...matches.slice(overviewStart, end).map(overviewRow));
    overviewResults.hidden = !matches.length;
    overviewEmpty.hidden = matches.length > 0;
    overviewEmpty.textContent = overviewNodes.length ? t('No matching components') : t('No captured resources are available.');
    const paginate = matches.length > overviewPageSize;
    overviewPages.hidden = !paginate;
    overviewPrevious.disabled = overviewStart === 0;
    overviewNext.disabled = end >= matches.length;
    overviewCount.textContent = paginate
      ? t('{start}–{limit} of {total}', {start: overviewStart + 1, limit: end, total: matches.length})
      : p('{count} component', '{count} components', matches.length);
    publishDiagnostics();
  }

  function changeOverviewPage(step) {
    overviewStart += step * overviewPageSize;
    renderOverviewRows();
    overviewRows.querySelector('button')?.focus();
  }

  function setVisibility() {
    const view = mode ?? display;
    const hasSelection = index.nodes.has(selection);
    const openingOverview = overview.hidden && view === 'overview';
    topology.hidden = view === 'overview';
    topology.dataset.view = view;
    overview.hidden = view !== 'overview';
    diagram.hidden = !hasSelection || view !== 'diagram';
    svg.toggleAttribute('hidden', diagram.hidden);
    graphList.hidden = !hasSelection || view !== 'list';
    find('graph-empty').hidden = hasSelection;
    find('map-zoom').hidden = !hasSelection || view !== 'diagram';
    pdfScope.disabled = view === 'overview';
    for (const button of modeButtons) button.setAttribute('aria-pressed', String(button.dataset.mapMode === view));
    setPDFReady(view === 'overview' ? overviewNodes.length > 0 : hasSelection);
    if (openingOverview) renderOverviewRows();
  }


  function updateZoomControls(scale, minimumScale) {
    zoom = scale;
    zoomStatus.textContent = number(scale, scale >= 0.01
      ? {style: 'percent', maximumFractionDigits: 0}
      : {style: 'percent', maximumSignificantDigits: 2});
    zoomOut.disabled = !selection || scale <= minimumScale;
    zoomIn.disabled = !selection || scale >= maxMapScale;
    publishDiagnostics();
  }

  function renderTopology({reflow = false, filterChanged = false} = {}) {
    const focused = focusedMapControl();
    viewport.cancelDrag();
    setVisibility();
    const filter = {confidence: confidence.value, relation: relation.value};
    const previousNodes = projection?.nodes;
    const previousHub = connectionView?.hub;
    const simulationScope = simulation?.timeline && {
      targets: [...simulatedNodes].filter(([, state]) => state === 'unavailable' || state === 'removed').map(([id]) => id),
      relationships: simulatedEdges,
    };
    function buildProjection() {
      projection = projectMap(index, edges, selection, filter, activeTrace(), highlights, isResultHidden, simulationScope);
      connectionView = {...groupConnections(projection.edges, index.nodes, liveNetworks), reachable: projection.reachable};
    }
    buildProjection();
    if (filterChanged && inspection?.type === 'edge' && !connectionView.byKey.has(connectionKey(inspection.key))) {
      const previousTrace = activeTrace();
      inspection = selection ? {type: 'node', key: selection} : null;
      if (previousTrace !== activeTrace()) buildProjection();
    }
    connectionView.hub = isDirectHub(projection.nodes, connectionView.byKey.values(), selection);
    const layoutChanged = reflow && previousNodes && (previousHub !== connectionView.hub || previousNodes.size !== projection.nodes.size
      || [...projection.nodes].some(([id, {layer}]) => previousNodes.get(id)?.layer !== layer));
    if (layoutChanged) {
      slots.clear();
      viewport.reset();
    }
    controls.clear();
    diagramCards.clear();
    diagramConnections.clear();
    if (diagram.hidden) {
      layout = undefined;
      plot.replaceChildren();
    } else drawDiagram();
    if (graphList.hidden) {
      peerList.replaceChildren();
      relationshipList.replaceChildren();
    } else renderList();
    const visibleCount = projection.nodes.size;
    const scope = selection ? t('{components} · {relationships}', {
      components: p('{count} component', '{count} components', visibleCount),
      relationships: p('{count} relationship', '{count} relationships', connectionView.edges.length),
    }) : t('Choose a component to explore');
    const hidden = projection.hiddenCount;
    find('graph-scope').textContent = hidden
      ? [scope, p('{count} component hidden by filters', '{count} components hidden by filters', hidden)].join(' · ') : scope;
    legend.update();
    find('map-fit').disabled = !visibleCount;
    confidence.disabled = !visibleCount;
    relation.disabled = !visibleCount;
    if (inspection?.type === 'node' && !projection.nodes.has(inspection.key)) inspection = selection ? {type: 'node', key: selection} : null;
    if (inspection?.type === 'edge') {
      const edge = connectionFor(inspection.key);
      if (!edge || projection.hidden.has(edge.from) || projection.hidden.has(edge.to)) {
        inspection = selection ? {type: 'node', key: selection} : null;
      }
    }
    const listRow = inspection?.type === 'edge' ? inspection.key : inspection?.listRow;
    if (!graphList.hidden && listRow && !controls.has(`edge:${connectionKey(listRow)}`)) inspection = {type: 'node', key: selection};
    syncInspection();
    renderEvidence();
    renderImpacts();
    restoreMapControl(focused);
    publishDiagnostics();
  }

  function updateCoverage() {
    coverage = new Map((facts.coverage ?? []).map(source => [source.source, source]));
    if (Array.isArray(report?.coverage)) {
      for (const source of report.coverage) {
        if (typeof source?.source !== 'string') continue;
        const stale = coverage.get(source.source)?.stale === true;
        coverage.set(source.source, stale ? {...source, stale} : source);
      }
    }
    if (simulation?.storage_changing || facts.storageChanging) {
      for (const key of ['storage-path-resolution', 'unraid-storage']) {
        const source = coverage.get(key);
        if (source) coverage.set(key, {...source, stale: true});
      }
    }
  }

  function setFacts(nextFacts) {
    facts = nextFacts;
    updateCoverage();
    if (!overview.hidden) renderOverviewRows();
    renderTopology();
  }

  function setSnapshot(graph, nextIndex, snapshotFacts) {
    clearSimulation();
    const displayed = displayGraph(graph);
    index = displayed.graph === graph ? nextIndex : indexGraph(displayed.graph);
    resourceAliases = displayed.aliases;
    savedTemplates = displayed.savedTemplates;
    resourceLabels = componentOptionLabels(displayed.graph.nodes);
    facts = snapshotFacts;
    edges = exactEdgeIndex(displayed.graph, index);
    liveNetworks = liveNetworkIDs(edges.values(), index.nodes);
    overviewNodes = [...displayed.graph.nodes].sort(compareNodes);
    overviewStart = 0;
    const capturedAt = graph.origin !== 'unavailable' && dateText(snapshotFacts.capturedAt);
    overviewCapture.textContent = capturedAt ? t('Captured {time}', {time: capturedAt}) : t('Capture time unavailable');
    const focusedOverview = overview.contains(document.activeElement) ? focusedMapControl() : undefined;
    renderOverviewTypes();
    if (!overview.hidden) renderOverviewRows();
    else overviewRows.replaceChildren();
    restoreMapControl(focusedOverview);
    const previous = relation.value;
    const types = new Set([...edges.values()].map(edge => edge.relation));
    const options = [...types].map(type => new Option(kindLabel(type), type));
    options.sort((a, b) => a.text.localeCompare(b.text, locale));
    relation.replaceChildren(new Option(t('All'), ''), ...options);
    relation.value = types.has(previous) ? previous : '';
    slots.clear();
    for (const id of movedCards.keys()) {
      if (!index.nodes.has(id)) movedCards.delete(id);
    }
    setReport(null);
  }

  function setSelection(id, restoreFocus) {
    const canonical = resourceAliases.get(id) ?? id;
    const next = index.nodes.has(canonical) ? canonical : '';
    if (next !== selection) {
      clearSimulation();
      legend.clear();
      selection = next;
      inspection = next ? {type: 'node', key: next} : null;
      slots.clear();
      movedCards.clear();
      viewport.reset();
      setReport(null);
    } else {
      renderTopology();
    }
    if (restoreFocus) {
      const container = restoreFocus === 'list' ? peerList : plot;
      const targets = container.querySelectorAll('[data-node-id]');
      [...targets].find(item => item.dataset.nodeId === next)?.focus();
    }
  }

  function setReport(value, captureState) {
    report = value?.selected?.id === selection ? value : null;
    if (report && ['fresh', 'stale', 'unknown', 'demo'].includes(captureState)
      && !(facts.captureState === 'stale' && captureState === 'fresh')) {
      facts = {...facts, captureState};
    }
    trace = null;
    highlights = new Set();
    highlightedNodes = new Set();
    impactPage = impactPageSize;
    if (inspection?.type === 'impact') inspection = {type: 'node', key: selection};
    for (const impact of Array.isArray(report?.impacts) ? report.impacts : []) {
      for (const hop of Array.isArray(impact?.hops) ? impact.hops : []) {
        if (!hop) continue;
        const key = edgeKey(hop);
        if (!edges.has(key)) continue;
        highlights.add(key);
        highlightedNodes.add(hop.from);
        highlightedNodes.add(hop.to);
      }
    }
    updateCoverage();
    renderTopology();
  }

  function clearSimulation() {
    simulation = null;
    simulatedNodes.clear();
    simulatedEdges.clear();
    simulatedPaths.clear();
    simulatedEdgePaths.clear();
    verifiedPaths.clear();
  }

  function setSimulation(value) {
    if (!simulation && !value) return;
    clearSimulation();
    if (value?.report?.selected?.id === selection) {
      simulation = value;
      if (recheck && !recheck.pending && recheck.snapshot !== value.snapshot_id) recheck = undefined;
      if (Array.isArray(value.storage_verification)) {
        for (const result of value.storage_verification) {
          if (index.nodes.get(result?.path_id)?.kind === 'storage_path') verifiedPaths.set(result.path_id, result);
        }
      }
      for (const node of [...value.components, ...(value.keeps_access ?? [])]) {
        if (index.nodes.has(node.id) && Object.hasOwn(simulationStates, node.state)) simulatedNodes.set(node.id, node.state);
      }
      for (const edge of value.relationships) {
        const key = edgeKey(edge);
        if (edges.has(key) && ['broken', 'affected', 'uncertain', 'partial'].includes(edge.state)) simulatedEdges.set(key, edge.state);
      }
      for (const explanation of value.explanations ?? []) {
        if (!index.nodes.has(explanation.id) || !Array.isArray(explanation.path) || !Array.isArray(explanation.hops)) continue;
        simulatedPaths.set(explanation.id, explanation);
        for (const hop of explanation.hops) {
          const key = edgeKey(hop);
          const existing = simulatedEdgePaths.get(key);
          if (edges.has(key) && (!existing || explanation.id === hop.from)) simulatedEdgePaths.set(key, explanation);
        }
      }
      if (!value.timeline) {
        const selectedState = {remove_container: 'removed', remove_disk: 'removed'};
        simulatedNodes.set(selection, selectedState[value.action] ?? 'unavailable');
      }
    }
    setReport(simulation?.report, simulation?.capture_freshness);
  }

  function simulationImpacts() {
    const reported = new Map((report?.impacts ?? []).map(impact => [impact.id, impact]));
    return [...simulatedNodes.keys()].filter(id => id !== selection && simulatedNodes.get(id) !== 'keeps_access')
      .map(id => {
        const node = index.nodes.get(id);
        const evidence = simulatedPaths.get(id);
        return {...node, ...(reported.get(id) ?? {}), ...evidence};
      }).sort(compareNodes);
  }

  function focusImpact(id) {
    const selectedImpact = simulation ? simulationImpacts().find(impact => impact.id === id) : report?.impacts?.find(impact => impact.id === id);
    if (!selectedImpact || !index.nodes.has(id) || isResultHidden?.(selectedImpact.kind, selectedImpact.classification)) return false;
    trace = selectedImpact;
    inspection = {type: 'impact', key: id};
    if (mode === 'overview') mode = display;
    detail?.event(`${diagnosticEvent}_trace_focused`);
    renderTopology();
    evidenceHeading.focus();
    return true;
  }

  function setResultExclusions(isHidden) {
    isResultHidden = isHidden;
    if (trace && isHidden?.(trace.kind, trace.classification)) {
      trace = null;
      if (inspection?.type === 'impact') inspection = {type: 'node', key: selection};
    }
    renderTopology({reflow: true, filterChanged: true});
  }

  for (const control of modeButtons) {
    control.addEventListener('click', () => {
      if (mode !== control.dataset.mapMode) detail?.event(`${diagnosticEvent}_view_changed`);
      mode = control.dataset.mapMode;
      if (mode !== 'overview') display = mode;
      renderTopology();
    });
  }
  media.addEventListener('change', () => {
    if (mode) return;
    display = media.matches ? 'list' : 'diagram';
    renderTopology();
  });
  compactList.addEventListener('change', placeInspector);
  overviewSearch.addEventListener('input', () => {
    overviewStart = 0;
    renderOverviewRows();
  });
  overviewPrevious.addEventListener('click', () => changeOverviewPage(-1));
  overviewNext.addEventListener('click', () => changeOverviewPage(1));
  for (const input of [confidence, relation]) input.addEventListener('change', () => {
    detail?.event(`${diagnosticEvent}_filter_changed`);
    renderTopology({reflow: true, filterChanged: true});
  });
  zoomOut.addEventListener('click', () => viewport.zoomBy(0.8));
  zoomIn.addEventListener('click', () => viewport.zoomBy(1.25));
  find('map-fit').addEventListener('click', () => {
    if (!layout?.positions.size) return;
    viewport.setBounds(diagramBounds());
    viewport.fit();
  });
  renderTopology();

  return {setSnapshot, setFacts, setSelection, setReport, setSimulation, setResultExclusions, focusImpact, focusComponent};
}
