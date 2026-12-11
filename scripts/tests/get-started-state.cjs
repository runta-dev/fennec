// The Get started card (native/macos/UI/get-started.js) in each state the
// design (docs/get-started.md) names, with a minimal DOM.
const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');

class El {
  constructor(tag) { this.tagName = tag; this.children = []; this.attrs = {}; this.style = {}; this.hidden = false; this.disabled = false; this.className = ''; this.id = ''; }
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
  querySelector(sel) { return sel.startsWith('.') ? this.byClass(sel.slice(1))[0] || null : null; }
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
    fennecPreparationStage: '', translate: text => text,
  };
  ctx.window = ctx;
  for (const name of ['renderAgents', 'renderTakeover', 'renderHerdrSessions', 'renderPreparation', 'renderRouteResults', 'renderAuthorized', 'renderSignedOut', 'renderPreferences']) ctx[name] = () => {};
  vm.createContext(ctx);
  vm.runInContext(fs.readFileSync('native/macos/UI/get-started.js', 'utf8'), ctx);
  const card = agents.children[0];
  return { ctx, card, sent, timers, clock, render: () => ctx.renderAgents(ctx.detectedAgents), prefs: v => ctx.renderPreferences(v) };
}
const codex = { id: 'codex', name: 'Codex CLI', icon: 'codex.svg', installed: true, cloudSupported: true };
const claude = { id: 'claude', name: 'Claude Code', icon: 'claude.svg', installed: true, cloudSupported: true };
const pi = { id: 'pi', name: 'Pi', icon: 'pi.svg', installed: true, cloudSupported: true };
const t = (message, fn) => { fn(); console.log('PASS ' + message); };

t('hidden until signed in and preferences are known', () => {
  const s = load(); s.render(); assert.equal(s.card.hidden, true);
  s.ctx.authorized = false; s.prefs({}); assert.equal(s.card.hidden, true);
});

t('step 1 shows inline setup copy, progress, season-gated Year entry, and flips to Cloud computer ready on success', () => {
  let yearOpened = 0;
  let wrappedSeasonOpen = false;
  const s = load(); s.ctx.detectedAgents = [codex, claude];
  s.ctx.isAgentsWrappedAvailable = () => wrappedSeasonOpen;
  s.ctx.openAgentsWrapped = () => { yearOpened++; };
  s.prefs({});
  assert.equal(s.card.hidden, false);
  assert.equal(s.card.byClass('gs-count')[0].textContent, '0 / 3');
  assert.match(s.card.byClass('current')[0].textContent, /preparing_cloud_computer/);
  assert.equal(s.card.byClass('gs-setup-muted')[0].textContent, '[[i18n:ui.gs_choose_sync_next_step]]');
  assert.equal(s.card.byClass('gs-setup-progress').length, 1);
  assert.equal(s.card.byClass('gs-year-link').length, 0, 'off-season hides Year link in step 1');
  wrappedSeasonOpen = true;
  s.render();
  const yearBtn = s.card.byClass('gs-year-link')[0];
  assert.equal(yearBtn.textContent, '[[i18n:ui.gs_while_waiting_year]]');
  yearBtn.click();
  assert.equal(yearOpened, 1);
  s.ctx.fennecPreparationStage = 'agents_installed';
  s.ctx.renderPreparation({ stage: 'agents_installed', session_service_ready: 'true' });
  assert.equal(s.card.byClass('gs-count')[0].textContent, '1 / 3');
  assert.match(s.card.byClass('done')[0].textContent, /gs_cloud_ready/);
  assert.equal(s.card.byClass('gs-year-link').length, 0);
});

