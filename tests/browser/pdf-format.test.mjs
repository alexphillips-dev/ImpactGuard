import assert from 'node:assert/strict';
import test from 'node:test';
import {createPDF, supportsPDFText} from '../../internal/server/static/pdf-format.js';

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

test('PDF diagram writes native paths, readable WinAnsi text, and transparent Unicode glyphs', async () => {
  const label = "Café — € (test) /Actions \\ >>";
  assert.ok(supportsPDFText(label));
  assert.ok(supportsPDFText('Šumava'));
  for (const unsupported of ['应用', 'עברית', 'Šťáva', '🛡️', 'A\nB', '\ud800', '\x00', '\u0081']) {
    assert.equal(supportsPDFText(unsupported), false);
  }
  const page = {...jpegPage, vector: {
    x: 20, y: 24, width: 200, height: 90,
    scene: {width: 100, height: 45, commands: [
      {type: 'rect', x: 0, y: 0, width: 100, height: 34, fill: '#ffffff'},
      {type: 'line', x1: 6, y1: 8, x2: 20, y2: 20, stroke: '#008000', dash: [3, 4]},
      {type: 'circle', x: 25, y: 20, radius: 2, fill: '#443399'},
      {type: 'path', points: [['M', 25, 20], ['C', 30, 20, 42, 20, 45, 23], ['L', 45, 20], ['Z']], stroke: '#443399'},
      {type: 'text', x: 80, y: 20, size: 8, width: 53, text: label, align: 'right', bold: true, color: '#202020'},
      {type: 'text', x: 30, y: 33, size: 8, text: '应用', color: '#202020'},
    ]},
    glyphs: [{x: 30, y: 26, width: 12, height: 9, pixelWidth: 1, pixelHeight: 2,
      rgba: new Uint8ClampedArray([255, 32, 128, 16, 32, 255, 64, 240])}],
  }, textRuns: [{text: '应用', x: 80, y: 90, width: 25, size: 16}]};
  const pdf = createPDF([page], {width: 120, height: 80, textSpace: {width: 240, height: 160}});
  const source = Buffer.from(await pdf.arrayBuffer()).toString('latin1');
  assert.match(source, /1\.0000 0\.0000 0\.0000 -1\.0000 10\.0000 68\.0000 cm\n0 0 100\.0000 45\.0000 re W n/);
  assert.match(source, /0\.0000 0\.5020 0\.0000 RG\n1\.0000 w\n\[3\.0000 4\.0000\] 0 d\n6\.0000 8\.0000 m\n20\.0000 20\.0000 l S/);
  assert.match(source, /30\.0000 20\.0000 42\.0000 20\.0000 45\.0000 23\.0000 c/);
  assert.match(source, /\/Helvetica-Bold \/Encoding \/WinAnsiEncoding/);
  assert.match(source, /\/VectorBold 8\.0000 Tf 0 Tr [\d.]+ Tz 1 0 0 -1 27\.0000 20\.0000 Tm <436166e92097208020287465737429202f416374696f6e73205c203e3e> Tj/);
  assert.match(source, /12\.0000 0\.0000 0\.0000 -9\.0000 30\.0000 35\.0000 cm\n\/Glyph0 Do/);
  assert.match(source, /\/ColorSpace \/DeviceRGB \/SMask \d+ 0 R \/Length 6 >>\nstream\n\xff\x20\x80\x20\xff\x40\nendstream/);
  assert.match(source, /\/ColorSpace \/DeviceGray \/Length 2 >>\nstream\n\x10\xf0\nendstream/);
  assert.ok(source.indexOf('/VectorBold 8.0000 Tf') < source.indexOf('/Glyph0 Do'));
  assert.ok(source.indexOf('/Glyph0 Do') < source.indexOf('/SearchFont 8.0000 Tf'));
  assert.ok(!source.includes(label));
  const unicode = [...source.matchAll(/\/ActualText <([\da-f]+)>/g)].map(match => Buffer.from(match[1], 'hex').swap16().toString('utf16le'));
  assert.deepEqual(unicode, [`\ufeff${label}`, '\ufeff应用']);
});

