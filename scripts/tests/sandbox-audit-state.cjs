const fs = require('node:fs'), vm = require('node:vm'), assert = require('node:assert/strict');
const source = fs.readFileSync('native/macos/UI/sandbox-audit.js', 'utf8');

function makeNode(tag = 'div', dataset = {}) {
  return {
    tag,
    dataset: { ...dataset },
    disabled: false,
    hidden: false,
    tabIndex: 0,
    className: '',
    textContent: '',
    title: '',
    innerHTML: '',
    children: [],
    attrs: {},
    classList: {
      classes: new Set(),
      toggle(name, force) {
        if (force === undefined) {
          if (this.classes.has(name)) this.classes.delete(name);
          else this.classes.add(name);
        } else if (force) this.classes.add(name);
        else this.classes.delete(name);
      },
      contains(name) { return this.classes.has(name); },
      add(name) { this.classes.add(name); }
    },
    append(...nodes) { this.children.push(...nodes); },
    replaceChildren(...nodes) { this.children = [...nodes]; },
    setAttribute(k, v) { this.attrs[k] = v; },
    getAttribute(k) { return this.attrs[k] ?? null; },
    removeAttribute(k) { delete this.attrs[k]; },
    querySelector() { return makeNode('span'); },
    focus() {}
  };
}

const modeSelect = makeNode('select');
modeSelect.value = 'auto';

const filterSelect = makeNode('select');
filterSelect.value = 'all';
filterSelect.options = ['all', 'blocked', 'approved'].map(value => ({ value, dataset: {} }));
const auditHead = makeNode('div');
auditHead.classList.add('is-empty');

const nodes = {
  '#permission-mode': modeSelect,
  '#audit-head': auditHead,
  '#audit-filter': filterSelect,
  '#audit-list': makeNode('div')
};

const sent = [];
const tabs = [];

let pendingTimer = null;
const context = vm.createContext({
  window: {},
  Date,
  setTimeout: fn => { pendingTimer = fn; return 1; },
  clearTimeout: () => { pendingTimer = null; },
  document: {
    querySelector: sel => nodes[sel] || null,
    querySelectorAll: () => [],
    createElement: tag => makeNode(tag)
  },
  translate: s => s.replace(/^\[\[i18n:ui\.([a-z0-9_]+)\]\]$/, '$1'),
  send: msg => sent.push(msg),
  tab: name => tabs.push(name)
});

vm.runInContext(source, context);

// 1. Render initial preferences with Approve for me and a 7-day summary.
context.window.renderSandboxPreferences({
  permission_mode: 'auto',
  audit_summary: { total_7d: 6, today_count: 2, blocked_7d: 1, retention_days: 7 }
});
assert.equal(modeSelect.value, 'auto');
assert.deepEqual(filterSelect.options.map(option => option.dataset.account), ['6', '1', '5']);
assert.equal(auditHead.classList.contains('is-empty'), false, 'filter appears once there is activity');

// 2. Switching to Full access sends one explicit permission choice.
modeSelect.value = 'full';
modeSelect.onchange();
assert.equal(sent.pop(), 'settings:{"permission_mode":"full"}');

// 3. Switching back to Approve for me.
modeSelect.value = 'auto';
modeSelect.onchange();
assert.equal(sent.pop(), 'settings:{"permission_mode":"auto"}');

// 4. Opening the notification center loads 7-day audit entries, expands detail, filters, and clears.
context.window.onNotificationsShown();
assert.equal(sent.pop(), 'audit-list:{"filter":"all","limit":100}');
context.window.openSecurityAuditView();
assert.equal(tabs.pop(), 'notifications');

context.window.renderAuditLog({
  summary: { total_7d: 2, today_count: 2, blocked_7d: 1, retention_days: 7 },
  entries: [
    {
      id: 'e1',
      timestamp_ms: Date.now() - 15000,
      kind: 'exec',
      command: 'cat ~/.ssh/id_ed25519',
      workdir: '/Users/alice/work/synced-repo',
      sandbox_mode: 'workspace',
      network_allowed: false,
      decision: 'sandbox_blocked',
      blocked: true,
      exit_code: 1,
      duration_ms: 8,
      detail: 'sandbox-exec: Operation not permitted'
    },
    {
      id: 'e2',
      timestamp_ms: Date.now() - 30000,
      kind: 'exec',
      command: 'OPENAI_API_KEY=[REDACTED] go test -race -count=1 ./internal/sandbox ./internal/audit',
      workdir: '/Users/alice/work/synced-repo',
      sandbox_mode: 'workspace',
      network_allowed: false,
      decision: 'auto_sandbox',
      blocked: false,
      exit_code: 0,
      duration_ms: 120
    }
  ]
});
assert.equal(nodes['#audit-list'].children.length, 3, 'two entries plus the Clear activity row');
const clearRow = nodes['#audit-list'].children[2];
assert.equal(clearRow.className, 'audit-clear-row');