t('step 2 chips are visible during setup, queue a pick, and auto-proceed when ready', () => {
  const s = load(); const picked = [];
  s.ctx.detectedAgents = [codex, claude];
  s.ctx.toggleAgentRunInCloud = (agent, options) => { picked.push([agent.id, options.confirm]); };
  s.ctx.fennecPreparationStage = 'connecting';
  s.ctx.renderPreparation({ stage: 'connecting', session_service_ready: 'false' });
  s.prefs({});
  const chips = s.card.byClass('gs-chip');
  assert.deepEqual(chips.map(c => c.textContent), ['Codex CLI', 'Claude Code']);
  chips[1].click();
  assert.deepEqual(picked, [], 'picking before setup finishes queues instead of starting early');
  assert.equal(s.card.byClass('gs-queued-note')[0].textContent, '[[i18n:ui.gs_will_start_when_ready]]');
  s.ctx.fennecPreparationStage = 'agents_installed';
  s.ctx.renderPreparation({ stage: 'agents_installed', session_service_ready: 'true' });
  assert.deepEqual(picked, [['claude', true]], 'queued agent proceeds automatically once ready');
});

t('step 1 shows inline error and Retry on failure', () => {
  const s = load(); s.ctx.detectedAgents = [codex]; s.prefs({});
  s.ctx.fennecPreparationStage = 'failed';
  s.ctx.renderPreparation({ stage: 'failed', status: 'runtime_preparation_failed' });
  assert.equal(s.card.byClass('gs-count')[0].textContent, '0 / 3');
  const retry = s.card.byClass('gs-fix')[0];
  assert.equal(retry.textContent, '[[i18n:ui.retry]]');
  retry.click();
  assert.equal(s.sent.pop(), 'retry-runtime');
});

t('agents_need_attention with the session service ready finishes step 1 and leaves step 2 actionable', () => {
  const s = load(); const picked = [];
  s.ctx.toggleAgentRunInCloud = (agent, options) => { picked.push([agent.id, options.confirm]); };
  s.ctx.detectedAgents = [codex, claude]; s.prefs({});
  s.ctx.fennecPreparationStage = 'agents_installed';
  s.ctx.renderPreparation({ stage: 'agents_installed', status: 'agents_need_attention', session_service_ready: 'true' });
  assert.equal(s.card.byClass('gs-count')[0].textContent, '1 / 3');
  assert.equal(s.card.byClass('gs-fix').length, 0, 'no Retry');
  assert.equal(s.card.byClass('gs-queued-note').length, 0, 'nothing waits on the cloud computer');
  const chips = s.card.byClass('gs-chip');
  assert.deepEqual(chips.map(c => c.textContent), ['Codex CLI', 'Claude Code']);
  chips[0].click();
  assert.deepEqual(picked, [['codex', true]]);
});

t('step 2 lists the preferred installed agents, Codex first, and a click selects one', () => {
  const s = load(); s.ctx.detectedAgents = [pi, claude, codex]; s.ctx.fennecPreparationStage = 'agents_installed'; s.ctx.renderPreparation({ stage: 'agents_installed', session_service_ready: 'true' }); s.prefs({});
  assert.equal(s.card.byClass('gs-count')[0].textContent, '1 / 3');
  const chips = s.card.byClass('gs-chip');
  assert.deepEqual(chips.map(c => c.textContent), ['Codex CLI', 'Claude Code']);
  let picked = null; s.ctx.toggleAgentRunInCloud = (agent, options) => { picked = [agent.id, options.confirm]; };
  chips[0].click(); assert.deepEqual(picked, ['codex', true]); assert.deepEqual(s.sent, []);
});

t('whatever its route status, a chip shows only the agent and a click opens the Confirm flow', () => {
  for (const status of ['credentials_required', 'model_selection_required', 'model_unavailable', 'consent_required']) {
    const s = load(); const picked = [];
    s.ctx.toggleAgentRunInCloud = (agent, options) => { picked.push([agent.id, options.confirm]); };
    s.ctx.detectedAgents = [codex, claude]; s.ctx.fennecPreparationStage = 'agents_installed'; s.ctx.renderPreparation({ stage: 'agents_installed', session_service_ready: 'true' });
    s.ctx.routeResults.set('codex', { status }); s.prefs({});
    const [chip, other] = s.card.byClass('gs-chip');
    assert.equal(chip.textContent, 'Codex CLI', status); assert.equal(other.textContent, 'Claude Code');
    chip.click(); other.click();
    assert.deepEqual(picked, [['codex', true], ['claude', true]], status); assert.deepEqual(s.sent, []);
  }
});

