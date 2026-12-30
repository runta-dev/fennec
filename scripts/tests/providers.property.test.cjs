// Properties of the menu bar Providers tab (native/macos/UI/providers.js and
// renderProviders in panel.js) over generated catalogs, usage and sign-in flows.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { loadPanel } = require('./lib/dom.cjs');
const { propertyAsync } = require('./lib/proptest.cjs');

const settle = async () => { for (let i = 0; i < 12; i++) await new Promise(setImmediate); };

// providersTab is the panel with a host that answers the catalog request with
// host.catalog (not at all while it is unset), usage with host.usage and any
// other provider request with host.answer. open clicks the Providers tab and
// waits for the replies.
function providersTab(host) {
  const s = loadPanel({
    onMessage: message => {
      if (message === 'load-providers') setImmediate(() => s.window.renderProviders({ providers: host.usage }));
      if (!message.startsWith('provider-request:')) return;
      const request = JSON.parse(message.slice('provider-request:'.length));
      const value = request.path === '/api/providers' ? host.catalog : host.answer?.(request);
      if (value !== undefined) setImmediate(() => s.window.providerResponse(request.id, value));
    },
  });
  const list = s.document.getElementById('provider-list');
  return { ...s, list, open: async () => { s.document.querySelector('[data-tab="providers"]').onclick(); await settle(); } };
}

const SURFACES = ['chat', 'responses', 'anthropic', 'gemini'];

test('a late quota response cannot restore a disabled login', async () => {
  const logins = [{user: 'personal', on: true}, {user: 'work', on: false}];
  const provider = {id: 'codex', name: 'ChatGPT', account: {agent: 'codex', user: 'personal', logins}};
  const panel = providersTab({catalog: {providers: [provider], plugins: [], presets: []}, usage: []});
  await panel.open();
  const usage = logins.map(login => ({
    provider: 'codex', account: login.user, windows: [{name: login.user, left: 50}],
  }));
  panel.window.renderProviders({providers: usage});
  assert.deepEqual(panel.list.querySelectorAll('.provider-window-name').map(item => item.textContent), ['personal']);
  assert.equal(panel.list.querySelectorAll('.provider-management').length, 1);
});

test('native AGY follows the selected host without creating a Magpie provider', async () => {
  const providers = ['copilot', 'google', 'codex'].map(id => ({id, name: id, models: []}));
  const panel = providersTab({
    catalog: {providers, presets: [], plugins: []},
    usage: [{provider: 'agy', plan: 'Agent Platform', windows: []}],
  });
  await panel.open();
  const rows = () => panel.list.querySelectorAll('.native-agent-provider');
  assert.equal(rows().length, 0);
  const account = (location, email) => panel.window.renderNativeAccount({
    agent: 'agy', location, status: email ? 'signed_in' : 'signed_out', accounts: email ? [{email}] : [],
  });
  panel.context.translate = token => token.includes('provider_signed_in_as') ? '{account}' : token.includes('provider_remaining') ? '{percent}%' : token;
  account('local', 'local@example.test');
  account('cloud', 'cloud@example.test');
  assert.equal(rows().length, 1);
  assert.match(rows()[0].textContent, /local@example\.test/);
  panel.window.renderTakeover({agents: ['agy'], selectionKnown: true});
  assert.equal(rows().length, 1);
  assert.match(rows()[0].textContent, /cloud@example\.test/);
  assert.equal(rows()[0].querySelector('.provider-billing'), null);
  panel.window.renderProviders({providers: [{provider: 'agy', windows: [{left: 87}, {left: 0}]}]});
  assert.equal(rows()[0].querySelector('.provider-billing').textContent, '0%');
  assert.deepEqual(panel.list.querySelectorAll('.provider-head:not(.provider-add-head)').map(head => head.dataset.provider || 'agy'),
    ['codex', 'google', 'agy', 'copilot']);
  let opened;
  panel.window.openAgentsTab = id => { opened = id; };
  rows()[0].onclick();
  assert.equal(opened, 'agy');
  account('cloud', '');
  assert.equal(rows().length, 0);
});

