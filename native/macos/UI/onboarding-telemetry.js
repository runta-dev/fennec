// FEN-1259: observe the FEN-1258 UI without owning its interaction logic.
// Only schema enums and elapsed times cross the existing native bridge.
(() => {
  const agentID = id => id === 'codex-desktop' ? 'codex' :
    ['claude','codex','agy','pi','kimi','cursor','opencode','grok','zcode'].includes(id) ? id : 'other';
  const emit = (step, action, agent, extra = {}) => window.emitTelemetryEvent?.('onboarding_action', {
    step, action, ...(agent ? {agent: agentID(agent)} : {}), ...extra,
  });
  const visible = node => !!node && !document.hidden && !node.closest('[hidden]') && node.getClientRects().length > 0;
  const shown = new Map();
  const watch = (key, step, node, agent) => {
    const active = visible(node);
    if (active && !shown.has(key)) {
      shown.set(key, {step, agent, at: performance.now()});
      emit(step, 'shown', agent);
    } else if (!active && shown.has(key)) {
      const old = shown.get(key); shown.delete(key);
      emit(old.step, 'close', old.agent, {duration_ms: Math.round(performance.now() - old.at)});
    }
  };
  const closeAll = () => {
    for (const old of shown.values()) emit(old.step, 'close', old.agent, {duration_ms: Math.round(performance.now() - old.at)});
    shown.clear();
  };
  let focused = true;
  let active = new Set();
  const scan = () => {
    if (!focused || document.hidden) { closeAll(); return; }
    if (!authorized) active.clear();
    if (authorized) {
      for (const agent of activeTakeoverAgents) {
        if (!active.has(agent)) emit('agent_enabled', 'success', agent);
      }
      active = new Set(activeTakeoverAgents);
    }
    watch('sign_in', 'sign_in', document.querySelector('#onboarding-signin'));
    watch('agents_page', 'agents_page', authorized ? document.querySelector('#agents') : null);
    watch('agent_list', 'agent_list', authorized ? document.querySelector('#agent-list .agent') : null);
    watch('checklist', 'checklist', document.querySelector('#get-started'));
    const current = document.querySelector('#get-started .gs-step.current');
    for (const [i, step] of ['cloud_request','agent_enabled','first_cloud_session'].entries()) {
      const row = document.querySelectorAll('#get-started .gs-step')[i];
      watch(step, step, row === current ? row : null);
    }
    for (const key of [...shown.keys()]) {
      if (key.startsWith('detail-') && !document.getElementById(key)) watch(key, 'agent_detail', null);
    }
    // Detail exposure includes programmatic onboarding expansion; clicks below
    // are only real input, so auto-expansion is not counted as a user decision.
    for (const head of document.querySelectorAll('#agent-list .agent-head')) {
      const agent = head.getAttribute('aria-controls')?.replace('detail-', '');
      watch('detail-'+agent, 'agent_detail', head.getAttribute('aria-expanded') === 'true' ? head : null, agent);
    }
  };
  document.addEventListener('click', event => {
    if (!event.isTrusted) return;
    const target = event.target.closest('button, .gs-title');
    if (!target) return;
    if (target.matches('[data-tab="agents"]')) emit('agents_page', 'click');
    if (target.matches('.agent-head')) emit('agent_detail', 'click', target.getAttribute('aria-controls')?.replace('detail-', ''));
    if (target.matches('.gs-close')) emit('checklist', 'skip');
    if (target.closest('#get-started') && !target.matches('.gs-close,.gs-open-terminal,[data-terminal-copy]')) {
      const row = target.closest('.gs-step');
      const index = [...document.querySelectorAll('#get-started .gs-step')].indexOf(row);
      emit(['cloud_request','agent_enabled','first_cloud_session'][index] || 'checklist', 'click');
    }
    if (target.id === 'onboarding-login-btn') emit('sign_in', 'submit');
    if (target.id === 'onboarding-login-cancel') emit('sign_in', 'cancel');
  }, true);
  let discovery;
  const renderDiscovery = window.renderAgentDiscovery;
  if (renderDiscovery) window.renderAgentDiscovery = state => {
    if (state !== discovery) {
      discovery = state;
      if (state === 'loading') emit('agent_list', 'start');
      if (state === 'loaded') emit('agent_list', 'success');
      if (state === 'failed') emit('agent_list', 'failed', null, {error:'unavailable'});
    }
    return renderDiscovery(state);
  };
  const consentAt = new Map();
  const toggle = window.toggleAgentRunInCloud;
  if (toggle) window.toggleAgentRunInCloud = (agent, options) => {
    if (agent && !takeoverAgents.has(agent.id)) {
      emit('agent_enable', 'click', agent.id);
      if (!cloudEnableConfirmedAgents.has(agent.id)) { consentAt.set(agent.id, performance.now()); emit('agent_consent', 'shown', agent.id); }
    }
    return toggle(agent, options);
  };
  const original = window.emitTelemetryEvent;
  window.emitTelemetryEvent = (event, fields) => {
    original?.(event, fields);
    if (event === 'agent_cloud_toggle' && fields?.action === 'enable') {
      const at = consentAt.get(fields.agent); consentAt.delete(fields.agent);
      emit('agent_consent', fields.result === 'confirm' ? 'submit' : 'cancel', fields.agent, at === undefined ? {} : {duration_ms: Math.round(performance.now() - at)});
    }
    if (event === 'onboarding_step' && fields.step !== 'agent_enabled') emit(fields.step === 'signed_in' ? 'sign_in' : fields.step, 'success', fields.agent);
  };
  // Poll-driven DOM refreshes collapse to visibility transitions, not events.
  let pending = false;
  new MutationObserver(() => {
    if (pending) return;
    pending = true;
    queueMicrotask(() => { pending = false; scan(); });
  }).observe(document.body, {subtree:true, childList:true, attributes:true, attributeFilter:['hidden','aria-expanded','class']});
  document.addEventListener('visibilitychange', scan);
  window.addEventListener('blur', () => { focused = false; closeAll(); });
  window.addEventListener('focus', () => { focused = true; scan(); });
  window.addEventListener('pagehide', closeAll);
  scan();
})();
