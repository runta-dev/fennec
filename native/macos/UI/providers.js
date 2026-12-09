let providerManagement = null;
let providerManagementLoading = false;
let providerManagementError = false;
let providerManagementGeneration = 0;
let providerManagementRevision = 0;
let providerRequestSequence = 0;
const providerRequests = new Map();
const providerEditors = new Map();
const providerFlows = new Set();
const providerText = key => translate(`[[i18n:ui.${key}]]`);
const providerErrorText = error => (typeof error?.message === 'string' && error.message.trim() && error.message !== 'Error' ? error.message.trim() : providerText('provider_action_failed'));

function providerRequest(path, body) {
  return new Promise((resolve, reject) => {
    const id = String(++providerRequestSequence);
    const timer = setTimeout(() => {
      providerRequests.delete(id);
      reject(new Error(providerText('providers_unavailable')));
    }, 70000);
    providerRequests.set(id, {resolve, reject, timer});
    send('provider-request:' + JSON.stringify({id, path, method:body === undefined ? 'GET' : 'POST', body}));
  });
}

window.providerResponse = (id, value) => {
  const pending = providerRequests.get(id);
  if (!pending) return;
  clearTimeout(pending.timer);
  providerRequests.delete(id);
  if (value?.error) pending.reject(new Error(typeof value.error === 'string' && value.error.trim() ? value.error.trim() : providerText('provider_action_failed')));
  else pending.resolve(value);
};

function resetProviderManagement() {
  providerManagementGeneration++;
  providerManagement = null;
  providerManagementLoading = false;
  providerManagementError = false;
  providerUsageError = false;
  providerUsage = null;
  providerEditors.clear();
  providerAddOpen = false;
  providerAddSheet = null;
  providerAddQuery = '';
  providerModelsOpen.clear();
  for (const flow of providerFlows) flow.stopped = true;
  providerFlows.clear();
  for (const pending of providerRequests.values()) {
    clearTimeout(pending.timer);
    pending.reject(new Error(providerText('providers_unavailable')));
  }
  providerRequests.clear();
}

// Some vendors report a plan as its internal id, such as
// "self_serve_business_prolite": show it as words, keeping names that
// already read as one ("Pro", "team").
// A masked key such as "AQ.A...ckrg" shown the way people tell keys apart:
// its last few characters behind dots.
function providerKeyTail(masked) {
  const tail = String(masked || '').trim().split(/\.{3}|…/).pop().trim();
  return tail ? '•••• ' + tail.slice(-4) : '';
}

function providerPlanName(plan) {
  const text = String(plan || '').trim();
  if (!/^[a-z][a-z0-9]*(_[a-z0-9]+)*$/.test(text)) return text;
  const words = text.split('_').filter(word => !['self', 'serve'].includes(word));
  const shown = (words.length ? words : text.split('_')).join(' ');
  return shown.charAt(0).toUpperCase() + shown.slice(1);
}

function providerUsageKey(provider) {
  return provider.id;
}

// FEN-1167: fixed Providers order, by the subscription's agent id. Gemini
// covers both the Gemini CLI subscription and the Google Gemini API key
// ("google"), with the subscription first.
const PROVIDER_FIRST = ['codex', 'claude', 'gemini', 'google'];

function providerRank(key) {
  const managed = (providerManagement?.providers || []).find(item => providerUsageKey(item) === key);
  const rank = PROVIDER_FIRST.indexOf(managed?.account?.agent || key);
  return rank < 0 ? PROVIDER_FIRST.length : rank;
}

function providerRowIdentity(provider, fallbackName) {
  const loading = !providerManagement && providerManagementLoading;
  const identity = document.createElement('span');
  identity.className = 'provider-identity';
  if (loading) identity.setAttribute('aria-busy', 'true');
  const title = document.createElement('span');
  title.className = 'provider-title';
  const name = document.createElement('span');
  name.className = 'agent-name';
  name.textContent = provider?.name || fallbackName;
  title.append(name);
  const billing = {plan:'provider_billing_plan', payg:'provider_billing_payg', mixed:'provider_billing_mixed'}[provider?.billingKind];
  if (billing) {
    const badge = document.createElement('span');
    badge.className = 'provider-billing';
    badge.textContent = providerText(billing);
    title.append(badge);
  } else if (loading) {
    const placeholder = document.createElement('span');
    placeholder.className = 'provider-skeleton provider-billing-skeleton';
    placeholder.setAttribute('aria-hidden', 'true');
    title.append(placeholder);
  }
  identity.append(title);
  const parts = [];
  if (provider?.account?.user) {
    const active = (provider.account.logins || []).filter(login => login.on || login.active);
    const lapsed = active.length > 0 && active.every(login => login.lapsed);
    parts.push(providerText(lapsed ? 'provider_signed_out_as' : 'provider_signed_in_as').replace('{account}', provider.account.user));
  } else if (!provider?.account && provider?.host) parts.push(provider.host);
  if (Array.isArray(provider?.models)) {
    const count = provider.models.filter(model => model.on).length;
    if (count === 0 && provider.noModels) parts.push(providerText('provider_usage_only'));
    else if (count === 0 && provider.draws > 0) parts.push(providerText('provider_image_models').replace('{count}', provider.draws));
    else parts.push(providerText(count === 1 ? 'provider_model' : 'provider_models').replace('{count}', count));
  }
  if (parts.length) {
    const subtitle = document.createElement('span');
    subtitle.className = 'provider-subtitle';
    subtitle.textContent = parts.join(' · ');
    subtitle.title = subtitle.textContent;
    identity.append(subtitle);
  } else if (loading) {
    const placeholder = document.createElement('span');
    placeholder.className = 'provider-skeleton provider-subtitle-skeleton';
    placeholder.setAttribute('aria-hidden', 'true');
    identity.append(placeholder);
  }
  return identity;
}

function providerIconSpec(provider) {
  const plugin = providerManagement?.plugins?.find(item => item.id === provider);
  const brand = plugin?.pid || provider;
  const agent = ({'kimi-code':'kimi', zai:'zcode'})[brand] || brand;
  const icons = {claude:'claudecode-color.svg', codex:'codex-color.svg', kimi:'kimi-color.svg', zcode:'zcode-color.svg', cursor:'cursor.svg', devin:'devin.svg', gemini:'gemini-color.svg', magpie:'magpie.svg'};
  const resource = detectedAgents.find(item => item.id === agent)?.icon || icons[agent];
  return resource ? {src:'icons/' + resource} : gatewayProviderIconSpec(provider);
}

// Magpie names a few vendors only in their own language; the Providers tab
// shows every name in English, keyed by preset id. An added provider keeps
// a name the person typed in English.
const PROVIDER_ENGLISH_NAMES = {yylx:'YYLX'};
function providerEnglishNames(value) {
  for (const preset of value.presets || []) {
    if (PROVIDER_ENGLISH_NAMES[preset.id]) preset.name = PROVIDER_ENGLISH_NAMES[preset.id];
  }
  for (const provider of value.providers || []) {
    const english = PROVIDER_ENGLISH_NAMES[provider.preset || provider.id];
    if (english && (!provider.name || /[^\x00-\x7f]/.test(provider.name))) provider.name = english;
  }
}

