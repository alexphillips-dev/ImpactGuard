import {readFile, readdir, writeFile} from 'node:fs/promises';
import {setTimeout as delay} from 'node:timers/promises';
import {runInNewContext} from 'node:vm';

const repo = new URL('../', import.meta.url);
const staticRoot = new URL('internal/server/static/', repo);
const catalogs = new URL('locales/', staticRoot);
const native = new URL('integrations/unraid7/web/', repo);
const read = async file => readFile(file, 'utf8');
const json = async file => JSON.parse(await read(file));
const write = (file, value) => writeFile(file, JSON.stringify(value, null, 2) + '\n');
const manifest = await json(new URL('manifest.json', catalogs));
const languages = new Map(Object.values(manifest).map(entry => [entry.tag, entry.service]));
const messages = new Set();
const plurals = new Map();
const quote = String.raw`("(?:[^"\\\r\n]|\\.)*"|'(?:[^'\\\r\n]|\\.)*')`;
const singularCall = new RegExp(String.raw`\b(?:t|msg|ig_t)\(\s*` + quote, 'g');
const apiCall = new RegExp(String.raw`\big_api_error\(\s*\d+,\s*` + quote, 'g');
const pluralCall = new RegExp(String.raw`\bp\(\s*` + quote + String.raw`\s*,\s*` + quote, 'g');
const literal = source => runInNewContext(source, Object.create(null), {timeout: 500});

for (const [directory, names] of [[staticRoot, await readdir(staticRoot)], [native, await readdir(native)]]) {
  for (const name of names.filter(name => /\.(js|php|page)$/.test(name))) {
    const code = await read(new URL(name, directory));
    for (const pattern of [singularCall, apiCall]) {
      for (const [, value] of code.matchAll(pattern)) messages.add(literal(value));
    }
    for (const [, singular, plural] of code.matchAll(pluralCall)) {
      const one = literal(singular);
      const other = literal(plural);
      if (plurals.has(other) && plurals.get(other) !== one) throw new Error(`Conflicting singular form for ${other}`);
      plurals.set(other, one);
    }
  }
}

const html = await read(new URL('index.html', staticRoot));
const decodeHTML = value => value.replace(/&(amp|lt|gt|apos|quot|nbsp);/g, (_, key) => ({
  amp: '&', lt: '<', gt: '>', apos: "'", quot: '"', nbsp: ' ',
})[key]);
for (const [token] of html.matchAll(/<!--[\s\S]*?-->|<[^>]*>|[^<]+/g)) {
  if (token.startsWith('<!--')) continue;
  if (token.startsWith('<')) {
    for (const [, value] of token.matchAll(/\b(?:aria-label|placeholder|title|alt)="([^"]*)"/g)) {
      if (/\p{L}/u.test(value)) messages.add(decodeHTML(value));
    }
  } else if (/\p{L}/u.test(token)) messages.add(decodeHTML(token.trim()));
}
messages.delete('ImpactGuard');

const options = process.argv.slice(2);
const translateMissing = options.includes('--translate');
const single = options.find(option => option.startsWith('--locale='))?.slice(9);
const print = options.includes('--list');
const refreshContext = options.includes('--refresh-context');
const englishSources = [...messages].sort();
const pluralSources = [...plurals].sort(([a], [b]) => a < b ? -1 : 1);
const signature = text => [...text.matchAll(/\{[A-Za-z][A-Za-z0-9_]*\}/g)].map(match => match[0]).sort().join('|');
const terminology = /ImpactGuard|Unraid|Docker|libvirt|ZFS|Btrfs|XFS|WebGUI|SHFS|CSRF|CIDR/gi;
const sharedTechnicalText = new Set(['Unraid WebGUI', 'Localhost HTTP', 'Docker runtime']);
const terms = text => [...text.matchAll(terminology)].map(match => match[0].toLowerCase()).sort().join('|');
const valid = (source, text) => typeof text === 'string' && Boolean(text.trim())
  && signature(source) === signature(text) && terms(source) === terms(text)
  && !/ZXQARG|ЗКСКАРГ|⟦\s*998899\d+\s*⟧|<\/?[A-Za-z][^>]*>/i.test(text);
const translated = (source, value) => valid(source, value) && (source !== value
  || sharedTechnicalText.has(source) || !/[a-z]{3} [a-z]{3}/i.test(source));
