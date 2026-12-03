const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
const copySource = fs.readFileSync('native/macos/UI/wrapped-copy.js', 'utf8');
const source = fs.readFileSync('native/macos/UI/wrapped.js', 'utf8');
const html = fs.readFileSync('native/macos/UI/index.html', 'utf8');
const panelCss = fs.readFileSync('native/macos/UI/panel.css', 'utf8');
const preview = fs.readFileSync('native/macos/UI/wrapped-dialog-preview.html', 'utf8');

function makeNode(tag = 'div') {
  const node = {
    tag,
    hidden: false,
    open: false,
    checked: false,
    disabled: false,
    required: false,
    className: '',
    _text: '',
    _innerHTML: '',
    children: [],
    attrs: {},
    parentNode: null,
    nextElementSibling: null,
    append(...nodes) {
      for (const n of nodes) {
        n.parentNode = this;
        this.children.push(n);
      }
      for (let i = 0; i < this.children.length - 1; i++) {
        this.children[i].nextElementSibling = this.children[i + 1];
      }
    },
    setAttribute(k, v) { this.attrs[k] = v; },
    getAttribute(k) { return this.attrs[k] ?? null; },
    querySelector(s) {
      if (s === 'svg') return this.children.find(c => c.tag === 'svg') || null;
      if (s === '#wrapped-gift-dot') return this.children.find(c => c.id === 'wrapped-gift-dot') || null;
      if (s.startsWith('.') || s.startsWith('[') || s.startsWith('#')) {
        return find(this, s);
      }
      return null;
    },
    querySelectorAll(s) {
      const out = [];
      walk(this, n => { if (match(n, s)) out.push(n); });
      return out;
    },
    showModal() { this.open = true; },
    close() { this.open = false; },
    focus() {}
  };
  Object.defineProperty(node, 'textContent', {
    get() { return this._text; },
    set(v) {
      this._text = v == null ? '' : String(v);
      this._innerHTML = '';
      this.children = [];
    }
  });
  Object.defineProperty(node, 'innerHTML', {
    get() { return this._innerHTML; },
    set(v) {
      this._innerHTML = v == null ? '' : String(v);
      this._text = '';
      this.children = [];
      if (typeof v === 'string' && /<svg\b/i.test(v)) {
        const svg = makeNode('svg');
        svg.parentNode = this;
        this.children.push(svg);
      }
    }
  });
  return node;
}

function walk(node, fn) {
  fn(node);
  for (const c of node.children || []) walk(c, fn);
}

function match(node, selector) {
  if (selector.startsWith('.')) return (node.className || '').split(/\s+/).includes(selector.slice(1));
  if (selector.startsWith('#')) return node.id === selector.slice(1);
  if (selector.startsWith('[data-pane=')) {
    const v = selector.slice('[data-pane="'.length, -2);
    return node.attrs?.['data-pane'] === v || (node.getAttribute && node.getAttribute('data-pane') === v);
  }
  if (selector.startsWith('[data-item=')) {
    const v = selector.slice('[data-item="'.length, -2);
    return node.attrs?.['data-item'] === v || (node.getAttribute && node.getAttribute('data-item') === v);
  }
  return false;
}

function find(root, selector) {
  // Support "parent child" lightly for ".wrapped-lines" under items.
  if (selector.includes(' ')) {
    const [a, b] = selector.split(/\s+/, 2);
    const parent = find(root, a);
    return parent ? find(parent, b) : null;
  }
  if (selector.startsWith('[data-item=')) {
    const v = selector.match(/\[data-item="([^"]+)"\]/)?.[1];
    let found = null;
    walk(root, n => {
      if (!found && (n.attrs?.['data-item'] === v || n.getAttribute?.('data-item') === v)) found = n;
    });
    return found;
  }
  if (selector.startsWith('[data-pane=')) {
    const v = selector.match(/\[data-pane="([^"]+)"\]/)?.[1];
    let found = null;
    walk(root, n => {
      if (!found && (n.attrs?.['data-pane'] === v || n.getAttribute?.('data-pane') === v)) found = n;
    });
    return found;
  }
  if (selector.startsWith('.')) {
    const cls = selector.slice(1);
    let found = null;
    walk(root, n => {
      if (!found && (n.className || '').split(/\s+/).includes(cls)) found = n;
    });
    return found;
  }
  if (selector.startsWith('#')) {
    const id = selector.slice(1);
    let found = null;
    walk(root, n => {
      if (!found && n.id === id) found = n;
    });
    return found;
  }
  return null;
}