// Short blocked entry explains itself inline without raw sandbox-exec stderr dump
const blockedMeta = nodes['#audit-list'].children[0].children[0].children[1].children[1].children[0].textContent;
assert.ok(!blockedMeta.includes('sandbox-exec') && !blockedMeta.includes('ms'), 'no raw implementation details exposed');

// Long command row expands full redacted command cleanly without exit code or stderr dump
nodes['#audit-list'].children[1].children[0].onclick();
const expandedCommand = nodes['#audit-list'].children[1].children[0].children[1].children[0].children[0];
assert.equal(nodes['#audit-list'].children[1].children.length, 1, 'expansion stays in the row without a detail panel');
assert.ok(expandedCommand.className.includes('is-expanded'), 'clicking long command row wraps the full command in place');
assert.ok(expandedCommand.textContent.includes('••••'), 'redacted token uses clean mask');

// Filter to blocked
filterSelect.value = 'blocked';
filterSelect.onchange();
assert.equal(sent.pop(), 'audit-list:{"filter":"blocked","limit":100}');

// Clear log
clearRow.onclick();
assert.equal(sent.pop(), 'audit-clear');

// Empty activity is a single quiet row with no Clear action, and the filter hides on the unfiltered view.
context.window.renderAuditLog({ summary: { total_7d: 0, blocked_7d: 0, retention_days: 7 }, entries: [] });
assert.equal(nodes['#audit-list'].children.length, 1);
assert.equal(nodes['#audit-list'].children[0].className, 'audit-empty-row');
assert.equal(nodes['#audit-list'].children[0].textContent, 'activity_empty_blocked', 'blocked filter keeps its own empty copy');
filterSelect.value = 'all';
filterSelect.onchange();
context.window.renderAuditLog({ summary: { total_7d: 0, blocked_7d: 0, retention_days: 7 }, entries: [] });
assert.equal(nodes['#audit-list'].children[0].textContent, 'activity_empty');
assert.equal(auditHead.classList.contains('is-empty'), true);

console.log('PASS permission select, custom/synced writable roots, and 7-day security audit timeline');

// Legacy state remains visible, while new selections use the three permission presets.
context.window.renderSandboxPreferences({ sandbox_mode: 'read-only' });
assert.equal(modeSelect.value, 'ask');
modeSelect.value = 'auto';
modeSelect.onchange();
assert.equal(sent.pop(), 'settings:{"permission_mode":"auto"}');

// Escalation reasons are visible, and an auto-review refusal can be allowed in place.
context.window.renderAuditLog({
  summary: { total_7d: 2, today_count: 2, blocked_7d: 1, retention_days: 7 },
  entries: [
    { id: 'd1', timestamp_ms: Date.now(), kind: 'exec', command: 'git push --force', reason: 'publish the rebased release branch', decision: 'auto_review_denied', blocked: true, grant: 'g1' },
    { id: 'a1', timestamp_ms: Date.now(), kind: 'exec', command: 'npm install', reason: 'install dependencies', decision: 'auto_review_approved', blocked: false, grant: '' }
  ]
});
const deniedRow = nodes['#audit-list'].children[0];
const deniedBody = deniedRow.children[0].children[1];
assert.equal(deniedBody.children[1].className, 'audit-entry-reason');
assert.equal(deniedBody.children[1].children[0].textContent, 'audit_agent_reason');
assert.equal(deniedBody.children[1].children[1].textContent, 'publish the rebased release branch');
assert.equal(deniedRow.children.length, 2, 'refused row has an action slot');
const allowButton = deniedRow.children[1].children[0];
assert.equal(allowButton.className, 'audit-allow');
assert.equal(allowButton.textContent, 'audit_allow');
assert.equal(nodes['#audit-list'].children[1].children.length, 1, 'approved row has no Allow control');
allowButton.onclick();
assert.equal(sent.pop(), 'audit-allow:{"id":"d1","filter":"all"}');
const allowedRow = nodes['#audit-list'].children[0];
assert.equal(allowedRow.children[1].children[0].className, 'audit-allowed', 'switch flips to Allowed immediately');
assert.ok(!allowedRow.className.includes('is-blocked'), 'allowed row is no longer styled as blocked');
assert.ok(!allowedRow.children[0].children[0].className.includes('is-blocked'), 'allowed row icon is no longer blocked');
assert.ok(allowedRow.children[0].children[1].children[2].children[0].textContent.startsWith('audit_decision_user_allowed'), 'allowed row label updates from Denied by auto-review to Allowed by you');
context.window.renderAuditLog({ summary: { total_7d: 1, blocked_7d: 0, retention_days: 7 }, entries: [{ id: 'u1', kind: 'exec', command: 'git push --force', decision: 'user_allowed', blocked: false }] });
assert.ok(nodes['#audit-list'].children[0].children[0].children[1].children[1].children[0].textContent.startsWith('audit_decision_user_allowed'));
console.log('PASS escalation reasons and Allow after auto-review refusal');

