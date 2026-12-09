import {direction, locale, number, t} from './i18n.js';
import {createPDF, supportsPDFText} from './pdf-format.js';
import {loadPDFArtwork, networkConnectorStyles} from './pdf-diagram.js';

const pageWidth = 1120;
const pageHeight = 792;
const margin = 50;
const diagramMargin = 28;
const bodyWidth = pageWidth - margin * 2;
const bottom = pageHeight - 62;
const pixelRatio = 2;
const rtl = direction === 'rtl';
const paper = '#ffffff';
const ink = '#192923';
const muted = '#4f5f58';
const border = '#d7e0db';
const wash = '#f4f7f5';
const tones = {
  neutral: {ink: muted, fill: wash},
  info: {ink: '#165f52', fill: '#e8f3ef'},
  success: {ink: '#276747', fill: '#e9f3ed'},
  warning: {ink: '#835014', fill: '#fbf0e1'},
  danger: {ink: '#9c392c', fill: '#f9ece7'},
};
const legendDashes = new Map([
  ['dashed', [5, 4]], ['network-configured', networkConnectorStyles.get('configured').dash],
  ['dotted', networkConnectorStyles.get('template').dash], ['unconfirmed', networkConnectorStyles.get('unconfirmed').dash],
]);
const legendMarks = new Map([['broken', '×'], ['warning', '?'], ['check', '✓'], ['unconfirmed', '?'], ['unavailable', '⊘']]);
const fonts = {
  masthead: '700 15px system-ui, sans-serif',
  title: '750 46px system-ui, sans-serif',
  subject: '550 25px system-ui, sans-serif',
  section: '720 27px system-ui, sans-serif',
  heading: '700 18px system-ui, sans-serif',
  body: '400 16px system-ui, sans-serif',
  mono: '400 15px ui-monospace, Consolas, monospace',
  small: '550 13px system-ui, sans-serif',
  label: '650 13px system-ui, sans-serif',
  tile: '650 26px system-ui, sans-serif',
};
const hasSegmenter = typeof Intl.Segmenter === 'function';
const words = hasSegmenter ? new Intl.Segmenter(locale, {granularity: 'word'}) : null;
const graphemes = hasSegmenter ? new Intl.Segmenter(locale) : null;
const clean = value => String(value ?? '').replace(/\s+/gu, ' ').trim();

function* segments(text, segmenter, fallback) {
  if (segmenter) {
    for (const {segment} of segmenter.segment(text)) yield segment;
  } else {
    yield* fallback(text);
  }
}

