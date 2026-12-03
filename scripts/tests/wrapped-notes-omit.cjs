const fs = require('node:fs'), assert = require('node:assert/strict');

const tmpl = fs.readFileSync('internal/wrapped/render/assets/deck.html.tmpl', 'utf8');
const story = fs.readFileSync('internal/wrapped/render/assets/story.js', 'utf8');
const css = fs.readFileSync('internal/wrapped/render/assets/style.css', 'utf8');

// Greeting-card template no longer carries the declined Ask-my-agents UI.
// Match through the notes define's closing {{end}} that precedes the next {{define.
const notesDef = tmpl.match(/\{\{define "notes"\}\}[\s\S]*?\n\{\{define /)[0];
assert.ok(notesDef.includes('class="card cn"'), 'notes template present');
assert.equal(notesDef.includes('class="nask"'), false, 'declined ask button removed from notes card');
assert.equal(notesDef.includes('nconsent'), false, 'declined consent dialog removed from notes card');
assert.equal(/stamp|nstamp|Your year, stamped|P\.S\. from your year/i.test(notesDef + css), false, 'no stamps or P.S. layout');
// All-failed empty sticky / pen card is gone; skip hints are per-agent rows.
assert.equal(notesDef.includes('nempty'), false, 'all-failed empty card removed');
assert.equal(/class="npen"|npen\{|\.npen\b/.test(notesDef), false, 'warming-up pen removed');
assert.equal(notesDef.includes('npencil'), false, 'pencil svg removed');
assert.equal(notesDef.includes('nellip'), false, 'ellipsis card removed');
assert.ok(notesDef.includes('class="nskip"'), 'per-agent skip rows');
assert.ok(notesDef.includes('nskip-rerun'), 'Then rerun line');
assert.ok(notesDef.includes('{{else}}Then rerun <code>fen wrapped</code>{{end}}'), 'terminal page keeps the fen wrapped code chip without backticks');
assert.ok(notesDef.includes('{{if .Notes.Desktop}}Then come back and click Regenerate.{{else}}'), 'desktop page says Regenerate instead of rerun fen wrapped');
assert.equal(notesDef.split('{{if .Notes.Desktop}}')[0].includes('Regenerate'), false, 'Regenerate line only behind the desktop flag');
assert.equal(notesDef.includes('`'), false, 'no backticks in notes template hints');
assert.equal(story.includes(".nempty"), false, 'story.js must not target removed .nempty');
assert.ok(css.includes('.nskip'), 'skip row styles');
assert.equal(css.includes('.nempty'), false, 'empty-card CSS removed');
// Story progress + footer dots are driven by the rendered card list, not a fixed 8.
assert.match(story, /querySelectorAll\('\.seg'\)/);
assert.match(tmpl, /\{\{range \.Dots\}\}/);
assert.match(tmpl, /\{\{range \.Segments\}\}/);
assert.match(tmpl, /\{\{range \.Order\}\}/);
assert.equal(/Cards?\s*=\s*8|for\s*\(.*;\s*i\s*<\s*8/.test(story), false, 'story.js must not hardcode 8 cards');

// Slot dispatch still knows notes, so an asked deck can include it without a gap.
assert.match(tmpl, /else if eq \$\.ID "notes"/);

console.log('PASS Wrapped notes card omit: no declined UI, no empty sticky, per-agent skip rows, dots/segs from Order');
