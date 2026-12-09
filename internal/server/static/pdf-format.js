const binaryComment = new Uint8Array([0x25, 0xe2, 0xe3, 0xcf, 0xd3, 0x0a]);
const maxPageDimension = 14400;
const maxSceneCoordinate = 1e7;
const minVectorLength = 0.0001;
const maxSceneCommands = 100000;
const maxPathSteps = 4096;
const maxTextLength = 4096;
const maxGlyphPixels = 4194304;
const maxPageGlyphPixels = 16777216;
const winAnsiExtension = Array.from('€\u0000‚ƒ„…†‡ˆ‰Š‹Œ\u0000Ž\u0000\u0000‘’“”•–—˜™š›œ\u0000žŸ');

// Standard Helvetica and Helvetica-Bold glyph advances in WinAnsi byte order,
// from 0x20 through 0xff. One unit is 1/1000 of the font size.
const helveticaWidths = [
   278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
   556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
  1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
   667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
   333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
   556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584,   0,
   556,   0, 222, 556, 333,1000, 556, 556, 333,1000, 667, 333,1000,   0, 611,   0,
     0, 222, 222, 333, 333, 350, 556,1000, 333,1000, 500, 333, 944,   0, 500, 667,
   278, 333, 556, 556, 556, 556, 260, 556, 333, 737, 370, 556, 584, 333, 737, 333,
   400, 584, 333, 333, 333, 556, 537, 278, 333, 333, 365, 556, 834, 834, 834, 611,
   667, 667, 667, 667, 667, 667,1000, 722, 667, 667, 667, 667, 278, 278, 278, 278,
   722, 722, 778, 778, 778, 778, 778, 584, 778, 722, 722, 722, 722, 667, 667, 611,
   556, 556, 556, 556, 556, 556, 889, 500, 556, 556, 556, 556, 278, 278, 278, 278,
   556, 556, 556, 556, 556, 556, 556, 584, 611, 556, 556, 556, 556, 500, 556, 500,
];
const helveticaBoldWidths = [
   278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278,
   556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611,
   975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778,
   667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556,
   333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611,
   611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584,   0,
   556,   0, 278, 556, 500,1000, 556, 556, 333,1000, 667, 333,1000,   0, 611,   0,
     0, 278, 278, 500, 500, 350, 556,1000, 333,1000, 556, 333, 944,   0, 500, 667,
   278, 333, 556, 556, 556, 556, 280, 556, 333, 737, 370, 556, 584, 333, 737, 333,
   400, 584, 333, 333, 333, 611, 556, 278, 333, 333, 365, 556, 834, 834, 834, 611,
   722, 722, 722, 722, 722, 722,1000, 722, 667, 667, 667, 667, 278, 278, 278, 278,
   722, 722, 778, 778, 778, 778, 778, 584, 778, 722, 722, 722, 722, 667, 667, 611,
   556, 556, 556, 556, 556, 556, 889, 556, 556, 556, 556, 556, 278, 278, 278, 278,
   611, 611, 611, 611, 611, 611, 611, 584, 611, 611, 611, 611, 611, 556, 611, 556,
];

function positiveInteger(value) {
  return Number.isSafeInteger(value) && value > 0;
}

function textString(text) {
  // PDF text strings recognize a UTF-16BE byte-order marker. Hex keeps
  // user-visible text from being interpreted as PDF syntax.
  const units = ['feff'];
  for (const character of text) {
    const first = character.charCodeAt(0);
    if (character.length === 2) {
      units.push(first.toString(16), character.charCodeAt(1).toString(16));
    } else {
      units.push(first >= 0xd800 && first <= 0xdfff ? 'fffd' : first.toString(16).padStart(4, '0'));
    }
  }
  return `<${units.join('')}>`;
}

const pageObject = index => 3 + index * 3;
const decimal = value => value.toFixed(4);
const numbers = values => values.map(decimal).join(' ');

