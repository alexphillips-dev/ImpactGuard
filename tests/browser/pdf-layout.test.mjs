import assert from 'node:assert/strict';
import test from 'node:test';
import {renderWorkspacePDF} from '../../internal/server/static/workspace-pdf.js';

function recordCanvas(t) {
  const pages = [];
  let page = [];
  const context = {
    scale() {},
    beginPath() {},
    fill() {},
    stroke() {},
    save() {},
    restore() {},
    moveTo() {},
    lineTo() {},
    setLineDash(dash) { page.push({type: 'dash', dash}); },
    fillRect() {},
    roundRect() {},
    measureText(text) {
      const size = Number.parseFloat(this.font.split(' ')[1]);
      return {width: [...text].length * size * 0.55, fontBoundingBoxAscent: size * 0.8};
    },
    fillText(text, x, y) { page.push({type: 'text', text, x, y}); },
  };
  const canvas = {
    getContext: () => context,
    toBlob(callback) {
      pages.push(page);
      page = [];
      callback(new Blob([new Uint8Array([0xff, 0xd8, 0xff, 0xd9])], {type: 'image/jpeg'}));
    },
  };
  const previous = globalThis.document;
  globalThis.document = {createElement: () => canvas};
  t.after(() => { globalThis.document = previous; });
  return pages;
}

async function figureBounds(pdf, width, height) {
  const match = Buffer.from(await pdf.arrayBuffer()).toString('latin1').match(new RegExp(
    `([\\d.-]+) 0\\.0+ 0\\.0+ -([\\d.-]+) ([\\d.-]+) ([\\d.-]+) cm\\n0 0 ${width}\\.0+ ${height}\\.0+ re W n`,
  ));
  assert.ok(match, 'Missing vector figure placement and clipping rectangle');
  const [, sx, sy, x, y] = match.map(Number);
  return {x, y: (595 - y) * 792 / 595, width: sx * width * 792 / 595, height: sy * height * 792 / 595};
}

const fixtureDiagram = (width, height) => ({width, height,
  commands: [{type: 'line', x1: 0, y1: 0, x2: width, y2: height, stroke: '#192923'}]});

test('PDF layout maximizes the diagram on a dedicated page between the summary and evidence', async t => {
  const pages = recordCanvas(t);
  const pdf = await renderWorkspacePDF({
    title: 'Maintenance Planner',
    subject: 'Example cache pool',
    facts: [
      {label: 'Snapshot', value: 'Fresh capture'},
      {label: 'Captured', value: 'Dec 9, 2026, 9:00 AM'},
      {label: 'Step', value: 'Step 2 · Simulate disk failure'},
      {label: 'Coverage', value: 'Partial coverage'},
    ],
    metrics: [
      {label: 'Potentially affected', value: '7', tone: 'info'},
      {label: 'Uncertain impact', value: '2', tone: 'warning'},
    ],
    highlights: [{title: 'Storage forecast', text: 'The simulated loss could leave this pool unavailable.', tone: 'warning'}],
    sections: [{title: 'Dependency diagram', figure: {
      diagram: fixtureDiagram(1024, 608),
      note: 'Current view at 112% zoom.',
      legend: [
        {label: 'Observed', style: 'solid'}, {label: 'Inferred', style: 'dashed', tone: 'warning'},
        {label: 'Simulated break', style: 'broken', tone: 'danger'},
      ],
    }}, {title: 'Evidence', blocks: [{type: 'paragraph', text: 'Fixture storage evidence'}]}],
  });
  assert.equal(pdf.type, 'application/pdf');
  assert.equal(pages.length, 3);
  const figure = await figureBounds(pdf, 1024, 608);
  assert.ok(figure.width > 1000);
  assert.ok(figure.y + figure.height < 730);
  assert.ok(Math.abs(figure.width / figure.height - 1024 / 608) < 0.001);
  const text = pages.map(page => page.map(operation => operation.text).filter(Boolean));
  assert.ok(text[0].includes('Example cache pool') && text[0].includes('Storage forecast'));
  assert.ok(text[2].includes('Fixture storage evidence'));
  assert.ok(!text[1].some(label => ['Example cache pool', 'Storage forecast', 'Fixture storage evidence'].includes(label)));
  for (const label of ['Dependency diagram', 'Current view at 112% zoom.', 'Inferred', 'Simulated break', 'Page 2']) {
    assert.ok(text[1].includes(label), `Missing ${label}`);
  }
});

test('PDF legend includes distinct swatches for each supplied network role', async t => {
  const pages = recordCanvas(t);
  const legend = [
    {label: 'Live attachment', style: 'solid'},
    {label: 'Configured connection', style: 'network-configured'},
    {label: 'Saved template connection', style: 'dotted'},
    {label: 'Unconfirmed reference', style: 'unconfirmed', tone: 'warning'},
  ];
  await renderWorkspacePDF({title: 'Dependency Map', sections: [{
    title: 'Diagram', figure: {diagram: fixtureDiagram(800, 540), legend},
  }]});
  assert.equal(pages.length, 2);
  const figure = pages[1];
  assert.deepEqual(figure.filter(op => op.type === 'dash').map(op => op.dash), [[10, 4], [2, 4], [2, 5]]);
  assert.ok(figure.some(op => op.type === 'text' && op.text === '?'));
  for (const {label} of legend) assert.ok(figure.some(op => op.type === 'text' && op.text === label));
});

test('PDF layout uses the full available height for a tall diagram and adds no trailing blank page', async t => {
  const pages = recordCanvas(t);
  const diagram = fixtureDiagram(600, 1050);
  const pdf = await renderWorkspacePDF({title: 'Dependency Map', sections: [{title: 'Diagram', figure: {diagram}}]});
  assert.equal(pages.length, 2);
  const figure = await figureBounds(pdf, 600, 1050);
  assert.ok(Math.abs(figure.y - 60) < 0.01);
  assert.ok(Math.abs(figure.height - 670) < 0.1);
  assert.ok(Math.abs(figure.width / figure.height - diagram.width / diagram.height) < 0.001);
});

test('PDF layout repeats column labels and preserves long technical paths across pages', async t => {
  const pages = recordCanvas(t);
  const path = 'q'.repeat(7200);
  const rows = Array.from({length: 32}, (_, index) => [`Workload ${index}`, '/mnt/user/example', 'Observed']);
  rows.splice(8, 0, ['Long path fixture', {text: path, mono: true}, {text: 'Uncertain', tone: 'warning'}]);
  await renderWorkspacePDF({
    title: 'Dependency Map',
    sections: [{title: 'Relationships', blocks: [{
      type: 'table', columns: [{label: 'Dependent', weight: 2}, {label: 'Prerequisite', weight: 4}, {label: 'Confidence', weight: 1}],
      rows,
    }]}],
  });
  assert.ok(pages.length >= 4);
  for (const [index, page] of pages.entries()) {
    assert.ok(page.some(operation => operation.text === 'Confidence'), `Missing header on page ${index + 1}`);
    assert.ok(page.some(operation => /^(?:q+|Workload \d+)$/u.test(operation.text)), `Empty body on page ${index + 1}`);
    assert.ok(page.every(operation => operation.x >= 50 && operation.x <= 1070 && operation.y <= 778), 'Content clipped');
  }
  const printed = pages.flat().map(operation => operation.text).filter(value => /^q+$/u.test(value)).join('');
  assert.equal(printed, path);
});
