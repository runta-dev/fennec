// Local opt-in benchmark. Timestamps originate in the actual WebView, not
// accessibility traversal. Native accepts only these fixed phase names.
(() => {
  let attempt = '', enabled = false, pending = false, last = '', generation = 0;
  const now = () => performance.timeOrigin + performance.now();
  const record = (phase, at = now()) => {
    if (enabled) send('onboarding-benchmark:' + JSON.stringify({phase, at_ms: at, attempt}));
  };
  const visible = node => !!node && !document.hidden && !node.closest('[hidden]') && node.getClientRects().length > 0;
  function scan() {
    pending = false;
    if (!enabled) return;
    const rows = document.querySelectorAll('#get-started .gs-step');
    let state = 'hidden';
    if (visible(rows[1])) {
      if (rows[2]?.classList.contains('current')) state = 'step3';
      else if (rows[1].classList.contains('current')) {
        state = rows[1].querySelector('.gs-body[aria-busy="true"]') ? 'configuring' : 'choice';
      } else state = 'step1';
    }
    if (state === last) return;
    const previous = last; last = state;
    const token = ++generation;
    record(state + '_dom');
    if (previous === 'configuring') record('configuring_end_dom');
    // The two callbacks bracket a rendering opportunity. Report the upper
    // bound separately; do not call AX observation delay UI latency.
    requestAnimationFrame(() => {
      if (generation !== token) return;
      record(state + '_frame');
      requestAnimationFrame(() => {
        if (generation !== token) return;
        record(state + '_paint_upper');
        if (previous === 'configuring') record('configuring_end_paint_upper');
      });
    });
  }
  window.enableOnboardingBenchmark = value => { if (enabled === !!value) return; enabled = !!value; last = ''; scan(); };
  const original = window.emitTelemetryEvent;
  window.emitTelemetryEvent = (event, fields) => {
    if (event === 'agent_cloud_toggle' && fields?.action === 'enable' && fields.result === 'confirm') {
      attempt = String(Date.now()); record('confirm');
    }
    return original?.(event, fields);
  };
  new MutationObserver(() => {
    if (!enabled || pending) return;
    pending = true; queueMicrotask(scan);
  }).observe(document.body, {subtree:true, childList:true, attributes:true, attributeFilter:['hidden','class','aria-busy']});
  document.addEventListener('visibilitychange', scan);
})();
