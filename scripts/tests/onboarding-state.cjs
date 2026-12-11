const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
const source = fs.readFileSync('native/macos/UI/onboarding.js', 'utf8');

function makeNode(tag = 'div') {
  const classes = new Set();
  return {
    tag,
    hidden: false,
    disabled: false,
    textContent: '',
    innerHTML: '',
    title: '',
    style: {},
    children: [],
    listeners: {},
    classList: {
      add(c) { classes.add(c); },
      remove(c) { classes.delete(c); },
      toggle(c, on) { if (on) classes.add(c); else classes.delete(c); },
      contains(c) { return classes.has(c); }
    },
    append(...nodes) { this.children.push(...nodes); },
    addEventListener(k, fn) { this.listeners[k] = fn; }
  };
}

const nodes = {
  '#onboarding-signin': makeNode('div'),
  '#onboarding-setup': makeNode('div'),
  '#onboarding-logo-hit': makeNode('div'),
  '#onboarding-env-badge': makeNode('button'),
  '#onboarding-tagline': makeNode('p'),
  '#onboarding-login-btn': makeNode('button'),
  '#onboarding-login-hint': makeNode('p'),
  '#onboarding-login-cancel': makeNode('button'),
  '#onboarding-admission': makeNode('div'),
  '#onboarding-admission-title': makeNode('p'),
  '#onboarding-admission-body': makeNode('p'),
  '#onboarding-year-btn': makeNode('button'),
  '#onboarding-year-label': makeNode('span'),
  '#onboarding-story-title': makeNode('strong'),
  '#onboarding-peek-stage': makeNode('div'),
  '#onboarding-bar-fill': makeNode('div'),
  '#onboarding-stage-text': makeNode('span'),
  '#onboarding-action-btn': makeNode('button')
};
let stageEl = null;
const bodyEl = makeNode('body');
const sent = [];

let agentsTabOpened = 0;
let yearOpened = 0;
const context = vm.createContext({
  window: {
    openAgentsTab() { agentsTabOpened++; },
    openAgentsWrapped() { yearOpened++; },
    renderSignedOut() {},
    renderAuthorized() {},
    renderLogin() {},
    renderPreparation() {},
    renderPreferences() {},
    renderDeveloperPreferences() {}
  },
  Date,
  setTimeout: fn => { fn(); return 1; },
  clearTimeout() {},
  setInterval: () => 2,
  clearInterval() {},
  document: {
    body: bodyEl,
    createElement: tag => {
      const n = makeNode(tag);
      n.querySelector = s => nodes[s] || null;
      n.querySelectorAll = () => [];
      return n;
    }
  },
  translate: s => s,
  send: msg => sent.push(msg),
  // panel.js loads before onboarding.js in index.html and declares this.
  lastBillingPayload: {}
});
bodyEl.append = el => { stageEl = el; };

vm.runInContext(source, context);

// 0. Nothing shows until the native shell reports the sign-in state.
assert.equal(stageEl.hidden, true, 'no splash before the sign-in state is known');
assert.equal(bodyEl.classList.contains('is-onboarding'), false);

// 1. Starts in clean full-screen sign-in splash when signed out.
context.window.renderSignedOut();
assert.equal(stageEl.hidden, false, 'onboarding splash visible when signed out');
assert.equal(nodes['#onboarding-signin'].hidden, false);
assert.equal(nodes['#onboarding-setup'].hidden, true);
assert.equal(nodes['#onboarding-tagline'].textContent, '[[i18n:ui.onboarding_signin_tagline]]');
assert.equal(bodyEl.classList.contains('is-onboarding'), true);
nodes['#onboarding-login-btn'].onclick();
assert.equal(sent.pop(), 'login');

