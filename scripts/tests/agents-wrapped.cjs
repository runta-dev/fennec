const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
const copySource = fs.readFileSync('native/macos/UI/wrapped-copy.js', 'utf8');
const source = fs.readFileSync('native/macos/UI/wrapped.js', 'utf8');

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
    append(...nodes) { this.children.push(...nodes); },
    setAttribute(k, v) { this.attrs[k] = v; },
    getAttribute(k) { return this.attrs[k] ?? null; },
    showModal() { this.open = true; },
    close() { this.open = false; },
    focus() {}
  };
}

// The consent dialog markup, as wrapped.js writes it into innerHTML.
const readBox = Object.assign(makeNode('input'), { checked: true, disabled: true, required: true });
const askBox = makeNode('input');
const readLines = makeNode('span');
const question = makeNode('span');
const askLines = makeNode('span');
askLines.querySelector = s => (s === '.wrapped-question' ? question : null);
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

let dialog = null;
const sent = [];
const window = {};
const context = vm.createContext({
  window,
  JSON,
  document: {
    body: { append(d) { dialog = d; } },
    querySelector: s => (s === '#agents-wrapped-card' ? card : s === '#agents-wrapped-open' ? entry : null),
    createElement: tag => {
      const n = makeNode(tag);
      if (tag === 'dialog') n.querySelector = s => dialogNodes[s];
      return n;
    }
  },
  send: msg => sent.push(msg)
});
vm.runInContext(copySource, context);
vm.runInContext(source, context);
const copy = window.WRAPPED_COPY;
const texts = node => node.children.map(c => c.textContent);
const same = (a, b, msg) => assert.equal(JSON.stringify(a), JSON.stringify(b), msg);

// 1. Exact naming, from the shared copy; no preview label.
assert.equal(copy.title, '\u{1F381} Agents Wrapped');
assert.equal(copy.subtitle, 'Your year with your agents');
assert.equal(label.textContent, copy.title);
assert.equal(sub.textContent, copy.subtitle);
assert.ok(!/Wrapped \(preview\)/i.test(source + copySource), 'no preview label');

// 2. The entry is hidden until the developer toggle is on.
assert.equal(card.hidden, true, 'hidden by default');
entry.onclick();
assert.equal(dialog.open, false, 'disabled entry does not open');
window.renderAgentsWrapped({ agents_wrapped: false });
assert.equal(card.hidden, true);
window.renderAgentsWrapped({ agents_wrapped: true });
assert.equal(card.hidden, false);

// 3. Consent page: header, the CLI read lines verbatim, then the optional ask item.
assert.equal(dialogNodes['#wrapped-dialog-title'].textContent, copy.title);
assert.equal(dialogNodes['.wrapped-sub'].textContent, copy.subtitle);
same(texts(readLines), copy.read);
assert.equal(copy.read.length, 4);
assert.match(copy.read[0], /Nothing leaves this machine\./);
assert.equal(question.textContent, copy.ask_question);
same(texts(askLines), [...copy.ask_intro, copy.ask_prompt, copy.ask_cost]);
assert.equal(askLines.children[copy.ask_intro.length].tag, 'pre', 'prompt shown verbatim');
assert.match(copy.ask_prompt, /^You're writing a short note for this user's Agents Wrapped card/);
assert.match(copy.ask_cost, /its own quota/);
assert.equal(dialogNodes['.wrapped-open'].textContent, 'Open my Wrapped');
assert.equal(dialogNodes['.wrapped-later'].textContent, 'Not now');

// 4. Item 1 is required, pre-checked and cannot be unchecked; item 2 starts unchecked.
entry.onclick();
assert.equal(dialog.open, true);
assert.equal(readBox.checked, true);
assert.equal(readBox.disabled, true);
assert.equal(readBox.required, true);
readBox.checked = false;
let prevented = false;
readBox.onclick({ preventDefault() { prevented = true; } });
assert.equal(readBox.checked, true, 'item 1 stays checked');
assert.equal(prevented, true);
assert.equal(askBox.checked, false, 'item 2 unchecked by default');

// 5. Not now closes without sending anything.
askBox.checked = true;
dialogNodes['.wrapped-later'].onclick();
assert.equal(dialog.open, false);
assert.deepEqual(sent, []);

// 6. Item 2 is asked every time: unchecked again on reopen; open without asking.
entry.onclick();
assert.equal(askBox.checked, false, 'item 2 resets on every open');
dialogNodes['.wrapped-open'].onclick();
assert.deepEqual(sent.splice(0), [
  'settings:{"wrapped_read_consent":true}',
  'wrapped-open:{"read_consent":true,"ask_agents":false}'
]);
assert.equal(dialog.open, false);
assert.equal(window.agentsWrappedState().readConsent, true, 'item 1 consent remembered');

// 7. Opting in sends ask_agents true, and the next open starts unchecked again.
entry.onclick();
askBox.checked = true;
dialogNodes['.wrapped-open'].onclick();
assert.equal(sent.pop(), 'wrapped-open:{"read_consent":true,"ask_agents":true}');
entry.onclick();
assert.equal(askBox.checked, false);

// 8. Turning the toggle off hides the entry and closes the page.
window.setAgentsWrappedEnabled(false);
assert.equal(card.hidden, true);
assert.equal(dialog.open, false);

// 9. The story page's declined-card button posts wrapped-ask:{} to the app bridge.
const story = fs.readFileSync('internal/wrapped/render/assets/story.js', 'utf8');
assert.match(story, /bridge\.postMessage\('wrapped-ask:\{\}'\)/);

console.log('PASS Agents Wrapped entry naming, toggle gating, required and optional consent items, open/not now messages, and story ask post');
