import { mkdir, readFile, writeFile, rename, rm, open } from "node:fs/promises";
import { join } from "node:path";

type Row = Record<string, any>;
type Query = (sql: string) => Promise<any>;
const LIMIT = 10000;
const HOUR = 3600000;
const stages = ["signed_in", "cloud_ready", "agent_enabled", "first_cloud_session"];
const literal = (s: string) => "'" + s.replaceAll("'", "''") + "'";
const time = (n: number) => "toDateTime(" + literal(new Date(n).toISOString().slice(0, 19).replace("T", " ")) + ")";
const ms = (s: string) => Date.parse(s.includes("T") ? s : s.replace(" ", "T") + "Z");
const local = (n: number) => new Date(n + 8 * HOUR).toISOString().slice(0, 19).replace("T", " ") + " (UTC+8)";
const kind = (r: Row) => [r.event, r.op, r.step, r.error || r.outcome].join("/");
const failure = "(blob11 NOT IN ('','canceled') OR blob10 IN ('failed','timeout'))";
// FEN-1350: Runta paused this VM at 2026-12-12 11:24:37 (UTC+8),
// resumed it at 11:47:11, and this outage recovered at 11:47:21.
// Only the reviewed outage's SSH wait is expected. Never suppress a whole
// account, version or error kind: unavailable also covers real failures.
const reviewedExpected = "(blob1 = 'relay_reconnect_step' AND blob12 = 'relay_ssh' AND blob11 = 'unavailable' AND blob19 = '210d466d-08db-4c9f-85fc-646847d40905')";


async function rows(query: Query, sql: string): Promise<Row[]> {
  const result = await query(sql + " LIMIT " + LIMIT);
  if (typeof result !== 'object' || result === null || result.success === false || result.errors?.length || !Array.isArray(result.data) || result.data.length >= LIMIT)
    throw Error("Analytics unavailable or query limit reached; checkpoint preserved");
  return result.data;
}

// Discover over retained history, before time/platform/version filters. This is
// the FEN-1290 heuristic, not an authoritative employee/account registry.
async function external(query: Query, dataset: string) {
  const dev = "(blob4 = 'dev' OR blob3 LIKE '%-dev%' OR blob3 LIKE '%fen%')";
  const accounts = await rows(query, `SELECT blob16 AS u FROM ${dataset} WHERE blob16 != '' AND ${dev} GROUP BY u`);
  const ids = accounts.map(r => r.u);
  if (ids.some(u => !/^[0-9a-f-]{36}$/i.test(u))) throw Error("Invalid exclusion identity");
  const installs = ids.length ? await rows(query, `SELECT blob7 AS i FROM ${dataset} WHERE blob16 IN (${ids.map(literal).join(",")}) GROUP BY i`) : [];
  const where = ["NOT " + dev, ...["02a1325c", "ef96cc36", "deadbeef"].map(p => `blob7 NOT LIKE '${p}%'`)];
  if (ids.length) where.push(`blob16 NOT IN (${ids.map(literal).join(",")})`);
  if (installs.length) where.push(`blob7 NOT IN (${installs.map(r => literal(r.i)).join(",")})`);
  const filter = where.join(" AND ");
  if (filter.length > 7000) throw Error("Exclusion list exceeds safe SQL size; checkpoint preserved");
  return { filter, accounts: ids.length, installs: installs.length };
}