// 1b. The button says Connecting until the code shows, then that it waits for the
// person's confirmation (the code is in the hint below it), not "Connecting…".
// Cancel appears while waiting and clears the pending login request (FEN-1085).
context.window.renderLogin('[[i18n:ui.connecting_to_runta]]', true, true);
assert.match(nodes['#onboarding-login-btn'].textContent, /connecting_to_runta/);
assert.equal(nodes['#onboarding-login-hint'].hidden, true);
assert.equal(nodes['#onboarding-login-cancel'].hidden, false);
assert.match(nodes['#onboarding-login-cancel'].textContent, /ui\.cancel/);
nodes['#onboarding-login-cancel'].onclick();
assert.equal(sent.pop(), 'cancel-login');
context.window.renderLogin('[[i18n:ui.confirm_this_code_in_your_browser]]NY3M-7L3L', true, true);
assert.match(nodes['#onboarding-login-btn'].textContent, /waiting_for_browser_confirmation/);
assert.equal(nodes['#onboarding-login-btn'].disabled, true);
assert.equal(nodes['#onboarding-login-hint'].hidden, false);
assert.equal(nodes['#onboarding-login-cancel'].hidden, false);
assert.match(nodes['#onboarding-login-hint'].textContent, /NY3M-7L3L/);
context.window.renderLogin('', false, false);
assert.match(nodes['#onboarding-login-btn'].textContent, /sign_in_to_runta/);
assert.equal(nodes['#onboarding-login-cancel'].hidden, true);
assert.equal(nodes['#onboarding-admission'].hidden, true);

// 1c. Waiting-room codes keep main's original waiting copy off season, and
// show high-demand copy + Year entry only when Year is available (without
// ever reaching signed-in state when Year is opened).
let wrappedSeasonOpen = false;
context.window.isAgentsWrappedAvailable = () => wrappedSeasonOpen;
const waitingCopy = '[[i18n:desktop.runta_admission_waiting_title]]\n\n[[i18n:desktop.runta_admission_waiting_body]]';
for (const code of ['access_approval_required', 'approved_access_required']) {
  context.window.renderLogin(waitingCopy, false, false, code);
  assert.equal(nodes['#onboarding-admission'].hidden, true, `off-season ${code} hides high-demand Year block`);
  assert.equal(nodes['#onboarding-login-hint'].hidden, false, `off-season ${code} shows original waiting hint`);
  assert.equal(nodes['#onboarding-login-hint'].textContent, waitingCopy, `off-season ${code} matches main waiting copy`);
}
nodes['#onboarding-year-btn'].onclick();
assert.equal(yearOpened, 0, 'off-season click does not open Year');

wrappedSeasonOpen = true;
for (const code of ['access_approval_required', 'approved_access_required']) {
  context.window.renderLogin(waitingCopy, false, false, code);
  assert.equal(nodes['#onboarding-admission'].hidden, false, `${code} shows high-demand Year block in season`);
  assert.equal(nodes['#onboarding-admission-title'].textContent, '[[i18n:ui.admission_denied_title]]');
  assert.equal(nodes['#onboarding-admission-body'].textContent, '[[i18n:ui.admission_denied_body]]');
  assert.equal(nodes['#onboarding-year-label'].textContent, '[[i18n:ui.try_year_with_agents]]');
  assert.equal(nodes['#onboarding-login-hint'].hidden, true, `${code} hides raw waiting hint in season`);
}
const sentBeforeYear = sent.length;
nodes['#onboarding-year-btn'].onclick();
assert.equal(yearOpened, 1, 'Year gift button opens Year experience');
assert.equal(sent.length, sentBeforeYear, 'opening Year sends no sign-in or setup commands');
assert.equal(agentsTabOpened, 0, 'opening Year does not open the main window');
assert.equal(stageEl.hidden, false, 'onboarding sign-in remains active while signed out');
assert.equal(nodes['#onboarding-signin'].hidden, false);
assert.equal(bodyEl.classList.contains('is-onboarding'), true);