test('PDF link annotations point to same- and cross-page destinations with byte-accurate indices', async () => {
  const unsafe = 'support /URI (https://example.invalid) >> endobj';
  const link = {x: 50, y: 30, width: 40, height: 20};
  const pdf = createPDF([
    {...jpegPage, links: [{...link, target: unsafe}, {...link, x: -10, target: 'here'},
      {...link, x: 300, target: 'here'}, {...link, target: 'not-present'}]},
    {...jpegPage, links: [{...link, target: 'here'}]},
  ], {
    width: 120, height: 80, textSpace: {width: 240, height: 160}, title: 'Propagation',
    bookmarks: [{title: 'Evidence', pageIndex: 1}],
    anchors: [{id: unsafe, pageIndex: 1, top: 0.25}, {id: 'here', pageIndex: 0}],
  });
  const source = Buffer.from(await pdf.arrayBuffer()).toString('latin1');
  const annotations = [...source.matchAll(/(\d+) 0 obj\n<< \/Type \/Annot \/Subtype \/Link \/Rect \[([^\]]+)\] \/Border \[0 0 0\] \/Dest \[([^\]]+)\] >>/g)];
  assert.equal(annotations.length, 3);
  assert.deepEqual(annotations.map(match => match.slice(2)), [
    ['25.0000 55.0000 45.0000 65.0000', '6 0 R /XYZ null 60.0000 null'],
    ['0.0000 55.0000 15.0000 65.0000', '3 0 R /Fit'],
    ['25.0000 55.0000 45.0000 65.0000', '3 0 R /Fit'],
  ]);
  assert.ok(source.includes(`/Annots [${annotations[0][1]} 0 R ${annotations[1][1]} 0 R]`));
  assert.ok(source.includes(`/Annots [${annotations[2][1]} 0 R]`));
  assert.doesNotMatch(source, /\/URI|\/JavaScript/);
  const offset = Number(source.match(/\nstartxref\n(\d+)\n%%EOF\n$/)[1]);
  const entries = source.slice(offset).match(/\d{10} \d{5} [fn] \n/g);
  for (const [id, entry] of entries.entries()) {
    if (!id) continue;
    assert.ok(source.startsWith(`${id} 0 obj\n`, Number(entry.slice(0, 10))));
  }
});

test('PDF writer bounds vector and annotation inputs before emitting syntax', () => {
  const scene = {width: 100, height: 45};
  const vector = {x: 0, y: 0, width: 100, height: 45, scene: {...scene, commands: []}};
  const page = {...jpegPage, vector};
  for (const [command, error] of [
    [{type: 'raw', value: 'S /PageImage Do'}, /command/],
    [{type: 'rect', x: 0, y: 0, width: 12, height: 6, fill: '#000000 Do'}, /color/],
    [{type: 'path', points: [['M', 0, 0], ['exec', 12, 6]], fill: '#ffffff'}, /path/],
    [{type: 'line', x1: 0, y1: NaN, x2: 10, y2: 10, stroke: '#000000'}, /line/],
    [{type: 'line', x1: 0, y1: 0, x2: 10, y2: 10, stroke: '#000000', dash: [0]}, /stroke/],
  ]) {
    assert.throws(() => createPDF([{...page, vector: {...vector, scene: {...scene, commands: [command]}}}]), error);
  }
  assert.throws(() => createPDF([{...page, vector: {...vector, width: 1000}}]), /vector scene/);
  assert.throws(() => createPDF([{...page, vector: {...vector, scene: {...vector.scene, width: Number.MIN_VALUE}}}]), /vector scene/);
  assert.throws(() => createPDF([{...page, vector: {...vector, glyphs: [
    {x: 0, y: 0, width: 12, height: 12, pixelWidth: 1, pixelHeight: 1, rgba: new Uint8Array(3)},
  ]}}]), /glyph pixels/);
  assert.throws(() => createPDF([{...page, links: [{target: 'id', x: 1, y: 1, width: Infinity, height: 1}]}]), /link rectangle/);
  assert.throws(() => createPDF([page], {anchors: [{id: 'id', pageIndex: 0}, {id: 'id', pageIndex: 0}]}), /anchor/);
  assert.throws(() => createPDF([page], {anchors: [{id: 'id', pageIndex: 0, top: -1}]}), /anchor/);
});