async function interval(query: Query, dataset: string, filter: string, from: number, to: number) {
  const where = `FROM ${dataset} WHERE ${filter} AND timestamp >= ${time(from)} AND timestamp < ${time(to)}`;
  const dimensions = "blob1 AS event, blob9 AS op, blob12 AS step, blob10 AS outcome, blob11 AS error, blob5 AS platform, blob3 AS version, blob16 AS account";
  const group = "GROUP BY event, op, step, outcome, error, platform, version, account";
  const errors = await rows(query, `SELECT ${dimensions}, SUM(_sample_interval) AS events, MAX(timestamp) AS last_seen ${where} AND ${failure} AND NOT ${reviewedExpected} ${group}`);
  const reviewed_expected = await rows(query, `SELECT ${dimensions}, SUM(_sample_interval) AS events, MAX(timestamp) AS last_seen ${where} AND ${reviewedExpected} ${group}`);
  const slow = await rows(query, `SELECT ${dimensions}, SUM(_sample_interval) AS events, MAX(double2) AS max_ms ${where} AND double2 >= 10000 AND (blob1 IN ('operation_finished','preparation_step','onboarding_action','relay_reconnect_step','preparation_slow','preparation_usable') OR (blob1 = 'relay_reconnected' AND double5 = 1 AND blob12 NOT IN ('daemon_restart','unclean_restart','rotation'))) AND (blob1 != 'relay_reconnect_step' OR double9 <= 0) ${group}`);
  const active = await rows(query, `SELECT blob16 AS account, SUM(_sample_interval) AS events ${where} GROUP BY account`);
  return { from: local(from), to: local(to), minutes: (to - from) / 60000, active_accounts: active.filter(r => r.account).length, anonymous_events: active.filter(r => !r.account).reduce((n,r) => n + Number(r.events), 0), errors, reviewed_expected, slow };
}

// FEN-1316: one Open in Terminal click makes a random attempt ID, sent as
// run_id (blob19) on the click's submit, the terminal's opened/failed receipt
// and the started, created and exited events of the cloud session it opens.
const QUICK_EXIT = 60000;
async function attempts(query: Query, dataset: string, filter: string, to: number) {
  const found = await rows(query, `SELECT blob19 AS attempt, blob1 AS event, blob16 AS account, blob10 AS action, blob11 AS error, blob15 AS agent, blob9 AS reason, blob5 AS platform, blob3 AS version, MIN(timestamp) AS received, MIN(double8) AS occurred_ms, MAX(double2) AS duration_ms, MAX(double4) AS exit_code, MAX(double3) AS signal FROM ${dataset} WHERE ${filter} AND blob19 != '' AND timestamp >= ${time(to - 24 * HOUR)} AND timestamp < ${time(to)} AND ((blob1 = 'onboarding_action' AND blob12 = 'first_cloud_session') OR blob1 IN ('cloud_session_started','agent_session_created','cloud_session_exited')) GROUP BY attempt, event, account, action, error, agent, reason, platform, version`);
  const result = new Map<string, Row>();
  // Device time orders one attempt's events; receipt time can trail by a batch.
  const at = (r: Row) => Number(r.occurred_ms) > 0 ? Number(r.occurred_ms) : ms(r.received);
  for (const r of found) {
    const a = result.get(r.attempt) || { attempt: r.attempt, account: '', agent: '', submit: null, terminal: null, terminal_at: null, started: null, created: null, exited: null };
    result.set(r.attempt, a);
    if (r.account) a.account ||= r.account;
    if (r.event === 'onboarding_action') {
      // Only the Mac names the click's agent and build.
      a.agent = r.agent || a.agent; a.platform = r.platform; a.version = r.version;
      if (r.action === 'submit') a.submit = at(r);
      if (r.action === 'success') { a.terminal = 'opened'; a.terminal_at = at(r); }
      if (r.action === 'failed') { a.terminal = 'failed/' + (r.error || 'unknown'); a.terminal_at = at(r); }
    }
    if (r.event === 'cloud_session_started') a.started = at(r);
    if (r.event === 'agent_session_created') a.created = at(r);
    if (r.event === 'cloud_session_exited') {
      const duration = Number(r.duration_ms), code = Number(r.exit_code), signal = Number(r.signal);
      a.exited = { at: at(r), reason: r.reason || 'unknown', exit_code: code >= 0 ? code : null, signal: signal >= 0 ? signal : null, duration_ms: duration >= 0 ? duration : null };
      a.exited.quick = duration >= 0 && duration < QUICK_EXIT;
      // A clean exit can be the person leaving; anything else ended the session for them.
      a.exited.abnormal = a.exited.reason !== 'exited' || (a.exited.exit_code !== null && a.exited.exit_code !== 0) || a.exited.signal !== null;
    }
  }
  return [...result.values()].sort((a,b) => (b.submit || b.started || 0) - (a.submit || a.started || 0));
}
const attemptEvidence = (a: Row) => `attempt ${a.attempt.slice(0,8)}: terminal ${a.terminal || 'receipt not observed'}; cloud session ${a.exited ? `exited (${a.exited.reason}, code ${a.exited.exit_code ?? 'none'}, signal ${a.exited.signal ?? 'none'}, ${a.exited.duration_ms ?? 'unknown'} ms)` : a.started || a.created ? 'started, exit not observed' : 'not observed'}`;

