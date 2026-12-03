// Agent account row overflow menu: it opens from the real renderAgents row in
// both run locations, and it is placed where the card's clipping cannot hide it.
const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');

const css = fs.readFileSync('native/macos/UI/panel.css', 'utf8');
const source = fs.readFileSync('native/macos/UI/panel.js', 'utf8');

// Every rule whose selector list names one of the given simple selectors as a whole selector.
function rulesFor(names) {
  const out = [];
  for (const match of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const selectors = match[1].split(',').map(s => s.trim());
    if (selectors.some(s => names.includes(s))) out.push({ selector: match[1].trim(), body: match[2] });
  }
  return out;
}

// The account card is a 44px scroller inside the fold, the detail, the agent list card
// and main, all of which clip; an absolutely positioned menu shows only a sliver.
const card = rulesFor(['.native-account-card']).map(r => r.body).join(';');
assert.match(card, /height:44px/);
assert.match(card, /overflow-y:auto/);
const list = rulesFor(['.native-account-menu-list']).map(r => r.body).join(';');
assert.match(list, /position:fixed/, 'the account menu escapes the clipping card');
assert.doesNotMatch(list, /position:absolute/);
// A transform, filter or containment on an ancestor would trap the fixed menu inside it again.
const ancestors = ['body', 'main', '#agents', '#agent-list', '.card', '.agent', '.agent-fold', '.agent-fold.open', '.agent-fold-clip', '.detail', '.native-account-card', '.native-account-row', '.native-account-menu'];
for (const rule of rulesFor(ancestors)) {
  assert.doesNotMatch(rule.body, /(^|;)\s*(transform|filter|backdrop-filter|perspective|contain|will-change)\s*:/, rule.selector + ' would contain the fixed account menu');
}