t('after Confirm, step 2 shows the sync in progress with the current stage until the agent is active', () => {
  const s = load(); s.ctx.detectedAgents = [codex, claude]; s.prefs({});
  s.ctx.fennecPreparationStage = 'agents_installed'; s.ctx.renderPreparation({ stage: 'agents_installed', runtime_id: 'A', session_service_ready: 'true' });
  const step2 = () => s.card.byClass('gs-step')[1];
  const progress = () => step2().byClass('loading-shimmer').map(n => n.textContent);
  assert.deepEqual(progress(), [], 'nothing in progress before a pick');
  s.ctx.renderAgentEnableResult({ agent: 'codex', status: 'pending' });
  assert.deepEqual(progress(), ['[[i18n:ui.configuring_agent_models]]']);
  // The enable reply arrives while the preparation pass it started keeps going.
  s.ctx.takeoverAgents = new Set(['codex']); s.ctx.renderTakeover();
  s.ctx.renderAgentEnableResult({ agent: 'codex', status: 'configured' });
  assert.deepEqual(progress(), ['[[i18n:ui.configuring_agent_models]]'], 'configured but not active is still syncing');
  for (const [stage, note] of [['allocating', '[[i18n:ui.configuring_agent_models]]'], ['installing_codex', '[[i18n:ui.installing_codex]]'], ['configuring_routes', '[[i18n:ui.finishing_cloud_computer_setup]]'], ['agents_installed', '[[i18n:ui.configuring_agent_models]]']]) {
    s.ctx.fennecPreparationStage = stage; s.ctx.renderPreparation({ stage, runtime_id: 'A', session_service_ready: 'true' });
    assert.equal(s.card.byClass('gs-count')[0].textContent, '1 / 3', stage);
    assert.deepEqual(progress(), [note], stage);
  }
  s.ctx.activeTakeoverAgents = new Set(['codex']); s.ctx.renderTakeover();
  assert.equal(s.card.byClass('gs-count')[0].textContent, '2 / 3');
  assert.deepEqual(progress(), []);
});

t('after a configured reply, a stale or interim missing-model route does not flash Import from this Mac while the pass runs', () => {
  for (const status of ['consent_required', 'model_selection_required', 'model_unavailable', 'credentials_required']) {
    const s = load(); s.ctx.detectedAgents = [codex]; s.prefs({});
    s.ctx.fennecPreparationStage = 'agents_installed'; s.ctx.renderPreparation({ stage: 'agents_installed', runtime_id: 'A', session_service_ready: 'true' });
    const importShown = () => s.card.byClass('gs-fix').some(b => b.textContent === '[[i18n:ui.import_from_this_mac]]')
      || s.card.textContent.includes('[[i18n:ui.sign_in_to_the_agents_you_want_to_use_on_your_mac_then_retry]]');
    const note = () => s.card.byClass('gs-step')[1].byClass('loading-shimmer').map(n => n.textContent);
    s.ctx.routeResults.set('codex', { agent: 'codex', status }); // from the pass before Confirm
    s.ctx.renderAgentEnableResult({ agent: 'codex', status: 'pending' });
    s.ctx.takeoverAgents = new Set(['codex']); s.ctx.renderTakeover();
    s.ctx.renderAgentEnableResult({ agent: 'codex', status: 'configured' });
    assert.equal(importShown(), false, status + ': before the pass shows up');
    assert.deepEqual(note(), ['[[i18n:ui.configuring_agent_models]]'], status);
    s.ctx.fennecPreparationStage = 'installing_codex'; s.ctx.renderPreparation({ stage: 'installing_codex', runtime_id: 'A', session_service_ready: 'true' });
    assert.equal(importShown(), false, status + ': while the pass runs');
    assert.deepEqual(note(), ['[[i18n:ui.installing_codex]]'], status);
    // The pass finished and the route still has no model: now offer the import.
    s.ctx.fennecPreparationStage = 'agents_installed'; s.ctx.renderPreparation({ stage: 'agents_installed', runtime_id: 'A', session_service_ready: 'true' });
    assert.equal(importShown(), true, status + ': after the pass');
  }
  // With no pass seen, the wait running out also shows it.
  const s = load(); s.ctx.detectedAgents = [codex]; s.prefs({});
  s.ctx.fennecPreparationStage = 'agents_installed'; s.ctx.renderPreparation({ stage: 'agents_installed', runtime_id: 'A', session_service_ready: 'true' });
  s.ctx.routeResults.set('codex', { agent: 'codex', status: 'model_unavailable' });
  s.ctx.takeoverAgents = new Set(['codex']); s.ctx.renderAgentEnableResult({ agent: 'codex', status: 'configured' });
  assert.equal(s.card.byClass('gs-fix').length, 0);
  s.timers.at(-1)();
  assert.equal(s.card.byClass('gs-fix')[0].textContent, '[[i18n:ui.import_from_this_mac]]');
});