// presetCase builds a preset that a key alone adds, or one of the kinds the
// Add panel never lists: a Magpie sponsor (kind partner), another kind, one
// that needs Magpie's full editor, or one with no API surface.
function presetCase(r, i) {
  const kind = r.pick(['key', 'key', 'partner', 'other', 'editor', 'bare']);
  const preset = { id: 'preset-' + i, name: 'preset-' + i, kind: r.pick(['vendor', 'relay']) };
  if (kind !== 'bare') for (const surface of [r.pick(SURFACES), ...r.subset(SURFACES)]) preset[surface] = 'https://api.example.com/' + surface;
  if (kind === 'partner') { preset.kind = 'partner'; if (r.bool()) preset.langs = r.subset(['en', 'zh', 'ja', 'en-US', 'de']); }
  if (kind === 'other') preset.kind = r.pick(['endpoint', 'local', 'magpie', undefined]);
  if (kind === 'editor') {
    const need = r.pick(['endpoint', 'vertex', 'remote-magpie']);
    if (need === 'remote-magpie') preset.id = need; else preset[need] = true;
  }
  return { preset, listed: kind === 'key' };
}

test('property: the Add panel lists only vendor and relay presets that a key alone adds', async () => {
  const host = { catalog: { providers: [], presets: [], plugins: [] }, usage: [] };
  const s = providersTab(host);
  await s.open();
  s.document.querySelector('.providers-empty-action').onclick();
  await propertyAsync(50, async r => {
    const cases = Array.from({ length: 1 + r.int(8) }, (_, i) => presetCase(r, i));
    host.catalog = { providers: [], presets: cases.map(c => c.preset), plugins: [] };
    s.context.language = r.pick(['en-US', 'en', 'zh-CN', 'ja']);
    await s.open();
    const listed = s.list.querySelectorAll('.provider-tile-name').map(name => name.textContent).filter(name => name.startsWith('preset-'));
    const expected = cases.filter(c => c.listed).map(c => c.preset.name);
    assert.deepEqual(listed.sort(), expected.sort(), `presets ${JSON.stringify(host.catalog.presets)} language ${s.context.language}`);
  });
});

// Each case reopens the tab after the accounts and the usage cache changed,
// and a panel that never got the catalog shows cached usage rows as they are.
test('property: the Providers tab never shows usage rows for removed providers', async () => {
  const unknownHost = { usage: [] }, knownHost = { usage: [] };
  const tabs = { unknown: providersTab(unknownHost), known: providersTab(knownHost) };
  await propertyAsync(150, async r => {
    const pool = ['claude', 'codex', 'openai', 'deepseek', 'zcode', 'kimi', 'grok', 'acme'];
    const configured = r.subset(pool);
    const known = r.int(5) > 0;
    const usage = Array.from({ length: r.int(8) }, () => {
      const provider = r.pick(pool);
      return { provider, name: provider, account: r.bool() ? r.text(10) : '', windows: r.bool() ? [{ name: '5h', left: r.int(101) }] : [] };
    });
    // Some model ids are offered by more than one provider; the tab counts each once.
    const models = id => Array.from({ length: r.int(5) }, (_, i) => ({ id: (r.bool() ? 'shared' : id) + '/m' + i, name: 'm' + i, on: r.bool() }));
    const catalog = configured.map(id => ({ id, name: id.toUpperCase(), models: models(id), off: r.int(4) === 0 }));
    if (known) Object.assign(knownHost, { catalog: { providers: catalog, presets: [], plugins: [] }, usage });
    else unknownHost.usage = usage;
    const s = known ? tabs.known : tabs.unknown;
    await s.open();
    const rows = s.list.querySelectorAll('.provider-head:not(.provider-add-head)').map(head => head.dataset.provider);
    const expected = known ? configured : [...new Set(usage.map(u => u.provider))];
    assert.deepEqual(rows.sort(), [...expected].sort(), `configured ${known ? JSON.stringify(configured) : 'unknown'} usage ${JSON.stringify(usage.map(u => u.provider))}`);
    // The Models tab counts distinct switched-on models of connected providers once the accounts are known, and stays empty until then.
    const distinct = new Set(catalog.filter(provider => !provider.off).flatMap(provider => provider.models.filter(model => model.on).map(model => model.id)));
    assert.equal(String(s.document.querySelector('#provider-count').textContent), known ? String(distinct.size) : '');
  });
});

