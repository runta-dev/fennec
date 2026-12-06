import assert from 'node:assert/strict';
import test from 'node:test';
import { sshTunnel } from './ssh-tunnel.js';

const SEED = Number(process.env.FENNEC_PROPTEST_SEED) || Date.now();
const RUNS = Math.max(1, Math.ceil(40 * (Number(process.env.FENNEC_PROPTEST_SCALE) || 1)));

function generator(seed) {
  let state = seed >>> 0;
  const next = () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  return { int: n => Math.floor(next() * n) };
}

const concat = chunks => {
  const out = new Uint8Array(chunks.reduce((n, c) => n + c.byteLength, 0));
  let offset = 0;
  for (const c of chunks) { out.set(c, offset); offset += c.byteLength; }
  return out;
};

test('property: the tunnel relays arbitrary client SSH bytes to the gateway byte for byte', async () => {
  for (let run = 0; run < RUNS; run++) {
    const r = generator(SEED + run);
    const handlers = {};
    const received = [];
    let upstream;
    let closed = false;
    const server = {
      binaryType: 'blob',
      accept() {},
      addEventListener(kind, handler) { handlers[kind] = handler; },
      send() {},
      close() { closed = true; },
    };
    const socket = {
      opened: Promise.resolve(), closed: new Promise(() => {}), close: async () => { closed = true; },
      readable: new ReadableStream({ start(controller) { upstream = controller; } }),
      writable: new WritableStream({ write(value) { received.push(new Uint8Array(value)); } }),
    };
    const request = new Request('https://runfennec.com/connect/ssh', { headers: { Upgrade: 'websocket', 'Sec-WebSocket-Protocol': 'fen-ssh-v1' } });
    await sshTunnel(request, () => socket, () => ({ 0: {}, 1: server }), () => new Response('upgraded'));
    try {
      const chunks = Array.from({ length: 1 + r.int(8) }, () => Uint8Array.from({ length: 1 + r.int(r.int(2) ? 64 : 65536) }, () => r.int(256)));
      for (const bytes of chunks) {
        const frame = bytes.slice().buffer;
        // A WebSocket delivers binary frames as Blobs unless binaryType is "arraybuffer".
        handlers.message({ data: server.binaryType === 'arraybuffer' ? frame : new Blob([frame]) });
      }
      for (let i = 0; i < 4; i++) await new Promise(resolve => setImmediate(resolve));
      assert.equal(closed, false, `seed ${SEED + run}: tunnel closed on valid SSH bytes`);
      assert.deepEqual(concat(received), concat(chunks), `seed ${SEED + run}`);
    } finally { upstream.close(); }
  }
});
