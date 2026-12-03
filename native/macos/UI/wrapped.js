// Agents Wrapped (developer options): the Settings entry and its consent
// page. All copy comes from wrapped-copy.js, generated from
// internal/wrapped/consent.go, so the panel and `fen wrapped` say the same.
// The required item (read local logs) is remembered; the optional item
// (ask up to 3 agents for a note) starts unchecked every time.
(() => {
  const copy = window.WRAPPED_COPY;
  const card = document.querySelector('#agents-wrapped-card');
  const entry = document.querySelector('#agents-wrapped-open');
  if (!copy || !card || !entry) return;
  const post = message => (typeof send === 'function' ? send(message) : window.webkit?.messageHandlers?.fennec?.postMessage(message));

  let enabled = false;
  let readConsent = false;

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
    '<label class="wrapped-item" data-item="ask"><input type="checkbox" class="wrapped-ask"><span class="wrapped-lines"><span class="wrapped-question"></span></span></label>' +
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
  const askLines = askItem.querySelector('.wrapped-lines');
  askLines.querySelector('.wrapped-question').textContent = copy.ask_question;
  for (const line of copy.ask_intro) askLines.append(text('span', 'wrapped-line', line));
  askLines.append(text('pre', 'wrapped-prompt', copy.ask_prompt));
  askLines.append(text('span', 'wrapped-line', copy.ask_cost));
  openBtn.textContent = copy.open;
  laterBtn.textContent = copy.later;

  // The required item cannot be unchecked.
  readBox.onclick = event => { event.preventDefault?.(); readBox.checked = true; };

  function openConsent() {
    if (!enabled) return;
    readBox.checked = true;
    askBox.checked = false;
    if (!dialog.open && typeof dialog.showModal === 'function') dialog.showModal();
    openBtn.focus?.();
  }

  openBtn.onclick = () => {
    readConsent = true;
    post('settings:' + JSON.stringify({ wrapped_read_consent: true }));
    post('wrapped-open:' + JSON.stringify({ read_consent: true, ask_agents: askBox.checked === true }));
    askBox.checked = false;
    dialog.close();
  };
  laterBtn.onclick = () => { askBox.checked = false; dialog.close(); };
  entry.onclick = openConsent;

  function draw() {
    card.hidden = !enabled;
    if (!enabled && dialog.open) dialog.close();
  }

  window.renderAgentsWrapped = prefs => {
    if (!prefs || typeof prefs !== 'object') return;
    enabled = prefs.agents_wrapped === true;
    readConsent = prefs.wrapped_read_consent === true;
    draw();
  };
  window.setAgentsWrappedEnabled = on => { enabled = on === true; draw(); };
  window.agentsWrappedState = () => ({ enabled, readConsent, open: dialog.open, ask: askBox.checked === true });
  window.openAgentsWrapped = openConsent;
  draw();
})();
