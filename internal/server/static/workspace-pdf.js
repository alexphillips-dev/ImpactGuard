import {direction, locale, number, t} from './i18n.js';
import {createPDF} from './pdf-format.js';

const pageWidth = 1120;
const pageHeight = 792;
const margin = 42;
const bottom = pageHeight - 52;
const pixelRatio = 2;
const bodyWidth = pageWidth - 2 * margin;
const leading = 19;
const hasSegmenter = typeof Intl.Segmenter === 'function';
const words = hasSegmenter ? new Intl.Segmenter(locale, {granularity: 'word'}) : null;
const graphemes = hasSegmenter ? new Intl.Segmenter(locale) : null;
const skipped = '[hidden], .sr-only, svg, script, style, input, select, .impact-export, .map-list-columns, .map-overview-columns';
const labeledControl = '.component-button, [data-edge-from], [data-overview-kind], [data-overview-node], [data-impact-id]';

function canRead(node) {
  const collapsed = node.parentElement?.closest('details:not([open])');
  return !node.matches(skipped) && (!collapsed || node.closest('summary')?.parentElement === collapsed) &&
    (node.tagName !== 'BUTTON' || node.matches(labeledControl)) && node.getClientRects().length > 0;
}

function renderedText(node) {
  if (node.nodeType === Node.TEXT_NODE) return node.nodeValue;
  if (node.nodeType !== Node.ELEMENT_NODE || !canRead(node)) return '';
  if (node.tagName === 'BUTTON' && node.getAttribute('aria-label')) return node.getAttribute('aria-label');
  return [...node.childNodes].map(renderedText).filter(Boolean).join(' ');
}

const clean = value => value?.replace(/\s+/gu, ' ').trim() ?? '';

// Read only the rendered sections, including visible findings and evidence.
// Keep inactive views, collapsed controls and report download options out.
export function pdfText(region) {
  if (!region || region.closest('[hidden]')) return [];
  const blocks = [];
  function add(text, heading = false) {
    const value = clean(text);
    if (value) blocks.push({text: value, heading});
  }
  function walk(node) {
    if (node.nodeType === Node.TEXT_NODE) {
      add(node.nodeValue);
      return;
    }
    if (node.nodeType !== Node.ELEMENT_NODE || !canRead(node)) return;
    if (/^H[1-6]$/.test(node.tagName)) add(renderedText(node), true);
    else if (node.matches('p, li, dt, dd, span, summary, pre, button, .planner-counts, .planner-legend, .map-evidence-identity')) {
      add(renderedText(node));
    } else {
      for (const child of node.childNodes) walk(child);
    }
  }
  walk(region);
  return blocks;
}

function* segments(text, segmenter, fallback) {
  if (!segmenter) {
    yield* fallback(text);
    return;
  }
  for (const {segment} of segmenter.segment(text)) yield segment;
}

function textLines(context, text) {
  const lines = [];
  let line = '';
  for (const segment of segments(clean(text), words, value => value.split(/( )/))) {
    if (context.measureText(line + segment).width <= bodyWidth) {
      line += segment;
      continue;
    }
    if (line.trim()) lines.push(line.trim());
    line = segment.trimStart();
    if (context.measureText(line).width <= bodyWidth) continue;
    let part = '';
    for (const letter of segments(line, graphemes, Array.from)) {
      if (part && context.measureText(part + letter).width > bodyWidth) {
        lines.push(part);
        part = '';
      }
      part += letter;
    }
    line = part;
  }
  if (line.trim()) lines.push(line.trim());
  return lines;
}

function pageImage(canvas) {
  return new Promise((resolve, reject) => {
    canvas.toBlob(jpeg => {
      if (jpeg?.type === 'image/jpeg') resolve({jpeg, width: canvas.width, height: canvas.height});
      else reject(new Error('Could not encode the PDF page.'));
    }, 'image/jpeg', 0.94);
  });
}

export async function renderWorkspacePDF({title, facts, blocks}) {
  const diagram = blocks.find(block => block.diagram)?.diagram;
  const image = await diagram?.image;
  const canvas = document.createElement('canvas');
  canvas.width = pageWidth * pixelRatio;
  canvas.height = pageHeight * pixelRatio;
  const context = canvas.getContext('2d', {alpha: false});
  if (!context) throw new Error('The browser could not allocate a PDF page.');
  context.scale(pixelRatio, pixelRatio);
  context.direction = direction;
  context.textAlign = 'start';
  const start = direction === 'rtl' ? pageWidth - margin : margin;
  const pages = [];
  let y;

  function startPage() {
    context.fillStyle = '#fff';
    context.fillRect(0, 0, pageWidth, pageHeight);
    context.fillStyle = '#293444';
    context.font = '700 14px system-ui, sans-serif';
    context.fillText(title, start, 29, bodyWidth);
    context.fillStyle = '#d4dae1';
    context.fillRect(margin, 39, bodyWidth, 1);
    y = 62;
  }

  async function savePage() {
    context.fillStyle = '#d4dae1';
    context.fillRect(margin, pageHeight - 38, bodyWidth, 1);
    context.fillStyle = '#435065';
    context.font = '12px system-ui, sans-serif';
    context.fillText(number(pages.length + 1), start, pageHeight - 19);
    pages.push(await pageImage(canvas));
  }

  async function ensureSpace(height) {
    if (y + height <= bottom) return;
    await savePage();
    startPage();
  }

  async function drawText(text, heading) {
    const font = heading ? '700 17px system-ui, sans-serif' : '14px system-ui, sans-serif';
    context.font = font;
    const lines = textLines(context, text);
    if (heading && lines.length) await ensureSpace(leading * 3);
    for (const line of lines) {
      await ensureSpace(leading);
      context.font = font;
      context.fillStyle = heading ? '#192331' : '#263244';
      context.fillText(line, start, y);
      y += leading;
    }
    if (lines.length) y += heading ? 5 : 3;
  }

  startPage();
  for (const fact of facts) await drawText(fact, false);
  if (facts.length) y += 8;
  for (const block of blocks) {
    if (!block.diagram) {
      await drawText(block.text, block.heading);
      continue;
    }
    const {width, height} = block.diagram;
    // Fit the existing viewport into one page. Its internal zoom, pan,
    // clipping and card positions are already encoded in the image.
    await ensureSpace(150);
    const scale = Math.min(bodyWidth / width, (bottom - y - 14) / height);
    const drawnWidth = width * scale;
    const drawnHeight = height * scale;
    context.drawImage(image, (pageWidth - drawnWidth) / 2, y - 4, drawnWidth, drawnHeight);
    y += drawnHeight + 14;
  }
  await savePage();
  return createPDF(pages);
}

export function bindWorkspacePDF(button, status, capture, filename, onResult) {
  let busy = false;
  let ready = false;
  const update = () => { button.disabled = busy || !ready; };
  button.addEventListener('click', async () => {
    if (button.disabled) return;
    busy = true;
    update();
    status.textContent = t('Preparing PDF…');
    status.hidden = false;
    try {
      const file = await renderWorkspacePDF(capture());
      const url = URL.createObjectURL(file);
      const link = document.createElement('a');
      link.href = url;
      link.download = filename;
      document.body.append(link);
      link.click();
      link.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      status.hidden = true;
      onResult?.('download_started');
    } catch {
      status.textContent = t('Could not create the PDF. Try again.');
      onResult?.('failed');
    } finally {
      busy = false;
      update();
    }
  });
  return value => {
    ready = value;
    if (status.hidden === false && !busy) status.hidden = true;
    update();
  };
}