window.preloadProviderManagement = () => {
  if (authorized) loadProviderManagement();
};

async function loadProviderManagement() {
  if (providerManagementLoading) return;
  providerManagementLoading = true;
  providerManagementError = false;
  window.renderProviders();
  const generation = providerManagementGeneration;
  const revision = providerManagementRevision;
  try {
    const value = await providerRequest('/api/providers');
    if (generation !== providerManagementGeneration || revision !== providerManagementRevision) return;
    if (!Array.isArray(value?.providers) || value.fileError) throw new Error('Provider catalog unavailable');
    providerEnglishNames(value);
    providerManagement = value;
    syncGatewayModelsFromProviders(value.providers);
    for (const [key, editor] of providerEditors) {
      if (!editor.dataset.editing) providerEditors.delete(key);
    }
  } catch {
    if (generation !== providerManagementGeneration) return;
    providerManagementError = true;
  } finally {
    if (generation === providerManagementGeneration) {
      providerManagementLoading = false;
      window.renderProviders();
      if (revision !== providerManagementRevision) loadProviderManagement();
    }
  }
}

function providerButton(label, action) {
  const button = document.createElement('button');
  button.type = 'button';
  button.className = 'provider-action';
  button.dataset.i18n = 'ui.' + label;
  button.textContent = providerText(label);
  button.onclick = action;
  return button;
}

function providerMessage(parent, message) {
  let status = parent.querySelector('.provider-action-status');
  if (!status) {
    status = document.createElement('p');
    status.className = 'runtime-note provider-action-status';
    status.setAttribute('role', 'status');
    parent.append(status);
  }
  status.textContent = message;
}

async function providerChange(parent, path, body) {
  if (parent.dataset.busy) return;
  const generation = providerManagementGeneration;
  parent.dataset.busy = 'true';
  parent.querySelectorAll('button').forEach(button => button.disabled = true);
  try {
    await providerRequest(path, body);
    if (generation !== providerManagementGeneration) return;
    providerManagementRevision++;
    for (const [key, editor] of providerEditors) {
      if (editor === parent || !editor.dataset.editing) providerEditors.delete(key);
    }
    await loadProviderManagement();
    if (generation !== providerManagementGeneration) return;
    send('load-providers');
    send('refresh');
  } catch (error) {
    providerMessage(parent, providerErrorText(error));
  } finally {
    delete parent.dataset.busy;
    parent.querySelectorAll('button').forEach(button => button.disabled = false);
  }
}

function providerConfirm(parent, label, action, question = 'provider_remove_confirmation') {
  if (parent.querySelector(':scope > .provider-confirm')) return;
  const confirmation = document.createElement('div');
  confirmation.className = 'provider-actions provider-confirm';
  const text = document.createElement('span');
  text.textContent = providerText(question);
  confirmation.append(text, providerButton(label, action), providerButton('cancel', () => confirmation.remove()));
  parent.append(confirmation);
}

const PROVIDER_REMOVE_SVG = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3 4.5h10M6.5 4.5V3h3v1.5M4.5 4.5l.6 8.5h5.8l.6-8.5M7 7v4M9 7v4"/></svg>';
const PROVIDER_REFRESH_SVG = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M12.5 6.5A4.75 4.75 0 1 0 12.8 9.5M12.5 3v3.5H9"/></svg>';
const PROVIDER_POWER_SVG = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 2.75V8M5 4.6a4.75 4.75 0 1 0 6 0"/></svg>';
const PROVIDER_PLUS_SVG = '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 3.5v9M3.5 8h9"/></svg>';

// A choice list's frame: a small heading over its rows.
function providerChoices(heading) {
  const section = document.createElement('div');
  section.className = 'provider-choices';
  const title = document.createElement('div');
  title.className = 'provider-section-head';
  title.dataset.i18n = 'ui.' + heading;
  title.textContent = providerText(heading);
  section.append(title);
  return section;
}

// One account or key: a radio and its name that pick it, then icon
// buttons (a bin last) that act on it.
function providerChoice({active, off, label, detail, title, pick, icons = [], remove}) {
  const row = document.createElement('div');
  row.className = 'provider-choice';
  row.classList.toggle('active', !!active);
  row.classList.toggle('off', !!off);
  const button = document.createElement('button');
  button.type = 'button';
  button.className = 'provider-choice-pick';
  button.setAttribute('role', 'radio');
  button.setAttribute('aria-checked', String(!!active));
  button.title = title || [label, detail].filter(Boolean).join(' · ');
  const radio = document.createElement('span');
  radio.className = 'provider-choice-radio';
  button.append(radio);
  for (const [text, className] of [[label, 'provider-choice-label'], [detail, 'provider-choice-detail']]) {
    if (!text) continue;
    const span = document.createElement('span');
    span.className = className;
    span.textContent = text;
    button.append(span);
  }
  if (pick) button.onclick = pick;
  row.append(button);
  const iconButton = (svg, label, action) => {
    const icon = document.createElement('button');
    icon.type = 'button';
    icon.className = 'provider-choice-icon';
    icon.title = providerText(label);
    icon.setAttribute('aria-label', icon.title);
    icon.innerHTML = svg;
    icon.onclick = action;
    return icon;
  };
  for (const icon of icons) row.append(iconButton(icon.svg, icon.label, icon.action));
  if (remove) {
    const bin = iconButton(PROVIDER_REMOVE_SVG, 'provider_remove', () => remove(row));
    bin.classList.add('danger');
    row.append(bin);
  }
  return row;
}

// The row that ends a choice list and adds another entry.
function providerChoiceAdd(label, action) {
  const add = document.createElement('button');
  add.type = 'button';
  add.className = 'provider-choice-add';
  add.innerHTML = PROVIDER_PLUS_SVG;
  const text = document.createElement('span');
  text.dataset.i18n = 'ui.' + label;
  text.textContent = providerText(label);
  add.append(text);
  add.onclick = action;
  return add;
}

