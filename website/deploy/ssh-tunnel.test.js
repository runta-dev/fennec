import test from 'node:test';
import assert from 'node:assert/strict';
import { sshTunnel, pipeSSH } from './ssh-tunnel.js';

test('tunnel rejects arbitrary targets, browser origins and missing protocol before connecting', async () => {
  for (const [path, headers, status] of [
    ['/connect/ssh?host=internal', {}, 404],
    ['/connect/ssh/other', {}, 404],
    ['/connect/ssh', { Origin: 'https://other.test' }, 403],
    ['/connect/ssh', {}, 426],
  ]) {
    const response = await sshTunnel(new Request(`https://runfennec.com${path}`, { headers }), () => { throw new Error('must not connect'); });
    assert.equal(response.status, status);
  }
});

test('tunnel only connects to its fixed SSH gateway', async () => {
  let closed = false;
  const response = await sshTunnel(new Request('https://runfennec.com/connect/ssh', { headers: { Upgrade: 'websocket', 'Sec-WebSocket-Protocol': 'fen-ssh-v1' } }), target => {
    assert.deepEqual(target, { hostname: 'ssh.runta.com', port: 22 });
    return { opened: Promise.reject(new Error('offline')), closed: Promise.resolve(), close: async () => { closed = true; } };
  });
  assert.equal(response.status, 503);
  assert.equal(closed, true);
});

test('relay preserves bytes in both directions and closes invalid input', async () => {
  const handlers = {};
  const received = [];
  const sent = [];
  let input;
  let closed = false;
  const socket = {
    readable: new ReadableStream({ start(controller) { input = controller; } }),
    writable: new WritableStream({ write(value) { received.push(new Uint8Array(value)); } }),
    closed: new Promise(() => {}),
    close: async () => { closed = true; },
  };
  const server = { addEventListener(kind, fn) { handlers[kind] = fn; }, send(value) { sent.push(value); }, close() {} };
  const close = pipeSSH(server, socket);
  try {
    const bytes = new Uint8Array([0, 255, 13, 10, 27]);
    handlers.message({ data: bytes.buffer });
    input.enqueue(bytes);
    await new Promise(resolve => setImmediate(resolve));
    assert.deepEqual(received, [bytes]);
    assert.deepEqual(sent, [bytes]);
    handlers.message({ data: 'not binary' });
    assert.equal(closed, true);
  } finally { close(); }
});

test('standard Blob-default WebSockets carry client SSH bytes through the tunnel', async () => {
  const handlers = {};
  const received = [];
  let upstream;
  const server = {
    binaryType: 'blob',
    accept() {},
    addEventListener(kind, handler) { handlers[kind] = handler; },
    send() {},
    close() {},
  };
  const socket = {
    opened: Promise.resolve(), closed: new Promise(() => {}), close: async () => {},
    readable: new ReadableStream({ start(controller) { upstream = controller; } }),
    writable: new WritableStream({ write(value) { received.push(new Uint8Array(value)); } }),
  };
  const request = new Request('https://runfennec.com/connect/ssh', { headers: { Upgrade: 'websocket', 'Sec-WebSocket-Protocol': 'fen-ssh-v1' } });
  await sshTunnel(request, () => socket, () => ({ 0: {}, 1: server }), () => new Response('upgraded'));
  try {
    const bytes = new TextEncoder().encode('SSH-2.0-Go\r\n');
    handlers.message({ data: server.binaryType === 'blob' ? new Blob([bytes]) : bytes.buffer });
    await new Promise(resolve => setImmediate(resolve));
    assert.deepEqual(received, [bytes]);
  } finally { upstream.close(); }
});
