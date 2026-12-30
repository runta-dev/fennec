// A minimal DOM for running WebView scripts in a node vm context: elements
// with classes, data and attributes, simple selectors (compound, descendant,
// :not, [attr]), a tiny HTML parser, and listeners that can be dispatched.
const fs = require('node:fs');
const vm = require('node:vm');

class ClassList {
  constructor(el) { this.el = el; }
  get values() { return (this.el.className || '').split(/\s+/).filter(Boolean); }
  add(...names) { this.el.className = [...new Set([...this.values, ...names])].join(' '); }
  remove(...names) { this.el.className = this.values.filter(n => !names.includes(n)).join(' '); }
  toggle(name, force) { const on = force ?? !this.contains(name); if (on) this.add(name); else this.remove(name); return on; }
  contains(name) { return this.values.includes(name); }
}

const dataKey = name => name.slice(5).replace(/-(\w)/g, (_, c) => c.toUpperCase());

class Style {
  setProperty(name, value) { this[name] = String(value); }
}

const compounds = new Map();
function compound(text) {
  if (compounds.has(text)) return compounds.get(text);
  const not = [];
  const tests = (text.replace(/:not\(([^)]*)\)/g, (_, inner) => { not.push(compound(inner)); return ''; }).match(/[.#]?[\w-]+|\[[^\]]+\]/g) || []).map(part => {
    if (part[0] === '.') { const name = part.slice(1); return el => el.classList.contains(name); }
    if (part[0] === '#') { const id = part.slice(1); return el => el.id === id; }
    if (part[0] === '[') {
      const [, name, quoted, bare] = part.match(/^\[([\w-]+)(?:=(?:"([^"]*)"|([^\]"]*)))?\]$/);
      const value = quoted ?? bare;
      return el => {
        const actual = name === 'hidden' ? (el.hidden ? '' : null) : name === 'open' && el.tagName === 'DIALOG' ? (el.open ? '' : null) : el.getAttribute(name);
        return actual !== null && (value === undefined || actual === value);
      };
    }
    const tag = part.toUpperCase();
    return el => el.tagName === tag;
  });
  const test = el => el instanceof El && tests.every(t => t(el)) && !not.some(t => t(el));
  compounds.set(text, test);
  return test;
}

const selectors = new Map();
function matches(el, selector) {
  if (!selectors.has(selector)) selectors.set(selector, selector.split(',').map(group => group.trim().split(/\s+/).map(compound)));
  return selectors.get(selector).some(parts => {
    if (!parts[parts.length - 1](el)) return false;
    let node = el.parentNode;
    for (let i = parts.length - 2; i >= 0; i--) {
      while (node && !parts[i](node)) node = node.parentNode;
      if (!node) return false;
      node = node.parentNode;
    }
    return true;
  });
}

function first(root, selector) {
  for (const c of root.children) { if (matches(c, selector)) return c; const found = first(c, selector); if (found) return found; }
  return null;
}

