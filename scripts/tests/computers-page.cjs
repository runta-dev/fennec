// Menu bar › Computers (FEN-705): offline worker computers, the
// "Temporarily unavailable" sentence, one memory unit on the page.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const uiRoot = path.join(__dirname, '..', '..', 'native', 'macos', 'UI');
const panelJS = fs.readFileSync(path.join(uiRoot, 'panel.js'), 'utf8');
const tailnetJS = fs.readFileSync(path.join(uiRoot, 'tailnet.js'), 'utf8');
const swift = fs.readFileSync(path.join(uiRoot, '..', 'Fennec.swift'), 'utf8');
const catalog = JSON.parse(fs.readFileSync(path.join(uiRoot, 'translations.json'), 'utf8')).messages;
const locales = ['en-US', 'zh-CN'];
const translator = locale => token => {
 const key = String(token).replace(/^\[\[i18n:(.*)\]\]$/, '$1');
 return catalog[key]?.[locale] ?? token;
};

// A forgiving DOM: enough for tailnet.js to build its card and redraw it.
function node(tag = 'div', className = '') {
 const n = {
  tag, className, children: [], dataset: {}, style: {}, attributes: {}, hidden: false, parent: null, selectors: new Map(),
  classList: { add(c) { n.className += ' ' + c; }, remove() {}, toggle() {}, contains: c => n.className.split(/\s+/).includes(c) },
  append(...kids) { for (const k of kids) { if (k && typeof k === 'object') k.parent = n; n.children.push(typeof k === 'string' ? { text: k, children: [] } : k); } },
  prepend(...kids) { n.children.unshift(...kids); },
  replaceChildren(...kids) { n.children = []; n.append(...kids); },
  replaceWith(other) { const p = n.parent; if (p) { p.children[p.children.indexOf(n)] = other; other.parent = p; } },
  before() {}, after() {}, remove() {}, focus() {}, close() {}, showModal() {},
  setAttribute(k, v) { n.attributes[k] = v; }, removeAttribute(k) { delete n.attributes[k]; },
  insertAdjacentHTML() {}, addEventListener() {},
  querySelector(sel) { if (!n.selectors.has(sel)) n.selectors.set(sel, node('div')); return n.selectors.get(sel); },
  querySelectorAll() { return []; },
  get firstChild() { return n.children[0] || (n.children[0] = node()); },
 };
 return n;
}
const text = n => [n.textContent ?? n.text ?? '', ...(n.children || []).map(text)].join(' ');

function loadTailnet(locale) {
 const computers = node('section');
 const document = {
  body: node('body'),
  createElement: tag => node(tag),
  createTextNode: value => ({ text: value, children: [] }),
  querySelector: sel => sel === '#computers' ? computers : null,
 };
 const window = { updateComputerCount() {} };
 const context = vm.createContext({ window, document, localStorage: { getItem: () => null, setItem() {}, removeItem() {} }, translate: translator(locale), send() {}, setTimeout, console });
 vm.runInContext(tailnetJS, context);
 const card = computers.children.find(c => c.id === 'tailnet-card');
 assert.ok(card, 'tailnet card is added to Computers');
 return { window, card };
}

const running = {
 state: 'running', this_device: 'me',
 devices: [
  { id: 'me', name: 'macbook', online: true },
  { id: 'w1', name: 'build-box', os: 'linux', online: true, computer: { alias: 'build-box', metrics: { cpu_percent: 12.5, memory_used_bytes: 4e9, memory_total_bytes: 16e9 } } },
 ],
};

// 1. Offline, worker computers say Offline / No internet connection like the
// cloud computer card, not their last "Online" and frozen numbers.
for (const locale of locales) {
 const t = translator(locale);
 const { window, card } = loadTailnet(locale);
 window.renderTailnet(running);
 assert.ok(text(card).includes(t('[[i18n:ui.tailnet_online]]')), `${locale}: online worker listed`);
 assert.equal(window.tailnetComputerCount, 1);
 window.renderTailnet({ error: 'offline' });
 const offline = text(card);
 assert.ok(offline.includes(t('[[i18n:ui.offline]]')), `${locale}: offline badge`);
 assert.ok(offline.includes(t('[[i18n:ui.offline_waiting_for_network]]')), `${locale}: no internet connection`);
 assert.ok(!offline.includes(t('[[i18n:ui.tailnet_online]]')), `${locale}: no stale "Online" while offline`);
 assert.ok(!offline.includes('build-box'), `${locale}: no stale worker row while offline`);
 assert.equal(window.tailnetComputerCount, 0, 'offline workers are not counted as connected');
 // Back online, the next status shows the list again.
 window.renderTailnet(running);
 assert.ok(text(card).includes('build-box'), `${locale}: list returns once online`);
}
const loadTailnetSwift = swift.match(/private func loadTailnet\(probe: Bool = false\) \{[\s\S]*?\n    \}/)[0];
assert.ok(!/guard authorized, isOnline/.test(loadTailnetSwift), 'loadTailnet must not return silently offline');
assert.ok(loadTailnetSwift.includes('guard isOnline else { render("renderTailnet", [["error": "offline"]])'), 'offline renders the offline tailnet card');
assert.ok(!/authorized, isOnline, tailnetShown/.test(swift), 'the tailnet poll keeps running offline');

// 2. The sentence under a badge never repeats the badge (FEN-666 checked the
// keys; this checks the words: zh-CN "unavailable" read the badge twice).
const render = panelJS.match(/function drawRuntimeMetrics\(\) \{[\s\S]*?\n\}/)[0];
for (const locale of locales) {
 for (const status of ['unavailable', undefined, 'paused', 'failed', 'offline', 'setup_failed']) {
  const card = node('card');
  const context = vm.createContext({ lastMetricsPayload: { ready: false, status }, ensureRuntimeMetricsCard: () => card, document: { createElement: tag => node(tag) }, translate: translator(locale) });
  vm.runInContext(render, context);
  vm.runInContext('drawRuntimeMetrics()', context);
  const [head, body] = card.children;
  const badge = head.children[1].textContent;
  const message = body.children[0].textContent;
  assert.ok(!message.includes(badge), `${locale} ${status}: "${message}" repeats the badge "${badge}"`);
 }
}

// 3. One memory unit on the page: This Mac and every meter say GB, so the
// cloud computer's spec does too.
const spec = panelJS.match(/#rt-card-spec'\)\.textContent = [^\n]*/)[0];
assert.ok(!spec.includes("' GiB'"), 'cloud computer spec must not say GiB');
assert.ok(spec.includes("' GB'"), 'cloud computer spec says GB like This Mac');
assert.ok(/Math\.round\(p\.memory_total_bytes \/ 1073741824\) \+ ' GB'/.test(tailnetJS), 'This Mac says GB');
