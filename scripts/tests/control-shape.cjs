const fs = require('node:fs');
const assert = require('node:assert/strict');

const css = fs.readFileSync('native/macos/UI/panel.css', 'utf8');
assert.match(css, /--control-radius:8px/);

const iconRule = css.match(/#settings,#bell,#wrapped-gift,\.icon\.active,\.session-actions button,#session-back,\.developer-close\{([^}]+)\}/);
assert.ok(iconRule, 'shared icon-button rule exists');
assert.match(iconRule[1], /border-radius:var\(--control-radius\)/);
assert.doesNotMatch(iconRule[1], /50%|999px/);

const updateRule = css.match(/\.update-pill\{([^}]+)\}/);
assert.ok(updateRule, 'update button rule exists');
assert.match(updateRule[1], /border-radius:999px/, 'intrinsic update pill shape stays unchanged');
assert.doesNotMatch(css.match(/\.update-pill:active:not\(:disabled\)\{([^}]+)\}/)[1], /transform|scale/);

const composer = fs.readFileSync('desktop/src/app/main_composer.rs', 'utf8');
assert.match(composer, /ui::send_shape\("main-send"/, 'main composer send keeps its circular exception');
const desktopForm = fs.readFileSync('desktop/src/app/main_channel/forms.rs', 'utf8');
assert.match(desktopForm, /ui::send_shape\(/, 'form send keeps its circular exception');
const composerQuote = fs.readFileSync('desktop/src/app/main_channel/quote.rs', 'utf8');
assert.match(composerQuote, /ui::circular_shape\("main-reply-cancel", 20\.0\)/, 'composer quote dismiss has a circular hover');
const desktopUI = fs.readFileSync('desktop/src/ui.rs', 'utf8');
assert.match(desktopUI, /pub fn circular_shape[\s\S]*?\.rounded_full\(\)/, 'shared circular controls are fully round');
const iosRoutine = fs.readFileSync('ios/Fennec/Workspaces/RoutinesView.swift', 'utf8');
assert.match(iosRoutine, /\.buttonStyle\(CircularDismissButtonStyle\(\)\)/, 'iOS quote dismiss uses the shared circular style');
for (const file of ['ios/Fennec/Views/ChatView.swift', 'ios/Fennec/Workspaces/NewRequestView.swift', 'ios/Fennec/Workspaces/RequestThreadView.swift', 'ios/Fennec/Workspaces/MessageFormView.swift']) {
  const source = fs.readFileSync(file, 'utf8');
  assert.match(source, /Theme\.sendShape\(\)/, `${file} keeps circular send`);
}
const attachments = fs.readFileSync('desktop/src/app/request_attachments.rs', 'utf8');
assert.doesNotMatch(attachments, /control_radius/, 'intrinsic floating close and viewer controls stay circular');
const iosComponents = fs.readFileSync('ios/Fennec/Views/Components.swift', 'utf8');
assert.match(iosComponents, /struct GlassCircleButton/, 'intrinsic iOS glass icon buttons stay circular');
assert.match(iosComponents, /glassEffect\(\.regular\.interactive\(\), in: Circle\(\)\)/);

console.log('PASS hover uses soft corners while intrinsic circular and capsule controls keep their shapes');