const askBox = makeNode('input');
const readLines = makeNode('span');
readLines.className = 'wrapped-lines';
const askLines = makeNode('span');
askLines.className = 'wrapped-lines';
const readItem = makeNode('div');
readItem.setAttribute('data-item', 'read');
readItem.className = 'wrapped-item wrapped-info';
readItem.append(readLines);
const askItem = makeNode('label');
askItem.setAttribute('data-item', 'ask');
askItem.className = 'wrapped-item';
askItem.append(askBox);
askItem.append(askLines);
askBox.className = 'wrapped-ask';

const consentPane = makeNode('div');
consentPane.setAttribute('data-pane', 'consent');
const loadingPane = makeNode('div');
loadingPane.setAttribute('data-pane', 'loading');
loadingPane.hidden = true;
const errorPane = makeNode('div');
errorPane.setAttribute('data-pane', 'error');
errorPane.hidden = true;

const dialogParts = {
  '#wrapped-dialog-title': makeNode('strong'),
  '.wrapped-sub': makeNode('p'),
  '.wrapped-generating': Object.assign(makeNode('strong'), { className: 'wrapped-generating' }),
  '.wrapped-stage': Object.assign(makeNode('p'), { className: 'wrapped-stage' }),
  '.wrapped-wit': Object.assign(makeNode('p'), { className: 'wrapped-wit' }),
  '.wrapped-error-title': Object.assign(makeNode('strong'), { className: 'wrapped-error-title' }),
  '.wrapped-error-detail': Object.assign(makeNode('p'), { className: 'wrapped-error-detail' }),
  '.wrapped-fallback-hint': Object.assign(makeNode('span'), { className: 'wrapped-fallback-hint' }),
  '.wrapped-fallback-chip': Object.assign(makeNode('code'), { className: 'wrapped-fallback-chip' }),
  '.wrapped-ask-unavailable': Object.assign(makeNode('p'), { className: 'wrapped-ask-unavailable', hidden: true }),
  '[data-pane="consent"]': consentPane,
  '[data-pane="loading"]': loadingPane,
  '[data-pane="error"]': errorPane,
  '[data-item="read"]': readItem,
  '[data-item="ask"]': askItem,
  '[data-item="read"] .wrapped-lines': readLines,
  '[data-item="ask"] .wrapped-lines': askLines,
  '.wrapped-ask': askBox,
  '.wrapped-open': makeNode('button'),
  '.wrapped-later': makeNode('button'),
  '.wrapped-error-later': makeNode('button'),
  '.wrapped-retry': makeNode('button'),
  '.wrapped-show-log': makeNode('button')
};
askItem.querySelector = s => (s === '.wrapped-lines' ? askLines : (s === '.wrapped-ask' ? askBox : null));
readItem.querySelector = s => (s === '.wrapped-lines' ? readLines : null);

consentPane.append(readItem, askItem, dialogParts['.wrapped-ask-unavailable'], makeNode('div'));
loadingPane.append(dialogParts['.wrapped-generating'], dialogParts['.wrapped-stage'], dialogParts['.wrapped-wit']);
errorPane.append(dialogParts['.wrapped-error-title'], dialogParts['.wrapped-error-detail']);

const label = makeNode('span');
const sub = makeNode('span');
const entry = makeNode('button');
entry.querySelector = s => (s === '#agents-wrapped-label' ? label : null);
const card = makeNode('div');
card.querySelector = s => (s === '#agents-wrapped-sub' ? sub : null);

const headerLogin = makeNode('button');
headerLogin.className = 'header-login';
const bell = makeNode('button');
bell.id = 'bell';
const settings = makeNode('button');
settings.id = 'settings';
const header = makeNode('header');
header.append(headerLogin, bell, settings);

