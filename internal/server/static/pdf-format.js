const binaryComment = new Uint8Array([0x25, 0xe2, 0xe3, 0xcf, 0xd3, 0x0a]);
const maxPageDimension = 14400;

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
export function createPDF(pages, {width = 842, height = 595, title, subject, bookmarks = [], textSpace = {width, height}} = {}) {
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
    const {title, pageIndex, top} = bookmark ?? {};
    return typeof title !== 'string' || !title.trim() || !Number.isInteger(pageIndex) || pageIndex < 0 ||
      pageIndex >= pages.length || (top !== undefined && (!Number.isFinite(top) || top < 0 || top > 1));
  })) {
    throw new TypeError('Invalid PDF bookmark');
  }
  const hasInfo = Boolean(title || subject);
  const info = pageObject(pages.length);
  const outline = info + Number(hasInfo);
  const searchFont = outline + (bookmarks.length ? bookmarks.length + 1 : 0);
  const searchable = pages.some(page => page?.textRuns?.length);
  const header = searchable ? '%PDF-1.5\n' : '%PDF-1.4\n';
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
    const matrix = [imageWidth, 0, 0, imageHeight, x, y].map(value => value.toFixed(4)).join(' ');
    const text = searchDrawing(image.textRuns, textSpace, {x, y, width: imageWidth, height: imageHeight});
    const fonts = text ? ` /Font << /SearchFont ${searchFont} 0 R >>` : '';
    const drawing = `q\n${matrix} cm\n/PageImage Do\nQ\n${text}`;

    writeObject(page, `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 ${width} ${height}]\n` +
      `/Resources << /XObject << /PageImage ${picture} 0 R >>${fonts} >> /Contents ${contents} 0 R >>`);
    writeObject(contents, `<< /Length ${drawing.length} >>\nstream\n${drawing}endstream`);
    writeObject(picture, `<< /Type /XObject /Subtype /Image /Width ${pixelsWide} /Height ${pixelsHigh}\n` +
      `/ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length ${jpeg.size} >>\nstream\n`, jpeg, '\nendstream');
  }

  if (hasInfo) writeObject(info, `<< /Producer ${textString('ImpactGuard')}` +
    `${title ? ` /Title ${textString(title)}` : ''}${subject ? ` /Subject ${textString(subject)}` : ''} >>`);
  if (bookmarks.length) {
    writeObject(outline, `<< /Type /Outlines /First ${outline + 1} 0 R /Last ${outline + bookmarks.length} 0 R /Count ${bookmarks.length} >>`);
    for (const [index, bookmark] of bookmarks.entries()) {
      const item = outline + 1 + index;
      const location = bookmark.top === undefined ? '/Fit' : `/XYZ null ${((1 - bookmark.top) * height).toFixed(4)} null`;
      const previous = index ? ` /Prev ${item - 1} 0 R` : '';
      const next = index + 1 < bookmarks.length ? ` /Next ${item + 1} 0 R` : '';
      writeObject(item, `<< /Title ${textString(bookmark.title)} /Parent ${outline} 0 R` +
        `${previous}${next} /Dest [${pageObject(bookmark.pageIndex)} 0 R ${location}] >>`);
    }
  }
  if (searchable) writeObject(searchFont, '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>');

  if (byteOffset > 9999999999) throw new RangeError('PDF exceeds cross-reference table capacity');
  const entries = offsets.slice(1).map(offset => `${String(offset).padStart(10, '0')} 00000 n \n`).join('');
  segments.push(`xref\n0 ${offsets.length}\n0000000000 65535 f \n${entries}` +
    `trailer\n<< /Size ${offsets.length} /Root 1 0 R${hasInfo ? ` /Info ${info} 0 R` : ''} >>\nstartxref\n${byteOffset}\n%%EOF\n`);
  return new Blob(segments, {type: 'application/pdf'});
}