// Two providers offering the same model, switched-off models and a provider
// with none on: the badge says 2, not 3 models and not 3 providers.
test('the Models tab badge counts a model two providers offer once', async () => {
  const shared = { id: 'shared/m', name: 'm', on: true };
  const host = { usage: [], catalog: { presets: [], plugins: [], providers: [
    { id: 'codex', name: 'CODEX', models: [shared, { id: 'codex/a', name: 'a', on: true }, { id: 'codex/off', name: 'off', on: false }] },
    { id: 'acme', name: 'ACME', models: [{ ...shared }] },
    { id: 'grok', name: 'GROK', models: [{ id: 'grok/off', name: 'off', on: false }] },
  ] } };
  const s = providersTab(host);
  await s.open();
  assert.equal(String(s.document.querySelector('#provider-count').textContent), '2');
});

// A disconnected provider's switched-on models are not usable: the badge
// leaves them out, and a model it shares with a connected provider still
// counts once.
test('the Models tab badge leaves out disconnected providers', async () => {
  const shared = { id: 'shared/m', name: 'm', on: true };
  const host = { usage: [], catalog: { presets: [], plugins: [], providers: [
    { id: 'codex', name: 'CODEX', models: [shared, { id: 'codex/a', name: 'a', on: true }] },
    { id: 'acme', name: 'ACME', off: true, models: [{ ...shared }, { id: 'acme/x', name: 'x', on: true }, { id: 'acme/y', name: 'y', on: true }] },
    { id: 'grok', name: 'GROK', off: true, models: [{ id: 'grok/z', name: 'z', on: true }] },
  ] } };
  const s = providersTab(host);
  await s.open();
  assert.equal(String(s.document.querySelector('#provider-count').textContent), '2');
});

// The toolbar tab is Models in every locale, in the catalog and in the
// HTML's fallback text, so it cannot flip back to Providers.
test('the toolbar tab is labelled Models in every locale', () => {
  const ui = path.join(__dirname, '..', '..', 'native', 'macos', 'UI');
  const messages = JSON.parse(fs.readFileSync(path.join(ui, 'translations.json'), 'utf8')).messages;
  // Chinese, Japanese and Korean use the same word for one model and many.
  const word = messages['ui.model'];
  assert.deepEqual(messages['ui.providers'], { 'en-US': 'Models', 'zh-CN': word['zh-CN'], 'zh-TW': word['zh-TW'], ja: word.ja, ko: word.ko });
  const html = fs.readFileSync(path.join(ui, 'index.html'), 'utf8');
  assert.match(html, /<button data-tab="providers"[^>]*data-i18n="ui\.providers">Models <span id="provider-count">/);
  // Copy that sends someone to the tab names it as it is labelled.
  for (const [key, value] of Object.entries(messages)) assert.doesNotMatch(String(value['en-US'] || ''), /\bin Providers\b/, key);
});

