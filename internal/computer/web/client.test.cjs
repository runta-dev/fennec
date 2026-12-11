const {test} = require('node:test');
const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const vm = require('node:vm');

async function client(canvas = {dispatchEvent() {}}) {
  const handlers = new Map();
  const messages = [];
  const target = {querySelector: () => canvas, replaceChildren() {}};
  const status = {};
  const timers = new Map();
  let state = 'active';
  let requests = 0;
  let framePoll;
  class RFB {
    constructor(target, url) { this.url = url; this.handlers = {}; this.pastes = []; this.keys = []; RFB.current = this; }
    addEventListener(name, callback) { this.handlers[name] = callback; }
    disconnect() { this.disconnected = true; this.handlers.disconnect?.(); }
    blur() {}
    sendKey(...values) { this.keys.push(values); }
    clipboardPasteFrom(text) { this.pastes.push(text); }
  }
  const add = (name, callback) => { const list = handlers.get(name) || []; list.push(callback); handlers.set(name, list); };
  const context = {
    RFB, URLSearchParams, clearTimeout(id) { timers.delete(id); }, setTimeout(callback) { timers.set(callback, callback); return callback; }, clearInterval() {}, setInterval(callback) { framePoll = callback; }, getKeysym: () => 0xffe3,
    fetch: async () => { requests++; return {ok: true, json: async () => ({state})}; },
    MouseEvent: class { constructor(type, props) { Object.assign(this, {type}, props); } },
    location: {pathname: '/user-capability/s/test', host: '127.0.0.1:54321', search: ''},
    document: {captureElement: null, getElementById: id => id === 'screen' ? target : status, addEventListener: add, documentElement: {addEventListener: add}},
    window: {addEventListener: add, webkit: {messageHandlers: {computer: {postMessage: message => messages.push(message)}}}},
    releaseCapture() { context.document.captureElement = null; },
  };
  vm.runInNewContext(readFileSync(__dirname + '/client.js', 'utf8').replace(/^import .*;\n/gm, ''), context);
  await new Promise(setImmediate);
  return {context, messages, status, timers, setState(value) { state = value; }, get requests() { return requests; }, poll() { framePoll(); }, get rfb() { return RFB.current; }, event(name, values = {}) { for (const handler of handlers.get(name) || []) handler({preventDefault() {}, stopImmediatePropagation() {}, ...values}); }};
}

test('websocket retains the daemon capability and allocated port', async () => {
  assert.equal((await client()).rfb.url, 'ws://127.0.0.1:54321/user-capability/vnc?id=test');
});

test('a visible page with matching corners and center clears the spinner', async () => {
  let painted = false;
  const check = await client({width: 1280, height: 720, getContext() {
    return {getImageData(x, y) {
      const shade = painted && x > 300 && x < 400 && y > 100 && y < 600 ? 255 : 245;
      return {data: [shade, shade, shade, 255]};
    }};
  }});
  check.rfb.handlers.connect();
  check.poll();
  assert.equal(check.status.hidden, false);
  painted = true;
  check.poll();
  assert.equal(check.status.hidden, true);
});

test('inline preview never forwards clipboard or enables input on a click', async () => {
  const check = await client();
  check.event('mousedown');
  check.event('mouseenter');
  check.event('paste', {clipboardData: {getData: () => 'private'}});
  assert.equal(check.rfb.viewOnly, true);
  assert.equal(check.rfb.focusOnClick, false);
  assert.deepEqual(check.rfb.pastes, []);
});

test('low bandwidth profile lowers JPEG bytes without raising CPU compression cost', async () => {
  const check = await client();
  assert.equal(check.rfb.qualityLevel, 0);
  assert.equal(check.rfb.compressionLevel, 1);
  check.context.window.fennecComputerQuality(6);
  assert.equal(check.rfb.qualityLevel, 6);
  check.context.window.fennecComputerQuality(-1);
  assert.equal(check.rfb.qualityLevel, 6);
});