const preparationSteps = new Set([
  'cloud_request', 'prepare', 'allocating', 'starting', 'resolve', 'resolve_discover', 'resolve_start', 'resolve_wait_ready', 'resolve_ssh',
  'shell_check', 'installing_session_service', 'installing_magpie', 'starting_magpie', 'migrating_credentials', 'sync_accounts',
  'configuring_routes', 'agents_installed', 'install_node', 'install_agents', 'recover_routes', 'refresh_model_catalog',
  'save_preparation_checkpoint', 'finalize_preparation', 'check_connectivity',
]);

function recoveredPreparation(start: Row, recoveries: Row[]) {
  if (start.action !== 'start' || !preparationSteps.has(start.step) || !start.install || !start.session_id) return false;
  return recoveries.some(end => end.account === start.account && end.install === start.install && end.session_id === start.session_id &&
    (Number(start.last_ms) > 0 && Number(end.last_ms) > 0
      ? Number(end.last_ms) >= Number(start.last_ms)
      : ms(end.last_seen) >= ms(start.last_seen)));
}

async function onboarding(query: Query, dataset: string, filter: string, to: number, stalledMinutes: number) {
  const explicit = (s: string) => `(blob1 = 'onboarding_step' AND blob12 = '${s}')`;
  const session = `(${explicit('first_cloud_session')} OR blob1 = 'cloud_session_started' OR (blob1 = 'agent_session_created' AND blob14 = 'cloud'))`;
  const enabled = `(${explicit('agent_enabled')} OR ${session} OR (blob1 = 'agent_location_snapshot' AND blob12 = 'cloud') OR (blob1 = 'operation_finished' AND blob9 = 'agent_location' AND blob10 = 'ok' AND blob12 = 'cloud') OR blob1 = 'cloud_sessions_active')`;
  const reconnect = "(blob1 = 'operation_finished' AND blob9 = 'reconnect' AND blob10 = 'ok')";
  const ready = `(${explicit('cloud_ready')} OR ${enabled} OR ${reconnect} OR (blob1 = 'operation_finished' AND blob9 IN ('preparation','project_create','project_switch','channel_open','message_send') AND blob10 = 'ok') OR (blob1 = 'owner_reply_persisted' AND blob10 = 'ok'))`;
  const conditions = ["blob16 != ''", ready, enabled, session];
  const fields = conditions.map((c,i) => `MIN(IF(${c}, timestamp, toDateTime('2100-01-01 00:00:00'))) AS ${stages[i]}`);
  const completion = [
    `(blob1 = 'onboarding_action' AND blob12 = 'cloud_ready' AND blob10 = 'success') OR (blob1 = 'operation_finished' AND blob9 = 'preparation' AND blob10 = 'ok')`,
    explicit('agent_enabled'), session,
  ];
  completion.forEach((c,i) => fields.push(`MAX(IF(${c}, timestamp, toDateTime('1970-01-01 00:00:00'))) AS completion${i}`));
  const users = await rows(query, `SELECT blob16 AS account, MAX(timestamp) AS last_seen, ${fields.join(', ')} FROM ${dataset} WHERE ${filter} AND blob16 != '' AND timestamp < ${time(to)} GROUP BY account`);
  const activity = await rows(query, `SELECT blob1 AS event, blob7 AS install, blob8 AS session_id, blob16 AS account, blob12 AS step, blob15 AS agent, blob10 AS action, blob11 AS error, blob5 AS platform, blob3 AS version, MIN(timestamp) AS first_seen, MAX(timestamp) AS last_seen, MAX(double8) AS last_ms, SUM(_sample_interval) AS events, MAX(double2) AS max_ms FROM ${dataset} WHERE ${filter} AND blob16 != '' AND timestamp >= ${time(to - 24 * HOUR)} AND timestamp < ${time(to)} AND (blob1 = 'onboarding_action' OR ${reconnect}) GROUP BY event, install, session_id, account, step, agent, action, error, platform, version`);
  const details = activity.filter(row => row.event === 'onboarding_action');
  const recoveries = activity.filter(row => row.event === 'operation_finished');
  const tries = await attempts(query, dataset, filter, to);
  const latestAttempt = (account: string, agent?: string) => tries.find(a => a.account === account && a.submit && (!agent || a.agent === agent));
  const totals = stages.map(step => ({ step, users: users.filter(r => ms(r[step]) < to).length }));
  const stalled: Row[] = [];
  for (const u of users) {
    const stage = stages.filter(s => ms(u[s]) < to).at(-1)!;
    u.stage = stage;
    u.since = local(ms(u[stage]));
    u.minutes_without_next = stage === stages.at(-1) ? null : Math.floor((to - ms(u[stage])) / 60000);
    // Only recently first-observed users qualify as a new onboarding backlog.
    // Historical stages are still reported, never treated as confirmed failures.
    if (stage !== stages.at(-1) && ms(u.signed_in) >= to - 24 * HOUR && u.minutes_without_next >= stalledMinutes)
      stalled.push({ account: u.account, step: stage, since: u.since, minutes: u.minutes_without_next, platform: details.find(r=>r.account===u.account)?.platform || 'unknown', version: details.find(r=>r.account===u.account)?.version || 'unknown', evidence: 'milestone; next not observed' + (stage === 'agent_enabled' && latestAttempt(u.account) ? '; ' + attemptEvidence(latestAttempt(u.account)!) : '') });
  }
  const groups = new Map<string, Row[]>();
  for (const r of details) {
    const key = (preparationSteps.has(r.step) ? [r.account, r.step, r.install, r.session_id] : [r.account, r.step, r.agent]).join('/');
    groups.set(key, [...(groups.get(key) || []), r]);
  }
  for (const group of groups.values()) {
    const starts = group.filter(r => ['start','submit'].includes(r.action));
    if (!starts.length) continue;
    const start = starts.sort((a,b) => ms(b.last_seen) - ms(a.last_seen))[0];
    const at = ms(start.last_seen);
    // A first_cloud_session success can be the terminal-opened receipt
    // (FEN-1316), which is not completion; the milestone's own success comes
    // with onboarding_step and settles through retained completion below.
    const closed = group.some(r => (r.action === 'success' ? start.step !== 'first_cloud_session' : ['cancel','close','skip'].includes(r.action)) && ms(r.last_seen) >= at);
    const user = users.find(u => u.account === start.account);
    // This is a once-per-account milestone, not a new session attempt. The
    // terminal button can be clicked after cloud-side completion was observed
    // but before the menu bar has rendered a live session (FEN-1315).
    if (start.step === 'first_cloud_session' && user && ms(user.first_cloud_session) < to) continue;
    const phase = start.step === 'first_cloud_session' || start.step.startsWith('session_') ? 2 : ['agent_enable','credential_import'].includes(start.step) ? 1 : 0;
    const agentCompleted = phase === 1 && details.some(r => r.account === start.account && r.agent === start.agent && r.step === 'agent_enabled' && r.action === 'success' && ms(r.last_seen) >= at);
    const progressed = agentCompleted || (user && (ms(user['completion'+phase]) >= at || ms(user.completion2) >= at));
    if (closed || progressed || recoveredPreparation(start, recoveries) || to - at < stalledMinutes * 60000) continue;
    const tried = start.step === 'first_cloud_session' ? latestAttempt(start.account, start.agent) : undefined;
    // The attempt's own session is completion evidence even where account-level
    // rows are missing; without an attempt ID the account-level rule stands.
    if (tried && (tried.started || tried.created || tried.exited)) continue;
    stalled.push({ account: start.account, step: start.step, platform: start.platform, version: start.version, agent: start.agent, since: local(at), minutes: Math.floor((to-at)/60000), evidence: 'latest action; completion not observed' + (tried ? '; ' + attemptEvidence(tried) : '') });
  }
  // A first-session attempt whose cloud session ended within a minute for a
  // reason other than a clean exit is a candidate at once: it did start.
  for (const a of tries) {
    if (!a.account || !a.submit || !a.exited?.quick || !a.exited.abnormal) continue;
    stalled.push({ account: a.account, step: 'first_cloud_session_quick_exit', platform: a.platform || 'unknown', version: a.version || 'unknown', agent: a.agent, since: local(a.exited.at), minutes: Math.floor((to - a.exited.at) / 60000), evidence: attemptEvidence(a) });
  }
  const correlated = tries.map(a => ({ ...a, submit: a.submit && local(a.submit), terminal_at: a.terminal_at && local(a.terminal_at), started: a.started && local(a.started), created: a.created && local(a.created), exited: a.exited && { ...a.exited, at: local(a.exited.at) } }));
  const actions = details.map(({event, install, session_id, last_ms, ...action}) => action);
  return { totals, users, details: actions, stalled, attempts: correlated };
}

