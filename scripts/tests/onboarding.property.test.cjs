// Properties of the onboarding sign-in screen (native/macos/UI/onboarding.js)
// over generated login progress messages.
const test = require('node:test');
const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');
const { El } = require('./lib/dom.cjs');
const { property } = require('./lib/proptest.cjs');

const script = new vm.Script(fs.readFileSync('native/macos/UI/onboarding.js', 'utf8'), { filename: 'onboarding.js' });

function load() {
  const body = new El('body');
  const ctx = vm.createContext({
    window: { renderSignedOut() {}, renderAuthorized() {}, renderLogin() {}, renderPreparation() {}, renderPreferences() {}, renderDeveloperPreferences() {} },
    Date, setTimeout: () => 1, clearTimeout() {}, setInterval: () => 2, clearInterval() {},
    document: { body, createElement: tag => new El(tag) },
    translate: s => s, send() {},
  });
  script.runInContext(ctx);
  ctx.window.renderSignedOut();
  return { ctx, button: body.querySelector('#onboarding-login-btn'), hint: body.querySelector('#onboarding-login-hint') };
}

// The hint shows any message but Connecting, and while busy the button says
// Connecting only when no hint is shown.
test('property: the busy sign-in button never says Connecting while a code is shown', () => {
  const s = load();
  const connecting = '[[i18n:ui.connecting_to_runta]]';
  property(400, r => {
    const message = r.pick(['', connecting, '[[i18n:ui.confirm_this_code_in_your_browser]]' + r.text(9), r.text(40)]);
    const busy = r.int(4) > 0;
    s.ctx.window.renderLogin(message, busy);
    const shown = message !== '' && message !== connecting;
    const where = `message ${JSON.stringify(message)} busy ${busy}`;
    assert.equal(s.button.disabled, busy, where);
    assert.equal(s.hint.hidden, !shown, where);
    assert.equal(s.hint.textContent, shown ? message : '', where);
    const label = !busy ? 'sign_in_to_runta' : shown ? 'waiting_for_browser_confirmation' : 'connecting_to_runta';
    assert.equal(s.button.textContent, `[[i18n:ui.${label}]]`, where);
  });
});
