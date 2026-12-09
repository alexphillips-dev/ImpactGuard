const svgNS = 'http://www.w3.org/2000/svg';
const patternID = 'impactguard-pdf-grid';
const printColors = {
  paper: '#fbfcfa',
  card: '#ffffff',
  grid: '#dce5df',
  ink: '#202a28',
  quiet: '#58635e',
  border: '#aab7b0',
  highlight: '#0f655a',
  selection: '#e8f4ee',
  warning: '#915215',
  danger: '#9b332c',
  success: '#24693f',
  inactive: '#586260',
  inactiveCard: '#f0f3f0',
};
const kindColors = new Map([
  ['container', '#155c67'], ['storage_path', '#804817'], ['network', '#1c6273'],
  ['share', '#634683'], ['pool', '#3a6332'], ['disk', '#82413c'],
]);
const simulationColors = new Map([
  ['affected', printColors.highlight], ['broken', printColors.danger], ['partial', printColors.danger],
  ['uncertain', printColors.warning], ['keeps_access', printColors.success],
  ['removed', printColors.inactive], ['unavailable', printColors.inactive],
]);
const presentationProperties = [
  'direction', 'display', 'dominant-baseline', 'fill-rule',
  'font-family', 'font-size', 'font-style', 'font-weight', 'letter-spacing', 'opacity',
  'stroke-linecap', 'stroke-linejoin', 'text-anchor', 'unicode-bidi', 'visibility',
];

function svgElement(tag, attributes) {
  const node = document.createElementNS(svgNS, tag);
  for (const [name, value] of Object.entries(attributes)) node.setAttribute(name, String(value));
  return node;
}

function freezePresentation(style, target) {
  for (const property of presentationProperties) {
    const value = style.getPropertyValue(property);
    // Typography and local geometry stay as positioned by the map.
    // Paint is assigned independently so a dark UI remains printable.
    if (value && !value.includes('url(')) target.style.setProperty(property, value);
  }
}

function markerFor(color, markers) {
  if (markers.has(color)) return markers.get(color).id;
  const id = `impactguard-pdf-arrow-${markers.size}`;
  const marker = svgElement('marker', {
    id, markerUnits: 'userSpaceOnUse', markerWidth: 12, markerHeight: 12,
    refX: 0, refY: 6, orient: 'auto-start-reverse',
  });
  marker.append(svgElement('path', {d: 'M 0 0 L 12 6 L 0 12 z', fill: color}));
  markers.set(color, marker);
  return id;
}

function styleDiagram(source, target, markers) {
  const node = source.closest('.map-node');
  const edge = source.closest('.map-edge');
  const owner = node ?? edge;
  const {activePath, confidence, simulationState} = owner?.dataset ?? {};
  const related = activePath === 'true' || owner?.dataset.highlighted === 'true'
    || owner?.getAttribute('aria-pressed') === 'true';
  const outcome = simulationColors.get(simulationState);
  const style = target.style;
  if (source === edge) {
    // Muting still keeps thin inferred and stale lines visible on paper.
    style.opacity = edge.parentElement.classList.contains('map-links-muted') && !related ? '0.68' : '1';
  } else if (source.classList.contains('map-node-box')) {
    const focus = related || node.dataset.anchor === 'true';
    const inactive = simulationState === 'removed' || simulationState === 'unavailable';
    style.fill = inactive ? printColors.inactiveCard : focus ? printColors.selection : printColors.card;
    style.stroke = outcome ?? (focus ? printColors.highlight : printColors.border);
    style.strokeWidth = focus ? '2.3' : outcome ? '2.2' : '1.25';
    if (inactive) style.strokeDasharray = '5 3';
  } else if (source.matches('.map-kind-dot, .map-node-kind')) {
    style.fill = kindColors.get(node.dataset.kind) ?? printColors.quiet;
  } else if (source.classList.contains('map-node-icon-fallback')) {
    style.fill = 'none';
    style.stroke = printColors.quiet;
    style.strokeWidth = '1.5';
  } else if (source.classList.contains('edge-line')) {
    const color = outcome ?? (confidence === 'inferred' ? printColors.warning : related ? printColors.highlight : printColors.quiet);
    style.fill = 'none';
    style.stroke = color;
    style.strokeWidth = related ? '3.5' : outcome ? '2.6' : '1.8';
    if (simulationState === 'uncertain') style.strokeDasharray = '4 4';
    else if (confidence === 'inferred') style.strokeDasharray = '5 4';
    else if (confidence === 'unknown') style.strokeDasharray = '2 3';
    if (source.hasAttribute('marker-start')) target.setAttribute('marker-start', `url(#${markerFor(color, markers)})`);
  } else if (source.classList.contains('map-stale-edge')) {
    style.fill = printColors.warning;
    style.stroke = printColors.paper;
    style.strokeWidth = '1';
  } else if (source.parentElement?.classList.contains('map-simulation-glyph')) {
    if (source.localName === 'circle') {
      style.fill = printColors.card;
      style.stroke = outcome ?? printColors.quiet;
      style.strokeWidth = '1.2';
    } else if (source.localName === 'text') {
      style.fill = outcome ?? printColors.quiet;
    }
  }
}