t('a selected agent with a configured route keeps step 2 open until it is active', () => {
  const s = load(); s.ctx.openAgentDetail = () => {};
  s.ctx.detectedAgents = [codex]; s.ctx.fennecPreparationStage = 'agents_installed'; s.ctx.renderPreparation({ stage: 'agents_installed', session_service_ready: 'true' });
  s.ctx.takeoverAgents = new Set(['codex']); s.ctx.routeResults.set('codex', { status: 'configured' }); s.prefs({});
  const chip = s.card.byClass('gs-chip')[0];
  assert.equal(s.card.byClass('gs-count')[0].textContent, '1 / 3');
  assert.equal(chip.textContent, 'Codex CLI'); assert.equal(chip.disabled, false);
});

t('no supported agent installed: install links instead of chips', () => {
  const s = load(); s.ctx.detectedAgents = [{ ...codex, installed: false }]; s.ctx.fennecPreparationStage = 'agents_installed'; s.ctx.renderPreparation({ stage: 'agents_installed', session_service_ready: 'true' }); s.prefs({});
  s.ctx.renderAgentDiscovery('loaded');
  assert.equal(s.card.byClass('gs-chip').length, 0);
  assert.match(s.card.textContent, /gs_install_an_agent/);
  s.card.byClass('gs-link')[0].click();
  assert.match(s.sent[0], /^update-open-url:.*github\.com\/openai\/codex/);
});

function step3() {
  const s = load(); s.ctx.detectedAgents = [codex, claude]; s.ctx.fennecPreparationStage = 'agents_installed'; s.ctx.renderPreparation({ stage: 'agents_installed', session_service_ready: 'true' });
  s.ctx.takeoverAgents.add('codex'); s.ctx.activeTakeoverAgents.add('codex'); s.prefs({});
  return s;
}

t('step 3 opens the agent in the terminal and checks the terminal once, not on every render', () => {
  const s = step3(); s.ctx.matchMedia = () => ({ matches: true });
  assert.equal(s.card.byClass('gs-count')[0].textContent, '2 / 3');
  assert.match(s.card.byClass('gs-open-terminal')[0].textContent, /gs_open_terminal/);
  assert.match(s.card.textContent, /gs_checking_terminal/);
  s.render(); s.render();
  assert.deepEqual(s.sent.filter(a => a.startsWith('terminal-')), ['terminal-coverage']);
  s.card.byClass('gs-open-terminal')[0].click(); s.timers.at(-1)();
  assert.equal(s.sent.at(-1), 'get-started-terminal:codex');
});