function parseHTML(html, Element = El) {
  const root = new Element('template'); let node = root;
  for (const token of html.match(/<\/?[\w-]+[^>]*>|[^<]+/g) || []) {
    if (token.startsWith('</')) { node = node.parentNode || root; continue; }
    if (!token.startsWith('<')) { if (token.trim()) node.append(token); continue; }
    const [, tag, attrs] = token.match(/^<([\w-]+)([^>]*)>$/);
    const child = new Element(tag);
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
    this.dataset = {}; this.style = new Style(); this.className = ''; this.id = ''; this.hidden = false; this.disabled = false;
    this.classList = new ClassList(this); this.text = ''; this.listeners = {}; this.rect = null; this.value = '';
  }
  get textContent() { return this.text + this.children.map(c => c.textContent).join(''); }
  set textContent(value) { for (const c of this.children) c.parentNode = null; this.children = []; this.text = String(value); }
  set innerHTML(html) { this.textContent = ''; for (const child of parseHTML(String(html), this.constructor)) this.append(child); }
  get innerHTML() { return ''; }
  get firstChild() { return this.children[0] || null; }
  get lastChild() { return this.children[this.children.length - 1] || null; }
  get isConnected() { let node = this; while (node.parentNode) node = node.parentNode; return node.tagName === 'HTML'; }
  append(...nodes) {
    for (let n of nodes) {
      if (typeof n === 'string') { const t = new El('#text'); t.text = n; n = t; }
      n.parentNode?.children.splice(n.parentNode.children.indexOf(n), 1);
      n.parentNode = this; this.children.push(n);
    }
  }
  prepend(...nodes) { const rest = this.children.splice(0); for (const c of rest) c.parentNode = null; this.append(...nodes, ...rest); }
  replaceChildren(...nodes) { for (const c of this.children) c.parentNode = null; this.children = []; this.text = ''; this.append(...nodes); }
  replaceWith(...nodes) { const parent = this.parentNode; if (!parent) return; const i = parent.children.indexOf(this); this.remove(); const rest = parent.children.splice(i); for (const c of rest) c.parentNode = null; parent.append(...nodes, ...rest); }
  after(...nodes) { const parent = this.parentNode; if (!parent) return; const rest = parent.children.splice(parent.children.indexOf(this) + 1); for (const c of rest) c.parentNode = null; parent.append(...nodes, ...rest); }
  before(...nodes) { const parent = this.parentNode; if (!parent) return; const rest = parent.children.splice(parent.children.indexOf(this)); for (const c of rest) c.parentNode = null; parent.append(...nodes, ...rest); }
  insertAdjacentHTML(_, html) { for (const child of parseHTML(html, this.constructor)) this.append(child); }
  insertBefore(node, ref) { if (!ref) return this.append(node); const rest = this.children.splice(this.children.indexOf(ref)); for (const c of rest) c.parentNode = null; this.append(node, ...rest); }
  remove() { if (this.parentNode) { this.parentNode.children.splice(this.parentNode.children.indexOf(this), 1); this.parentNode = null; } }
  // data-* attributes live in dataset, as the DOM reflects them.
  setAttribute(name, value) { if (name.startsWith('data-')) this.dataset[dataKey(name)] = String(value); else this.attributes[name] = String(value); }
  getAttribute(name) { return (name.startsWith('data-') ? this.dataset[dataKey(name)] : this.attributes[name]) ?? null; }
  hasAttribute(name) { return this.getAttribute(name) !== null; }
  removeAttribute(name) { if (name.startsWith('data-')) delete this.dataset[dataKey(name)]; else delete this.attributes[name]; }
  toggleAttribute(name, force) { const on = force ?? !this.hasAttribute(name); if (on) this.setAttribute(name, ''); else this.removeAttribute(name); return on; }
  addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); }
  removeEventListener(type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn); }
  dispatchEvent() { return true; }
  descendants(out = []) { for (const c of this.children) { out.push(c); c.descendants(out); } return out; }
  querySelectorAll(selector) { return this.descendants().filter(el => matches(el, selector)); }
  querySelector(selector) { return first(this, selector); }
  closest(selector) { let node = this; while (node && !matches(node, selector)) node = node.parentNode; return node || null; }
  matches(selector) { return matches(this, selector); }
  contains(node) { while (node) { if (node === this) return true; node = node.parentNode; } return false; }
  cloneNode() { return new El(this.tagName); }
  getBoundingClientRect() { const r = this.rect || { left: 0, top: 0, width: 0, height: 0 }; return { ...r, right: r.left + r.width, bottom: r.top + r.height, x: r.left, y: r.top }; }
  focus() { if (this.ownerDocument) this.ownerDocument.activeElement = this; }
  blur() { if (this.ownerDocument?.activeElement === this) this.ownerDocument.activeElement = this.ownerDocument.body; }
  // A modal dialog returns focus to the element that had it when it opened.
  showModal() { this.returnFocus = this.ownerDocument?.activeElement; this.open = true; }
  close() { this.open = false; this.returnFocus?.focus(); this.onclose?.(); }
  scrollIntoView() {} setSelectionRange() {}
  animate() { return { finished: Promise.resolve(), cancel() {} }; }
  get offsetWidth() { return this.getBoundingClientRect().width; }
  get offsetHeight() { return this.getBoundingClientRect().height; }
}

let panelScripts = null;
const PANEL_HTML = '<nav><button data-tab="providers"></button></nav><div id="user-menu" hidden></div><main>'
  + '<section id="agents"><div id="agent-list"></div></section>'
  + '<section id="providers"><p id="providers-status"></p><span id="provider-count"></span><div id="provider-list"></div></section>'
  + '<section id="sessions"><div id="runtime-list"></div></section>'
  + '<section id="account"><div id="billing-content"></div></section></main>';