let dialog = null;
let giftBtn = null;
const sent = [];
const timers = [];
const windowObj = {};
const document = {
  body: { append(d) { dialog = d; } },
  querySelector: s => {
    if (s === '#agents-wrapped-card') return card;
    if (s === '#agents-wrapped-open') return entry;
    if (s === '#bell') return bell;
    if (s === '#wrapped-gift') return giftBtn;
    if (s === '#wrapped-gift-dot' || s === '.wrapped-gift-dot') {
      return giftBtn?.querySelector(s) || null;
    }
    return null;
  },
  createElement: tag => {
    const n = makeNode(tag);
    if (tag === 'dialog') {
      n.querySelector = s => {
        if (dialogParts[s]) return dialogParts[s];
        return find(n, s);
      };
      n.setAttribute = (k, v) => { n.attrs[k] = v; };
      n.getAttribute = k => n.attrs[k] ?? null;
    }
    if (tag === 'button') {
      const origAppend = n.append.bind(n);
      n.append = (...nodes) => {
        origAppend(...nodes);
        if (n.id === 'wrapped-gift') giftBtn = n;
      };
    }
    return n;
  }
};
bell.parentNode = header;
header.insertBefore = (node, ref) => {
  const idx = header.children.indexOf(ref);
  node.parentNode = header;
  if (idx < 0) header.children.push(node);
  else header.children.splice(idx, 0, node);
  for (let i = 0; i < header.children.length - 1; i++) {
    header.children[i].nextElementSibling = header.children[i + 1];
  }
  if (header.children.length) header.children[header.children.length - 1].nextElementSibling = null;
  giftBtn = node;
  return node;
};

const context = vm.createContext({
  window: windowObj,
  JSON,
  document,
  send: msg => sent.push(msg),
  setInterval: (fn, ms) => { const id = timers.length + 1; timers.push({ id, fn, ms }); return id; },
  clearInterval: id => {
    const i = timers.findIndex(t => t.id === id);
    if (i >= 0) timers.splice(i, 1);
  }
});
vm.runInContext(copySource, context);
vm.runInContext(source, context);
const copy = windowObj.WRAPPED_COPY;
const texts = node => node.children.map(c => c.textContent);
const same = (a, b, msg) => assert.equal(JSON.stringify(a), JSON.stringify(b), msg);

function assertEmojiGift(btn, msg) {
  assert.equal(btn.textContent, '\u{1F381}', msg || 'gift shows colored emoji');
  assert.equal(btn.querySelector('svg'), null, 'emoji gift has no line svg');
  assert.equal(btn.querySelector('#wrapped-gift-dot'), null, 'no gift-dot node');
  assert.equal(btn.querySelector('.wrapped-gift-dot'), null, 'no gift-dot class node');
  assert.equal(document.querySelector('#wrapped-gift-dot'), null);
}

function assertLineGift(btn, msg) {
  assert.ok(btn.querySelector('svg'), msg || 'gift shows line-style svg');
  assert.equal(btn.textContent.includes('\u{1F381}'), false, 'line gift is not the emoji');
  assert.equal(btn.querySelector('#wrapped-gift-dot'), null, 'no gift-dot after seen');
}

assert.equal(copy.title, '\u{1F381} Agents Wrapped');
assert.equal(copy.subtitle, 'Your year with your agents');
assert.equal(label.textContent, copy.title);
assert.equal(sub.textContent, copy.subtitle);
assert.ok(!/Wrapped \(preview\)/i.test(source + copySource), 'no preview label');
assert.match(copy.ask_question, /installed agent CLIs and makes model calls/);

windowObj.renderAgentsWrapped({ agents_wrapped: false, askable_agents: true });
assert.equal(card.hidden, false, 'settings entry visible without developer toggle');
assert.equal(windowObj.agentsWrappedState().enabled, true);
entry.onclick();
assert.equal(dialog.open, true, 'consent opens without developer toggle');
assert.equal(dialog.getAttribute('data-state'), 'consent');

assert.equal(dialogParts['#wrapped-dialog-title'].textContent, copy.title);
same(texts(readLines), copy.read);
assert.equal(source.includes('wrapped-read'), false, 'read item is not a checkbox');
assert.ok(readItem.className.includes('wrapped-info'));

const askOrder = askLines.children.map(c => ({ tag: c.tag, className: c.className, text: c.textContent }));
assert.equal(askOrder[0].text, copy.ask_intro[0]);
assert.equal(askOrder[1].text, copy.ask_intro[1]);
assert.equal(askOrder[2].tag, 'pre');
assert.equal(askOrder[4].text, copy.ask_question, 'question is last');
assert.equal(askBox.checked, false, 'ask starts unchecked');
askBox.checked = true;
assert.equal(askBox.checked, true, 'ask is a real toggle');
askBox.checked = false;

