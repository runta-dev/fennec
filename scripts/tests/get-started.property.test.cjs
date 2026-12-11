// Properties of the Get started card (native/macos/UI/get-started.js) over
// generated panel state sequences.
const test = require('node:test');
const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');
const { El } = require('./lib/dom.cjs');
const { property } = require('./lib/proptest.cjs');

const script = new vm.Script(fs.readFileSync('native/macos/UI/get-started.js', 'utf8'), { filename: 'get-started.js' });

const AGENTS = [
  { id: 'codex', name: 'Codex CLI', icon: 'codex.svg', installed: true, cloudSupported: true },
  { id: 'claude', name: 'Claude Code', icon: 'claude.svg', installed: true, cloudSupported: true },
  { id: 'pi', name: 'Pi', icon: 'pi.svg', installed: true, cloudSupported: true },
  { id: 'cursor', name: 'Cursor', icon: 'cursor.svg', installed: true, cloudSupported: true },
];
const PROBLEM_STAGES = ['failed', 'offline', 'disabled', 'credentials_required', 'unreachable'];
const CHECKING_STAGES = ['', 'connecting', 'checking', 'installing', 'syncing'];
const ALL_STAGES = ['agents_installed', 'allocating', 'starting', ...PROBLEM_STAGES, ...CHECKING_STAGES];

// The card in a signed-in panel listing some of AGENTS, with the panel's
// render functions as the hooks get-started.js wraps.
function load(r) {
  const agents = new El('section'); const list = new El('div'); agents.append(list);
  const sent = []; const clock = { now: 1_000_000 };
  const detected = AGENTS.filter(() => r.int(4));
  const ctx = {
    Date: { now: () => clock.now },
    translate: text => text,
    document: { createElement: tag => new El(tag), querySelector: sel => ({ '#agents': agents, '#agent-list': list }[sel] || null) },
    send: action => sent.push(action),
    setTimeout: () => 1, clearTimeout() {},
    authorized: true, detectedAgents: detected.length ? detected : [AGENTS[0]], takeoverAgents: new Set(), activeTakeoverAgents: new Set(),
    takeoverChanging: false, takeoverSelectionKnown: true, routeResults: new Map(), lastSessionTerminals: [],
    fennecPreparationStage: '',
  };
  ctx.window = ctx;
  for (const name of ['renderAgents', 'renderTakeover', 'renderHerdrSessions', 'renderPreparation', 'renderRouteResults', 'renderAuthorized', 'renderSignedOut', 'renderPreferences']) ctx[name] = () => {};
  vm.createContext(ctx);
  script.runInContext(ctx);
  ctx.renderPreferences({});
  const card = agents.querySelector('#get-started');
  return {
    ctx, card, sent, clock,
    count: () => card.querySelector('.gs-count').textContent,
    stepDone: n => card.querySelectorAll('.gs-step')[n - 1].classList.contains('done'),
    prepare: (stage, ready, preparedBefore = false) => {
      ctx.fennecPreparationStage = stage;
      ctx.renderPreparation({ stage, session_service_ready: ready, prepared_before: String(preparedBefore) });
    },
  };
}

// Step 1 stays undone and every agent chip disabled at stage starting, whatever came before.
test('property: Get started never shows the cloud computer ready while Runta is starting it', () => {
  property(60, r => {
    const s = load(r);
    for (let i = 0; i < 1 + r.int(12); i++) {
      const stage = r.int(3) ? r.pick(ALL_STAGES) : 'starting';
      s.clock.now += r.pick([0, 500, 4000, 14_000, 16_000]);
      if (r.int(4) === 0) {
        const agent = r.pick(s.ctx.detectedAgents).id;
        s.ctx.takeoverAgents.add(agent); s.ctx.activeTakeoverAgents.add(agent);
      }
      s.prepare(stage, r.bool());
      if (stage !== 'starting') continue;
      assert.equal(s.card.hidden, false);
      assert.equal(s.stepDone(1), false, `step 1 done at stage starting (event ${i})`);
    }
  });
});

test('property: cloud readiness requires current session service evidence, never a saved checkpoint', () => {
  property(60, r => {
    const s = load(r);
    // A pass opens with allocating, so it only keeps a tick step 1 earned in the last 15 s.
    let lastDone = -Infinity;
    for (let i = 0; i < 1 + r.int(10); i++) {
      s.clock.now += r.pick([0, 2000, 16_000, 40_000]);
      const ready = r.bool();
      const stage = r.pick(ALL_STAGES);
      s.prepare(stage, ready, r.bool());
      const current = ready && !['allocating', 'starting', ...PROBLEM_STAGES].includes(stage);
      const kept = ready && stage === 'allocating' && s.clock.now - lastDone < 15_000;
      if (current) lastDone = s.clock.now; else if (!kept) lastDone = -Infinity;
      assert.equal(s.stepDone(1), current || kept, `stage ${stage}, session_service_ready ${ready}`);
    }
  });
});

