// Developer debug modal: Ctrl + 5 clicks on the Fennec avatar switches Runta
// environment (production / integration / custom HTTPS), SSH TCP_NODELAY, in
// builds that carry the window, Fennec Desktop (Alpha, FEN-602), and the
// daemon's Fenbase (experimental) switch (FEN-1327). That switch is the only
// Fenbase entry in the menu bar: Account, Machines, onboarding and Settings
// have none, and Sessions keep their existing backend whatever it says.
(() => {
  const brand = document.querySelector('.brand');
  const badge = document.querySelector('#env-badge');
  const REQUIRED_CLICKS = 5;
  const CLICK_WINDOW_MS = 1800;

  let ctrlClicks = [];
  let state = {
    environment: 'production',
    api_endpoint: 'https://api.runta.com',
    dashboard_url: 'https://dashboard.runta.com',
    ssh_host: 'ssh.runta.com',
    ssh_nodelay: true,
    fenbase: false
  };

  const t = token => (typeof translate === 'function' ? translate(token) : token);

  const dialog = document.createElement('dialog');
  dialog.id = 'developer-dialog';
  dialog.className = 'developer-dialog';
  dialog.setAttribute('aria-labelledby', 'developer-dialog-title');
  dialog.innerHTML =
    '<div class="developer-dialog-head">' +
    '<strong id="developer-dialog-title"></strong>' +
    '<button type="button" class="developer-close" aria-label="Close">×</button>' +
    '</div>' +
    '<div class="developer-section-label" id="developer-env-label"></div>' +
    '<div class="developer-segments" role="radiogroup" aria-labelledby="developer-env-label">' +
    '<button type="button" role="radio" data-env="production" aria-checked="true">Production</button>' +
    '<button type="button" role="radio" data-env="integration" aria-checked="false">Integration</button>' +
    '<button type="button" role="radio" data-env="custom" aria-checked="false"></button>' +
    '</div>' +
    '<form class="developer-custom-form" hidden>' +
    '<input type="url" class="developer-custom-input" placeholder="https://api.runta.xyz" spellcheck="false" autocomplete="off">' +
    '<button type="submit" class="developer-custom-apply"></button>' +
    '</form>' +
    '<div class="developer-endpoints">' +
    '<div class="developer-endpoint-row"><span>API</span><code id="developer-api-value"></code></div>' +
    '<div class="developer-endpoint-row"><span>SSH</span><code id="developer-ssh-value"></code></div>' +
    '</div>' +
    '<div class="developer-toggle-row">' +
    '<span id="developer-nodelay-label">SSH TCP_NODELAY</span>' +
    '<button type="button" class="switch" id="developer-nodelay" role="switch" aria-checked="true" aria-labelledby="developer-nodelay-label"></button>' +
    '</div>' +
    '<div class="developer-toggle-row" id="fennec-desktop-row" hidden>' +
    '<span class="developer-toggle-name"><span id="fennec-desktop-label">Fennec Desktop</span><span id="fennec-desktop-alpha" class="preference-tag">Alpha</span></span>' +
    '<button type="button" class="switch" id="fennec-desktop" role="switch" aria-checked="false" aria-labelledby="fennec-desktop-label fennec-desktop-alpha"></button>' +
    '</div>' +
    '<div class="developer-toggle-row" id="developer-fenbase-row">' +
    '<span id="developer-fenbase-label">Fenbase (experimental)</span>' +
    '<button type="button" class="switch" id="developer-fenbase" role="switch" aria-checked="false" aria-labelledby="developer-fenbase-label"></button>' +
    '</div>' +
    '<section id="developer-fenbase-manager" hidden>' +
    '<div id="developer-fenbase-contexts"></div>' +
    '<form id="developer-fenbase-form" class="developer-fenbase-form">' +
    ['server', 'workspace', 'username', 'password', 'ssh', 'name'].map(key =>
      '<label><span data-fenbase-label="' + key + '"></span><input id="developer-fenbase-' + key + '" class="developer-custom-input" type="text" autocomplete="off" spellcheck="false"></label>'
    ).join('') +
    '<button type="submit" class="developer-custom-apply" id="developer-fenbase-connect"></button>' +
    '</form>' +
    '<div class="developer-fenbase-footer"><span id="developer-fenbase-message" role="status"></span><button type="button" id="developer-fenbase-refresh"></button></div>' +
    '</section>';
  document.body?.append(dialog);

  const titleEl = dialog.querySelector('#developer-dialog-title');
  const closeBtn = dialog.querySelector('.developer-close');
  const envLabel = dialog.querySelector('#developer-env-label');
  const prodBtn = dialog.querySelector('[data-env="production"]');
  const intBtn = dialog.querySelector('[data-env="integration"]');
  const customBtn = dialog.querySelector('[data-env="custom"]');
  const customForm = dialog.querySelector('.developer-custom-form');
  const customInput = dialog.querySelector('.developer-custom-input');
  const customApply = dialog.querySelector('.developer-custom-apply');
  const apiValue = dialog.querySelector('#developer-api-value');
  const sshValue = dialog.querySelector('#developer-ssh-value');
  const nodelayBtn = dialog.querySelector('#developer-nodelay');
  const desktopLabel = dialog.querySelector('#fennec-desktop-label');
  const desktopAlpha = dialog.querySelector('#fennec-desktop-alpha');
  const desktopBtn = dialog.querySelector('#fennec-desktop');
  const fenbaseLabel = dialog.querySelector('#developer-fenbase-label');
  const fenbaseBtn = dialog.querySelector('#developer-fenbase');

  const fenbaseManager = dialog.querySelector('#developer-fenbase-manager');
  const fenbaseContexts = dialog.querySelector('#developer-fenbase-contexts');
  const fenbaseForm = dialog.querySelector('#developer-fenbase-form');
  const fenbaseFields = Object.fromEntries(['server', 'workspace', 'username', 'password', 'ssh', 'name'].map(key => [key, dialog.querySelector('#developer-fenbase-' + key)]));
  const fenbaseReady = () => ['server', 'username', 'password'].every(key => fenbaseFields[key].value.trim());
  const fenbaseConnect = dialog.querySelector('#developer-fenbase-connect');
  const fenbaseRefresh = dialog.querySelector('#developer-fenbase-refresh');
  const fenbaseMessage = dialog.querySelector('#developer-fenbase-message');
  let fenbaseStatus = null;
  let fenbasePending = null;
  let fenbaseSequence = 0;
  let fenbaseError = '';
  const ft = key => t('[[i18n:ui.fenbase_' + key + ']]');

  function finishFenbaseRequest() {
    clearTimeout(fenbasePending?.timer);
    fenbasePending = null;
  }

  function fenbaseBusy() {
    return !!fenbasePending && fenbasePending.method !== 'fenbase.status';
  }

  function clearFenbase() {
    finishFenbaseRequest();
    fenbaseStatus = null;
    fenbaseError = '';
    Object.values(fenbaseFields).forEach(input => { input.value = ''; });
  }

  function requestFenbase(method, params = {}) {
    if (!dialog.open || !state.fenbase || fenbaseBusy()) return;
    if (method === 'fenbase.status' && fenbasePending) return;
    // A slow initial read must not prevent connecting. Supersede its response.
    finishFenbaseRequest();
    const id = String(++fenbaseSequence);
    const timer = setTimeout(() => {
      if (fenbasePending?.id !== id) return;
      finishFenbaseRequest();
      fenbaseError = 'timeout';
      drawFenbase();
    }, 45000);
    fenbasePending = { id, method, timer };
    fenbaseError = '';
    try {
      send('developer-fenbase:' + JSON.stringify({ id, method, params }));
    } catch (_) {
      finishFenbaseRequest();
      fenbaseError = 'failed';
    }
    drawFenbase();
  }

  function drawFenbase() {
    fenbaseManager.hidden = !state.fenbase;
    fenbaseContexts.replaceChildren();
    if (!state.fenbase) return;
    const busy = fenbaseBusy();
    for (const [key, input] of Object.entries(fenbaseFields)) {
      dialog.querySelector('[data-fenbase-label="' + key + '"]').textContent = ft('field_' + key);
      input.placeholder = ft('example_' + key);
      input.disabled = busy;
    }
    fenbaseConnect.textContent = ft('connect');
    fenbaseConnect.disabled = busy || !fenbaseReady();
    fenbaseRefresh.textContent = ft('refresh');
    fenbaseRefresh.disabled = !!fenbasePending;
    fenbaseMessage.textContent = fenbaseError ? ft(fenbaseError) : fenbasePending?.method === 'fenbase.connect' ? ft('working') : '';
    const contexts = fenbaseStatus?.contexts || [];
    if (fenbaseStatus && !contexts.length) {
      const empty = document.createElement('p');
      empty.textContent = ft('empty');
      fenbaseContexts.append(empty);
    }
    for (const context of contexts) {
      const row = document.createElement('div');
      row.className = 'developer-fenbase-context';
      const info = document.createElement('div');
      const name = document.createElement('div');
      name.textContent = context.name;
      const detail = document.createElement('p');
      const connectionState = fenbaseStatus?.status?.state;
      const label = connectionState === 'connected' ? 'connected' : connectionState === 'connecting' ? 'connecting' : 'offline';
      detail.textContent = (context.server || '') + (context.current ? ' · ' + ft('current') + ' · ' + ft(label) : '');
      info.append(name, detail);
      const action = document.createElement('button');
      action.type = 'button';
      action.disabled = busy;
      action.textContent = ft(context.current ? 'logout' : 'use');
      action.onclick = () => requestFenbase(context.current ? 'fenbase.logout' : 'fenbase.use', { name: context.name });
      row.append(info, action);
      fenbaseContexts.append(row);
    }
  }

  window.renderDeveloperFenbase = (id, value, code) => {
    if (!state.fenbase || fenbasePending?.id !== id) return;
    const method = fenbasePending.method;
    finishFenbaseRequest();
    if (code === 'fenbase_disabled') {
      state.fenbase = false;
      clearFenbase();
    } else if (code) {
      fenbaseError = code === 'authentication_failed' ? 'rejected' : ['invalid_uri', 'invalid_params'].includes(code) ? 'invalid' : 'failed';
    } else {
      fenbaseStatus = value;
      serviceSnapshot = value;
      if (method === 'fenbase.connect') Object.values(fenbaseFields).forEach(input => { input.value = ''; });
    }
    draw();
  };
  fenbaseForm.onsubmit = event => {
    event.preventDefault();
    if (fenbaseReady()) requestFenbase('fenbase.connect', Object.fromEntries(Object.entries(fenbaseFields).map(([key, input]) => [key, key === 'password' ? input.value : input.value.trim()])));
  };
  Object.values(fenbaseFields).forEach(input => { input.oninput = () => { fenbaseConnect.disabled = fenbaseBusy() || !fenbaseReady(); }; });
  fenbaseRefresh.onclick = () => requestFenbase('fenbase.status');
  dialog.addEventListener('close', () => { clearFenbase(); drawFenbase(); });

  let customExpanded = false;

  function modeOf(envName) {
    if (!envName || envName === 'production') return 'production';
    if (envName === 'integration') return 'integration';
    return 'custom';
  }

  function derivePreviewEndpoints(spec) {
    if (!spec || spec === 'production') {
      return { api: 'https://api.runta.com', ssh: 'ssh.runta.com' };
    }
    if (spec === 'integration') {
      return { api: 'https://api.runta.xyz', ssh: 'ssh.runta.xyz' };
    }
    try {
      const u = new URL(spec);
      if (u.protocol === 'https:' && u.hostname) {
        const zone = u.hostname.replace(/^api\./, '');
        return { api: 'https://' + u.host, ssh: (zone === u.hostname ? u.hostname : 'ssh.' + zone) };
      }
    } catch (_) {}
    return { api: state.api_endpoint, ssh: state.ssh_host };
  }

  function applyEnvironment(nextSpec) {
    const derived = derivePreviewEndpoints(nextSpec);
    state = {
      ...state,
      environment: nextSpec || 'production',
      api_endpoint: derived.api,
      ssh_host: derived.ssh
    };
    customExpanded = modeOf(state.environment) === 'custom';
    draw();
    send('settings:' + JSON.stringify({ environment: nextSpec || 'production' }));
  }

  function draw() {
    titleEl.textContent = t('[[i18n:ui.developer_options]]');
    envLabel.textContent = t('[[i18n:ui.environment]]');
    customBtn.textContent = t('[[i18n:ui.custom]]');
    customApply.textContent = t('[[i18n:ui.apply]]');
    desktopLabel.textContent = t('[[i18n:ui.fennec_desktop]]');
    desktopAlpha.textContent = t('[[i18n:ui.alpha]]');
    fenbaseLabel.textContent = t('[[i18n:ui.fenbase_experimental]]');

    const mode = customExpanded ? 'custom' : modeOf(state.environment);
    prodBtn.setAttribute('aria-checked', String(mode === 'production'));
    intBtn.setAttribute('aria-checked', String(mode === 'integration'));
    customBtn.setAttribute('aria-checked', String(mode === 'custom'));
    customForm.hidden = mode !== 'custom';
    if (mode === 'custom' && !customInput.value) {
      customInput.value = state.api_endpoint || '';
    }
    apiValue.textContent = state.api_endpoint || 'https://api.runta.com';
    sshValue.textContent = state.ssh_host || 'ssh.runta.com';
    nodelayBtn.setAttribute('aria-checked', String(state.ssh_nodelay !== false));
    fenbaseBtn.setAttribute('aria-checked', String(state.fenbase === true));
    drawFenbase();
    drawServiceSwitcher();
    drawFenbaseTabs();

    if (badge) {
      const nonProd = state.environment && state.environment !== 'production';
      badge.hidden = !nonProd;
      if (nonProd) {
        badge.textContent = state.environment === 'integration' ? 'INT' : 'DEV';
        badge.title = (state.api_endpoint || state.environment) + ' · ' + t('[[i18n:ui.developer_options]]');
      }
    }
  }

  function openDeveloperDialog() {
    customExpanded = modeOf(state.environment) === 'custom';
    if (customExpanded) customInput.value = state.api_endpoint || '';
    draw();
    if (!dialog.open && typeof dialog.showModal === 'function') {
      dialog.showModal();
    }
    const activeBtn = modeOf(state.environment) === 'integration' ? intBtn : modeOf(state.environment) === 'custom' ? customBtn : prodBtn;
    activeBtn?.focus?.();
    requestFenbase('fenbase.status');
  }

  closeBtn.onclick = () => dialog.close();
  prodBtn.onclick = () => { customExpanded = false; applyEnvironment('production'); };
  intBtn.onclick = () => { customExpanded = false; applyEnvironment('integration'); };
  customBtn.onclick = () => {
    customExpanded = true;
    if (!customInput.value || customInput.value === 'https://api.runta.com' || customInput.value === 'https://api.runta.xyz') {
      customInput.value = state.api_endpoint || 'https://api.runta.xyz';
    }
    draw();
    customInput.focus();
    customInput.select?.();
  };
  customForm.onsubmit = event => {
    event.preventDefault();
    const raw = String(customInput.value || '').trim();
    if (!raw.startsWith('https://')) {
      customInput.focus();
      return;
    }
    applyEnvironment(raw);
  };
  nodelayBtn.onclick = () => {
    const next = state.ssh_nodelay === false;
    state = { ...state, ssh_nodelay: next };
    draw();
    send('settings:' + JSON.stringify({ ssh_nodelay: next }));
  };

  // The daemon owns the switch (`fenbase` in the shared settings, off by
  // default); the saved value comes back through renderDeveloperPreferences.
  // Off closes the daemon's Fenbase connection; saved contexts stay.
  fenbaseBtn.onclick = () => {
    const next = state.fenbase !== true;
    // Wait for the saved setting before sending any Fenbase request.
    if (!next) { state.fenbase = false; clearFenbase(); }
    draw();
    send('settings:' + JSON.stringify({ fenbase: next }));
  };

  desktopBtn.onclick = () => window.toggleFennecDesktop?.();
  window.syncFennecDesktopSwitch?.();

  function recordCtrlClick(event) {
    if (!event.ctrlKey) {
      ctrlClicks = [];
      return;
    }
    event.preventDefault();
    event.stopPropagation();
    const now = Date.now();
    ctrlClicks = ctrlClicks.filter(ts => now - ts <= CLICK_WINDOW_MS);
    ctrlClicks.push(now);
    if (ctrlClicks.length >= REQUIRED_CLICKS) {
      ctrlClicks = [];
      openDeveloperDialog();
    }
  }

  if (brand) {
    brand.addEventListener('mousedown', recordCtrlClick);
  }
  document.addEventListener?.('contextmenu', event => {
    const tag = String(event.target?.tagName || '').toLowerCase();
    if (tag !== 'input' && tag !== 'textarea') event.preventDefault();
  });
  if (badge) {
    badge.addEventListener('mousedown', event => event.stopPropagation());
    badge.onclick = event => {
      event.stopPropagation();
      openDeveloperDialog();
    };
  }

  window.renderDeveloperPreferences = prefs => {
    if (!prefs || typeof prefs !== 'object') return;
    const wasEnabled = state.fenbase;
    const envName = prefs.environment || 'production';
    const derived = derivePreviewEndpoints(envName);
    state = {
      environment: envName,
      api_endpoint: prefs.api_endpoint || derived.api,
      dashboard_url: prefs.dashboard_url || state.dashboard_url,
      ssh_host: prefs.ssh_host || derived.ssh,
      ssh_nodelay: prefs.ssh_nodelay !== undefined ? prefs.ssh_nodelay !== false : prefs.no_ssh_nodelay !== true,
      fenbase: prefs.fenbase === true
    };
    if (!state.fenbase) {
      clearFenbase();
      resetServiceToFennec();
    }
    draw();
    if (state.fenbase && !wasEnabled) {
      requestFenbase('fenbase.status');
      send('service-fenbase-status');
    }
  };

  // FEN-1336: header Fennec / Fenbase service switcher (visible only while
  // Fenbase experimental is enabled; defaults to Fennec).
  const switcherBtn = document.querySelector('#service-switcher');
  const switcherLabel = switcherBtn?.querySelector('.service-switcher-label');
  const fenbaseAgentList = document.querySelector('#fenbase-agent-list');
  const fenbaseProviderList = document.querySelector('#fenbase-provider-list');
  const fenbaseMachineList = document.querySelector('#fenbase-machine-list');
  let serviceSnapshot = null;
  let activeServiceContext = '';
  let serviceMenu = null;
  let serviceSwitching = false;
  let fenbaseAgentsState = { loading: false, error: '', harnesses: [] };
  let fenbaseProvidersState = { loading: false, error: '', providers: [] };
  let fenbaseMachinesState = { loading: false, error: '', leases: [], machine: null };

  window.isFenbaseServiceActive = () => state.fenbase === true && !!activeServiceContext;

  function closeServiceMenu(restoreFocus = false) {
    if (!serviceMenu) return;
    const { menu, cleanup } = serviceMenu;
    serviceMenu = null;
    cleanup();
    menu.remove();
    switcherBtn?.setAttribute('aria-expanded', 'false');
    if (restoreFocus && switcherBtn?.isConnected) switcherBtn.focus();
  }

  function resetServiceToFennec() {
    closeServiceMenu();
    const wasActive = !!activeServiceContext;
    activeServiceContext = '';
    serviceSnapshot = null;
    serviceSwitching = false;
    fenbaseAgentsState = { loading: false, error: '', harnesses: [] };
    fenbaseProvidersState = { loading: false, error: '', providers: [] };
    fenbaseMachinesState = { loading: false, error: '', leases: [], machine: null };
    document.body?.classList.remove('fenbase-service-active');
    if (fenbaseAgentList) fenbaseAgentList.hidden = true;
    if (fenbaseProviderList) fenbaseProviderList.hidden = true;
    if (fenbaseMachineList) fenbaseMachineList.hidden = true;
    if (wasActive) {
      window.resetSessionList?.();
      window.restoreFennecServiceView?.();
    }
  }

  function selectService(contextName) {
    if (serviceSwitching) return;
    const target = typeof contextName === 'string' ? contextName.trim() : '';
    closeServiceMenu(true);
    if (target === activeServiceContext) return;
    serviceSwitching = true;
    drawServiceSwitcher();
    send('service-switch:' + JSON.stringify({ context: target }));
  }

  function drawServiceSwitcher() {
    if (!switcherBtn || !switcherLabel) return;
    const enabled = state.fenbase === true;
    switcherBtn.hidden = !enabled;
    if (!enabled) {
      closeServiceMenu();
      return;
    }
    const label = activeServiceContext || 'Fennec';
    switcherLabel.textContent = label;
    switcherBtn.title = activeServiceContext ? 'Fenbase · ' + activeServiceContext : 'Fennec';
    switcherBtn.disabled = serviceSwitching;
    switcherBtn.classList.toggle('is-fenbase', !!activeServiceContext);
  }

  function populateServiceMenu(menu) {
    menu.replaceChildren();
    const addOption = (value, label, description, selected) => {
      const item = document.createElement('button');
      item.type = 'button';
      item.className = description ? 'choice-item-rich' : '';
      item.setAttribute('role', 'option');
      item.setAttribute('aria-selected', String(selected));
      item.dataset.value = value;
      const main = document.createElement('span');
      main.className = 'choice-item-main';
      const title = document.createElement('span');
      title.className = 'choice-item-label';
      title.textContent = label;
      if (description) {
        const copy = document.createElement('span');
        copy.className = 'choice-item-copy';
        const sub = document.createElement('span');
        sub.className = 'choice-item-description';
        sub.textContent = description;
        copy.append(title, sub);
        main.append(copy);
      } else {
        main.append(title);
      }
      const mark = document.createElement('span');
      mark.className = 'choice-check';
      mark.setAttribute('aria-hidden', 'true');
      mark.textContent = selected ? '✓' : '';
      item.append(main, mark);
      item.onclick = () => selectService(value);
      menu.append(item);
    };

    addOption('', 'Fennec', t('[[i18n:ui.service_fennec_cloud]]'), !activeServiceContext);

    const divider = document.createElement('div');
    divider.className = 'service-menu-divider';
    divider.setAttribute('role', 'separator');
    menu.append(divider);

    const heading = document.createElement('div');
    heading.className = 'choice-group-header';
    heading.setAttribute('role', 'presentation');
    heading.textContent = 'Fenbase';
    menu.append(heading);

    const contexts = Array.isArray(serviceSnapshot?.contexts) ? serviceSnapshot.contexts : [];
    if (!contexts.length) {
      const empty = document.createElement('div');
      empty.className = 'service-menu-empty';
      empty.textContent = ft('empty');
      menu.append(empty);
    } else {
      for (const ctx of contexts) {
        if (!ctx?.name) continue;
        addOption(ctx.name, ctx.name, ctx.server || '', activeServiceContext === ctx.name);
      }
    }
  }

  function openServiceMenu() {
    if (!switcherBtn || state.fenbase !== true) return;
    if (serviceMenu) {
      closeServiceMenu(true);
      return;
    }
    const userMenu = document.querySelector('#user-menu');
    if (userMenu) userMenu.hidden = true;
    const menu = document.createElement('div');
    menu.className = 'choice-menu service-menu';
    menu.setAttribute('role', 'listbox');
    menu.setAttribute('aria-label', t('[[i18n:ui.service_switcher]]'));
    populateServiceMenu(menu);
    document.body.append(menu);
    const rect = switcherBtn.getBoundingClientRect();
    const bounds = menu.getBoundingClientRect();
    const left = Math.max(10, Math.min(rect.left, innerWidth - bounds.width - 10));
    menu.style.left = left + 'px';
    menu.style.top = (rect.bottom + bounds.height + 8 <= innerHeight ? rect.bottom + 4 : Math.max(8, rect.top - bounds.height - 4)) + 'px';
    const outside = event => {
      if (!menu.contains(event.target) && !switcherBtn.contains(event.target)) closeServiceMenu();
    };
    const onKey = event => {
      if (event.key === 'Escape') {
        event.preventDefault();
        closeServiceMenu(true);
      } else if (event.key === 'Tab') {
        closeServiceMenu();
      } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault();
        const items = [...menu.querySelectorAll('button[role="option"]')];
        if (!items.length) return;
        const idx = items.indexOf(document.activeElement);
        const delta = event.key === 'ArrowDown' ? 1 : -1;
        items[(idx + delta + items.length) % items.length].focus();
      }
    };
    const dismiss = () => closeServiceMenu();
    document.addEventListener('pointerdown', outside, true);
    document.addEventListener('keydown', onKey);
    document.addEventListener('scroll', dismiss, true);
    window.addEventListener('resize', dismiss);
    serviceMenu = {
      menu,
      cleanup: () => {
        document.removeEventListener('pointerdown', outside, true);
        document.removeEventListener('keydown', onKey);
        document.removeEventListener('scroll', dismiss, true);
        window.removeEventListener('resize', dismiss);
      }
    };
    switcherBtn.setAttribute('aria-expanded', 'true');
    menu.querySelector('[aria-selected="true"]')?.focus();
    send('service-fenbase-status');
  }

  if (switcherBtn) {
    switcherBtn.onclick = event => {
      event.stopPropagation();
      openServiceMenu();
    };
    switcherBtn.onkeydown = event => {
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault();
        openServiceMenu();
      }
    };
  }

  const FENBASE_PRIMARY_AGENT_IDS = new Set(['codex-desktop', 'codex', 'claude', 'agy', 'pi']);
  const FENBASE_AGENT_ICONS = {
    'codex-desktop': 'chatgpt.svg',
    codex: 'codex-color.svg',
    claude: 'claudecode-color.svg',
    agy: 'antigravity-color.svg',
    pi: 'pi.svg',
    kimi: 'kimi-color.svg',
    zcode: 'zcode-color.svg',
    opencode: 'opencode.svg',
    grok: 'xai.svg',
    cursor: 'cursor.svg',
    devin: 'devin.svg',
    gemini: 'gemini-color.svg',
    copilot: 'copilot-color.svg',
    workbuddy: 'workbuddy-color.svg',
    commandcode: 'commandcode.svg',
    qoder: 'qoder.svg',
    zed: 'zed.svg',
    factory: 'factory.svg',
    mimo: 'mimocode.svg',
    kiro: 'kiro-color.svg'
  };
  let fenbaseShowMoreAgents = false;

  function fenbaseAgentIconResource(id) {
    if (typeof detectedAgents !== 'undefined' && Array.isArray(detectedAgents)) {
      const hit = detectedAgents.find(item => item && item.id === id);
      if (hit?.icon) return hit.icon;
    }
    return FENBASE_AGENT_ICONS[id] || '';
  }

  function renderFenbaseAgentSkeleton(container) {
    const widths = [110, 82, 96, 118, 48];
    const wrap = document.createElement('div');
    wrap.className = 'agent-skeleton-list';
    wrap.setAttribute('aria-hidden', 'true');
    for (const width of widths) {
      const row = document.createElement('div');
      row.className = 'agent agent-skeleton-row';
      const icon = document.createElement('span');
      icon.className = 'setting-skeleton agent-skeleton-icon';
      const name = document.createElement('span');
      name.className = 'setting-skeleton agent-skeleton-name';
      name.style.width = width + 'px';
      const loc = document.createElement('span');
      loc.className = 'setting-skeleton agent-skeleton-loc';
      row.append(icon, name, loc);
      wrap.append(row);
    }
    container.setAttribute('aria-busy', 'true');
    container.replaceChildren(wrap);
  }

  function renderFenbaseRuntimeEmpty(container, text) {
    container.setAttribute('aria-busy', 'false');
    container.replaceChildren();
    const empty = document.createElement('div');
    empty.className = 'runtime-empty';
    empty.textContent = text;
    container.append(empty);
  }

  function createFenbaseIcon(id) {
    const resource = fenbaseAgentIconResource(id);
    if (resource && typeof window.createAgentIcon === 'function') {
      return window.createAgentIcon(resource);
    }
    if (typeof providerIconSpec === 'function') {
      const spec = providerIconSpec(id);
      if (spec?.src && typeof window.createAgentIcon === 'function') {
        return window.createAgentIcon(spec.src);
      }
    }
    const placeholder = document.createElement('span');
    placeholder.className = 'provider-placeholder';
    placeholder.innerHTML = typeof GENERIC_PROVIDER_SVG === 'string'
      ? GENERIC_PROVIDER_SVG
      : '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="m10 2.5 6.5 3.7v7.6L10 17.5l-6.5-3.7V6.2Z"/><path d="M10 10v7.5M10 10 3.5 6.2M10 10l6.5-3.8"/></svg>';
    return placeholder;
  }

  function fenbaseMachineIcon(os) {
    const value = String(os || '').toLowerCase();
    if (value.includes('mac') || value.includes('darwin')) {
      return '<svg viewBox="0 0 20 20" aria-hidden="true" class="os-logo"><path d="M13.6 10.7c0-1.9 1.6-2.8 1.6-2.9-.9-1.3-2.2-1.5-2.7-1.5-1.2-.1-2.2.7-2.8.7-.6 0-1.5-.7-2.4-.6-1.3 0-2.4.7-3.1 1.9-1.3 2.3-.3 5.6.9 7.5.6.9 1.3 1.9 2.3 1.8.9 0 1.3-.6 2.4-.6s1.4.6 2.4.6c1 0 1.6-.9 2.2-1.8.7-1 1-2 1-2.1 0 0-1.8-.7-1.8-3ZM11.8 5c.5-.6.8-1.4.7-2.3-.7 0-1.6.5-2.1 1.1-.5.5-.9 1.4-.8 2.2.8.1 1.6-.4 2.2-1Z"/></svg>';
    }
    return '<svg viewBox="0 0 20 20" aria-hidden="true"><rect x="2.5" y="4" width="15" height="10" rx="1.5"/><path d="M7 17h6M10 14v3"/></svg>';
  }

  function drawFenbaseTabs() {
    const active = window.isFenbaseServiceActive();
    document.body?.classList.toggle('fenbase-service-active', active);
    if (fenbaseAgentList) fenbaseAgentList.hidden = !active;
    if (fenbaseProviderList) fenbaseProviderList.hidden = !active;
    if (fenbaseMachineList) fenbaseMachineList.hidden = !active;
    if (!active) return;

    // Agents tab: reuse Fennec's exact .agent / .agent-head / icon / name-split / Show N more layout.
    if (fenbaseAgentList) {
      const harnesses = Array.isArray(fenbaseAgentsState.harnesses) ? fenbaseAgentsState.harnesses : [];
      document.querySelector('#count').textContent = String(harnesses.length);
      if (fenbaseAgentsState.loading && !harnesses.length) {
        renderFenbaseAgentSkeleton(fenbaseAgentList);
      } else if (fenbaseAgentsState.error && !harnesses.length) {
        renderFenbaseRuntimeEmpty(fenbaseAgentList, t('[[i18n:ui.service_fenbase_unavailable]]'));
      } else if (!harnesses.length) {
        renderFenbaseRuntimeEmpty(fenbaseAgentList, t('[[i18n:ui.service_fenbase_no_agents]]'));
      } else {
        fenbaseAgentList.setAttribute('aria-busy', 'false');
        fenbaseAgentList.replaceChildren();
        const top = harnesses.filter(h => FENBASE_PRIMARY_AGENT_IDS.has(h.id));
        const topIds = new Set(top.map(h => h.id));
        const extra = harnesses.filter(h => !topIds.has(h.id));
        const visible = top.length && extra.length && !fenbaseShowMoreAgents ? top : [...top, ...extra];
        for (const h of visible) {
          const article = document.createElement('article');
          article.className = 'agent';
          const head = document.createElement('div');
          head.className = 'agent-head';
          const icon = createFenbaseIcon(h.id);
          const name = document.createElement('span');
          name.className = 'agent-name';
          const [primary, ...secondary] = String(h.name || h.id || '').split(' / ');
          name.append(primary);
          if (secondary.length) {
            const label = document.createElement('span');
            label.className = 'agent-name-secondary';
            label.textContent = secondary.join(' ');
            name.append(' ', label);
          }
          head.append(icon, name);
          article.append(head);
          fenbaseAgentList.append(article);
        }
        if (top.length && extra.length) {
          const more = document.createElement('button');
          more.type = 'button';
          more.className = 'agents-more-toggle';
          more.setAttribute('aria-expanded', String(fenbaseShowMoreAgents));
          const label = document.createElement('span');
          label.textContent = fenbaseShowMoreAgents
            ? t('[[i18n:ui.show_less_agents]]')
            : t('[[i18n:ui.show_more_agents]]').replace('{count}', String(extra.length));
          const arrow = document.createElement('span');
          arrow.className = 'agents-more-chevron';
          arrow.setAttribute('aria-hidden', 'true');
          arrow.innerHTML = '<svg viewBox="0 0 16 16"><path d="m4.5 6.25 3.5 3.5 3.5-3.5"/></svg>';
          more.append(label, arrow);
          more.onclick = () => {
            fenbaseShowMoreAgents = !fenbaseShowMoreAgents;
            drawFenbaseTabs();
          };
          fenbaseAgentList.append(more);
        }
      }
    }

    // Providers tab: reuse Fennec's exact .provider-row / .agent-head.provider-head / .provider-identity / .providers-empty layout.
    if (fenbaseProviderList) {
      const providers = Array.isArray(fenbaseProvidersState.providers) ? fenbaseProvidersState.providers : [];
      document.querySelector('#provider-count').textContent = String(providers.length);
      if (fenbaseProvidersState.loading && !providers.length) {
        fenbaseProviderList.setAttribute('aria-busy', 'true');
        if (typeof renderProvidersSkeleton === 'function') {
          renderProvidersSkeleton(fenbaseProviderList);
        } else {
          renderFenbaseRuntimeEmpty(fenbaseProviderList, t('[[i18n:ui.loading]]'));
        }
      } else if (fenbaseProvidersState.error && !providers.length) {
        renderFenbaseRuntimeEmpty(fenbaseProviderList, t('[[i18n:ui.providers_unavailable]]'));
      } else if (!providers.length) {
        fenbaseProviderList.setAttribute('aria-busy', 'false');
        fenbaseProviderList.replaceChildren();
        const empty = document.createElement('div');
        empty.className = 'providers-empty';
        const title = document.createElement('div');
        title.className = 'providers-empty-title';
        title.textContent = t('[[i18n:ui.providers_empty_title]]');
        const desc = document.createElement('p');
        desc.className = 'providers-empty-desc';
        desc.textContent = t('[[i18n:ui.providers_empty]]');
        empty.append(title, desc);
        fenbaseProviderList.append(empty);
      } else {
        fenbaseProviderList.setAttribute('aria-busy', 'false');
        fenbaseProviderList.replaceChildren();
        for (const p of providers) {
          const row = document.createElement('div');
          row.className = 'provider-row';
          const head = document.createElement('div');
          head.className = 'agent-head provider-head';
          const icon = createFenbaseIcon(p.agent);
          const identity = document.createElement('span');
          identity.className = 'provider-identity';
          const title = document.createElement('span');
          title.className = 'provider-title';
          const name = document.createElement('span');
          name.className = 'agent-name';
          name.textContent = p.name || p.agent || '';
          title.append(name);
          identity.append(title);
          const detailParts = [p.account, p.model].filter(Boolean);
          if (detailParts.length) {
            const sub = document.createElement('span');
            sub.className = 'provider-subtitle';
            sub.textContent = detailParts.join(' · ');
            sub.title = sub.textContent;
            identity.append(sub);
          }
          head.append(icon, identity);
          row.append(head);
          fenbaseProviderList.append(row);
        }
      }
    }

    // Machines tab: reuse Fennec's exact .tailnet-device / .tailnet-os / .tailnet-device-text layout.
    if (fenbaseMachineList) {
      const leases = Array.isArray(fenbaseMachinesState.leases) ? fenbaseMachinesState.leases : [];
      const paired = fenbaseMachinesState.machine && (fenbaseMachinesState.machine.alias || fenbaseMachinesState.machine.device) ? fenbaseMachinesState.machine : null;
      const total = leases.length + (paired ? 1 : 0);
      document.querySelector('#computer-count').textContent = String(total);
      if (fenbaseMachinesState.loading && total === 0) {
        renderFenbaseRuntimeEmpty(fenbaseMachineList, t('[[i18n:ui.loading]]'));
      } else if (fenbaseMachinesState.error && total === 0) {
        renderFenbaseRuntimeEmpty(fenbaseMachineList, t('[[i18n:ui.service_fenbase_unavailable]]'));
      } else if (total === 0) {
        renderFenbaseRuntimeEmpty(fenbaseMachineList, t('[[i18n:ui.service_fenbase_no_machines]]'));
      } else {
        fenbaseMachineList.setAttribute('aria-busy', 'false');
        fenbaseMachineList.replaceChildren();
        const appendMachineRow = ({ icon, name, tag, sub, online }) => {
          const item = document.createElement('div');
          item.className = 'tailnet-device';
          const main = document.createElement('div');
          main.className = 'tailnet-device-main';
          const tile = document.createElement('span');
          tile.className = 'tailnet-os';
          tile.innerHTML = icon;
          const text = document.createElement('div');
          text.className = 'tailnet-device-text';
          const line = document.createElement('div');
          line.className = 'tailnet-name-line';
          const label = document.createElement('span');
          label.className = 'tailnet-device-name';
          label.textContent = name;
          label.title = name;
          line.append(label);
          if (tag) {
            const badge = document.createElement('span');
            badge.className = 'tailnet-tag';
            badge.textContent = tag;
            line.append(badge);
          }
          text.append(line);
          if (sub) {
            const subline = document.createElement('span');
            subline.className = 'tailnet-device-sub';
            if (online !== undefined) {
              const dot = document.createElement('span');
              dot.className = 'tailnet-dot' + (online ? ' is-online' : '');
              subline.append(dot);
            }
            subline.append(document.createTextNode(sub));
            text.append(subline);
          }
          main.append(tile, text);
          item.append(main);
          fenbaseMachineList.append(item);
        };
        if (paired) {
          appendMachineRow({
            icon: fenbaseMachineIcon(paired.os),
            name: paired.alias || paired.device,
            tag: t('[[i18n:ui.service_fenbase_paired]]'),
            sub: [paired.os, paired.device].filter(Boolean).join(' · ')
          });
        }
        for (const lease of leases) {
          const leaseState = String(lease.state || '');
          const isOnline = leaseState === 'running' || leaseState === 'ready' || leaseState === 'active';
          appendMachineRow({
            icon: fenbaseMachineIcon('linux'),
            name: lease.name || lease.runtime || lease.id || '',
            tag: leaseState || '',
            sub: [lease.provider, lease.target].filter(Boolean).join(' · '),
            online: leaseState ? isOnline : undefined
          });
        }
      }
    }
  }

  window.renderServiceState = payload => {
    if (!payload || typeof payload !== 'object') return;
    serviceSwitching = false;
    const enabled = payload.enabled === true;
    state.fenbase = enabled;
    if (payload.snapshot && typeof payload.snapshot === 'object') {
      serviceSnapshot = payload.snapshot;
    }
    const prevContext = activeServiceContext;
    if (!enabled || payload.mode !== 'fenbase' || !payload.context) {
      if (prevContext) {
        resetServiceToFennec();
      } else {
        activeServiceContext = '';
        document.body?.classList.remove('fenbase-service-active');
      }
    } else {
      activeServiceContext = String(payload.context);
      if (prevContext !== activeServiceContext) {
        fenbaseAgentsState = { loading: true, error: '', harnesses: [] };
        fenbaseProvidersState = { loading: true, error: '', providers: [] };
        fenbaseMachinesState = { loading: true, error: '', leases: [], machine: null };
        window.resetSessionList?.();
        const rp = document.querySelector('#runtime-panel');
        if (rp) rp.hidden = false;
        window.renderSessionListLoading?.(true);
      }
    }
    drawServiceSwitcher();
    drawFenbaseTabs();
    if (serviceMenu) populateServiceMenu(serviceMenu.menu);
  };

  window.renderFenbaseContexts = snapshot => {
    if (!snapshot || typeof snapshot !== 'object') return;
    serviceSnapshot = snapshot;
    if (serviceMenu) populateServiceMenu(serviceMenu.menu);
    drawServiceSwitcher();
  };

  window.renderServiceSwitchError = () => {
    serviceSwitching = false;
    drawServiceSwitcher();
  };

  window.renderFenbaseAgents = payload => {
    if (!window.isFenbaseServiceActive()) return;
    fenbaseAgentsState = {
      loading: payload?.loading === true,
      error: payload?.error ? String(payload.error) : '',
      harnesses: Array.isArray(payload?.harnesses) ? payload.harnesses : []
    };
    drawFenbaseTabs();
  };

  window.renderFenbaseProviders = payload => {
    if (!window.isFenbaseServiceActive()) return;
    fenbaseProvidersState = {
      loading: payload?.loading === true,
      error: payload?.error ? String(payload.error) : '',
      providers: Array.isArray(payload?.providers) ? payload.providers : []
    };
    drawFenbaseTabs();
  };

  window.renderFenbaseMachines = payload => {
    if (!window.isFenbaseServiceActive()) return;
    fenbaseMachinesState = {
      loading: payload?.loading === true,
      error: payload?.error ? String(payload.error) : '',
      leases: Array.isArray(payload?.leases) ? payload.leases : [],
      machine: payload?.machine && typeof payload.machine === 'object' ? payload.machine : null
    };
    drawFenbaseTabs();
  };

  window.renderFenbaseSessionsError = () => {
    if (!window.isFenbaseServiceActive()) return;
    window.renderSessionListLoading?.(false);
    window.renderRuntimes?.([], t('[[i18n:ui.service_fenbase_unavailable]]'));
  };

  window.openDeveloperOptions = openDeveloperDialog;
  window.rerenderDeveloper = draw;
  draw();
})();
