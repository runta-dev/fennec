let providerManagement = null;
let providerManagementLoading = false;
let providerManagementGeneration = 0;
let providerManagementRevision = 0;
let providerRequestSequence = 0;
const providerRequests = new Map();
const providerEditors = new Map();
const providerFlows = new Set();
const providerText = key => translate(`[[i18n:ui.${key}]]`);

document.querySelector('#magpie-panel').onclick = () => {
  const button = document.querySelector('#magpie-panel');
  button.disabled = true;
  button.querySelector('span').textContent = providerText('magpie_panel_opening');
  send('open-magpie-panel');
};

window.renderMagpiePanelResult = opened => {
  const button = document.querySelector('#magpie-panel');
  button.disabled = false;
  button.querySelector('span').textContent = opened ? 'Magpie' : providerText('magpie_panel_retry');
};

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
  if (value?.error) pending.reject(new Error(providerText('provider_action_failed')));
  else pending.resolve(value);
};

function resetProviderManagement() {
  providerManagementGeneration++;
  providerManagement = null;
  providerManagementLoading = false;
  providerEditors.clear();
  for (const flow of providerFlows) flow.stopped = true;
  providerFlows.clear();
  for (const pending of providerRequests.values()) {
    clearTimeout(pending.timer);
    pending.reject(new Error(providerText('providers_unavailable')));
  }
  providerRequests.clear();
}

function providerUsageKey(provider) {
  return provider.id;
}

function providerRowIdentity(provider, fallbackName) {
  const identity = document.createElement('span');
  identity.className = 'provider-identity';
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
  }
  return identity;
}

function providerIconSpec(provider) {
  const plugin = providerManagement?.plugins?.find(item => item.id === provider);
  const brand = plugin?.pid || provider;
  const agent = ({'kimi-code':'kimi', zai:'zcode'})[brand] || brand;
  const icons = {claude:'claudecode-color.svg', codex:'codex-color.svg', kimi:'kimi-color.svg', zcode:'zcode-color.svg', cursor:'cursor.svg', devin:'devin.svg', gemini:'gemini-color.svg'};
  const resource = detectedAgents.find(item => item.id === agent)?.icon || icons[agent];
  return resource ? {src:'icons/' + resource} : gatewayProviderIconSpec(provider);
}

