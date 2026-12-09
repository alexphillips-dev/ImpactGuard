const printColors = {
  paper: '#fbfcfa',
  card: '#ffffff',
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
const networkConnectorStyles = new Map([
  ['live', {stroke: printColors.success}],
  ['configured', {stroke: printColors.highlight, dash: [10, 4]}],
  ['template', {stroke: printColors.quiet, dash: [2, 4]}],
  ['unconfirmed', {stroke: printColors.warning, dash: [2, 5]}],
]);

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

export {printColors, kindColors, simulationColors, networkConnectorStyles, overlapsViewport, includeContent, cropViewport};
async function artworkPixels(source, signal) {
  try {
    const url = new URL(source, location.href);
    if (!['http:', 'https:'].includes(url.protocol) || url.origin !== location.origin
      || url.searchParams.get('route') !== 'container-icon') return;
    const response = await fetch(url, {cache: 'force-cache', credentials: 'same-origin', redirect: 'error', signal});
    if (!response.ok || !(response.headers.get('Content-Type') ?? '').startsWith('image/')) return;
    const blob = await response.blob();
    if (!blob.size || blob.size > 1024 * 1024) return;
    const documentImage = new Image();
    documentImage.src = await new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.addEventListener('load', () => resolve(reader.result), {once: true});
      reader.addEventListener('error', () => reject(reader.error), {once: true});
      reader.readAsDataURL(blob);
    });
    await documentImage.decode();
    signal.throwIfAborted();
    const canvas = document.createElement('canvas');
    const size = 64;
    canvas.width = canvas.height = size;
    const context = canvas.getContext('2d', {willReadFrequently: true});
    const scale = size / Math.max(documentImage.naturalWidth, documentImage.naturalHeight);
    const width = documentImage.naturalWidth * scale;
    const height = documentImage.naturalHeight * scale;
    context.drawImage(documentImage, (size - width) / 2, (size - height) / 2, width, height);
    return {rgba: context.getImageData(0, 0, size, size).data, pixelWidth: size, pixelHeight: size};
  } catch {
    // A missing or undecodable icon uses the vector fallback.
  }
}

export async function loadPDFArtwork(sections) {
  const sources = [...new Set(sections.flatMap(section => section.figure?.diagram.commands
    .filter(command => command.type === 'artwork').map(command => command.source) ?? []))];
  const pixels = new Map();
  if (!sources.length) return pixels;
  const signal = AbortSignal.timeout(1800);
  for (let start = 0; start < sources.length && !signal.aborted; start += 8) {
    await Promise.all(sources.slice(start, start + 8).map(async source => {
      const bitmap = await artworkPixels(source, signal);
      if (bitmap) pixels.set(source, bitmap);
    }));
  }
  return pixels;
}