// Cancel at any step (choosing a method, any prompt, the API key, the browser
// wait) leaves no sign-in behind, so the plugin's tile starts a new one.
// A provider row's subtitle says who is signed in, or the host of a key
// provider, and never how many models the provider has.
test('property: provider rows never show a model count', async () => {
  const host = { usage: [] };
  const s = providersTab(host);
  await propertyAsync(100, async r => {
    const ids = r.subset(['claude', 'codex', 'openai', 'deepseek', 'zcode', 'kimi', 'grok', 'acme']);
    const providers = ids.map(id => {
      const provider = { id, name: id.toUpperCase(), models: Array.from({ length: r.int(20) }, (_, i) => ({ id: id + '/m' + i, name: 'm' + i, on: r.bool() })) };
      if (r.bool()) provider.account = { user: id + '@example.com', logins: [{ on: true }] };
      else if (r.bool()) provider.host = 'api.' + id + '.example';
      if (r.bool()) provider.noModels = true;
      if (r.bool()) provider.draws = 1 + r.int(5);
      return provider;
    });
    host.catalog = { providers, presets: [], plugins: [] };
    host.usage = ids.map(id => ({ provider: id, name: id, account: '', windows: [] }));
    await s.open();
    const heads = s.list.querySelectorAll('.provider-head:not(.provider-add-head)');
    assert.equal(heads.length, ids.length);
    for (const head of heads) {
      const subtitle = head.querySelector('.provider-subtitle')?.textContent || '';
      const shown = 'row ' + head.dataset.provider + ' subtitle ' + JSON.stringify(subtitle);
      assert.doesNotMatch(subtitle, /model|usage/i, shown);
      const provider = providers.find(item => item.id === head.dataset.provider);
      if (!provider.account && !provider.host) assert.equal(subtitle, '', shown);
    }
  });
});

test('property: cancelling any step of a plugin sign-in lets sign-in start again', async () => {
  await propertyAsync(60, async r => {
    const prompts = r.int(4);
    let asked = 0;
    const methods = Array.from({ length: 1 + r.int(3) }, (_, i) => ({ label: 'Method ' + i, type: r.pick(['oauth', 'api']), keyless: r.bool() }));
    const s = providersTab({
      catalog: { providers: [], presets: [], plugins: [{ id: 'acme', pid: 'acme-plugin', name: 'Acme', methods }] },
      usage: [],
      answer: request => {
        if (request.path === '/api/plugin-signin/prompt') {
          if (asked >= prompts) return { inputs: { asked } };
          asked++;
          return { prompt: { key: 'k' + asked, message: 'Answer ' + asked, type: r.pick(['text', 'password']) }, inputs: { asked } };
        }
        if (request.path === '/api/plugin-signin') return { state: 'pending', id: 'flow-' + asked, url: 'https://example.com/auth' };
        if (request.path.startsWith('/api/signin/')) return { state: 'canceled' };
        return {};
      },
    });
    await s.open();
    s.document.querySelector('.providers-empty-action').onclick();
    const tile = s.list.querySelectorAll('.provider-tile').find(t => t.querySelector('.provider-tile-name').textContent === 'Acme');
    const box = () => s.list.querySelector('.provider-signin');
    const cancelButton = () => {
      const forms = box()?.querySelectorAll('.provider-form') || [];
      const scope = forms.length ? forms[forms.length - 1] : box();
      return scope?.children.filter(c => c.dataset?.i18n === 'ui.cancel').pop();
    };
    tile.onclick();
    await settle();
    const steps = [];
    if (methods.length > 1) {
      steps.push('choose');
      if (r.int(3)) {
        r.pick(box().children.filter(c => c.tagName === 'BUTTON' && c.dataset.i18n !== 'ui.cancel')).onclick();
        await settle();
      }
    }
    for (let answered = 0; r.int(3) && box()?.querySelector('.provider-form'); answered++) {
      const form = box().querySelectorAll('.provider-form').pop();
      form.querySelector('input, select').value = r.text(8) || 'x';
      form.onsubmit({ preventDefault() {} });
      await settle();
      steps.push('answer ' + answered);
    }
    const cancel = cancelButton();
    assert.ok(cancel, `no Cancel offered after ${JSON.stringify(steps)} with ${prompts} prompts`);
    await cancel.onclick();
    await settle();
    assert.equal(box(), null, `a sign-in box stayed after Cancel (${JSON.stringify(steps)}, ${prompts} prompts, methods ${JSON.stringify(methods)})`);
    tile.onclick();
    assert.ok(box(), 'signing in could not start again');
  });
});