// Requests Fennec makes by itself with nobody waiting (FEN-1358: the Mac's
// refresh of the resource card's limits). On a slow network they time out
// without anyone noticing, so they stay in reports but never count toward the
// error volume or as a new error type.
const background = (r: Row) => r.event === 'operation_finished' && r.op === 'background_request';

export function errorsByKind(input: Row[]) {
  const result: Record<string, {events:number; accounts:string[]; samples:Row[]}> = {};
  for (const r of input) {
    // Anonymous errors stay in reports; never claim they are external accounts.
    if (!r.account || background(r)) continue;
    const k = kind(r), value = result[k] ||= { events:0, accounts:[], samples:[] };
    value.events += Number(r.events);
    if (!value.accounts.includes(r.account)) value.accounts.push(r.account);
    if (value.samples.length < 5) value.samples.push({platform:r.platform, version:r.version, account:r.account.slice(0,8), events:Number(r.events)});
  }
  return result;
}

export async function launchWatch(query: Query, dataset: string, env: string, flag: (name:string,fallback?:string)=>string, has:(name:string)=>boolean) {
  const to = Math.floor((Date.now() - 120000) / 1000) * 1000; // allow ingestion to settle
  const threshold = Number(flag('stalled-minutes','15'));
  if (!Number.isFinite(threshold) || threshold < 1) throw Error('Invalid --stalled-minutes');
  if (has('report')) {
    const launch = Date.parse(flag('launch','2026-12-11T00:32:00+08:00'));
    if (!Number.isFinite(launch) || to < launch - HOUR) throw Error('Invalid launch window');
    const scope = await external(query,dataset);
    const baseline = await interval(query,dataset,scope.filter,launch-HOUR,Math.min(launch,to));
    const after = to > launch ? await interval(query,dataset,scope.filter,launch,to) : null;
    const funnel = await onboarding(query,dataset,scope.filter,to,threshold);
    const beforeFunnel = await onboarding(query,dataset,scope.filter,Math.min(launch,to),threshold);
    const cohort = (from:number, until:number) => {
      const members = funnel.users.filter(u => ms(u.signed_in) >= from && ms(u.signed_in) < until);
      return {accounts:members.length, stages:stages.map(step => ({step, users:members.filter(u=>ms(u[step])<until).length})), note:'First retained account observation; not registration. Empty cohort has no conversion rate.'};
    };
    return { environment:env, cutoff:local(to), baseline_cohort:cohort(launch-HOUR,Math.min(launch,to)), launch_cohort:to>launch?cohort(launch,to):null, exclusions:{accounts:scope.accounts,installs:scope.installs,synthetic:3}, baseline, after, before_onboarding:beforeFunnel, onboarding:funnel };
  }
  const directory = process.env.FENNEC_TRIGGER_STATE || flag('state');
  if (!directory) throw Error('launch-watch requires FENNEC_TRIGGER_STATE or --state DIR');
  await mkdir(directory,{recursive:true,mode:0o700});
  const path = join(directory,`launch-watch-${env}.json`), lock = path + '.lock';
  // O_EXCL serializes invocations. Only reap a lock belonging to a dead PID.
  try { const prior = JSON.parse(await readFile(lock,'utf8')); try { process.kill(prior.pid,0); } catch (e:any) { if(e.code==='ESRCH') await rm(lock); } } catch(e:any) { if(e.code !== 'ENOENT') throw e; }
  const handle = await open(lock,'wx',0o600);
  try {
    await handle.writeFile(JSON.stringify({pid:process.pid}));
    let previous: any;
    try { previous = JSON.parse(await readFile(path,'utf8')); } catch(e:any) { if(e.code !== 'ENOENT') throw Error('Invalid state; checkpoint preserved'); }
    if (previous && (previous.schema !== 1 || previous.dataset !== dataset || !Number.isFinite(previous.to) || !previous.known || !previous.stalled || !previous.fired)) throw Error('Incompatible state; checkpoint preserved');
    if (previous && to <= previous.to) return null;
    if (previous && to - previous.to > 30 * 24 * HOUR) throw Error('Checkpoint older than retention-safe window; investigate before reseeding');
    const from = previous?.to || to - HOUR;
    const scope = await external(query,dataset);
    const current = await interval(query,dataset,scope.filter,from,to);
    const funnel = await onboarding(query,dataset,scope.filter,to,threshold);
    const counts = errorsByKind(current.errors);
    const stalled: Record<string,string[]> = {};
    for (const row of funnel.stalled) { const ids = stalled[row.step] ||= []; if(!ids.includes(row.account)) ids.push(row.account); }
    const hour = local(to).slice(0,13);
    const fired: Record<string,number> = Object.fromEntries(Object.entries(previous?.fired || {}).filter(([,at])=>to-Number(at)<48*HOUR)) as any;
    const alerts: Row[] = [];
    const emit = (name:string,fire:string,detail:string) => { const key = `${env}:${name}:${hour}+08`; if(!fired[key]) { alerts.push({fire,detail,key}); fired[key]=to; } };
    if (previous) {
      // Equal-length preceding interval makes the spike rule independent of cadence.
      const reference = await interval(query,dataset,scope.filter,from-(to-from),from);
      const old = errorsByKind(reference.errors);
      const total = Object.values(counts).reduce((n,v)=>n+v.events,0);
      const priorTotal = Object.values(old).reduce((n,v)=>n+v.events,0);
      if(total >= 10 && total >= priorTotal * 2 && total - priorTotal >= 5) {
        const affected = new Set(Object.values(counts).flatMap(v=>v.accounts));
        emit('error:all',`Error volume increased: ${total} events / ${affected.size} accounts`,JSON.stringify({events:total,previous_events:priorTotal,minutes:current.minutes,accounts:affected.size,types:Object.entries(counts).map(([type,v])=>({type,events:v.events,accounts:v.accounts.length,samples:v.samples})),from:current.from,to:current.to}));
      }
      for (const [k,v] of Object.entries(counts)) {
        const prior = old[k]?.events || 0;
        if (!previous.known[k] || (v.events >= 5 && v.events >= prior * 2 && v.events - prior >= 3))
          emit('error:'+k,`${!previous.known[k]?'New error':'Error increase'}: ${k} (${v.accounts.length} accounts)`,JSON.stringify({type:k,events:v.events,previous_events:prior,minutes:current.minutes,accounts:v.accounts.length,samples:v.samples,from:current.from,to:current.to}));
      }
      for (const [step,ids] of Object.entries(stalled)) {
        const before:string[] = previous.stalled[step] || [];
        if(ids.length > before.length) emit('step:'+step,`Onboarding ${step}: ${ids.length} accounts without observed completion`,JSON.stringify({step,accounts:ids.length,previous_accounts:before.length,threshold_minutes:threshold,samples:funnel.stalled.filter(r=>r.step===step).slice(0,5).map(r=>({...r,account:r.account.slice(0,8)})),note:'Missing telemetry or leaving the app can also explain this; root cause unconfirmed.'}));
      }
    }
    const known = {...previous?.known};
    for (const k of Object.keys(counts)) known[k] = to;
    const next = {schema:1,dataset,to,known,stalled,fired};
    const temporary = path + '.' + process.pid + '.tmp';
    await writeFile(temporary,JSON.stringify(next),{mode:0o600});
    await rename(temporary,path);
    // Write only after every query and the atomic checkpoint succeed.
    for(const alert of alerts) console.log(JSON.stringify(alert));
    return null;
  } finally { await handle.close(); await rm(lock,{force:true}); }
}
