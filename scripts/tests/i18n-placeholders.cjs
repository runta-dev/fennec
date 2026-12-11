// Catch uninterpolated {placeholders} in native/macos/UI copy and verify the
// fixed cloud sign-in, plans confirm, and tailnet startup paths.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const { loadPanel } = require('./lib/dom.cjs');

const uiRoot = path.join(__dirname, '..', '..', 'native', 'macos', 'UI');
const catalog = JSON.parse(fs.readFileSync(path.join(uiRoot, 'translations.json'), 'utf8')).messages;
const placeholderPattern = /\{([a-zA-Z0-9_]+)\}/g;

function placeholdersFor(entry) {
  const names = new Set();
  for (const text of Object.values(entry || {})) {
    if (typeof text !== 'string') continue;
    for (const m of text.matchAll(placeholderPattern)) names.add(m[1]);
  }
  return [...names];
}

function findPlaceholderIssues(files, messages) {
  const issues = [];
  for (const { name, source } of files) {
    const lines = source.split('\n');
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      for (const m of line.matchAll(/["'`]\[\[i18n:([a-zA-Z][a-zA-Z0-9_.]*)\]\]["'`]\s*\.replace(?:All)?\s*\(/g)) {
        issues.push(`${name}:${i + 1}: ${m[1]} calls .replace() on an untranslated [[i18n:...]] token`);
      }
      for (const m of line.matchAll(/data-i18n(?:-(?:aria-label|placeholder|title))?=["']([a-zA-Z][a-zA-Z0-9_.]*)["']/g)) {
        const phs = placeholdersFor(messages[m[1]]);
        if (phs.length) issues.push(`${name}:${i + 1}: static data-i18n ${m[1]} cannot interpolate {${phs.join(', ')}}`);
      }
      const ctx = lines.slice(Math.max(0, i - 1), Math.min(lines.length, i + 10)).join('\n');
      for (const m of line.matchAll(/\[\[i18n:([a-zA-Z][a-zA-Z0-9_.]*)\]\]/g)) {
        const key = m[1];
        const phs = placeholdersFor(messages[key]);
        if (!phs.length) continue;
        // Skip helpers that pass a validated object (e.g. card() for brand/last4).
        if (/text\([^)]*,\s*card\(\)\s*\)/.test(line)) continue;
        const missing = phs.filter(p => !ctx.includes(`{${p}}`) && !new RegExp(`\\b${p}\\s*[:,}]`).test(ctx));
        if (missing.length) issues.push(`${name}:${i + 1}: ${key} missing placeholder arg(s) {${missing.join(', ')}}`);
      }
      for (const m of line.matchAll(/providerText\(['"]([a-zA-Z0-9_.]+)['"]\)/g)) {
        const key = 'ui.' + m[1];
        const phs = placeholdersFor(messages[key]);
        if (!phs.length) continue;
        const missing = phs.filter(p => !ctx.includes(`{${p}}`));
        if (missing.length) issues.push(`${name}:${i + 1}: ${key} missing placeholder arg(s) {${missing.join(', ')}}`);
      }
    }
  }
  return issues;
}

// Self-check: happy path passes, raw token replace / missing arg / static data-i18n fail.
{
  const sample = { 'ui.sample': { 'en-US': 'Hello {name}' } };
  assert.deepEqual(findPlaceholderIssues([{ name: 'ok.js', source: `translate('[[i18n:ui.sample]]').replace('{name}', who);` }], sample), []);
  assert.equal(findPlaceholderIssues([{ name: 'raw.js', source: `'[[i18n:ui.sample]]'.replace('{name}', who);` }], sample).length, 1);
  assert.equal(findPlaceholderIssues([{ name: 'missing.js', source: `el.textContent = translate('[[i18n:ui.sample]]');` }], sample).length, 1);
  assert.equal(findPlaceholderIssues([{ name: 'static.html', source: `<p data-i18n="ui.sample"></p>` }], sample).length, 1);
}

// Check all native/macos/UI source files.
const uiFiles = fs.readdirSync(uiRoot)
  .filter(f => /\.(js|html)$/.test(f))
  .map(name => ({ name, source: fs.readFileSync(path.join(uiRoot, name), 'utf8') }));
assert.deepEqual(findPlaceholderIssues(uiFiles, catalog), []);

const translateIn = locale => source => String(source).replace(/\[\[i18n:([a-zA-Z][a-zA-Z0-9_.]*)\]\]/g, (token, key) => catalog[key]?.[locale] ?? catalog[key]?.['en-US'] ?? token);

// Ask 1: Sign in on cloud confirm dialog uses general copy with no placeholder in every language.
for (const locale of Object.keys(catalog['ui.use_mac_account_on_cloud'])) {
  assert.doesNotMatch(catalog['ui.use_mac_account_on_cloud'][locale], placeholderPattern, `${locale}: no placeholder`);
}
{
  const { context, document, window } = loadPanel();
  context.translate = translateIn('en-US');
  vm.runInContext(`
    authorized = true; takeoverSelectionKnown = true; expandedAgent = 'cursor';
    takeoverAgents = new Set(['cursor']); activeTakeoverAgents = new Set(['cursor']);
    nativeAccountStates.set('cursor:cloud', { status: 'signed_out', accounts: [] });
    nativeAccountStates.set('cursor:local', { status: 'signed_in', accounts: [{ email: 'alex@example.com', provider: 'cursor', subscription: 'Ultra' }] });
  `, context);
  window.renderAgents([{ id: 'cursor', name: 'Cursor CLI', icon: 'cursor.svg', installed: true, cloudSupported: true }]);
  const items = document.querySelectorAll('#detail-cursor .native-account-menu-item');
  const signIn = items.find(el => el.textContent === '[[i18n:ui.sign_in_on_cloud]]');
  assert.ok(signIn, 'Sign in on cloud menu item rendered');
  signIn.onclick({ stopPropagation() {} });
  const body = translateIn('en-US')(document.querySelector('#codex-desktop-dialog .confirmation-dialog-hint').textContent);
  assert.equal(body, catalog['ui.use_mac_account_on_cloud']['en-US']);
  assert.doesNotMatch(body, placeholderPattern);
}

// Ask 2a: plans.js confirm state never renders raw {brand}/{last4} when card() is absent.
{
  const { context, document, window } = loadPanel();
  context.translate = translateIn('en-US');
  context.tab = () => {};
  context.send = () => {};
  context.renderPlanRows = () => {};
  vm.runInContext(fs.readFileSync(path.join(uiRoot, 'plans.js'), 'utf8'), context, { filename: 'plans.js' });
  window.renderPlanPurchase({ state: 'quote_expired', plan: 'pro' });
  const withoutCard = document.querySelector('#plans').textContent;
  assert.doesNotMatch(withoutCard, placeholderPattern, 'plans confirm without card leaks no placeholder');
  window.renderPlan({ billing: { plan: 'starter' }, default_card: { brand: 'Visa', last4: '4242' } });
  const withCard = document.querySelector('#plans').textContent;
  assert.ok(withCard.includes('Visa ending 4242'), 'plans confirm renders card details when present');
  assert.doesNotMatch(withCard, placeholderPattern);
}

// Ask 2b: tailnet.js loaded before locale.js with cached in_use never leaves raw {refs}.
{
  const listeners = {};
  const node = (tag = 'div', className = '') => {
    const n = {
      tag, className, children: [], dataset: {}, style: {}, attributes: {}, hidden: false, selectors: new Map(),
      classList: { add(c) { n.className += ' ' + c; }, remove() {}, toggle() {}, contains: () => false },
      append(...kids) { for (const k of kids) n.children.push(typeof k === 'string' ? { text: k, children: [] } : k); },
      prepend(...kids) { n.children.unshift(...kids); },
      replaceChildren(...kids) { n.children = []; n.append(...kids); },
      replaceWith() {}, before() {}, after() {}, remove() {}, focus() {}, close() {}, showModal() {},
      setAttribute(k, v) { n.attributes[k] = v; }, removeAttribute(k) { delete n.attributes[k]; },
      insertAdjacentHTML() {}, addEventListener() {},
      querySelector(sel) { if (!n.selectors.has(sel)) n.selectors.set(sel, node('div')); return n.selectors.get(sel); },
      querySelectorAll() { return []; },
      get firstChild() { return n.children[0] || (n.children[0] = node()); },
    };
    return n;
  };
  const collectText = n => [n.textContent ?? n.text ?? '', ...(n.children || []).map(collectText)].join(' ');
  const computers = node('section');
  const cached = JSON.stringify({
    state: 'running', this_device: 'me',
    devices: [
      { id: 'me', name: 'macbook', online: true },
      { id: 'w1', name: 'build-box', os: 'linux', online: true, computer: { alias: 'build-box', in_use: ['FEN-123'] } },
    ],
  });
  const doc = {
    body: node('body'),
    createElement: tag => node(tag),
    createTextNode: value => ({ text: value, children: [] }),
    querySelector: sel => (sel === '#computers' ? computers : null),
    addEventListener: (type, fn) => { (listeners[type] ||= []).push(fn); },
  };
  const context = vm.createContext({
    window: { updateComputerCount() {} }, document: doc,
    localStorage: { getItem: k => (k === 'tailnet_status_cache' ? cached : null), setItem() {}, removeItem() {} },
    send() {}, setTimeout, console,
  });
  vm.runInContext(fs.readFileSync(path.join(uiRoot, 'tailnet.js'), 'utf8'), context, { filename: 'tailnet.js' });
  const beforeLocale = translateIn('en-US')(collectText(computers));
  assert.doesNotMatch(beforeLocale, placeholderPattern, 'tailnet before locale.js leaks no {refs}');
  context.translate = translateIn('en-US');
  for (const fn of listeners.DOMContentLoaded || []) fn();
  const afterLocale = translateIn('en-US')(collectText(computers));
  assert.ok(afterLocale.includes('Working on FEN-123'), 'tailnet rerenders in_use once locale.js loads');
  assert.doesNotMatch(afterLocale, placeholderPattern);
}

console.log('i18n-placeholders ok');
