const fs = require('node:fs'), assert = require('node:assert/strict');

const tmpl = fs.readFileSync('internal/wrapped/render/assets/deck.html.tmpl', 'utf8');
const story = fs.readFileSync('internal/wrapped/render/assets/story.js', 'utf8');
const css = fs.readFileSync('internal/wrapped/render/assets/style.css', 'utf8');

// Greeting-card template no longer carries the declined Ask-my-agents UI.
const notesDef = tmpl.match(/\{\{define "notes"\}\}[\s\S]*?\{\{end\}\}/)[0];
assert.ok(notesDef.includes('class="card cn"'), 'notes template present');
assert.equal(notesDef.includes('class="nask"'), false, 'declined ask button removed from notes card');
assert.equal(notesDef.includes('nconsent'), false, 'declined consent dialog removed from notes card');
assert.equal(/stamp|nstamp|Your year, stamped|P\.S\. from your year/i.test(notesDef + css), false, 'no stamps or P.S. layout');

// Story progress + footer dots are driven by the rendered card list, not a fixed 8.
assert.match(story, /querySelectorAll\('\.seg'\)/);
assert.match(tmpl, /\{\{range \.Dots\}\}/);
assert.match(tmpl, /\{\{range \.Segments\}\}/);
assert.match(tmpl, /\{\{range \.Order\}\}/);
assert.equal(/Cards?\s*=\s*8|for\s*\(.*;\s*i\s*<\s*8/.test(story), false, 'story.js must not hardcode 8 cards');

// Slot dispatch still knows notes, so an asked deck can include it without a gap.
assert.match(tmpl, /else if eq \$\.ID "notes"/);

console.log('PASS Wrapped notes card omit: no declined UI, dots/segs from Order, no stamps/P.S.');