function appendProviderManagement(detail, key) {
  if (providerEditors.has(key)) { detail.append(providerEditors.get(key)); return; }
  const providers = (providerManagement?.providers || []).filter(item => providerUsageKey(item) === key);
  if (!providers.length) return;
  const editor = document.createElement('div');
  editor.className = 'provider-management';
  providerEditors.set(key, editor);
  for (const provider of providers) {
    // Accounts and API keys read like a choice list: click a row to use it
    // (the filled radio marks the one in use), the icons on its right act
    // on it, and the last row adds another. The provider's own
    // Connect/Disconnect sits with Remove provider at the bottom.
    if (provider.account) {
      const logins = provider.account.logins || [];
      const section = providerChoices('provider_accounts');
      for (const login of logins) {
        const body = {agent:provider.account.agent, user:login.user};
        const icons = [{svg:PROVIDER_REFRESH_SVG, label:'sign_in_again', action:() => providerSignIn(editor, provider.account.agent, login.user)}];
        if (logins.length > 1 || !login.on) icons.push({svg:PROVIDER_POWER_SVG, label:login.on ? 'provider_disconnect' : 'provider_connect', action:() => providerChange(editor, '/api/login/' + (login.on ? 'off' : 'on'), body)});
        const row = providerChoice({
          active: login.active, off: !login.on,
          label: login.user, detail: providerPlanName(login.plan),
          pick: login.active ? null : () => providerChange(editor, '/api/login/switch', body),
          icons,
          remove: row => providerConfirm(row, 'provider_remove', () => providerChange(editor, '/api/login/forget', body)),
        });
        section.append(row);
      }
      section.append(providerChoiceAdd('provider_add_account', () => providerBeginSignIn(editor, provider.account.agent)));
      editor.append(section);
    } else if (provider.preset || (provider.keyList || []).length) {
      const section = providerChoices('provider_api_keys');
      for (const keyInfo of provider.keyList || []) {
        section.append(providerChoice({
          active: keyInfo.active,
          label: keyInfo.name, detail: providerKeyTail(keyInfo.masked) || (keyInfo.name ? '' : keyInfo.id),
          title: [keyInfo.name, keyInfo.masked].filter(Boolean).join(' · '),
          pick: keyInfo.active ? null : () => providerChange(editor, '/api/keys/use', {id:provider.id, ref:keyInfo.id}),
          remove: row => providerConfirm(row, 'provider_remove', () => providerChange(editor, '/api/keys/remove', {id:provider.id, ref:keyInfo.id}), 'provider_remove_key_confirmation'),
        }));
      }
      const slot = document.createElement('div');
      section.append(providerChoiceAdd('provider_add_key', () => {
        if (editor.querySelector('.provider-form')) return;
        providerInput(slot, providerText('provider_api_key'), 'password', async key => {
          if (!key.trim()) throw new Error('Missing key');
          await providerRequest('/api/keys/add', {id:provider.id, name:'', key:key.trim(), protocol:''});
          await providerRefreshAfterChange(editor);
        }, null, 'provider_add_submit');
      }), slot);
      editor.append(section);
    }
    appendProviderModels(editor, provider);
    const remove = document.createElement('div');
    remove.className = 'provider-actions provider-remove';
    remove.append(providerButton(provider.off ? 'provider_connect' : 'provider_disconnect', () => providerChange(editor, '/api/provider/' + (provider.off ? 'on' : 'off'), {id:provider.id})));
    const removeProvider = providerButton('provider_remove_provider', () => providerConfirm(remove, 'provider_remove', () => providerChange(editor, '/api/provider/delete', {id:provider.id}), provider.account ? 'provider_remove_account_provider_confirmation' : 'provider_remove_provider_confirmation'));
    removeProvider.classList.add('danger');
    remove.append(removeProvider);
    editor.append(remove);
  }
  detail.append(editor);
}

// The models Magpie exposes for a provider, as its editor lists them.
// Choosing models stays in Magpie: its save replaces every setting at once.
function appendProviderModels(editor, provider) {
  const models = (provider.models || []).filter(model => model.on);
  if (!models.length) return;
  const wrap = document.createElement('div');
  wrap.className = 'provider-models';
  const toggle = providerButton('provider_models_toggle', null);
  const label = () => {
    toggle.textContent = providerText('provider_models_toggle').replace('{count}', models.length);
    toggle.setAttribute('aria-expanded', String(providerModelsOpen.has(provider.id)));
  };
  delete toggle.dataset.i18n;
  const list = document.createElement('ul');
  list.className = 'provider-model-list';
  for (const model of models) {
    const item = document.createElement('li');
    item.textContent = model.name && model.name !== model.id ? `${model.name} · ${model.id}` : model.id;
    item.title = item.textContent;
    list.append(item);
  }
  list.hidden = !providerModelsOpen.has(provider.id);
  toggle.onclick = () => {
    if (providerModelsOpen.has(provider.id)) providerModelsOpen.delete(provider.id); else providerModelsOpen.add(provider.id);
    list.hidden = !providerModelsOpen.has(provider.id);
    label();
  };
  label();
  wrap.append(toggle, list);
  editor.append(wrap);
}

async function providerRefreshAfterChange(changed) {
  providerManagementRevision++;
  if (changed) delete changed.dataset.editing;
  for (const [key, editor] of providerEditors) {
    if (editor === changed || !editor.dataset.editing) providerEditors.delete(key);
  }
  await loadProviderManagement();
  send('load-providers');
  send('refresh');
}

function providerInput(parent, title, type, submit, options, submitLabel = 'continue') {
  const owner = parent.closest?.('.provider-management') || parent;
  parent.dataset.editing = 'true';
  owner.dataset.editing = 'true';
  const form = document.createElement('form');
  form.className = 'provider-form';
  const label = document.createElement('label');
  label.textContent = title;
  const input = document.createElement(options ? 'select' : 'input');
  if (options) {
    for (const choice of options) {
      const option = document.createElement('option');
      option.value = choice.value; option.textContent = choice.label;
      input.append(option);
    }
  } else { input.type = type; input.autocomplete = 'off'; }
  label.append(input);
  const button = providerButton(submitLabel, null);
  button.type = 'submit';
  form.append(label, button, providerButton('cancel', () => {
    if (parent.classList.contains('provider-signin') && !parent.dataset.running) {
      const owner = parent.closest('.provider-management');
      if (owner) delete owner.dataset.editing;
      parent.remove();
    } else { form.remove(); delete parent.dataset.editing; delete owner.dataset.editing; }
  }));
  form.onsubmit = async event => {
    event.preventDefault();
    button.disabled = true;
    try { await submit(input.value); input.value = ''; form.remove(); }
    catch (error) { providerMessage(form, providerErrorText(error)); }
    finally { button.disabled = false; }
  };
  parent.append(form);
  input.focus({preventScroll:true});
}

function providerSignIn(parent, agent, user = '', onDone = null, site = '') {
  if (parent.querySelector('.provider-signin')) return;
  parent.dataset.editing = 'true';
  const box = document.createElement('div');
  box.className = 'provider-signin';
  parent.append(box);
  const cancel = () => { box.remove(); delete parent.dataset.editing; };
  const plugin = providerManagement?.plugins?.find(item => item.id === agent);
  if (plugin) {
    const methods = plugin.methods || [];
    const begin = async (method, spec) => {
      box.replaceChildren(providerButton('cancel', cancel));
      try { await providerPluginPrompt(box, plugin.pid, method, spec, {}, user, {}, onDone); }
      catch (error) { providerMessage(box, providerErrorText(error)); }
    };
    if (methods.length === 1) { begin(0, methods[0]); return; }
    for (const [method, spec] of methods.entries()) {
      const button = providerButton('sign_in', () => begin(method, spec));
      button.textContent = spec.labels?.[language] || spec.label;
      delete button.dataset.i18n;
      box.append(button);
    }
  } else {
    const body = {agent, user, linkOnly:true};
    if (site) body.site = site;
    providerRequest('/api/signin', body).then(state => providerFollowSignIn(box, state, onDone)).catch(error => providerMessage(box, providerErrorText(error)));
  }
  box.append(providerButton('cancel', cancel));
}

