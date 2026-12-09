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
    setLineDash() {},
    fillRect() {},
    roundRect() {},
    measureText(text) {
      const size = Number.parseFloat(this.font.split(' ')[1]);
      return {width: [...text].length * size * 0.55, fontBoundingBoxAscent: size * 0.8};
    },
    fillText(text, x, y) { page.push({type: 'text', text, x, y}); },
    drawImage(image, x, y, width, height) { page.push({type: 'image', image, x, y, width, height}); },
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

test('PDF layout maximizes the diagram on a dedicated page between the summary and evidence', async t => {
  const pages = recordCanvas(t);
  const diagramImage = {};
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
      diagram: {width: 1024, height: 608, image: Promise.resolve(diagramImage)},
      note: 'Current view at 112% zoom.',
      legend: [
        {label: 'Observed', style: 'solid'}, {label: 'Inferred', style: 'dashed', tone: 'warning'},
        {label: 'Simulated break', style: 'broken', tone: 'danger'},
      ],
    }}, {title: 'Evidence', blocks: [{type: 'paragraph', text: 'Fixture storage evidence'}]}],
  });
  assert.equal(pdf.type, 'application/pdf');
  assert.equal(pages.length, 3);
  assert.deepEqual(pages.map(page => page.filter(operation => operation.type === 'image').length), [0, 1, 0]);
  const image = pages[1].find(operation => operation.type === 'image');
  assert.equal(image.image, diagramImage);
  assert.ok(Math.abs(image.width - 1064) < 0.001);
  assert.ok(image.y + image.height < 730);
  assert.ok(Math.abs(image.width / image.height - 1024 / 608) < 0.001);
  const text = pages.map(page => page.map(operation => operation.text).filter(Boolean));
  assert.ok(text[0].includes('Example cache pool') && text[0].includes('Storage forecast'));
  assert.ok(text[2].includes('Fixture storage evidence'));
  assert.ok(!text[1].some(label => ['Example cache pool', 'Storage forecast', 'Fixture storage evidence'].includes(label)));
  for (const label of ['Dependency diagram', 'Current view at 112% zoom.', 'Inferred', 'Simulated break', 'Page 2']) {
    assert.ok(text[1].includes(label), `Missing ${label}`);
  }
});

test('PDF layout uses the full available height for a tall diagram and adds no trailing blank page', async t => {
  const pages = recordCanvas(t);
  const diagram = {width: 600, height: 1050, image: Promise.resolve({})};
  await renderWorkspacePDF({title: 'Dependency Map', sections: [{title: 'Diagram', figure: {diagram}}]});
  assert.equal(pages.length, 2);
  const image = pages[1].find(operation => operation.type === 'image');
  assert.equal(image.y, 28);
  assert.equal(image.height, 702);
  assert.ok(Math.abs(image.width / image.height - diagram.width / diagram.height) < 0.001);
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