// Gift icon: unseen = colored emoji, no dot anywhere.
windowObj.renderAgentsWrapped({ askable_agents: true });
assertEmojiGift(giftBtn, 'unseen default uses colored gift emoji');
assert.equal(windowObj.agentsWrappedState().giftIcon, 'emoji');
assert.ok(!/wrapped-gift-dot/.test(source), 'wrapped.js never creates a gift-dot');
assert.ok(!/wrapped-gift-dot/.test(panelCss), 'panel.css has no wrapped-gift-dot rules');
assert.match(panelCss, /#settings,#bell,#wrapped-gift\{/);
assert.match(panelCss, /#settings:hover,#bell:hover,#wrapped-gift:hover/);

assert.ok(giftBtn, 'gift button created');
assert.equal(windowObj.agentsWrappedState().giftBeforeBell, true);

dialog.close();
sent.length = 0;
giftBtn.onclick();
assert.equal(dialog.open, true, 'gift opens Wrapped consent');
assert.equal(windowObj.agentsWrappedState().seen, true, 'opening marks Wrapped as seen');
assert.equal(windowObj.agentsWrappedState().giftIcon, 'line');
assertLineGift(giftBtn, 'after open gift uses line-style svg');
assert.ok(sent.some(m => m === 'settings:{"wrapped_seen":true}'), 'open posts wrapped_seen');

// Open keeps dialog open in loading; two rapid clicks start one run.
askBox.checked = true;
dialogParts['.wrapped-open'].onclick();
assert.equal(dialog.open, true, 'dialog stays open while generating');
assert.equal(dialog.getAttribute('data-state'), 'loading');
assert.deepEqual(sent.filter(m => m.startsWith('wrapped-open:')), [
  'wrapped-open:{"read_consent":true,"ask_agents":true}'
]);
assert.equal(windowObj.agentsWrappedState().opening, true);
dialogParts['.wrapped-open'].onclick();
assert.equal(sent.filter(m => m.startsWith('wrapped-open:')).length, 1, 'idempotent: one open post');

// Progress stage text (including ask).
windowObj.renderWrappedProgress({ state: 'running', stage: 'ask', stage_label: 'Asking your agents for notes (2/3)…' });
assert.equal(dialogParts['.wrapped-stage'].textContent, 'Asking your agents for notes (2/3)…');
assert.equal(dialog.getAttribute('data-state'), 'loading');

// Success closes.
windowObj.renderWrappedProgress({ state: 'done', result: { path: '/tmp/x' } });
assert.equal(dialog.open, false);
assert.equal(windowObj.agentsWrappedState().opening, false);

// Error surfaces Retry + fallback chip + show log.
entry.onclick();
dialogParts['.wrapped-open'].onclick();
windowObj.renderWrappedFault('timeout', 'Timed out while Reading your agent history');
assert.equal(dialog.getAttribute('data-state'), 'error');
assert.match(dialogParts['.wrapped-error-title'].textContent, /Timed out/i);
assert.equal(dialogParts['.wrapped-fallback-chip'].textContent, 'fen wrapped');
assert.equal(dialogParts['.wrapped-retry'].textContent, copy.retry);
assert.equal(dialogParts['.wrapped-show-log'].textContent, copy.show_log);

const outOfDate = windowObj.wrappedMapFault('method_not_found', 'unsupported');
assert.match(outOfDate.title, /out of date/i);

windowObj.renderWrappedProgress({ state: 'done' });
windowObj.renderAgentsWrapped({ askable_agents: false, wrapped_seen: true });
entry.onclick();
assert.equal(askItem.hidden, false, 'ask item still visible without CLI');
assert.equal(askBox.disabled, true, 'ask disabled without CLI');
assert.equal(dialogParts['.wrapped-ask-unavailable'].hidden, false);
assert.equal(windowObj.agentsWrappedState().askDisabled, true);
askBox.checked = true;
sent.length = 0;
dialogParts['.wrapped-open'].onclick();
assert.equal(sent.filter(m => m.startsWith('wrapped-open:')).pop(), 'wrapped-open:{"read_consent":true,"ask_agents":false}');
assertLineGift(giftBtn, 'wrapped_seen:true shows line icon without a fresh click');

assert.match(html, /header-login[\s\S]*id="bell"/);
assert.match(preview, /data-state="loading"/);
assert.match(preview, /Asking your agents for notes \(2\/3\)/);
assert.match(preview, /data-state="error"/);

assert.equal(windowObj.agentsWrappedState().stallNormalMs, 60_000);
assert.equal(windowObj.agentsWrappedState().stallAskMs, 180_000);
assert.equal(windowObj.agentsWrappedState().safetyCapMs, 15 * 60_000);

console.log('PASS Agents Wrapped honest consent, ask opt-in, loading/error states, idempotent open, out-of-date mapping, ask stage text, gift emoji/line swap');
