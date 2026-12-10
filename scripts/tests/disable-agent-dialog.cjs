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

// Plain confirmation dialog: title, concise body, Cancel and Confirm, no checkbox; Confirm sends disable-agent:<id>.
const { context, document, window, sent } = loadPanel();
context.translate = translateIn('en-US');
context.closeMenu = () => {};
vm.runInContext(`takeoverAgents = new Set(['claude', 'codex', 'cursor']);`, context);
for (const agent of [{ id: 'claude', name: 'Claude Code' }, { id: 'codex', name: 'Codex' }, { id: 'cursor', name: 'Cursor CLI' }]) {
  sent.length = 0;
  window.toggleAgentRunInCloud(agent);
  const dialog = document.querySelector('#codex-desktop-dialog');
  assert.equal(dialog.querySelector('#codex-desktop-dialog-title').textContent, `Disable ${agent.name}?`);
  assert.equal(dialog.querySelector('#codex-desktop-dialog-description').textContent, `Stops all cloud sessions running for ${agent.name}`);
  assert.equal(dialog.querySelector('.confirmation-dialog-list').hidden, true);
  assert.equal(dialog.querySelector('.confirmation-dialog-check'), null);
  assert.equal(dialog.querySelector('input[type="checkbox"]'), null);
  assert.ok(dialog.querySelector('.confirmation-dialog-cancel'));
  assert.equal(dialog.querySelector('.confirmation-dialog-confirm').textContent, 'Confirm');

  dialog.querySelector('.confirmation-dialog-cancel').onclick();
  assert.equal(sent.some(m => m.startsWith('disable-agent:')), false);

  window.toggleAgentRunInCloud(agent);
  dialog.querySelector('.confirmation-dialog-confirm').onclick();
  assert.ok(sent.includes(`disable-agent:${agent.id}`), `expected disable-agent:${agent.id}, got ${sent}`);
  assert.equal(sent.some(m => m.includes('remove_provider')), false);
}

// Copy, locale, and dead-code invariants.
assert.equal(checkDisableBody(catalog['ui.disable_agent_body']), null);
assert.equal(Object.prototype.hasOwnProperty.call(catalog, 'ui.disable_agent_effect_credentials'), false);
assert.match(checkDisableBody({ ...catalog['ui.disable_agent_body'], 'en-US': 'Stops all cloud sessions running for {agent}.' }), /trailing period/);
assert.match(checkDisableBody({ 'en-US': 'Stops all cloud sessions running for {agent}' }), /^missing /);
assert.deepEqual(findDividerCopy(catalog), []);
assert.deepEqual(findDividerCopy({ 'ui.sample': { 'en-US': 'Moves it below the divider' } }), ['ui.sample[en-US]']);

const swift = fs.readFileSync('native/macos/Fennec.swift', 'utf8');
const disableBlock = swift.slice(swift.indexOf('if action.hasPrefix("disable-agent:")'), swift.indexOf('if action.hasPrefix("disable-agent:")') + 900);
assert.match(disableBlock, /control\.call\("takeover\.set",\["agent":agent,"enabled":false,"cleanup":true\]/);
assert.doesNotMatch(disableBlock, /remove_provider/);

console.log('PASS disable-agent plain confirmation dialog, removed checkbox strings, and always-cleanup plumbing');