const context = new Map([
  ['Fit', 'Fit diagram to view'],
  ['Evidence', 'Collected evidence'],
  ['Observed', 'Directly observed'],
  ['Inferred', 'Inferred from available evidence'],
  ['Live', 'Active connection'],
  ['Configured', 'Configured assignment'],
  ['Unconfirmed', 'Unconfirmed reference'],
  ['Share-level', 'Unraid user-share level'],
  ['Share-level · possible backing', 'Unraid user-share level · Possible underlying storage'],
  ['{count} share-level', '{count} at user-share level'],
  ['{count} share-level ({possible} with possible backing)', '{count} at user-share level ({possible} with possible underlying storage)'],
  ['{count} physically verified', '{count} with verified physical storage'],
  ['Share configuration', 'User share configuration'],
  ['Unraid share inventory and configured storage policy', 'Unraid user share inventory and configured storage policy'],
  ['Files found only on this pool', 'Files whose only reported storage location was verified on this storage pool'],
  ['Entries with unverified backing', 'Entries whose storage location could not be verified'],
  ['Pool members', 'Number of devices in the storage pool'],
  ['pool member', 'member device of a storage pool'],
  ['Mirror', 'Mirrored storage layout'],
]);

if (print) {
  console.log(JSON.stringify({messages: englishSources, plurals: Object.fromEntries(pluralSources)}, null, 2));
  process.exit(0);
}
if (single && !languages.has(single)) throw new Error(`Unknown locale ${single}`);

function entriesBatches(entries) {
  const batches = [];
  let batch = [];
  let length = 0;
  for (const entry of entries) {
    const size = encodeURIComponent(entry.source).length + 12;
    if (batch.length && (length + size > 5600 || batch.length >= 54)) {
      batches.push(batch);
      batch = [];
      length = 0;
    }
    batch.push(entry);
    length += size;
  }
  if (batch.length) batches.push(batch);
  return batches;
}

async function translate(entries, target) {
  const url = new URL('https://translate.googleapis.com/translate_a/t');
  for (const [name, value] of Object.entries({client: 'dict-chrome-ex', sl: 'en', tl: target})) {
    url.searchParams.set(name, value);
  }
  const protectedWords = entries.map(({source}) => {
    const words = [];
    const text = source.replace(new RegExp(String.raw`\{[A-Za-z][A-Za-z0-9_]*\}|` + terminology.source, 'gi'), word => {
      const token = `⟦998899${words.length}⟧`;
      words.push(word);
      return token;
    });
    url.searchParams.append('q', text);
    return words;
  });
  for (let attempt = 0; ; attempt += 1) {
    try {
      const response = await fetch(url, {signal: AbortSignal.timeout(20000)});
      if (!response.ok) throw new Error(`Translation service HTTP ${response.status}`);
      const data = await response.json();
      if (!Array.isArray(data) || data.length !== entries.length || data.some(value => typeof value !== 'string')) {
        throw new Error('Translation service returned an unexpected number of strings');
      }
      return data.map((value, index) => value.trim().replace(/⟦\s*998899(\d+)\s*⟧/g, (token, position) =>
        protectedWords[index][Number(position)] ?? token));
    } catch (error) {
      if (attempt >= 3) throw error;
      await delay(1500 * (attempt + 1));
    }
  }
}

function countSamples(tag) {
  const rules = new Intl.PluralRules(tag);
  const categories = rules.resolvedOptions().pluralCategories;
  const candidates = [1, 2, 5, 3, 11, 0, 12, 21, 101, ...Array.from({length: 200}, (_, index) => index),
    1.5, 0.2, 2.5, 5.2, 10.7, 1000000];
  const samples = new Map(categories.map(category => [category, [...new Set(candidates.filter(n => rules.select(n) === category))]]));
  for (const [category, values] of samples) {
    if (!values.length) throw new Error(`Missing CLDR example for ${tag} ${category}`);
  }
  return samples;
}

