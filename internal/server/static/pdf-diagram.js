const svgNS = 'http://www.w3.org/2000/svg';
const patternID = 'impactguard-pdf-grid';
const presentationProperties = [
  'color', 'direction', 'display', 'dominant-baseline', 'fill', 'fill-opacity', 'fill-rule',
  'font-family', 'font-size', 'font-style', 'font-weight', 'letter-spacing', 'opacity',
  'stroke', 'stroke-dasharray', 'stroke-dashoffset', 'stroke-linecap', 'stroke-linejoin',
  'stroke-opacity', 'stroke-width', 'text-anchor', 'unicode-bidi', 'visibility',
];

function svgElement(tag, attributes) {
  const node = document.createElementNS(svgNS, tag);
  for (const [name, value] of Object.entries(attributes)) node.setAttribute(name, String(value));
  return node;
}

function freezePresentation(style, target) {
  for (const property of presentationProperties) {
    const value = style.getPropertyValue(property);
    // The diagram's paint uses theme colors. Its marker references are
    // already local SVG attributes that survive cloning.
    if (value && !value.includes('url(')) target.style.setProperty(property, value);
  }
}

function svgLabel(foreignObject) {
  const label = foreignObject.firstElementChild;
  const style = getComputedStyle(label);
  const x = foreignObject.x.baseVal.value + (style.direction === 'rtl' ? label.offsetWidth : 0);
  const y = foreignObject.y.baseVal.value + Number.parseFloat(style.lineHeight) / 2;
  const result = svgElement('text', {x, y, 'xml:space': 'preserve'});
  freezePresentation(style, result);
  result.style.fill = style.color;
  result.style.dominantBaseline = 'central';
  result.style.textAnchor = 'start';
  result.style.whiteSpace = 'pre';
  result.textContent = label.textContent;
  return result;
}

function outsideViewport(node, viewport) {
  // Keep nearby strokes and arrowheads in view even when their path bounds
  // are just outside the canvas. The SVG clips the remaining geometry.
  const inset = 40;
  const bounds = node.getBoundingClientRect();
  return bounds.right < viewport.left - inset || bounds.left > viewport.right + inset
    || bounds.bottom < viewport.top - inset || bounds.top > viewport.bottom + inset;
}

function cloneBranch(source, viewport, icons) {
  if (source.matches('.map-node, .map-edge') && outsideViewport(source, viewport)) return null;
  if (source.localName === 'foreignObject') return svgLabel(source);

  const target = source.cloneNode(false);
  freezePresentation(getComputedStyle(source), target);
  for (const item of source.childNodes) {
    if (item.nodeType === Node.TEXT_NODE) target.append(item.cloneNode());
    if (item.nodeType !== Node.ELEMENT_NODE) continue;
    if (item.localName === 'image') {
      const fallback = target.querySelector('.map-node-icon-fallback');
      if (fallback?.getAttribute('visibility') === 'hidden') {
        const artwork = item.cloneNode(false);
        artwork.removeAttribute('href');
        icons.push({artwork, fallback, source: item.href.baseVal});
      }
      fallback?.removeAttribute('visibility');
      if (fallback) fallback.style.visibility = 'visible';
      continue;
    }
    const child = cloneBranch(item, viewport, icons);
    if (child) target.append(child);
  }
  return target;
}

function backdrop(snapshot, style, width, height) {
  const background = svgElement('rect', {width, height, fill: style.backgroundColor});
  const [tileWidth, tileHeight] = style.backgroundSize.split(' ').map(value => Number.parseFloat(value));
  const dots = style.getPropertyValue('--ig-border').trim();
  if (!style.backgroundImage.startsWith('radial-gradient(') || !dots || !(tileWidth > 0 && tileHeight > 0)) {
    snapshot.prepend(background);
    return;
  }
  const pattern = svgElement('pattern', {id: patternID, patternUnits: 'userSpaceOnUse', width: tileWidth, height: tileHeight});
  pattern.append(svgElement('circle', {cx: tileWidth / 2, cy: tileHeight / 2, r: 1, fill: dots}));
  snapshot.prepend(pattern, background, svgElement('rect', {width, height, fill: `url(#${patternID})`}));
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

// Freeze the camera, layouts and theme before the user can switch views or
// another capture can redraw the live map. The image resolves independently.
export function captureDiagram(svg) {
  const bounds = svg?.getBoundingClientRect();
  if (!bounds?.width || !bounds.height) return null;
  const {width, height} = bounds;
  const icons = [];
  const snapshot = cloneBranch(svg, bounds, icons);
  snapshot.setAttribute('width', String(width));
  snapshot.setAttribute('height', String(height));
  snapshot.setAttribute('viewBox', `0 0 ${width} ${height}`);
  snapshot.style.overflow = 'hidden';
  backdrop(snapshot, getComputedStyle(svg.parentElement), width, height);
  return {width, height, image: rasterSource(snapshot, icons)};
}
