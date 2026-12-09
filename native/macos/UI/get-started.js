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
  let discovery = 'loading';
  let waitingFor = '';
  let waitTimer = null;
  let waitExpired = false;
  let waitStarted = 0;
  let waitStage = '';
  let enableResult = null;
  window.renderAgentEnableResult = value => { enableResult = value; trackWait(''); render(); };
  // The agent step 2 is configuring, and a model picked in the card until
  // model.set answers (its route result then decides).
  let pendingShown = null;
  let choosingModel = '';
  let coverage = null; // last renderTerminalCoverage reply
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
    const stage = reason === 'cloud' ? window.fennecPreparationStage || '' : '';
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
      credentials_unavailable: '[[i18n:ui.sign_in_to_the_agents_you_want_to_use_on_your_mac_then_retry]]',
      model_selection_required: '[[i18n:ui.choose_a_model]]',
      model_unavailable: '[[i18n:ui.choose_a_model]]',
      model_authentication_required: '[[i18n:ui.model_credentials_expired_sign_in_again]]',
      model_access_denied: '[[i18n:ui.model_access_denied_check_your_provider_s_limits]]',
      not_ready: '[[i18n:ui.cloud_computer_is_not_ready]]',
    })[status] || '[[i18n:ui.model_configuration_failed]]';
  }

  function preparationNote() {
    const messages = {
      starting: '[[i18n:ui.starting_cloud_computer]]',
      connecting: '[[i18n:ui.connecting_to_cloud_computer]]',
      installing_session_service: '[[i18n:ui.preparing_session_service]]',
      migrating_credentials: '[[i18n:ui.migrating_model_credentials]]',
      starting_magpie: '[[i18n:ui.starting_model_gateway]]',
      configuring_routes: '[[i18n:ui.configuring_agent_models]]',
      offline: '[[i18n:ui.offline_waiting_for_network]]',
      failed: '[[i18n:ui.environment_preparation_failed]]',
      disabled: '[[i18n:ui.cloud_computer_is_not_ready]]',
      unreachable: '[[i18n:ui.cant_reach_cloud_computer]]',
      credentials_required: '[[i18n:ui.sign_in_again_to_continue_setup]]',
    };
    return messages[window.fennecPreparationStage] || '[[i18n:ui.gs_preparing]]';
  }

  // A model problem is not fixed by trying the same thing again (FEN-1265):
  // offer the cloud's models of this agent to pick from, or, when the cloud
  // has none, say so and import the Mac's sign-in again.
  function modelChoiceBody(agent, status) {
    const body = el('div', 'gs-body');
    const configAgent = agent.id === 'codex-desktop' ? 'codex' : agent.id;
    const name = agent.name.split(' / ')[0];
    const all = typeof gatewayModels === 'undefined' ? [] : gatewayModels;
    const own = all.filter(id => id.startsWith(configAgent + '/'));
    const offered = status === 'consent_required' ? [] : (own.length ? own : all).slice(0, 4);
    const note = el('p', 'gs-note', offered.length ? translate('[[i18n:ui.choose_a_model]]')
      : translate('[[i18n:ui.cloud_models_empty_import]]').replace('{agent}', name));
    note.setAttribute('role', 'alert');
    body.append(note);
    if (offered.length) {
      const chips = el('div', 'gs-chips');
      for (const id of offered) {
        const described = typeof describeGatewayModel === 'function' ? describeGatewayModel(id, typeof gatewayCatalogByID === 'undefined' ? new Map() : gatewayCatalogByID) : null;
        const chip = el('button', 'gs-chip', described?.name || id); chip.type = 'button';
        chip.disabled = !!choosingModel;
        chip.onclick = () => {
          choosingModel = id;
          enableResult = { agent: agent.id, status: 'pending' };
          trackWait('');
          send('select-model:' + JSON.stringify({ agent: configAgent, model: id, location: 'cloud' }));
          render();
        };
        chips.append(chip);
      }
      body.append(chips);
    } else {
      const fix = el('button', 'gs-fix', '[[i18n:ui.import_from_this_mac]]'); fix.type = 'button';
      fix.onclick = () => { trackWait(''); window.toggleAgentRunInCloud?.(agent, { confirm: true }); render(); };
      body.append(fix);
    }
    return body;
  }

  function waitingBody(waiting, failed) {
    if (waiting === 'configuration' && pendingShown && ['model_unavailable', 'model_selection_required', 'consent_required'].includes(failed)) {
      return modelChoiceBody(pendingShown, failed);
    }
    const body = el('div', 'gs-body');
    if (waiting) {
      const problem = failed || waitExpired;
      const message = waiting === 'configuration' && typeof failed === 'string' ? agentProblem(failed) : waitExpired && !failed ? '[[i18n:ui.gs_wait_timed_out]]'
        : waiting === 'agents' ? (failed ? '[[i18n:ui.gs_agents_failed]]' : '[[i18n:ui.gs_detecting_agents]]')
        : waiting === 'configuration' ? (failed ? '[[i18n:ui.model_configuration_failed]]' : '[[i18n:ui.configuring_agent_models]]')
        : waiting === 'selection' ? '[[i18n:ui.gs_loading_selection]]' : preparationNote();
      const note = el('p', 'gs-note' + (problem ? '' : ' loading-shimmer'), message);
      note.setAttribute('role', problem ? 'alert' : 'status');
      body.append(note);
      body.setAttribute('aria-busy', String(!problem));
      if (problem) {
        const retry = el('button', 'gs-fix', '[[i18n:ui.retry]]');
        retry.type = 'button';
        retry.onclick = () => {
          trackWait('');
          if (waiting === 'agents') discovery = 'loading';
          if (waiting === 'configuration') {
            const agent = candidates().find(a => a.id === enableResult?.agent) || candidates().find(a => takeoverAgents.has(a.id));
            if (agent) window.toggleAgentRunInCloud?.(agent, {confirm: true});
          } else send(waiting === 'agents' ? 'refresh:agents' : 'retry-runtime');
          render();
        };
        body.append(retry);
      }
    }
    return body;
  }

  function stepAgents(waiting, failed) {
    const body = waitingBody(waiting, failed);
    const found = agentChoices();
    if (waiting && (!found.length || waiting === 'agents')) return body;
    if (!found.length) {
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
    if (!waiting) body.append(el('p', 'gs-note', "[[i18n:ui.gs_pick_an_agent]]"));
    const chips = el('div', 'gs-chips');
    for (const agent of found) {
      const chip = el('button', 'gs-chip'); chip.type = 'button';
      const icon = typeof window.createAgentIcon === 'function'
        ? window.createAgentIcon(agent.icon)
        : Object.assign(el('img', 'agent-icon'), { alt: '', src: 'icons/' + agent.icon, draggable: false });
      const name = el('span', '', agent.name.split(' / ')[0]);
      chip.append(icon, name);
      const route = routeResults.get(agent.id);
      const selected = takeoverAgents.has(agent.id);
      chip.disabled = takeoverChanging || !takeoverSelectionKnown;
      chip.onclick = () => window.toggleAgentRunInCloud?.(agent, {confirm: true});
      chips.append(chip);
    }
    body.append(chips);
    return body;
  }

  let terminalLaunch = {agent: '', state: '', text: ''};
  let terminalAnimation = null;
  const terminalEvent = (agent, action, extra = {}) => window.emitTelemetryEvent?.('onboarding_action', {
    step: 'first_cloud_session', action, agent: window.telemetryAgentId?.(agent) || agent, ...extra,
  });
  function openTerminal(agent) {
    if (['typing', 'opening', 'opened'].includes(terminalLaunch.state)) return;
    terminalEvent(agent.id, 'submit');
    terminalLaunch = {agent: agent.id, state: 'typing', text: ''};
    render();
    const command = commandOf(agent.id);
    const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    let index = 0;
    const advance = () => {
      if (!authorized || !activeTakeoverAgents.has(agent.id)) {
        clearTimeout(terminalAnimation); terminalLaunch = {agent:'', state:'', text:''}; render(); return;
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
      terminalAnimation = setTimeout(() => send('get-started-terminal:' + agent.id), reduced ? 0 : 180);
    };
    advance();
  }
  window.renderGetStartedTerminal = value => {
    if (!value || value.agent !== terminalLaunch.agent) return;
    terminalLaunch.state = ['opened', 'denied'].includes(value.status) ? value.status : 'failed';
    if (terminalLaunch.state !== 'opened') terminalEvent(value.agent, 'failed', {error: value.status === 'denied' ? 'refused' : 'unavailable'});
    render();
  };

  function stepTerminal(active) {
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
      enableResult = null;
      clearTimeout(terminalAnimation);
      terminalLaunch = {agent:'', state:'', text:''};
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
    const preparationFailed = ['failed', 'offline', 'disabled', 'credentials_required', 'unreachable'].includes(stage);
    const ready = !preparationFailed && !['allocating', 'starting'].includes(stage)
      && sessionServiceReady;
    const activeNow = activeAgents();
    // Only an agent that is still selected keeps step 2: removing it is the
    // user's choice, not a refresh.
    const stillSelected = lastActive.filter(a => takeoverAgents.has(a.id) && candidates().some(c => c.id === a.id));
    const running = held('running', ready && activeNow.length > 0, ready && stillSelected.length > 0);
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
    const pendingAgent = candidates().find(agent => agent.id === enableResult?.agent && enableResult.status !== 'configured')
      || candidates().find(agent => takeoverAgents.has(agent.id) && !activeTakeoverAgents.has(agent.id));
    const waiting = !ready ? 'cloud' : running ? ''
      : !candidates().length && discovery !== 'loaded' ? 'agents'
      : !selectionKnown ? 'selection' : pendingAgent ? 'configuration' : '';
    pendingShown = pendingAgent || null;
    const routeStatus = pendingAgent && (enableResult?.agent === pendingAgent.id && enableResult.status !== 'configured'
      ? enableResult.status : routeResults.get(pendingAgent.id)?.status);
    const failed = waiting === 'agents' ? discovery === 'failed'
      : waiting === 'configuration' ? (routeStatus && !['pending', 'configured', 'configuring'].includes(routeStatus) ? routeStatus : false)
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
    const key = JSON.stringify({
      terminalLaunch: [terminalLaunch.agent, terminalLaunch.state], ready, doneCount, waiting, failed, waitExpired, stage: waiting === 'cloud' ? stage : '', finishing: !!finishing, checking: checking && !coverage, fixing, coverage: coverageShown,
      active: active.map(a => a.id),
      changing: takeoverChanging, known: selectionKnown, noModels: !!window.cloudModelsMissing?.(), choosing: choosingModel,
      offered: failed && typeof gatewayModels !== 'undefined' ? gatewayModels.slice(0, 40) : [],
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
    const step2Row = step(2, "[[i18n:ui.gs_run_on_cloud]]", running, ready && !running, ready && !running ? stepAgents(waiting, failed) : null);
    if (ready && !running) {
      const step2Title = step2Row.querySelector('.gs-title');
      if (step2Title) {
        step2Title.style.cursor = 'pointer';
        step2Title.onclick = () => openPreferredAgent();
      }
    }
    steps.append(
      step(1, "[[i18n:ui.gs_cloud_ready]]", ready, !ready, prep),
      step2Row,
      step(3, active[0] ? translate("[[i18n:ui.gs_start_agent_from_terminal]]").replace('{agent}', active[0].name.split(' / ')[0].replace(/ CLI$/, '')) : "[[i18n:ui.gs_start_from_terminal]]", started, running && !started, stepTerminal(active)),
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
  const modelSaving = window.renderModelSaving;
  if (typeof modelSaving === 'function') {
    window.renderModelSaving = busy => {
      const out = modelSaving(busy);
      // model.set answered: its route result, not the earlier failure, decides.
      if (!busy && choosingModel) { choosingModel = ''; if (enableResult?.status === 'pending') enableResult = null; render(); }
      return out;
    };
  }
  const preparation = window.renderPreparation;
  if (typeof preparation === 'function') {
    window.renderPreparation = state => {
      const out = preparation(state);
      sessionServiceReady = state?.session_service_ready === 'true' || state?.session_service_ready === true;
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
      lastActive = []; enableResult = null; autoExpandedStep2 = false; reportedSteps.clear();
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
})();
