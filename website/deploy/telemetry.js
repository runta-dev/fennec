// POST /api/telemetry: Fennec's usage events (FEN-785).
//
// This file is public on purpose, so anyone can check what is collected.
// Only the events and fields listed in telemetry-schema.json are kept;
// everything else in a request is dropped before it is stored. Every string
// must be one of the listed values or a checked ID (no free text, so no file
// paths, prompts, emails, names or error messages can get through), and the
// request's IP address, headers and location are never stored. Since schema 2,
// events sent while signed in carry the Fennec account ID (user_id, a UUID);
// signed-out events carry only the random install ID. docs/telemetry.md
// explains each field.
//
// Events are written to Workers Analytics Engine (binding TELEMETRY for prod,
// TELEMETRY_INTEGRATION for integration), which keeps them for three months.

import schema from './telemetry-schema.json' with { type: 'json' };

export const MAX_TELEMETRY_BYTES = 16384;
export const MAX_TELEMETRY_EVENTS = 20;

const VERSION = /^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,10}(-(dev|nightly)(\.[0-9A-Za-z]{1,16}){0,3})?$/;
// Runta account IDs are UUIDs of any version; only the lower-case form is kept.
const ACCOUNT_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const RANDOM_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;
const MAX_NUMBER = 1e9;

function noStore(status, body) {
  return new Response(body, { status, headers: { 'cache-control': 'no-store', 'content-type': 'application/json' } });
}

function member(name, value) {
  return typeof value === 'string' && schema.enums[name].includes(value) ? value : undefined;
}

function number(value) {
  return typeof value === 'number' && Number.isFinite(value) && Math.abs(value) <= MAX_NUMBER ? Math.round(value) : undefined;
}

// sanitizeEvent returns the event reduced to the fields the schema allows, or
// undefined when the event cannot be kept at all.
export function sanitizeEvent(raw) {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined;
  const spec = typeof raw.event === 'string' && Object.hasOwn(schema.events, raw.event) ? schema.events[raw.event] : undefined;
  if (!spec) return undefined;
  const event = {
    event: raw.event,
    client: member('client', raw.client),
    channel: member('channel', raw.channel),
    os: member('os', raw.os),
    arch: member('arch', raw.arch),
    version: typeof raw.version === 'string' && VERSION.test(raw.version) ? raw.version : undefined,
    install_id: typeof raw.install_id === 'string' && RANDOM_ID.test(raw.install_id) ? raw.install_id : undefined,
    session_id: typeof raw.session_id === 'string' && RANDOM_ID.test(raw.session_id) ? raw.session_id : undefined,
    user_id: typeof raw.user_id === 'string' && ACCOUNT_ID.test(raw.user_id) ? raw.user_id : undefined,
    schema: Number.isInteger(raw.schema) && raw.schema > 0 && raw.schema <= 1000 ? raw.schema : undefined,
    instrumentation: raw.instrumentation === 1 ? 1 : undefined,
    occurred_at_ms: Number.isSafeInteger(raw.occurred_at_ms) && raw.occurred_at_ms > 0 && raw.occurred_at_ms <= Date.now() + 86400000 ? raw.occurred_at_ms : undefined,
  };
  for (const field of ['project_id', 'message_id', 'run_id']) {
    if (typeof raw[field] === 'string' && RANDOM_ID.test(raw[field])) event[field] = raw[field];
  }
  if (spec.anonymous) {
    for (const field of ['install_id', 'session_id', 'user_id', 'project_id', 'message_id', 'run_id']) delete event[field];
  }
  if (!event.client || (!spec.anonymous && !event.install_id)) return undefined;
  for (const [field, kind] of Object.entries(spec.fields)) {
    let value;
    if (kind === 'number') value = number(raw[field]);
    else if (kind === 'timestamp') value = Number.isSafeInteger(raw[field]) && raw[field] > 0 && raw[field] <= Date.now() + 86400000 ? raw[field] : undefined;
    else if (kind === 'bool') value = typeof raw[field] === 'boolean' ? raw[field] : undefined;
    else if (kind.startsWith('enum:')) value = member(kind.slice(5), raw[field]);
    if (value !== undefined) event[field] = value;
  }
  for (const key of Object.keys(event)) if (event[key] === undefined) delete event[key];
  return event;
}

// dataPoint lays an event out in the Analytics Engine columns that
// telemetry-schema.json lists under columns.
export function dataPoint(event) {
  const { columns } = schema;
  const double = value => (value === undefined ? -1 : typeof value === 'boolean' ? Number(value) : value);
  return {
    // A fresh index per event: Analytics Engine samples writes that share an
    // index, which would drop some of one install's events.
    indexes: [crypto.randomUUID()],
    blobs: columns.blobs.map(field => event[field] ?? ''),
    doubles: columns.doubles.map(field => double(event[field])),
  };
}

// resolveEnv picks the target Runta backend environment ('prod' or 'integration')
// from the event, batch envelope, or X-Fennec-Env header. Unknown or absent
// values default to 'prod' so older clients keep writing to fennec_telemetry.
export function resolveEnv(rawEvent, parsedBody, request) {
  const candidate = rawEvent?.env ?? parsedBody?.env ?? request?.headers?.get('x-fennec-env');
  const value = typeof candidate === 'string' ? candidate.trim().toLowerCase() : '';
  if (value === 'integration' || value === 'int') return 'integration';
  return 'prod';
}

export async function handleTelemetry(request, env) {
  if (request.method !== 'POST') {
    return new Response('Method not allowed\n', { status: 405, headers: { allow: 'POST', 'cache-control': 'no-store' } });
  }
  const declared = Number(request.headers.get('content-length') || 0);
  if (declared > MAX_TELEMETRY_BYTES) return noStore(413, '{"error":"too_large"}');
  const raw = await request.text();
  if (raw.length > MAX_TELEMETRY_BYTES) return noStore(413, '{"error":"too_large"}');
  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return noStore(400, '{"error":"invalid_json"}');
  }
  const list = parsed && Array.isArray(parsed.events) ? parsed.events : [parsed];
  if (list.length > MAX_TELEMETRY_EVENTS) return noStore(413, '{"error":"too_many_events"}');
  let accepted = 0;
  for (const item of list) {
    const event = sanitizeEvent(item);
    if (!event) continue;
    const targetEnv = resolveEnv(item, parsed, request);
    const dataset = targetEnv === 'integration' && env && env.TELEMETRY_INTEGRATION
      ? env.TELEMETRY_INTEGRATION
      : env && env.TELEMETRY;
    if (dataset) dataset.writeDataPoint(dataPoint(event));
    accepted++;
  }
  return noStore(202, JSON.stringify({ accepted, dropped: list.length - accepted }));
}
