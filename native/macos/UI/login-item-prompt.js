// Post-onboarding launch-at-login prompt (FEN-1206).
// Shown once in the menu bar after the user signs in and finishes Get Started,
// only if launch at login is not already enabled or previously decided.
(() => {
  const main = document.querySelector('main');
  const notice = document.querySelector('#notice');
  if (!main) return;

  const card = document.createElement('div');
  card.id = 'login-item-prompt';
  card.className = 'card login-item-prompt';
  card.setAttribute('role', 'region');
  card.setAttribute('aria-labelledby', 'login-item-prompt-title');
  card.hidden = true;

  const title = document.createElement('h2');
  title.id = 'login-item-prompt-title';
  title.className = 'login-item-prompt-title';
  title.textContent = '[[i18n:ui.login_item_prompt_title]]';

  const body = document.createElement('p');
  body.className = 'login-item-prompt-body';
  body.textContent = '[[i18n:ui.login_item_prompt_body]]';

  const actions = document.createElement('div');
  actions.className = 'login-item-prompt-actions';

  const enableBtn = document.createElement('button');
  enableBtn.type = 'button';
  enableBtn.className = 'login-item-prompt-enable';
  enableBtn.textContent = '[[i18n:ui.login_item_prompt_enable]]';

  const dismissBtn = document.createElement('button');
  dismissBtn.type = 'button';
  dismissBtn.className = 'login-item-prompt-dismiss';
  dismissBtn.textContent = '[[i18n:ui.login_item_prompt_dismiss]]';

  actions.append(enableBtn, dismissBtn);
  card.append(title, body, actions);
  if (notice && notice.parentElement === main) notice.insertAdjacentElement('afterend', card);
  else main.prepend(card);

  const prefs = { known: false, done: false, prompted: false };
  const loginItem = { known: false, supported: false, enabled: false, initialized: false };
  let savingPrompted = false;
  let enabling = false;
  let activeTab = 'sessions';

  function markPrompted() {
    if (savingPrompted) return;
    savingPrompted = true;
    prefs.prompted = true;
    send('settings:' + JSON.stringify({ login_item_prompted: true }));
  }

  function shouldShow() {
    if (typeof authorized === 'undefined' || !authorized) return false;
    if (document.body?.classList.contains('is-onboarding')) return false;
    if (!prefs.known || !prefs.done || prefs.prompted || savingPrompted) return false;
    if (!loginItem.known || !loginItem.supported || loginItem.enabled || loginItem.initialized) return false;
    const gsCard = document.querySelector('#get-started');
    if (gsCard && !gsCard.hidden) return false;
    if (activeTab !== 'sessions' && activeTab !== 'agents') return false;
    return true;
  }

  function render(tabName) {
    if (typeof tabName === 'string') activeTab = tabName;
    const visible = shouldShow();
    card.hidden = !visible;
    if (!visible && !enabling) {
      enableBtn.disabled = false;
      dismissBtn.disabled = false;
    }
  }

  enableBtn.onclick = () => {
    if (enabling) return;
    enabling = true;
    enableBtn.disabled = true;
    dismissBtn.disabled = true;
    send('login-item:on');
  };

  dismissBtn.onclick = () => {
    if (enabling) return;
    markPrompted();
    render();
  };

  window.renderLoginItemPrompt = render;

  const origPrefs = window.renderPreferences;
  if (typeof origPrefs === 'function') {
    window.renderPreferences = value => {
      const out = origPrefs(value);
      prefs.known = true;
      prefs.done = prefs.done || value?.get_started_done === true;
      if (value?.login_item_prompted === true) {
        prefs.prompted = true;
        savingPrompted = false;
      } else if (!savingPrompted) {
        prefs.prompted = false;
      }
      render();
      return out;
    };
  }

  const origLoginItem = window.renderLoginItem;
  if (typeof origLoginItem === 'function') {
    window.renderLoginItem = value => {
      const out = origLoginItem(value);
      if (value && typeof value === 'object') {
        loginItem.known = true;
        loginItem.supported = !!value.supported;
        loginItem.enabled = !!value.enabled;
        loginItem.initialized = !!value.initialized;
        if (enabling) {
          enabling = false;
          if (!value.error && (loginItem.enabled || loginItem.initialized)) {
            markPrompted();
          } else {
            enableBtn.disabled = false;
            dismissBtn.disabled = false;
          }
        }
      }
      render();
      return out;
    };
  }

  for (const name of ['renderAuthorized', 'renderSignedOut']) {
    const original = window[name];
    if (typeof original !== 'function') continue;
    window[name] = (...args) => {
      const out = original(...args);
      if (name === 'renderSignedOut') {
        enabling = false;
        enableBtn.disabled = false;
        dismissBtn.disabled = false;
      }
      render();
      return out;
    };
  }
})();
