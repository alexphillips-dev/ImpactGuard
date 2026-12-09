const excluded = [
  '[hidden]', '[aria-hidden="true"]', '.sr-only', 'svg', 'script', 'style', 'input', 'select',
  '.impact-export', '[aria-labelledby="impact-export-heading"]', '.planner-legend',
].join(', ');
const reportControls = [
  '.component-button', '[data-overview-node]', '[data-impact-id]', '[data-planner-step]',
].join(', ');
const headings = 'h1, h2, h3, h4, h5, h6';

const clean = text => text.replace(/\s+/gu, ' ').trim();

function readable(element) {
  if (element.closest(excluded) || !element.getClientRects().length) return false;
  if (element.tagName === 'BUTTON' && !element.matches(reportControls)) return false;
  const collapsed = element.parentElement?.closest('details:not([open])');
  return !collapsed || element.closest('summary')?.parentElement === collapsed;
}

function renderedText(element) {
  if (element.nodeType === Node.TEXT_NODE) return element.nodeValue;
  if (element.nodeType !== Node.ELEMENT_NODE || !readable(element)) return '';
  if (element.tagName === 'BUTTON' && element.getAttribute('aria-label')) return element.getAttribute('aria-label');
  return [...element.childNodes].map(renderedText).filter(Boolean).join(' ');
}

function definitionRows(list) {
  const items = [];
  let labels = [];
  let values = [];
  const flush = () => {
    if (labels.length && values.length) items.push({label: labels.join(' · '), value: values.join(' · ')});
    labels = [];
    values = [];
  };
  for (const item of list.querySelectorAll('dt, dd')) {
    if (item.closest('dl') !== list) continue;
    const text = clean(renderedText(item));
    if (!text) continue;
    if (item.tagName === 'DT') {
      if (values.length) flush();
      labels.push(text);
    } else {
      values.push(text);
    }
  }
  flush();
  return items;
}

function toneForSeverity(value) {
  if (value === 'critical' || value === 'high' || value === 'error') return 'danger';
  if (value === 'warning' || value === 'moderate') return 'warning';
  return 'info';
}

// Use the visible screen's headings and evidence pairs without exporting UI
// actions, nodes removed by filters, or material inside a closed disclosure.
export function pdfSectionBlocks(region, skipHeading) {
  if (!region || !readable(region)) return [];
  const blocks = [];

  function add(type, text) {
    const value = clean(text);
    if (value) blocks.push({type, text: value});
  }

  function walk(element) {
    if (element.nodeType === Node.TEXT_NODE) {
      add('paragraph', element.nodeValue);
      return;
    }
    if (element.nodeType !== Node.ELEMENT_NODE || !readable(element) || element === skipHeading) return;
    if (element.matches(headings)) {
      add('heading', renderedText(element));
      return;
    }
    if (element.matches('.impact-finding')) {
      const header = element.querySelector(':scope > .impact-row-header');
      const notes = [...element.querySelectorAll(':scope > p')].map(item => clean(renderedText(item))).filter(Boolean);
      if (header && notes.length) {
        blocks.push({type: 'callout', title: clean(renderedText(header)), text: notes.join(' · '),
          tone: toneForSeverity(element.dataset.severity)});
        for (const evidence of element.querySelectorAll(':scope > .impact-evidence')) walk(evidence);
        return;
      }
    }
    if (element.matches('dl')) {
      const items = definitionRows(element);
      if (items.length) blocks.push({type: 'facts', items});
      return;
    }
    if (element.matches('li')) {
      if (element.matches('.impact-row') || element.querySelector('ul, ol, dl, section, article')) {
        for (const child of element.childNodes) walk(child);
      } else {
        add('bullet', renderedText(element));
      }
      return;
    }
    if (element.matches('p, summary, pre, span, strong, button, .impact-row-header, .planner-counts, .planner-reviewed-step')) {
      add('paragraph', renderedText(element));
      return;
    }
    for (const child of element.childNodes) walk(child);
  }

  walk(region);
  return blocks;
}

export function pdfSections(regions) {
  const sections = [];
  for (const {element, title, when} of regions) {
    if (!element || !readable(element) || (when && !when())) continue;
    const heading = title ? null : [...element.querySelectorAll(headings)].find(readable);
    const blocks = pdfSectionBlocks(element, heading);
    if (blocks.length) sections.push({title: title || (heading && clean(renderedText(heading))), blocks});
  }
  return sections;
}
