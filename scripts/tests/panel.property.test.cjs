// Properties of the menu bar panel (native/macos/UI/panel.js) over generated
// billing payloads, session titles, account menu geometry and key sequences.
const test = require('node:test');
const assert = require('node:assert/strict');
const { loadPanel } = require('./lib/dom.cjs');
const { property } = require('./lib/proptest.cjs');

const CURSOR = { id: 'cursor', name: 'Cursor', icon: 'cursor.svg', installed: true, cloudSupported: true };

function signedIn() {
  const s = loadPanel();
  s.window.renderAuthorized();
  s.window.renderAgents([CURSOR]);
  return s;
}

// accountMenu has the host report Cursor signed in where it runs and returns
// the menu button and menu of its account row.
function accountMenu(s, location) {
  const agents = location === 'cloud' ? ['cursor'] : [];
  s.window.renderTakeover({ selectionKnown: true, agents, activeAgents: agents });
  s.window.renderNativeAccount({ agent: 'cursor', location, status: 'signed_in', accounts: [{ email: 'alex@example.com', provider: 'cursor', subscription: 'Ultra' }] });
  const row = s.document.querySelector('#detail-cursor .native-account-row');
  return { button: row.querySelector('.native-account-menu-button'), menu: row.querySelector('.native-account-menu-list') };
}

// The footer shows exactly for a sign-in, web-only, offline, missing-data or
// error problem.
test('property: the billing footer depends on real problems and never on staleness', () => {
  const s = loadPanel();
  const content = s.document.querySelector('#billing-content');
  property(150, r => {
    let missing = false;
    const field = (present, absent) => { if (r.int(4)) return r.pick(present); missing = true; return r.pick(absent); };
    const money = () => field([r.int(100000), -r.int(500)], [null, undefined, NaN, '12', Infinity]);
    const amount = () => field([String(r.int(64)), r.int(64), '4 vCPU'], ['', null, undefined]);
    const payload = {
      balance: money(), spend: money(), cpu: amount(), memory: amount(), disk: amount(), currency: r.pick(['USD', 'EUR', undefined]),
      reauth_required: r.int(5) === 0, web_only: r.int(6) === 0, offline: r.int(5) === 0, error: r.pick(['', '', undefined, 'Billing unavailable']),
    };
    const loading = r.int(4) === 0;
    const expected = !loading && Boolean(payload.reauth_required || payload.web_only || payload.offline || missing || payload.error);
    const shown = [false, true].map(stale => {
      s.window.renderBilling({ ...payload, stale });
      if (loading) s.window.renderBillingLoading();
      return content.querySelector('.billing-footer')?.textContent ?? null;
    });
    assert.equal(shown[0] !== null, expected, `payload ${JSON.stringify(payload)} loading ${loading}`);
    assert.equal(shown[1], shown[0], `staleness changed the footer for ${JSON.stringify(payload)}`);
  });
});

// A Codex session reads as the same title without the frame, while other
// agents' titles keep their first character.
test('property: Codex spinner frames never prefix session titles', () => {
  const s = loadPanel();
  const frames = [...'⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏'];
  const titleOf = terminal => { s.window.renderHerdrSessions([terminal]); return s.document.querySelector('#runtime-list .session-title').textContent; };
  property(400, r => {
    let rest = r.text(30);
    if (frames.includes([...rest.trimStart()][0])) rest = 'x' + rest;
    const sessionID = r.pick([undefined, 'drum-shadow', 'a'.repeat(32)]);
    if (sessionID && r.bool()) rest += ' | ' + sessionID;
    const frame = r.pick(frames);
    const base = { address: 't' + r.int(9), state: 'live', status: 'working' };
    const labels = sessionID ? { 'fennec.session': sessionID } : {};
    const codex = r.bool() ? { ...base, labels: { ...labels, 'fennec.agent': 'codex' } } : { ...base, agent: 'codex', labels };
    const title = frame + r.pick([' ', '  ', '\t']) + rest;
    assert.equal(titleOf({ ...codex, title }), titleOf({ ...codex, title: rest }), `codex title ${JSON.stringify(title)}`);
    const other = { ...base, agent: r.pick(['claude', 'pi', 'cursor']), labels, title: frame + ' ' + rest.trim() };
    if (rest.trim()) assert.ok(titleOf(other).startsWith(frame), `${other.agent} title lost its first character: ${JSON.stringify(other.title)}`);
  });
});

