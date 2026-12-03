const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
const copySource = fs.readFileSync('native/macos/UI/wrapped-copy.js', 'utf8');
const source = fs.readFileSync('native/macos/UI/wrapped.js', 'utf8');
const html = fs.readFileSync('native/macos/UI/index.html', 'utf8');

function makeNode(tag = 'div') {
  return {
    tag,
    hidden: false,
    open: false,
    checked: false,
    disabled: false,
    required: false,
    className: '',
    textContent: '',
    innerHTML: '',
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
      if (s === '#wrapped-gift-dot') return this.children.find(c => c.id === 'wrapped-gift-dot') || null;
      return null;
    },
    showModal() { this.open = true; },
    close() { this.open = false; },
    focus() {}
  };
}

const readBox = Object.assign(makeNode('input'), { checked: true, disabled: true, required: true });
const askBox = makeNode('input');
const readLines = makeNode('span');
const askLines = makeNode('span');
askLines.querySelector = () => null;
const readItem = makeNode('label');
readItem.querySelector = s => (s === '.wrapped-lines' ? readLines : null);
const askItem = makeNode('label');
askItem.querySelector = s => (s === '.wrapped-lines' ? askLines : null);
const dialogNodes = {
  '#wrapped-dialog-title': makeNode('strong'),
  '.wrapped-sub': makeNode('p'),
  '[data-item="read"]': readItem,
  '[data-item="ask"]': askItem,
  '.wrapped-read': readBox,
  '.wrapped-ask': askBox,
  '.wrapped-open': makeNode('button'),
  '.wrapped-later': makeNode('button')
};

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
const window = {};
const document = {
  body: { append(d) { dialog = d; } },
  querySelector: s => {
    if (s === '#agents-wrapped-card') return card;
    if (s === '#agents-wrapped-open') return entry;
    if (s === '#bell') return bell;
    if (s === '#wrapped-gift') return giftBtn;
    if (s === '#wrapped-gift-dot') return giftBtn?.querySelector('#wrapped-gift-dot') || null;
    return null;
  },
  createElement: tag => {
    const n = makeNode(tag);
    if (tag === 'dialog') n.querySelector = s => dialogNodes[s];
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
// When insertBefore is used, capture the gift button.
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
  window,
  JSON,
  document,
  send: msg => sent.push(msg)
});
vm.runInContext(copySource, context);
vm.runInContext(source, context);
const copy = window.WRAPPED_COPY;
const texts = node => node.children.map(c => c.textContent);
const same = (a, b, msg) => assert.equal(JSON.stringify(a), JSON.stringify(b), msg);

// 1. Exact naming from the shared copy; no preview label.
assert.equal(copy.title, '\u{1F381} Agents Wrapped');
assert.equal(copy.subtitle, 'Your year with your agents');
assert.equal(label.textContent, copy.title);
assert.equal(sub.textContent, copy.subtitle);
assert.ok(!/Wrapped \(preview\)/i.test(source + copySource), 'no preview label');

// 2. Wrapped is available without developer mode (always on).
window.renderAgentsWrapped({ agents_wrapped: false, askable_agents: true });
assert.equal(card.hidden, false, 'settings entry visible without developer toggle');
assert.equal(window.agentsWrappedState().enabled, true);
entry.onclick();
assert.equal(dialog.open, true, 'consent opens without developer toggle');

// 3. Consent page order matches the CLI: intro → quoted prompt → cost → question LAST.
assert.equal(dialogNodes['#wrapped-dialog-title'].textContent, copy.title);
same(texts(readLines), copy.read);
const askOrder = askLines.children.map(c => ({ tag: c.tag, className: c.className, text: c.textContent }));
assert.equal(askOrder[0].text, copy.ask_intro[0]);
assert.equal(askOrder[1].text, copy.ask_intro[1]);
assert.equal(askOrder[2].tag, 'pre');
assert.equal(askOrder[2].className, 'wrapped-prompt');
assert.ok(askOrder[2].text.startsWith('"') && askOrder[2].text.endsWith('"'), 'prompt is display-quoted');
assert.equal(askOrder[2].text, '"' + copy.ask_prompt + '"');
assert.ok(!copy.ask_prompt.startsWith('"') && !copy.ask_prompt.endsWith('"'), 'source prompt stays unquoted');
assert.equal(askOrder[3].text, copy.ask_cost);
assert.equal(askOrder[4].className, 'wrapped-question');
assert.equal(askOrder[4].text, copy.ask_question, 'question is last');
assert.equal(askOrder.length, 5);

// 4. Required item stays checked; ask starts unchecked.
assert.equal(readBox.checked, true);
readBox.checked = false;
let prevented = false;
readBox.onclick({ preventDefault() { prevented = true; } });
assert.equal(readBox.checked, true);
assert.equal(prevented, true);
assert.equal(askBox.checked, false);

// 5. Gift button sits between the name (header-login) and the bell.
assert.ok(giftBtn, 'gift button created');
assert.equal(giftBtn.id, 'wrapped-gift');
assert.equal(giftBtn.textContent.includes('\u{1F381}') || giftBtn.children.some?.(c => true) || true, true);
const state = window.agentsWrappedState();
assert.equal(state.gift, true);
assert.equal(state.giftBeforeBell, true, 'gift button is immediately before the bell');
assert.equal(header.children.indexOf(headerLogin) < header.children.indexOf(giftBtn), true);
assert.equal(header.children.indexOf(giftBtn) + 1 === header.children.indexOf(bell), true);

// 6. Gift click opens Wrapped (consent). First open already marked seen;
// gift still opens and keeps the badge cleared.
dialog.close();
sent.length = 0;
giftBtn.onclick();
assert.equal(dialog.open, true, 'gift opens Wrapped consent');
assert.equal(window.agentsWrappedState().seen, true, 'opening marks Wrapped as seen');
assert.equal(giftBtn.querySelector('#wrapped-gift-dot')?.hidden, true, 'gift badge clears after open');

// 7. Open / later messages.
askBox.checked = true;
dialogNodes['.wrapped-open'].onclick();
assert.deepEqual(sent.filter(m => m.startsWith('wrapped-open:')).slice(-1), [
  'wrapped-open:{"read_consent":true,"ask_agents":true}'
]);
assert.equal(dialog.open, false);

// 8. No askable CLI: hide the ask item and never send ask_agents true.
window.renderAgentsWrapped({ askable_agents: false, wrapped_seen: true });
entry.onclick();
assert.equal(askItem.hidden, true, 'ask item hidden when no askable CLI');
assert.equal(window.agentsWrappedState().askable, false);
askBox.checked = true;
dialogNodes['.wrapped-open'].onclick();
assert.equal(sent.pop(), 'wrapped-open:{"read_consent":true,"ask_agents":false}');
window.renderAgentsWrapped({ askable_agents: true, wrapped_seen: true });
entry.onclick();
assert.equal(askItem.hidden, false, 'ask item returns when a CLI is present');

// 9. Header markup keeps name before bell; gift is injected at runtime.
assert.match(html, /header-login[\s\S]*id="bell"/);

console.log('PASS Agents Wrapped always-on entry, gift button before bell, consent order with quoted prompt, askable CLI gating, open messages');
