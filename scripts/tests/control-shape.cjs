const fs = require('node:fs');
const assert = require('node:assert/strict');

const css = fs.readFileSync('native/macos/UI/panel.css', 'utf8');
assert.match(css, /--control-radius:8px/);
assert.match(css, /--control-radius-compact:5px/);

const iconRule = css.match(/#settings,#bell,#wrapped-gift,\.icon\.active,\.session-actions button,#session-back,\.developer-close\{([^}]+)\}/);
assert.ok(iconRule, 'shared icon-button rule exists');
assert.match(iconRule[1], /border-radius:var\(--control-radius\)/);
assert.doesNotMatch(iconRule[1], /50%|999px/);

const updateRule = css.match(/\.update-pill\{([^}]+)\}/);
assert.ok(updateRule, 'update button rule exists');
assert.match(updateRule[1], /border-radius:var\(--control-radius\)/);
assert.doesNotMatch(css.match(/\.update-pill:active:not\(:disabled\)\{([^}]+)\}/)[1], /transform|scale/);

console.log('PASS interactive controls use shared soft corner tokens without circular hover or scaling');
