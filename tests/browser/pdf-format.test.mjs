import assert from 'node:assert/strict';
import test from 'node:test';
import {createPDF} from '../../internal/server/static/pdf-format.js';

test('raster PDF includes the original binary images and a byte-accurate multi-page index', async () => {
  const jpegPayloads = [
    Buffer.from([0xff, 0xd8, 0x80, 0xff, 0xd9]),
    Buffer.from([0xff, 0xd8, 0, 10, 13, 0xc3, 0xbd, 0xff, 0xd9]),
  ];
  const pdf = createPDF(jpegPayloads.map(payload => ({
    jpeg: new Blob([payload], {type: 'image/jpeg'}), width: 1200, height: 600,
  })));
  assert.equal(pdf.type, 'application/pdf');
  const bytes = Buffer.from(await pdf.arrayBuffer());
  const source = bytes.toString('latin1');
  assert.equal(source.slice(0, 9), '%PDF-1.4\n');
  assert.deepEqual(bytes.subarray(9, 15), Buffer.from([0x25, 0xe2, 0xe3, 0xcf, 0xd3, 0x0a]));
  assert.match(source, /\/Pages \/Count 2 \/Kids \[3 0 R 6 0 R\]/);
  assert.match(source, /\/MediaBox \[0 0 842 595\]/);
  assert.match(source, /842\.0000 0\.0000 0\.0000 421\.0000 0\.0000 87\.0000 cm/);

  const offset = Number(source.match(/\nstartxref\n(\d+)\n%%EOF\n$/)[1]);
  assert.equal(source.slice(offset, offset + 9), 'xref\n0 9\n');
  assert.equal(source.slice(offset + 9, offset + 29), '0000000000 65535 f \n');
  for (let id = 1; id <= 8; id += 1) {
    const position = offset + 9 + id * 20;
    const entry = source.slice(position, position + 20);
    assert.match(entry, /^\d{10} 00000 n \n$/);
    assert.equal(source.slice(Number(entry.slice(0, 10)), Number(entry.slice(0, 10)) + 8), `${id} 0 obj\n`);
  }

  const streams = [...source.matchAll(/\/Filter \/DCTDecode \/Length (\d+) >>\nstream\n/g)];
  assert.deepEqual(streams.map(match => Number(match[1])), jpegPayloads.map(payload => payload.length));
  for (const [index, match] of streams.entries()) {
    const start = match.index + match[0].length;
    assert.deepEqual(bytes.subarray(start, start + jpegPayloads[index].length), jpegPayloads[index]);
  }
});

test('raster PDF rejects missing pages and non-JPEG canvas output', () => {
  assert.throws(() => createPDF([]), RangeError);
  const png = {jpeg: new Blob(['invalid'], {type: 'image/png'}), width: 12, height: 8};
  assert.throws(() => createPDF([png]), TypeError);
});
