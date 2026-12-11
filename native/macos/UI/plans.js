(() => {
 let selected = 'pro';
 let state = 'plans';
 let payload = {};
 let busy = false;
 let continueAfterLoad = false;
 let paymentAvailable = false;
 let recovering = false;
 let quoteExpired = false;
 let refreshingQuote = false;
 let quoteTimer = null;
 const text = (token, values = {}) => {
  let value = typeof translate === 'function' ? translate(token) : token;
  for (const [key, replacement] of Object.entries(values)) value = value.replaceAll(`{${key}}`, replacement);
  return value;
 };
 const element = (tag, copy, className = '') => {
  const node = document.createElement(tag); node.className = className;
  if (copy) node.textContent = copy;
  return node;
 };
 const button = (copy, action, primary = false) => {
  const node = element('button', copy, primary ? 'plan-primary' : '');
  node.type = 'button'; node.disabled = busy; node.onclick = action; return node;
 };
 const section = element('section', '', 'plan-page'); section.id = 'plans'; section.hidden = true;
 document.querySelector('main').append(section);
 const accountNotice = element('div', '', 'plan-status'); accountNotice.hidden = true; accountNotice.setAttribute('role', 'status');
 document.querySelector('#account').prepend(accountNotice);
 const notice = element('div', '', 'credit-notice'); notice.hidden = true; notice.setAttribute('role', 'status');
 document.querySelector('#sessions').prepend(notice);
 const price = () => selected === 'starter' ? '30' : '50';
 const name = () => selected === 'starter' ? 'Starter' : 'Pro';
 const card = () => payload.default_card?.brand && /^\d{4}$/.test(payload.default_card?.last4 || '') ? payload.default_card : null;
 const formatUsdCents = cents => {
  const value = Number(cents);
  return value % 100 === 0 ? `$${(value / 100).toFixed(0)}` : `$${(value / 100).toFixed(2)}`;
 };
 const upgradePreview = () => {
  if (selected !== 'pro' || payload.billing?.plan !== 'starter') return null;
  const preview = payload.billing?.plan_upgrade_preview;
  if (!preview || preview.plan !== 'pro' || typeof preview.effective_at !== 'string' || !preview.effective_at) return null;
  if (!Number.isFinite(Number(preview.full_price_cents)) || !Number.isFinite(Number(preview.credit_cents)) || !Number.isFinite(Number(preview.amount_due_cents))) return null;
  return preview;
 };
 const scheduleQuoteRefresh = () => {
  if (quoteTimer) { clearTimeout(quoteTimer); quoteTimer = null; }
  const effectiveAt = payload.billing?.plan_upgrade_preview?.effective_at;
  if (!effectiveAt) return;
  const at = Date.parse(effectiveAt);
  if (!Number.isFinite(at)) return;
  const delay = Math.max(1000, at - Date.now() + 1000);
  quoteTimer = setTimeout(() => {
   quoteTimer = null;
   if (!busy && !section.hidden) send('load-plan');
  }, delay);
 };
 const storageWarning = () => {
  const used = Number(lastMetricsPayload?.disk_used_bytes) / 1024 ** 3;
  if (!Number.isFinite(used) || used <= 40) return null;
  return element('p', text('[[i18n:ui.plans_disk_warning]]', {used: new Intl.NumberFormat(document.documentElement.lang, {maximumFractionDigits: 1}).format(used)}), 'plan-detail plan-warning');
 };
 const canSelect = plan => payload.billing?.plan !== plan || payload.billing?.plan_cancel_at_period_end || !!payload.billing?.plan_next;
 window.resetPlans = () => {
  selected = 'pro'; state = 'plans'; payload = {}; busy = false; continueAfterLoad = false; paymentAvailable = false;
  quoteExpired = false; refreshingQuote = false;
  if (quoteTimer) { clearTimeout(quoteTimer); quoteTimer = null; }
  notice.replaceChildren(); notice.hidden = true; draw();
  accountNotice.hidden = true;
  recovering = false;
 };
 const start = (replaceCard = false) => {
  if (busy || refreshingQuote) return;
  if (!canSelect(selected)) { state = 'plans'; draw(); return; }
  const checkout = replaceCard || !card();
  const preview = checkout ? null : upgradePreview();
  const request = {plan: selected, checkout};
  if (preview) {
   request.expected_upgrade_effective_at = preview.effective_at;
   request.expected_upgrade_amount_due_cents = Number(preview.amount_due_cents);
  }
  quoteExpired = false; refreshingQuote = false;
  busy = true; paymentAvailable = false; state = 'waiting'; draw();
  send(`plan-purchase:${JSON.stringify(request)}`);
 };
 window.openPlans = (plan, proceed = false) => {
  if (busy) { tab('plans'); draw(); send('load-plan'); return; }
  state = proceed ? 'waiting' : 'plans';
  quoteExpired = false; refreshingQuote = false;
  continueAfterLoad = proceed;
  if (plan === 'starter' || plan === 'pro') selected = plan;
  tab(proceed ? 'plans' : 'account'); draw(); send('load-plan');
 };
 window.updatePaymentCard = () => {
  if (busy) return;
  tab('plans'); busy = true; paymentAvailable = false; state = 'waiting'; draw();
  send(`plan-purchase:${JSON.stringify({plan: '', checkout: true, update_card: true})}`);
 };
 window.renderPlanOverview = container => {
  const comparison = element('div', '', 'plan-comparison');
  for (const plan of ['starter', 'pro']) {
   const column = element('div');
   const upgrade = button(text('[[i18n:ui.plans_upgrade_to]]', {plan: plan === 'starter' ? 'Starter' : 'Pro'}), () => window.openPlans(plan, true), plan === 'starter');
   upgrade.disabled = false;
   column.append(element('strong', `${plan === 'starter' ? 'Starter · $30' : 'Pro · $50'} ${text('[[i18n:ui.plans_month]]')}`),
    element('p', text(plan === 'starter' ? '[[i18n:ui.plans_starter_spec]]' : '[[i18n:ui.plans_pro_spec]]'), 'plan-detail'),
    upgrade);
   if (plan === 'starter') { const warning = storageWarning(); if (warning) column.append(warning); }
   comparison.append(column);
  }
  container.append(comparison);
 };
 window.renderPlan = value => {
  payload = value || {};
  refreshingQuote = false;
  if (payload.reauth_required) busy = false;
  if (payload.billing) window.renderBilling(payload.billing);
  scheduleQuoteRefresh();
  if (state === 'scheduled' && payload.billing?.plan === selected && !payload.billing?.plan_next) state = 'success';
  if (state === 'confirm' && payload.billing && !canSelect(selected)) { state = 'plans'; quoteExpired = false; }
  if (continueAfterLoad) {
   if (!busy && payload.billing && !payload.error && !payload.reauth_required && !payload.web_only) {
    continueAfterLoad = false;
    if (!canSelect(selected)) { state = 'plans'; tab('account'); }
    else { start(true); return; }
   }
  }
  draw();
 };
 window.renderPlanPurchase = value => {
  if (value.state === 'quote_expired') {
   paymentAvailable = false;
   busy = false;
   quoteExpired = true;
   refreshingQuote = true;
   if (value.plan === 'starter' || value.plan === 'pro') selected = value.plan;
   state = 'confirm';
   draw();
   return;
  }
  quoteExpired = false;
  refreshingQuote = false;
  if (value.checkout_url) paymentAvailable = true;
  if (['success', 'cancelled', 'card_updated', 'failed', 'payment_method_required', 'declined', 'scheduled'].includes(value.state)) paymentAvailable = false;
  busy = !paymentAvailable && (value.pending === true || ['waiting', 'slow'].includes(value.state));
  state = value.state || 'unknown';
  if (value.plan === 'starter' || value.plan === 'pro') selected = value.plan;
  if (value.billing) payload.billing = value.billing;
  if (payload.billing) window.renderBilling(payload.billing);
  if (value.card) payload.default_card = value.card;
  draw();
  if (state === 'success') {
   recovering = true;
   window.renderPlanRecovery({});
   accountNotice.hidden = false;
   tab('account');
  }
 };
 window.renderPlanRecovery = preparation => {
  if (!recovering) return;
  const ready = preparation.session_service_ready === 'true' || preparation.stage === 'agents_installed';
  const failed = ['failed', 'offline', 'disabled'].includes(preparation.stage);
  accountNotice.replaceChildren(element('div', text('[[i18n:ui.plans_success]]', {plan: name()})),
   element('span', text(ready ? '[[i18n:ui.cloud_computer_ready]]' : failed ? '[[i18n:ui.cloud_computer_is_not_ready]]' : '[[i18n:ui.retrying_setup]]')));
  if (failed) {
   const retry = button(text('[[i18n:ui.retry]]'), () => { window.renderPlanRecovery({}); send('retry-runtime'); });
   retry.disabled = false; accountNotice.append(retry);
  }
 };
 const draw = () => {
  section.replaceChildren();
  section.classList.remove('plan-picker');
  const back = button(text(state === 'plans' || busy ? '[[i18n:ui.account]]' : '[[i18n:ui.plans_back]]'), () => { if (state === 'plans' || busy) tab('account'); else { state = 'plans'; quoteExpired = false; refreshingQuote = false; draw(); } });
  back.disabled = false;
  section.append(back);
  const messages = {
   waiting: '[[i18n:ui.plans_wait]]', cancelled: '[[i18n:ui.plans_cancelled]]',
   declined: '[[i18n:ui.plans_declined]]', verification: '[[i18n:ui.plans_verify]]',
   slow: '[[i18n:ui.plans_slow]]', failed: '[[i18n:ui.plans_failed]]',
   unknown: '[[i18n:ui.plans_unknown]]', unconfirmed: '[[i18n:ui.plans_unconfirmed]]', success: '[[i18n:ui.plans_success]]', scheduled: '[[i18n:ui.plans_scheduled]]', card_updated: '[[i18n:ui.plans_card_updated]]'
  };
  if (state === 'scheduled' && payload.billing?.plan === 'pro' && selected === 'starter') messages.scheduled = '[[i18n:ui.plans_scheduled_downgrade]]';
  if (messages[state]) section.append(element('div', text(messages[state], {plan: name()}), 'plan-message'));
  if (payload.reauth_required) {
   section.append(element('p', text('[[i18n:ui.sign_in_again_to_enable_billing_access]]')),
    button(text('[[i18n:ui.sign_in]]'), () => send('reauthenticate'))); return;
  }
  if (payload.error || payload.web_only) {
   section.append(element('p', text('[[i18n:ui.plans_unavailable]]')),
    button(text('[[i18n:ui.retry]]'), () => send('load-plan'), true)); return;
  }
  if (state === 'success' || state === 'scheduled' || state === 'card_updated') {
   renderPlanRows(section, payload.billing || {});
   if (card()) section.append(element('p', text('[[i18n:ui.plans_card]]', card())));
   section.append(button(text('[[i18n:ui.plans_done]]'), () => { state = 'plans'; tab('account'); }, true)); return;
  }
  if (state === 'unknown' && !busy) {
   section.append(button(text('[[i18n:ui.account]]'), () => { state = 'plans'; tab('account'); send('load-plan'); }, true)); return;
  }
  if (['waiting', 'slow', 'verification'].includes(state) || (state === 'unknown' && busy)) {
   if (state === 'verification' && !busy) {
    section.append(button(text('[[i18n:ui.plans_open_payment]]'), () => start(true), true));
   } else if (paymentAvailable) {
    const reopen = button(text('[[i18n:ui.plans_open_payment]]'), () => send('plan-payment-open'), true);
    reopen.disabled = false; section.append(reopen);
   }
   return;
  }
  if (state === 'confirm') {
   const preview = upgradePreview();
   if (quoteExpired) section.append(element('div', text('[[i18n:ui.plans_quote_expired]]'), 'plan-message'));
   section.append(element('h3', text(preview ? '[[i18n:ui.plans_upgrade_confirm]]' : '[[i18n:ui.plans_confirm]]', {plan: name()})));
   if (!payload.billing?.plan) {
    section.append(element('p', `${text('[[i18n:ui.plans_today]]')} $${price()}.00`));
   } else if (preview) {
    const due = formatUsdCents(preview.amount_due_cents);
    const full = formatUsdCents(preview.full_price_cents);
    const credit = formatUsdCents(preview.credit_cents);
    const detailKey = Number(preview.credit_cents) > 0 ? '[[i18n:ui.plans_upgrade_prorated]]' : '[[i18n:ui.plans_upgrade_full]]';
    section.append(element('p', text(detailKey, {plan: name(), due, full, credit}), 'plan-detail'));
   } else {
    section.append(element('p', text('[[i18n:ui.plans_upgrade_terms]]'), 'plan-detail'));
   }
   const confirmButton = preview
    ? button(text('[[i18n:ui.plans_upgrade_confirm_action]]', {due: formatUsdCents(preview.amount_due_cents)}), () => start(), true)
    : button(text('[[i18n:ui.plans_subscribe]]', {price: price()}), () => start(), true);
   if (refreshingQuote) confirmButton.disabled = true;
   if (card()) section.append(element('p', text('[[i18n:ui.plans_card]]', card())));
   section.append(button(text('[[i18n:ui.plans_other_card]]'), () => start(true)),
    confirmButton); return;
  }
  section.append(element('h3', text('[[i18n:ui.plans_title]]')));
  const options = element('div', '', 'plan-options');
  for (const plan of ['starter', 'pro']) {
   const choice = element('label', '', `plan-option${selected === plan ? ' selected' : ''}`);
   const radio = document.createElement('input'); radio.type = 'radio'; radio.name = 'saving-plan'; radio.value = plan; radio.checked = selected === plan;
   radio.onchange = () => { selected = plan; draw(); };
   const body = element('div');
   body.append(element('strong', `${plan === 'starter' ? 'Starter' : 'Pro'} · $${plan === 'starter' ? '30' : '50'} ${text('[[i18n:ui.plans_month]]')}`),
    element('p', text(plan === 'starter' ? '[[i18n:ui.plans_starter_spec]]' : '[[i18n:ui.plans_pro_spec]]'), 'plan-detail'));
   choice.append(radio, body); options.append(choice);
  }
  section.append(options);
  if (selected === 'starter') {
   const warning = storageWarning(); if (warning) section.append(warning);
  }
  const next = button(text('[[i18n:ui.plans_continue]]', {price: price()}), () => {
   if (card()) { state = 'confirm'; draw(); } else start();
  }, true);
  next.disabled = busy || !payload.billing || !!payload.error || !!payload.web_only || !canSelect(selected);
  section.classList.add('plan-picker');
  const content = element('div', '', 'plan-picker-content');
  content.append(...section.childNodes);
  const footer = element('div', '', 'plan-picker-footer');
  footer.append(next);
  section.append(content, footer);
 };
 window.renderCreditNotice = billing => {
  const stage = billing.billing_notice;
  notice.replaceChildren(); notice.hidden = !stage || !!billing.billing_notice_dismissed || !!billing.offline || window.fennecPreparationStage === 'offline';
  if (notice.hidden) return;
  const amount = new Intl.NumberFormat(document.documentElement.lang, {style: 'currency', currency: 'USD', currencyDisplay: 'narrowSymbol'}).format((billing.balance || 0) / 100);
  let title = '[[i18n:ui.credit_low]]';
  if (['low', 'critical'].includes(stage) && billing.balance_hours != null) title = billing.balance_hours <= 24 ? '[[i18n:ui.credit_hours]]' : '[[i18n:ui.credit_days]]';
  if (stage === 'exhausted') title = '[[i18n:ui.credit_exhausted]]';
  if (stage === 'manual') title = '[[i18n:ui.credit_manual]]';
  if (stage === 'payment_failed') title = '[[i18n:ui.credit_payment_failed]]';
  if (stage === 'plan_exhausted') title = '[[i18n:ui.credit_plan_exhausted]]';
  if (stage === 'plan_ending') title = '[[i18n:ui.credit_plan_ending]]';
  notice.append(element('div', text(title, {amount, hours: billing.balance_hours, days: Math.ceil(billing.balance_hours / 24), plan: planName(billing.plan), date: billing.plan_period_end?.slice(0, 10) || ''})));
  if (stage === 'manual') return;
  if (['low', 'critical'].includes(stage)) notice.append(element('p', text('[[i18n:ui.credit_low_detail]]'), 'plan-detail'));
  if (stage === 'exhausted') notice.append(element('p', text('[[i18n:ui.credit_out_detail]]'), 'plan-detail'));
  if (stage === 'plan_exhausted' && billing.plan_period_end) notice.append(element('p', text('[[i18n:ui.credit_reset_detail]]', {date: new Intl.DateTimeFormat(document.documentElement.lang, {month:'short', day:'numeric'}).format(new Date(billing.plan_period_end))}), 'plan-detail'));
  const actions = element('div', '', 'plan-actions');
  if (['low', 'critical', 'plan_ending'].includes(stage)) actions.append(button(text('[[i18n:ui.close]]'), () => send(`billing-dismiss:${stage}`)));
  if (['exhausted', 'plan_exhausted'].includes(stage)) actions.append(button(text('[[i18n:ui.add_credits]]'), () => send('open-billing')));
  if (stage !== 'plan_exhausted') actions.append(button(text(stage === 'payment_failed' ? '[[i18n:ui.plans_update_card]]' : '[[i18n:ui.choose_a_plan]]'), () => stage === 'payment_failed' ? window.updatePaymentCard() : window.openPlans(), true));
  notice.append(actions);
 };
})();