function svgLabel(foreignObject) {
  const label = foreignObject.firstElementChild;
  const style = getComputedStyle(label);
  const x = foreignObject.x.baseVal.value + (style.direction === 'rtl' ? label.offsetWidth : 0);
  const y = foreignObject.y.baseVal.value + Number.parseFloat(style.lineHeight) / 2;
  const result = svgElement('text', {x, y, 'xml:space': 'preserve'});
  freezePresentation(style, result);
  result.style.fill = printColors.ink;
  result.style.dominantBaseline = 'central';
  result.style.textAnchor = 'start';
  result.style.whiteSpace = 'pre';
  result.textContent = label.textContent;
  return result;
}

function overlapsViewport(bounds, viewport, bleed = 0) {
  return bounds.right > viewport.left - bleed && bounds.left < viewport.right + bleed
    && bounds.bottom > viewport.top - bleed && bounds.top < viewport.bottom + bleed;
}

function includeContent(content, bounds, viewport, bleed) {
  const left = Math.max(viewport.left, bounds.left - bleed);
  const top = Math.max(viewport.top, bounds.top - bleed);
  const right = Math.min(viewport.right, bounds.right + bleed);
  const bottom = Math.min(viewport.bottom, bounds.bottom + bleed);
  if (right <= left || bottom <= top) return;
  content.left = Math.min(content.left, left);
  content.top = Math.min(content.top, top);
  content.right = Math.max(content.right, right);
  content.bottom = Math.max(content.bottom, bottom);
}

function cropAxis(origin, size, first, last, minimum) {
  const padding = 26;
  const start = Math.max(0, Math.floor(first - origin - padding));
  const end = Math.min(size, Math.ceil(last - origin + padding));
  const length = Math.min(size, Math.max(minimum, end - start));
  const offset = Math.min(size - length, Math.max(0, Math.floor((start + end - length) / 2)));
  return {offset, length};
}

function cropViewport(viewport, content) {
  const {left, top, width, height} = viewport;
  if (content.right > content.left && content.bottom > content.top) {
    // Keep some context around compact graphs and never move past the original
    // viewport boundary, even when a mark extends beyond it.
    const horizontal = cropAxis(left, width, content.left, content.right, 380);
    const vertical = cropAxis(top, height, content.top, content.bottom, 180);
    if (horizontal.length * vertical.length < width * height * 0.8) {
      return {x: horizontal.offset, y: vertical.offset, width: horizontal.length, height: vertical.length, trimmed: true};
    }
  }
  return {x: 0, y: 0, width, height, trimmed: false};
}

function cloneBranch(source, viewport, capture) {
  if (source.matches('defs, .edge-hit')) return null;
  if (source.matches('.map-node, .map-edge')) {
    const bounds = source.getBoundingClientRect();
    // Bounds include the card, badges and connector paths. Account for strokes
    // and markers, which DOM rectangles do not reliably include.
    const bleed = (source.classList.contains('map-edge') ? 14 : 2) * capture.sceneScale;
    // Keep arrows and strokes whose geometry needs a little extra bleed.
    if (!overlapsViewport(bounds, viewport, Math.max(40, bleed))) return null;
    includeContent(capture.content, bounds, viewport, bleed);
    const card = source.querySelector('.map-node-box');
    if (card && overlapsViewport(card.getBoundingClientRect(), viewport)) {
      capture.visibleNodeIDs.add(source.dataset.nodeId);
    }
  }
  if (source.localName === 'foreignObject') return svgLabel(source);

  const target = source.cloneNode(false);
  freezePresentation(getComputedStyle(source), target);
  styleDiagram(source, target, capture.markers);
  for (const item of source.childNodes) {
    if (item.nodeType === Node.TEXT_NODE) target.append(item.cloneNode());
    if (item.nodeType !== Node.ELEMENT_NODE) continue;
    if (item.localName === 'image') {
      const fallback = target.querySelector('.map-node-icon-fallback');
      if (fallback?.getAttribute('visibility') === 'hidden') {
        const artwork = item.cloneNode(false);
        artwork.removeAttribute('href');
        capture.icons.push({artwork, fallback, source: item.href.baseVal});
      }
      fallback?.removeAttribute('visibility');
      if (fallback) fallback.style.visibility = 'visible';
      continue;
    }
    const child = cloneBranch(item, viewport, capture);
    if (child) target.append(child);
  }
  return target;
}