// loadPanel runs the menu bar panel's providers.js and panel.js, in the order
// index.html loads them, over PANEL_HTML. Any other element they look up is a
// detached stand-in, except account menus and dialogs, whose lookups must miss
// while none is open. Messages to the native host collect in sent and reach
// onMessage; dispatch delivers a key or pointer event as the page would.
function loadPanel({ onMessage } = {}) {
  let document;
  class PanelEl extends El {
    get ownerDocument() { return document; }
    querySelector(selector) { return super.querySelector(selector) || (this.closest('.panel-stub') ? stub(this, selector) : null); }
  }
  const stub = (owner, selector) => {
    owner.stubs ||= new Map();
    if (!owner.stubs.has(selector)) { const el = new PanelEl('div'); el.className = 'panel-stub'; owner.stubs.set(selector, el); }
    return owner.stubs.get(selector);
  };
  const make = tag => new PanelEl(tag);
  const root = make('html'), body = make('body'), chrome = make('div');
  root.append(body); body.innerHTML = PANEL_HTML; chrome.className = 'panel-stub';
  const listeners = { window: { capture: [], bubble: [] }, document: { capture: [], bubble: [] } };
  const listen = target => (type, fn, options) => listeners[target][options === true || options?.capture ? 'capture' : 'bubble'].push({ type, fn });
  document = {
    documentElement: root, body, activeElement: body,
    createElement: make, createElementNS: (_, tag) => make(tag),
    createTextNode: text => { const t = make('#text'); t.text = text; return t; },
    querySelector: selector => root.querySelector(selector) || (/native-account|dialog/.test(selector) ? null : stub(chrome, selector)),
    querySelectorAll: selector => root.querySelectorAll(selector),
    getElementById: id => root.querySelector('#' + id),
    addEventListener: listen('document'), removeEventListener() {},
    hasFocus: () => true,
  };
  const sent = [];
  const window = {
    innerWidth: 360, innerHeight: 560,
    matchMedia: () => ({ matches: true, addEventListener() {}, addListener() {} }),
    addEventListener: listen('window'), removeEventListener() {},
    webkit: { messageHandlers: { fennec: { postMessage: message => { sent.push(message); onMessage?.(message); } } } },
  };
  window.window = window;
  const context = vm.createContext({
    window, document, innerWidth: 360, innerHeight: 560, navigator: { platform: 'MacIntel', userAgent: 'test' },
    matchMedia: window.matchMedia, localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    setTimeout: () => 0, clearTimeout() {}, setInterval: () => 0, clearInterval() {}, requestAnimationFrame: () => 0, cancelAnimationFrame() {},
    queueMicrotask, console, Event: class { constructor(type) { this.type = type; } }, CustomEvent: class {}, MutationObserver: class { observe() {} disconnect() {} },
    ResizeObserver: class { observe() {} disconnect() {} }, IntersectionObserver: class { observe() {} disconnect() {} }, performance: { now: () => 0 },
    getComputedStyle: () => ({ getPropertyValue: () => '' }), Intl, URL, URLSearchParams, Map, Set, JSON, Math, Date, Promise,
    // What locale.js, loaded later, provides.
    language: 'en-US', translate: token => token,
  });
  panelScripts ||= ['native-agent-provider.js', 'providers.js', 'panel.js'].map(name => new vm.Script(fs.readFileSync('native/macos/UI/' + name, 'utf8'), { filename: name }));
  for (const script of panelScripts) script.runInContext(context);
  const dispatch = (type, init = {}) => {
    const event = { type, target: body, metaKey: false, ctrlKey: false, altKey: false, shiftKey: false, isComposing: false, defaultPrevented: false, ...init };
    event.preventDefault = () => { event.defaultPrevented = true; };
    event.stopPropagation = () => {};
    for (const phase of [listeners.window.capture, listeners.document.capture, listeners.document.bubble, listeners.window.bubble]) {
      for (const { type: t, fn } of phase) if (t === type) fn(event);
    }
    return event;
  };
  return { context, document, window, body, sent, dispatch };
}

module.exports = { El, loadPanel };
