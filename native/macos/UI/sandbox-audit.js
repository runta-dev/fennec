// Local macOS Seatbelt sandbox controls and 7-day rolling security audit view.
(() => {
  const modeSelect = document.querySelector('#permission-mode');
  const auditHead = document.querySelector('#audit-head');
  const filterSelect = document.querySelector('#audit-filter');
  const auditListEl = document.querySelector('#audit-list');

  const t = token => (typeof translate === 'function' ? translate(token) : token);

  let sandboxState = {
    mode: 'auto',
    summary: { total_7d: 0, today_count: 0, blocked_7d: 0, retention_days: 7 }
  };
  let auditFilter = 'all';
  let auditEntries = [];
  const expandedIds = new Set();

  function normalizeMode(raw) {
    if (raw === 'ask' || raw === 'ask-for-approval' || raw === 'read-only') return 'ask';
    if (raw === 'full' || raw === 'full-access' || raw === 'danger-full-access') return 'full';
    return 'auto';
  }

  function compactHomePath(p) {
    const value = String(p || '');
    const match = value.match(/^\/Users\/[^/]+(\/.*)?$/);
    if (match) return '~' + (match[1] || '');
    return value;
  }

  function pad2(n) {
    return String(n).padStart(2, '0');
  }

  function sameLocalDay(aMs, bMs) {
    const a = new Date(aMs);
    const b = new Date(bMs);
    return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
  }

  function formatClock(ms, withSeconds = false) {
    const d = new Date(ms);
    const base = pad2(d.getHours()) + ':' + pad2(d.getMinutes());
    return withSeconds ? base + ':' + pad2(d.getSeconds()) : base;
  }

  function formatDateClock(ms, withSeconds = false) {
    const d = new Date(ms);
    return pad2(d.getMonth() + 1) + '-' + pad2(d.getDate()) + ' ' + formatClock(ms, withSeconds);
  }

  function formatTimestamp(ms) {
    const ts = Number(ms || 0);
    if (!ts) return '';
    const now = Date.now();
    const diffSec = Math.max(0, Math.floor((now - ts) / 1000));
    if (diffSec < 60) return diffSec <= 5 ? 'now' : diffSec + 's';
    if (diffSec < 3600) return Math.floor(diffSec / 60) + 'm';
    if (diffSec < 86400) return Math.floor(diffSec / 3600) + 'h';
    return formatDateClock(ts);
  }

  function formatEntryTime(entry, repeats) {
    const lastMs = Number(entry.timestamp_ms || 0);
    if (!lastMs) return '';
    const firstMs = Number(entry.first_timestamp_ms || 0);
    if (repeats <= 1 || !firstMs || firstMs >= lastMs) {
      return formatTimestamp(lastMs);
    }
    const now = Date.now();
    if (sameLocalDay(firstMs, lastMs)) {
      const startClock = formatClock(firstMs);
      const endClock = formatClock(lastMs);
      if (startClock === endClock) return formatTimestamp(lastMs);
      if (sameLocalDay(lastMs, now)) return startClock + '\u2013' + endClock;
      const d = new Date(lastMs);
      return pad2(d.getMonth() + 1) + '-' + pad2(d.getDate()) + ' ' + startClock + '\u2013' + endClock;
    }
    return formatDateClock(firstMs) + '\u2013' + formatDateClock(lastMs);
  }

  function occurrenceTimestamps(entry) {
    if (Array.isArray(entry.timestamps_ms) && entry.timestamps_ms.length > 0) {
      return entry.timestamps_ms.map(v => Number(v || 0)).filter(Boolean);
    }
    const lastMs = Number(entry.timestamp_ms || 0);
    const firstMs = Number(entry.first_timestamp_ms || 0);
    if (lastMs && firstMs && firstMs !== lastMs) return [lastMs, firstMs];
    return lastMs ? [lastMs] : [];
  }

  function cleanCommandDisplay(entry) {
    if (entry.kind === 'sftp') {
      return { text: t('[[i18n:ui.audit_kind_files]]'), code: false };
    }
    if (entry.kind === 'tcp_forward') {
      const raw = String(entry.command || '');
      const hostPort = raw.replace(/^(?:tcp-forward|TCP forwarding to)\s+/i, '').trim();
      const label = t('[[i18n:ui.audit_kind_port]]');
      return { text: hostPort ? label + ' ' + hostPort : label, code: false };
    }
    const rawCmd = String(entry.command || '').replace(/\[REDACTED\]/g, '••••').trim();
    return { text: rawCmd, code: true };
  }

  function inferBlockReason(entry) {
    if (['user_denied', 'auto_review_denied', 'auto_review_timeout', 'policy_forbidden'].includes(entry.decision)) return '';
    const hay = (String(entry.command || '') + ' ' + String(entry.detail || '')).toLowerCase();
    if (/(\.ssh|\.gnupg|\.aws|\.azure|\.kube|keychains|gcloud|\.config\/fennec|\.config\/gh)/.test(hay)) {
      return t('[[i18n:ui.audit_reason_credentials]]');
    }
    if (/\.git\/(hooks|config)/.test(hay)) {
      return t('[[i18n:ui.audit_reason_git]]');
    }
    if (/(network-outbound|network is down|no route to host|curl |wget |nc )/.test(hay) && !entry.network_allowed) {
      return t('[[i18n:ui.audit_reason_network]]');
    }
    return t('[[i18n:ui.audit_reason_outside_workspace]]');
  }

  const GRANTABLE = new Set(['auto_review_denied', 'auto_review_timeout']);

  function decisionLabel(entry) {
    if (entry.allowed && entry.grant && GRANTABLE.has(entry.decision)) {
      return t('[[i18n:ui.audit_decision_user_allowed]]');
    }
    switch (entry.decision) {
      case 'sandbox_blocked':
        return t('[[i18n:ui.audit_decision_seatbelt_blocked]]');
      case 'user_denied':
        return t('[[i18n:ui.audit_decision_user_denied]]');
      case 'chatgpt_cloud':
        return t('[[i18n:ui.audit_decision_chatgpt_cloud]]');
      case 'user_allowed':
        return t('[[i18n:ui.audit_decision_user_allowed]]');
      case 'user_approved':
      case 'previously_approved':
        return t('[[i18n:ui.audit_decision_user_approved]]');
      case 'auto_review_approved':
        return t('[[i18n:ui.audit_decision_auto_review_approved]]');
      case 'auto_review_denied':
        return t('[[i18n:ui.audit_decision_auto_review_denied]]');
      case 'auto_review_timeout':
        return t('[[i18n:ui.audit_decision_auto_review_timeout]]');
      case 'policy_forbidden':
        return t('[[i18n:ui.audit_decision_policy_forbidden]]');
      default:
        return t('[[i18n:ui.audit_decision_auto_sandbox]]');
    }
  }

  function modeLabel(mode) {
    const m = normalizeMode(mode);
    if (m === 'full') return t('[[i18n:ui.sandbox_mode_full]]');
    if (m === 'ask') return t('[[i18n:ui.sandbox_mode_ask]]');
    return t('[[i18n:ui.sandbox_mode_auto]]');
  }

  // The header bell shows a dot when activity is newer than what the user last saw
  // in the notification center. A first launch counts everything as seen.
  const SEEN_KEY = 'activity_seen_ms';
  const bellDot = document.querySelector('#notification-dot');
  const notificationsOpen = () => !document.querySelector('section#notifications')?.hidden;
  function readSeen() {
    try { const raw = localStorage.getItem(SEEN_KEY); return raw === null ? null : Number(raw) || 0; } catch (_) { return 0; }
  }
  function writeSeen(ms) {
    try { localStorage.setItem(SEEN_KEY, String(ms)); } catch (_) {}
  }
  function drawNotificationDot() {
    const latest = Number(sandboxState.summary?.latest_ms || 0);
    let seen = readSeen();
    if (seen === null || notificationsOpen()) { writeSeen(latest); seen = latest; }
    if (bellDot) bellDot.hidden = !(latest > seen);
  }

  function drawSandboxSettings() {
    const mode = sandboxState.mode;
    if (modeSelect) modeSelect.value = mode;
    window.syncPermissionTrigger?.();
    drawSummaryBadge();
  }

  function drawSummaryBadge() {
    // Counts appear as quiet metadata inside the filter menu.
    const total = Number(sandboxState.summary?.total_7d || 0);
    const blocked = Number(sandboxState.summary?.blocked_7d || 0);
    const counts = { all: total, blocked, approved: Math.max(0, total - blocked) };
    for (const option of filterSelect?.options || []) option.dataset.account = String(counts[option.value] ?? '');
    // The filter only appears once there is something to filter; visibility keeps the header height fixed.
    auditHead?.classList.toggle('is-empty', total === 0 && auditFilter === 'all');
  }

  function drawAuditView() {
    if (filterSelect && filterSelect.value !== auditFilter) filterSelect.value = auditFilter;
    drawSummaryBadge();
    if (!auditListEl) return;
    if (!Array.isArray(auditEntries) || auditEntries.length === 0) {
      const empty = document.createElement('div');
      empty.className = 'audit-empty-row';
      empty.textContent = auditFilter === 'blocked'
        ? t('[[i18n:ui.activity_empty_blocked]]')
        : auditFilter === 'approved' ? t('[[i18n:ui.activity_empty_allowed]]') : t('[[i18n:ui.activity_empty]]');
      auditListEl.replaceChildren(empty);
      return;
    }

    const rows = auditEntries.map(entry => {
      const id = String(entry.id || entry.timestamp_ms || '');
      const overruled = Boolean(entry.allowed && entry.grant && GRANTABLE.has(entry.decision));
      const blocked = !overruled && Boolean(entry.blocked || entry.decision === 'sandbox_blocked' || entry.decision === 'user_denied');
      const titleInfo = cleanCommandDisplay(entry);
      const reasonText = String(entry.reason || '').replace(/\[REDACTED\]/g, '••••').trim();
      const repeats = Number(entry.count || 1);
      const hasGroup = repeats > 1;
      const canExpand = hasGroup || (titleInfo.code && titleInfo.text.length > 44) || reasonText.length > 56;
      const isExpanded = canExpand && expandedIds.has(id);

      const item = document.createElement('div');
      item.className = 'audit-entry' + (blocked ? ' is-blocked' : '') + (isExpanded ? ' is-open' : '');

      const head = document.createElement(canExpand ? 'button' : 'div');
      if (canExpand) {
        head.type = 'button';
        head.setAttribute('aria-expanded', String(isExpanded));
      }
      head.className = 'audit-entry-head' + (canExpand ? ' is-expandable' : '');

      const statusIcon = document.createElement('span');
      statusIcon.className = 'audit-status-icon' + (blocked ? ' is-blocked' : '');
      statusIcon.setAttribute('aria-hidden', 'true');
      statusIcon.innerHTML = blocked
        ? '<svg viewBox="0 0 16 16"><path d="M8 1.8 13.4 4v3.9c0 3.4-5.4 6.3-5.4 6.3S2.6 11.3 2.6 7.9V4Z"/><path d="m6.1 6.1 3.8 3.8M9.9 6.1 6.1 9.9"/></svg>'
        : '<svg viewBox="0 0 16 16"><circle cx="8" cy="8" r="5.6"/><path d="m5.6 8.1 1.7 1.7 3.3-3.4"/></svg>';

      const body = document.createElement('div');
      body.className = 'audit-entry-body';

      const top = document.createElement('div');
      top.className = 'audit-entry-top';
      const cmd = document.createElement(titleInfo.code ? 'code' : 'span');
      cmd.className = (titleInfo.code ? 'audit-command' : 'audit-action-title') + (isExpanded ? ' is-expanded' : '');
      cmd.textContent = titleInfo.text;
      const timeEl = document.createElement('span');
      timeEl.className = 'audit-time';
      timeEl.textContent = formatEntryTime(entry, repeats);
      top.append(cmd);
      // Adjacent identical events arrive grouped from the store; show count and time range.
      if (hasGroup) {
        const timing = document.createElement('span');
        timing.className = 'audit-entry-timing';
        const countEl = document.createElement('span');
        countEl.className = 'audit-repeat';
        countEl.textContent = '\u00d7' + repeats;
        timing.append(countEl);
        if (timeEl.textContent) {
          const sep = document.createElement('span');
          sep.className = 'audit-time-sep';
          sep.setAttribute('aria-hidden', 'true');
          sep.textContent = '\u00b7';
          timing.append(sep, timeEl);
        }
        const chevron = document.createElement('span');
        chevron.className = 'audit-chevron' + (isExpanded ? ' is-open' : '');
        chevron.setAttribute('aria-hidden', 'true');
        chevron.innerHTML = '<svg viewBox="0 0 14 14"><path d="M5.2 3.6 8.8 7 5.2 10.4"/></svg>';
        timing.append(chevron);
        top.append(timing);
      } else {
        top.append(timeEl);
      }

      const meta = document.createElement('div');
      meta.className = 'audit-entry-meta';
      const summaryText = document.createElement('span');
      summaryText.className = 'audit-meta-text';
      const parts = [decisionLabel(entry)];
      if (blocked) {
        const reason = inferBlockReason(entry);
        if (reason) parts.push(reason);
      }
      if (entry.workdir) {
        parts.push(compactHomePath(entry.workdir));
      } else if (!blocked) {
        parts.push(modeLabel(entry.sandbox_mode));
      }
      summaryText.textContent = parts.join(' · ');
      meta.append(summaryText);

      body.append(top);
      // The agent's escalation reason, so the user sees why it asked.
      if (reasonText) {
        const reasonRow = document.createElement('div');
        reasonRow.className = 'audit-entry-reason' + (isExpanded ? ' is-expanded' : '');
        const label = document.createElement('span');
        label.className = 'audit-reason-label';
        label.textContent = t('[[i18n:ui.audit_agent_reason]]');
        const text = document.createElement('span');
        text.className = 'audit-reason-text';
        text.textContent = reasonText;
        reasonRow.append(label, text);
        body.append(reasonRow);
      }
      body.append(meta);
      if (isExpanded && hasGroup) {
        const times = occurrenceTimestamps(entry);
        if (times.length > 0) {
          const spanDays = times.some(ts => !sameLocalDay(ts, times[0]));
          const details = document.createElement('div');
          details.className = 'audit-occurrences';
          const list = document.createElement('div');
          list.className = 'audit-occurrence-list' + (spanDays ? ' is-multiday' : '');
          for (const ts of times) {
            const stamp = document.createElement('span');
            stamp.className = 'audit-occurrence-time';
            stamp.textContent = spanDays ? formatDateClock(ts, true) : formatClock(ts, true);
            list.append(stamp);
          }
          details.append(list);
          const extra = repeats - times.length;
          if (extra > 0) {
            const more = document.createElement('div');
            more.className = 'audit-occurrences-more';
            more.textContent = t('[[i18n:ui.audit_group_more]]').replace('{count}', String(extra));
            details.append(more);
          }
          body.append(details);
        }
      }
      head.append(statusIcon, body);
      if (canExpand) {
        head.onclick = () => {
          if (expandedIds.has(id)) expandedIds.delete(id);
          else expandedIds.add(id);
          drawAuditView();
        };
      }
      item.append(head);

      // Like a denied switch in macOS Privacy settings: the user can overrule an
      // auto-review refusal, and the same command then runs without review.
      if (entry.grant && GRANTABLE.has(entry.decision)) {
        const slot = document.createElement('div');
        slot.className = 'audit-entry-action';
        if (entry.allowed) {
          const done = document.createElement('span');
          done.className = 'audit-allowed';
          done.textContent = t('[[i18n:ui.audit_allowed]]');
          slot.append(done);
        } else {
          const allow = document.createElement('button');
          allow.type = 'button';
          allow.className = 'audit-allow';
          allow.textContent = t('[[i18n:ui.audit_allow]]');
          allow.title = t('[[i18n:ui.audit_allow_hint]]');
          allow.onclick = () => allowEntry(entry);
          slot.append(allow);
        }
        item.append(slot);
      }

      // Expanded rows show the full command in place, wrapped in the title column.
      return item;
    });
    const clear = document.createElement('button');
    clear.type = 'button';
    clear.id = 'audit-clear';
    clear.className = 'audit-clear-row';
    clear.textContent = t('[[i18n:ui.activity_clear]]');
    clear.onclick = () => {
      expandedIds.clear();
      send('audit-clear');
    };
    auditListEl.replaceChildren(...rows, clear);
  }

  function allowEntry(entry) {
    // Optimistic; the daemon's reply (or a reload on failure) replaces the list.
    auditEntries = auditEntries.map(e => (e.grant && e.grant === entry.grant ? { ...e, allowed: true } : e));
    drawAuditView();
    send('audit-allow:' + JSON.stringify({ id: String(entry.id || ''), filter: auditFilter }));
  }

  function selectMode(nextMode) {
    const normalized = normalizeMode(nextMode);
    if (sandboxState.mode === normalized) return;
    sandboxState = { ...sandboxState, mode: normalized };
    drawSandboxSettings();
    send('settings:' + JSON.stringify({ permission_mode: normalized }));
  }

  function requestAuditLog() {
    send('audit-list:' + JSON.stringify({ filter: auditFilter, limit: 100 }));
  }

  if (modeSelect) {
    modeSelect.onchange = () => selectMode(modeSelect.value);
  }

  if (filterSelect) {
    filterSelect.onchange = () => {
      const next = filterSelect.value || 'all';
      if (auditFilter === next) return;
      auditFilter = next;
      drawAuditView();
      requestAuditLog();
    };
  }

  window.renderSandboxPreferences = prefs => {
    if (!prefs || typeof prefs !== 'object') return;
    sandboxState = {
      mode: prefs.permission_mode !== undefined
        ? normalizeMode(prefs.permission_mode)
        : prefs.sandbox_mode !== undefined ? normalizeMode(prefs.sandbox_mode) : sandboxState.mode,
      summary: prefs.audit_summary && typeof prefs.audit_summary === 'object' ? prefs.audit_summary : sandboxState.summary
    };
    drawSandboxSettings();
    drawNotificationDot();
  };

  window.renderAuditLog = payload => {
    if (!payload || typeof payload !== 'object') return;
    if (payload.summary && typeof payload.summary === 'object') {
      sandboxState = { ...sandboxState, summary: payload.summary };
      drawSummaryBadge();
      drawNotificationDot();
    }
    auditEntries = Array.isArray(payload.entries) ? payload.entries : [];
    drawAuditView();
  };

  window.onNotificationsShown = () => {
    writeSeen(Number(sandboxState.summary?.latest_ms || 0));
    drawNotificationDot();
    requestAuditLog();
  };

  window.openSecurityAuditView = () => {
    if (typeof tab === 'function') tab('notifications');
    else requestAuditLog();
  };

  window.rerenderSandboxAudit = () => {
    drawSandboxSettings();
    drawAuditView();
  };

  drawSandboxSettings();
  drawAuditView();
})();
