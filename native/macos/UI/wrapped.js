// Agents Wrapped: Settings entry, header gift button, and consent page.
// All copy comes from wrapped-copy.js, generated from
// internal/wrapped/consent.go, so the panel and `fen wrapped` say the same.
// The required item (read local logs) is remembered; the optional item
// (ask up to 3 agents for a note) starts unchecked every time and is hidden
// when no askable CLI is present.
(() => {
  const copy = window.WRAPPED_COPY;
  const card = document.querySelector('#agents-wrapped-card');
  const entry = document.querySelector('#agents-wrapped-open');
  if (!copy || !card || !entry) return;
  const post = message => (typeof send === 'function' ? send(message) : window.webkit?.messageHandlers?.fennec?.postMessage(message));

  // Always available — no developer toggle gates Wrapped.
  let enabled = true;
  let readConsent = false;
  let askable = true;
  let seen = false;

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
  dialog.innerHTML =
    '<div class="wrapped-head"><strong id="wrapped-dialog-title"></strong><p class="wrapped-sub"></p></div>' +
    '<label class="wrapped-item" data-item="read"><input type="checkbox" class="wrapped-read" checked disabled required><span class="wrapped-lines"></span></label>' +
    '<label class="wrapped-item" data-item="ask"><input type="checkbox" class="wrapped-ask"><span class="wrapped-lines"></span></label>' +
    '<div class="wrapped-actions"><button type="button" class="wrapped-later"></button><button type="button" class="wrapped-open"></button></div>';
  document.body?.append(dialog);

  const readItem = dialog.querySelector('[data-item="read"]');
  const askItem = dialog.querySelector('[data-item="ask"]');
  const readBox = dialog.querySelector('.wrapped-read');
  const askBox = dialog.querySelector('.wrapped-ask');
  const openBtn = dialog.querySelector('.wrapped-open');
  const laterBtn = dialog.querySelector('.wrapped-later');

  dialog.querySelector('#wrapped-dialog-title').textContent = copy.title;
  dialog.querySelector('.wrapped-sub').textContent = copy.subtitle;
  const readLines = readItem.querySelector('.wrapped-lines');
  for (const line of copy.read) readLines.append(text('span', 'wrapped-line', line));

  // Match the CLI print order: intro → quoted prompt → cost → question LAST.
  const askLines = askItem.querySelector('.wrapped-lines');
  for (const line of copy.ask_intro) askLines.append(text('span', 'wrapped-line', line));
  askLines.append(text('pre', 'wrapped-prompt', '"' + copy.ask_prompt + '"'));
  askLines.append(text('span', 'wrapped-line', copy.ask_cost));
  askLines.append(text('span', 'wrapped-question', copy.ask_question));
  openBtn.textContent = copy.open;
  laterBtn.textContent = copy.later;

  // The required item cannot be unchecked.
  readBox.onclick = event => { event.preventDefault?.(); readBox.checked = true; };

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
    askItem.hidden = !askable;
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

  function openConsent() {
    if (!enabled) return;
    markSeen();
    readBox.checked = true;
    askBox.checked = false;
    drawAsk();
    if (!dialog.open && typeof dialog.showModal === 'function') dialog.showModal();
    openBtn.focus?.();
  }

  openBtn.onclick = () => {
    readConsent = true;
    post('settings:' + JSON.stringify({ wrapped_read_consent: true }));
    post('wrapped-open:' + JSON.stringify({ read_consent: true, ask_agents: askable && askBox.checked === true }));
    askBox.checked = false;
    dialog.close();
  };
  laterBtn.onclick = () => { askBox.checked = false; dialog.close(); };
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
    // Always on; agents_wrapped is ignored (developer toggle removed).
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
    giftIcon: seen ? 'line' : 'emoji'
  });
  window.openAgentsWrapped = openConsent;
  draw();
})();