// 1d. Blocked accounts and non-admission failures keep their original copy and hide Year.
for (const [label, msg, code] of [
  ['blocked account', '[[i18n:desktop.runta_admission_blocked_title]]\n\n[[i18n:desktop.runta_admission_blocked_body]]', 'account_access_blocked'],
  ['user cancel', '[[i18n:ui.authorization_cancelled]]', 'access_denied'],
  ['closed browser', '', ''],
  ['timeout', '[[i18n:ui.code_expired_sign_in_again]]', 'authorization_expired'],
  ['network error', '[[i18n:ui.cant_reach_runta_check_connection]]', 'network_unavailable'],
  ['generic failure', '[[i18n:ui.could_not_sign_in_try_again]]', 'authorization_failed'],
  ['session expired', '[[i18n:ui.session_expired_sign_in_again]]', 'session_expired'],
]) {
  context.window.renderLogin(msg, false, false, code);
  assert.equal(nodes['#onboarding-admission'].hidden, true, `${label} hides admission Year entry`);
  assert.equal(nodes['#onboarding-login-hint'].hidden, !msg, `${label} preserves hint visibility`);
  assert.equal(nodes['#onboarding-login-hint'].textContent, msg, `${label} preserves current error copy`);
}

// 2. Signing in goes straight to the main window (Agents tab) and never enters
// the blocking full-screen setup stage — even while connecting, failing, or on
// agents_need_attention.
context.window.renderAuthorized();
assert.equal(agentsTabOpened, 1, 'signing in opens the Agents tab directly');
assert.equal(stageEl.hidden, true, 'onboarding hides immediately after sign-in');
assert.equal(bodyEl.classList.contains('is-onboarding'), false);
for (const prep of [
  { stage: 'connecting', status: '' },
  { stage: 'failed', status: 'runtime_preparation_failed' },
  { stage: 'agents_installed', status: 'agents_need_attention' },
  { stage: 'offline', status: 'network_offline' },
  { stage: 'agents_installed', status: 'ready' },
]) {
  context.window.renderPreparation(prep);
  assert.equal(stageEl.hidden, true, `setup stays inline for ${prep.stage}/${prep.status}`);
  assert.equal(bodyEl.classList.contains('is-onboarding'), false);
}

// 2a. Inline setup copy keys exist in all 6 locales with no trailing periods.
{
  const catalog = JSON.parse(fs.readFileSync('native/macos/UI/translations.json', 'utf8')).messages;
  const locales = [...new Set(Object.values(catalog).flatMap(row => Object.keys(row)))].sort();
  const fullStops = ['.', String.fromCharCode(0x3002), String.fromCharCode(0xff0e)];
  const checkEntry = entry => locales.find(l => !(entry?.[l] || '').trim() || fullStops.some(s => entry[l].trim().endsWith(s))) || null;
  for (const key of [
    'ui.onboarding_setup_tagline',
    'ui.gs_choose_sync_next_step',
    'ui.gs_will_start_when_ready',
    'ui.gs_while_waiting_year',
    'ui.try_year_with_agents',
    'ui.admission_denied_title',
    'ui.admission_denied_body',
  ]) {
    assert.equal(checkEntry(catalog[key]), null, `${key} covers all locales with no trailing period`);
  }
  assert.equal(catalog['ui.admission_denied_title']['en-US'], "We're seeing high demand right now");
  assert.equal(catalog['ui.admission_denied_body']['en-US'], 'How about trying your Year with Agents?');
  assert.equal(catalog['ui.try_year_with_agents']['en-US'], 'Try your Year with Agents');
}

console.log('PASS full-screen sign-in splash and inline post-sign-in setup handoff');

// 6. Existing users updating to this version: the daemon's prepared_before
// marks setup as done before any background preparation can take over.
{
  const store = {};
  const localNodes = {};
  for (const key of Object.keys(nodes)) localNodes[key] = makeNode('div');
  let localStage = null;
  const localBody = makeNode('body');
  localBody.append = el => { localStage = el; };
  const ctx = vm.createContext({
    lastBillingPayload: {},
    window: { renderSignedOut() {}, renderAuthorized() {}, renderLogin() {}, renderPreparation() {}, renderPreferences() {}, renderDeveloperPreferences() {} },
    Date, setTimeout: fn => { fn(); return 1; }, clearTimeout() {}, setInterval: () => 2, clearInterval() {},
    localStorage: { getItem: k => store[k] ?? null, setItem: (k, v) => { store[k] = v; } },
    document: { body: localBody, createElement: tag => { const n = makeNode(tag); n.querySelector = s => localNodes[s] || null; n.querySelectorAll = () => []; return n; } },
    translate: s => s, send() {}
  });
  vm.runInContext(source, ctx);
  ctx.window.renderAuthorized();
  ctx.window.renderPreparation({ stage: 'installing_session_service', status: '', prepared_before: 'true' });
  assert.equal(localStage.hidden, true, 'an already prepared Mac never shows onboarding on update');
  console.log('PASS onboarding stays hidden for signed-in users outside first-time setup');
}

