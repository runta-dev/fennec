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
const askLabelNode = Object.assign(makeNode('label'), { className: 'wrapped-ask-label' });
const askSubNode = Object.assign(makeNode('span'), { className: 'wrapped-ask-sub' });
const promptToggle = Object.assign(makeNode('button'), { className: 'wrapped-prompt-toggle' });
const promptBlock = Object.assign(makeNode('pre'), { className: 'wrapped-prompt', hidden: true });
askLines.append(askLabelNode, askSubNode, promptToggle, promptBlock);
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
const successPane = makeNode('div');
successPane.setAttribute('data-pane', 'success');
successPane.hidden = true;

const dialogParts = {
  '#wrapped-dialog-title': makeNode('strong'),
  '.wrapped-sub': makeNode('p'),
  '.wrapped-generating': Object.assign(makeNode('strong'), { className: 'wrapped-generating' }),
  '.wrapped-step': Object.assign(makeNode('p'), { className: 'wrapped-step' }),
  '.wrapped-wit': Object.assign(makeNode('p'), { className: 'wrapped-wit' }),
  '.wrapped-error-title': Object.assign(makeNode('strong'), { className: 'wrapped-error-title' }),
  '.wrapped-error-detail': Object.assign(makeNode('p'), { className: 'wrapped-error-detail' }),
  '.wrapped-fallback-hint': Object.assign(makeNode('span'), { className: 'wrapped-fallback-hint' }),
  '.wrapped-fallback-chip': Object.assign(makeNode('code'), { className: 'wrapped-fallback-chip' }),
  '[data-pane="consent"]': consentPane,
  '[data-pane="loading"]': loadingPane,
  '[data-pane="error"]': errorPane,
  '[data-pane="success"]': successPane,
  '.wrapped-ask-label': askLabelNode,
  '.wrapped-ask-sub': askSubNode,
  '.wrapped-prompt-toggle': promptToggle,
  '.wrapped-prompt': promptBlock,
  '.wrapped-success-title': Object.assign(makeNode('strong'), { className: 'wrapped-success-title' }),
  '.wrapped-success-error': Object.assign(makeNode('p'), { className: 'wrapped-success-error', hidden: true }),
  '.wrapped-open-again': Object.assign(makeNode('button'), { className: 'wrapped-open-again' }),
  '.wrapped-regenerate': Object.assign(makeNode('button'), { className: 'wrapped-regenerate' }),
  '.wrapped-done': Object.assign(makeNode('button'), { className: 'wrapped-done' }),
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
readItem.querySelector = s => (s === '.wrapped-lines' ? readLines : null);

consentPane.append(readItem, askItem, makeNode('div'));
loadingPane.append(dialogParts['.wrapped-generating'], dialogParts['.wrapped-wit'], dialogParts['.wrapped-step']);
successPane.append(dialogParts['.wrapped-success-title'], dialogParts['.wrapped-success-error'], dialogParts['.wrapped-open-again'], dialogParts['.wrapped-regenerate'], dialogParts['.wrapped-done']);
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

// Desktop opt-in: short label, one muted sub-line, and a collapsed prompt disclosure.
assert.equal(askLabelNode.textContent, 'Ask up to 3 of your agents for a short note about you');
assert.equal(askSubNode.textContent, 'Uses their own quota (a few thousand tokens).');
assert.equal(askLabelNode.textContent, copy.ask_label);
assert.equal(askSubNode.textContent, copy.ask_sub);
assert.equal(promptToggle.textContent, '\u25b8 See the prompt', 'disclosure starts collapsed');
assert.equal(promptToggle.getAttribute('aria-expanded'), 'false');
assert.equal(promptBlock.hidden, true, 'prompt hidden until expanded');
assert.equal(promptBlock.textContent, '"' + copy.ask_prompt + '"');
assert.equal(windowObj.agentsWrappedState().promptOpen, false);
promptToggle.onclick();
assert.equal(promptBlock.hidden, false, 'prompt visible once expanded');
assert.equal(promptToggle.textContent, '\u25be See the prompt');
assert.equal(promptToggle.getAttribute('aria-expanded'), 'true');
promptToggle.onclick();
assert.equal(promptBlock.hidden, true, 'collapses again');
assert.equal(promptToggle.textContent, '\u25b8 See the prompt');
// No terminal-only text in the desktop dialog or its copy.
assert.equal('ask_question' in copy || 'ask_cost' in copy || 'ask_intro' in copy, false);
assert.ok(!/\[y\/N\]/.test(copySource + source), 'no [y/N] line in the desktop dialog');
assert.ok(!/installed agent CLIs/.test(copySource), 'no CLI-style question in desktop copy');
const everyShownText = [];
(function collect(n) { if (n.textContent) everyShownText.push(n.textContent); n.children.forEach(collect); })(consentPane);
assert.ok(!everyShownText.some(t => t.includes('[y/N]')), 'no [y/N] text shown in the consent page');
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

// Loading copy: each stage shows only its own two lines (rotating), plus a Step line.
const wit = dialogParts['.wrapped-wit'];
const step = dialogParts['.wrapped-step'];
const witTimer = () => { const t = timers.find(x => x.ms === 3000); assert.ok(t, 'a ~3s rotation timer runs while loading'); return t; };
assert.equal(timers.length, 1, 'one rotation timer while loading');
function rotation(stage, wantLines, wantStep, agent) {
  windowObj.renderWrappedProgress({ state: 'running', stage, ...(agent ? { agent_name: agent } : {}) });
  assert.equal(dialog.getAttribute('data-state'), 'loading');
  assert.equal(timers.length, 1, 'stage change keeps a single rotation timer');
  const seen = [wit.textContent];
  witTimer().fn();
  seen.push(wit.textContent);
  witTimer().fn();
  seen.push(wit.textContent);
  assert.deepEqual(seen, [wantLines[0], wantLines[1], wantLines[0]], stage + ' rotates only its own two lines');
  assert.equal(step.textContent, wantStep, stage + ' step line');
}
// Ask is on in this run (the checkbox was checked): 4 steps.
rotation('detect', ['Sniffing around for your agent history\u2026', 'Counting every "just one more fix"\u2026'], 'Step 1/4 \u00b7 Finding history');
rotation('collect', ['Tallying tokens. This may take a while, you were busy.', 'Figuring out which agent you secretly like best\u2026'], 'Step 2/4 \u00b7 Collecting history');
rotation('ask', ['Asking your agents what they really think of you\u2026', 'Your agent is choosing its words carefully\u2026'], 'Step 3/4 \u00b7 Asking agents');
assert.ok(!wit.textContent.includes('Cursor') && !wit.textContent.includes('{agent}'), 'unknown agent never shows Cursor or the token');
rotation('ask', ['Asking your agents what they really think of you\u2026', 'Cursor is choosing its words carefully\u2026'], 'Step 3/4 \u00b7 Asking agents', 'Cursor');
rotation('ask', ['Asking your agents what they really think of you\u2026', 'Codex is choosing its words carefully\u2026'], 'Step 3/4 \u00b7 Asking agents', 'Codex');
rotation('render', ['Wrapping it up with a bow\u2026', 'Almost there, polishing the cards\u2026'], 'Step 4/4 \u00b7 Writing your Wrapped');
rotation('open', ['Wrapping it up with a bow\u2026', 'Almost there, polishing the cards\u2026'], 'Step 4/4 \u00b7 Writing your Wrapped');
assert.equal(copy.loading_lines.ask[1], '{agent} is choosing its words carefully\u2026');
for (const line of Object.values(copy.loading_lines).flat()) assert.ok(!line.includes('\u2026\u2026'));

// Success: dialog stays open with the exact headline and Open again / Done.
const successTitleNode = dialogParts['.wrapped-success-title'];
const openAgain = dialogParts['.wrapped-open-again'];
const done = dialogParts['.wrapped-done'];
windowObj.renderWrappedProgress({ state: 'done', result: { path: '/tmp/x/index.html' } });
assert.equal(dialog.open, true, 'success does not auto-close the dialog');
assert.equal(dialog.getAttribute('data-state'), 'success');
assert.equal(successPane.hidden, false);
assert.equal(consentPane.hidden, true);
assert.equal(loadingPane.hidden, true);
assert.equal(timers.length, 0, 'rotation stops on success');
assert.equal(successTitleNode.textContent, 'Your Wrapped is ready \u2014 opened in your browser');
assert.equal(openAgain.textContent, 'Open again');
assert.equal(done.textContent, 'Done');
assert.equal(windowObj.agentsWrappedState().opening, false);

// Open again posts only wrapped-reopen: no second wrapped-open (no re-run); one reopen at a time.
const opensBefore = sent.filter(m => m.startsWith('wrapped-open:')).length;
openAgain.onclick();
openAgain.onclick();
assert.equal(sent.filter(m => m.startsWith('wrapped-open:')).length, opensBefore, 'Open again does not post wrapped-open');
assert.equal(sent.filter(m => m === 'wrapped-reopen:').length, 1, 'idempotent while an open is in flight');
assert.equal(openAgain.disabled, true);
assert.equal(dialog.open, true);
windowObj.renderWrappedReopen({ ok: true });
assert.equal(openAgain.disabled, false);
assert.equal(dialogParts['.wrapped-success-error'].hidden, true);
assert.equal(dialog.getAttribute('data-state'), 'success');
openAgain.onclick();
assert.equal(sent.filter(m => m === 'wrapped-reopen:').length, 2, 'a finished reopen can run again');
// Open errors surface in the dialog the same way as wrapped.open's, and the dialog stays on success.
windowObj.renderWrappedReopen({ ok: false, code: 'open_failed', message: 'Could not open your Wrapped page in a browser' });
assert.equal(dialogParts['.wrapped-success-error'].hidden, false);
assert.match(dialogParts['.wrapped-success-error'].textContent, /Could not open the page.*Could not open your Wrapped page in a browser/);
assert.equal(dialog.getAttribute('data-state'), 'success');
assert.equal(openAgain.disabled, false, 'can try again after an open error');
// Done closes.
done.onclick();
assert.equal(dialog.open, false, 'Done closes the dialog');
assert.equal(sent.filter(m => m.startsWith('wrapped-open:')).length, opensBefore, 'Done does not run again');
windowObj.renderWrappedReopen({ ok: true });

// Persisted ready state: opening the entry again shows "ready", never the first page.
const regenerate = dialogParts['.wrapped-regenerate'];
const visibleText = node => {
  const out = [];
  (function walkVisible(n) {
    if (n.hidden) return;
    if (n.textContent) out.push(n.textContent);
    n.children.forEach(walkVisible);
  })(node);
  return out.join('\n');
};
assert.equal(openAgain.textContent, 'Open again');
assert.equal(regenerate.textContent, 'Regenerate');
assert.equal(done.textContent, 'Done');
assert.deepEqual(successPane.children.filter(c => c.tag === 'button').map(c => c.textContent), ['Open again', 'Regenerate', 'Done']);
sent.length = 0;
entry.onclick();
assert.equal(dialog.open, true);
assert.equal(dialog.getAttribute('data-state'), 'success', 'a generated Wrapped opens on the ready state');
assert.equal(consentPane.hidden, true, 'no first page before the ready state');
assert.equal(successTitleNode.textContent, 'Your Wrapped is ready \u2014 opened in your browser');
assert.deepEqual(sent.filter(m => m.startsWith('wrapped-refresh:')), ['wrapped-refresh:'], 'every open asks native for a fresh lookup');
assert.equal(sent.filter(m => m.startsWith('wrapped-open:')).length, 0, 'ready state does not run anything');
windowObj.renderWrappedRefresh({ askable_agents: true, ready: { path: '/tmp/x/index.html', generated_at: '2026-12-03T09:00:00Z' } });
assert.equal(dialog.getAttribute('data-state'), 'success');
// The page file is gone: the answer has no ready record, so the first page shows.
windowObj.renderWrappedRefresh({ askable_agents: true, ready: null });
assert.equal(dialog.getAttribute('data-state'), 'consent', 'missing file falls back to the initial screen');
assert.equal(windowObj.agentsWrappedState().ready, false);
assert.equal(consentPane.hidden, false);
assert.equal(askBox.checked, false);
dialog.close();
// After an app restart the settings view carries the record (only while the file exists).
windowObj.renderAgentsWrapped({ askable_agents: true, wrapped_seen: true, wrapped_ready: { path: '/tmp/x/index.html', generated_at: '2026-12-03T09:00:00Z' } });
entry.onclick();
assert.equal(dialog.getAttribute('data-state'), 'success', 'persisted record shows ready after a restart');
dialog.close();
windowObj.renderAgentsWrapped({ askable_agents: true, wrapped_seen: true, wrapped_ready: null });
entry.onclick();
assert.equal(dialog.getAttribute('data-state'), 'consent', 'no record or no file shows the initial screen');
dialog.close();
windowObj.renderAgentsWrapped({ askable_agents: true, wrapped_seen: true, wrapped_ready: { path: '/tmp/x/index.html', generated_at: '2026-12-03T09:00:00Z' } });

// Regenerate: back to consent with a NEW lookup; the old record and askable flag are not reused.
entry.onclick();
assert.equal(dialog.getAttribute('data-state'), 'success');
sent.length = 0;
regenerate.onclick();
assert.equal(dialog.getAttribute('data-state'), 'consent');
assert.equal(windowObj.agentsWrappedState().ready, false, 'old ready record forgotten');
assert.deepEqual(sent, ['wrapped-refresh:'], 'Regenerate triggers a new lookup and nothing else');
assert.equal(dialogParts['.wrapped-open'].disabled, true, 'Open waits for the fresh lookup');
// The fresh lookup still reports the old page (it exists until overwritten): ignored while regenerating.
// It also says nothing is askable now: the stale "askable" flag is not reused.
windowObj.renderWrappedRefresh({ askable_agents: false, ready: { path: '/tmp/x/index.html', generated_at: '2026-12-03T09:00:00Z' } });
assert.equal(dialog.getAttribute('data-state'), 'consent', 'stays on the consent page');
assert.equal(dialogParts['.wrapped-open'].disabled, false);
assert.equal(windowObj.agentsWrappedState().askable, false);

// Not askable: no ask block, no hint, no ask text at all; Open sends ask_agents:false.
assert.equal(askItem.hidden, true, 'ask block hidden without an askable CLI');
assert.equal(askBox.checked, false);
assert.ok(!/ask/i.test(visibleText(consentPane)), 'no ask text anywhere in the consent page: ' + visibleText(consentPane));
assert.ok(!/ask-unavailable|ask_unavailable|askable agent/i.test(source + copySource), 'no hint element or copy for the missing CLI');
assert.equal(consentPane.children.length, 3, 'no placeholder element beside the ask block');
sent.length = 0;
dialogParts['.wrapped-open'].onclick();
assert.deepEqual(sent.filter(m => m.startsWith('wrapped-open:')), ['wrapped-open:{"read_consent":true,"ask_agents":false}']);
// Without the ask opt-in the run has 3 steps.
assert.equal(step.textContent, 'Step 1/3 \u00b7 Finding history');
windowObj.renderWrappedProgress({ state: 'running', stage: 'collect' });
assert.equal(step.textContent, 'Step 2/3 \u00b7 Collecting history');
windowObj.renderWrappedProgress({ state: 'running', stage: 'render' });
assert.equal(step.textContent, 'Step 3/3 \u00b7 Writing your Wrapped');
windowObj.renderWrappedProgress({ state: 'running', stage: 'open' });
assert.equal(step.textContent, 'Step 3/3 \u00b7 Writing your Wrapped');
assert.equal(wit.textContent, copy.loading_lines.render[0]);
// A second run's output replaces the record.
windowObj.renderWrappedProgress({ state: 'done', result: { path: '/tmp/y/index.html' } });
assert.equal(dialog.getAttribute('data-state'), 'success');
assert.equal(windowObj.agentsWrappedState().readyPath, '/tmp/y/index.html', 'the second run replaces the record');
// The fresh lookup after the second run now reports the new page.
windowObj.renderWrappedRefresh({ askable_agents: false, ready: { path: '/tmp/y/index.html', generated_at: '2026-12-03T10:00:00Z' } });
assert.equal(windowObj.agentsWrappedState().readyPath, '/tmp/y/index.html');
done.onclick();
assert.equal(dialog.open, false);

// Askable again: the block is back, unchecked, with the exact copy.

entry.onclick();
regenerate.onclick();
windowObj.renderWrappedRefresh({ askable_agents: true, ready: { path: '/tmp/y/index.html' } });
assert.equal(askItem.hidden, false, 'ask block shows when a CLI is askable');
assert.equal(askBox.checked, false, 'unchecked by default');
assert.equal(askBox.disabled, false);
assert.equal(askLabelNode.textContent, 'Ask up to 3 of your agents for a short note about you');
assert.equal(askSubNode.textContent, 'Uses their own quota (a few thousand tokens).');
assert.equal(promptBlock.hidden, true);
assert.ok(!visibleText(consentPane).includes('[y/N]'));

// Error surfaces Retry + fallback chip + show log.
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
assertLineGift(giftBtn, 'wrapped_seen:true shows line icon without a fresh click');

assert.match(html, /header-login[\s\S]*id="bell"/);
assert.match(preview, /data-state="loading"/);
assert.match(preview, /data-state="error"/);
assert.match(preview, /data-state="success"/);
assert.match(preview, /Step 3\/4 \u00b7 Asking agents/);
assert.ok(copy.loading_lines.detect.some(l => preview.includes(l.replace(/"/g, '&quot;')) || preview.includes(l)), 'preview shows an exact detect line');
assert.ok(preview.includes('Your Wrapped is ready \u2014 opened in your browser'));
assert.ok(preview.includes('See the prompt'));
assert.ok(preview.includes('Regenerate'), 'preview shows Regenerate');
assert.ok(!/askable|ask-unavailable/i.test(preview), 'preview has no missing-CLI hint');
assert.match(preview, /no agent CLI found/, 'preview shows a first page without the ask block');
assert.match(preview, /persisted ready/, 'preview shows the persisted ready state');
for (const title of ['Timed out', 'No agent history', 'Fennec service is out of date, restart Fennec', 'Fennec is still starting', 'Permission needed', 'Could not open the page']) {
  assert.ok(preview.includes(title), 'preview shows error state: ' + title);
}

assert.equal(windowObj.agentsWrappedState().stallNormalMs, 60_000);
assert.equal(windowObj.agentsWrappedState().stallAskMs, 180_000);
assert.equal(windowObj.agentsWrappedState().safetyCapMs, 15 * 60_000);

console.log('PASS Agents Wrapped honest consent, ask opt-in, loading/error states, idempotent open, out-of-date mapping, ask stage text, gift emoji/line swap');