// The open menu stays inside the panel, overlaps its button's column, and
// sits below or above the button without covering it whenever there is room.
test('property: the agent account menu opens inside the viewport beside its button', () => {
  const s = signedIn();
  property(120, r => {
    const { button, menu } = accountMenu(s, r.pick(['local', 'cloud']));
    const W = 360, H = 560;
    const bw = 20 + r.int(20), bh = 20 + r.int(12);
    const anchor = { left: 8 + r.int(W - 16 - bw), top: r.int(H - bh), width: bw, height: bh };
    const box = { left: 0, top: 0, width: 80 + r.int(160), height: 40 + r.int(200) };
    button.rect = anchor; menu.rect = box;
    button.onclick({ stopPropagation() {} });
    assert.equal(menu.hidden, false);
    const left = parseFloat(menu.style.left), top = parseFloat(menu.style.top);
    const where = `button ${JSON.stringify(anchor)} menu ${box.width}x${box.height} at ${menu.style.left},${menu.style.top}`;
    assert.ok(Number.isFinite(left) && Number.isFinite(top), 'menu not placed: ' + where);
    assert.ok(left >= 8 && left + box.width <= W - 8, 'menu leaves the panel horizontally: ' + where);
    assert.ok(top >= 4 && top + box.height <= H - 4, 'menu leaves the panel vertically: ' + where);
    assert.ok(left < anchor.left + anchor.width && left + box.width > anchor.left, 'menu is not beside its button: ' + where);
    const below = anchor.top + anchor.height + box.height + 8 <= H, above = anchor.top - box.height - 4 >= 8;
    if (below) assert.ok(top >= anchor.top + anchor.height, 'menu covers its button: ' + where);
    else if (above) assert.ok(top + box.height <= anchor.top, 'menu covers its button: ' + where);
    s.dispatch('keydown', { key: 'Escape' });
  });
});

// An open account menu or the user menu closes first; the panel closes only
// when nothing is open and no dialog or IME composition owns the key.
test('property: Escape closes the innermost open layer and otherwise the panel', () => {
  const s = signedIn();
  const userMenu = s.document.querySelector('#user-menu');
  property(150, r => {
    const { button, menu } = accountMenu(s, 'local');
    button.rect = { left: 300, top: 140, width: 24, height: 28 }; menu.rect = { left: 0, top: 0, width: 120, height: 66 };
    const layer = r.pick(['account', 'user', 'none', 'none']);
    if (layer === 'account') button.onclick({ stopPropagation() {} });
    userMenu.hidden = layer !== 'user';
    let dialog = null;
    if (r.int(4) === 0) { dialog = s.document.createElement('dialog'); dialog.open = true; s.body.append(dialog); }
    const composing = r.int(5) === 0;
    s.sent.length = 0;
    s.dispatch('keydown', { key: 'Escape', isComposing: composing });
    const closes = s.sent.filter(m => m === 'close-panel').length;
    const state = `layer ${layer} dialog ${!!dialog} composing ${composing}`;
    if (layer === 'account') assert.equal(menu.hidden, true, 'account menu stayed open: ' + state);
    if (layer === 'user') assert.equal(userMenu.hidden, true, 'user menu stayed open: ' + state);
    assert.equal(closes, layer === 'none' && !dialog && !composing ? 1 : 0, 'close-panel count wrong: ' + state);
    dialog?.remove();
  });
});