// Magpie's subscriptions, as its Add sheet lists them (app.js SUBS): the
// agent Magpie signs in to, the plans it takes, a risk note where Magpie
// shows one before the first account, and the sites asked first.
const PROVIDER_SUBSCRIPTIONS = [
  {agent:'claude', name:'Claude', icon:'claude', plans:'Pro · Max · Team', risk:true},
  {agent:'codex', name:'ChatGPT', icon:'openai', plans:'Plus · Pro · Business'},
  {agent:'chatgpt-api', name:'ChatGPT API', icon:'openai', plans:'Plus · Pro · Business'},
  {agent:'cursor', name:'Cursor', icon:'cursor', plans:'Pro · Ultra · Teams', single:true},
  {agent:'grok', name:'Grok', icon:'xai', plans:'SuperGrok · X Premium+'},
  {agent:'copilot', name:'Copilot', icon:'copilot', plans:'Free · Education · Pro · Pro+ · Max · Business · Enterprise'},
  {agent:'zcode', name:'ZCode (GLM Coding Plan)', icon:'zcode', plans:'Lite · Pro · Max · Team', sites:[['zai', 'Z.ai'], ['bigmodel', 'BigModel']]},
  {agent:'workbuddy', name:'WorkBuddy (CodeBuddy)', icon:'workbuddy', plans:'Free · Pro', risk:true},
  {agent:'workbuddy-ai', name:'WorkBuddy AI', icon:'workbuddy', plans:'Free · Pro', risk:true},
  {agent:'commandcode-plan', name:'Command Code', icon:'commandcode', plans:'Go · Pro · GOAT · Max · Ultra', risk:true},
  {agent:'qoder', name:'Qoder', icon:'qoder', plans:'Pro', risk:true},
  {agent:'qoder-cn', name:'Qoder CN', icon:'qoder', plans:'Pro', risk:true},
  {agent:'devin', name:'Devin', icon:'devin', plans:'Pro · Enterprise'},
  {agent:'zed', name:'Zed', icon:'zed', plans:'Pro · Student · Business', risk:true},
  {agent:'factory', name:'Factory', icon:'factory', plans:'Pro · Plus · Max', risk:true},
  {agent:'mimo-app', name:'Xiaomi MiMo', icon:'mimo', plans:'Free · Starter · Plus · Pro · Ultra', risk:true},
  {agent:'kiro', name:'Kiro', icon:'kiro', plans:'Free · Pro · Pro+ · Power'},
  {agent:'gemini', name:'Gemini CLI', icon:'gemini', plans:'Code Assist Standard · Enterprise'},
  {agent:'antigravity', name:'Antigravity', icon:'agy', plans:'Google AI Pro · Ultra · free', risk:true},
];
const providerMovedSub = agent => (providerManagement?.onPlugins || []).includes(agent);
const providerDeprecatedSub = agent => (providerManagement?.movable || []).includes(agent) && !providerMovedSub(agent);
const providerHasLogins = agent => (providerManagement?.providers || []).some(item => item.account?.agent === agent && item.account.logins?.length);
const providerUnusedSub = agent => providerDeprecatedSub(agent) && !(providerManagement?.providers || []).some(item => item.account?.agent === agent);
const providerReplacedSub = agent => providerDeprecatedSub(agent) && (providerManagement?.plugins || []).some(item => item.pid === agent);

// providerBeginSignIn adds an account as Magpie's startSignIn does: the
// risk note before a first account, a site where there are two, then the
// plugin's or Magpie's own sign-in.
function providerBeginSignIn(host, agent, onDone = null) {
  if (host.querySelector('.provider-signin')) return;
  const sub = PROVIDER_SUBSCRIPTIONS.find(item => item.agent === agent);
  const plugin = providerManagement?.plugins?.find(item => item.id === agent);
  const ask = (question, choices) => {
    host.dataset.editing = 'true';
    const box = document.createElement('div');
    box.className = 'provider-signin';
    const text = document.createElement('p');
    text.className = 'runtime-note';
    text.textContent = question;
    box.append(text);
    const actions = document.createElement('div');
    actions.className = 'provider-actions';
    for (const [label, run] of choices) {
      const button = providerButton('continue', () => { box.remove(); delete host.dataset.editing; run(); });
      button.textContent = label;
      delete button.dataset.i18n;
      actions.append(button);
    }
    actions.append(providerButton('cancel', () => { box.remove(); delete host.dataset.editing; }));
    box.append(actions);
    host.append(box);
  };
  const sites = () => {
    if (sub?.sites && !plugin) ask(providerText('provider_choose_site'), sub.sites.map(([site, label]) => [label, () => providerSignIn(host, agent, '', onDone, site)]));
    else providerSignIn(host, agent, '', onDone);
  };
  if (sub?.risk && !providerHasLogins(agent)) ask(providerText('provider_risk_note').replace('{name}', sub.name), [[providerText('provider_risk_accept'), sites]]);
  else sites();
}

async function providerPluginPrompt(box, provider, method, spec, inputs, user, answer = {}, onDone = null) {
  const result = await providerRequest('/api/plugin-signin/prompt', {provider, method, inputs, ...answer});
  if (!box.isConnected) return;
  if (result.prompt) {
    const prompt = result.prompt;
    providerInput(box, prompt.messages?.[language] || prompt.message, prompt.type === 'password' ? 'password' : 'text', value => providerPluginPrompt(box, provider, method, spec, result.inputs, user, {key:prompt.key, value}, onDone), prompt.type === 'select' ? prompt.options : null);
  } else {
    const begin = async key => providerFollowSignIn(box, await providerRequest('/api/plugin-signin', {provider, method, inputs:result.inputs, user, key}), onDone);
    if (spec.type === 'api' && !spec.keyless && !spec.keyAsked) providerInput(box, spec.placeholder || providerText('provider_api_key'), 'password', begin);
    else await begin('');
  }
}