function winAnsiByte(character) {
  const code = character.codePointAt(0);
  if ((code >= 0x20 && code <= 0x7e) || (code >= 0xa0 && code <= 0xff)) return code;
  const extension = code > 0x7e ? winAnsiExtension.indexOf(character) : -1;
  return extension < 0 ? undefined : 0x80 + extension;
}

export function supportsPDFText(text) {
  if (typeof text !== 'string' || text.length > maxTextLength) return false;
  for (const character of text) {
    if (winAnsiByte(character) === undefined) return false;
  }
  return true;
}

function validCoordinates(values) {
  return values.every(value => Number.isFinite(value) && Math.abs(value) <= maxSceneCoordinate);
}

function rectangle(rect, message) {
  const {x, y, width, height} = rect ?? {};
  if (!validCoordinates([x, y, width, height]) || width < minVectorLength || height < minVectorLength) throw new TypeError(message);
  return [x, y, width, height];
}

function rgb(color) {
  if (typeof color !== 'string' || !/^#[a-f\d]{6}$/i.test(color)) throw new TypeError('Invalid PDF vector color');
  return numbers([1, 3, 5].map(position => Number.parseInt(color.slice(position, position + 2), 16) / 255));
}

function shapeDrawing(path, {fill, stroke, lineWidth = 1, dash = []}) {
  if (!fill && !stroke) return '';
  const fillColor = fill ? `${rgb(fill)} rg\n` : '';
  if (!stroke) return `q\n${fillColor}${path} f\nQ\n`;
  if (!Array.isArray(dash) || dash.length > 16 || !validCoordinates([lineWidth, ...dash]) || lineWidth < minVectorLength ||
      dash.some(value => value < minVectorLength)) throw new TypeError('Invalid PDF vector stroke');
  return `q\n${fillColor}${rgb(stroke)} RG\n${decimal(lineWidth)} w\n[${numbers(dash)}] 0 d\n${path} ${fill ? 'B' : 'S'}\nQ\n`;
}

function circlePath({x, y, radius}) {
  if (!validCoordinates([x, y, radius]) || radius < minVectorLength) throw new TypeError('Invalid PDF vector circle');
  const curve = radius * 0.552284749831;
  return `${numbers([x + radius, y])} m\n` +
    `${numbers([x + radius, y + curve, x + curve, y + radius, x, y + radius])} c\n` +
    `${numbers([x - curve, y + radius, x - radius, y + curve, x - radius, y])} c\n` +
    `${numbers([x - radius, y - curve, x - curve, y - radius, x, y - radius])} c\n` +
    `${numbers([x + curve, y - radius, x + radius, y - curve, x + radius, y])} c h`;
}

const pathOperators = new Map([['M', ['m', 2]], ['L', ['l', 2]], ['C', ['c', 6]], ['Z', ['h', 0]]]);

function vectorPath(points) {
  if (!Array.isArray(points) || points.length > maxPathSteps || points[0]?.[0] !== 'M') throw new TypeError('Invalid PDF vector path');
  return points.map(point => {
    if (!Array.isArray(point)) throw new TypeError('Invalid PDF vector path');
    const [operator, ...coords] = point;
    const [pdfOperator, count] = pathOperators.get(operator) ?? [];
    if (count !== coords.length || !validCoordinates(coords)) throw new TypeError('Invalid PDF vector path');
    return coords.length ? `${numbers(coords)} ${pdfOperator}` : pdfOperator;
  }).join('\n');
}

function vectorText({text, x, y, width, size, bold, color, align = 'left'}) {
  if (typeof text !== 'string' || !validCoordinates([x, y, size]) || size < minVectorLength ||
      (width !== undefined && (!validCoordinates([width]) || width < minVectorLength)) ||
      !['left', 'center', 'right'].includes(align)) {
    throw new TypeError('Invalid PDF vector text');
  }
  if (!text.trim() || !supportsPDFText(text)) return '';
  const bytes = Array.from(text, winAnsiByte);
  const metrics = bold ? helveticaBoldWidths : helveticaWidths;
  const advance = bytes.reduce((sum, byte) => sum + metrics[byte - 0x20], 0) * size / 1000;
  const runWidth = Math.min(width ?? advance, advance);
  const start = x - (align === 'center' ? runWidth / 2 : align === 'right' ? runWidth : 0);
  const glyphs = bytes.map(byte => byte.toString(16).padStart(2, '0')).join('');
  return `q\n${rgb(color)} rg\n/Span << /ActualText ${textString(text)} >> BDC\n` +
    `BT /${bold ? 'VectorBold' : 'VectorFont'} ${decimal(size)} Tf 0 Tr ${decimal(100 * runWidth / advance)} Tz ` +
    `1 0 0 -1 ${numbers([start, y])} Tm <${glyphs}> Tj ET\nEMC\nQ\n`;
}

function vectorDrawing(vector, space, area, glyphs) {
  if (vector === undefined) return '';
  const [x, y, width, height] = rectangle(vector, 'Invalid PDF vector placement');
  const {scene} = vector;
  if (!validCoordinates([scene?.width, scene?.height]) || scene.width < minVectorLength || scene.height < minVectorLength ||
      !Array.isArray(scene.commands) || scene.commands.length > maxSceneCommands ||
      x < 0 || y < 0 || x + width > space.width + 0.001 || y + height > space.height + 0.001) {
    throw new TypeError('Invalid PDF vector scene');
  }
  const xScale = area.width / space.width;
  const yScale = area.height / space.height;
  const transform = numbers([width * xScale / scene.width, 0, 0, -height * yScale / scene.height,
    area.x + x * xScale, area.y + area.height - y * yScale]);
  const drawing = [`q\n${transform} cm\n0 0 ${numbers([scene.width, scene.height])} re W n\n`];
  for (const command of scene.commands) {
    switch (command?.type) {
      case 'rect':
        drawing.push(shapeDrawing(`${numbers(rectangle(command, 'Invalid PDF vector rectangle'))} re`, command));
        break;
      case 'line': {
        const points = [command.x1, command.y1, command.x2, command.y2];
        if (!validCoordinates(points)) throw new TypeError('Invalid PDF vector line');
        drawing.push(shapeDrawing(`${numbers(points.slice(0, 2))} m\n${numbers(points.slice(2))} l`, command));
        break;
      }
      case 'circle':
        drawing.push(shapeDrawing(circlePath(command), command));
        break;
      case 'path':
        drawing.push(shapeDrawing(vectorPath(command.points), command));
        break;
      case 'text':
        drawing.push(vectorText(command));
        break;
      default:
        throw new TypeError('Invalid PDF vector command');
    }
  }
  for (const {name, rect: [glyphX, glyphY, glyphWidth, glyphHeight]} of glyphs) {
    // Replay the transparent script fallback after the paths. The image's
    // local Y-axis points upward, opposite to the scene's top-left axes.
    drawing.push(`q\n${numbers([glyphWidth, 0, 0, -glyphHeight, glyphX, glyphY + glyphHeight])} cm\n/${name} Do\nQ\n`);
  }
  drawing.push('Q\n');
  return drawing.join('');
}

function glyphImages(glyphs, allocate) {
  if (glyphs === undefined) return [];
  if (!Array.isArray(glyphs) || glyphs.length > maxPathSteps) throw new TypeError('Invalid PDF vector glyph layers');
  let totalPixels = 0;
  return glyphs.map((glyph, index) => {
    const rect = rectangle(glyph, 'Invalid PDF vector glyph placement');
    const {pixelWidth, pixelHeight, rgba} = glyph;
    const pixels = pixelWidth * pixelHeight;
    totalPixels += pixels;
    if (!positiveInteger(pixelWidth) || !positiveInteger(pixelHeight) || pixels > maxGlyphPixels ||
        totalPixels > maxPageGlyphPixels || (!(rgba instanceof Uint8Array) && !(rgba instanceof Uint8ClampedArray)) ||
        rgba.byteLength !== pixels * 4) {
      throw new TypeError('Invalid PDF vector glyph pixels');
    }
    return {id: allocate(), mask: allocate(), name: `Glyph${index}`, rect, pixelWidth, pixelHeight, rgba};
  });
}

function writeGlyph(writeObject, {id, mask, pixelWidth, pixelHeight, rgba}) {
  const pixels = pixelWidth * pixelHeight;
  const color = new Uint8Array(pixels * 3);
  const opacity = new Uint8Array(pixels);
  for (let pixel = 0; pixel < pixels; pixel += 1) {
    const source = pixel * 4;
    const target = pixel * 3;
    color[target] = rgba[source];
    color[target + 1] = rgba[source + 1];
    color[target + 2] = rgba[source + 2];
    opacity[pixel] = rgba[source + 3];
  }
  const imageInfo = `<< /Type /XObject /Subtype /Image /Width ${pixelWidth} /Height ${pixelHeight} /BitsPerComponent 8`;
  writeObject(id, `${imageInfo} /ColorSpace /DeviceRGB /SMask ${mask} 0 R /Length ${color.length} >>\nstream\n`,
    new Blob([color]), '\nendstream');
  writeObject(mask, `${imageInfo} /ColorSpace /DeviceGray /Length ${opacity.length} >>\nstream\n`,
    new Blob([opacity]), '\nendstream');
}

function validDestination({pageIndex, top} = {}, pageCount) {
  return Number.isInteger(pageIndex) && pageIndex >= 0 && pageIndex < pageCount &&
    (top === undefined || (Number.isFinite(top) && top >= 0 && top <= 1));
}

function pageDestination({pageIndex, top}, height) {
  const view = top === undefined ? '/Fit' : `/XYZ null ${decimal((1 - top) * height)} null`;
  return `[${pageObject(pageIndex)} 0 R ${view}]`;
}

function internalAnchors(anchors, pageCount) {
  if (!Array.isArray(anchors) || anchors.length > maxSceneCommands) throw new TypeError('Invalid PDF anchors');
  const destinations = new Map();
  for (const anchor of anchors) {
    const {id} = anchor ?? {};
    if (typeof id !== 'string' || !id.trim() || id.length > maxTextLength || destinations.has(id) ||
        !validDestination(anchor, pageCount)) throw new TypeError('Invalid PDF anchor');
    destinations.set(id, anchor);
  }
  return destinations;
}

function linkAnnotations(links, anchors, space, area, allocate) {
  if (links === undefined) return [];
  if (!Array.isArray(links) || links.length > maxSceneCommands) throw new TypeError('Invalid PDF links');
  const xScale = area.width / space.width;
  const yScale = area.height / space.height;
  const annotations = [];
  for (const link of links) {
    const [x, y, width, height] = rectangle(link, 'Invalid PDF link rectangle');
    if (typeof link.target !== 'string' || !link.target.trim() || link.target.length > maxTextLength) {
      throw new TypeError('Invalid PDF link target');
    }
    const target = anchors.get(link.target);
    // Section filtering can remove targets. In that case leave the related
    // artwork visible without adding a broken annotation.
    if (!target) continue;
    const left = Math.max(0, x);
    const top = Math.max(0, y);
    const right = Math.min(space.width, x + width);
    const bottom = Math.min(space.height, y + height);
    if (right <= left || bottom <= top) continue;
    const bounds = [area.x + left * xScale, area.y + area.height - bottom * yScale,
      area.x + right * xScale, area.y + area.height - top * yScale];
    annotations.push({id: allocate(), bounds, target});
  }
  return annotations;
}

function searchDrawing(runs, space, area) {
  if (runs === undefined) return '';
  if (!Array.isArray(runs)) throw new TypeError('Invalid PDF text layer');
  const xScale = area.width / space.width;
  const yScale = area.height / space.height;
  const drawing = [];
  for (const run of runs) {
    const {text, x, y, width, size} = run ?? {};
    if (typeof text !== 'string' || ![x, y, width, size].every(Number.isFinite) ||
      x < 0 || x > space.width || y < 0 || y > space.height || width <= 0 || width > space.width * 2 ||
      size <= 0 || size > space.height) {
      throw new TypeError('Invalid PDF text run');
    }
    if (!text.trim()) continue;
    const fontSize = size * yScale;
    // Render mode 3 leaves the original artwork untouched. Standard
    // Helvetica x glyphs (500 units) provide selectable bounds while
    // ActualText carries the exact text, including scripts the font lacks.
    const glyphs = 'x'.repeat(Array.from(text).length);
    const stretch = 200 * (width * xScale) / (fontSize * glyphs.length);
    const start = area.x + x * xScale;
    const baseline = area.y + area.height - y * yScale;
    drawing.push(`/Span << /ActualText ${textString(text)} >> BDC\n` +
      `BT /SearchFont ${fontSize.toFixed(4)} Tf 3 Tr ${stretch.toFixed(4)} Tz 1 0 0 1 ${start.toFixed(4)} ${baseline.toFixed(4)} Tm (${glyphs}) Tj ET\nEMC\n`);
  }
  return drawing.join('');
}

// The browser renders RGB JPEG pages. Generated PDF syntax is ASCII, so its
// string offsets equal byte offsets even when the document text is Unicode.
export function createPDF(pages, {width = 842, height = 595, title, subject, bookmarks = [], anchors = [], textSpace = {width, height}} = {}) {
  if (!pages.length || !positiveInteger(width) || !positiveInteger(height) ||
    width > maxPageDimension || height > maxPageDimension) {
    throw new RangeError('Invalid PDF page dimensions or page count');
  }
  if ((title !== undefined && typeof title !== 'string') || (subject !== undefined && typeof subject !== 'string')) {
    throw new TypeError('Invalid PDF metadata');
  }
  if (!positiveInteger(textSpace?.width) || !positiveInteger(textSpace?.height) ||
    textSpace.width > maxPageDimension || textSpace.height > maxPageDimension) {
    throw new RangeError('Invalid PDF text coordinates');
  }
  if (!Array.isArray(bookmarks) || bookmarks.some(bookmark => {
    const {title} = bookmark ?? {};
    return typeof title !== 'string' || !title.trim() || !validDestination(bookmark, pages.length);
  })) {
    throw new TypeError('Invalid PDF bookmark');
  }
  const destinations = internalAnchors(anchors, pages.length);
  const hasInfo = Boolean(title || subject);
  const info = pageObject(pages.length);
  const outline = info + Number(hasInfo);
  const searchFont = outline + (bookmarks.length ? bookmarks.length + 1 : 0);
  const searchable = pages.some(page => page?.textRuns?.length);
  const hasVector = pages.some(page => page?.vector !== undefined);
  const vectorFont = searchFont + Number(searchable);
  const vectorBold = vectorFont + 1;
  let nextObject = vectorFont + (hasVector ? 2 : 0);
  const allocate = () => nextObject++;
  const header = searchable || hasVector ? '%PDF-1.5\n' : '%PDF-1.4\n';
  const segments = [header, binaryComment];
  const offsets = [0];
  let byteOffset = header.length + binaryComment.length;

  function writeObject(id, ...parts) {
    offsets[id] = byteOffset;
    const object = [`${id} 0 obj\n`, ...parts, '\nendobj\n'];
    for (const part of object) {
      byteOffset += typeof part === 'string' ? part.length : part.size;
      segments.push(part);
    }
  }

  writeObject(1, `<< /Type /Catalog /Pages 2 0 R${bookmarks.length ? ` /Outlines ${outline} 0 R` : ''} >>`);
  const pageReferences = pages.map((_, index) => `${pageObject(index)} 0 R`).join(' ');
  writeObject(2, `<< /Type /Pages /Count ${pages.length} /Kids [${pageReferences}] >>`);
  for (const [index, image] of pages.entries()) {
    const {jpeg, width: pixelsWide, height: pixelsHigh} = image;
    if (!(jpeg instanceof Blob) || jpeg.type !== 'image/jpeg' || !jpeg.size ||
      !positiveInteger(pixelsWide) || !positiveInteger(pixelsHigh)) {
      throw new TypeError('Invalid JPEG page');
    }
    const page = pageObject(index);
    const contents = page + 1;
    const picture = page + 2;
    const scale = Math.min(width / pixelsWide, height / pixelsHigh);
    const imageWidth = pixelsWide * scale;
    const imageHeight = pixelsHigh * scale;
    const x = (width - imageWidth) / 2;
    const y = (height - imageHeight) / 2;
    const matrix = numbers([imageWidth, 0, 0, imageHeight, x, y]);
    const area = {x, y, width: imageWidth, height: imageHeight};
    const text = searchDrawing(image.textRuns, textSpace, area);
    const glyphs = glyphImages(image.vector?.glyphs, allocate);
    const vector = vectorDrawing(image.vector, textSpace, area, glyphs);
    const links = linkAnnotations(image.links, destinations, textSpace, area, allocate);
    const annotations = links.length ? ` /Annots [${links.map(link => `${link.id} 0 R`).join(' ')}]` : '';
    const fontReferences = (text ? ` /SearchFont ${searchFont} 0 R` : '') +
      (vector ? ` /VectorFont ${vectorFont} 0 R /VectorBold ${vectorBold} 0 R` : '');
    const fonts = fontReferences ? ` /Font <<${fontReferences} >>` : '';
    const images = glyphs.map(glyph => ` /${glyph.name} ${glyph.id} 0 R`).join('');
    const drawing = `q\n${matrix} cm\n/PageImage Do\nQ\n${vector}${text}`;

    writeObject(page, `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 ${width} ${height}]\n` +
      `/Resources << /XObject << /PageImage ${picture} 0 R${images} >>${fonts} >> /Contents ${contents} 0 R${annotations} >>`);
    writeObject(contents, `<< /Length ${drawing.length} >>\nstream\n${drawing}endstream`);
    writeObject(picture, `<< /Type /XObject /Subtype /Image /Width ${pixelsWide} /Height ${pixelsHigh}\n` +
      `/ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length ${jpeg.size} >>\nstream\n`, jpeg, '\nendstream');
    for (const glyph of glyphs) writeGlyph(writeObject, glyph);
    for (const {id, bounds, target} of links) {
      writeObject(id, `<< /Type /Annot /Subtype /Link /Rect [${numbers(bounds)}] /Border [0 0 0] /Dest ${pageDestination(target, height)} >>`);
    }
  }

  if (hasInfo) writeObject(info, `<< /Producer ${textString('ImpactGuard')}` +
    `${title ? ` /Title ${textString(title)}` : ''}${subject ? ` /Subject ${textString(subject)}` : ''} >>`);
  if (bookmarks.length) {
    writeObject(outline, `<< /Type /Outlines /First ${outline + 1} 0 R /Last ${outline + bookmarks.length} 0 R /Count ${bookmarks.length} >>`);
    for (const [index, bookmark] of bookmarks.entries()) {
      const item = outline + 1 + index;
      const previous = index ? ` /Prev ${item - 1} 0 R` : '';
      const next = index + 1 < bookmarks.length ? ` /Next ${item + 1} 0 R` : '';
      writeObject(item, `<< /Title ${textString(bookmark.title)} /Parent ${outline} 0 R` +
        `${previous}${next} /Dest ${pageDestination(bookmark, height)} >>`);
    }
  }
  if (searchable) writeObject(searchFont, '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>');
  if (hasVector) {
    writeObject(vectorFont, '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>');
    writeObject(vectorBold, '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>');
  }

  if (byteOffset > 9999999999) throw new RangeError('PDF exceeds cross-reference table capacity');
  const entries = offsets.slice(1).map(offset => `${String(offset).padStart(10, '0')} 00000 n \n`).join('');
  segments.push(`xref\n0 ${offsets.length}\n0000000000 65535 f \n${entries}` +
    `trailer\n<< /Size ${offsets.length} /Root 1 0 R${hasInfo ? ` /Info ${info} 0 R` : ''} >>\nstartxref\n${byteOffset}\n%%EOF\n`);
  return new Blob(segments, {type: 'application/pdf'});
}
