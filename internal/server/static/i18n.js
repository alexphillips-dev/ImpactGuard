const english = {tag: 'en-US', direction: 'ltr'};
const emptyCatalog = {messages: {}, plurals: {}};
const root = globalThis.document?.getElementById('impactguard-app');

export function resolveLocale(manifest, requested) {
  const language = String(requested ?? '').trim().replaceAll('_', '-').toLowerCase();
  if (language === 'en' || language.startsWith('en-')) return english;
  const entries = Object.entries(manifest);
  const exact = entries.find(([key, definition]) => key.replaceAll('_', '-').toLowerCase() === language
    || definition.tag.toLowerCase() === language);
  if (exact) return exact[1];
  const [base] = language.split('-');
  if (base === 'zh') return manifest[/-(hant|hk|mo|tw)(-|$)/.test(language) ? 'zh_TW' : 'zh_CN'];
  if (base === 'pt') return manifest['pt_PT'];
  if (base === 'no' || base === 'nn') return manifest['no_NO'];
  return entries.find(([, definition]) => definition.tag.toLowerCase().split('-')[0] === base)?.[1];
}

async function readCatalog(file) {
  const response = await fetch(new URL(`./locales/${file}.json`, import.meta.url), {
    credentials: 'same-origin', signal: AbortSignal.timeout(3000),
  });
  if (!response.ok) throw new Error('Locale file unavailable');
  return response.json();
}

async function loadLocale() {
  if (!root) return [english, emptyCatalog];
  const preferences = root.dataset.locale || root.dataset.apiGateway
    ? [root.dataset.locale || english.tag] : navigator.languages;
  if (!preferences.length || /^en(?:[-_]|$)/i.test(preferences[0])) return [english, emptyCatalog];
  try {
    const manifest = await readCatalog('manifest');
    const chosen = preferences.map(language => resolveLocale(manifest, language)).find(Boolean) ?? english;
    return [chosen, chosen.tag === english.tag ? emptyCatalog : await readCatalog(chosen.tag)];
  } catch {
    return [english, emptyCatalog];
  }
}

const [definition, catalog] = await loadLocale();
export const locale = definition.tag;
export const direction = definition.direction;
const pluralRules = new Intl.PluralRules(locale);
const numbers = new Map();
const dates = new Map();

function formatter(cache, Constructor, options) {
  const key = JSON.stringify(options);
  if (!cache.has(key)) cache.set(key, new Constructor(locale, options));
  return cache.get(key);
}

export function number(value, options = {}) {
  return formatter(numbers, Intl.NumberFormat, options).format(value);
}

export function date(value, options = {dateStyle: 'medium', timeStyle: 'short'}) {
  const timestamp = value instanceof Date ? value.valueOf() : typeof value === 'string' ? Date.parse(value) : value;
  return Number.isFinite(timestamp) ? formatter(dates, Intl.DateTimeFormat, options).format(timestamp) : '';
}

// Registers a message used by a lookup table without formatting it.
export function msg(source) {
  return source;
}

function interpolate(template, values) {
  return template.replace(/\{([A-Za-z][A-Za-z0-9_]*)\}/g, (placeholder, name) => {
    if (!Object.hasOwn(values, name)) return placeholder;
    const value = values[name];
    const formatted = typeof value === 'number' ? number(value) : String(value ?? '');
    return direction === 'rtl' && formatted ? `\u2068${formatted}\u2069` : formatted;
  });
}

export function t(source, values = {}) {
  const translated = Object.hasOwn(catalog.messages, source) ? catalog.messages[source] : source;
  return typeof translated === 'string' ? interpolate(translated, values) : '';
}

export function p(one, other, count, values = {}) {
  const forms = Object.hasOwn(catalog.plurals, other) ? catalog.plurals[other] : {};
  return interpolate(forms[pluralRules.select(count)] ?? forms.other ?? (count === 1 ? one : other), {...values, count});
}

function localizeStaticMarkup(container) {
  const walker = document.createTreeWalker(container, NodeFilter.SHOW_TEXT);
  const nodes = [];
  while (walker.nextNode()) nodes.push(walker.currentNode);
  for (const node of nodes) {
    const source = node.textContent.trim();
    if (source && !node.parentElement.closest('noscript, script, style')) {
      node.textContent = node.textContent.replace(source, () => t(source));
    }
  }
  for (const element of container.querySelectorAll('[aria-label], [placeholder], [title], [alt]')) {
    for (const attribute of ['aria-label', 'placeholder', 'title', 'alt']) {
      if (element.hasAttribute(attribute)) element.setAttribute(attribute, t(element.getAttribute(attribute)));
    }
  }
}

if (root) {
  root.lang = locale;
  root.dir = direction;
  if (root.dataset.i18nRendered !== 'true' && locale !== english.tag) localizeStaticMarkup(root);
  if (!root.dataset.apiGateway) {
    document.documentElement.lang = locale;
    document.documentElement.dir = direction;
    document.title = t(document.title);
  }
}
