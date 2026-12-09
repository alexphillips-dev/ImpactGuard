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

const jpegPage = {jpeg: new Blob(['fixture'], {type: 'image/jpeg'}), width: 12, height: 8};

test('PDF metadata and section bookmarks preserve Unicode and use internal page destinations', async () => {
  const title = 'Résumé · dépendances — 探索 🛡️';
  const subject = 'سجل الصيانة (تجريبي)';
  const escaped = 'Evidence (\u005cx) /Actions >>\nendobj';
  const pdf = createPDF([jpegPage, jpegPage], {title, subject, bookmarks: [
    {title: 'Diagram', pageIndex: 0},
    {title: escaped, pageIndex: 1, top: 0.2},
    {title: 'ملحق\ud800', pageIndex: 1, top: 0.75},
  ]});
  const source = Buffer.from(await pdf.arrayBuffer()).toString('latin1');
  const decodeText = value => {
    const utf16 = Buffer.from(value, 'hex').swap16().toString('utf16le');
    assert.equal(utf16.charCodeAt(0), 0xfeff);
    return utf16.slice(1);
  };
  assert.match(source, /\/Catalog \/Pages 2 0 R \/Outlines 10 0 R/);
  assert.match(source, /\/Outlines \/First 11 0 R \/Last 13 0 R \/Count 3/);
  assert.match(source, /\/Parent 10 0 R \/Next 12 0 R \/Dest \[3 0 R \/Fit\]/);
  assert.match(source, /\/Parent 10 0 R \/Prev 11 0 R \/Next 13 0 R \/Dest \[6 0 R \/XYZ null 476\.0000 null\]/);
  assert.match(source, /\/Parent 10 0 R \/Prev 12 0 R \/Dest \[6 0 R \/XYZ null 148\.7500 null\]/);
  assert.match(source, /trailer\n<< \/Size 14 \/Root 1 0 R \/Info 9 0 R >>/);
  assert.equal(decodeText(source.match(/\/Producer <([\da-f]+)>/)[1]), 'ImpactGuard');
  assert.equal(decodeText(source.match(/\/Subject <([\da-f]+)>/)[1]), subject);
  assert.deepEqual([...source.matchAll(/\/Title <([\da-f]+)>/g)].map(match => decodeText(match[1])),
    [title, 'Diagram', escaped, 'ملحق\ufffd']);
  assert.ok(!source.includes(escaped));

  const offset = Number(source.match(/\nstartxref\n(\d+)\n%%EOF\n$/)[1]);
  const entries = source.slice(offset).match(/\d{10} \d{5} [fn] \n/g);
  assert.equal(entries.length, 14);
  for (const [id, entry] of entries.entries()) {
    if (!id) continue;
    assert.ok(source.startsWith(`${id} 0 obj\n`, Number(entry.slice(0, 10))));
  }
});

test('PDF packaging rejects invalid metadata and bookmark destinations', () => {
  assert.throws(() => createPDF([jpegPage], {subject: {}}), /metadata/);
  for (const bookmark of [null, {title: '', pageIndex: 0}, {title: 'Invalid', pageIndex: 1},
    {title: 'Invalid', pageIndex: 0.25}, {title: 'Invalid', pageIndex: 0, top: NaN},
    {title: 'Invalid', pageIndex: 0, top: 1.5}]) {
    assert.throws(() => createPDF([jpegPage], {bookmarks: [bookmark]}), /bookmark/);
  }
});

test('PDF adds Unicode search text at the original artwork coordinates', async () => {
  const text = '/mnt/user/应用 (é)';
  const page = {...jpegPage, textRuns: [{text, x: 20, y: 12, width: 36, size: 12}]};
  const pdf = createPDF([page, jpegPage], {width: 60, height: 40, textSpace: {width: 120, height: 80}});
  const source = Buffer.from(await pdf.arrayBuffer()).toString('latin1');
  assert.ok(source.startsWith('%PDF-1.5\n'));
  assert.match(source, /\/Font << \/SearchFont 9 0 R >>/);
  assert.equal(source.match(/\/SearchFont 9 0 R/g).length, 1);
  assert.match(source, /9 0 obj\n<< \/Type \/Font \/Subtype \/Type1 \/BaseFont \/Helvetica >>/);
  const actualText = Buffer.from(source.match(/\/ActualText <([\da-f]+)>/)[1], 'hex').swap16().toString('utf16le');
  assert.equal(actualText, `\ufeff${text}`);
  assert.match(source, /\/SearchFont 6\.0000 Tf 3 Tr [\d.]+ Tz 1 0 0 1 10\.0000 34\.0000 Tm \(x+\) Tj/);
  assert.ok(source.indexOf('/PageImage Do') < source.indexOf('/ActualText'));
  const stream = source.match(/<< \/Length (\d+) >>\nstream\n([\s\S]+?)endstream/);
  assert.equal(Number(stream[1]), stream[2].length);
  assert.throws(() => createPDF([{...page, textRuns: [{text, x: Infinity, y: 1, width: 1, size: 1}]}]), /text run/);
});