t('Open in Terminal carries one attempt ID on submit, the native action and the opened receipt', () => {
  const s = step3(); s.ctx.matchMedia = () => ({ matches: true });
  const attempt = '3f2b8c1e-5a7d-4e9f-8b1c-2d3e4f5a6b7c'; const events = [];
  s.ctx.crypto = { randomUUID: () => attempt.toUpperCase() };
  s.ctx.emitTelemetryEvent = (event, fields) => events.push({ event, ...fields });
  s.card.byClass('gs-open-terminal')[0].click(); s.timers.at(-1)();
  assert.equal(s.sent.at(-1), 'get-started-terminal:codex:' + attempt);
  s.ctx.renderGetStartedTerminal({ agent: 'codex', status: 'opened', attempt });
  assert.deepEqual(events.map(e => [e.step, e.action, e.run_id]), [['first_cloud_session', 'submit', attempt], ['first_cloud_session', 'success', attempt]]);
  const f = step3(); f.ctx.matchMedia = () => ({ matches: true }); const failed = [];
  f.ctx.crypto = { randomUUID: () => attempt }; f.ctx.emitTelemetryEvent = (event, fields) => failed.push(fields);
  f.card.byClass('gs-open-terminal')[0].click(); f.timers.at(-1)();
  f.ctx.renderGetStartedTerminal({ agent: 'codex', status: 'denied', attempt });
  assert.deepEqual(failed.map(e => [e.action, e.run_id, e.error]), [['submit', attempt, undefined], ['failed', attempt, 'refused']]);
});

t('covered terminal shows nothing more', () => {
  const s = step3(); s.ctx.renderTerminalCoverage({ agents: { codex: { coverage: 'covered_by_function' } } });
  assert.equal(s.card.byClass('gs-problem').length, 0); assert.equal(s.card.byClass('gs-fix').length, 0);
});

t('uncovered terminal offers Fix and the line to add', () => {
  const s = step3(); s.ctx.renderTerminalCoverage({ agents: { codex: { coverage: 'not_covered' } }, snippet: "[ -r '/h/i.sh' ] && . '/h/i.sh'" });
  assert.match(s.card.byClass('gs-problem')[0].textContent, /^codex .*gs_still_runs_on_mac/);
  s.card.byClass('gs-fix')[0].click(); assert.equal(s.sent.at(-1), 'terminal-fix');
  assert.equal(s.card.byClass('gs-fix')[0].disabled, true);
  assert.ok(s.card.byClass('gs-code').some(c => c.textContent.includes('/h/i.sh')));
});

t("the user's alias is explained, never offered a Fix", () => {
  const s = step3(); s.ctx.renderTerminalCoverage({ agents: { codex: { coverage: 'shadowed_by_alias' } } });
  assert.match(s.card.byClass('gs-problem')[0].textContent, /gs_is_your_alias/);
  assert.equal(s.card.byClass('gs-fix').length, 0);
});

t('a session on the cloud computer finishes the card, which then leaves', () => {
  const s = step3(); s.ctx.lastSessionTerminals = [{ state: 'live', labels: { 'fennec.agent': 'codex' } }]; s.render();
  assert.equal(s.card.byClass('gs-count')[0].textContent, '3 / 3');
  assert.match(s.card.byClass('gs-finished')[0].textContent, /gs_detach_hint/);
  assert.equal(s.card.hidden, false);
  assert.equal(s.sent.at(-1), 'settings:{"get_started_done":true}', 'completion must be saved before the display timer');
  s.timers[0]();
  assert.equal(s.sent.at(-1), 'settings:{"get_started_done":true}');
  assert.equal(s.card.hidden, true);
});