// A plain key press shows focus rings, a pointer press hides them, and
// modified or composing keys change nothing.
test('property: keyboard focus mode follows the last plain key or pointer press', () => {
  const s = loadPanel();
  property(150, r => {
    let expected = s.document.documentElement.dataset.keyboard === 'true';
    for (let i = 0; i < 1 + r.int(12); i++) {
      if (r.int(3) === 0) { s.dispatch('pointerdown'); expected = false; }
      else {
        const init = { key: r.pick(['Tab', 'ArrowDown', 'a', 'Enter', ' ']), metaKey: r.int(5) === 0, ctrlKey: r.int(6) === 0, altKey: r.int(6) === 0, isComposing: r.int(6) === 0 };
        s.dispatch('keydown', init);
        if (!init.metaKey && !init.ctrlKey && !init.altKey && !init.isComposing) expected = true;
      }
      assert.equal(s.document.documentElement.dataset.keyboard === 'true', expected, `after event ${i}`);
    }
  });
});

// Closing the dialog returns focus to its opener, which keeps it only when a
// key press, not a pointer press, was the last input before the dialog opened.
test('property: a pointer-opened ChatGPT dialog leaves no focus ring on close', () => {
  const s = signedIn();
  const frames = [];
  s.context.requestAnimationFrame = fn => frames.push(fn);
  const history = [];
  let last = 'key';
  const press = (r, label) => {
    const pointer = r.bool();
    s.dispatch(pointer ? 'pointerdown' : 'keydown', pointer ? {} : { key: r.pick(['Tab', 'ArrowDown', 'a', 'Enter', ' ']) });
    last = pointer ? 'pointer' : 'key';
    history.push(label + last);
  };
  property(100, r => {
    history.length = 0;
    const { button, menu } = accountMenu(s, 'local');
    button.onclick({ stopPropagation() {} });
    for (let i = 0; i < r.int(6); i++) press(r, '');
    const opened = last;
    const signOut = menu.querySelectorAll('.native-account-menu-item').find(item => item.textContent === '[[i18n:ui.sign_out]]');
    const opener = r.int(5) ? signOut : s.body;
    opener.focus();
    signOut.onclick({ stopPropagation() {} });
    const dialog = s.document.querySelector('#codex-desktop-dialog');
    for (let i = 0; i < r.int(4); i++) press(r, 'open ');
    dialog.querySelector(r.bool() ? '.confirmation-dialog-cancel' : '.confirmation-dialog-confirm').onclick();
    for (const frame of frames.splice(0)) frame();
    const state = `last before open ${opened} history ${history} opener ${opener === s.body ? 'body' : 'menu item'}`;
    assert.equal(dialog.open, false, 'dialog stayed open: ' + state);
    assert.equal(s.document.activeElement === opener, opened === 'key' || opener === s.body, 'focus after close wrong: ' + state);
  });
});

test('per-agent Run in cloud toggle stays disabled until cloud setup completes', () => {
  const s = signedIn();
  s.window.renderTakeover({ selectionKnown: true, agents: [], activeAgents: [] });
  s.window.renderPreparation({ stage: 'connecting', status: '', session_service_ready: 'false' });
  assert.equal(s.document.querySelector('#detail-cursor .switch').disabled, true);
  s.window.renderPreparation({ stage: 'agents_installed', status: 'ready', session_service_ready: 'true' });
  assert.equal(s.document.querySelector('#detail-cursor .switch').disabled, false);
  // Enabling an agent starts a pass that opens with allocating; the switch stays usable for a ready computer.
  s.window.renderPreparation({ stage: 'allocating', status: '', runtime_id: 'A', session_service_ready: 'true' });
  assert.equal(s.document.querySelector('#detail-cursor .switch').disabled, false);
  s.window.renderPreparation({ stage: 'starting', status: 'stopped', runtime_id: 'A', session_service_ready: 'true' });
  assert.equal(s.document.querySelector('#detail-cursor .switch').disabled, true);
  s.window.renderPreparation({ stage: 'agents_installed', status: 'ready', session_service_ready: 'true' });
  // Routes needing attention are fixed per agent, so the toggle stays usable.
  s.window.renderPreparation({ stage: 'agents_installed', status: 'agents_need_attention', session_service_ready: 'true' });
  assert.equal(s.document.querySelector('#detail-cursor .switch').disabled, false);
});