async function providerFollowSignIn(box, initial, onDone = null) {
  if (!box.isConnected) {
    if (initial.id) await providerRequest('/api/signin/' + encodeURIComponent(initial.id) + '/cancel', {});
    return;
  }
  const flow = {stopped:false};
  box.dataset.running = 'true';
  providerFlows.add(flow);
  let state = initial;
  let opened = '';
  let callback = false;
  const generation = providerManagementGeneration;
  const cancel = providerButton('cancel', async () => {
    flow.stopped = true;
    try { if (state.id) await providerRequest('/api/signin/' + encodeURIComponent(state.id) + '/cancel', {}); }
    catch (error) { providerMessage(box, providerErrorText(error)); }
    const parent = box.closest('.provider-management');
    if (parent) delete parent.dataset.editing;
    box.remove();
  });
  box.replaceChildren(cancel);
  try {
    while (!flow.stopped && generation === providerManagementGeneration) {
      if (state.state === 'done') {
        box.replaceChildren();
        providerManagementRevision++;
        const parent = box.closest('.provider-management');
        if (parent) delete parent.dataset.editing;
        await loadProviderManagement();
        send('load-providers');
        send('refresh');
        if (opened) send('provider-complete');
        if (onDone) onDone(state);
        return;
      }
      if (state.state === 'failed' || state.state === 'canceled') {
        const reason = typeof state.error === 'string' && state.error.trim() ? state.error.trim() : providerText('provider_action_failed');
        providerMessage(box, reason);
        return;
      }
      providerMessage(box, [providerText('provider_authorize'), state.code, state.instructions].filter(Boolean).join(' '));
      if (state.url?.startsWith('https://') && opened !== state.url) {
        opened = state.url;
        send('provider-open:' + state.url);
        box.append(providerButton('open_again', () => send('provider-open:' + state.url)));
      }
      if (!callback && (state.pasteCallback || state.pasteCode || state.pasteKey)) {
        callback = true;
        providerInput(box, providerText('provider_callback'), state.pasteKey ? 'password' : 'text', value => providerRequest('/api/signin/' + encodeURIComponent(state.id) + '/callback', {url:value}));
      }
      if (!state.id) throw new Error('Missing sign-in');
      await new Promise(resolve => setTimeout(resolve, 2000));
      if (flow.stopped || generation !== providerManagementGeneration) return;
      state = await providerRequest('/api/signin/' + encodeURIComponent(state.id));
    }
  } catch (error) {
    if (!flow.stopped && generation === providerManagementGeneration) providerMessage(box, providerErrorText(error));
  } finally { providerFlows.delete(flow); }
}

// The Add sheet, after Magpie's Providers → Add a provider: subscriptions
// signed in to, plugins' providers, vendors and relays added with a key,
// and accounts removed from Magpie that are still signed in.
let providerAddOpen = false;
let providerAddSheet = null;
let providerAddQuery = '';
const providerModelsOpen = new Set();
// Agents send the user here when the cloud computer has no model (FEN-1182).
window.openProviderAdd = () => {
  if (typeof tab === 'function') tab('providers');
  providerAddOpen = true;
  window.renderProviders?.();
  document.querySelector('.provider-add-sheet input.provider-find')?.focus({preventScroll:true});
};

function providerAddIcon(name) {
  const key = String(name || '').replace(/-color$/, '');
  const spec = gatewayProviderIconSpec(key);
  if (spec.src) return window.createAgentIcon(spec.src);
  const icon = document.createElement('span');
  icon.className = 'provider-placeholder';
  icon.innerHTML = GENERIC_PROVIDER_SVG;
  return icon;
}

function providerAddTile(iconName, name, title, added, count, action) {
  const tile = document.createElement('button');
  tile.type = 'button';
  tile.className = 'provider-tile' + (added ? ' added' : '');
  tile.title = title;
  const label = document.createElement('span');
  label.className = 'provider-tile-name';
  label.textContent = name;
  tile.append(providerAddIcon(iconName), label);
  if (added) {
    const mark = document.createElement('span');
    mark.className = 'provider-tile-added';
    mark.setAttribute('aria-label', providerText('provider_added'));
    tile.append(mark);
    if (count > 1) {
      const number = document.createElement('span');
      number.className = 'provider-tile-count';
      number.textContent = count;
      tile.append(number);
    }
  }
  tile.onclick = action;
  return tile;
}

function providerAddSection(parent, title, hint) {
  const head = document.createElement('div');
  head.className = 'provider-kind';
  const name = document.createElement('b');
  name.textContent = providerText(title);
  head.append(name);
  if (hint) {
    const note = document.createElement('span');
    note.textContent = providerText(hint);
    head.append(note);
  }
  const grid = document.createElement('div');
  grid.className = 'provider-tiles';
  const flow = document.createElement('div');
  flow.className = 'provider-add-flow';
  parent.append(head, grid, flow);
  return {grid, flow};
}

// Only presets Magpie adds from a key alone: endpoints, Vertex AI, local
// servers and another computer's Magpie need its full editor.
function providerKeyPreset(preset) {
  // Magpie's sponsors (kind "partner") are never listed: Fennec doesn't advertise for Magpie (#3855)
  if (!['vendor', 'relay'].includes(preset.kind)) return false;
  if (preset.endpoint || preset.vertex || preset.id === 'remote-magpie') return false;
  return Boolean(preset.chat || preset.responses || preset.anthropic || preset.gemini);
}

function providerAddKeyForm(flow, presets, preferred = null) {
  if (flow.querySelector('.provider-signin, .provider-form')) return;
  flow.replaceChildren();
  let preset = (preferred && !preferred.added && preferred) || presets.find(item => !item.added) || presets[0];
  const box = document.createElement('div');
  box.className = 'provider-signin';
  const title = document.createElement('div');
  title.className = 'provider-account';
  title.textContent = preset.name;
  box.append(title);
  if (presets.length > 1) {
    const regions = document.createElement('div');
    regions.className = 'provider-actions provider-regions';
    presets.forEach((item, index) => {
      const button = providerButton(index ? 'provider_region_china' : 'provider_region_global', () => {
        preset = item;
        title.textContent = item.name;
        regions.querySelectorAll('button').forEach(other => other.setAttribute('aria-pressed', String(other === button)));
      });
      button.disabled = item.added;
      button.setAttribute('aria-pressed', String(item === preset));
      regions.append(button);
    });
    box.append(regions);
  }
  flow.append(box);
  providerInput(box, preset.keyHint || providerText('provider_api_key'), 'password', async key => {
    if (!key.trim() && !preset.noKey) throw new Error('Missing key');
    await providerRequest('/api/provider/save', {id:preset.id, name:preset.name, preset:preset.id, key:key.trim(), models:[], headers:{}, new:true});
    providerAddFinished(item => item.preset === preset.id || item.id === preset.id);
  }, null, 'provider_add_submit');
}

function providerAddFinished(match) {
  providerAddOpen = false;
  providerAddSheet = null;
  providerAddQuery = '';
  providerManagementRevision++;
  loadProviderManagement().then(() => {
    const added = (providerManagement?.providers || []).find(match);
    if (added) expandedProviders.add(providerUsageKey(added));
    window.renderProviders();
    document.querySelector(`#provider-list [data-provider="${CSS.escape(added ? providerUsageKey(added) : '')}"]`)?.scrollIntoView({block:'nearest'});
  });
  send('load-providers');
  send('refresh');
}

function providerOpenExisting(match) {
  const existing = (providerManagement?.providers || []).find(match);
  providerAddOpen = false;
  providerAddSheet = null;
  if (existing) expandedProviders.add(providerUsageKey(existing));
  window.renderProviders();
  if (existing) document.querySelector(`#provider-list [data-provider="${CSS.escape(providerUsageKey(existing))}"]`)?.scrollIntoView({block:'nearest'});
}

