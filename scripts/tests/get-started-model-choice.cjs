// Get started step 2 when Confirm ends with a model problem (FEN-1265): the
// person only picks an agent, so the card never lists models; it says the
// cloud has none from this sign-in and offers a re-import, never a bare Retry.
const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');

class El {
  constructor(tag) { this.tagName = tag; this.children = []; this.attrs = {}; this.hidden = false; this.disabled = false; this.className = ''; this.id = ''; }
  append(...nodes) { for (const n of nodes) this.children.push(typeof n === 'string' ? { text: n } : n); }
  replaceChildren(...nodes) { this.children = []; this.append(...nodes); }
  insertBefore(node) { this.children.unshift(node); }
  set textContent(v) { this.children = [{ text: String(v) }]; }
  get textContent() { return this.children.map(c => (c.text !== undefined ? c.text : c.textContent)).join(''); }
  set innerHTML(_) { this.children = []; }
  get lastChild() { return this.children[this.children.length - 1]; }
  setAttribute(k, v) { this.attrs[k] = v; }
  click() { if (this.onclick && !this.disabled) this.onclick(); }
  all(pred, out = []) { for (const c of this.children) if (c instanceof El) { if (pred(c)) out.push(c); c.all(pred, out); } return out; }
  byClass(name) { return this.all(c => c.className.split(' ').includes(name)); }
  querySelector(sel) { return this.byClass(sel.replace(/^\./, ''))[0] || null; }
  get style() { return this._style || (this._style = {}); }
}

function load() {
  const agents = new El('section'); const list = new El('div'); agents.append(list);
  const sent = []; const timers = []; const clock = { now: 1_000_000 };
  const ctx = {
    Date: { now: () => clock.now },
    document: { createElement: tag => new El(tag), querySelector: sel => ({ '#agents': agents, '#agent-list': list }[sel] || null) },
    send: action => sent.push(action),
    setTimeout: (fn) => { timers.push(fn); return timers.length; }, clearTimeout: () => {},
    authorized: true, detectedAgents: [], takeoverAgents: new Set(), activeTakeoverAgents: new Set(),
    takeoverChanging: false, takeoverSelectionKnown: true, routeResults: new Map(), lastSessionTerminals: [],
    fennecPreparationStage: '',
  };
  ctx.window = ctx;
  for (const name of ['renderAgents', 'renderTakeover', 'renderHerdrSessions', 'renderPreparation', 'renderRouteResults', 'renderAuthorized', 'renderSignedOut', 'renderPreferences']) ctx[name] = () => {};
  vm.createContext(ctx);
  vm.runInContext(fs.readFileSync('native/macos/UI/get-started.js', 'utf8'), ctx);
  const card = agents.children[0];
  return { ctx, card, sent, timers, clock, render: () => ctx.renderAgents(ctx.detectedAgents), prefs: v => ctx.renderPreferences(v) };
}
const codex = { id: 'codex', name: 'Codex CLI', icon: 'codex.svg', installed: true, cloudSupported: true };
const t = (message, fn) => { fn(); console.log('PASS ' + message); };
// Step 2 is current: the cloud computer is ready and Codex was confirmed but failed.
function failedCodex(status, models) {
  const s = load();
  s.ctx.translate = text => text;
  s.ctx.gatewayModels = models;
  s.ctx.detectedAgents = [codex];
  s.ctx.takeoverAgents = new Set(['codex']);
  s.prefs({});
  s.ctx.renderPreparation({ session_service_ready: true });
  s.ctx.renderAgentEnableResult({ agent: 'codex', status });
  return s;
}

t('step 2 never lists models to pick, even when the cloud has some', () => {
  const s = failedCodex('model_unavailable', ['kimi-code/k3', 'codex/gpt-6.2-sol', 'codex/gpt-6.2-astra']);
  const text = s.card.textContent;
  assert.doesNotMatch(text, /choose_a_model/);
  assert.doesNotMatch(text, /ui\.retry/);
  assert.equal(s.card.byClass('gs-chip').filter(c => /gpt-6/.test(c.textContent)).length, 0);
  assert.match(text, /cloud_models_pending_import/);
});

t('no cloud model says why and imports the Mac sign-in again', () => {
  let imported = null;
  const s = failedCodex('model_unavailable', []);
  s.ctx.toggleAgentRunInCloud = (agent, options) => { imported = [agent.id, options.confirm]; };
  // FEN-1285: the import was confirmed; only its models are late.
  assert.match(s.card.textContent, /cloud_models_pending_import/);
  assert.doesNotMatch(s.card.textContent, /cloud_models_empty_import/);
  const fix = s.card.byClass('gs-fix')[0];
  assert.match(fix.textContent, /import_from_this_mac/);
  fix.click();
  assert.deepEqual(imported, ['codex', true]);
});

t('consent_required asks to import, not to choose a model', () => {
  const s = failedCodex('consent_required', ['codex/gpt-6.2-sol']);
  assert.match(s.card.textContent, /cloud_models_empty_import/);
  assert.doesNotMatch(s.card.textContent, /choose_a_model/);
});

t('model_selection_required is not a choice in step 2 either', () => {
  const s = failedCodex('model_selection_required', ['codex/gpt-6.2-sol']);
  assert.doesNotMatch(s.card.textContent, /choose_a_model/);
  assert.match(s.card.byClass('gs-fix')[0].textContent, /import_from_this_mac/);
});

t('a saved cloud selection does not show configuration before Confirm', () => {
  const s = load(); s.ctx.translate = text => text;
  s.ctx.detectedAgents = [codex];
  s.ctx.takeoverAgents = new Set(['codex']);
  s.prefs({}); s.ctx.renderPreparation({session_service_ready:true});
  assert.doesNotMatch(s.card.textContent, /configuring_agent_models/);
  assert.match(s.card.textContent, /gs_pick_an_agent/);
  s.ctx.renderAgentEnableResult({agent:'codex',status:'pending'});
  assert.match(s.card.textContent, /configuring_agent_models/);
});

t('onboarding telemetry preserves the chip explicit Confirm option', () => {
  let forwarded;
  const c = {authorized:true, activeTakeoverAgents:new Set(), takeoverAgents:new Set(['codex']), cloudEnableConfirmedAgents:new Set(), performance:{now:()=>1},
    document:{hidden:false,body:{},querySelector:()=>null,querySelectorAll:()=>[],addEventListener(){}},
    MutationObserver:class {observe(){}}, queueMicrotask:()=>{}, addEventListener(){},
    emitTelemetryEvent(){}, toggleAgentRunInCloud:(...args)=>{forwarded=args;}};
  c.window=c; vm.createContext(c);
  vm.runInContext(fs.readFileSync('native/macos/UI/onboarding-telemetry.js','utf8'),c);
  const options={confirm:true}; c.toggleAgentRunInCloud(codex,options);
  assert.equal(forwarded[0],codex); assert.equal(forwarded[1],options);
});