test('fullscreen allows input, leaving releases capture, closing stays readonly', async () => {
  const check = await client();
  check.context.window.fennecComputerMode(true);
  check.event('paste', {clipboardData: {getData: () => 'demo'}});
  assert.deepEqual(check.rfb.pastes, ['demo']);
  check.context.document.captureElement = {};
  check.event('keydown', {key: 'Control', code: 'ControlLeft'});
  check.event('mouseleave');
  assert.equal(check.rfb.viewOnly, true);
  assert.equal(check.context.document.captureElement, null);
  assert.equal(check.messages.at(-1), 'blur');
  assert.deepEqual(check.rfb.keys.at(-1), [0xffe3, 'ControlLeft', false]);
  check.event('mousedown');
  assert.equal(check.rfb.viewOnly, false);
  check.event('keydown', {key: 'Escape'});
  assert.equal(check.rfb.viewOnly, true);
  assert.equal(check.messages.at(-1), 'close');
  check.context.window.fennecComputerMode(false);
  check.event('mousedown');
  assert.equal(check.rfb.viewOnly, true);
});

test('completed and retired screens never reconnect or poll again', async () => {
  for (const state of ['done', 'failed', 'closed']) {
    const check = await client();
    const original = check.rfb;
    check.setState(state);
    original.disconnect();
    await new Promise(setImmediate);
    assert.equal(check.timers.size, 0);
    assert.equal(check.status.hidden, true);
    check.context.window.fennecComputerMode(true);
    await new Promise(setImmediate);
    assert.equal(check.rfb, original);
    assert.equal(check.requests, 2);
  }
});

test('idle screen resumes only when explicitly opened', async () => {
  const check = await client();
  const original = check.rfb;
  check.setState('idle');
  original.disconnect();
  await new Promise(setImmediate);
  assert.equal(check.timers.size, 0);
  check.context.window.fennecComputerMode(false);
  assert.equal(check.rfb, original);
  check.context.window.fennecComputerMode(true);
  await new Promise(setImmediate);
  assert.notEqual(check.rfb, original);
  assert.match(check.rfb.url, /&resume=1$/);
});

test('page removal fences pending status reads and reconnect callbacks', async () => {
  const check = await client();
  const original = check.rfb;
  original.disconnect();
  check.event('pagehide');
  await new Promise(setImmediate);
  assert.equal(check.timers.size, 0);
  assert.equal(check.rfb, original);
});

test('remote copy reaches the Mac only while the screen is open for input (FEN-1199)', async () => {
  const check = await client();
  check.rfb.handlers.clipboard({detail: {text: 'preview'}});
  assert.deepEqual(check.messages.filter(message => typeof message === 'object'), []);
  check.context.window.fennecComputerMode(true);
  check.rfb.handlers.clipboard({detail: {text: 'copied'}});
  check.rfb.handlers.clipboard({detail: {text: ''}});
  // client.js builds the message in the vm realm; copy it so the prototype check compares like with like.
  assert.deepEqual(check.messages.filter(message => typeof message === 'object').map(message => ({...message})), [{clipboard: 'copied'}]);
});

test('Command C, X and A become the remote Ctrl shortcut (FEN-1199)', async () => {
  const check = await client();
  check.context.window.fennecComputerShortcut('c');
  assert.deepEqual(check.rfb.keys, []);
  check.context.window.fennecComputerMode(true);
  check.event('mousedown');
  check.rfb.keys.length = 0;
  check.event('keydown', {key: 'c', code: 'KeyC', metaKey: true});
  assert.deepEqual(check.rfb.keys, [[0xffeb, 'MetaLeft', false], [0xffec, 'MetaRight', false], [0xffe3, 'ControlLeft', true], [0x63, 'KeyC'], [0xffe3, 'ControlLeft', false]]);
  check.rfb.keys.length = 0;
  check.context.window.fennecComputerShortcut('x');
  assert.deepEqual(check.rfb.keys.at(-2), [0x78, 'KeyX']);
  check.context.window.fennecComputerShortcut('z');
  assert.deepEqual(check.rfb.keys.at(-2), [0x78, 'KeyX']);
});

test('interactive mode reconnects through idle without pausing and ignores Escape during IME composition', async () => {
  const check = await client();
  check.context.window.fennecComputerMode(true);
  const original = check.rfb;
  check.setState('idle');
  original.disconnect();
  await new Promise(setImmediate);
  assert.equal(check.timers.size, 1);
  const [retry] = check.timers.values();
  check.timers.clear();
  retry();
  await new Promise(setImmediate);
  assert.notEqual(check.rfb, original);
  assert.match(check.rfb.url, /&resume=1$/);

  const countBefore = check.messages.length;
  check.event('keydown', {key: 'Escape', isComposing: true});
  assert.equal(check.messages.length, countBefore);
  check.event('keydown', {key: 'Escape', keyCode: 229});
  assert.equal(check.messages.length, countBefore);
});