// 7. Billing-restricted onboarding and Desktop credit_notice open the Runta
// dashboard plans/billing pages in the browser instead of the in-app plan view.
{
  const sent = [];
  let plansOpened = 0;
  const localNodes = {};
  for (const key of Object.keys(nodes)) localNodes[key] = makeNode('div');
  localNodes['#onboarding-secondary-btn'] = makeNode('button');
  let localStage = null;
  const localBody = makeNode('body');
  localBody.append = el => { localStage = el; };
  const ctx = vm.createContext({
    lastBillingPayload: {},
    window: { openPlans() { plansOpened++; }, renderSignedOut() {}, renderAuthorized() {}, renderLogin() {}, renderPreparation() {}, renderPreferences() {}, renderDeveloperPreferences() {} },
    Date, setTimeout: fn => { fn(); return 1; }, clearTimeout() {}, setInterval: () => 2, clearInterval() {},
    localStorage: { getItem: () => null, setItem() {} },
    document: { body: localBody, createElement: tag => { const n = makeNode(tag); n.querySelector = s => localNodes[s] || null; n.querySelectorAll = () => []; return n; } },
    translate: s => s, send: m => sent.push(m)
  });
  vm.runInContext(source, ctx);
  ctx.window.showOnboardingPreview('billing');
  assert.equal(localNodes['#onboarding-action-btn'].textContent, '[[i18n:ui.choose_a_plan]]');
  localNodes['#onboarding-action-btn'].onclick();
  assert.equal(plansOpened, 0, 'onboarding billing action avoids in-app plan view');
  assert.equal(localStage.hidden, false, 'onboarding overlay stays open so user can retry');
  assert.equal(sent.pop(), 'open-plans', 'onboarding Choose a plan opens <dashboard>/usage?view=plans');
  localNodes['#onboarding-secondary-btn'].onclick();
  assert.equal(sent.pop(), 'retry-runtime', 'onboarding Retry stays wired to retry-runtime');
  ctx.lastBillingPayload = { plan: 'starter' };
  ctx.window.showOnboardingPreview('billing');
  assert.equal(localNodes['#onboarding-action-btn'].textContent, '[[i18n:ui.add_credits]]');
  localNodes['#onboarding-action-btn'].onclick();
  assert.equal(plansOpened, 0, 'onboarding active-plan action avoids in-app plan view');
  assert.equal(sent.pop(), 'open-billing', 'onboarding active-plan user opens <dashboard>/billing');
  const mainChannel = fs.readFileSync('desktop/src/app/main_channel.rs', 'utf8');
  const creditNotice = mainChannel.slice(mainChannel.indexOf('fn credit_notice('), mainChannel.indexOf('fn archived_project_bar('));
  assert.ok(creditNotice.includes('"/usage?view=plans"') && creditNotice.includes('cx.open_url(&plans_url)'), 'Desktop credit_notice opens <dashboard>/usage?view=plans in browser');
  assert.ok(creditNotice.includes('"/billing"') && creditNotice.includes('cx.open_url(&billing_url)'), 'Desktop credit_notice keeps opening <dashboard>/billing for add credits');
  assert.ok(!creditNotice.includes('billing-plans'), 'Desktop credit_notice no longer opens in-app billing-plans');
  console.log('PASS onboarding and Desktop credit_notice open Runta dashboard plans/billing in browser');
}
