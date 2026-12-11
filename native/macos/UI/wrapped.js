// Your Year with Agents: Settings entry, header gift button, and consent page.
// All copy comes from wrapped-copy.js, generated from
// internal/wrapped/consent.go, so the panel and `fen year` say the same.
// The intro is two lines (bold line, then the local-only line with an inline
// collapsed Details disclosure holding the stats paragraph and the per-agent
// paths). Every state keeps its action buttons in a footer outside the
// scrolling body, so they stay visible when a disclosure expands. The optional ask item
// starts checked when askable and exists only while an askable CLI is present
// (otherwise the dialog says nothing about asking). Its prompt hides behind a
// "See the prompt" disclosure. Opening keeps the dialog in a loading state
// (stage copy plus a Step line) until the page opens or an error lands.
// Success (and a persisted ready record) shows Regenerate / Open and a close button;
// every time the dialog opens it asks native for a fresh askable lookup and
// the ready record (wrapped.refresh).
(() => {
  const copy = window.WRAPPED_COPY;
  const card = document.querySelector('#agents-wrapped-card');
  const toggle = document.querySelector('#agents-wrapped-toggle');
  const settingsIcon = document.querySelector('#agents-wrapped-icon');
  const labelNode = card?.querySelector('#agents-wrapped-label');
  if (!copy || !card || !toggle) return;
  // SEASON_OPEN shows Your Year with Agents in the app: the header gift button
  // and the Settings entry. Set it to false to hide both again; nothing else
  // needs to change. The tests open the season through
  // window.__wrappedSeasonOpen so they cover the whole flow either way.
  const SEASON_OPEN = true;
  const seasonOpen = SEASON_OPEN || window.__wrappedSeasonOpen === true;
  // on() is the single test for showing or starting anything.
  const on = () => seasonOpen && enabled;
  const post = message => (typeof send === 'function' ? send(message) : window.webkit?.messageHandlers?.fennec?.postMessage(message));

  // Stall windows mirror internal/wrapped/liveness.go (ms).
  const STALL_NORMAL_MS = 60 * 1000;
  const STALL_ASK_MS = 180 * 1000;
  const SAFETY_CAP_MS = 15 * 60 * 1000;
  const WIT_MS = 3000;

  let enabled = true;
  let readConsent = false;
  let askable = true;
  let seen = false;
  let opening = false;
  let state = 'consent'; // consent | loading | success | error
  let stage = 'detect';
  let askAgentName = '';
  let reopening = false;
  let ready = null; // { path, generated_at } of the last generated page, or null
  let regenerating = false; // consent shown by Regenerate: ignore the old ready record
  let refreshing = false; // waiting for a fresh wrapped.refresh answer after Regenerate
  let regeneratedPath = ''; // page path Regenerate dropped from memory, until a new run or Not now
  let forgottenPath = ''; // that path after Not now: refresh answers naming it are ignored until a new run
  let witIndex = 0;
  let witTimer = null;
  let lastError = null;
  let lastParams = null;
  let statusAsk = null; // ask_agents from the last wrapped.status, when it carried one

  const readyOf = record => (record && record.path && record.path !== forgottenPath ? record : null);

  const text = (tag, className, value) => {
    const node = document.createElement(tag);
    if (className) node.className = className;
    node.textContent = value;
    return node;
  };

  const GIFT_EMOJI = '\u{1F381}';
  const GIFT_LINE_PATHS =
    '<path d="M10 6.5c0-1.5-1.3-3.7-3.2-3.7a1.85 1.85 0 1 0 0 3.7"/>' +
    '<path d="M10 6.5c0-1.5 1.3-3.7 3.2-3.7a1.85 1.85 0 1 1 0 3.7"/>' +
    '<rect x="3" y="6.5" width="14" height="3.5" rx="1"/>' +
    '<path d="M4.2 10v6.2a1 1 0 0 0 1 1h9.6a1 1 0 0 0 1-1V10"/>' +
    '<path d="M10 6.5v10.7"/>';
  const GIFT_LINE_SVG = '<svg viewBox="0 0 20 20" aria-hidden="true">' + GIFT_LINE_PATHS + '</svg>';

  if (labelNode) labelNode.textContent = copy.title;
  if (settingsIcon) settingsIcon.innerHTML = GIFT_LINE_PATHS;
  card.querySelector('#agents-wrapped-sub').textContent = copy.subtitle;

  const dialog = document.createElement('dialog');
  dialog.id = 'wrapped-dialog';
  dialog.className = 'developer-dialog wrapped-dialog';
  dialog.setAttribute('aria-labelledby', 'wrapped-dialog-title');
  dialog.setAttribute('data-state', 'consent');
  dialog.innerHTML =
    '<div class="wrapped-pane" data-pane="consent">' +
      '<div class="wrapped-body">' +
        '<div class="wrapped-head"><strong id="wrapped-dialog-title"></strong><p class="wrapped-sub"></p></div>' +
        '<div class="wrapped-intro">' +
          '<p class="wrapped-intro-1"><strong></strong></p>' +
          '<div class="wrapped-intro-2"><span class="wrapped-intro-text"></span> ' +
            '<details class="wrapped-details"><summary></summary>' +
              '<p class="wrapped-details-text"></p><ul class="wrapped-sources"></ul>' +
            '</details></div>' +
        '</div>' +
        '<div class="wrapped-item" data-item="ask">' +
          '<input type="checkbox" class="wrapped-ask" id="wrapped-ask" checked>' +
          '<span class="wrapped-lines">' +
            '<label class="wrapped-ask-label" for="wrapped-ask"></label>' +
            '<span class="wrapped-ask-sub"></span>' +
            '<button type="button" class="wrapped-prompt-toggle" aria-expanded="false"></button>' +
            '<pre class="wrapped-prompt" hidden></pre>' +
          '</span>' +
        '</div>' +
      '</div>' +
      '<div class="wrapped-actions"><button type="button" class="wrapped-later"></button><button type="button" class="wrapped-open"></button></div>' +
    '</div>' +
    '<div class="wrapped-pane" data-pane="loading" hidden>' +
      '<div class="wrapped-body">' +
        '<div class="wrapped-head"><strong class="wrapped-generating" data-i18n="ui.wrapped_generating"></strong></div>' +
        '<div class="wrapped-loading"><span class="wrapped-spinner" aria-hidden="true"></span>' +
          '<span class="wrapped-loading-text"><p class="wrapped-wit"></p><p class="wrapped-step"></p></span></div>' +
      '</div>' +
    '</div>' +
    '<div class="wrapped-pane" data-pane="success" hidden>' +
      '<div class="wrapped-body">' +
        '<div class="wrapped-head">' +
          '<div class="wrapped-success-head">' +
            '<strong class="wrapped-success-title"></strong>' +
            '<button type="button" class="icon ios-app-close wrapped-close" aria-label="Close"><svg viewBox="0 0 20 20" aria-hidden="true"><path d="m6 6 8 8M14 6l-8 8"/></svg></button>' +
          '</div>' +
          '<p class="wrapped-success-error" hidden></p>' +
        '</div>' +
      '</div>' +
      '<div class="wrapped-actions"><button type="button" class="wrapped-regenerate"></button><button type="button" class="wrapped-reopen"></button></div>' +
    '</div>' +
    '<div class="wrapped-pane" data-pane="error" hidden>' +
      '<div class="wrapped-body">' +
        '<div class="wrapped-head"><strong class="wrapped-error-title"></strong><p class="wrapped-error-detail"></p></div>' +
        '<div class="wrapped-fallback"><span class="wrapped-fallback-hint"></span> <code class="wrapped-fallback-chip"></code></div>' +
      '</div>' +
      '<div class="wrapped-actions">' +
        '<button type="button" class="wrapped-show-log"></button>' +
        '<button type="button" class="wrapped-later wrapped-error-later"></button>' +
        '<button type="button" class="wrapped-retry"></button>' +
      '</div>' +
    '</div>';
  document.body?.append(dialog);

  const consentPane = dialog.querySelector('[data-pane="consent"]');
  const loadingPane = dialog.querySelector('[data-pane="loading"]');
  const successPane = dialog.querySelector('[data-pane="success"]');
  const errorPane = dialog.querySelector('[data-pane="error"]');
  const askItem = dialog.querySelector('[data-item="ask"]');
  const askBox = dialog.querySelector('.wrapped-ask');
  askBox.checked = askable;
  const openBtn = dialog.querySelector('.wrapped-open');
  const laterBtn = dialog.querySelector('.wrapped-later');
  const errorLaterBtn = dialog.querySelector('.wrapped-error-later');
  const retryBtn = dialog.querySelector('.wrapped-retry');
  const showLogBtn = dialog.querySelector('.wrapped-show-log');
  const askLabel = dialog.querySelector('.wrapped-ask-label');
  const askSub = dialog.querySelector('.wrapped-ask-sub');
  const promptToggle = dialog.querySelector('.wrapped-prompt-toggle');
  const promptBlock = dialog.querySelector('.wrapped-prompt');
  const stepNode = dialog.querySelector('.wrapped-step');
  const witNode = dialog.querySelector('.wrapped-wit');
  const reopenBtn = dialog.querySelector('.wrapped-reopen');
  const regenerateBtn = dialog.querySelector('.wrapped-regenerate');
  const closeBtn = dialog.querySelector('.wrapped-close');
  const successTitle = dialog.querySelector('.wrapped-success-title');
  const successError = dialog.querySelector('.wrapped-success-error');
  const errorTitle = dialog.querySelector('.wrapped-error-title');
  const errorDetail = dialog.querySelector('.wrapped-error-detail');

  dialog.querySelector('#wrapped-dialog-title').textContent = copy.title;
  dialog.querySelector('.wrapped-sub').textContent = copy.subtitle;
  const generatingNode = dialog.querySelector('.wrapped-generating');
  generatingNode.setAttribute('data-i18n', 'ui.wrapped_generating');
  generatingNode.textContent = copy.generating;
  dialog.querySelector('.wrapped-intro-1 strong').textContent = copy.intro_line1;
  dialog.querySelector('.wrapped-intro-text').textContent = copy.intro_line2;
  dialog.querySelector('.wrapped-details-text').textContent = copy.details;
  const detailsNode = dialog.querySelector('.wrapped-details');
  const detailsSummary = detailsNode.querySelector('summary');
  const sourcesList = dialog.querySelector('.wrapped-sources');
  for (const source of copy.sources || []) {
    const item = document.createElement('li');
    item.append(text('strong', 'wrapped-source-name', source.name), text('code', 'wrapped-source-paths', source.paths));
    sourcesList.append(item);
  }
  // The arrow flips with the disclosure; it starts collapsed every time.
  const drawDetails = () => { detailsSummary.textContent = detailsNode.open ? copy.details_open : copy.details_closed; };
  detailsNode.addEventListener('toggle', drawDetails);
  const setDetailsOpen = open => { detailsNode.open = open; drawDetails(); };
  drawDetails();

  askLabel.textContent = copy.ask_label;
  askSub.textContent = copy.ask_sub;
  promptBlock.textContent = '"' + copy.ask_prompt + '"';
  successTitle.textContent = copy.success;
  reopenBtn.textContent = copy.reopen;
  regenerateBtn.textContent = copy.regenerate;
  openBtn.textContent = copy.open;
  laterBtn.textContent = copy.later;
  errorLaterBtn.textContent = copy.later;
  retryBtn.textContent = copy.retry;
  showLogBtn.textContent = copy.show_log;
  dialog.querySelector('.wrapped-fallback-hint').textContent = copy.fallback_hint;
  dialog.querySelector('.wrapped-fallback-chip').textContent = copy.fallback_command;

  // Loading copy is keyed by stage; the open step shows the render lines.
  const stageKey = value => (value === 'open' ? 'render' : value);
  const stageLines = value => {
    const lines = copy.loading_lines && copy.loading_lines[stageKey(value)];
    return Array.isArray(lines) && lines.length ? lines : [typeof translate === 'function' ? translate('[[i18n:ui.wrapped_generating]]') : copy.generating];
  };

  // Header gift button: name · 🎁 · 🔔 · ⚙️. Self-contained for the season.
  // Unseen = colored emoji; seen = line-style SVG matching #bell/#settings.
  const bell = document.querySelector('#bell');
  let giftBtn = document.querySelector('#wrapped-gift');
  if (seasonOpen && !giftBtn && bell?.parentNode) {
    giftBtn = document.createElement('button');
    giftBtn.type = 'button';
    giftBtn.className = 'icon';
    giftBtn.id = 'wrapped-gift';
    giftBtn.setAttribute('aria-label', copy.title || 'Your Year with Agents');
    giftBtn.textContent = GIFT_EMOJI;
    bell.parentNode.insertBefore(giftBtn, bell);
  }

  function markSeen() {
    if (seen) return;
    seen = true;
    post('settings:' + JSON.stringify({ wrapped_seen: true }));
    drawGift();
  }

  // The whole ask block exists only when an askable CLI is here; otherwise
  // nothing about asking shows, and Open sends ask_agents:false.
  function drawAsk() {
    const wasDisabled = askBox.disabled;
    askItem.hidden = !askable;
    askBox.disabled = !askable;
    if (!askable) {
      askBox.checked = false;
      setPromptOpen(false);
    } else if (wasDisabled) {
      askBox.checked = true;
    }
  }

  function drawGift() {
    if (!giftBtn) return;
    giftBtn.hidden = !on();
    if (seen) {
      if (!giftBtn.querySelector('svg')) {
        giftBtn.textContent = '';
        giftBtn.innerHTML = GIFT_LINE_SVG;
      }
    } else {
      giftBtn.textContent = GIFT_EMOJI;
    }
  }

  function stopWit() {
    if (witTimer) {
      clearInterval(witTimer);
      witTimer = null;
    }
  }

  // The ask line names the agent being asked; unknown falls back so the
  // literal token never shows.
  function fill(line) {
    return line.split(copy.agent_token).join(askAgentName || copy.agent_fallback);
  }

  // Step n of 4 with the ask opt-in, n of 3 without (detect, collect, [ask], write).
  // The stage is the backend's (wrapped.status), never a timer; the ask opt-in is
  // the status's ask_agents when it carries one, else what this dialog sent, and
  // an ask stage always counts the ask step so numbering stays contiguous.
  function stepLine() {
    const key = stageKey(stage);
    const askOn = key === 'ask' || (statusAsk !== null ? statusAsk : !!(lastParams && lastParams.ask_agents));
    const steps = askOn ? ['detect', 'collect', 'ask', 'render'] : ['detect', 'collect', 'render'];
    const n = Math.max(1, steps.indexOf(key) + 1);
    return copy.step_format
      .replace('{n}', String(n))
      .replace('{total}', String(steps.length))
      .replace('{name}', (copy.loading_steps && copy.loading_steps[key]) || '');
  }

  function drawLoading() {
    const lines = stageLines(stage);
    witNode.textContent = fill(lines[witIndex % lines.length]);
    stepNode.textContent = stepLine();
  }

  function startWit() {
    stopWit();
    witIndex = 0;
    drawLoading();
    witTimer = setInterval(() => {
      witIndex += 1;
      drawLoading();
    }, WIT_MS);
  }

  // A new stage or agent starts its own two lines from the first.
  function setStage(next, agentName) {
    const value = next || stage;
    const name = agentName || '';
    if (value === stage && name === askAgentName) return;
    stage = value;
    askAgentName = name;
    witIndex = 0;
    if (state === 'loading') drawLoading();
  }

  function setPromptOpen(open) {
    promptBlock.hidden = !open;
    promptToggle.textContent = open ? copy.prompt_open : copy.prompt_closed;
    promptToggle.setAttribute('aria-expanded', open ? 'true' : 'false');
  }

  function setDialogState(next, detail) {
    state = next;
    dialog.setAttribute('data-state', next);
    consentPane.hidden = next !== 'consent';
    loadingPane.hidden = next !== 'loading';
    successPane.hidden = next !== 'success';
    errorPane.hidden = next !== 'error';
    if (next === 'loading') {
      openBtn.disabled = true;
      startWit();
    } else {
      stopWit();
      openBtn.disabled = refreshing;
    }
    if (next === 'success') {
      reopening = false;
      reopenBtn.disabled = false;
      successError.hidden = true;
      successError.textContent = '';
    }
    if (next === 'error' && detail) {
      lastError = detail;
      errorTitle.textContent = detail.title || 'Could not open your Year with Agents';
      errorDetail.textContent = detail.message || '';
    }
  }

  function openConsent() {
    if (!on()) return;
    markSeen();
    if (opening) {
      if (!dialog.open && typeof dialog.showModal === 'function') dialog.showModal();
      return;
    }
    askBox.checked = askable;
    setPromptOpen(false);
    setDetailsOpen(false);
    regenerating = false;
    refreshing = false;
    drawAsk();
    // A persisted ready record goes straight to the ready state, never the
    // first page. Native then answers with a fresh lookup (renderWrappedRefresh).
    setDialogState(ready ? 'success' : 'consent');
    if (!dialog.open && typeof dialog.showModal === 'function') dialog.showModal();
    if (state === 'consent') openBtn.focus?.();
    else if (state === 'success') reopenBtn.focus?.();
    post('wrapped-refresh:');
  }

  function beginOpen() {
    if (opening) return;
    if (!on()) return;
    opening = true;
    regenerating = false;
    regeneratedPath = '';
    forgottenPath = '';
    readConsent = true;
    const params = { read_consent: true, ask_agents: askable && askBox.checked === true };
    lastParams = params;
    statusAsk = null;
    post('settings:' + JSON.stringify({ wrapped_read_consent: true }));
    stage = 'detect';
    askAgentName = '';
    setDialogState('loading');
    post('wrapped-open:' + JSON.stringify(params));
  }

  function mapFault(code, message) {
    const msg = message || '';
    switch (code) {
      case 'consent_required':
        return { title: 'Permission needed', message: msg || 'Your Year with Agents needs your consent to read local logs.' };
      case 'no_history':
        return { title: 'No agent history', message: msg || 'No agent history found on this device.' };
      case 'no_activity':
        return { title: 'Nothing this year', message: msg || 'No agent activity found this year.' };
      case 'timeout':
      case 'safety_cap':
        return { title: 'Timed out', message: msg || 'Your Year with Agents stopped making progress.' };
      case 'open_failed':
        return { title: 'Could not open the page', message: msg || 'Your Year with Agents was built, but the browser did not open.' };
      case 'method_not_found':
      case 'version_mismatch':
      case 'service_out_of_date':
        return { title: 'Fennec service is out of date, restart Fennec', message: msg || 'The background service does not know this Year with Agents action yet.' };
      case 'not_connected':
      case 'daemon_unavailable':
        return { title: 'Fennec is still starting', message: msg || 'The background service is not connected yet. Try again in a moment.' };
      case 'not_open':
        return { title: 'Nothing to open yet', message: msg || 'Open Your Year with Agents first.' };
      case 'page_missing':
        return { title: 'Your Year with Agents page is gone', message: msg || 'Your Year with Agents page is gone; open it again from the start.' };
      case 'render_failed':
        return { title: 'Could not draw your Year with Agents', message: msg || 'The page could not be written.' };
      default:
        return { title: 'Could not open your Year with Agents', message: msg || 'Something went wrong.' };
    }
  }

  // Backing out of a Regenerate consent (Not now or Escape) without a new run
  // forgets the old result here and in settings.json (the page file stays), so
  // the next entry click starts a fresh generate. Closing the ready screen
  // never gets here: regenerating is only true after Regenerate.
  function forgetRegenerated() {
    if (!regenerating || opening) return;
    forgottenPath = regeneratedPath;
    regeneratedPath = '';
    regenerating = false;
    ready = null;
    post('wrapped-clear:');
  }

  openBtn.onclick = beginOpen;
  laterBtn.onclick = () => {
    if (opening) return;
    askBox.checked = askable;
    forgetRegenerated();
    dialog.close();
  };
  if (typeof dialog.addEventListener === 'function') dialog.addEventListener('close', forgetRegenerated);
  errorLaterBtn.onclick = () => {
    opening = false;
    askBox.checked = askable;
    setDialogState('consent');
    dialog.close();
  };
  retryBtn.onclick = () => {
    opening = false;
    if (lastParams) {
      askBox.checked = !!lastParams.ask_agents;
    }
    beginOpen();
  };
  showLogBtn.onclick = () => post('wrapped-show-log:');
  promptToggle.onclick = () => setPromptOpen(promptBlock.hidden === true);
  // Open re-opens the same page: no new run, so no wrapped-open post.
  // One reopen at a time until native answers with renderWrappedReopen.
  reopenBtn.onclick = () => {
    if (state !== 'success' || reopening) return;
    reopening = true;
    reopenBtn.disabled = true;
    successError.hidden = true;
    successError.textContent = '';
    post('wrapped-reopen:');
  };
  // Regenerate is a fully fresh run: back to the consent page, the old ready
  // record forgotten here, and a new askable lookup asked of native (nothing
  // cached). Open stays off until that answer lands.
  regenerateBtn.onclick = () => {
    if (state !== 'success' || reopening) return;
    regeneratedPath = ready && ready.path ? ready.path : '';
    ready = null;
    regenerating = true;
    refreshing = true;
    askBox.checked = askable;
    setPromptOpen(false);
    setDetailsOpen(false);
    drawAsk();
    setDialogState('consent');
    post('wrapped-refresh:');
  };
  closeBtn.onclick = () => {
    reopening = false;
    askBox.checked = askable;
    setDialogState(ready ? 'success' : 'consent');
    if (dialog.open) dialog.close();
  };
  toggle.onclick = () => {
    enabled = !enabled;
    draw();
    post('settings:' + JSON.stringify({ agents_wrapped: enabled }));
  };
  if (giftBtn) giftBtn.onclick = openConsent;

  function draw() {
    card.hidden = !seasonOpen;
    toggle.setAttribute('aria-checked', String(enabled));
    drawAsk();
    drawGift();
    if (!on() && dialog.open) dialog.close();
  }

  window.renderAgentsWrapped = prefs => {
    if (!prefs || typeof prefs !== 'object') return;
    if ('agents_wrapped' in prefs) enabled = prefs.agents_wrapped !== false;
    readConsent = prefs.wrapped_read_consent === true;
    seen = prefs.wrapped_seen === true || readConsent;
    if ('askable_agents' in prefs) askable = prefs.askable_agents === true;
    if ('wrapped_ready' in prefs && !regenerating) ready = readyOf(prefs.wrapped_ready);
    draw();
  };
  window.setAgentsWrappedEnabled = on => { enabled = on !== false; draw(); };
  window.setAgentsWrappedAskable = on => { askable = on === true; drawAsk(); };
  window.agentsWrappedState = () => ({
    enabled, readConsent, open: dialog.open, ask: askBox.checked === true, askable, seen,
    gift: !!(giftBtn && !giftBtn.hidden), giftBeforeBell: !!(giftBtn && bell && giftBtn.nextElementSibling === bell),
    giftIcon: seen ? 'line' : 'emoji',
    state, opening, stage, reopening, ready: !!ready, readyPath: ready ? ready.path : '', refreshing, regenerating, promptOpen: promptBlock.hidden === false, detailsOpen: detailsNode.open === true, askDisabled: askBox.disabled === true,
    stallNormalMs: STALL_NORMAL_MS, stallAskMs: STALL_ASK_MS, safetyCapMs: SAFETY_CAP_MS
  });
  window.isAgentsWrappedAvailable = on;
  window.openAgentsWrapped = openConsent;

  // Native posts progress and terminal faults here.
  window.renderWrappedProgress = status => {
    if (!status || typeof status !== 'object') return;
    if (status.state === 'running' || status.state === 'loading') {
      opening = true;
      if (state !== 'loading') {
        stage = 'detect';
        askAgentName = '';
        statusAsk = null;
        setDialogState('loading');
      }
      statusAsk = typeof status.ask_agents === 'boolean' ? status.ask_agents : statusAsk;
      setStage(status.stage, status.agent_name);
      if (state === 'loading') drawLoading();
      return;
    }
    if (status.state === 'done') {
      opening = false;
      stopWit();
      askBox.checked = askable;
      ready = (status.result && status.result.path) ? { path: status.result.path, generated_at: new Date().toISOString() } : { path: '', generated_at: '' };
      regenerating = false;
      regeneratedPath = '';
      forgottenPath = '';
      setDialogState('success');
      return;
    }
    if (status.state === 'error') {
      opening = false;
      const mapped = mapFault(status.code, status.message);
      setDialogState('error', mapped);
    }
  };

  window.renderWrappedFault = (code, message) => {
    opening = false;
    if (!dialog.open && typeof dialog.showModal === 'function') dialog.showModal();
    setDialogState('error', mapFault(code, message));
  };

  // Native answers the fresh lookup here: { askable_agents, ready } from
  // wrapped.refresh, or { ok: false } when the service could not be asked.
  window.renderWrappedRefresh = result => {
    refreshing = false;
    if (result && result.ok !== false) {
      if ('askable_agents' in result) askable = result.askable_agents === true;
      if (!regenerating && 'ready' in result) ready = readyOf(result.ready);
    }
    drawAsk();
    if (!opening && dialog.open && !reopening) {
      if (state === 'success' && !ready) setDialogState('consent');
      else if (state === 'consent' && ready && !regenerating) setDialogState('success');
    }
    openBtn.disabled = state === 'loading';
  };

  // Native answers a reopen here: { ok: true } or { ok: false, code, message }.
  // A failed open stays in the success state with the error shown.
  window.renderWrappedReopen = result => {
    reopening = false;
    reopenBtn.disabled = false;
    if (result && result.ok === false) {
      const mapped = mapFault(result.code, result.message);
      successError.textContent = mapped.title + '. ' + mapped.message;
      successError.hidden = false;
    } else {
      successError.hidden = true;
      successError.textContent = '';
    }
  };

  // Expose mapping for tests.
  window.wrappedMapFault = mapFault;
  window.wrappedSetDialogState = setDialogState;
  window.wrappedBeginOpen = beginOpen;

  draw();
})();