function drawProviderAdd(sheet, searching = false) {
  const tiles = sheet.querySelector('.provider-add-tiles');
  if (tiles.querySelector(searching ? '.provider-signin[data-running]' : '.provider-signin, .provider-form')) return;
  delete sheet.dataset.editing;
  tiles.replaceChildren();
  const query = providerAddQuery.trim().toLowerCase();
  // Every word typed must appear somewhere in the item, so "minimax cn"
  // finds MiniMax (China) through its id minimax-cn.
  const terms = query.split(/\s+/).filter(Boolean);
  const matches = (...words) => {
    const text = words.map(word => String(word || '').toLowerCase()).join(' ');
    return terms.every(term => text.includes(term));
  };
  const providers = providerManagement?.providers || [];
  const plugins = providerManagement?.plugins || [];
  let any = false;
  const localAgents = (localProviderImports?.agents || []).filter(item => matches(item.name, item.agent, item.account, ...(item.providers || [])));
  const showMagpieImport = localProviderImports?.magpie?.installed === true && matches('magpie', ...(localProviderImports.magpie.providers || []));
  if (localAgents.length || showMagpieImport) {
    any = true;
    const {grid, section} = providerAddSection(tiles, 'provider_kind_local_import', 'provider_kind_local_import_hint');
    for (const item of localAgents) {
      const busy = localProviderImportsBusy === 'agent:' + item.agent;
      const tip = [item.account, item.imported ? providerText('provider_imported') : ''].filter(Boolean).join(' · ');
      const tile = providerAddTile(item.agent, item.name, tip, item.imported, 1, () => {
        if (localProviderImportsBusy) return;
        localProviderImportsBusy = 'agent:' + item.agent;
        localProviderImportsError = '';
        send('local-provider-imports:' + JSON.stringify({action: 'import_agent', agent: item.agent}));
        drawProviderAdd(sheet);
      });
      tile.disabled = !!localProviderImportsBusy;
      if (busy) {
        const badge = document.createElement('span');
        badge.className = 'provider-tile-action';
        badge.textContent = providerText('provider_importing');
        tile.append(badge);
      }
      grid.append(tile);
    }
    if (showMagpieImport) {
      const busy = localProviderImportsBusy === 'magpie';
      const magpie = localProviderImports.magpie;
      const tile = providerAddTile('magpie', providerText('provider_import_magpie'), providerText('provider_import_magpie_hint'), !!(magpie.imported && magpie.count > 0), 1, () => {
        if (localProviderImportsBusy) return;
        localProviderImportsBusy = 'magpie';
        localProviderImportsError = '';
        send('local-provider-imports:' + JSON.stringify({action: 'import_magpie'}));
        drawProviderAdd(sheet);
      });
      tile.disabled = !!localProviderImportsBusy;
      if (busy) {
        const badge = document.createElement('span');
        badge.className = 'provider-tile-action';
        badge.textContent = providerText('provider_importing');
        tile.append(badge);
      }
      grid.append(tile);
    }
    if (localProviderImportsError) providerMessage(section, localProviderImportsError);
  }
  const subscribed = agent => {
    const have = providers.find(item => item.account?.agent === agent);
    return have ? (have.account.logins?.length || 1) : 0;
  };
  const subscriptionTile = (flow, sub) => {
    const count = subscribed(sub.agent);
    const title = [providerText('provider_subscription_title').replace('{name}', sub.name), sub.plans, count ? providerText(sub.single ? 'provider_tile_switch' : 'provider_tile_add_another') : ''].filter(Boolean).join(' · ');
    return providerAddTile(sub.icon, sub.name, title, count > 0, sub.single ? 1 : count, () => {
      if (flow.querySelector('.provider-signin, .provider-form')) return;
      flow.replaceChildren();
      providerBeginSignIn(flow, sub.agent, () => providerAddFinished(item => item.account?.agent === sub.agent));
    });
  };
  const subscriptions = PROVIDER_SUBSCRIPTIONS.filter(sub => !(providerReplacedSub(sub.agent) || providerUnusedSub(sub.agent)) && matches(sub.name, sub.agent, sub.plans));
  if (subscriptions.length) {
    any = true;
    const {grid, flow} = providerAddSection(tiles, 'provider_kind_subscriptions', 'provider_kind_subscriptions_hint');
    for (const sub of subscriptions) grid.append(subscriptionTile(flow, sub));
  }
  const plugged = plugins.filter(item => !(providerMovedSub(item.id) && PROVIDER_SUBSCRIPTIONS.some(sub => sub.agent === item.id)) && matches(item.name, item.id, item.spec));
  if (plugged.length) {
    any = true;
    const {grid, flow} = providerAddSection(tiles, 'provider_kind_plugins', 'provider_kind_plugins_hint');
    for (const item of plugged) grid.append(subscriptionTile(flow, {agent:item.id, name:item.name, icon:item.icon || item.pid, plans:item.spec, single:item.single}));
  }
  const removed = (providerManagement?.excluded || []).filter(item => item.quiet && item.provider && matches(item.agentName, item.agent));
  if (removed.length) {
    any = true;
    const {grid} = providerAddSection(tiles, 'provider_kind_removed', 'provider_kind_removed_hint');
    for (const item of removed) {
      const tile = providerAddTile(item.agentIcon || item.agent, item.agentName, providerText('provider_add_back_title'), false, 0, () => {
        if (tile.disabled) return;
        tile.disabled = true;
        providerRequest('/api/provider/show', {id:item.provider})
          .then(() => providerAddFinished(found => found.id === item.provider))
          .catch(error => { tile.disabled = false; providerMessage(grid.parentElement, providerErrorText(error)); });
      });
      const back = document.createElement('span');
      back.className = 'provider-tile-action';
      back.textContent = providerText('provider_add_back');
      tile.append(back);
      grid.append(tile);
    }
  }
  const presets = (providerManagement?.presets || []).filter(providerKeyPreset);
  const chinaOf = preset => presets.find(item => item.id === preset.id + '-cn');
  const globalOf = preset => preset.id.endsWith('-cn') && presets.find(item => item.id === preset.id.slice(0, -3));
  const presetMatches = preset => matches(preset.name, preset.short, preset.id, preset.chat || preset.responses || preset.anthropic);
  for (const [kind, title, hint] of [['vendor', 'provider_kind_vendors', 'provider_kind_vendors_hint'], ['relay', 'provider_kind_relays', 'provider_kind_relays_hint']]) {
    const rows = presets.filter(preset => preset.kind === kind && !globalOf(preset))
      .map(preset => [preset, chinaOf(preset)].filter(Boolean))
      .filter(pair => pair.some(presetMatches));
    if (!rows.length) continue;
    any = true;
    const {grid, flow} = providerAddSection(tiles, title, hint);
    for (const pair of rows) {
      const [preset] = pair;
      const added = pair.every(item => item.added);
      const title = added ? providerText('provider_already_added').replace('{name}', preset.name) : [preset.name, (preset.chat || preset.responses || preset.anthropic || '').replace(/^https?:\/\//, '').split('/')[0]].join(' · ');
      grid.append(providerAddTile(preset.icon, (preset.short || preset.name).replace(/\s*[(（][^()（）]*[)）]\s*$/, ''), title, pair.some(item => item.added), 1, () => {
        if (added) providerOpenExisting(item => pair.some(found => item.preset === found.id || item.id === found.id));
        // A search only the China preset answers opens on China.
        else providerAddKeyForm(flow, pair, pair[1] && query && !presetMatches(pair[0]) && presetMatches(pair[1]) ? pair[1] : null);
      }));
    }
  }
  if (!any) {
    const none = document.createElement('p');
    none.className = 'runtime-note';
    none.textContent = providerText('provider_add_none').replace('{query}', providerAddQuery.trim());
    tiles.append(none);
  }
}

function appendProviderAdd(list) {
  if (!providerManagement) return;
  const row = document.createElement('div');
  row.className = 'provider-row provider-add-row';
  const head = document.createElement('button');
  head.type = 'button';
  head.className = 'agent-head provider-head provider-add-head';
  head.setAttribute('aria-expanded', String(providerAddOpen));
  const plus = document.createElement('span');
  plus.className = 'provider-placeholder provider-add-plus';
  plus.innerHTML = '<svg viewBox="0 0 20 20" aria-hidden="true"><path d="M10 4.5v11M4.5 10h11"/></svg>';
  const name = document.createElement('span');
  name.className = 'agent-name';
  name.textContent = providerText(providerCount() ? 'provider_add' : 'provider_add_first');
  head.append(plus, name);
  head.onclick = () => {
    if (providerAddOpen && providerAddSheet?.querySelector('.provider-signin[data-running]')) return;
    providerAddOpen = !providerAddOpen;
    if (!providerAddOpen) { providerAddSheet = null; providerAddQuery = ''; }
    else window.loadLocalProviderImports?.(true);
    window.renderProviders();
    if (providerAddOpen) document.querySelector('.provider-add-sheet input.provider-find')?.focus({preventScroll:true});
  };
  row.append(head);
  if (providerAddOpen) {
    if (!providerAddSheet) {
      const sheet = document.createElement('div');
      sheet.className = 'provider-management provider-add-sheet';
      const find = document.createElement('input');
      find.type = 'search';
      find.className = 'provider-find';
      find.placeholder = providerText('provider_find');
      find.setAttribute('aria-label', providerText('provider_find'));
      find.autocomplete = 'off';
      find.spellcheck = false;
      find.value = providerAddQuery;
      find.oninput = () => { providerAddQuery = find.value; drawProviderAdd(sheet, true); };
      find.onkeydown = event => {
        if (event.key !== 'Escape') return;
        event.preventDefault();
        event.stopPropagation();
        if (find.value) { find.value = providerAddQuery = ''; drawProviderAdd(sheet, true); }
        else head.onclick();
      };
      const tiles = document.createElement('div');
      tiles.className = 'provider-add-tiles';
      sheet.append(find, tiles);
      providerAddSheet = sheet;
    }
    drawProviderAdd(providerAddSheet);
    row.append(providerAddSheet);
  }
  list.append(row);
}

function syncGatewayModelsFromProviders(providers) {
  if (!Array.isArray(providers) || typeof window.renderModelCatalog !== 'function') return;
  if (typeof gatewayModels !== 'undefined' && Array.isArray(gatewayModels) && gatewayModels.length > 0) return;
  const models = [];
  const catalog = [];
  for (const provider of providers) {
    if (!provider || provider.off || !provider.id) continue;
    const group = provider.name || provider.id;
    const account = provider.account?.user || '';
    for (const model of provider.models || []) {
      if (!model?.on || !model.id) continue;
      const id = model.id.includes('/') ? model.id : `${provider.id}/${model.id}`;
      models.push(id);
      catalog.push({id, name:model.name || model.id, group, provider:provider.id, account});
    }
  }
  if (models.length) window.renderModelCatalog(models, catalog);
}

function providerCount() {
  return (providerManagement?.providers || []).length;
}

// Local provider imports: signed-in native agents on this Mac and (only when
// installed) local Magpie. Names and accounts only, never credential values.
let localProviderImports = null;
let localProviderImportsRequested = false;
let localProviderImportsBusy = '';
let localProviderImportsError = '';
window.loadLocalProviderImports = (force = false) => {
  if (!authorized || (localProviderImportsRequested && !force)) return;
  localProviderImportsRequested = true;
  send('local-provider-imports:' + JSON.stringify({action: 'list'}));
};
window.getLocalSignedInAgentIds = () => new Set((localProviderImports?.agents || []).map(item => item.agent));
window.localProviderImportsResponse = value => {
  localProviderImportsBusy = '';
  if (value && Array.isArray(value.agents)) {
    localProviderImports = value;
    localProviderImportsError = '';
    if (value.imported_agent || value.imported_magpie) {
      providerManagementRevision++;
      loadProviderManagement().then(() => window.renderProviders?.());
      send('load-providers');
      send('refresh');
    }
    if (typeof window.renderAgents === 'function' && typeof detectedAgents !== 'undefined') window.renderAgents(detectedAgents);
  } else {
    localProviderImportsRequested = false;
    localProviderImportsError = typeof value?.error === 'string' ? value.error : providerText('provider_action_failed');
  }
  if (providerAddOpen && providerAddSheet) drawProviderAdd(providerAddSheet);
};
window.resetLocalProviderImports = () => {
  localProviderImports = null;
  localProviderImportsRequested = false;
  localProviderImportsBusy = '';
  localProviderImportsError = '';
};
window.loadProvidersAfterChange = () => {
  providerManagementRevision++;
  loadProviderManagement().then(() => window.renderProviders?.());
  send('load-providers');
};

// Provider sync consent. The daemon copies to the cloud computer only the
// providers its agents use, of those the owner allowed (cloud.credentials).
// Names and hosts only reach this page, never a credential value.
let cloudCredentials = null;
let cloudCredentialsRequested = false;
let cloudCredentialsBusy = '';
let cloudCredentialsError = '';
const CLOUD_PROVIDER_ALIASES = {claude:'anthropic','claude-code':'anthropic',codex:'openai','openai-codex':'openai',chatgpt:'openai',agy:'google',antigravity:'google',gemini:'google','google-gemini':'google',grok:'xai','x-ai':'xai',azure:'azure-openai','azure-openai-responses':'azure-openai',bedrock:'amazon-bedrock',aws:'amazon-bedrock'};
const CLOUD_PROVIDER_NAMES = {anthropic:'Anthropic',openai:'OpenAI',google:'Google',xai:'xAI',cursor:'Cursor','kimi-code':'Kimi Code',moonshot:'Moonshot',zai:'Z.ai',openrouter:'OpenRouter',groq:'Groq',mistral:'Mistral','azure-openai':'Azure OpenAI','amazon-bedrock':'Amazon Bedrock',deepseek:'DeepSeek',devin:'Devin'};
const cloudProviderId = id => { const value = String(id || '').toLowerCase().replace(/^(plugin|managed):/, ''); return CLOUD_PROVIDER_ALIASES[value] || value; };
const cloudProviderName = id => CLOUD_PROVIDER_NAMES[id] || id;
function cloudAgentName(id) {
  if (id === 'magpie') return providerText('providers');
  const agent = (typeof detectedAgents !== 'undefined' ? detectedAgents : []).find(item => item.id === id);
  return agent ? agent.name.split(' / ')[0] : id;
}
function cloudCredentialItems(items) {
  return (items || []).map(item => {
    if (item === 'api_key') return translate('[[i18n:ui.cloud_credentials_item_api_key]]');
    if (item === 'sign_in') return translate('[[i18n:ui.cloud_credentials_item_sign_in]]');
    if (item.startsWith('endpoint:')) return translate('[[i18n:ui.cloud_credentials_item_endpoint]]').replace('{host}', item.slice(9));
    if (item.startsWith('env:')) return translate('[[i18n:ui.cloud_credentials_item_env]]').replace('{name}', item.slice(4));
    return item;
  }).join(', ');
}
window.loadCloudCredentials = (force = false) => {
  if (!authorized || (cloudCredentialsRequested && !force)) return;
  cloudCredentialsRequested = true;
  send('cloud-credentials:' + JSON.stringify({action: 'get'}));
};
function cloudCredentialsAction(action, providers) {
  if (cloudCredentialsBusy) return;
  cloudCredentialsBusy = action + ':' + providers.join(',');
  cloudCredentialsError = '';
  send('cloud-credentials:' + JSON.stringify({action, providers}));
  cloudCredentialsRender();
}
function cloudCredentialsRender() {
  if (typeof window.renderAgents === 'function' && typeof detectedAgents !== 'undefined') window.renderAgents(detectedAgents);
  if (document.querySelector('#providers') && !document.querySelector('#providers').hidden) window.renderProviders?.();
}
window.cloudCredentialsResponse = value => {
  cloudCredentialsBusy = '';
  if (value && Array.isArray(value.providers)) { cloudCredentials = value; cloudCredentialsError = ''; }
  else { cloudCredentialsRequested = false; cloudCredentialsError = typeof value?.error === 'string' ? value.error : providerText('provider_action_failed'); }
  cloudCredentialsRender();
};
window.resetCloudCredentials = () => { cloudCredentials = null; cloudCredentialsRequested = false; cloudCredentialsBusy = ''; cloudCredentialsError = ''; };

function cloudCredentialStatus(parent) {
  const status = document.createElement('p');
  status.className = 'cloud-consent-status';
  status.setAttribute('role', 'status');
  // Reserved line: a message or a removal still pending never moves the controls.
  status.textContent = cloudCredentialsError || (cloudCredentials?.removal === 'pending' ? translate('[[i18n:ui.cloud_credentials_removal_pending]]') : ' ');
  parent.append(status);
}

// The agent card's question when a cloud agent uses a provider whose
// credentials on this Mac are not allowed.
window.appendCloudConsent = (detail, agentID, route) => {
  if (!cloudCredentials?.reviewed) return;
  const routed = route?.status === 'consent_required' && route.model ? cloudProviderId(route.model.split('/')[0]) : '';
  const waiting = (cloudCredentials.providers || []).filter(item => item.in_use && !item.allowed && item.items?.length && (item.agents.includes(agentID) || item.provider === routed));
  for (const item of waiting) {
    const box = document.createElement('div');
    box.className = 'cloud-consent';
    const title = document.createElement('div');
    title.className = 'cloud-consent-title';
    title.textContent = translate('[[i18n:ui.cloud_credentials_allow_title]]').replace('{provider}', cloudProviderName(item.provider));
    const note = document.createElement('p');
    note.className = 'cloud-consent-note';
    note.textContent = translate('[[i18n:ui.cloud_credentials_allow_note]]').replace('{items}', cloudCredentialItems(item.items));
    const actions = document.createElement('div');
    actions.className = 'cloud-consent-actions';
    const allow = document.createElement('button');
    allow.type = 'button';
    allow.className = 'cloud-consent-allow';
    allow.textContent = translate('[[i18n:ui.cloud_credentials_allow]]');
    allow.disabled = !!cloudCredentialsBusy;
    allow.onclick = event => { event.stopPropagation(); cloudCredentialsAction('allow', [item.provider]); };
    actions.append(allow);
    box.append(title, note, actions);
    cloudCredentialStatus(box);
    detail.append(box);
  }
};

// What the cloud computer may hold of this Mac's credentials, with Revoke,
// which removes the copy there. Not shown anywhere at the moment: it left the
// Models tab and waits for its new place.
window.appendCloudCredentialSection = list => {
  if (!authorized) return;
  window.loadCloudCredentials();
  const providers = (cloudCredentials?.providers || []).filter(item => item.allowed || (item.in_use && item.items?.length));
  if (!providers.length) return;
  const section = document.createElement('div');
  section.className = 'cloud-consent-section';
  const heading = document.createElement('div');
  heading.className = 'cloud-consent-heading';
  heading.textContent = translate('[[i18n:ui.cloud_credentials_section]]');
  const note = document.createElement('p');
  note.className = 'cloud-consent-note';
  note.textContent = translate('[[i18n:ui.cloud_credentials_section_note]]');
  section.append(heading, note);
  for (const item of providers) {
    const row = document.createElement('div');
    row.className = 'cloud-consent-row';
    const text = document.createElement('span');
    text.className = 'cloud-consent-choice-text';
    const name = document.createElement('strong');
    name.textContent = cloudProviderName(item.provider);
    const detail = document.createElement('span');
    const parts = [];
    if (item.items?.length) parts.push(cloudCredentialItems(item.items));
    if (item.agents?.length) parts.push(translate('[[i18n:ui.cloud_credentials_used_by]]').replace('{agents}', item.agents.map(cloudAgentName).join(', ')));
    if (!item.allowed) parts.push(translate('[[i18n:ui.cloud_credentials_not_allowed]]'));
    detail.textContent = parts.join(' · ');
    text.append(name, detail);
    const busy = cloudCredentialsBusy.endsWith(':' + item.provider);
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'provider-action cloud-consent-row-action';
    button.textContent = item.allowed ? translate('[[i18n:ui.cloud_credentials_revoke]]') : translate('[[i18n:ui.cloud_credentials_allow]]');
    button.disabled = !!cloudCredentialsBusy;
    button.setAttribute('aria-busy', String(busy));
    button.onclick = () => {
      if (!item.allowed) { cloudCredentialsAction('allow', [item.provider]); return; }
      providerConfirm(row, 'cloud_credentials_revoke', () => cloudCredentialsAction('revoke', [item.provider]), 'cloud_credentials_revoke_confirmation');
    };
    row.append(text, button);
    section.append(row);
  }
  cloudCredentialStatus(section);
  list.append(section);
};