// Grouped consecutive repeats show count + time range and expand to list individual times.
const day1Start = new Date(2026, 11, 8, 6, 17, 4).getTime();
const day1Mid = new Date(2026, 11, 8, 7, 22, 18).getTime();
const day1End = new Date(2026, 11, 8, 9, 3, 42).getTime();
const multiStart = new Date(2026, 11, 7, 23, 50, 10).getTime();
const multiEnd = new Date(2026, 11, 8, 0, 15, 22).getTime();
context.window.renderAuditLog({
  summary: { total_7d: 25, today_count: 0, blocked_7d: 0, retention_days: 7 },
  entries: [
    {
      id: 'g1',
      timestamp_ms: day1End,
      first_timestamp_ms: day1Start,
      timestamps_ms: [day1End, day1Mid, day1Start],
      count: 20,
      kind: 'exec',
      command: 'ChatGPT desktop tool node_repl',
      sandbox_mode: 'full',
      decision: 'chatgpt_cloud',
      blocked: false
    },
    {
      id: 'g2',
      timestamp_ms: multiEnd,
      first_timestamp_ms: multiStart,
      timestamps_ms: [multiEnd, multiStart],
      count: 2,
      kind: 'exec',
      command: 'git status',
      sandbox_mode: 'workspace',
      decision: 'auto_sandbox',
      blocked: false
    }
  ]
});
const groupedRow = nodes['#audit-list'].children[0];
const groupedHead = groupedRow.children[0];
assert.equal(groupedHead.tag, 'button', 'grouped row is expandable even when command is short');
assert.equal(groupedHead.getAttribute('aria-expanded'), 'false');
const groupedTop = groupedHead.children[1].children[0];
const timing = groupedTop.children[1];
assert.equal(timing.className, 'audit-entry-timing');
assert.equal(timing.children[0].textContent, '\u00d720');
assert.equal(timing.children[1].textContent, '\u00b7');
assert.equal(timing.children[2].textContent, '12-08 06:17\u201309:03');

// Multi-day range shows both dates.
const multiTiming = nodes['#audit-list'].children[1].children[0].children[1].children[0].children[1];
assert.equal(multiTiming.children[0].textContent, '\u00d72');
assert.equal(multiTiming.children[2].textContent, '12-07 23:50\u201312-08 00:15');

// Clicking the grouped row expands individual occurrence timestamps plus overflow count.
groupedHead.onclick();
const openedRow = nodes['#audit-list'].children[0];
assert.equal(openedRow.children[0].getAttribute('aria-expanded'), 'true');
const openedBody = openedRow.children[0].children[1];
const details = openedBody.children[2];
assert.equal(details.className, 'audit-occurrences');
assert.deepEqual(details.children[0].children.map(n => n.textContent), ['09:03:42', '07:22:18', '06:17:04']);
assert.equal(details.children[1].className, 'audit-occurrences-more');
assert.ok(details.children[1].textContent.includes('17') || details.children[1].textContent === 'audit_group_more');

// Clicking again collapses it.
openedRow.children[0].onclick();
assert.equal(nodes['#audit-list'].children[0].children[0].children[1].children.length, 2);
console.log('PASS grouped audit rows time range and expandable occurrences');