t('a finished card stays complete when cloud selection temporarily disappears', () => {
  const s = load(); s.ctx.detectedAgents = [codex]; s.ctx.fennecPreparationStage = 'agents_installed'; s.ctx.renderPreparation({ stage: 'agents_installed', session_service_ready: 'true' });
  s.ctx.takeoverAgents.add('codex'); s.prefs({ get_started_done: true }); assert.equal(s.card.hidden, true);
  s.ctx.takeoverAgents.clear(); s.render();
  assert.ok(!s.sent.includes('settings:{"get_started_done":false}')); assert.equal(s.card.hidden, true);
  s.prefs({}); s.ctx.fennecPreparationStage = 'offline'; s.render(); assert.equal(s.card.hidden, true);
});

t('hiding is saved and kept', () => {
  const s = load(); s.ctx.detectedAgents = [codex]; s.prefs({});
  s.card.byClass('gs-close')[0].click();
  assert.equal(s.sent.at(-1), 'settings:{"get_started_hidden":true}'); assert.equal(s.card.hidden, true);
  s.prefs({ get_started_hidden: true }); s.render(); assert.equal(s.card.hidden, true);
});

t('an unchanged card is not rebuilt when the panel re-renders (no flashing)', () => {
  const s = step3(); s.ctx.renderTerminalCoverage({ agents: { codex: { coverage: 'covered_by_function' } } });
  const before = s.card.children[0];
  for (let i = 0; i < 5; i++) s.ctx.renderHerdrSessions([]);
  assert.equal(s.card.children[0], before, 'the card was rebuilt with nothing changed');
  s.ctx.lastSessionTerminals = [{ state: 'live', labels: { 'fennec.agent': 'codex' } }]; s.ctx.renderHerdrSessions([]);
  assert.notEqual(s.card.children[0], before, 'a change was not shown');
});

t('the close button uses the shared close button style', () => {
  const s = load(); s.ctx.detectedAgents = [codex]; s.prefs({});
  const close = s.card.byClass('gs-close')[0];
  assert.ok(close.className.split(' ').includes('ios-app-close') && close.className.split(' ').includes('icon'));
});

t('a moment without the session, the active agent or the cloud does not drop a step or rebuild', () => {
  const s = step3(); s.ctx.lastSessionTerminals = [{ state: 'live', labels: { 'fennec.agent': 'codex' } }]; s.render();
  const before = s.card.children[0];
  s.ctx.lastSessionTerminals = []; s.ctx.renderHerdrSessions([]);
  s.ctx.activeTakeoverAgents.clear(); s.ctx.renderTakeover();
  s.ctx.fennecPreparationStage = 'checking'; s.ctx.renderPreparation();
  assert.equal(s.card.byClass('gs-count')[0].textContent, '3 / 3');
  assert.equal(s.card.children[0], before, 'the card was rebuilt for a moment of missing state');
  s.timers[0]();
  assert.equal(s.sent.at(-1), 'settings:{"get_started_done":true}', 'finishing was cancelled');
});

t('completion is retained beyond the transient-state hold interval', () => {
  const s = step3(); s.ctx.lastSessionTerminals = [{ state: 'live', labels: { 'fennec.agent': 'codex' } }]; s.render();
  s.ctx.lastSessionTerminals = []; s.render();
  s.clock.now += 16_000; s.render();
  assert.equal(s.card.byClass('gs-count')[0].textContent, '3 / 3');
  assert.equal(s.sent.at(-1), 'settings:{"get_started_done":true}');
});

t('removing the agent from the cloud computer undoes step 2 at once', () => {
  const s = step3(); s.ctx.takeoverAgents.clear(); s.ctx.activeTakeoverAgents.clear(); s.ctx.takeoverAgents.add('claude'); s.render();
  assert.equal(s.card.byClass('gs-count')[0].textContent, '1 / 3');
});

t('a newer terminal check with the same result does not rebuild', () => {
  const s = step3(); s.ctx.renderTerminalCoverage({ checked_at: 1, agents: { codex: { coverage: 'not_covered' } } });
  const before = s.card.children[0];
  s.ctx.renderTerminalCoverage({ checked_at: 2, agents: { codex: { coverage: 'not_covered' } } });
  assert.equal(s.card.children[0], before);
});

