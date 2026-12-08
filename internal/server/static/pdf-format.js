const binaryComment = new Uint8Array([0x25, 0xe2, 0xe3, 0xcf, 0xd3, 0x0a]);
const maxPageDimension = 14400;

function positiveInteger(value) {
  return Number.isSafeInteger(value) && value > 0;
}

// The browser renders RGB JPEG pages. Only generated ASCII syntax and the
// image bytes enter the PDF, so text offsets equal byte offsets.
export function createPDF(pages, {width = 842, height = 595} = {}) {
  if (!pages.length || !positiveInteger(width) || !positiveInteger(height) ||
    width > maxPageDimension || height > maxPageDimension) {
    throw new RangeError('Invalid PDF page dimensions or page count');
  }
  const header = '%PDF-1.4\n';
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

  writeObject(1, '<< /Type /Catalog /Pages 2 0 R >>');
  const pageReferences = pages.map((_, index) => `${3 + index * 3} 0 R`).join(' ');
  writeObject(2, `<< /Type /Pages /Count ${pages.length} /Kids [${pageReferences}] >>`);
  for (const [index, image] of pages.entries()) {
    const {jpeg, width: pixelsWide, height: pixelsHigh} = image;
    if (!(jpeg instanceof Blob) || jpeg.type !== 'image/jpeg' || !jpeg.size ||
      !positiveInteger(pixelsWide) || !positiveInteger(pixelsHigh)) {
      throw new TypeError('Invalid JPEG page');
    }
    const page = 3 + index * 3;
    const contents = page + 1;
    const picture = page + 2;
    const scale = Math.min(width / pixelsWide, height / pixelsHigh);
    const imageWidth = pixelsWide * scale;
    const imageHeight = pixelsHigh * scale;
    const x = (width - imageWidth) / 2;
    const y = (height - imageHeight) / 2;
    const matrix = [imageWidth, 0, 0, imageHeight, x, y].map(value => value.toFixed(4)).join(' ');
    const drawing = `q\n${matrix} cm\n/PageImage Do\nQ\n`;

    writeObject(page, `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 ${width} ${height}]\n` +
      `/Resources << /XObject << /PageImage ${picture} 0 R >> >> /Contents ${contents} 0 R >>`);
    writeObject(contents, `<< /Length ${drawing.length} >>\nstream\n${drawing}endstream`);
    writeObject(picture, `<< /Type /XObject /Subtype /Image /Width ${pixelsWide} /Height ${pixelsHigh}\n` +
      `/ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length ${jpeg.size} >>\nstream\n`, jpeg, '\nendstream');
  }

  if (byteOffset > 9999999999) throw new RangeError('PDF exceeds cross-reference table capacity');
  const entries = offsets.slice(1).map(offset => `${String(offset).padStart(10, '0')} 00000 n \n`).join('');
  segments.push(`xref\n0 ${offsets.length}\n0000000000 65535 f \n${entries}` +
    `trailer\n<< /Size ${offsets.length} /Root 1 0 R >>\nstartxref\n${byteOffset}\n%%EOF\n`);
  return new Blob(segments, {type: 'application/pdf'});
}
