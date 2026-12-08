import {locale, number} from './i18n.js';
import {element, kindLabel} from './presentation.js';

const storageKey = 'impactguard.hiddenResults';
const resourceKind = /^[a-z][a-z0-9_]{0,31}$/;
const ruleKey = /^[a-z][a-z0-9_]{0,31}:(?:inferred|observed)$/;
const confidenceLevels = ['observed', 'inferred'];

function storedRules() {
  try {
    const stored = sessionStorage.getItem(storageKey);
    const rules = stored && stored.length <= 8192 ? JSON.parse(stored) : [];
    return new Set(Array.isArray(rules) ? rules.filter(key => typeof key === 'string' && ruleKey.test(key)) : []);
  } catch {
    return new Set();
  }
}

export function createResultFilters(menu, onChange) {
  const summary = menu.querySelector('summary');
  const count = menu.querySelector('#result-filter-count');
  const options = menu.querySelector('#result-filter-options');
  const reset = menu.querySelector('#result-filter-reset');
  const rules = storedRules();
  const isHidden = (kind, confidence) => rules.has(`${kind}:${confidence}`);
  const activeRule = () => rules.size ? isHidden : undefined;
  let kinds = [];

  function renderCount() {
    count.textContent = number(rules.size);
    count.hidden = rules.size === 0;
  }

  function setKinds(nextKinds) {
    kinds = nextKinds.filter(kind => resourceKind.test(kind));
    const focused = options.contains(document.activeElement) ? document.activeElement.dataset : null;
    let focusReplacement;
    const savedKinds = [...rules].map(key => key.split(':')[0]);
    const types = [...new Set([...kinds, ...savedKinds])].map(kind => ({kind, label: kindLabel(kind)}));
    types.sort((a, b) => a.label.localeCompare(b.label, locale));
    options.replaceChildren();
    for (const [index, {kind, label}] of types.entries()) {
      const row = element('tr');
      const heading = element('th', label);
      heading.scope = 'row';
      heading.id = `hide-kind-${index}`;
      row.append(heading);
      for (const confidence of confidenceLevels) {
        const cell = element('td');
        const target = element('label', undefined, 'result-filter-check');
        const control = element('input');
        control.type = 'checkbox';
        control.dataset.kind = kind;
        control.dataset.confidence = confidence;
        control.setAttribute('aria-labelledby', `${heading.id} hide-${confidence}`);
        control.checked = isHidden(kind, confidence);
        if (focused?.kind === kind && focused.confidence === confidence) focusReplacement = control;
        target.append(control);
        cell.append(target);
        row.append(cell);
      }
      options.append(row);
    }
    menu.hidden = types.length === 0;
    if (menu.hidden) menu.open = false;
    else if (menu.open && focused) (focusReplacement ?? summary).focus({preventScroll: true});
    renderCount();
  }

  function changed() {
    try {
      if (rules.size) sessionStorage.setItem(storageKey, JSON.stringify([...rules]));
      else sessionStorage.removeItem(storageKey);
    } catch {
      // Continue filtering in this page if session storage is unavailable.
    }
    renderCount();
    onChange(activeRule(), [...rules]);
  }

  options.addEventListener('change', event => {
    const control = event.target;
    const key = `${control.dataset.kind}:${control.dataset.confidence}`;
    if (!ruleKey.test(key)) return;
    if (control.checked) rules.add(key);
    else rules.delete(key);
    changed();
  });
  reset.addEventListener('click', () => {
    rules.clear();
    setKinds(kinds);
    changed();
  });
  menu.addEventListener('keydown', event => {
    if (event.key !== 'Escape' || !menu.open) return;
    event.preventDefault();
    menu.open = false;
    summary.focus();
  });
  for (const event of ['pointerdown', 'focusin']) {
    document.addEventListener(event, event => {
      if (menu.open && !menu.contains(event.target)) menu.open = false;
    });
  }
  return {get isHidden() { return activeRule(); }, get rules() { return [...rules]; }, setKinds};
}
