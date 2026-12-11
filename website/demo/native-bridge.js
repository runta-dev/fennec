// Browser-only presentation fixtures for the unmodified native WebView.
// This bridge has no network transport and never contacts Fennec services.
(() => {
  const emit = (action, value) => parent.postMessage({ source: 'fennec-demo', action, value }, location.origin);
  const agents = [
    ['codex-desktop', 'ChatGPT', 'chatgpt.svg'],
    ['codex', 'Codex', 'codex-color.svg'],
    ['claude', 'Claude Code', 'claudecode-color.svg'],
    ['agy', 'Antigravity', 'antigravity.svg'],
    ['pi', 'Pi', 'pi.svg'],
    ['opencode', 'OpenCode', 'opencode.svg'], ['grok', 'Grok Build', 'xai.svg'],
    ['cursor', 'Cursor CLI', 'cursor.svg'],
    ['kimi', 'Kimi Code', 'kimi-color.svg'],
    ['zcode', 'ZCode', 'zcode-color.svg'],
  ].map(([id, name, icon]) => ({ id, name, icon, installed: true, cloudSupported: true }));
  let prefs = { magpie: false, theme: 'light', language: 'en-US', permission_mode: 'auto', initialized: true, get_started_hidden: true };
  let selected = agents.filter(a => a.cloudSupported).map(a => a.id);
  let entries = [], currentTab = 'agents', automatic = false;
  const billing = { currency: 'USD', balance: 3192, spend: 1808, cpu: '197.35 vCPU-h', memory: '480.85 GiB-h', disk: '3194.79 GiB-h' };
  const metrics = { ready: true, runtime_id: 'demo', cpu_count: 2, cpu_percent: 9.8, memory_used_bytes: 2576980377, memory_total_bytes: 17179869184, disk_used_bytes: 24051816857, disk_total_bytes: 33608119091, net_tx_bytes: 8504035246, net_rx_bytes: 12219181957, cpu_history: [7,7,9,15,9,7,7,8,12,10,18,19,23,10,7,8,7,8,17,14,8,7,10,9.8], mem_history: [2100,2100,2300,2300,2300,2300,2400,2400,2400,2300,2300,2600,2600,2600,2600,2600,2600,2600,2600,2600,2600,2500,2450,2458] };
  // Providers tab: model accounts with plan usage left, and the provider
  // catalog (/api/providers) the native list joins them with.
  const hour = 3600000, resets = h => new Date(Date.now() + h * hour).toISOString();
  const providerUsage = { providers: [
    { provider: 'anthropic', name: 'Anthropic', account: 'alex@runfennec.com', plan: 'Max', windows: [{ name: '5-hour', left: 72, resets_at: resets(3) }, { name: 'Weekly', left: 58, resets_at: resets(90) }] },
    { provider: 'openai', name: 'OpenAI', account: 'alex@runfennec.com', plan: 'Pro', windows: [{ name: '5-hour', left: 84, resets_at: resets(2) }, { name: 'Weekly', left: 66, resets_at: resets(120) }] },
    { provider: 'google', name: 'Google', account: 'alex@runfennec.com', plan: 'AI Ultra', windows: [{ name: 'Daily', left: 91, resets_at: resets(9) }] },
    { provider: 'deepseek', name: 'DeepSeek', account: 'API key', windows: [] },
  ] };
  const model = (id, on = true) => ({ id, name: id, on });
  const providerCatalog = { providers: [
    { id: 'anthropic', name: 'Anthropic', billingKind: 'plan', account: { agent: 'claude', user: 'alex@runfennec.com', logins: [{ user: 'alex@runfennec.com', plan: 'Max', on: true, active: true }] }, models: [model('claude-opus-5-5'), model('claude-sonnet-5-5'), model('claude-haiku-5-5')] },
    { id: 'openai', name: 'OpenAI', billingKind: 'plan', account: { agent: 'codex', user: 'alex@runfennec.com', logins: [{ user: 'alex@runfennec.com', plan: 'Pro', on: true, active: true }] }, models: [model('gpt-6-astra'), model('gpt-6-mini')] },
    { id: 'google', name: 'Google', billingKind: 'plan', account: { agent: 'agy', user: 'alex@runfennec.com', logins: [{ user: 'alex@runfennec.com', plan: 'AI Ultra', on: true, active: true }] }, models: [model('gemini-3-pro'), model('gemini-3-flash')] },
    { id: 'deepseek', name: 'DeepSeek', billingKind: 'payg', host: 'api.deepseek.com', models: [model('deepseek-v4')] },
  ] };
  // Machines tab: worker computers on the tailnet beside this Mac. Count is
  // this Mac + the cloud computer + each added worker.
  const gib = 1073741824;
  const worker = (id, name, os, osName, cpu, mem, memTotal, disk, diskTotal, inUse) => ({
    id, name, os, online: true, dns_name: name.toLowerCase().replace(/[^a-z0-9]+/g, '-') + '.tailnet.ts.net', ips: ['100.64.0.' + (10 + id.length)],
    computer: { alias: id, in_use: inUse, metrics: { os_name: osName, cpu_percent: cpu, memory_used_bytes: mem * gib, memory_total_bytes: memTotal * gib, disk_used_bytes: disk * gib, disk_total_bytes: diskTotal * gib } },
  });
  const tailnet = { state: 'running', this_device: 'this-mac', primary: 'mac-mini', devices: [
    { id: 'this-mac', name: 'Alexs-MacBook-Pro', os: 'macOS', online: true },
    worker('mac-mini', 'Mac mini', 'macOS', 'macOS', 64.2, 18.4, 32, 412, 1024, ['ash-harbor']),
    worker('linux-box', 'Linux build box', 'linux', 'Ubuntu 26.04', 81.5, 41.2, 64, 690, 2048, ['fern-ridge']),
    worker('windows-pc', 'Windows PC', 'windows', 'Windows 11', 12.7, 9.6, 32, 388, 1024, []),
    { id: 'iphone', name: 'Alex’s iPhone', os: 'iOS', online: true },
  ] };
  const takeover = () => window.renderTakeover({ agents: selected, activeAgents: selected, selectionKnown: true });
  const audit = (filter = 'all') => window.renderAuditLog({ summary: { total_7d: entries.length, blocked_7d: entries.filter(e => e.blocked).length }, entries: entries.filter(e => filter === 'all' || (filter === 'blocked' ? e.blocked : !e.blocked)) });
  window.webkit = { messageHandlers: { fennec: { postMessage(message) {
    if (typeof message !== 'string') return;
    const colon = message.indexOf(':'), action = colon < 0 ? message : message.slice(0, colon), raw = message.slice(colon + 1);
    let value = {}; try { value = JSON.parse(raw); } catch {}
    queueMicrotask(() => {
      if (action === 'visible-tab') { currentTab = raw; if (!automatic) emit('tab', raw); }
      if (action === 'load-billing') { window.renderBilling(billing); window.renderRuntimeMetrics(metrics); }
      if (action === 'load-providers') window.renderProviders(providerUsage);
      if (action === 'provider-request') window.providerResponse?.(value.id, value.method === 'GET' && value.path === '/api/providers' ? providerCatalog : { error: 'Not available in the preview' });
      if (action === 'tailnet-status') window.renderTailnet(tailnet);
      if (action === 'audit-list') audit(value.filter);
      if (action === 'audit-clear') { entries = []; audit(); }
      if (action === 'settings') { prefs = { ...prefs, ...value }; window.renderPreferences(prefs); }
      if (action === 'toggle-takeover') { selected = selected.includes(raw) ? selected.filter(x => x !== raw) : [...selected, raw]; takeover(); }
      if (action === 'get-agent-account') window.renderNativeAccount({ agent: value.agent, location: value.location, status: 'signed_in', accounts: [{ provider: value.agent === 'claude' ? 'anthropic' : 'openai', email: 'alex@runfennec.com', subscription: 'Pro', auth_type: 'oauth' }] });
      if (action === 'agent-account-logout') window.renderNativeAccount({ agent: value.agent, location: value.location, status: 'signed_out', accounts: [] });
      if (action === 'agent-account-cloud-sign-in') window.renderNativeAccount({ agent: value.agent, location: 'cloud', status: 'signed_in', accounts: [{ provider: value.agent === 'claude' ? 'anthropic' : 'openai', email: 'alex@runfennec.com', subscription: 'Pro', auth_type: 'oauth' }] });
      if (action === 'get-model') window.renderNativeModels({ agent: value.agent, model: '', models: [{ id: '', name: 'Default' }] });
      if (action === 'copy-attach') { emit('copy', value.session_id); }
      if (action === 'stop-session') emit('stop', value.session_id);
      if (action === 'browser-attach' || action === 'attach-session' || action === 'open-session' || action === 'open-terminal') emit('attach', value.session_id);
    });
  } } } };
  window.addEventListener('DOMContentLoaded', () => {
    window.renderPreferences(prefs);
    window.renderAuthorized();
    window.renderProfile('alex@runfennec.com');
    window.renderAgents(agents);
    takeover();
    window.renderBilling(billing);
    window.renderRuntimeMetrics(metrics);
    window.renderProviders(providerUsage);
    window.renderTailnet(tailnet);
    document.addEventListener('pointerdown', () => emit('interact'), { capture: true });
    emit('ready');
  });
  // Walkthrough marks from the host (demo-scenario.ts): a waiting session shows
  // your reply, then flashes as it moves on. The list is rebuilt on each render,
  // so every row's marks are set again here. demo-viewport.css draws them.
  const markSessions = marks => {
    for (const row of document.querySelectorAll('#runtime-list .runtime-row')) {
      const mark = marks[row.querySelector('[data-session-id]')?.dataset.sessionId];
      row.classList.toggle('demo-answering', mark?.mark === 'answering');
      row.classList.toggle('demo-resumed', mark?.mark === 'resumed');
      if (mark?.reply) row.dataset.demoReply = mark.reply; else delete row.dataset.demoReply;
    }
  };
  window.addEventListener('message', event => {
    if (event.source !== parent || event.origin !== location.origin || event.data?.source !== 'fennec-demo-host') return;
    const { sessions, marks, panel, activity, theme } = event.data;
    if ((theme === 'dark' || theme === 'light') && theme !== prefs.theme) {
      prefs = { ...prefs, theme };
      window.renderPreferences(prefs);
    }
    if (sessions) { window.renderHerdrSessions(sessions); markSessions(marks || {}); }
    if (activity) { entries = activity; audit(document.querySelector('#audit-filter').value); }
    if (panel && panel !== currentTab) {
      currentTab = panel;
      automatic = true;
      window.tab(panel);
      // Native tab() sends through the bridge synchronously; its callback runs
      // before this microtask, so automatic navigation never pauses playback.
      queueMicrotask(() => { automatic = false; });
    }
    if (event.data.copied) window.renderAttachCopyResult(event.data.copied, true);
  });
})();