t('preferences read before a save do not bring a hidden or finished card back', () => {
  const s = load(); s.ctx.detectedAgents = [codex]; s.prefs({});
  s.card.byClass('gs-close')[0].click(); s.prefs({}); assert.equal(s.card.hidden, true);
  s.prefs({ get_started_hidden: true }); s.prefs({}); assert.equal(s.card.hidden, true, 'a late snapshot cannot undo a confirmed hide');
});

t('the setup checklist contains no iPhone action', () => {
  const s = load(); s.ctx.detectedAgents = [codex]; s.prefs({});
  assert.equal(s.card.hidden, false);
  assert.equal(s.card.byClass('gs-phone').length, 0);
});

t('a cloud computer prepared before shows the agents at once while it is checked again', () => {
  const s = load(); s.ctx.detectedAgents = [codex]; s.prefs({});
  s.ctx.renderPreparation({ stage: 'connecting', prepared_before: 'true', session_service_ready: 'true' });
  assert.equal(s.card.byClass('gs-count')[0].textContent, '1 / 3');
  assert.equal(s.card.byClass('gs-chip').length, 1);
  s.ctx.fennecPreparationStage = 'failed'; s.ctx.renderPreparation({ stage: 'failed', prepared_before: 'true' });
  s.clock.now += 16_000; s.render();
  assert.equal(s.card.byClass('gs-count')[0].textContent, '0 / 3', 'a failed check must still undo step 1');
});

t('enabling an agent starts a preparation pass that opens with allocating; a ready step 1 does not flash back to creating', () => {
  const s = load(); s.ctx.detectedAgents = [codex]; s.prefs({});
  const ready = { stage: 'agents_installed', status: 'agents_installed', runtime_id: 'A', session_service_ready: 'true' };
  s.ctx.fennecPreparationStage = ready.stage; s.ctx.renderPreparation(ready);
  assert.equal(s.card.byClass('gs-count')[0].textContent, '1 / 3');
  // Reconcile restarts preparation: runtime_progress allocating (the same runtime id, session service still up), then connecting.
  for (const stage of ['allocating', 'connecting', 'installing_session_service']) {
    s.ctx.fennecPreparationStage = stage; s.ctx.renderPreparation({ stage, runtime_id: 'A', session_service_ready: 'true' });
    assert.equal(s.card.byClass('gs-count')[0].textContent, '1 / 3', stage);
    assert.equal(s.card.textContent.includes('[[i18n:ui.allocating_cloud_computer]]'), false, stage + ' showed the creating note');
    assert.equal(s.card.byClass('gs-setup-progress').length, 0, stage + ' showed the setup progress bar');
  }
  // Real changes still undo it: a failure at once, another computer at once, and an allocating that never ends.
  s.ctx.fennecPreparationStage = 'failed'; s.ctx.renderPreparation({ stage: 'failed', status: 'runtime_preparation_failed', runtime_id: 'A', session_service_ready: 'true' });
  assert.equal(s.card.byClass('gs-count')[0].textContent, '0 / 3');
  s.ctx.fennecPreparationStage = 'agents_installed'; s.ctx.renderPreparation(ready);
  s.ctx.fennecPreparationStage = 'allocating'; s.ctx.renderPreparation({ stage: 'allocating', runtime_id: 'B', session_service_ready: 'true' });
  assert.equal(s.card.byClass('gs-count')[0].textContent, '0 / 3', 'a different computer is not done');
  s.ctx.fennecPreparationStage = 'agents_installed'; s.ctx.renderPreparation({ ...ready, runtime_id: 'B' });
  s.ctx.fennecPreparationStage = 'allocating'; s.ctx.renderPreparation({ stage: 'allocating', runtime_id: 'B', session_service_ready: 'true' });
  assert.equal(s.card.byClass('gs-count')[0].textContent, '1 / 3');
  s.clock.now += 16_000; s.render();
  assert.equal(s.card.byClass('gs-count')[0].textContent, '0 / 3', 'allocating that lasts is a real setup');
});