class ClassList {
  constructor(el) { this.el = el; }
  get values() { return (this.el.className || '').split(/\s+/).filter(Boolean); }
  add(...names) { this.el.className = [...new Set([...this.values, ...names])].join(' '); }
  remove(...names) { this.el.className = this.values.filter(n => !names.includes(n)).join(' '); }
  toggle(name, force) { const on = force ?? !this.contains(name); on ? this.add(name) : this.remove(name); return on; }
  contains(name) { return this.values.includes(name); }
}
function matchesCompound(el, compound) {
  if (!(el instanceof El)) return false;
  const not = [];
  compound = compound.replace(/:not\(([^)]*)\)/g, (_, inner) => { not.push(inner); return ''; });
  for (const part of compound.match(/[.#]?[\w-]+|\[[^\]]+\]/g) || []) {
    if (part[0] === '.') { if (!el.classList.contains(part.slice(1))) return false; }
    else if (part[0] === '#') { if (el.id !== part.slice(1)) return false; }
    else if (part[0] === '[') {
      const [, name, value] = part.match(/^\[([\w-]+)(?:="([^"]*)")?\]$/);
      const actual = name === 'hidden' ? (el.hidden ? '' : null) : el.getAttribute(name);
      if (actual === null || actual === undefined || (value !== undefined && actual !== value)) return false;
    } else if (el.tagName !== part.toUpperCase()) return false;
  }
  return not.every(inner => !matchesCompound(el, inner));
}
function matches(el, selector) {
  return selector.split(',').some(group => {
    const parts = group.trim().split(/\s+/);
    if (!matchesCompound(el, parts.pop())) return false;
    let node = el.parentNode;
    for (let i = parts.length - 1; i >= 0; i--) {
      while (node && !matchesCompound(node, parts[i])) node = node.parentNode;
      if (!node) return false;
      node = node.parentNode;
    }
    return true;
  });
}
function parseHTML(html) {
  const root = new El('template'); let node = root;
  for (const token of html.match(/<\/?[\w-]+[^>]*>|[^<]+/g) || []) {
    if (token.startsWith('</')) { node = node.parentNode || root; continue; }
    if (!token.startsWith('<')) { if (token.trim()) node.append(token); continue; }
    const [, tag, attrs] = token.match(/^<([\w-]+)([^>]*)>$/);
    const child = new El(tag);
    for (const [, name, , value = ''] of attrs.matchAll(/([\w:-]+)(="([^"]*)")?/g)) {
      if (name === 'class') child.className = value; else if (name === 'id') child.id = value;
      else if (name === 'hidden') child.hidden = true; else if (name === 'disabled') child.disabled = true;
      else child.setAttribute(name, value);
    }
    node.append(child);
    if (!/^(img|input|br|path|circle|rect)$/.test(tag) && !token.endsWith('/>')) node = child;
  }
  return [...root.children];
}
class El {
  constructor(tag) {
    this.tagName = String(tag).toUpperCase(); this.children = []; this.parentNode = null; this.attributes = {};
    this.dataset = {}; this.style = {}; this.className = ''; this.id = ''; this.hidden = false; this.disabled = false;
    this.classList = new ClassList(this); this.text = ''; this.listeners = {}; this.rect = null;
  }
  get textContent() { return this.text + this.children.map(c => c.textContent).join(''); }
  set textContent(value) { this.children = []; this.text = String(value); }
  set innerHTML(html) { this.children = []; this.text = ''; for (const child of parseHTML(html)) this.append(child); }
  get innerHTML() { return ''; }
  get isConnected() { let node = this; while (node.parentNode) node = node.parentNode; return node === documentRoot; }
  append(...nodes) { for (let n of nodes) { if (typeof n === 'string') { const t = new El('#text'); t.text = n; n = t; } n.parentNode?.children.splice(n.parentNode.children.indexOf(n), 1); n.parentNode = this; this.children.push(n); } }
  prepend(...nodes) { const rest = this.children.splice(0); this.append(...nodes); for (const n of rest) this.append(n); }
  replaceChildren(...nodes) { for (const c of this.children) c.parentNode = null; this.children = []; this.append(...nodes); }
  replaceWith(...nodes) { const parent = this.parentNode; if (!parent) return; const i = parent.children.indexOf(this); this.remove(); const rest = parent.children.splice(i); parent.append(...nodes, ...rest); }
  after(...nodes) { const parent = this.parentNode; if (!parent) return; const rest = parent.children.splice(parent.children.indexOf(this) + 1); parent.append(...nodes, ...rest); }
  before(...nodes) { const parent = this.parentNode; if (!parent) return; const rest = parent.children.splice(parent.children.indexOf(this)); parent.append(...nodes, ...rest); }
  insertAdjacentHTML(_, html) { for (const child of parseHTML(html)) this.append(child); }
  insertBefore(node, ref) { if (!ref) return this.append(node); const rest = this.children.splice(this.children.indexOf(ref)); this.append(node, ...rest); }
  remove() { if (this.parentNode) { this.parentNode.children.splice(this.parentNode.children.indexOf(this), 1); this.parentNode = null; } }
  setAttribute(name, value) { this.attributes[name] = String(value); }
  getAttribute(name) { return name in this.attributes ? this.attributes[name] : null; }
  hasAttribute(name) { return name in this.attributes; }
  removeAttribute(name) { delete this.attributes[name]; }
  toggleAttribute(name, force) { const on = force ?? !this.hasAttribute(name); on ? this.setAttribute(name, '') : this.removeAttribute(name); return on; }
  addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); }
  removeEventListener(type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn); }
  dispatchEvent() { return true; }
  descendants() { return this.children.flatMap(c => [c, ...c.descendants()]); }
  querySelectorAll(selector) { return this.descendants().filter(el => matches(el, selector)); }
  querySelector(selector) { return this.querySelectorAll(selector)[0] || (this.closest('.panel-stub') ? stub(selector) : null); }
  closest(selector) { let node = this; while (node && !(node instanceof El && matches(node, selector))) node = node.parentNode; return node || null; }
  matches(selector) { return matches(this, selector); }
  contains(node) { while (node) { if (node === this) return true; node = node.parentNode; } return false; }
  cloneNode() { return new El(this.tagName); }
  getBoundingClientRect() { const r = this.rect || { left: 0, top: 0, width: 0, height: 0 }; return { ...r, right: r.left + r.width, bottom: r.top + r.height, x: r.left, y: r.top }; }
  focus() {} blur() {} scrollIntoView() {} animate() { return { finished: Promise.resolve(), cancel() {} }; }
  get offsetWidth() { return this.getBoundingClientRect().width; }
  get offsetHeight() { return this.getBoundingClientRect().height; }
}

const documentRoot = new El('html');
const body = new El('body'); documentRoot.append(body);
for (const child of parseHTML('<main><section id="agents"><span id="count"></span><div class="card" id="agent-list"></div></section></main>')) body.append(child);
const docListeners = {};
const stubs = new Map();
function stub(selector) {
  if (!stubs.has(selector)) { const el = new El('div'); el.className = 'panel-stub'; stubs.set(selector, el); }
  return stubs.get(selector);
}
const document = {
  documentElement: documentRoot, body,
  createElement: tag => new El(tag),
  createElementNS: (_, tag) => new El(tag),
  createTextNode: text => { const t = new El('#text'); t.text = text; return t; },
  // Panel chrome outside the agent list is a detached stand-in; account menu lookups stay real.
  querySelector: selector => documentRoot.querySelector(selector) || (selector.includes('native-account') ? null : stub(selector)),
  querySelectorAll: selector => documentRoot.querySelectorAll(selector),
  getElementById: id => documentRoot.querySelector('#' + id),
  addEventListener: (type, fn) => (docListeners[type] ||= []).push(fn),
  removeEventListener() {},
  hasFocus: () => true,
};
const sent = [];
const windowObj = {
  innerWidth: 360, innerHeight: 560,
  matchMedia: () => ({ matches: true, addEventListener() {}, addListener() {} }),
  addEventListener() {}, removeEventListener() {},
  webkit: { messageHandlers: { fennec: { postMessage: message => sent.push(message) } } },
};
const context = vm.createContext({
  window: windowObj, document, innerWidth: 360, innerHeight: 560, navigator: { platform: 'MacIntel', userAgent: 'test' },
  matchMedia: windowObj.matchMedia, localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  setTimeout: () => 0, clearTimeout() {}, setInterval: () => 0, clearInterval() {}, requestAnimationFrame: () => 0, cancelAnimationFrame() {},
  queueMicrotask, console, Event: class { constructor(type) { this.type = type; } }, CustomEvent: class {}, MutationObserver: class { observe() {} disconnect() {} },
  ResizeObserver: class { observe() {} disconnect() {} }, IntersectionObserver: class { observe() {} disconnect() {} }, performance: { now: () => 0 },
  getComputedStyle: () => ({ getPropertyValue: () => '' }), Intl, URL, URLSearchParams, Map, Set, JSON, Math, Date, Promise,
});
windowObj.window = windowObj;
vm.runInContext(source, context, { filename: 'panel.js' });