async function loadProviderManagement() {
  if (providerManagementLoading) return;
  providerManagementLoading = true;
  const generation = providerManagementGeneration;
  const revision = providerManagementRevision;
  try {
    const value = await providerRequest('/api/providers');
    if (generation !== providerManagementGeneration || revision !== providerManagementRevision) return;
    if (!Array.isArray(value?.providers) || value.fileError) throw new Error('Provider catalog unavailable');
    providerManagement = value;
    for (const [key, editor] of providerEditors) {
      if (!editor.dataset.editing) providerEditors.delete(key);
    }
    window.renderProviders(providerUsage || {providers:[]});
  } catch {
    if (generation !== providerManagementGeneration) return;
    const status = document.querySelector('#providers-status');
    status.hidden = false;
    status.textContent = providerText('providers_unavailable');
    const retry = providerButton('retry', () => loadProviderManagement());
    status.append(' ', retry);
  } finally {
    if (generation === providerManagementGeneration) {
      providerManagementLoading = false;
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
  } catch {
    providerMessage(parent, providerText('provider_action_failed'));
  } finally {
    delete parent.dataset.busy;
    parent.querySelectorAll('button').forEach(button => button.disabled = false);
  }
}

function providerConfirm(parent, label, action) {
  const confirmation = document.createElement('div');
  confirmation.className = 'provider-actions';
  const text = document.createElement('span');
  text.textContent = providerText('provider_remove_confirmation');
  confirmation.append(text, providerButton(label, action), providerButton('cancel', () => confirmation.remove()));
  parent.append(confirmation);
}

function appendProviderManagement(detail, key) {
  if (providerEditors.has(key)) { detail.append(providerEditors.get(key)); return; }
  const providers = (providerManagement?.providers || []).filter(item => providerUsageKey(item) === key);
  if (!providers.length) return;
  const editor = document.createElement('div');
  editor.className = 'provider-management';
  providerEditors.set(key, editor);
  for (const provider of providers) {
    const actions = document.createElement('div');
    actions.className = 'provider-actions';
    actions.append(providerButton(provider.off ? 'provider_connect' : 'provider_disconnect', () => providerChange(editor, '/api/provider/' + (provider.off ? 'on' : 'off'), {id:provider.id})));
    editor.append(actions);
    for (const login of provider.account?.logins || []) {
      const row = document.createElement('div');
      row.className = 'provider-login';
      const name = document.createElement('div');
      name.textContent = [login.user, login.plan, login.active ? providerText('provider_current') : ''].filter(Boolean).join(' · ');
      const controls = document.createElement('div');
      controls.className = 'provider-actions';
      const body = {agent:provider.account.agent, user:login.user};
      if (!login.active) controls.append(providerButton('provider_switch', () => providerChange(editor, '/api/login/switch', body)));
      controls.append(providerButton(login.on ? 'provider_disconnect' : 'provider_connect', () => providerChange(editor, '/api/login/' + (login.on ? 'off' : 'on'), body)));
      controls.append(providerButton('sign_in_again', () => providerSignIn(editor, provider.account.agent, login.user)));
      controls.append(providerButton('provider_remove', () => providerConfirm(row, 'provider_remove', () => providerChange(editor, '/api/login/forget', body))));
      row.append(name, controls);
      editor.append(row);
    }
    if (!provider.account) {
      for (const keyInfo of provider.keyList || []) {
        const row = document.createElement('div');
        row.className = 'provider-login';
        const name = document.createElement('span');
        name.textContent = keyInfo.name || keyInfo.id;
        row.append(name, providerButton('provider_switch', () => providerChange(editor, '/api/keys/use', {id:provider.id, ref:keyInfo.id})), providerButton('provider_remove', () => providerConfirm(row, 'provider_remove', () => providerChange(editor, '/api/keys/remove', {id:provider.id, ref:keyInfo.id}))));
        editor.append(row);
      }
    }
  }
  detail.append(editor);
}

function providerInput(parent, title, type, submit, options) {
  parent.dataset.editing = 'true';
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
  const button = providerButton('continue', null);
  button.type = 'submit';
  form.append(label, button, providerButton('cancel', () => {
    if (parent.classList.contains('provider-signin') && !parent.dataset.running) {
      const owner = parent.closest('.provider-management');
      if (owner) delete owner.dataset.editing;
      parent.remove();
    } else { form.remove(); delete parent.dataset.editing; }
  }));
  form.onsubmit = async event => {
    event.preventDefault();
    button.disabled = true;
    try { await submit(input.value); input.value = ''; form.remove(); }
    catch { providerMessage(form, providerText('provider_action_failed')); }
    finally { button.disabled = false; }
  };
  parent.append(form);
  input.focus({preventScroll:true});
}

function providerSignIn(parent, agent, user = '') {
  if (parent.querySelector('.provider-signin')) return;
  parent.dataset.editing = 'true';
  const box = document.createElement('div');
  box.className = 'provider-signin';
  parent.append(box);
  const cancel = () => { box.remove(); delete parent.dataset.editing; };
  const plugin = providerManagement?.plugins?.find(item => item.id === agent);
  if (plugin) {
    for (const [method, spec] of plugin.methods.entries()) {
      const button = providerButton('sign_in', async () => {
        box.replaceChildren(providerButton('cancel', cancel));
        try { await providerPluginPrompt(box, plugin.pid, method, spec, {}, user); }
        catch { providerMessage(box, providerText('provider_action_failed')); }
      });
      button.textContent = spec.labels?.[language] || spec.label;
      delete button.dataset.i18n;
      box.append(button);
    }
  } else {
    providerRequest('/api/signin', {agent, user, linkOnly:true}).then(state => providerFollowSignIn(box, state)).catch(() => providerMessage(box, providerText('provider_action_failed')));
  }
  box.append(providerButton('cancel', cancel));
}

async function providerPluginPrompt(box, provider, method, spec, inputs, user, answer = {}) {
  const result = await providerRequest('/api/plugin-signin/prompt', {provider, method, inputs, ...answer});
  if (!box.isConnected) return;
  if (result.prompt) {
    const prompt = result.prompt;
    providerInput(box, prompt.messages?.[language] || prompt.message, prompt.type === 'password' ? 'password' : 'text', value => providerPluginPrompt(box, provider, method, spec, result.inputs, user, {key:prompt.key, value}), prompt.type === 'select' ? prompt.options : null);
  } else {
    const begin = async key => providerFollowSignIn(box, await providerRequest('/api/plugin-signin', {provider, method, inputs:result.inputs, user, key}));
    if (spec.type === 'api' && !spec.keyless && !spec.keyAsked) providerInput(box, spec.placeholder || providerText('provider_api_key'), 'password', begin);
    else await begin('');
  }
}

async function providerFollowSignIn(box, initial) {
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
    catch { providerMessage(box, providerText('provider_action_failed')); }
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
        return;
      }
      if (state.state === 'failed' || state.state === 'canceled') {
        providerMessage(box, providerText('provider_action_failed'));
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
  } catch {
    if (!flow.stopped && generation === providerManagementGeneration) providerMessage(box, providerText('provider_action_failed'));
  } finally { providerFlows.delete(flow); }
}
