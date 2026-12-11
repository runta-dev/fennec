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
const askLines = makeNode('span');
askLines.className = 'wrapped-lines';
const askLabelNode = Object.assign(makeNode('label'), { className: 'wrapped-ask-label' });
const askSubNode = Object.assign(makeNode('span'), { className: 'wrapped-ask-sub' });
const promptToggle = Object.assign(makeNode('button'), { className: 'wrapped-prompt-toggle' });
const promptBlock = Object.assign(makeNode('pre'), { className: 'wrapped-prompt', hidden: true });
askLines.append(askLabelNode, askSubNode, promptToggle, promptBlock);
// Intro: bold line, local-only line, and the inline Details disclosure.
const introNode = Object.assign(makeNode('div'), { className: 'wrapped-intro' });
const intro1Strong = Object.assign(makeNode('strong'), { className: 'wrapped-intro-1-strong' });
const introText = Object.assign(makeNode('span'), { className: 'wrapped-intro-text' });
const detailsSummary = Object.assign(makeNode('summary'), { className: 'wrapped-details-summary' });
const detailsText = Object.assign(makeNode('p'), { className: 'wrapped-details-text' });
const sourcesNode = Object.assign(makeNode('ul'), { className: 'wrapped-sources' });
const detailsNode = Object.assign(makeNode('details'), { className: 'wrapped-details' });
detailsNode.append(detailsSummary, detailsText, sourcesNode);
detailsNode.querySelector = s => (s === 'summary' ? detailsSummary : null);
detailsNode.listeners = {};
detailsNode.addEventListener = (type, fn) => { detailsNode.listeners[type] = fn; };
// A user click on <summary> flips open, then the browser fires toggle.
const clickDetails = () => { detailsNode.open = !detailsNode.open; detailsNode.listeners.toggle(); };
introNode.append(intro1Strong, introText, detailsNode);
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
  '.wrapped-reopen': Object.assign(makeNode('button'), { className: 'wrapped-reopen' }),
  '.wrapped-regenerate': Object.assign(makeNode('button'), { className: 'wrapped-regenerate' }),
  '.wrapped-close': Object.assign(makeNode('button'), { className: 'icon ios-app-close wrapped-close' }),
  '.wrapped-intro-1 strong': intro1Strong,
  '.wrapped-intro-text': introText,
  '.wrapped-details': detailsNode,
  '.wrapped-details-text': detailsText,
  '.wrapped-sources': sourcesNode,
  '[data-item="ask"]': askItem,
  '[data-item="ask"] .wrapped-lines': askLines,
  '.wrapped-ask': askBox,
  '.wrapped-open': makeNode('button'),
  '.wrapped-later': makeNode('button'),
  '.wrapped-error-later': makeNode('button'),
  '.wrapped-retry': makeNode('button'),
  '.wrapped-show-log': makeNode('button')
};

consentPane.append(introNode, askItem, makeNode('div'));
loadingPane.append(dialogParts['.wrapped-generating'], dialogParts['.wrapped-wit'], dialogParts['.wrapped-step']);
successPane.append(dialogParts['.wrapped-success-title'], dialogParts['.wrapped-close'], dialogParts['.wrapped-success-error'], dialogParts['.wrapped-regenerate'], dialogParts['.wrapped-reopen']);
errorPane.append(dialogParts['.wrapped-error-title'], dialogParts['.wrapped-error-detail']);

