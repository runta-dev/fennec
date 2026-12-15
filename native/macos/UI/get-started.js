// Get started (docs/get-started.md): a checklist above the Agents list that
// ends with the user's own agent running on the cloud computer from their
// usual terminal. Incomplete steps use current evidence; once all steps have
// succeeded, completion is durable and independent of runtime health. Nothing is
// required: the card can be hidden, and Fennec works the same without it.
// It reads panel.js's state (detectedAgents, takeoverAgents,
// activeTakeoverAgents, routeResults, lastSessionTerminals) and re-renders
// after each panel render that changes it.
(() => {
  const agentsView = document.querySelector('#agents');
  const list = document.querySelector('#agent-list');
  if (!agentsView || !list) return;
  const card = document.createElement('section');
  card.id = 'get-started';
  card.className = 'card get-started';
  card.hidden = true;
  card.setAttribute('aria-labelledby', 'get-started-title');
  agentsView.insertBefore(card, list);

  const commandOf = id => (id === 'cursor' ? 'cursor-agent' : id);
  const prefs = { hidden: false, done: false, known: false };
  // Values this card saved that the preferences have not echoed back yet. A
  // reply read before the save would otherwise undo it and bring the card back.
  const saving = {};
  // Panel state drops for a moment (a takeover or session refresh, the
  // preparation re-checking), so a step that was done stays done for HOLD and
  // only undoes itself when its condition stays false.
  const HOLD = 15_000;
  const lastTrue = {};
  let holdTimer = null;
  let lastActive = [];
  let sessionServiceReady = false;
  let preparationStatus = '';
  let preparationFailureStep = '';
  let queuedAgent = '';
  let autoOpenedAgentsTab = false;
  let discovery = 'loading';
  let waitingFor = '';
  let waitTimer = null;
  let waitExpired = false;
  let waitStarted = 0;
  let waitStage = '';
  let enableResult = null;
  // Whether the preparation pass started by the last enable has been seen running.
  let enablePassSeen = false;
  window.renderAgentEnableResult = value => { enableResult = value; enablePassSeen = false; trackWait(''); render(); };
  // The agent step 2 is configuring.
  let pendingShown = null;
  let coverage = null; // last renderTerminalCoverage reply
  let shellIntegration = null; // last renderShellIntegration reply
  let shellIntegrationSaving = false;
  let shellIntegrationDeclining = false;
  let shellIntegrationDeclined = false;
  let migrationNoticeDismissed = false;
  let migrationNoticeAcked = false;
  let coverageAsked = 0;
  let coverageKey = '';
  let checking = false;
  let fixing = false;
  let finishing = null;
  // What the card last showed. The panel re-renders every few seconds (the
  // session list), and rebuilding unchanged content made the card flash.
  let shown = '';
  const reportedSteps = new Set();
  let autoExpandedStep2 = false;
  let lastStep2Ready = false;
  let lastStep2Running = false;
  const reportOnboardingStep = (stepName, agentId) => {
    if (reportedSteps.has(stepName)) return;
    reportedSteps.add(stepName);
    const fields = { step: stepName };
    if (agentId) fields.agent = typeof window.telemetryAgentId === 'function' ? window.telemetryAgentId(agentId) : agentId;
    window.emitTelemetryEvent?.('onboarding_step', fields);
  };

  const el = (tag, cls, text) => { const node = document.createElement(tag); if (cls) node.className = cls; if (text !== undefined) node.textContent = text; return node; };
  const code = text => el('code', 'gs-code', text);
  const copyButton = text => {
    const b = el('button', 'gs-copy', "[[i18n:ui.gs_copy]]");
    b.type = 'button';
    b.onclick = () => { send('copy-text:' + text); b.textContent = "[[i18n:ui.gs_copied]]"; setTimeout(() => { b.textContent = "[[i18n:ui.gs_copy]]"; }, 1500); };
    return b;
  };
  const save = value => { Object.assign(saving, value); send('settings:' + JSON.stringify(value)); };
  const held = (name, value, keep = true) => {
    const now = Date.now();
    if (value) { lastTrue[name] = now; return true; }
    const since = now - (lastTrue[name] ?? -Infinity);
    if (!keep || since >= HOLD) { delete lastTrue[name]; return false; }
    if (!holdTimer) holdTimer = setTimeout(() => { holdTimer = null; render(); }, HOLD - since + 50);
    return true;
  };

  // Installed agents the cloud computer can run, Codex CLI -> Claude Code -> Antigravity CLI first.
  const candidates = () => {
    const order = ['codex', 'claude', 'agy'];
    return (typeof detectedAgents === 'undefined' ? [] : detectedAgents)
      .filter(a => a.installed && a.cloudSupported && a.id !== 'codex-desktop')
      .sort((a, b) => ((order.indexOf(a.id) + 1) || 9) - ((order.indexOf(b.id) + 1) || 9));
  };
  // Keep the checklist focused on the preferred CLIs without hiding other
  // enabled agents from completion evidence or changing the Agents tab.
  const agentChoices = () => {
    const installed = candidates();
    const preferred = installed.filter(a => ['codex', 'claude', 'agy'].includes(a.id));
    return preferred.length ? preferred : installed;
  };
  const preferredAgent = () => agentChoices()[0] || null;
  const openPreferredAgent = () => {
    const target = preferredAgent();
    if (target && typeof window.openAgentDetail === 'function') window.openAgentDetail(target.id, 'cloud');
    else if (typeof window.openAgentsTab === 'function') window.openAgentsTab();
  };
  const activeAgents = () => candidates().filter(a => activeTakeoverAgents.has(a.id));
  const liveSessionAgent = ids => {
    const found = (typeof lastSessionTerminals === 'undefined' ? [] : lastSessionTerminals)
      .find(t => t.state === 'live' && ids.includes(t.labels?.['fennec.agent'] || t.agent));
    return found ? (found.labels?.['fennec.agent'] || found.agent || '') : '';
  };
  const hasSession = ids => !!liveSessionAgent(ids);

  function requestCoverage(force, active = activeAgents()) {
    const key = active.map(a => a.id).sort().join(',');
    const now = Date.now();
    if (!force && key === coverageKey && now - coverageAsked < 60_000) return;
    coverageKey = key; coverageAsked = now; checking = true;
    send(force ? 'terminal-coverage-force' : 'terminal-coverage');
    send('shell-integration-get');
  }

  function step(n, title, done, current, body, showBody = current) {
    const row = el('li', 'gs-step' + (done ? ' done' : '') + (current ? ' current' : ''));
    const mark = el('span', 'gs-mark', done ? '' : String(n));
    mark.setAttribute('aria-hidden', 'true');
    if (done) mark.innerHTML = '<svg viewBox="0 0 16 16"><path d="M4 8.1 6.6 10.6 11.6 5.4"/></svg>';
    const main = el('div', 'gs-main');
    const head = el('div', 'gs-title', title);
    main.append(head);
    if (showBody && body) main.append(body);
    row.append(mark, main);
    return row;
  }

  function trackWait(reason) {
    const stage = reason === 'cloud' || reason === 'configuration' ? window.fennecPreparationStage || '' : '';
    if (reason === waitingFor && stage === waitStage) return;
    if (waitTimer) clearTimeout(waitTimer);
    if (reason !== waitingFor) waitStarted = Date.now();
    waitingFor = reason;
    waitStage = stage;
    waitExpired = false;
    // Cold allocation and first installation took 26–32s on Jarvis. A
    // progressing startup is not a failure at 30s: bound stalls and total time.
    const delay = reason === 'cloud' ? Math.max(0, Math.min(60_000, 180_000 - (Date.now() - waitStarted))) : 30_000;
    waitTimer = reason ? setTimeout(() => { waitTimer = null; waitExpired = true; render(); }, delay) : null;
  }

  function agentProblem(status) {
    return ({
      login_required: '[[i18n:ui.sign_in_again_to_continue_setup]]',
      credentials_required: '[[i18n:ui.sign_in_to_the_agents_you_want_to_use_on_your_mac_then_retry]]',
      provider_import_unsupported: '[[i18n:ui.agent_toggle_import_unsupported]]',
      credentials_unavailable: '[[i18n:ui.sign_in_to_the_agents_you_want_to_use_on_your_mac_then_retry]]',
      model_selection_required: '[[i18n:ui.choose_a_model]]',
      model_unavailable: '[[i18n:ui.choose_a_model]]',
      model_authentication_required: '[[i18n:ui.model_credentials_expired_sign_in_again]]',
      model_access_denied: '[[i18n:ui.model_access_denied_check_your_provider_s_limits]]',
      not_ready: '[[i18n:ui.cloud_computer_is_not_ready]]',
    })[status] || '[[i18n:ui.model_configuration_failed]]';
  }

  function preparationPercent(stage) {
    return ({
      allocating: 14,
      starting: 26,
      connecting: 38,
      checking_resources: 48,
      syncing_versions: 54,
      detecting_versions: 58,
      installing_node: 64,
      installing_session_service: 72,
      installing_magpie: 76,
      starting_magpie: 80,
      discovering_providers: 82,
      installing_model_plugins: 84,
      migrating_credentials: 86,
      restoring_model_accounts: 86,
      configuring_routes: 90,
      installing_claude: 92,
      installing_codex: 94,
      installing_pi: 96,
      installing_kimi: 97,
      installing_opencode: 97,
      runtime_ready: 78,
      setup_retrying: 20,
    })[stage] || 18;
  }

  function preparationNote() {
    if (preparationStatus === 'billing_restricted') return '[[i18n:ui.choose_plan_or_add_credits_to_create_cloud_computer]]';
    const stage = window.fennecPreparationStage;
    if (stage === 'failed' && preparationFailureStep) {
      const failureSteps = {
        resolve: '[[i18n:ui.setup_failed_connecting]]',
        shell_check: '[[i18n:ui.setup_failed_connecting]]',
        capacity: '[[i18n:ui.setup_failed_resources]]',
        terminal_binary: '[[i18n:ui.setup_failed_session_service]]',
        herdr: '[[i18n:ui.setup_failed_session_service]]',
        start_resident: '[[i18n:ui.setup_failed_session_service]]',
        manifest: '[[i18n:ui.setup_failed_tools]]',
        install_node: '[[i18n:ui.setup_failed_tools]]',
        install_agents: '[[i18n:ui.setup_failed_tools]]',
        sync_accounts: '[[i18n:ui.setup_failed_accounts]]',
        install_magpie: '[[i18n:ui.setup_failed_accounts]]',
        start_magpie: '[[i18n:ui.setup_failed_accounts]]',
        recover_routes: '[[i18n:ui.setup_failed_accounts]]',
      };
      if (failureSteps[preparationFailureStep]) return failureSteps[preparationFailureStep];
    }
    const messages = {
      allocating: '[[i18n:ui.allocating_cloud_computer]]',
      starting: '[[i18n:ui.starting_cloud_computer]]',
      connecting: '[[i18n:ui.connecting_to_cloud_computer]]',
      checking_resources: '[[i18n:ui.verifying_cloud_computer_resources]]',
      syncing_versions: '[[i18n:ui.checking_cloud_agents]]',
      detecting_versions: '[[i18n:ui.discovering_available_agents]]',
      installing_node: '[[i18n:ui.installing_runtime_tools]]',
      installing_session_service: '[[i18n:ui.preparing_session_service]]',
      installing_magpie: '[[i18n:ui.installing_model_gateway]]',
      starting_magpie: '[[i18n:ui.starting_model_gateway]]',
      discovering_providers: '[[i18n:ui.loading_model_configuration]]',
      installing_model_plugins: '[[i18n:ui.configuring_model_plugins]]',
      migrating_credentials: '[[i18n:ui.migrating_model_credentials]]',
      restoring_model_accounts: '[[i18n:ui.restoring_model_accounts]]',
      configuring_routes: '[[i18n:ui.finishing_cloud_computer_setup]]',
      installing_claude: '[[i18n:ui.installing_claude_code]]',
      installing_codex: '[[i18n:ui.installing_codex]]',
      installing_pi: '[[i18n:ui.installing_pi]]',
      installing_kimi: '[[i18n:ui.installing_kimi]]',
      installing_opencode: '[[i18n:ui.installing_opencode]]',
      runtime_ready: '[[i18n:ui.environment_started_agent_installation_pending]]',
      setup_retrying: '[[i18n:ui.retrying_setup]]',
      offline: '[[i18n:ui.offline_waiting_for_network]]',
      failed: '[[i18n:ui.environment_preparation_failed]]',
      disabled: '[[i18n:ui.cloud_computer_is_not_ready]]',
      unreachable: '[[i18n:ui.cant_reach_cloud_computer]]',
      credentials_required: '[[i18n:ui.sign_in_again_to_continue_setup]]',
    };
    return messages[stage] || '[[i18n:ui.gs_preparing]]';
  }

  // The person only picks an agent: Confirm configures that agent's default
  // model by itself (enable_cloud_agent.go), so step 2 never lists models
  // (FEN-1265, 17:48). A model problem left after Confirm means the cloud has
  // no model from this sign-in: say so and import the Mac's sign-in again.
  // model_unavailable comes after a confirmed import whose models were not
  // listed in time (FEN-1285): say the import worked and when to try again.
  function noModelBody(agent, failed) {
    const body = el('div', 'gs-body');
    const copy = failed === 'model_unavailable' ? '[[i18n:ui.cloud_models_pending_import]]' : '[[i18n:ui.cloud_models_empty_import]]';
    const note = el('p', 'gs-note', translate(copy).replace(/\{agent\}/g, agent.name.split(' / ')[0]));
    note.setAttribute('role', 'alert');
    const fix = el('button', 'gs-fix', '[[i18n:ui.import_from_this_mac]]'); fix.type = 'button';
    fix.onclick = () => { trackWait(''); window.toggleAgentRunInCloud?.(agent, { confirm: true }); render(); };
    body.append(note, fix);
    return body;
  }

  function waitingBody(waiting, failed) {
    if (waiting === 'configuration' && pendingShown && ['model_unavailable', 'model_selection_required', 'consent_required'].includes(failed)) {
      return noModelBody(pendingShown, failed);
    }
    const body = el('div', 'gs-body');
    if (waiting) {
      const problem = failed || waitExpired;
      const message = waiting === 'configuration' && typeof failed === 'string' ? agentProblem(failed) : waitExpired && !failed ? '[[i18n:ui.gs_wait_timed_out]]'
        : waiting === 'agents' ? (failed ? '[[i18n:ui.gs_agents_failed]]' : '[[i18n:ui.gs_detecting_agents]]')
        : waiting === 'configuration' ? (failed ? '[[i18n:ui.model_configuration_failed]]'
          // The preparation pass an enable starts names what it is doing;
          // its opening allocating says nothing about this computer.
          : ['', 'agents_installed', 'allocating'].includes(window.fennecPreparationStage || '') ? '[[i18n:ui.configuring_agent_models]]' : preparationNote())
        : waiting === 'selection' ? '[[i18n:ui.gs_loading_selection]]' : preparationNote();
      if (waiting === 'cloud' && !problem) {
        body.append(el('p', 'gs-setup-muted', '[[i18n:ui.gs_choose_sync_next_step]]'));
        const bar = el('div', 'gs-setup-progress');
        bar.setAttribute('role', 'progressbar');
        const fill = el('span', 'gs-setup-progress-fill');
        fill.style.width = preparationPercent(window.fennecPreparationStage || '') + '%';
        bar.append(fill);
        body.append(bar);
      }
      const note = el('p', 'gs-note' + (problem ? '' : ' loading-shimmer'), message);
      note.setAttribute('role', problem ? 'alert' : 'status');
      body.append(note);
      body.setAttribute('aria-busy', String(!problem));
      if (waiting === 'cloud' && !problem && window.isAgentsWrappedAvailable?.() === true) {
        const year = el('button', 'gs-link gs-year-link', '[[i18n:ui.gs_while_waiting_year]]');
        year.type = 'button';
        year.onclick = () => { if (window.isAgentsWrappedAvailable?.() === true) window.openAgentsWrapped?.(); };
        body.append(year);
      }
      if (problem) {
        const actions = el('div', 'gs-links');
        if (waiting === 'cloud' && preparationStatus === 'billing_restricted') {
          const hasPlan = typeof lastBillingPayload !== 'undefined' && !!lastBillingPayload?.plan;
          const topUp = el('button', 'gs-fix', hasPlan ? '[[i18n:ui.add_credits]]' : '[[i18n:ui.choose_a_plan]]');
          topUp.type = 'button';
          topUp.onclick = () => send(hasPlan ? 'open-billing' : 'open-plans');
          actions.append(topUp);
        }
        const loginRequired = waiting === 'cloud' && window.fennecPreparationStage === 'credentials_required';
        const retry = el('button', 'gs-fix', loginRequired ? '[[i18n:ui.sign_in]]' : '[[i18n:ui.retry]]');
        retry.type = 'button';
        retry.onclick = () => {
          trackWait('');
          if (waiting === 'agents') discovery = 'loading';
          if (waiting === 'configuration') {
            const agent = candidates().find(a => a.id === enableResult?.agent) || candidates().find(a => takeoverAgents.has(a.id));
            if (agent) window.toggleAgentRunInCloud?.(agent, {confirm: true});
          } else send(waiting === 'agents' ? 'refresh:agents' : loginRequired ? 'login' : 'retry-runtime');
          render();
        };
        actions.append(retry);
        body.append(actions);
      }
    }
    return body;
  }

  function stepAgents(waiting, failed, ready = true) {
    const body = ready ? waitingBody(waiting, failed) : el('div', 'gs-body');
    const found = agentChoices();
    if (ready && waiting && (!found.length || waiting === 'agents')) return body;
    if (!found.length) {
      if (!ready && discovery !== 'loaded') {
        body.append(el('p', 'gs-note loading-shimmer', '[[i18n:ui.gs_detecting_agents]]'));
        return body;
      }
      body.append(el('p', 'gs-note', "[[i18n:ui.gs_install_an_agent]]"));
      const links = el('div', 'gs-links');
      for (const [label, url] of [["Codex CLI", 'https://github.com/openai/codex'], ["Claude Code", 'https://github.com/anthropics/claude-code']]) {
        const a = el('button', 'gs-link', label); a.type = 'button';
        a.onclick = () => send('update-open-url:' + JSON.stringify({ url }));
        links.append(a);
      }
      body.append(links);
      return body;
    }
    if (!ready) {
      body.append(el('p', 'gs-note' + (queuedAgent ? ' gs-queued-note' : ''), queuedAgent ? "[[i18n:ui.gs_will_start_when_ready]]" : "[[i18n:ui.gs_pick_an_agent]]"));
    } else if (!waiting) {
      body.append(el('p', 'gs-note', "[[i18n:ui.gs_pick_an_agent]]"));
    }
    const chips = el('div', 'gs-chips');
    for (const agent of found) {
      const queued = !ready && queuedAgent === agent.id;
      const chip = el('button', 'gs-chip' + (queued ? ' is-queued' : '')); chip.type = 'button';
      const icon = typeof window.createAgentIcon === 'function'
        ? window.createAgentIcon(agent.icon)
        : Object.assign(el('img', 'agent-icon'), { alt: '', src: 'icons/' + agent.icon, draggable: false });
      const name = el('span', '', agent.name.split(' / ')[0]);
      chip.append(icon, name);
      if (!ready) {
        chip.setAttribute('aria-pressed', String(queued));
        chip.disabled = false;
        chip.onclick = () => { queuedAgent = agent.id; render(); };
      } else {
        chip.disabled = takeoverChanging || !takeoverSelectionKnown;
        chip.onclick = () => window.toggleAgentRunInCloud?.(agent, {confirm: true});
      }
      chips.append(chip);
    }
    body.append(chips);
    return body;
  }

  let terminalLaunch = {agent: '', state: '', text: '', attempt: ''};
  let terminalAnimation = null;
  // FEN-1316: one random ID per Open in Terminal click. It rides on the
  // click's submit and on the terminal's opened/failed receipt as run_id, and
  // reaches the cloud session this click starts, so the four can be joined.
  const validAttempt = id => typeof id === 'string' && /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(id);
  const newAttempt = () => {
    try { const id = crypto.randomUUID().toLowerCase(); return validAttempt(id) ? id : ''; } catch { return ''; }
  };
  const terminalEvent = (agent, action, attempt, extra = {}) => window.emitTelemetryEvent?.('onboarding_action', {
    step: 'first_cloud_session', action, agent: window.telemetryAgentId?.(agent) || agent,
    ...(validAttempt(attempt) ? {run_id: attempt} : {}), ...extra,
  });
  function openTerminal(agent) {
    if (['typing', 'opening', 'opened'].includes(terminalLaunch.state)) return;
    const attempt = newAttempt();
    terminalEvent(agent.id, 'submit', attempt);
    terminalLaunch = {agent: agent.id, state: 'typing', text: '', attempt};
    render();
    const command = commandOf(agent.id);
    const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    let index = 0;
    const advance = () => {
      if (!authorized || !activeTakeoverAgents.has(agent.id)) {
        clearTimeout(terminalAnimation); terminalLaunch = {agent:'', state:'', text:'', attempt:''}; render(); return;
      }
      if (index < command.length && !reduced) {
        terminalLaunch.text = command.slice(0, ++index);
        const preview = card.querySelector('.gs-open-terminal');
        if (preview) preview.textContent = terminalLaunch.text;
        terminalAnimation = setTimeout(advance, 65);
        return;
      }
      terminalLaunch.text = command + ' ↵';
      terminalLaunch.state = 'opening';
      render();
      terminalAnimation = setTimeout(() => send('get-started-terminal:' + agent.id + (attempt ? ':' + attempt : '')), reduced ? 0 : 180);
    };
    advance();
  }
  window.renderGetStartedTerminal = value => {
    if (!value || value.agent !== terminalLaunch.agent) return;
    terminalLaunch.state = ['opened', 'denied'].includes(value.status) ? value.status : 'failed';
    const attempt = validAttempt(value.attempt) ? value.attempt : terminalLaunch.attempt;
    // The receipt says only that the system terminal opened the command; the
    // first_cloud_session milestone still needs a live cloud session.
    if (terminalLaunch.state === 'opened') { if (attempt) terminalEvent(value.agent, 'success', attempt); }
    else terminalEvent(value.agent, 'failed', attempt, {error: value.status === 'denied' ? 'refused' : 'unavailable'});
    render();
  };

  function ackMigrationNotice() {
    if (migrationNoticeAcked) return;
    migrationNoticeAcked = true;
    send('shell-integration-notice-ack');
  }

  function appendShellIntegration(body, visible) {
    const si = shellIntegration;
    if (!si || si.error) return;
    if (si.notice === 'migrated' && !migrationNoticeDismissed) {
      const notice = el('div', 'gs-notice');
      notice.setAttribute('role', 'status');
      const text = el('p', 'gs-note', "[[i18n:ui.gs_shell_integration_migrated]]");
      const dismiss = el('button', 'icon gs-notice-close', '×');
      dismiss.type = 'button';
      dismiss.setAttribute('aria-label', "[[i18n:ui.close]]");
      dismiss.onclick = () => { migrationNoticeDismissed = true; ackMigrationNotice(); render(); };
      notice.append(text, dismiss);
      body.append(notice);
      if (visible) ackMigrationNotice();
    }
    let skippedShown = false;
    if (si.decided === false) {
      const consent = el('div', 'gs-consent');
      consent.append(
        el('p', 'gs-consent-title', "[[i18n:ui.gs_shell_integration_title]]"),
        el('p', 'gs-note', "[[i18n:ui.gs_shell_integration_body]]"),
      );
      if (Array.isArray(si.files) && si.files.length) {
        const files = el('ul', 'gs-files');
        for (const file of si.files) {
          const item = el('li');
          item.append(code(file));
          files.append(item);
        }
        consent.append(files);
      }
      const skippedEntries = si.skipped && typeof si.skipped === 'object' ? Object.entries(si.skipped) : [];
      if (skippedEntries.length) {
        skippedShown = true;
        consent.append(el('p', 'gs-note', "[[i18n:ui.gs_shell_integration_skipped]]"));
        const skippedList = el('ul', 'gs-files');
        for (const [path, reason] of skippedEntries) {
          const item = el('li');
          item.append(code(path));
          if (reason) item.append(' (' + reason + ')');
          skippedList.append(item);
        }
        consent.append(skippedList);
      }
      const actions = el('div', 'gs-links');
      const yes = el('button', 'gs-primary', "[[i18n:ui.gs_shell_integration_yes]]");
      yes.type = 'button';
      yes.disabled = shellIntegrationSaving;
      yes.onclick = () => { shellIntegrationSaving = true; shellIntegrationDeclining = false; render(); send('shell-integration-set:on'); };
      const notNow = el('button', 'gs-fix', "[[i18n:ui.gs_shell_integration_not_now]]");
      notNow.type = 'button';
      notNow.disabled = shellIntegrationSaving;
      notNow.onclick = () => { shellIntegrationSaving = true; shellIntegrationDeclining = true; render(); send('shell-integration-set:off'); };
      actions.append(yes, notNow);
      consent.append(actions);
      body.append(consent);
    } else if (shellIntegrationDeclined && !si.enabled) {
      const declined = el('p', 'gs-note', "[[i18n:ui.gs_shell_integration_declined]]");
      declined.setAttribute('role', 'status');
      body.append(declined);
    }
    if (si.enabled && si.reopen_hint) {
      const hint = el('p', 'gs-note gs-reopen-hint', si.reopen_hint);
      hint.setAttribute('role', 'status');
      body.append(hint);
    }
    if ((si.supported === false || si.snippet) && si.snippet) {
      if (!skippedShown) body.append(el('p', 'gs-note', "[[i18n:ui.gs_shell_integration_snippet]]"));
      const line = el('div', 'gs-command');
      line.append(code(si.snippet), copyButton(si.snippet));
      body.append(line);
    }
  }

  function stepTerminal(active, visible) {
    const body = el('div', 'gs-body');
    const preferred = active[0];
    if (preferred) {
      const launch = el('button', 'gs-open-terminal', "[[i18n:ui.gs_open_terminal]]");
      launch.type = 'button';
      launch.disabled = ['typing', 'opening', 'opened'].includes(terminalLaunch.state);
      launch.onclick = () => openTerminal(preferred);
      if (['typing', 'opening'].includes(terminalLaunch.state)) launch.textContent = terminalLaunch.text || '…';
      const controls = el('div', 'gs-launch'); controls.append(launch); body.append(controls);
      if (terminalLaunch.state) {
        const message = terminalLaunch.state === 'denied' ? "[[i18n:ui.gs_terminal_denied]]"
          : terminalLaunch.state === 'failed' ? "[[i18n:ui.gs_terminal_failed]]"
          : terminalLaunch.state === 'opened' ? "[[i18n:ui.gs_terminal_opened]]" : "[[i18n:ui.gs_terminal_opening]]";
        const status = el('p', 'gs-note gs-launch-status', translate(message).replace('{command}', commandOf(preferred.id)));
        status.setAttribute('role', ['denied','failed'].includes(terminalLaunch.state) ? 'alert' : 'status');
        body.append(status);
      }
    }
    appendShellIntegration(body, visible);
    if (checking && !coverage) { body.append(el('p', 'gs-note gs-checking', "[[i18n:ui.gs_checking_terminal]]")); return body; }
    if (!coverage || coverage.error) return body;
    let snippetNeeded = false;
    for (const agent of active) {
      const c = coverage.agents?.[agent.id];
      if (!c || ['covered_by_function', 'covered_by_shim', 'covered_by_entry', 'not_installed'].includes(c.coverage)) continue;
      const problem = el('p', 'gs-problem');
      if (c.coverage === 'shadowed_by_alias' || c.coverage === 'shadowed_by_function') {
        problem.append(code(commandOf(agent.id)), ' ', c.coverage === 'shadowed_by_alias' ? "[[i18n:ui.gs_is_your_alias]]" : "[[i18n:ui.gs_is_your_function]]");
      } else {
        problem.append(code(commandOf(agent.id)), ' ', "[[i18n:ui.gs_still_runs_on_mac]]");
        snippetNeeded = true;
      }
      body.append(problem);
    }
    if (snippetNeeded) {
      const fix = el('button', 'gs-fix', fixing ? "[[i18n:ui.gs_fixing]]" : "[[i18n:ui.gs_fix]]"); fix.type = 'button';
      fix.disabled = fixing;
      fix.onclick = () => { fixing = true; render(); send('terminal-fix'); };
      body.append(fix);
      if (coverage.snippet) {
        body.append(el('p', 'gs-note', "[[i18n:ui.gs_add_this_line]]"));
        const line = el('div', 'gs-command');
        line.append(code(coverage.snippet), copyButton(coverage.snippet));
        body.append(line);
      }
    }
    return body;
  }

  function render() {
    const signedIn = typeof authorized !== 'undefined' && authorized;
    const selectionKnown = typeof takeoverSelectionKnown !== 'undefined' && takeoverSelectionKnown;
    if (!signedIn) {
      sessionServiceReady = false;
      preparationStatus = '';
      preparationFailureStep = '';
      queuedAgent = '';
      autoOpenedAgentsTab = false;
      enableResult = null;
      clearTimeout(terminalAnimation);
      terminalLaunch = {agent:'', state:'', text:''};
      shellIntegration = null;
      shellIntegrationSaving = false;
      shellIntegrationDeclining = false;
      shellIntegrationDeclined = false;
      migrationNoticeDismissed = false;
      migrationNoticeAcked = false;
      autoExpandedStep2 = false;
      reportedSteps.clear();
      for (const name of Object.keys(lastTrue)) delete lastTrue[name];
    } else {
      reportOnboardingStep('signed_in');
    }
    if (!signedIn || !prefs.known || prefs.hidden || (prefs.done && !finishing)) { trackWait(''); card.hidden = true; shown = ''; return; }
    // Keep the confirmed completion view stable until its short display ends.
    if (prefs.done && finishing) return;
    // Both steps use current runtime evidence. A saved preparation checkpoint
    // cannot establish that this cloud computer can accept an agent now.
    const stage = window.fennecPreparationStage || '';
    // agents_need_attention is a finished runtime with some agent routes still
    // to configure; step 2 owns those per-agent problems.
    const preparationFailed = ['failed', 'offline', 'disabled', 'credentials_required', 'unreachable'].includes(stage);
    // Every preparation pass, including the one enabling an agent starts,
    // opens with allocating before it looks at the computer. For a computer
    // already ready that says nothing, so step 1 keeps its tick for HOLD;
    // starting (the computer is really coming up) and failures undo it at once.
    const ready = held('ready', !preparationFailed && !['allocating', 'starting'].includes(stage) && sessionServiceReady,
      !preparationFailed && stage === 'allocating' && sessionServiceReady);
    if (!ready && !autoOpenedAgentsTab && typeof window.openAgentsTab === 'function') {
      autoOpenedAgentsTab = true;
      window.openAgentsTab();
    }
    const activeNow = activeAgents();
    // Only an agent that is still selected keeps step 2: removing it is the
    // user's choice, not a refresh.
    const stillSelected = lastActive.filter(a => takeoverAgents.has(a.id) && candidates().some(c => c.id === a.id));
    const running = held('running', ready && activeNow.length > 0, ready && stillSelected.length > 0);
    if (running) queuedAgent = '';
    if (ready && !running && queuedAgent) {
      const queued = agentChoices().find(a => a.id === queuedAgent) || candidates().find(a => a.id === queuedAgent);
      if (queued && selectionKnown) {
        queuedAgent = '';
        window.toggleAgentRunInCloud?.(queued, {confirm: true});
      } else if (!queued && discovery === 'loaded') {
        queuedAgent = '';
      }
    }
    if (activeNow.length) lastActive = activeNow;
    const active = activeNow.length ? activeNow : (running ? stillSelected : []);
    const sessionAgent = running ? liveSessionAgent(active.map(a => a.id)) : '';
    const started = running && held('started', !!sessionAgent);
    lastStep2Ready = ready;
    lastStep2Running = running;
    if (ready) reportOnboardingStep('cloud_ready');
    if (running && active[0]) reportOnboardingStep('agent_enabled', active[0].id);
    if (started) reportOnboardingStep('first_cloud_session', sessionAgent || active[0]?.id || '');
    const doneCount = [ready, running, started].filter(Boolean).length;
    // A saved location is not an operation the person just started. Until
    // Confirm, step 2 offers agent choices while background restoration runs.
    // The agent just confirmed here keeps syncing until the cloud reports it
    // active: the enable reply comes back while its preparation pass may still run.
    const pendingAgent = candidates().find(agent => agent.id === enableResult?.agent && (enableResult.status !== 'configured'
      || (ready && takeoverAgents.has(agent.id) && !activeTakeoverAgents.has(agent.id))));
    const waiting = !ready ? 'cloud' : running ? ''
      : !candidates().length && discovery !== 'loaded' ? 'agents'
      : !selectionKnown ? 'selection' : pendingAgent ? 'configuration' : '';
    pendingShown = pendingAgent || null;
    const routeStatus = pendingAgent && (enableResult?.agent === pendingAgent.id && enableResult.status !== 'configured'
      ? enableResult.status : routeResults.get(pendingAgent.id)?.status);
    // After a configured reply, route results stay stale (from before Confirm)
    // or interim until the pass it started finishes: a missing model then is
    // still in progress unless that pass ended or the wait ran out.
    const syncing = enableResult?.status === 'configured' && pendingAgent?.id === enableResult.agent;
    if (syncing && !['', 'agents_installed'].includes(stage) && !preparationFailed) enablePassSeen = true;
    const passSettled = enablePassSeen && (stage === 'agents_installed' || preparationFailed);
    const interim = syncing && !passSettled && !waitExpired && ['model_unavailable', 'model_selection_required', 'consent_required', 'credentials_required'].includes(routeStatus);
    const failed = waiting === 'agents' ? discovery === 'failed'
      : waiting === 'configuration' ? (routeStatus && !interim && !['pending', 'configured', 'configuring'].includes(routeStatus) ? routeStatus : false)
      : waiting === 'cloud' && preparationFailed;
    trackWait(waiting);
    if (running && !started) requestCoverage(false, active);
    // Before the key, so starting the timer does not rebuild the card.
    if (doneCount === 3) {
      prefs.done = true;
      save({ get_started_done: true });
      if (!finishing) finishing = setTimeout(() => { finishing = null; render(); }, 8000);
    }

    // Only what the card shows: a newer coverage check with the same result
    // (checked_at) or a re-check behind a shown result changes nothing.
    const coverageShown = !coverage ? null : coverage.error ? 'error'
      : [active.map(a => coverage.agents?.[a.id]?.coverage || ''), coverage.snippet || ''];
    const shellIntegrationShown = !shellIntegration ? null : shellIntegration.error ? 'error' : [
      !!shellIntegration.decided, !!shellIntegration.enabled, shellIntegration.supported !== false,
      shellIntegration.files || [], shellIntegration.skipped || null,
      shellIntegration.snippet || '', shellIntegration.reopen_hint || '',
      shellIntegration.notice || '', shellIntegrationSaving, shellIntegrationDeclined, migrationNoticeDismissed,
    ];
    const key = JSON.stringify({
      terminalLaunch: [terminalLaunch.agent, terminalLaunch.state], ready, doneCount, waiting, failed, waitExpired, stage: waiting === 'cloud' || waiting === 'configuration' ? stage : '', prepStatus: waiting === 'cloud' ? preparationStatus : '', prepFailure: waiting === 'cloud' ? preparationFailureStep : '', queuedAgent, year: window.isAgentsWrappedAvailable?.() === true, finishing: !!finishing, checking: checking && !coverage, fixing, coverage: coverageShown, shellIntegration: shellIntegrationShown,
      active: active.map(a => a.id),
      changing: takeoverChanging, known: selectionKnown, noModels: !!window.cloudModelsMissing?.(),
      agents: candidates().map(a => [a.id, a.name, a.icon, takeoverAgents.has(a.id), routeResults.get(a.id)?.status || '']),
    });
    if (key === shown && !card.hidden) return;
    shown = key;
    card.replaceChildren();
    const head = el('div', 'gs-head');
    const title = el('h2', 'gs-heading', "[[i18n:ui.gs_get_started]]"); title.id = 'get-started-title';
    const count = el('span', 'gs-count', doneCount + ' / 3');
    const close = el('button', 'icon ios-app-close gs-close'); close.type = 'button';
    close.setAttribute('aria-label', "[[i18n:ui.gs_hide]]"); close.title = "[[i18n:ui.gs_hide]]";
    close.innerHTML = '<svg viewBox="0 0 20 20" aria-hidden="true"><path d="m6 6 8 8M14 6l-8 8"/></svg>';
    close.onclick = () => { prefs.hidden = true; card.hidden = true; shown = ''; save({ get_started_hidden: true }); };
    head.append(title, count, close);
    const progress = el('div', 'gs-progress');
    progress.setAttribute('aria-hidden', 'true');
    for (let i = 0; i < 3; i++) progress.append(el('span', i < doneCount ? 'on' : ''));
    const steps = el('ol', 'gs-steps');
    const prep = !ready ? waitingBody('cloud', failed) : null;
    const step2Row = step(2, "[[i18n:ui.gs_run_on_cloud]]", running, ready && !running, !running ? stepAgents(ready ? waiting : '', ready ? failed : false, ready) : null, !running);
    if (ready && !running) {
      const step2Title = step2Row.querySelector('.gs-title');
      if (step2Title) {
        step2Title.style.cursor = 'pointer';
        step2Title.onclick = () => openPreferredAgent();
      }
    }
    steps.append(
      step(1, ready ? "[[i18n:ui.gs_cloud_ready]]" : "[[i18n:ui.preparing_cloud_computer]]", ready, !ready, prep),
      step2Row,
      step(3, active[0] ? translate("[[i18n:ui.gs_start_agent_from_terminal]]").replace('{agent}', active[0].name.split(' / ')[0].replace(/ CLI$/, '')) : "[[i18n:ui.gs_start_from_terminal]]", started, running && !started, stepTerminal(active, running && !started)),
    );
    card.append(head, progress, steps);
    if (doneCount === 3) card.append(el('p', 'gs-finished', "[[i18n:ui.gs_detach_hint]]"));
    card.hidden = false;
  }

  const after = name => {
    const original = window[name];
    if (typeof original !== 'function') return;
    window[name] = (...args) => { const out = original(...args); render(); return out; };
  };
  for (const name of ['renderAgents', 'renderTakeover', 'renderHerdrSessions', 'renderRouteResults', 'renderAuthorized', 'renderSignedOut']) after(name);
  const preparation = window.renderPreparation;
  let preparedRuntime = '';
  if (typeof preparation === 'function') {
    window.renderPreparation = state => {
      const out = preparation(state);
      sessionServiceReady = state?.session_service_ready === 'true' || state?.session_service_ready === true;
      const runtimeId = state?.runtime_id || '';
      if (runtimeId && preparedRuntime && runtimeId !== preparedRuntime) delete lastTrue.ready;
      if (runtimeId) preparedRuntime = runtimeId;
      preparationStatus = state?.status || '';
      preparationFailureStep = state?.failure_step || '';
      render();
      return out;
    };
  }
  window.onAgentsTabOpened = () => {
    if (autoExpandedStep2 || !lastStep2Ready || lastStep2Running || prefs.done || prefs.hidden) return;
    if (typeof expandedAgent !== 'undefined' && expandedAgent) return;
    const target = preferredAgent();
    if (!target) return;
    autoExpandedStep2 = true;
    window.openAgentDetail?.(target.id, 'cloud');
  };
  window.renderAgentDiscovery = state => { discovery = state; render(); };
  const preferences = window.renderPreferences;
  let onboardingRuntime = null;
  window.renderPreferences = value => {
    preferences(value);
    // A different cloud computer is a new installation (FEN-1264): forget
    // this card's progress and take done/hidden as the daemon reset them.
    const runtime = value?.onboarding_runtime_id || '';
    if (runtime && onboardingRuntime !== null && runtime !== onboardingRuntime) {
      prefs.done = false; prefs.hidden = false;
      delete saving.get_started_done; delete saving.get_started_hidden;
      for (const name of Object.keys(lastTrue)) delete lastTrue[name];
      lastActive = []; enableResult = null; queuedAgent = ''; preparationStatus = ''; preparationFailureStep = ''; autoExpandedStep2 = false; reportedSteps.clear();
      shellIntegration = null; shellIntegrationSaving = false; shellIntegrationDeclining = false; shellIntegrationDeclined = false; migrationNoticeDismissed = false; migrationNoticeAcked = false;
      if (finishing) { clearTimeout(finishing); finishing = null; }
      shown = '';
    }
    if (runtime) onboardingRuntime = runtime;
    prefs.known = true;
    // A value this card saved wins until the preferences echo it back.
    for (const [name, field] of [['hidden', 'get_started_hidden'], ['done', 'get_started_done']]) {
      if (field in saving && (value[field] === true) === saving[field]) delete saving[field];
      if (field in saving) prefs[name] = saving[field];
      else prefs[name] = prefs[name] || value[field] === true;
    }
    render();
  };
  window.renderTerminalCoverage = value => {
    checking = false; fixing = false;
    coverage = value || { error: true };
    render();
  };
  window.renderShellIntegration = value => {
    shellIntegrationSaving = false;
    if (!value || value.error) {
      shellIntegrationDeclining = false;
      shellIntegration = { error: true };
      render();
      return;
    }
    if (typeof value.decided !== 'boolean') return;
    shellIntegration = value;
    if (shellIntegrationDeclining && value.decided && !value.enabled) shellIntegrationDeclined = true;
    else if (value.enabled) shellIntegrationDeclined = false;
    shellIntegrationDeclining = false;
    render();
  };
})();
