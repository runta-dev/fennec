import assert from 'node:assert/strict';
import test from 'node:test';
import { handleTelemetry } from './telemetry.js';

const SEED = Number(process.env.FENNEC_PROPTEST_SEED) || Date.now();
const RUNS = Math.max(1, Math.ceil(60 * (Number(process.env.FENNEC_PROPTEST_SCALE) || 1)));

function generator(seed) {
  let state = seed >>> 0;
  const next = () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  return { int: n => Math.floor(next() * n), pick: values => values[Math.floor(next() * values.length)] };
}

const hex = (r, n) => Array.from({ length: n }, () => '0123456789abcdef'[r.int(16)]).join('');
const uuid = r => `${hex(r, 8)}-${hex(r, 4)}-4${hex(r, 3)}-a${hex(r, 3)}-${hex(r, 12)}`;

// Every accepted event of a batch is written under its own index, so
// Analytics Engine never samples away part of one install's batch.
test('property: each telemetry event gets a distinct Analytics Engine index', async () => {
  for (let run = 0; run < RUNS; run++) {
    const r = generator(SEED + run);
    const install = uuid(r);
    const session = uuid(r);
    const events = Array.from({ length: 1 + r.int(20) }, () => ({
      schema: 1, session_id: r.int(2) ? session : uuid(r), install_id: install,
      client: r.pick(['menubar', 'desktop', 'ios']), version: `0.${r.int(9)}.${r.int(99)}`, channel: 'stable',
      os: r.pick(['darwin', 'ios', 'linux']), arch: r.pick(['arm64', 'x64']),
      event: 'operation_finished', op: r.pick(['message_send', 'project_create']), outcome: r.pick(['ok', 'error']),
      duration_ms: r.int(100000),
    }));
    const points = [];
    const res = await handleTelemetry(new Request('https://runfennec.com/api/telemetry', {
      method: 'POST',
      headers: { 'content-type': 'application/json', 'cf-connecting-ip': '203.0.113.7' },
      body: JSON.stringify({ events }),
    }), { TELEMETRY: { writeDataPoint: p => points.push(p) }, TELEMETRY_INTEGRATION: { writeDataPoint: p => points.push(p) } });
    assert.equal(res.status, 202, `seed ${SEED + run}`);
    const { accepted } = await res.json();
    assert.equal(points.length, accepted, `seed ${SEED + run}`);
    const indexes = points.map(p => p.indexes[0]);
    assert.equal(new Set(indexes).size, indexes.length, `seed ${SEED + run}: repeated index in ${JSON.stringify(indexes)}`);
  }
});
