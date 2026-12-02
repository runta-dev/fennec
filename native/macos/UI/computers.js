// Multi-cloud-computer management in Computers: create an independent cloud
// computer (with explicit billing confirmation and progress), switch the active
// cloud computer, and delete independent cloud computers.
(() => {
  const t = token => (typeof translate === 'function' ? translate(token) : token);
  const el = (tag, className, text) => {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  };
  const svg = body => '<svg viewBox="0 0 20 20" aria-hidden="true">' + body + '</svg>';
  const cloudIcon = svg('<path d="M5.8 15.2h8.6a3.4 3.4 0 0 0 .35-6.78A4.9 4.9 0 0 0 5.1 7.2a3.9 3.9 0 0 0 .7 8Z"/>');
  const plusIcon = svg('<path d="M10 4.5v11M4.5 10h11"/>');
  const closeIcon = svg('<path d="m6 6 8 8M14 6l-8 8"/>');

  let state = null;       // last cloud.computers.list payload
  let busyCreate = false;
  let busySelect = '';
  let busyDelete = '';
  let removeTarget = null;
  let listError = '';

  const card = el('div', 'card runtime-metrics-card cloud-computers-card');
  card.id = 'cloud-computers-card';
  card.hidden = true;
  const cardHead = el('div', 'tailnet-card-top');
  const cardBody = el('div', 'tailnet-body');
  card.append(cardHead, cardBody);
  const computersSection = document.querySelector('#computers');
  const tailnetCard = document.querySelector('#tailnet-card');
  if (tailnetCard && tailnetCard.parentElement === computersSection) {
    computersSection.insertBefore(card, tailnetCard);
  } else {
    computersSection?.append(card);
  }

  // Create confirmation dialog (creating a new cloud computer incurs usage charges).
  const createDialog = el('dialog', 'developer-dialog cloud-computer-dialog');
  createDialog.id = 'cloud-create-dialog';
  createDialog.tabIndex = -1;
  createDialog.setAttribute('aria-labelledby', 'cloud-create-title');
  createDialog.innerHTML =
    '<div class="developer-dialog-head"><strong id="cloud-create-title">[[i18n:ui.cloud_new_title]]</strong>' +
    '<button type="button" class="developer-close" id="cloud-create-close" aria-label="[[i18n:ui.close]]">×</button></div>' +
    '<form class="byoc-form" id="cloud-create-form" autocomplete="off">' +
    '<label class="byoc-field"><span id="cloud-create-name-label">[[i18n:ui.cloud_new_name]]</span>' +
    '<input id="cloud-create-name" spellcheck="false" maxlength="64" placeholder="[[i18n:ui.cloud_new_name_placeholder]]"></label>' +
    '<p class="byoc-note" id="cloud-create-cost">[[i18n:ui.cloud_new_cost_note]]</p>' +
    '</form>' +
    '<div class="byoc-footer"><p class="byoc-status" id="cloud-create-status" role="status"></p>' +
    '<div class="cloud-dialog-actions">' +
    '<button type="button" class="tailnet-secondary" id="cloud-create-cancel">[[i18n:ui.cancel]]</button>' +
    '<button type="button" class="developer-custom-apply" id="cloud-create-submit">[[i18n:ui.cloud_new_confirm]]</button>' +
    '</div></div>';
  document.body?.append(createDialog);

  // Remove confirmation dialog for independent cloud computers.
  const removeDialog = el('dialog', 'developer-dialog cloud-computer-dialog');
  removeDialog.id = 'cloud-remove-dialog';
  removeDialog.tabIndex = -1;
  removeDialog.setAttribute('aria-labelledby', 'cloud-remove-title');
  removeDialog.innerHTML =
    '<div class="developer-dialog-head"><strong id="cloud-remove-title">[[i18n:ui.cloud_remove_title]]</strong>' +
    '<button type="button" class="developer-close" id="cloud-remove-close" aria-label="[[i18n:ui.close]]">×</button></div>' +
    '<p class="cloud-remove-name" id="cloud-remove-name"></p>' +
    '<p class="byoc-note" id="cloud-remove-note">[[i18n:ui.cloud_remove_warning]]</p>' +
    '<div class="byoc-footer"><p class="byoc-status" id="cloud-remove-status" role="status"></p>' +
    '<div class="cloud-dialog-actions">' +
    '<button type="button" class="tailnet-secondary" id="cloud-remove-cancel">[[i18n:ui.cancel]]</button>' +
    '<button type="button" class="developer-custom-apply cloud-danger-btn" id="cloud-remove-submit">[[i18n:ui.cloud_remove_confirm]]</button>' +
    '</div></div>';
  document.body?.append(removeDialog);

  const $c = sel => createDialog.querySelector(sel);
  const $r = sel => removeDialog.querySelector(sel);

  function statusText(st) {
    switch (st) {
      case 'running': return t('[[i18n:ui.cloud_state_running]]');
      case 'provisioning':
      case 'starting':
      case 'creating': return t('[[i18n:ui.cloud_state_starting]]');
      case 'stopped':
      case 'shutdown': return t('[[i18n:ui.cloud_state_stopped]]');
      case 'paused':
      case 'suspended': return t('[[i18n:ui.cloud_state_paused]]');
      default: return t('[[i18n:ui.cloud_status_checking]]');
    }
  }

  function specText(item) {
    const parts = [statusText(item.status)];
    if (item.vcpus > 0) parts.push(item.vcpus + ' vCPU');
    if (item.memory_max_mib > 0) parts.push(Math.max(1, Math.round(item.memory_max_mib / 1024)) + ' GiB');
    return parts.join(' · ');
  }

  function drawCard() {
    if (!state || state.hidden) {
      card.hidden = true;
      return;
    }
    card.hidden = false;
    cardHead.replaceChildren();
    cardBody.replaceChildren();

    const head = el('div', 'runtime-metrics-head');
    const titleWrap = el('span', 'runtime-metrics-title-wrap');
    const icon = el('span', 'billing-field-icon');
    icon.setAttribute('aria-hidden', 'true');
    icon.innerHTML = cloudIcon;
    titleWrap.append(icon, el('span', 'runtime-metrics-title', t('[[i18n:ui.cloud_computers_title]]')));
    head.append(titleWrap);

    const addBtn = el('button', 'tailnet-head-add');
    addBtn.type = 'button';
    addBtn.id = 'cloud-computers-new';
    addBtn.disabled = busyCreate || !!state.creating;
    addBtn.innerHTML = plusIcon;
    addBtn.append(el('span', '', t('[[i18n:ui.cloud_new_button]]')));
    addBtn.onclick = openCreate;
    head.append(addBtn);
    cardHead.append(head);

    if (listError) {
      cardBody.append(el('p', 'tailnet-message tailnet-empty', t('[[i18n:ui.cloud_computers_unavailable]]')));
      return;
    }

    const list = el('div', 'tailnet-devices');

    if (busyCreate || state.creating) {
      const row = el('div', 'tailnet-device');
      const main = el('div', 'tailnet-device-main');
      const tile = el('span', 'tailnet-os');
      tile.innerHTML = cloudIcon;
      const text = el('div', 'tailnet-device-text');
      const line = el('div', 'tailnet-name-line');
      line.append(el('span', 'tailnet-device-name', state.creating_name || t('[[i18n:ui.cloud_computer]]')));
      const sub = el('span', 'tailnet-device-sub');
      sub.append(el('span', 'tailnet-spinner'), document.createTextNode(t('[[i18n:ui.creating]]')));
      text.append(line, sub);
      main.append(tile, text);
      row.append(main);
      list.append(row);
    }

    const items = Array.isArray(state.computers) ? state.computers : [];
    for (const item of items) {
      const deleting = busyDelete === item.id || state.deleting_id === item.id;
      const switching = busySelect === item.id;
      const row = el('div', 'tailnet-device' + (item.status !== 'running' && !item.active ? ' is-offline' : ''));
      const main = el('div', 'tailnet-device-main');
      const tile = el('span', 'tailnet-os');
      tile.innerHTML = cloudIcon;
      const text = el('div', 'tailnet-device-text');
      const line = el('div', 'tailnet-name-line');
      const nameEl = el('span', 'tailnet-device-name', item.name || t('[[i18n:ui.cloud_computer]]'));
      nameEl.title = item.name || t('[[i18n:ui.cloud_computer]]');
      line.append(nameEl);
      text.append(line);
      const sub = el('span', 'tailnet-device-sub');
      if (deleting || switching) {
        sub.append(el('span', 'tailnet-spinner'), document.createTextNode(t(deleting ? '[[i18n:ui.deleting_cloud_computer]]' : '[[i18n:ui.cloud_switching]]')));
      } else {
        sub.append(el('span', 'tailnet-dot' + (item.status === 'running' ? ' is-online' : '')), document.createTextNode(specText(item)));
      }
      text.append(sub);
      main.append(tile, text);

      const side = el('div', 'tailnet-device-side');
      if (item.can_delete && !deleting) {
        const rm = el('button', 'tailnet-remove');
        rm.type = 'button';
        rm.innerHTML = closeIcon;
        rm.title = rm.ariaLabel = t('[[i18n:ui.cloud_remove_button]]');
        rm.disabled = !!busyDelete || !!busySelect || busyCreate;
        rm.onclick = () => openRemove(item);
        side.append(rm);
      }
      if (item.active) {
        side.append(el('span', 'tailnet-primary-badge', t('[[i18n:ui.cloud_active_badge]]')));
      } else if (!deleting) {
        const sw = el('button', 'tailnet-ghost', t('[[i18n:ui.cloud_switch_button]]'));
        sw.type = 'button';
        sw.disabled = !!busySelect || !!busyDelete || busyCreate;
        sw.onclick = () => {
          busySelect = item.id;
          drawCard();
          send('cloud-computers-select:' + JSON.stringify({ runtime_id: item.id }));
        };
        side.append(sw);
      }
      main.append(side);
      row.append(main);
      list.append(row);
    }

    if (!items.length && !busyCreate && !state.creating) {
      list.append(el('p', 'tailnet-message tailnet-empty', t('[[i18n:ui.no_cloud_computer_created_yet]]')));
    }
    cardBody.append(list);
  }

  function syncDialogLabels() {
    $c('#cloud-create-title').textContent = t('[[i18n:ui.cloud_new_title]]');
    $c('#cloud-create-name-label').textContent = t('[[i18n:ui.cloud_new_name]]');
    $c('#cloud-create-name').placeholder = t('[[i18n:ui.cloud_new_name_placeholder]]');
    $c('#cloud-create-cost').textContent = t('[[i18n:ui.cloud_new_cost_note]]');
    $c('#cloud-create-cancel').textContent = t('[[i18n:ui.cancel]]');
    $c('#cloud-create-submit').textContent = t('[[i18n:ui.cloud_new_confirm]]');
    $r('#cloud-remove-title').textContent = t('[[i18n:ui.cloud_remove_title]]');
    $r('#cloud-remove-note').textContent = t('[[i18n:ui.cloud_remove_warning]]');
    $r('#cloud-remove-cancel').textContent = t('[[i18n:ui.cancel]]');
    $r('#cloud-remove-submit').textContent = t('[[i18n:ui.cloud_remove_confirm]]');
  }

  function setCreateBusy(busy, message, isError) {
    busyCreate = busy;
    $c('#cloud-create-name').disabled = busy;
    $c('#cloud-create-submit').disabled = busy;
    $c('#cloud-create-cancel').disabled = busy;
    const st = $c('#cloud-create-status');
    st.classList.toggle('is-error', !!isError);
    st.classList.toggle('is-busy', busy && !isError);
    st.textContent = message || '';
    drawCard();
  }

  function openCreate() {
    syncDialogLabels();
    $c('#cloud-create-name').value = '';
    setCreateBusy(false, '', false);
    if (!createDialog.open && typeof createDialog.showModal === 'function') createDialog.showModal();
    $c('#cloud-create-name').focus();
  }

  function submitCreate() {
    if (busyCreate) return;
    const name = $c('#cloud-create-name').value.trim();
    setCreateBusy(true, t('[[i18n:ui.creating]]'), false);
    send('cloud-computers-create:' + JSON.stringify({ name, confirmed: true }));
  }

  $c('#cloud-create-close').onclick = () => { if (!busyCreate) createDialog.close(); };
  $c('#cloud-create-cancel').onclick = () => { if (!busyCreate) createDialog.close(); };
  $c('#cloud-create-submit').onclick = submitCreate;
  $c('#cloud-create-form').onsubmit = e => { e.preventDefault(); submitCreate(); };

  function setRemoveBusy(busy, message, isError) {
    $r('#cloud-remove-submit').disabled = busy;
    $r('#cloud-remove-cancel').disabled = busy;
    const st = $r('#cloud-remove-status');
    st.classList.toggle('is-error', !!isError);
    st.classList.toggle('is-busy', busy && !isError);
    st.textContent = message || '';
  }

  function openRemove(item) {
    removeTarget = item;
    syncDialogLabels();
    $r('#cloud-remove-name').textContent = item.name || t('[[i18n:ui.cloud_computer]]');
    setRemoveBusy(false, '', false);
    if (!removeDialog.open && typeof removeDialog.showModal === 'function') removeDialog.showModal();
  }

  $r('#cloud-remove-close').onclick = () => { if (!busyDelete) removeDialog.close(); };
  $r('#cloud-remove-cancel').onclick = () => { if (!busyDelete) removeDialog.close(); };
  $r('#cloud-remove-submit').onclick = () => {
    if (!removeTarget || busyDelete) return;
    busyDelete = removeTarget.id;
    setRemoveBusy(true, t('[[i18n:ui.deleting_cloud_computer]]'), false);
    drawCard();
    send('cloud-computers-remove:' + JSON.stringify({ runtime_id: removeTarget.id, confirmed: true }));
  };

  window.renderCloudComputers = payload => {
    if (!payload || typeof payload !== 'object' || payload.hidden) {
      state = { hidden: true };
      listError = '';
      drawCard();
      return;
    }
    if (payload.error) {
      listError = payload.error;
      if (!state) state = { computers: [] };
      drawCard();
      return;
    }
    listError = '';
    state = payload;
    drawCard();
  };

  window.renderCloudComputerCreated = result => {
    if (result && result.error) {
      const token = result.error === 'billing_restricted'
        ? '[[i18n:ui.choose_plan_or_add_credits_to_create_cloud_computer]]'
        : '[[i18n:ui.cloud_new_failed]]';
      setCreateBusy(false, t(token), true);
      return;
    }
    setCreateBusy(false, '', false);
    if (createDialog.open) createDialog.close();
    send('cloud-computers-list');
  };

  window.renderCloudComputerSelected = result => {
    busySelect = '';
    drawCard();
    if (!result || !result.error) {
      send('cloud-computers-list');
    }
  };

  window.renderCloudComputerRemoved = result => {
    busyDelete = '';
    if (result && result.error) {
      setRemoveBusy(false, t('[[i18n:ui.cloud_remove_failed]]'), true);
      drawCard();
      return;
    }
    setRemoveBusy(false, '', false);
    if (removeDialog.open) removeDialog.close();
    removeTarget = null;
    drawCard();
    send('cloud-computers-list');
  };

  window.rerenderCloudComputers = () => {
    syncDialogLabels();
    drawCard();
  };
})();