function renderCodexDesktop(location, accountState) {
  vm.runInContext(`
    authorized = true; takeoverSelectionKnown = true; expandedAgent = 'codex-desktop';
    takeoverAgents = new Set(${location === 'cloud' ? "['codex-desktop']" : '[]'});
    activeTakeoverAgents = new Set(takeoverAgents);
    nativeAccountPending = new Set();
  `, context);
  vm.runInContext('nativeAccountStates', context).set('codex:' + location, accountState);
  context.window.renderAgents([{ id: 'codex-desktop', name: 'ChatGPT / Codex Desktop', icon: 'openai.svg', installed: true, cloudSupported: true }]);
  const row = document.querySelector('#detail-codex-desktop .native-account-row');
  assert.ok(row, location + ': account row rendered');
  return row;
}

const signedIn = { status: 'signed_in', accounts: [{ email: 'kefan@runta.com', provider: 'openai-codex', subscription: 'ChatGPT' }] };
for (const location of ['local', 'cloud']) {
  const row = renderCodexDesktop(location, signedIn);
  assert.equal(row.querySelector('.native-account-name').textContent, 'kefan@runta.com');
  const button = row.querySelector('.native-account-menu-button');
  const menu = row.querySelector('.native-account-menu-list');
  assert.ok(button && menu, location + ': overflow menu attached to the account row');
  assert.equal(button.disabled, false, location + ': menu button is clickable');
  assert.equal(menu.hidden, true);
  const accountCard = row.closest('.native-account-card');
  accountCard.rect = { left: 24, top: 130, width: 312, height: 44 };
  button.rect = { left: 302, top: 138, width: 24, height: 28 };
  menu.rect = { left: 0, top: 0, width: 120, height: 66 };

  button.onclick({ stopPropagation() {} });
  assert.equal(menu.hidden, false, location + ': menu opens');
  assert.equal(button.getAttribute('aria-expanded'), 'true');
  assert.deepEqual(menu.querySelectorAll('.native-account-menu-item').map(item => item.textContent), ['[[i18n:ui.refresh]]', '[[i18n:ui.sign_out]]'], location + ': refresh and sign out are offered');
  // Placed in viewport coordinates below the button, right-aligned to it, and past the
  // card's 44px box, which only a viewport-fixed menu can reach unclipped.
  assert.equal(menu.style.top, '170px', location + ': menu placed below the button');
  assert.equal(menu.style.left, '206px', location + ': menu right-aligned to the button');
  const cardBox = accountCard.getBoundingClientRect();
  assert.ok(parseFloat(menu.style.top) + 66 > cardBox.bottom, 'menu extends past the account card');
  assert.ok(parseFloat(menu.style.top) + 66 <= windowObj.innerHeight - 8, 'menu fits in the panel');

  sent.length = 0;
  menu.querySelectorAll('.native-account-menu-item')[0].onclick({ stopPropagation() {} });
  assert.equal(menu.hidden, true, location + ': picking an item closes the menu');
  assert.deepEqual(sent, ['get-agent-account:' + JSON.stringify({ agent: 'codex', location, refresh: true })], location + ': refresh reloads this location');

  button.disabled = false;
  button.onclick({ stopPropagation() {} });
  for (const listener of docListeners.scroll || []) listener({});
  assert.equal(menu.hidden, true, location + ': scrolling closes the fixed menu instead of leaving it behind');
}

// Near the bottom of the panel the menu opens above the button rather than off screen.
{
  const row = renderCodexDesktop('cloud', signedIn);
  const button = row.querySelector('.native-account-menu-button');
  const menu = row.querySelector('.native-account-menu-list');
  button.rect = { left: 302, top: 500, width: 24, height: 28 };
  menu.rect = { left: 0, top: 0, width: 120, height: 66 };
  button.onclick({ stopPropagation() {} });
  assert.equal(menu.style.top, '430px');
}

console.log('account-menu ok');