t('a cloud computer still being created is not ready even if one was prepared before', () => {
  const s = load(); const picked = [];
  s.ctx.toggleAgentRunInCloud = (agent, options) => { picked.push([agent.id, options.confirm]); };
  s.ctx.detectedAgents = [codex]; s.prefs({});
  s.ctx.renderPreparation({ stage: 'connecting', prepared_before: 'true', session_service_ready: 'true' });
  assert.equal(s.card.byClass('gs-count')[0].textContent, '1 / 3');
  s.ctx.fennecPreparationStage = 'starting'; s.ctx.renderPreparation({ stage: 'starting', status: 'creating', prepared_before: 'true' });
  assert.equal(s.card.byClass('gs-count')[0].textContent, '0 / 3', 'Runta still creating the computer must undo step 1 at once');
  // Chips remain visible during setup, but clicking only queues until setup completes.
  const chips = s.card.byClass('gs-chip');
  assert.equal(chips.length, 1);
  chips[0].click();
  assert.deepEqual(picked, [], 'picking while starting must not start the agent immediately');
  s.ctx.fennecPreparationStage = 'agents_installed'; s.ctx.renderPreparation({ stage: 'agents_installed', prepared_before: 'true', session_service_ready: 'true' });
  assert.equal(s.card.byClass('gs-count')[0].textContent, '1 / 3');
  assert.deepEqual(picked, [['codex', true]]);
});

t('step 2 agent chips use the shared agent-icon class for dark-theme adaptation', () => {
  const s = load();
  const opencode = { id: 'opencode', name: 'OpenCode', icon: 'opencode.svg', installed: true, cloudSupported: true };
  s.ctx.detectedAgents = [
    { ...codex, icon: 'codex-color.svg' },
    claude,
    { id: 'agy', name: 'Antigravity', icon: 'agy.svg', installed: true, cloudSupported: true },
    pi,
    opencode,
  ];
  s.ctx.fennecPreparationStage = 'agents_installed'; s.ctx.renderPreparation({ stage: 'agents_installed', session_service_ready: 'true' });
  s.prefs({});
  const icons = s.card.byClass('gs-chip').map(chip => chip.all(c => c.tagName === 'img')[0]);
  assert.deepEqual(icons.map(i => i.className), ['agent-icon', 'agent-icon', 'agent-icon']);
  assert.deepEqual(icons.map(i => i.src), ['icons/codex-color.svg', 'icons/claude.svg', 'icons/agy.svg']);
});

t('without Codex, Claude Code or Antigravity, step 2 offers the other installed agents', () => {
  const s = load(); const opencode = { id: 'opencode', name: 'OpenCode', icon: 'opencode.svg', installed: true, cloudSupported: true };
  s.ctx.detectedAgents = [pi, opencode]; s.ctx.renderPreparation({ stage: 'agents_installed', session_service_ready: 'true' }); s.prefs({});
  assert.deepEqual(s.card.byClass('gs-chip').map(c => c.textContent), ['Pi', 'OpenCode']);
});

t('step 1 shows calm setup copy for migrating_credentials and configuring_routes', () => {
  const s = load(); s.ctx.detectedAgents = [codex]; s.prefs({});
  s.ctx.fennecPreparationStage = 'migrating_credentials'; s.ctx.renderPreparation({ stage: 'migrating_credentials' });
  assert.match(s.card.byClass('gs-note')[0].textContent, /ui\.migrating_model_credentials/);
  s.ctx.fennecPreparationStage = 'configuring_routes'; s.ctx.renderPreparation({ stage: 'configuring_routes' });
  assert.match(s.card.byClass('gs-note')[0].textContent, /ui\.finishing_cloud_computer_setup/);
  assert.doesNotMatch(s.card.byClass('gs-note')[0].textContent, /ui\.configuring_agent_models/);
});
