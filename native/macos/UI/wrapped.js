// Agents Wrapped: Settings entry, header gift button, and consent page.
// All copy comes from wrapped-copy.js, generated from
// internal/wrapped/consent.go, so the panel and `fen wrapped` say the same.
// The read item is plain info (local counts only). The optional ask item
// starts unchecked every time; when no askable CLI is present it stays
// visible but disabled. Opening keeps the dialog in a loading state until
// the page opens or an error lands.
(() => {
  const copy = window.WRAPPED_COPY;
  const card = document.querySelector('#agents-wrapped-card');
  const entry = document.querySelector('#agents-wrapped-open');
  if (!copy || !card || !entry) return;
  const post = message => (typeof send === 'function' ? send(message) : window.webkit?.messageHandlers?.fennec?.postMessage(message));

  // Stall windows mirror internal/wrapped/liveness.go (ms).
  const STALL_NORMAL_MS = 60 * 1000;
  const STALL_ASK_MS = 180 * 1000;
  const SAFETY_CAP_MS = 15 * 60 * 1000;
  const WIT_MS = 2500;

  let enabled = true;
  let readConsent = false;
  let askable = true;
  let seen = false;
  let opening = false;
  let state = 'consent'; // consent | loading | error
  let stageLabel = '';
  let witIndex = 0;
  let witTimer = null;
  let lastError = null;
  let lastParams = null;

  const text = (tag, className, value) => {
    const node = document.createElement(tag);
    if (className) node.className = className;
    node.textContent = value;
    return node;
  };

  entry.querySelector('#agents-wrapped-label').textContent = copy.title;
  card.querySelector('#agents-wrapped-sub').textContent = copy.subtitle;

  const dialog = document.createElement('dialog');
  dialog.id = 'wrapped-dialog';
  dialog.className = 'developer-dialog wrapped-dialog';
  dialog.setAttribute('aria-labelledby', 'wrapped-dialog-title');
  dialog.setAttribute('data-state', 'consent');
  dialog.innerHTML =
    '<div class="wrapped-pane" data-pane="consent">' +
      '<div class="wrapped-head"><strong id="wrapped-dialog-title"></strong><p class="wrapped-sub"></p></div>' +
      '<div class="wrapped-item wrapped-info" data-item="read"><span class="wrapped-lines"></span></div>' +
      '<label class="wrapped-item" data-item="ask"><input type="checkbox" class="wrapped-ask"><span class="wrapped-lines"></span></label>' +
      '<p class="wrapped-ask-unavailable" hidden></p>' +
      '<div class="wrapped-actions"><button type="button" class="wrapped-later"></button><button type="button" class="wrapped-open"></button></div>' +
    '</div>' +
    '<div class="wrapped-pane" data-pane="loading" hidden>' +
      '<div class="wrapped-head"><strong class="wrapped-generating"></strong><p class="wrapped-stage"></p></div>' +
      '<div class="wrapped-loading"><span class="wrapped-spinner" aria-hidden="true"></span><p class="wrapped-wit"></p></div>' +
    '</div>' +
    '<div class="wrapped-pane" data-pane="error" hidden>' +
      '<div class="wrapped-head"><strong class="wrapped-error-title"></strong><p class="wrapped-error-detail"></p></div>' +
      '<div class="wrapped-fallback"><span class="wrapped-fallback-hint"></span> <code class="wrapped-fallback-chip"></code></div>' +
      '<div class="wrapped-actions">' +
        '<button type="button" class="wrapped-show-log"></button>' +
        '<button type="button" class="wrapped-later wrapped-error-later"></button>' +
        '<button type="button" class="wrapped-retry"></button>' +
      '</div>' +
    '</div>';
  document.body?.append(dialog);

  const consentPane = dialog.querySelector('[data-pane="consent"]');
  const loadingPane = dialog.querySelector('[data-pane="loading"]');
  const errorPane = dialog.querySelector('[data-pane="error"]');
  const askItem = dialog.querySelector('[data-item="ask"]');
  const askBox = dialog.querySelector('.wrapped-ask');
  const askUnavailable = dialog.querySelector('.wrapped-ask-unavailable');
  const openBtn = dialog.querySelector('.wrapped-open');
  const laterBtn = dialog.querySelector('.wrapped-later');
  const errorLaterBtn = dialog.querySelector('.wrapped-error-later');
  const retryBtn = dialog.querySelector('.wrapped-retry');
  const showLogBtn = dialog.querySelector('.wrapped-show-log');
  const stageNode = dialog.querySelector('.wrapped-stage');
  const witNode = dialog.querySelector('.wrapped-wit');
  const errorTitle = dialog.querySelector('.wrapped-error-title');
  const errorDetail = dialog.querySelector('.wrapped-error-detail');

  dialog.querySelector('#wrapped-dialog-title').textContent = copy.title;
  dialog.querySelector('.wrapped-sub').textContent = copy.subtitle;
  dialog.querySelector('.wrapped-generating').textContent = copy.generating;
  const readLines = dialog.querySelector('[data-item="read"] .wrapped-lines');
  for (const line of copy.read) readLines.append(text('span', 'wrapped-line', line));

  const askLines = askItem.querySelector('.wrapped-lines');
  for (const line of copy.ask_intro) askLines.append(text('span', 'wrapped-line', line));
  askLines.append(text('pre', 'wrapped-prompt', '"' + copy.ask_prompt + '"'));
  askLines.append(text('span', 'wrapped-line', copy.ask_cost));
  askLines.append(text('span', 'wrapped-question', copy.ask_question));
  askUnavailable.textContent = copy.ask_unavailable;
  openBtn.textContent = copy.open;
  laterBtn.textContent = copy.later;
  errorLaterBtn.textContent = copy.later;
  retryBtn.textContent = copy.retry;
  showLogBtn.textContent = copy.show_log;
  dialog.querySelector('.wrapped-fallback-hint').textContent = copy.fallback_hint;
  dialog.querySelector('.wrapped-fallback-chip').textContent = copy.fallback_command;

  const witLines = Array.isArray(copy.loading_lines) && copy.loading_lines.length ? copy.loading_lines : ['Generating your Wrapped…'];

  // Header gift button: name · 🎁 · 🔔 · ⚙️. Self-contained for the season.
  // Unseen = colored emoji; seen = line-style SVG matching #bell/#settings.
  const GIFT_EMOJI = '\u{1F381}';
  const GIFT_LINE_SVG =
    '<svg viewBox="0 0 20 20" aria-hidden="true">' +
    '<path d="M10 7.8s-2.7-3.3-4.1-2.3c-1 .7-.2 2.3 2.1 2.3"/>' +
    '<path d="M10 7.8s2.7-3.3 4.1-2.3c1 .7.2 2.3-2.1 2.3"/>' +
    '<path d="M3.5 7.8h13v2.3H3.5z"/>' +
    '<path d="M4.5 10.1h11v6.4H4.5z"/>' +
    '<path d="M10 7.8v8.7"/>' +
    '</svg>';
  const bell = document.querySelector('#bell');
  let giftBtn = document.querySelector('#wrapped-gift');
  if (!giftBtn && bell?.parentNode) {
    giftBtn = document.createElement('button');
    giftBtn.type = 'button';
    giftBtn.className = 'icon';
    giftBtn.id = 'wrapped-gift';
    giftBtn.setAttribute('aria-label', copy.title || 'Agents Wrapped');
    giftBtn.textContent = GIFT_EMOJI;
    bell.parentNode.insertBefore(giftBtn, bell);
  }

  function markSeen() {
    if (seen) return;
    seen = true;
    post('settings:' + JSON.stringify({ wrapped_seen: true }));
    drawGift();
  }

  function drawAsk() {
    askItem.hidden = false;
    askUnavailable.hidden = askable;
    askBox.disabled = !askable;
    if (!askable) askBox.checked = false;
  }

  function drawGift() {
    if (!giftBtn) return;
    giftBtn.hidden = !enabled;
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

  function startWit() {
    stopWit();
    witIndex = 0;
    witNode.textContent = witLines[0];
    witTimer = setInterval(() => {
      witIndex = (witIndex + 1) % witLines.length;
      witNode.textContent = witLines[witIndex];
    }, WIT_MS);
  }

  function setDialogState(next, detail) {
    state = next;
    dialog.setAttribute('data-state', next);
    consentPane.hidden = next !== 'consent';
    loadingPane.hidden = next !== 'loading';
    errorPane.hidden = next !== 'error';
    if (next === 'loading') {
      stageLabel = (detail && detail.stage_label) || stageLabel || 'Generating your Wrapped…';
      stageNode.textContent = stageLabel;
      openBtn.disabled = true;
      startWit();
    } else {
      stopWit();
      openBtn.disabled = false;
    }
    if (next === 'error' && detail) {
      lastError = detail;
      errorTitle.textContent = detail.title || 'Could not open your Wrapped';
      errorDetail.textContent = detail.message || '';
    }
  }

  function openConsent() {
    if (!enabled) return;
    markSeen();
    if (opening) {
      if (!dialog.open && typeof dialog.showModal === 'function') dialog.showModal();
      return;
    }
    askBox.checked = false;
    drawAsk();
    setDialogState('consent');
    if (!dialog.open && typeof dialog.showModal === 'function') dialog.showModal();
    openBtn.focus?.();
  }

  function beginOpen() {
    if (opening) return;
    if (!enabled) return;
    opening = true;
    readConsent = true;
    const params = { read_consent: true, ask_agents: askable && askBox.checked === true };
    lastParams = params;
    post('settings:' + JSON.stringify({ wrapped_read_consent: true }));
    setDialogState('loading', { stage_label: 'Looking for your agents…' });
    post('wrapped-open:' + JSON.stringify(params));
  }

  function mapFault(code, message) {
    const msg = message || '';
    switch (code) {
      case 'consent_required':
        return { title: 'Permission needed', message: msg || 'Agents Wrapped needs your consent to read local logs.' };
      case 'no_history':
        return { title: 'No agent history', message: msg || 'No agent history found on this computer.' };
      case 'no_activity':
        return { title: 'Nothing this year', message: msg || 'No agent activity found this year.' };
      case 'timeout':
      case 'safety_cap':
        return { title: 'Timed out', message: msg || 'Wrapped stopped making progress.' };
      case 'open_failed':
        return { title: 'Could not open the page', message: msg || 'Your Wrapped was built, but the browser did not open.' };
      case 'method_not_found':
      case 'version_mismatch':
      case 'service_out_of_date':
        return { title: 'Fennec service is out of date, restart Fennec', message: msg || 'The background service does not know this Wrapped action yet.' };
      case 'not_connected':
      case 'daemon_unavailable':
        return { title: 'Fennec is still starting', message: msg || 'The background service is not connected yet. Try again in a moment.' };
      case 'render_failed':
        return { title: 'Could not draw your Wrapped', message: msg || 'The page could not be written.' };
      default:
        return { title: 'Could not open your Wrapped', message: msg || 'Something went wrong.' };
    }
  }

  openBtn.onclick = beginOpen;
  laterBtn.onclick = () => {
    if (opening) return;
    askBox.checked = false;
    dialog.close();
  };
  errorLaterBtn.onclick = () => {
    opening = false;
    askBox.checked = false;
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
  entry.onclick = openConsent;
  if (giftBtn) giftBtn.onclick = openConsent;

  function draw() {
    card.hidden = !enabled;
    drawAsk();
    drawGift();
    if (!enabled && dialog.open) dialog.close();
  }

  window.renderAgentsWrapped = prefs => {
    if (!prefs || typeof prefs !== 'object') return;
    enabled = true;
    readConsent = prefs.wrapped_read_consent === true;
    seen = prefs.wrapped_seen === true || readConsent;
    if ('askable_agents' in prefs) askable = prefs.askable_agents === true;
    draw();
  };
  window.setAgentsWrappedEnabled = on => { enabled = on !== false; draw(); };
  window.setAgentsWrappedAskable = on => { askable = on === true; drawAsk(); };
  window.agentsWrappedState = () => ({
    enabled, readConsent, open: dialog.open, ask: askBox.checked === true, askable, seen,
    gift: !!(giftBtn && !giftBtn.hidden), giftBeforeBell: !!(giftBtn && bell && giftBtn.nextElementSibling === bell),
    giftIcon: seen ? 'line' : 'emoji',
    state, opening, stageLabel, askDisabled: askBox.disabled === true,
    stallNormalMs: STALL_NORMAL_MS, stallAskMs: STALL_ASK_MS, safetyCapMs: SAFETY_CAP_MS
  });
  window.openAgentsWrapped = openConsent;

  // Native posts progress and terminal faults here.
  window.renderWrappedProgress = status => {
    if (!status || typeof status !== 'object') return;
    if (status.stage_label) {
      stageLabel = status.stage_label;
      stageNode.textContent = stageLabel;
    }
    if (status.state === 'running' || status.state === 'loading') {
      opening = true;
      if (state !== 'loading') setDialogState('loading', status);
      else if (status.stage_label) stageNode.textContent = status.stage_label;
      return;
    }
    if (status.state === 'done') {
      opening = false;
      stopWit();
      askBox.checked = false;
      if (dialog.open) dialog.close();
      setDialogState('consent');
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

  // Expose mapping for tests.
  window.wrappedMapFault = mapFault;
  window.wrappedSetDialogState = setDialogState;
  window.wrappedBeginOpen = beginOpen;

  draw();
})();