// Exactly when one is live, including a session that was already running when the agent was picked.
test('property: any live session of a selected agent completes the last Get started step', () => {
  property(80, r => {
    const s = load(r);
    const ids = s.ctx.detectedAgents.map(a => a.id);
    const selected = r.subset(ids);
    if (!selected.length) selected.push(r.pick(ids));
    const sessions = Array.from({ length: r.int(5) }, () => ({ agent: r.pick([...AGENTS.map(a => a.id), 'gemini']), state: r.pick(['live', 'live', 'finished', 'exited']) }));
    const terminals = sessions.map(({ agent, state }, i) => (r.bool()
      ? { id: 'term-' + i, state, labels: { 'fennec.agent': agent, 'fennec.session': 'session-' + i } }
      : { id: 'term-' + i, state, agent }));
    s.ctx.lastSessionTerminals = terminals;
    s.prepare('agents_installed', true);
    for (const id of selected) { s.ctx.takeoverAgents.add(id); s.ctx.activeTakeoverAgents.add(id); }
    for (let i = 0; i < 1 + r.int(3); i++) s.ctx.renderHerdrSessions(terminals);
    const expected = sessions.some(({ agent, state }) => state === 'live' && selected.includes(agent));
    const finished = s.sent.includes('settings:{"get_started_done":true}');
    assert.equal(finished, expected, `selected ${JSON.stringify(selected)} terminals ${JSON.stringify(terminals)}`);
    if (expected) assert.equal(s.count(), '3 / 3');
  });
});

// A rebuild reloads the agent icons and makes the card flash.
test('property: re-rendering Get started with unchanged state never rebuilds the card', () => {
  property(80, r => {
    const s = load(r);
    const ids = s.ctx.detectedAgents.map(a => a.id);
    s.ctx.fennecPreparationStage = r.pick(ALL_STAGES);
    for (const id of r.subset(ids)) { s.ctx.takeoverAgents.add(id); if (r.int(3)) s.ctx.activeTakeoverAgents.add(id); }
    for (const id of r.subset(ids)) s.ctx.routeResults.set(id, { status: r.pick(['configured', 'credentials_required', 'model_selection_required', 'model_unavailable']) });
    s.ctx.takeoverChanging = r.int(4) === 0;
    s.prepare(s.ctx.fennecPreparationStage, r.bool());
    if (r.bool()) s.ctx.renderTerminalCoverage({ checked_at: r.int(100), agents: Object.fromEntries(ids.map(id => [id, { coverage: r.pick(['covered_by_function', 'not_covered', 'shadowed_by_alias']) }])) });
    const shown = s.card.firstChild;
    for (let i = 0; i < 1 + r.int(6); i++) {
      const again = r.pick(['renderAgents', 'renderTakeover', 'renderHerdrSessions', 'renderRouteResults']);
      s.ctx[again](again === 'renderHerdrSessions' ? [] : s.ctx.detectedAgents);
      assert.equal(s.card.firstChild, shown, `the card was rebuilt by ${again} with nothing changed (repeat ${i})`);
    }
  });
});

// Once its condition has stayed false for the whole hold, the step undoes itself.
test('property: an enabled agent survives short refresh gaps only while the cloud stays ready', () => {
  const HOLD = 15_000;
  property(60, r => {
    const s = load(r);
    const agent = r.pick(s.ctx.detectedAgents).id;
    s.ctx.takeoverAgents.add(agent); s.ctx.activeTakeoverAgents.add(agent);
    s.prepare('agents_installed', true);
    assert.equal(s.count(), '2 / 3');
    let gap = 0;
    for (let i = 0; i < 1 + r.int(8); i++) {
      const step = r.int(HOLD - 1000);
      if (gap + step >= HOLD) break;
      gap += step; s.clock.now += step;
      s.ctx.fennecPreparationStage = r.pick(CHECKING_STAGES);
      if (r.bool()) s.ctx.activeTakeoverAgents.delete(agent);
      s.prepare(s.ctx.fennecPreparationStage, true);
      assert.equal(s.count(), '2 / 3', `a step undid itself ${gap} ms into a gap (event ${i})`);
    }
    s.clock.now += HOLD;
    s.ctx.activeTakeoverAgents.delete(agent);
    s.ctx.renderAgents(s.ctx.detectedAgents);
    assert.equal(s.count(), '1 / 3', 'agent step outlived the hold');
    s.prepare('checking', false, true);
    assert.equal(s.count(), '0 / 3', 'saved readiness outlived current evidence');
  });
});