const label = makeNode('label');
const sub = makeNode('span');
const toggle = makeNode('button');
const settingsIcon = makeNode('svg');
const card = makeNode('div');
card.querySelector = s => (s === '#agents-wrapped-sub' ? sub : s === '#agents-wrapped-label' ? label : null);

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
// The season is open in the shipped panel (SEASON_OPEN in wrapped.js); these
// tests force it open so they cover the open season either way.
const windowObj = { __wrappedSeasonOpen: true };
const document = {
  body: { append(d) { dialog = d; } },
  querySelector: s => {
    if (s === '#agents-wrapped-card') return card;
    if (s === '#agents-wrapped-toggle') return toggle;
    if (s === '#agents-wrapped-icon') return settingsIcon;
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
      n.listeners = {};
      n.addEventListener = (type, fn) => { n.listeners[type] = fn; };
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

assert.equal(copy.title, 'Your Year with Agents');
assert.equal(copy.subtitle, 'Look back on how you worked with agents');
assert.equal(label.textContent, 'Your Year with Agents', 'settings row has no emoji; the icon is the line SVG');
assert.equal(label.textContent.includes('\u{1F381}'), false, 'no emoji in settings row label');
assert.match(settingsIcon._innerHTML, /<rect x="3" y="6\.5" width="14" height="3\.5" rx="1"\/>/, 'settings row uses the same gift SVG asset');
assert.equal(sub.textContent, copy.subtitle);
assert.ok(!/Wrapped \(preview\)/i.test(source + copySource), 'no preview label');

// Settings switch defaults on; toggling hides/restores header gift button and persists.
assert.equal(card.hidden, false, 'settings card visible');
assert.equal(toggle.getAttribute('aria-checked'), 'true', 'settings switch defaults on');
assert.equal(giftBtn.hidden, false, 'header gift button visible by default');
sent.length = 0;
toggle.onclick();
assert.equal(toggle.getAttribute('aria-checked'), 'false', 'switch turns off');
assert.equal(card.hidden, false, 'settings card stays visible so user can re-enable');
assert.equal(giftBtn.hidden, true, 'header gift button hides when switched off');
assert.deepEqual(sent, ['settings:{"agents_wrapped":false}'], 'turning off persists agents_wrapped:false');
sent.length = 0;
toggle.onclick();
assert.equal(toggle.getAttribute('aria-checked'), 'true', 'switch turns back on');
assert.equal(giftBtn.hidden, false, 'header gift button reappears when switched on');
assert.deepEqual(sent, ['settings:{"agents_wrapped":true}'], 'turning on persists agents_wrapped:true');

// Persisted off/on state from daemon settings view.
windowObj.renderAgentsWrapped({ agents_wrapped: false, askable_agents: true });
assert.equal(card.hidden, false, 'settings card stays visible when persisted off');
assert.equal(toggle.getAttribute('aria-checked'), 'false', 'switch reflects persisted off');
assert.equal(giftBtn.hidden, true, 'header gift hidden when persisted off');
windowObj.renderAgentsWrapped({ agents_wrapped: true, askable_agents: true });
assert.equal(toggle.getAttribute('aria-checked'), 'true', 'switch reflects persisted on');
assert.equal(giftBtn.hidden, false, 'header gift visible when persisted on');
assert.equal(windowObj.agentsWrappedState().enabled, true);
const entry = giftBtn;
windowObj.openAgentsWrapped();
assert.equal(dialog.open, true, 'consent opens from Wrapped entry');
assert.equal(dialog.getAttribute('data-state'), 'consent');

assert.equal(dialogParts['#wrapped-dialog-title'].textContent, copy.title);
assert.equal('read' in copy, false, 'the old disclaimer-first lines are gone from the dialog copy');

// Intro (approved, final): pinned exactly.
assert.equal(intro1Strong.textContent, 'Here\'s your year in numbers.');
assert.equal(introText.textContent, 'Only counts from your local history. Nothing uploaded, no model calls.');
assert.equal(detailsSummary.textContent, '\u25b8 Details', 'Details starts collapsed');
assert.equal(detailsText.textContent, 'Only stats are used to build your Year with Agents: how many sessions, messages and active days, plus tokens and model names where available. Your words are never kept or uploaded.');
assert.equal(detailsNode.open, false);
assert.equal(windowObj.agentsWrappedState().detailsOpen, false);
assert.equal(copy.intro_line1, intro1Strong.textContent);
assert.equal(copy.intro_line2, introText.textContent);
assert.equal(copy.details, detailsText.textContent);
assert.equal(copy.details_closed, '\u25b8 Details');
assert.equal(copy.details_open, '\u25be Details');
// The paragraph comes first, then one row per agent with its paths.
same(detailsNode.children.map(c => c.className), ['wrapped-details-summary', 'wrapped-details-text', 'wrapped-sources']);
assert.equal(sourcesNode.children.length, copy.sources.length);
assert.ok(copy.sources.length >= 8);
copy.sources.forEach((src, i) => {
  assert.equal(sourcesNode.children[i].children[0].textContent, src.name);
  assert.equal(sourcesNode.children[i].children[1].textContent, src.paths);
});
assert.ok(!/coding agents/i.test(copySource + source + preview), 'the dialog never says "coding agents"');
assert.ok(!new RegExp('this ' + 'Mac').test(copySource + source + preview), 'the dialog says this device, never the Mac');
clickDetails();
assert.equal(detailsSummary.textContent, '\u25be Details');
assert.equal(windowObj.agentsWrappedState().detailsOpen, true);
clickDetails();
assert.equal(detailsSummary.textContent, '\u25b8 Details');
clickDetails(); // left open: reopening the dialog collapses it again (checked below)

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
assert.ok(!/\[[yY]\/[nN]\]/.test(copySource + source), 'no [Y/n] or [y/N] line in the desktop dialog');
assert.ok(!/installed agent CLIs/.test(copySource), 'no CLI-style question in desktop copy');
const everyShownText = [];
(function collect(n) { if (n.textContent) everyShownText.push(n.textContent); n.children.forEach(collect); })(consentPane);
assert.ok(!everyShownText.some(t => /\[[yY]\/[nN]\]/.test(t)), 'no [Y/n] or [y/N] text shown in the consent page');
assert.equal(askBox.checked, true, 'ask starts checked when askable');
askBox.checked = false;
assert.equal(askBox.checked, false, 'ask is a real toggle');
askBox.checked = true;

// Gift icon: unseen = colored emoji, no dot anywhere.
windowObj.renderAgentsWrapped({ askable_agents: true });
assertEmojiGift(giftBtn, 'unseen default uses colored gift emoji');
assert.equal(windowObj.agentsWrappedState().giftIcon, 'emoji');
assert.ok(!/wrapped-gift-dot/.test(source), 'wrapped.js never creates a gift-dot');
assert.ok(!/wrapped-gift-dot/.test(panelCss), 'panel.css has no wrapped-gift-dot rules');
assert.match(panelCss, /#settings,#bell,#wrapped-gift\{[^}]*width:28px;height:28px;flex:none;border-radius:var\(--control-radius\)/);
assert.match(panelCss, /#settings:hover,#bell:hover,#wrapped-gift:hover/);
assert.match(source, /GIFT_LINE_PATHS[\s\S]*<rect x="3" y="6\.5" width="14" height="3\.5" rx="1"\/>/, 'gift SVG matches bell/settings optical size and vertical center');

assert.ok(giftBtn, 'gift button created');
assert.equal(windowObj.agentsWrappedState().giftBeforeBell, true);

dialog.close();
sent.length = 0;
giftBtn.onclick();
assert.equal(dialog.open, true, 'gift opens Wrapped consent');
assert.equal(windowObj.agentsWrappedState().seen, false, 'opening alone does not count as having a Year');
assert.equal(windowObj.agentsWrappedState().giftIcon, 'emoji');
assertEmojiGift(giftBtn, 'after open the gift stays colored');
assert.ok(!sent.some(m => m.includes('wrapped_seen')), 'open no longer posts wrapped_seen');
// Saved opened and consent flags without a generated Year keep the color.
windowObj.renderAgentsWrapped({ askable_agents: true, wrapped_seen: false, wrapped_read_consent: true });
assertEmojiGift(giftBtn, 'consent without a generated Year stays colored');
windowObj.renderAgentsWrapped({ askable_agents: true, wrapped_read_consent: true });
assertEmojiGift(giftBtn, 'consent with no wrapped_seen stays colored');
assert.equal(detailsNode.open, false, 'Details collapses again every time the dialog opens');
assert.equal(detailsSummary.textContent, '\u25b8 Details');

// Open keeps dialog open in loading; two rapid clicks start one run.
assert.equal(askBox.checked, true, 'dialog open starts ask checked when askable');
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
assert.equal(copy.generating, 'Generating locally\u2026');
assert.equal(dialogParts['.wrapped-generating'].textContent, 'Generating locally\u2026');
assert.equal(dialogParts['.wrapped-generating'].getAttribute('data-i18n'), 'ui.wrapped_generating');
assert.match(dialog._innerHTML, /<strong class="wrapped-generating" data-i18n="ui\.wrapped_generating"><\/strong>/);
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
rotation('detect', ['🔍 Sniffing around for your agent history\u2026', '🔍 Counting every "just one more fix"\u2026'], 'Step 1/4 \u00b7 Finding history');
rotation('collect', ['📖 Tallying tokens. This may take a while, you were busy.', '📖 Figuring out which agent you secretly like best\u2026'], 'Step 2/4 \u00b7 Collecting history');
rotation('ask', ['💬 Asking your agents what they really think of you\u2026', '💬 Your agent is choosing its words carefully\u2026'], 'Step 3/4 \u00b7 Asking agents');
assert.ok(!wit.textContent.includes('Cursor') && !wit.textContent.includes('{agent}'), 'unknown agent never shows Cursor or the token');
rotation('ask', ['💬 Asking your agents what they really think of you\u2026', '💬 Cursor is choosing its words carefully\u2026'], 'Step 3/4 \u00b7 Asking agents', 'Cursor');
rotation('ask', ['💬 Asking your agents what they really think of you\u2026', '💬 Codex is choosing its words carefully\u2026'], 'Step 3/4 \u00b7 Asking agents', 'Codex');
rotation('render', ['🎨 Wrapping it up with a bow\u2026', '🎨 Almost there, polishing the cards\u2026'], 'Step 4/4 \u00b7 Writing your Year with Agents');
rotation('open', ['🎨 Wrapping it up with a bow\u2026', '🎨 Almost there, polishing the cards\u2026'], 'Step 4/4 \u00b7 Writing your Year with Agents');
windowObj.renderWrappedProgress({ state: 'running', stage: 'unknown_stage' });
assert.equal(wit.textContent, 'Generating locally\u2026', 'unknown stage falls back to copy.generating');
context.translate = token => (token === '[[i18n:ui.wrapped_generating]]' ? 'Translated generating locally\u2026' : token);
windowObj.renderWrappedProgress({ state: 'running', stage: 'other_unknown_stage' });
assert.equal(wit.textContent, 'Translated generating locally\u2026', 'unknown stage translates when locale.js is loaded');
delete context.translate;
assert.equal(copy.loading_lines.ask[1], '💬 {agent} is choosing its words carefully\u2026');
for (const line of Object.values(copy.loading_lines).flat()) assert.ok(!line.includes('\u2026\u2026'));

// The stage and step come from wrapped.status, never from a timer: ticking the
// rotation timer many times only alternates the two lines of the current stage.
windowObj.renderWrappedProgress({ state: 'running', stage: 'collect', ask_agents: true });
for (let i = 0; i < 12; i++) witTimer().fn();
assert.equal(step.textContent, 'Step 2/4 \u00b7 Collecting history', 'timer ticks never advance the stage');
assert.ok(copy.loading_lines.collect.includes(wit.textContent), 'timer ticks stay inside the current stage lines');
assert.equal(windowObj.agentsWrappedState().stage, 'collect');
// A later status moves the stage; the lines switch to that stage at once.
windowObj.renderWrappedProgress({ state: 'running', stage: 'ask', agent_name: 'Codex', ask_agents: true });
assert.equal(step.textContent, 'Step 3/4 \u00b7 Asking agents');
assert.equal(windowObj.agentsWrappedState().stage, 'ask');
assert.equal(wit.textContent, copy.loading_lines.ask[0]);
// M follows the run's ask opt-in as the status reports it: 3 steps when off,
// numbering contiguous (render is step 3, not 4).
windowObj.renderWrappedProgress({ state: 'running', stage: 'collect', ask_agents: false });
assert.equal(step.textContent, 'Step 2/3 \u00b7 Collecting history');
windowObj.renderWrappedProgress({ state: 'running', stage: 'render', ask_agents: false });
assert.equal(step.textContent, 'Step 3/3 \u00b7 Writing your Year with Agents');
windowObj.renderWrappedProgress({ state: 'running', stage: 'render', ask_agents: true });
assert.equal(step.textContent, 'Step 4/4 \u00b7 Writing your Year with Agents');
// An ask stage always counts the ask step, even if the opt-in was not reported.
windowObj.renderWrappedProgress({ state: 'running', stage: 'collect' });
windowObj.renderWrappedProgress({ state: 'running', stage: 'ask' });
assert.match(step.textContent, /^Step 3\/4 /);
// Back to this run's own opt-in (checked: 4 steps) for the rest of the test.
windowObj.renderWrappedProgress({ state: 'running', stage: 'detect', ask_agents: true });
assert.equal(step.textContent, 'Step 1/4 \u00b7 Finding history');

// Success: dialog stays open with the exact headline (no em-dash), close icon, and Regenerate / Open.
const successTitleNode = dialogParts['.wrapped-success-title'];
const reopen = dialogParts['.wrapped-reopen'];
const closeBtn = dialogParts['.wrapped-close'];
const successMarkup = dialog._innerHTML.match(/<div class="wrapped-pane" data-pane="success"[^>]*>([\s\S]*?)<\/div>\s*<div class="wrapped-pane" data-pane="error"/)?.[1] || '';
assert.ok(successMarkup, 'success pane markup present');
const successActions = successMarkup.match(/<div class="wrapped-actions">([\s\S]*?)<\/div>/)?.[1] || '';
assert.deepEqual(
  [...successActions.matchAll(/class="([^"]+)"/g)].map(m => m[1]),
  ['wrapped-regenerate', 'wrapped-reopen'],
  'success pane footer has exactly Regenerate and Open, in that order'
);
assert.ok(!/wrapped-done|wrapped-open-again/.test(successMarkup), 'Done and Open again buttons removed');
assert.match(successMarkup, /<button type="button" class="icon ios-app-close wrapped-close" aria-label="Close"><svg viewBox="0 0 20 20" aria-hidden="true"><path d="m6 6 8 8M14 6l-8 8"\/><\/svg><\/button>/, 'success pane has top-right close icon button');
assert.equal('open_again' in copy, false, 'unused open_again copy key removed');
assert.equal('done' in copy, false, 'unused done copy key removed');
assert.ok(!JSON.stringify(copy).includes('\u2014'), 'no em-dash anywhere in dialog copy');
assertEmojiGift(giftBtn, 'the gift stays colored while the Year generates');
windowObj.renderWrappedProgress({ state: 'done', result: { path: '/tmp/x/index.html' } });
assertLineGift(giftBtn, 'a generated Year turns the gift into the line icon');
assert.equal(dialog.open, true, 'success does not auto-close the dialog');
assert.equal(dialog.getAttribute('data-state'), 'success');
assert.equal(successPane.hidden, false);
assert.equal(consentPane.hidden, true);
assert.equal(loadingPane.hidden, true);
assert.equal(timers.length, 0, 'rotation stops on success');
assert.equal(successTitleNode.textContent, '🎁 Your Year with Agents is ready. Opened in your browser.');
assert.equal(successTitleNode.textContent.includes('\u2014'), false, 'no em-dash in success title');
assert.equal(reopen.textContent, 'Open');
assert.equal(windowObj.agentsWrappedState().opening, false);

// Open posts only wrapped-reopen: no second wrapped-open (no re-run); one reopen at a time.
const opensBefore = sent.filter(m => m.startsWith('wrapped-open:')).length;
reopen.onclick();
reopen.onclick();
assert.equal(sent.filter(m => m.startsWith('wrapped-open:')).length, opensBefore, 'Open does not post wrapped-open');
assert.equal(sent.filter(m => m === 'wrapped-reopen:').length, 1, 'idempotent while an open is in flight');
assert.equal(reopen.disabled, true);
assert.equal(dialog.open, true);
windowObj.renderWrappedReopen({ ok: true });
assert.equal(reopen.disabled, false);
assert.equal(dialogParts['.wrapped-success-error'].hidden, true);
assert.equal(dialog.getAttribute('data-state'), 'success');
reopen.onclick();
assert.equal(sent.filter(m => m === 'wrapped-reopen:').length, 2, 'a finished reopen can run again');
// Open errors surface in the dialog the same way as wrapped.open's, and the dialog stays on success.
windowObj.renderWrappedReopen({ ok: false, code: 'open_failed', message: 'Could not open your Year with Agents page in a browser' });
assert.equal(dialogParts['.wrapped-success-error'].hidden, false);
assert.match(dialogParts['.wrapped-success-error'].textContent, /Could not open the page.*Could not open your Year with Agents page in a browser/);
assert.equal(dialog.getAttribute('data-state'), 'success');
assert.equal(reopen.disabled, false, 'can try again after an open error');
// Close icon button clears in-flight reopening state and closes the dialog like Done did.
reopen.onclick();
assert.equal(windowObj.agentsWrappedState().reopening, true);
closeBtn.onclick();
assert.equal(dialog.open, false, 'Close icon closes the dialog');
assert.equal(windowObj.agentsWrappedState().reopening, false, 'Close resets reopening state');
assert.equal(reopen.disabled, false, 'Close re-enables Open via setDialogState');
assert.equal(sent.filter(m => m.startsWith('wrapped-open:')).length, opensBefore, 'Close does not run again');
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
assert.equal(regenerate.textContent, 'Regenerate');
assert.equal(reopen.textContent, 'Open');
assert.deepEqual(successPane.children.filter(c => c.tag === 'button' && c !== closeBtn).map(c => c.textContent), ['Regenerate', 'Open']);
sent.length = 0;
entry.onclick();
assert.equal(dialog.open, true);
assert.equal(dialog.getAttribute('data-state'), 'success', 'a generated Wrapped opens on the ready state');
assert.equal(consentPane.hidden, true, 'no first page before the ready state');
assert.equal(successTitleNode.textContent, '🎁 Your Year with Agents is ready. Opened in your browser.');
assert.deepEqual(sent.filter(m => m.startsWith('wrapped-refresh:')), ['wrapped-refresh:'], 'every open asks native for a fresh lookup');
assert.equal(sent.filter(m => m.startsWith('wrapped-open:')).length, 0, 'ready state does not run anything');
windowObj.renderWrappedRefresh({ askable_agents: true, ready: { path: '/tmp/x/index.html', generated_at: '2026-12-03T09:00:00Z' } });
assert.equal(dialog.getAttribute('data-state'), 'success');
// The page file is gone: the answer has no ready record, so the first page shows.
windowObj.renderWrappedRefresh({ askable_agents: true, ready: null });
assert.equal(dialog.getAttribute('data-state'), 'consent', 'missing file falls back to the initial screen');
assert.equal(windowObj.agentsWrappedState().ready, false);
assert.equal(consentPane.hidden, false);
assert.equal(askBox.checked, true);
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
assert.equal(askBox.disabled, true, 'ask checkbox disabled without an askable CLI');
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
assert.equal(step.textContent, 'Step 3/3 \u00b7 Writing your Year with Agents');
windowObj.renderWrappedProgress({ state: 'running', stage: 'open' });
assert.equal(step.textContent, 'Step 3/3 \u00b7 Writing your Year with Agents');
assert.equal(wit.textContent, copy.loading_lines.render[0]);
// A second run's output replaces the record.
windowObj.renderWrappedProgress({ state: 'done', result: { path: '/tmp/y/index.html' } });
assert.equal(dialog.getAttribute('data-state'), 'success');
assert.equal(windowObj.agentsWrappedState().readyPath, '/tmp/y/index.html', 'the second run replaces the record');
// The fresh lookup after the second run now reports the new page.
windowObj.renderWrappedRefresh({ askable_agents: false, ready: { path: '/tmp/y/index.html', generated_at: '2026-12-03T10:00:00Z' } });
assert.equal(windowObj.agentsWrappedState().readyPath, '/tmp/y/index.html');
closeBtn.onclick();
assert.equal(dialog.open, false);

// Regenerate then Not now forgets the old result (TASK-98).
const readyY = { path: '/tmp/y/index.html', generated_at: '2026-12-03T10:00:00Z' };
const laterBtnNode = dialogParts['.wrapped-later'];
const escapeDialog = () => { dialog.open = false; dialog.listeners.close(); };
const clears = () => sent.filter(m => m === 'wrapped-clear:').length;
const assertFreshFlow = label => {
  assert.equal(dialog.open, true, label + ': dialog opens');
  assert.equal(dialog.getAttribute('data-state'), 'consent', label + ': fresh generate flow');
  assert.equal(consentPane.hidden, false, label + ': consent page shows');
  assert.equal(successPane.hidden, true, label + ': no Regenerate / Open');
  assert.equal(windowObj.agentsWrappedState().ready, false, label + ': ready is false');
  assert.equal(sent.filter(m => m.startsWith('wrapped-open:')).length, 0, label + ': nothing runs by itself');
};
const regenerateThenBackOut = backOut => {
  entry.onclick();
  assert.equal(dialog.getAttribute('data-state'), 'success', 'setup: ready screen');
  assert.deepEqual(successPane.children.filter(c => c.tag === 'button' && c !== closeBtn).map(c => c.textContent), ['Regenerate', 'Open']);
  regenerate.onclick();
  assert.equal(dialog.getAttribute('data-state'), 'consent');
  // The lookup answer still names the old page: ignored while regenerating.
  windowObj.renderWrappedRefresh({ askable_agents: true, ready: readyY });
  assert.equal(dialog.getAttribute('data-state'), 'consent');
  sent.length = 0;
  backOut();
  assert.equal(dialog.open, false);
  assert.deepEqual(sent, ['wrapped-clear:'], 'backing out of Regenerate posts exactly one wrapped-clear:');
  assert.equal(windowObj.agentsWrappedState().ready, false, 'in-memory ready stays null');
  sent.length = 0;
  entry.onclick();
  assertFreshFlow('after backing out');
  assert.equal(clears(), 0, 'opening the entry does not clear again');
  // Late or repeated answers that still report the old path (the page file still exists) do not revive it.
  windowObj.renderWrappedRefresh({ askable_agents: true, ready: readyY });
  assertFreshFlow('refresh with the old path');
  windowObj.renderAgentsWrapped({ askable_agents: true, wrapped_seen: true, wrapped_ready: readyY });
  assertFreshFlow('settings view with the old path');
  // A refresh with no record (what the service answers after wrapped.clear) is the same.
  windowObj.renderWrappedRefresh({ askable_agents: true, ready: null });
  assertFreshFlow('refresh after wrapped.clear');
  // A later successful generate works as today, even to the same page path, and is ready again.
  dialogParts['.wrapped-open'].onclick();
  windowObj.renderWrappedProgress({ state: 'done', result: { path: readyY.path } });
  assert.equal(dialog.getAttribute('data-state'), 'success');
  assert.equal(windowObj.agentsWrappedState().readyPath, readyY.path);
  windowObj.renderWrappedRefresh({ askable_agents: true, ready: readyY });
  assert.equal(windowObj.agentsWrappedState().readyPath, readyY.path, 'a new run to the same path is accepted again');
  closeBtn.onclick();
  assert.equal(dialog.open, false);
};
sent.length = 0;
regenerateThenBackOut(() => laterBtnNode.onclick());
regenerateThenBackOut(escapeDialog);

// Plain path, no Regenerate: Close or escaping never forgets the result.
sent.length = 0;
entry.onclick();
assert.equal(dialog.getAttribute('data-state'), 'success');
closeBtn.onclick();
assert.equal(dialog.open, false);
entry.onclick();
assert.equal(dialog.getAttribute('data-state'), 'success', 'Close then the entry again: still ready');
assert.equal(windowObj.agentsWrappedState().ready, true);
assert.deepEqual(successPane.children.filter(c => c.tag === 'button' && c !== closeBtn).map(c => c.textContent), ['Regenerate', 'Open']);
windowObj.renderWrappedRefresh({ askable_agents: true, ready: readyY });
assert.equal(dialog.getAttribute('data-state'), 'success');
escapeDialog();
entry.onclick();
assert.equal(dialog.getAttribute('data-state'), 'success', 'closing the ready screen then the entry again: still ready');
reopen.onclick();
assert.ok(sent.includes('wrapped-reopen:'), 'Open still reopens the page');
windowObj.renderWrappedReopen({ ok: true });
assert.equal(clears(), 0, 'no wrapped-clear: without Regenerate');
// Regenerate then a real run (no Not now) clears nothing either.
regenerate.onclick();
dialogParts['.wrapped-open'].onclick();
windowObj.renderWrappedProgress({ state: 'done', result: { path: '/tmp/z/index.html' } });
escapeDialog();
assert.equal(clears(), 0, 'a started run is not a back-out');
windowObj.renderWrappedProgress({ state: 'done', result: { path: readyY.path } });
windowObj.renderWrappedRefresh({ askable_agents: true, ready: readyY });
entry.onclick();
closeBtn.onclick();

// Askable again: the block is back, checked by default, with the exact copy.

windowObj.setAgentsWrappedAskable(false);
entry.onclick();
regenerate.onclick();
windowObj.renderWrappedRefresh({ askable_agents: true, ready: { path: '/tmp/y/index.html' } });
assert.equal(askItem.hidden, false, 'ask block shows when a CLI is askable');
assert.equal(askBox.checked, true, 'checked by default when askable');
assert.equal(askBox.disabled, false);
assert.equal(askLabelNode.textContent, 'Ask up to 3 of your agents for a short note about you');
assert.equal(askSubNode.textContent, 'Uses their own quota (a few thousand tokens).');
assert.equal(promptBlock.hidden, true);
assert.ok(!/\[[yY]\/[nN]\]/.test(visibleText(consentPane)));

// Error surfaces Retry + fallback chip + show log; Retry restores lastParams.
sent.length = 0;
askBox.checked = false;
dialogParts['.wrapped-open'].onclick();
windowObj.renderWrappedFault('timeout', 'Timed out while Reading your agent history');
assert.equal(dialog.getAttribute('data-state'), 'error');
assert.match(dialogParts['.wrapped-error-title'].textContent, /Timed out/i);
assert.equal(dialogParts['.wrapped-fallback-chip'].textContent, 'fen year');
assert.equal(dialogParts['.wrapped-retry'].textContent, copy.retry);
assert.equal(dialogParts['.wrapped-show-log'].textContent, copy.show_log);
dialogParts['.wrapped-retry'].onclick();
assert.deepEqual(sent.filter(m => m.startsWith('wrapped-open:')), [
  'wrapped-open:{"read_consent":true,"ask_agents":false}',
  'wrapped-open:{"read_consent":true,"ask_agents":false}'
], 'Retry restores unchecked ask choice from lastParams');
windowObj.renderWrappedFault('timeout', 'Timed out again');
dialogParts['.wrapped-error-later'].onclick();
assert.equal(askBox.checked, true, 'error Not now resets ask checkbox to askable');
sent.length = 0;
windowObj.openAgentsWrapped();
dialogParts['.wrapped-open'].onclick();
windowObj.renderWrappedFault('timeout', 'Timed out with ask on');
dialogParts['.wrapped-retry'].onclick();
assert.deepEqual(sent.filter(m => m.startsWith('wrapped-open:')), [
  'wrapped-open:{"read_consent":true,"ask_agents":true}',
  'wrapped-open:{"read_consent":true,"ask_agents":true}'
], 'Retry restores checked ask choice from lastParams');

const outOfDate = windowObj.wrappedMapFault('method_not_found', 'unsupported');
assert.match(outOfDate.title, /out of date/i);

windowObj.renderWrappedProgress({ state: 'done' });
assertLineGift(giftBtn, 'after a generated Year the gift keeps the line icon');

assert.match(html, /header-login[\s\S]*id="bell"/);
assert.match(preview, /data-state="loading"/);
assert.ok(preview.includes('<strong class="wrapped-generating">Generating locally\u2026</strong>'), 'preview shows Generating locally heading');
assert.ok(!preview.includes('<strong class="wrapped-generating">Generating\u2026</strong>'), 'preview does not keep old bare Generating heading');
assert.match(preview, /data-state="error"/);
assert.match(preview, /data-state="success"/);
assert.match(preview, /Step 3\/4 \u00b7 Asking agents/);
assert.ok(copy.loading_lines.detect.some(l => preview.includes(l.replace(/"/g, '&quot;')) || preview.includes(l)), 'preview shows an exact detect line');
assert.ok(preview.includes('🎁 Your Year with Agents is ready. Opened in your browser.'));
assert.ok(!preview.includes('\u2014'), 'preview has no em-dash');
assert.ok(!/wrapped-done|wrapped-open-again/.test(preview), 'preview has no Done or Open again buttons');
assert.ok(preview.includes('<button type="button" class="wrapped-regenerate">Regenerate</button><button type="button" class="wrapped-reopen">Open</button>'), 'preview success footer has Regenerate then Open');
assert.ok(preview.includes('class="icon ios-app-close wrapped-close" aria-label="Close"'), 'preview success pane has close button');
assert.ok(preview.includes('See the prompt'));
assert.ok(preview.includes('Regenerate'), 'preview shows Regenerate');
assert.ok(!/askable|ask-unavailable/i.test(preview), 'preview has no missing-CLI hint');
assert.match(preview, /no agent CLI found/, 'preview shows a first page without the ask block');
assert.match(preview, /persisted ready/, 'preview shows the persisted ready state');
for (const title of ['Timed out', 'No agent history', 'Fennec service is out of date, restart Fennec', 'Fennec is still starting', 'Permission needed', 'Could not open the page']) {
  assert.ok(preview.includes(title), 'preview shows error state: ' + title);
}

// Sticky footer: in every state the action buttons live in .wrapped-actions
// beside (never inside) the scrolling .wrapped-body, so expanding Details or
// the prompt can never push them out of the dialog.
function footerStructure(markup, label) {
  const stack = [];
  const panes = {};
  let pane = null;
  for (const m of markup.matchAll(/<(\/?)div\b([^>]*)>/g)) {
    if (m[1]) { const closed = stack.pop(); if (closed.pane) pane = null; continue; }
    const cls = (m[2].match(/class="([^"]*)"/) || [, ''])[1].split(/\s+/);
    const entry = { cls, pane: null };
    const paneName = (m[2].match(/data-pane="([^"]+)"/) || [])[1];
    if (paneName) { entry.pane = paneName; pane = paneName; panes[paneName] = panes[paneName] || { body: 0, actions: 0, actionsInBody: 0 }; }
    if (pane && cls.includes('wrapped-body')) panes[pane].body++;
    if (pane && cls.includes('wrapped-actions')) {
      panes[pane].actions++;
      if (stack.some(e => e.cls.includes('wrapped-body'))) panes[pane].actionsInBody++;
    }
    stack.push(entry);
  }
  assert.equal(stack.length, 0, label + ': balanced div markup');
  return panes;
}
const dialogPanes = footerStructure(dialog._innerHTML, 'dialog');
same(Object.keys(dialogPanes).sort(), ['consent', 'error', 'loading', 'success']);
for (const [name, p] of Object.entries(dialogPanes)) {
  assert.equal(p.body, 1, name + ' has one scrolling body');
  assert.equal(p.actionsInBody, 0, name + ' buttons are outside the scrolling body');
  if (name !== 'loading') assert.equal(p.actions, 1, name + ' has a footer with its buttons');
}
assert.equal(dialogPanes.loading.actions, 0, 'loading has no action buttons to keep visible');
const previewPanes = footerStructure(preview, 'preview');
for (const [name, p] of Object.entries(previewPanes)) {
  assert.equal(p.actionsInBody, 0, 'preview ' + name + ': buttons outside the body');
}
assert.match(panelCss, /\.wrapped-dialog\[open\]\{[^}]*display:flex;flex-direction:column;max-height:calc\(100vh - 28px\);overflow:hidden/);
assert.match(panelCss, /\.wrapped-pane\{[^}]*display:flex;flex-direction:column;[^}]*min-height:0/);
assert.match(panelCss, /\.wrapped-body\{[^}]*flex:1 1 auto;min-height:0;overflow-y:auto;overflow-x:hidden/, 'wrapped-body prevents horizontal scrollbars');
assert.match(panelCss, /\.wrapped-close\{[^}]*margin:0\b/, 'wrapped-close clears negative margins from .ios-app-close so it stays inside .wrapped-body');
assert.doesNotMatch(panelCss, /\.wrapped-close\{[^}]*margin[^;}]*-/, 'wrapped-close has no negative margins that overflow .wrapped-body');
assert.match(panelCss, /\.wrapped-actions\{flex:none;/);
assert.match(panelCss, /\.wrapped-actions \.wrapped-open,\.wrapped-actions \.wrapped-retry,\.wrapped-actions \.wrapped-reopen\{[^}]*background:var\(--orange\)/, 'Open is styled as the primary button');
assert.ok(!/wrapped-done/.test(panelCss), 'panel.css has no wrapped-done rule');
assert.match(panelCss, /\.wrapped-dialog\{width:min\(420px,calc\(100vw - 28px\)\)\}/, 'the dialog stays 420px wide');
// Preview states for the intro, Details, and the footer.
assert.ok(preview.includes('<details class="wrapped-details" open><summary>\u25be Details</summary>'), 'preview shows Details expanded');
assert.ok(preview.includes('<details class="wrapped-details"><summary>\u25b8 Details</summary>'), 'preview shows Details collapsed');
assert.ok(preview.includes('id="ask-1" checked'), 'preview default consent shot has ask checked');
assert.ok(preview.includes('consent: ask unchecked') && preview.includes('id="ask-3">'), 'preview shows ask unchecked state');
assert.ok(preview.includes(copy.intro_line1) && preview.includes(copy.intro_line2) && preview.includes(copy.details));
assert.ok(/loading: detect/.test(preview) && /loading: ask/.test(preview) && /ready \/ success/.test(preview));
assert.ok(!new RegExp('this ' + 'Mac|coding ' + 'agents').test(preview));

assert.equal(windowObj.agentsWrappedState().stallNormalMs, 60_000);
assert.equal(windowObj.agentsWrappedState().stallAskMs, 180_000);
assert.equal(windowObj.agentsWrappedState().safetyCapMs, 15 * 60_000);

// Off-season (SEASON_OPEN forced to false in a copy of the source): Year stays unavailable and openAgentsWrapped does nothing.
{
  const offSource = source.replace(/const SEASON_OPEN = (true|false);/, 'const SEASON_OPEN = false;');
  assert.match(source, /const SEASON_OPEN = (true|false);/, 'SEASON_OPEN declaration found');
  const offSent = [];
  const offWin = {};
  let offDialog = null;
  const offCard = makeNode('div');
  offCard.querySelector = () => makeNode('span');
  const offToggle = makeNode('button');
  const offHeader = makeNode('header');
  const offBell = makeNode('button');
  offHeader.append(offBell);
  const offDoc = {
    body: { append(d) { offDialog = d; } },
    querySelector: s => ({ '#agents-wrapped-card': offCard, '#agents-wrapped-toggle': offToggle, '#bell': offBell }[s] || null),
    createElement: tag => {
      const n = makeNode(tag);
      n.querySelector = s => dialogParts[s] || find(n, s) || makeNode('div');
      n.setAttribute = (k, v) => { n.attrs[k] = v; };
      n.getAttribute = k => n.attrs[k] ?? null;
      n.addEventListener = () => {};
      return n;
    }
  };
  const offCtx = vm.createContext({ window: offWin, JSON, document: offDoc, send: m => offSent.push(m), setInterval: () => 1, clearInterval() {} });
  vm.runInContext(copySource, offCtx);
  vm.runInContext(offSource, offCtx);
  assert.equal(offWin.isAgentsWrappedAvailable(), false, 'off-season reports Year unavailable');
  offWin.openAgentsWrapped();
  assert.equal(offDialog.open, false, 'off-season openAgentsWrapped does not open dialog');
  assert.deepEqual(offSent, [], 'off-season openAgentsWrapped sends nothing');
}

console.log('PASS Your Year with Agents honest consent, ask opt-in, loading/error states, idempotent open, out-of-date mapping, ask stage text, gift emoji/line swap');