function backdrop(snapshot, markers, width, height) {
  const background = svgElement('rect', {width, height, fill: printColors.paper});
  const pattern = svgElement('pattern', {id: patternID, patternUnits: 'userSpaceOnUse', width: 18, height: 18});
  pattern.append(svgElement('circle', {cx: 9, cy: 9, r: 0.8, fill: printColors.grid}));
  const defs = svgElement('defs', {});
  defs.append(pattern, ...markers.values());
  snapshot.prepend(defs, background, svgElement('rect', {width, height, fill: `url(#${patternID})`}));
}

function loadImage(src) {
  const image = new Image();
  image.src = src;
  return image.decode().then(() => image);
}

function dataURL(blob) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.addEventListener('load', () => resolve(reader.result), {once: true});
    reader.addEventListener('error', () => reject(reader.error), {once: true});
    reader.readAsDataURL(blob);
  });
}

async function embedIcon({artwork, fallback, source}, signal) {
  try {
    const url = new URL(source, location.href);
    if (!['http:', 'https:'].includes(url.protocol) || url.origin !== location.origin
      || url.searchParams.get('route') !== 'container-icon') return;
    const response = await fetch(url, {cache: 'force-cache', credentials: 'same-origin', redirect: 'error', signal});
    if (!response.ok || !(response.headers.get('Content-Type') ?? '').startsWith('image/')) return;
    const blob = await response.blob();
    if (!blob.size || blob.size > 1024 * 1024) return;
    const icon = await loadImage(await dataURL(blob));
    signal.throwIfAborted();
    // Encode a static, small PNG, including for animated or SVG artwork.
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 64;
    const scale = 64 / Math.max(icon.naturalWidth, icon.naturalHeight);
    const width = icon.naturalWidth * scale;
    const height = icon.naturalHeight * scale;
    canvas.getContext('2d').drawImage(icon, (64 - width) / 2, (64 - height) / 2, width, height);
    artwork.setAttribute('href', canvas.toDataURL('image/png'));
    fallback.before(artwork);
    fallback.remove();
  } catch {
    // A missing or undecodable icon retains the diagram's fallback artwork.
  }
}

async function rasterSource(snapshot, icons) {
  const signal = AbortSignal.timeout(1800);
  for (let start = 0; start < icons.length && !signal.aborted; start += 8) {
    await Promise.all(icons.slice(start, start + 8).map(icon => embedIcon(icon, signal)));
  }
  const markup = new XMLSerializer().serializeToString(snapshot);
  return loadImage(`data:image/svg+xml;charset=utf-8,${encodeURIComponent(markup)}`);
}

// Freeze the camera and layout before the user can switch views or
// another capture can redraw the live map. The image resolves independently.
export function captureDiagram(svg) {
  const bounds = svg?.getBoundingClientRect();
  if (!bounds?.width || !bounds.height) return null;
  const matrix = svg.querySelector(':scope > g')?.getScreenCTM();
  const capture = {
    icons: [], markers: new Map(), visibleNodeIDs: new Set(),
    content: {left: Infinity, top: Infinity, right: -Infinity, bottom: -Infinity},
    sceneScale: matrix ? Math.max(Math.hypot(matrix.a, matrix.b), Math.hypot(matrix.c, matrix.d)) : 3,
  };
  const snapshot = cloneBranch(svg, bounds, capture);
  const {x, y, width, height, trimmed} = cropViewport(bounds, capture.content);
  snapshot.setAttribute('width', String(width));
  snapshot.setAttribute('height', String(height));
  snapshot.setAttribute('viewBox', `${x} ${y} ${width} ${height}`);
  snapshot.style.overflow = 'hidden';
  backdrop(snapshot, capture.markers, bounds.width, bounds.height);
  return {width, height, trimmed, visibleNodeIDs: capture.visibleNodeIDs, image: rasterSource(snapshot, capture.icons)};
}