function wrapText(context, value, width, font) {
  context.font = font;
  const lines = [];
  let line = '';
  for (const segment of segments(clean(value), words, text => text.split(/( )/))) {
    if (context.measureText(line + segment).width <= width) {
      line += segment;
      continue;
    }
    if (line.trim()) lines.push(line.trim());
    line = segment.trimStart();
    if (context.measureText(line).width <= width) continue;
    let part = '';
    for (const letter of segments(line, graphemes, Array.from)) {
      if (part && context.measureText(part + letter).width > width) {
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

function styleFor(tone) {
  return Object.hasOwn(tones, tone) ? tones[tone] : tones.neutral;
}

function pageImage(canvas) {
  return new Promise((resolve, reject) => {
    canvas.toBlob(jpeg => {
      if (jpeg?.type === 'image/jpeg') resolve({jpeg, width: canvas.width, height: canvas.height});
      else reject(new Error('Could not encode the PDF page.'));
    }, 'image/jpeg', 0.94);
  });
}

export async function renderWorkspacePDF({title, subject, brief, facts = [], metrics = [], highlights = [], sections = []}) {
  const artwork = await loadPDFArtwork(sections);
  const canvas = document.createElement('canvas');
  canvas.width = pageWidth * pixelRatio;
  canvas.height = pageHeight * pixelRatio;
  const context = canvas.getContext('2d', {alpha: false});
  if (!context) throw new Error('The browser could not allocate a PDF page.');
  context.scale(pixelRatio, pixelRatio);
  context.textBaseline = 'alphabetic';
  const pages = [];
  const bookmarks = [];
  const anchors = [];
  let y;
  let activeSection = '';
  let textRuns;
  let links;
  let vector;
  let pageOpen = false;

  // Coordinates remain logical so right-to-left reports keep the same margins,
  // table reading order, and visual hierarchy.
  const physical = (offset, width) => rtl ? pageWidth - margin - offset - width : margin + offset;
  const wrap = (value, width, font) => wrapText(context, value, width, font);
  function put(text, offset, width, top, font, color = ink, {end = false, mono = false, target} = {}) {
    context.direction = mono ? 'ltr' : direction;
    context.textAlign = rtl !== end ? 'right' : 'left';
    context.font = font;
    context.fillStyle = color;
    const rightAligned = context.textAlign === 'right';
    const at = physical(offset, width) + (rightAligned ? width : 0);
    const size = Number.parseFloat(font.split(' ')[1]);
    const measured = context.measureText(text);
    const baseline = top + (measured.fontBoundingBoxAscent ?? size);
    context.fillText(text, at, baseline);
    if (measured.width > 0) {
      const x = at - (rightAligned ? measured.width : 0);
      textRuns.push({text, x, y: baseline, width: measured.width, size});
      if (target) {
        links.push({x, y: top, width: measured.width, height: size + 5, target});
        context.fillRect(x, baseline + 2, measured.width, 1);
      }
    }
  }

  function box(offset, top, width, height, {fill, stroke, radius = 0} = {}) {
    context.beginPath();
    context.roundRect(physical(offset, width), top, width, height, radius);
    if (fill) {
      context.fillStyle = fill;
      context.fill();
    }
    if (stroke) {
      context.strokeStyle = stroke;
      context.lineWidth = 1;
      context.stroke();
    }
  }

  function drawBrand(top) {
    box(0, top + 5, 4, 19, {fill: tones.info.ink, radius: 2});
    put('ImpactGuard', 14, 230, top + 4, fonts.masthead);
  }

  function startPage({diagram = false} = {}) {
    pageOpen = true;
    textRuns = [];
    links = [];
    vector = undefined;
    context.fillStyle = paper;
    context.fillRect(0, 0, pageWidth, pageHeight);
    if (diagram) {
      y = diagramMargin;
      return;
    }
    drawBrand(28);
    box(0, 69, bodyWidth, 1, {fill: border});
    y = 89;
    if (pages.length) {
      const header = wrap(title, bodyWidth - 284, fonts.masthead).at(0);
      if (header) put(header, 284, bodyWidth - 284, 33, fonts.masthead, muted, {end: true});
    }
  }

  async function savePage() {
    box(0, pageHeight - 44, bodyWidth, 1, {fill: border});
    if (activeSection) {
      const label = wrap(activeSection, bodyWidth - 275, fonts.small).at(0);
      if (label) put(label, 0, bodyWidth - 275, pageHeight - 32, fonts.small, muted);
    }
    const current = t('Page {page}', {page: number(pages.length + 1)});
    put(current, bodyWidth - 260, 260, pageHeight - 32, fonts.small, muted, {end: true});
    pages.push({...await pageImage(canvas), textRuns, links, vector});
    pageOpen = false;
  }

  async function nextPage() {
    await savePage();
    startPage();
  }

  async function ensure(height) {
    if (y + height > bottom) await nextPage();
  }

  async function drawText(value, {font = fonts.body, color = ink, offset = 0, width = bodyWidth - offset,
    leading = 23, after = 9, keep = 0, before = 0, mono = false, bullet = false, anchor, target} = {}) {
    const lines = wrap(value, width, font);
    if (!lines.length) return;
    await ensure(before + Math.min(lines.length, 2) * leading + keep);
    y += before;
    if (anchor) addAnchor(anchor, y);
    for (const [index, line] of lines.entries()) {
      await ensure(leading);
      if (bullet && !index) box(1, y + 9, 5, 5, {fill: tones.info.ink, radius: 2.5});
      put(line, offset, width, y, font, color, {mono, target});
      y += leading;
    }
    y += after;
  }

  async function drawTiles(items, isMetric) {
    if (!items.length) return;
    const columns = Math.min(items.length, 4);
    const gap = 10;
    const width = (bodyWidth - (columns - 1) * gap) / columns;
    const pad = isMetric ? 12 : 9;
    const inner = width - pad * 2;
    const font = isMetric ? fonts.tile : fonts.small;
    const valueLeading = isMetric ? 30 : 17;
    for (let start = 0; start < items.length; start += columns) {
      const row = items.slice(start, start + columns).map(item => ({
        keys: wrap(item.label, inner, fonts.label), values: wrap(item.value, inner, font),
        style: styleFor(item.tone),
      }));
      const labelHeight = Math.max(1, ...row.map(item => item.keys.length)) * 17;
      const height = pad * 2 + labelHeight + 3 + Math.max(1, ...row.map(item => item.values.length)) * valueLeading;
      // Extremely long metadata is still exported in full without forcing an
      // oversized tile or truncating a local path in the heading.
      if (height > bottom - 120) {
        for (const [index, item] of items.slice(start, start + columns).entries()) {
          await drawText(item.label, {font: fonts.label, color: muted, leading: 17, after: 3, keep: 24});
          await drawText(item.value, {color: row[index].style.ink});
        }
        continue;
      }
      await ensure(height);
      for (const [index, item] of row.entries()) {
        const offset = index * (width + gap);
        box(offset, y, width, height, {fill: isMetric ? item.style.fill : wash, radius: 8});
        for (const [line, label] of item.keys.entries()) {
          put(label, offset + pad, inner, y + pad + line * 17, fonts.label, muted);
        }
        for (const [line, value] of item.values.entries()) {
          put(value, offset + pad, inner, y + pad + labelHeight + 3 + line * valueLeading, font,
            isMetric ? item.style.ink : ink);
        }
      }
      y += height + gap;
    }
  }

  async function drawTable(columns, rows, {compact = false} = {}) {
    if (!columns?.length || !rows?.length) return;
    const weights = columns.map(column => Number.isFinite(column.weight) && column.weight > 0 ? column.weight : 1);
    const total = weights.reduce((sum, value) => sum + value, 0);
    let offset = 0;
    const cells = columns.map((column, index) => {
      const width = bodyWidth * weights[index] / total;
      const cell = {offset, width, label: column.label};
      offset += width;
      return cell;
    });
    const heading = cells.map(cell => wrap(cell.label, cell.width - 22, fonts.label));
    const headerCount = Math.max(...heading.map(lines => lines.length));
    const headHeight = headerCount > 0 ? headerCount * 16 + 18 : 0;
    const leading = compact ? 19 : 22;
    const vpad = compact ? 5 : 8;
    const minimum = headHeight + leading + vpad * 2;

    function header() {
      if (!headHeight) return;
      box(0, y, bodyWidth, headHeight, {fill: '#e6eeea', radius: 5});
      cells.forEach((cell, index) => {
        heading[index].forEach((line, row) => put(line, cell.offset + 11, cell.width - 22,
          y + 9 + row * 16, fonts.label));
      });
      y += headHeight;
    }

    await ensure(minimum);
    header();
    let rowsOnPage = 0;
    for (const [rowIndex, row] of rows.entries()) {
      const values = cells.map(({width}, index) => {
        const field = typeof row[index] === 'object' && row[index] !== null ? row[index] : {text: row[index]};
        const font = field.mono ? fonts.mono : field.tone ? fonts.heading : fonts.body;
        return {...field, font, lines: wrap(field.text, width - 22, font)};
      });
      const lineCount = Math.max(...values.map(field => field.lines.length));
      if (!lineCount) continue;
      for (let firstLine = 0; firstLine < lineCount;) {
        const remaining = lineCount - firstLine;
        let room = Math.floor((bottom - y - vpad * 2) / leading);
        const freshCapacity = Math.floor((bottom - 89 - headHeight - vpad * 2) / leading);
        if (room < 1 || (!firstLine && rowsOnPage && remaining <= freshCapacity && room < remaining)) {
          await nextPage();
          header();
          rowsOnPage = 0;
          room = Math.max(1, Math.floor((bottom - y - vpad * 2) / leading));
        }
        const count = Math.min(room, remaining);
        const height = count * leading + vpad * 2;
        if (!firstLine && values[0].anchor) addAnchor(values[0].anchor, y - 4);
        if (rowIndex % 2 === 0) box(0, y, bodyWidth, height, {fill: wash});
        box(0, y + height - 1, bodyWidth, 1, {fill: border});
        values.forEach((field, index) => {
          const {offset, width} = cells[index];
          field.lines.slice(firstLine, firstLine + count).forEach((line, lineIndex) => {
            put(line, offset + 11, width - 22, y + vpad + lineIndex * leading, field.font,
              field.target ? tones.info.ink : field.tone ? styleFor(field.tone).ink : ink, field);
          });
        });
        y += height;
        firstLine += count;
        rowsOnPage += 1;
      }
    }
    y += 15;
  }

  async function drawCallout({title: heading, text, tone}) {
    const style = styleFor(tone);
    const rows = [...wrap(heading, bodyWidth - 39, fonts.heading).map(line => ({line, font: fonts.heading})),
      ...wrap(text, bodyWidth - 39, fonts.body).map(line => ({line, font: fonts.body}))];
    for (let start = 0; start < rows.length;) {
      const count = Math.min(rows.length - start, Math.max(2, Math.floor((bottom - y - 26) / 23)));
      await ensure(count * 23 + 26);
      const height = count * 23 + 26;
      box(0, y, bodyWidth, height, {fill: style.fill, radius: 7});
      box(0, y, 4, height, {fill: style.ink, radius: 2});
      for (const [index, {line, font}] of rows.slice(start, start + count).entries()) {
        put(line, 19, bodyWidth - 39, y + 13 + index * 23, font, style.ink);
      }
      y += height + 10;
      start += count;
    }
  }

  async function drawHighlight({title: heading, text, tone}) {
    const style = styleFor(tone);
    const labels = wrap(heading, 178, fonts.label);
    const textOffset = labels.length ? 211 : 17;
    const textWidth = bodyWidth - textOffset - 17;
    const lines = wrap(text, textWidth, fonts.small);
    const count = Math.max(labels.length, lines.length);
    if (count > 5) return drawCallout({title: heading, text, tone});
    if (!count) return;
    const height = count * 18 + 16;
    await ensure(height);
    box(0, y, bodyWidth, height, {fill: style.fill, radius: 7});
    box(0, y, 4, height, {fill: style.ink, radius: 2});
    labels.forEach((line, index) => put(line, 17, 178, y + 8 + index * 18, fonts.label, style.ink));
    lines.forEach((line, index) => put(line, textOffset, textWidth, y + 8 + index * 18, fonts.small, style.ink));
    y += height + 8;
  }

  function legendEntries(items) {
    const entries = [];
    let offset = 0;
    let row = 0;
    for (const item of items) {
      const labelWidth = Math.min(331, bodyWidth - 37);
      const lines = wrap(item.label, labelWidth, fonts.small);
      if (!lines.length) continue;
      context.font = fonts.small;
      const width = Math.max(...lines.map(line => context.measureText(line).width)) + 51;
      if (offset && offset + width > bodyWidth) {
        row += Math.max(...entries.filter(entry => entry.row === row).map(entry => entry.lines.length));
        offset = 0;
      }
      entries.push({...item, lines, width, offset, row});
      offset += width;
    }
    return {entries, height: Math.max(0, ...entries.map(entry => entry.row + entry.lines.length)) * 21};
  }

  function drawLegend(entries, top) {
    for (const {lines, width, offset, row, style, tone} of entries) {
      const lineY = top + row * 21;
      const {ink: color} = styleFor(tone);
      const dash = legendDashes.get(style);
      const mark = legendMarks.get(style);
      if (style === 'dot') {
        box(offset + 7, lineY + 6, 7, 7, {fill: color, radius: 3.5});
      } else if (!mark || dash) {
        context.save();
        context.beginPath();
        const x = physical(offset, 23);
        context.moveTo(x, lineY + 9);
        context.lineTo(x + 23, lineY + 9);
        context.strokeStyle = color;
        context.lineWidth = 2;
        if (dash) context.setLineDash(dash);
        context.stroke();
        context.restore();
      }
      if (mark) {
        const markerOffset = offset + (dash ? 12 : 0);
        box(markerOffset, lineY + 1, 16, 16, {fill: paper, stroke: color, radius: 8});
        put(mark, markerOffset + 4, 10, lineY, fonts.label, color);
      }
      lines.forEach((line, index) => put(line, offset + 32, width - 31, lineY + index * 21, fonts.small, color));
    }
  }

  function addAnchor(id, top) {
    anchors.push({id, pageIndex: pages.length, top: Math.max(0, top / pageHeight)});
  }

  function drawVector(diagram, x, top, scale) {
    const {width, height, marks = []} = diagram;
    const commands = [];
    const glyphs = [];
    let glyphCanvas;
    for (const command of diagram.commands) {
      if (command.type === 'artwork') {
        const pixels = artwork.get(command.source);
        if (pixels) glyphs.push({x: command.x, y: command.y, width: command.width, height: command.height, ...pixels});
        else commands.push(command.fallback);
        continue;
      }
      if (command.type !== 'text' || supportsPDFText(command.text)) {
        commands.push(command);
        continue;
      }
      const {text, x: at, y: baseline, size, align = 'left', color, bold} = command;
      const font = `${bold ? 700 : 400} ${size}px system-ui, sans-serif`;
      context.font = font;
      const measured = context.measureText(text);
      const textWidth = command.width > 0 ? Math.min(command.width, measured.width) : measured.width;
      const textLeft = at - (align === 'right' ? textWidth : align === 'center' ? textWidth / 2 : 0);
      const left = Math.max(0, textLeft - size / 2);
      const glyphTop = Math.max(0, baseline - size * 1.35);
      const right = Math.min(width, textLeft + textWidth + size / 2);
      const glyphBottom = Math.min(height, baseline + size * 0.55);
      if (!(right > left && glyphBottom > glyphTop && textWidth > 0)) continue;
      glyphCanvas ??= document.createElement('canvas');
      const density = scale * pixelRatio;
      glyphCanvas.width = Math.ceil((right - left) * density);
      glyphCanvas.height = Math.ceil((glyphBottom - glyphTop) * density);
      const glyphContext = glyphCanvas.getContext('2d', {willReadFrequently: true});
      if (!glyphContext) throw new Error('Could not draw a translated diagram label.');
      glyphContext.scale(glyphCanvas.width / (right - left), glyphCanvas.height / (glyphBottom - glyphTop));
      glyphContext.direction = command.rtl ? 'rtl' : 'ltr';
      glyphContext.textAlign = 'left';
      glyphContext.font = font;
      glyphContext.textBaseline = 'alphabetic';
      glyphContext.fillStyle = color || ink;
      glyphContext.fillText(text, textLeft - left, baseline - glyphTop, textWidth);
      glyphs.push({x: left, y: glyphTop, width: right - left, height: glyphBottom - glyphTop,
        pixelWidth: glyphCanvas.width, pixelHeight: glyphCanvas.height,
        rgba: new Uint8Array(glyphContext.getImageData(0, 0, glyphCanvas.width, glyphCanvas.height).data.buffer)});
      const textStart = Math.max(0, textLeft);
      const textEnd = Math.min(width, textLeft + textWidth);
      if (textEnd > textStart && baseline >= 0 && baseline <= height) {
        textRuns.push({text, x: x + textStart * scale, y: top + baseline * scale,
          width: (textEnd - textStart) * scale, size: size * scale});
      }
    }
    vector = {x, y: top, width: width * scale, height: height * scale, scene: {width, height, commands}, glyphs};
    for (const mark of marks) {
      const left = Math.max(0, mark.x);
      const upper = Math.max(0, mark.y);
      const right = Math.min(width, mark.x + mark.width);
      const lower = Math.min(height, mark.y + mark.height);
      if (right > left && lower > upper) {
        links.push({x: x + left * scale, y: top + upper * scale,
          width: (right - left) * scale, height: (lower - upper) * scale, target: mark.target});
      }
    }
  }

  async function drawFigure({diagram, note, legend = []}, heading) {
    const {width, height} = diagram;
    if (!(width > 0 && height > 0)) throw new Error('Invalid PDF diagram viewport.');
    const labels = wrap(heading, bodyWidth, fonts.heading);
    labels.forEach((label, index) => put(label, 0, bodyWidth, y + index * 24, fonts.heading));
    if (labels.length) y += labels.length * 24 + 8;
    const {entries, height: legendHeight} = legendEntries(legend);
    const notes = wrap(note, bodyWidth, fonts.small);
    const detailsHeight = (entries.length ? legendHeight + 12 : 0) + (notes.length ? notes.length * 18 + 8 : 0);
    const maxHeight = bottom - y - detailsHeight;
    if (maxHeight <= 0) throw new Error('PDF diagram notes do not fit on the page.');
    const scale = Math.min((pageWidth - diagramMargin * 2) / width, maxHeight / height);
    const drawnWidth = width * scale;
    const drawnHeight = height * scale;
    y += (maxHeight - drawnHeight) / 2;
    drawVector(diagram, (pageWidth - drawnWidth) / 2, y, scale);
    y += drawnHeight;
    if (entries.length) {
      drawLegend(entries, y + 12);
      y += legendHeight + 12;
    }
    if (notes.length) {
      y += 8;
      for (const line of notes) {
        put(line, 0, bodyWidth, y, fonts.small, muted);
        y += 18;
      }
    }
  }

  function minimumBlock(block) {
    if (block?.type === 'table') return 83;
    if (block?.type === 'callout') return 74;
    if (block?.type === 'heading') return 90;
    return 49;
  }

  startPage();
  await drawText(title, {font: fonts.title, leading: 53, after: subject ? 2 : 13, keep: 50});
  if (subject) await drawText(subject, {font: fonts.subject, color: muted, leading: 31, after: 15, keep: 25});
  await drawTiles(metrics, true);
  const summarySection = {};
  for (const section of [brief, summarySection, ...sections].filter(Boolean)) {
    const {title: heading, id, figure, blocks = []} = section;
    if (section === summarySection) {
      await drawTiles(facts, false);
      for (const highlight of highlights) await drawHighlight(highlight);
      continue;
    }
    if (figure) {
      if (pageOpen) await savePage();
      startPage({diagram: true});
      activeSection = heading;
      if (heading) bookmarks.push({title: heading, pageIndex: pages.length, top: 0});
      if (id) addAnchor(id, 0);
      await drawFigure(figure, heading);
      await savePage();
      continue;
    }
    if (!blocks.length) continue;
    if (!pageOpen) {
      activeSection = '';
      startPage();
    }
    const lines = wrap(heading, bodyWidth - 14, fonts.section);
    if (lines.length) {
      await ensure(lines.length * 34 + 25 + minimumBlock(blocks[0]));
      activeSection = heading;
      bookmarks.push({title: heading, pageIndex: pages.length, top: (y - 5) / pageHeight});
      if (id) addAnchor(id, y - 5);
      y += 10;
      box(0, y + 6, 4, 22, {fill: tones.info.ink, radius: 2});
      lines.forEach((line, index) => put(line, 14, bodyWidth - 14, y + index * 34, fonts.section));
      y += lines.length * 34 + 10;
    }
    for (const [index, block] of blocks.entries()) {
      switch (block.type) {
      case 'table':
        await drawTable(block.columns, block.rows, {compact: section === brief});
        break;
      case 'facts':
        await drawTable([{weight: 1}, {weight: 2.65}], block.items.map(({label, value}) => [
          {text: label, tone: 'neutral'}, value,
        ]));
        break;
      case 'callout':
        await drawCallout(block);
        break;
      case 'heading':
        await drawText(block.text, {font: fonts.heading, color: tones.info.ink, leading: 25,
          before: 5, after: 5, anchor: block.anchor,
          keep: blocks[index + 1] ? Math.min(83, minimumBlock(blocks[index + 1])) : 0});
        break;
      case 'bullet':
        await drawText(block.text, {bullet: true, offset: 16, color: block.tone ? styleFor(block.tone).ink : ink});
        break;
      default:
        await drawText(block.text, {color: block.target ? tones.info.ink : block.tone ? styleFor(block.tone).ink : ink,
          mono: block.mono, font: block.mono ? fonts.mono : fonts.body, target: block.target});
      }
    }
  }
  if (pageOpen) await savePage();
  return createPDF(pages, {title: `ImpactGuard · ${title}`, subject, anchors, bookmarks,
    textSpace: {width: pageWidth, height: pageHeight}});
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
      const report = capture();
      const file = await renderWorkspacePDF(report);
      const url = URL.createObjectURL(file);
      const link = document.createElement('a');
      link.href = url;
      link.download = report.filename || filename;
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