function restoreCount(text, sample, tag) {
  const digits = new Intl.NumberFormat(tag, {useGrouping: false});
  return text.replace(/[\p{Nd}]+(?:[.\u00a0\u202f ,\u066b\u066c][\p{Nd}]+)*/gu, token => {
    const plain = Array.from(token).map(char => {
      for (let digit = 0; digit < 10; digit += 1) {
        if (char === digits.format(digit)) return String(digit);
      }
      return char;
    }).join('');
    if (plain === String(sample) || token === new Intl.NumberFormat(tag).format(sample)
      || (sample === 1000000 && plain.replace(/[ .,'\u00a0\u202f\u066c]/g, '') === '1000000')
      || (!Number.isInteger(sample) && plain.replace(/[,\u066b]/, '.') === String(sample))) return '{count}';
    return token;
  });
}

async function build(tag, service) {
  const file = new URL(`${tag}.json`, catalogs);
  const prior = await json(file).catch(error => {
    if (error.code !== 'ENOENT') throw error;
    return {messages: {}, plurals: {}};
  });
  const output = {messages: {}, plurals: {}};
  const pending = [];
  const samples = countSamples(tag);
  for (const source of englishSources) {
    const translationSource = context.get(source) ?? source;
    if (tag === 'en-US') output.messages[source] = source;
    else if (translated(translationSource, prior.messages[source]) && !(refreshContext && context.has(source))) {
      output.messages[source] = prior.messages[source];
    }
    else pending.push({
      source: translationSource,
      accept: value => {
        if (!translated(translationSource, value)) return false;
        output.messages[source] = value;
        return true;
      },
    });
  }
  for (const [other, one] of pluralSources) {
    const forms = {};
    output.plurals[other] = forms;
    if (signature(one) !== signature(other)) throw new Error(`Plural source placeholders differ: ${other}`);
    for (const [category, examples] of samples) {
      if (tag === 'en-US') forms[category] = category === 'one' ? one : other;
      else if (valid(other, prior.plurals[other]?.[category])) forms[category] = prior.plurals[other][category];
      else {
        const sample = examples[0];
        pending.push({
          source: (sample === 1 ? one : other).replace('{count}', String(sample)),
          fallback: sample === 1 ? one : other,
          accept: value => {
            const restored = restoreCount(value, sample, tag);
            if (!valid(other, restored)) return false;
            forms[category] = restored;
            return true;
          },
          acceptFallback: value => {
            if (!valid(other, value)) return false;
            forms[category] = value;
            return true;
          },
        });
      }
    }
  }
  if (pending.length && !translateMissing) throw new Error(`${tag}: missing or invalid translations for ${pending.length} messages or plural forms`);
  const snapshot = () => ({
    messages: Object.fromEntries(englishSources.filter(key => Object.hasOwn(output.messages, key)).map(key => [key, output.messages[key]])),
    plurals: Object.fromEntries(pluralSources.map(([key]) => [key, Object.fromEntries([...samples.keys()]
      .filter(category => Object.hasOwn(output.plurals[key], category)).map(category => [category, output.plurals[key][category]]))])),
  });
  const rejected = [];
  for (const batch of entriesBatches(pending)) {
    const results = await translate(batch, service);
    for (const [index, entry] of batch.entries()) {
      if (!entry.accept(results[index])) rejected.push(entry);
    }
    await write(file, snapshot());
  }
  const remaining = [];
  for (const batch of entriesBatches(rejected.map(entry => ({source: entry.fallback ?? entry.source, entry})))) {
    const results = await translate(batch, service);
    for (const [index, {entry, source}] of batch.entries()) {
      if (!(entry.acceptFallback ?? entry.accept)(results[index])) remaining.push(source);
    }
    await write(file, snapshot());
  }
  if (remaining.length) throw new Error(`${tag}: altered placeholders in ${JSON.stringify(remaining)}`);
  const final = snapshot();
  if (translateMissing) await write(file, final);
  else if (JSON.stringify(final) !== JSON.stringify(prior)) throw new Error(`${tag}: catalog is stale`);
  console.log(`${tag}: ${englishSources.length} messages and ${pluralSources.length * samples.size} plural forms`);
}

const queue = [...languages].filter(([tag]) => !single || tag === single);
const errors = [];
await Promise.all(Array.from({length: translateMissing ? 6 : 1}, async () => {
  while (queue.length) {
    const [tag, service] = queue.shift();
    try {
      await build(tag, service);
    } catch (error) {
      errors.push(`${tag}: ${error.message}`);
    }
  }
}));
if (errors.length) throw new Error(errors.join('\n'));
