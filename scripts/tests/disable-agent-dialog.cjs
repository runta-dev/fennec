const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');
const { loadPanel } = require('./lib/dom.cjs');

const catalog = JSON.parse(fs.readFileSync('native/macos/UI/translations.json', 'utf8')).messages;
const requiredLocales = ['en-US', 'zh-CN', 'zh-TW', 'ja', 'ko'];
const fullStops = ['.', String.fromCharCode(0x3002), String.fromCharCode(0xff0e)];
const dividerTerms = [
  'divider',
  String.fromCharCode(0x533a, 0x5207, 0x308a, 0x7dda),
  String.fromCharCode(0x5206, 0x9694, 0x7ebf),
  String.fromCharCode(0x5206, 0x9694, 0x7dda),
  String.fromCharCode(0xad6c, 0xbd84, 0xc120),
];
const translateIn = locale => source =>
  String(source).replace(/\[\[i18n:([a-zA-Z][a-zA-Z0-9_.]*)\]\]/g, (token, key) => catalog[key]?.[locale] ?? catalog[key]?.['en-US'] ?? token);

function checkDisableBody(entry) {
  for (const locale of requiredLocales) {
    const text = (entry?.[locale] || '').trim();
    if (!text) return `missing ${locale}`;
    if (!text.includes('{agent}')) return `missing {agent} in ${locale}`;
    if (fullStops.some(s => text.endsWith(s))) return `trailing period in ${locale}`;
    if (dividerTerms.some(term => text.toLowerCase().includes(term))) return `divider wording in ${locale}`;
  }
  return null;
}

function findDividerCopy(messages) {
  const hits = [];
  for (const [key, row] of Object.entries(messages)) {
    for (const [locale, text] of Object.entries(row)) {
      if (dividerTerms.some(term => String(text).toLowerCase().includes(term))) hits.push(`${key}[${locale}]`);
    }
  }
  return hits;
}

// Ask 1 happy path: disabling any agent renders the concise body without layout wording.
const { context, document, window } = loadPanel();
context.translate = translateIn('en-US');
context.closeMenu = () => {};
vm.runInContext(`takeoverAgents = new Set(['claude', 'codex', 'cursor']);`, context);
for (const agent of [{ id: 'claude', name: 'Claude Code' }, { id: 'codex', name: 'Codex' }, { id: 'cursor', name: 'Cursor CLI' }]) {
  window.toggleAgentRunInCloud(agent);
  assert.equal(document.querySelector('#codex-desktop-dialog-title').textContent, `Disable ${agent.name}?`);
  assert.equal(document.querySelector('#codex-desktop-dialog-description').textContent, `Stops all cloud sessions running for ${agent.name}`);
}

// Ask 1 & 2 key failures: old divider wording, trailing period, or missing locale are rejected.
assert.match(checkDisableBody({ ...catalog['ui.disable_agent_body'], 'en-US': 'Stops all cloud sessions running for {agent} and moves it to Disabled below the divider' }), /divider wording/);
assert.match(checkDisableBody({ ...catalog['ui.disable_agent_body'], 'en-US': 'Stops all cloud sessions running for {agent}.' }), /trailing period/);
assert.match(checkDisableBody({ 'en-US': 'Stops all cloud sessions running for {agent}' }), /^missing /);

// Ask 2 happy path: all required locales satisfy placeholder, period, and wording rules.
assert.equal(checkDisableBody(catalog['ui.disable_agent_body']), null);

// Ask 3 happy path & key failure: no catalog copy mentions a divider, and synthetic hits are caught.
assert.deepEqual(findDividerCopy(catalog), []);
assert.deepEqual(findDividerCopy({ 'ui.sample': { 'en-US': 'Moves it below the divider' } }), ['ui.sample[en-US]']);

console.log('PASS disable-agent dialog copy, locales, and divider scan');
