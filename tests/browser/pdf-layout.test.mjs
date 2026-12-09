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

test('PDF layout fits the active diagram with its metadata, legend, and caption on the first page', async t => {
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
    sections: [{title: 'Dependency diagram', blocks: [{
      type: 'figure', diagram: {width: 1024, height: 608, image: Promise.resolve(diagramImage)},
      note: 'Current view at 112% zoom.',
      legend: [
        {label: 'Observed', style: 'solid'}, {label: 'Inferred', style: 'dashed', tone: 'warning'},
        {label: 'Simulated break', style: 'broken', tone: 'danger'},
      ],
    }]}],
  });
  assert.equal(pdf.type, 'application/pdf');
  assert.equal(pages.length, 1);
  const image = pages[0].find(operation => operation.type === 'image');
  assert.equal(image.image, diagramImage);
  assert.ok(image.height >= 200);
  assert.ok(image.y + image.height < 730);
  assert.ok(Math.abs(image.width / image.height - 1024 / 608) < 0.001);
  const drawing = pages[0].map(operation => operation.text);
  for (const label of ['Example cache pool', 'Storage forecast', 'Current view at 112% zoom.', 'Inferred', 'Simulated break', 'Page 1']) {
    assert.ok(drawing.includes(label), `Missing ${label}`);
  }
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
