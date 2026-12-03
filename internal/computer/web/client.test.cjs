const {test} = require('node:test');
const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const vm = require('node:vm');

function client(canvas = {dispatchEvent() {}}) {
  const handlers = new Map();
  const messages = [];
  const target = {querySelector: () => canvas};
  const status = {};
  let framePoll;
  class RFB {
    constructor(target, url) { this.url = url; this.handlers = {}; this.pastes = []; this.keys = []; RFB.current = this; }
    addEventListener(name, callback) { this.handlers[name] = callback; }
    disconnect() {}
    blur() {}
    sendKey(...values) { this.keys.push(values); }
    clipboardPasteFrom(text) { this.pastes.push(text); }
  }
  const add = (name, callback) => { const list = handlers.get(name) || []; list.push(callback); handlers.set(name, list); };
  const context = {
    RFB, URLSearchParams, clearTimeout() {}, setTimeout() {}, clearInterval() {}, setInterval(callback) { framePoll = callback; }, getKeysym: () => 0xffe3,
    MouseEvent: class { constructor(type, props) { Object.assign(this, {type}, props); } },
    location: {pathname: '/user-capability/s/test', host: '127.0.0.1:54321', search: ''},
    document: {captureElement: null, getElementById: id => id === 'screen' ? target : status, addEventListener: add, documentElement: {addEventListener: add}},
    window: {addEventListener: add, webkit: {messageHandlers: {computer: {postMessage: message => messages.push(message)}}}},
    releaseCapture() { context.document.captureElement = null; },
  };
  vm.runInNewContext(readFileSync(__dirname + '/client.js', 'utf8').replace(/^import .*;\n/gm, ''), context);
  return {context, messages, status, poll() { framePoll(); }, rfb: RFB.current, event(name, values = {}) { for (const handler of handlers.get(name) || []) handler({preventDefault() {}, stopImmediatePropagation() {}, ...values}); }};
}

test('websocket retains the daemon capability and allocated port', () => {
  assert.equal(client().rfb.url, 'ws://127.0.0.1:54321/user-capability/vnc?id=test');
});

test('a visible page with matching corners and center clears the spinner', () => {
  let painted = false;
  const check = client({width: 1280, height: 720, getContext() {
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

test('inline preview never forwards clipboard or enables input on a click', () => {
  const check = client();
  check.event('mousedown');
  check.event('mouseenter');
  check.event('paste', {clipboardData: {getData: () => 'private'}});
  assert.equal(check.rfb.viewOnly, true);
  assert.equal(check.rfb.focusOnClick, false);
  assert.deepEqual(check.rfb.pastes, []);
});

test('low bandwidth profile lowers JPEG bytes without raising CPU compression cost', () => {
  const check = client();
  assert.equal(check.rfb.qualityLevel, 0);
  assert.equal(check.rfb.compressionLevel, 2);
  check.context.window.fennecComputerQuality(6);
  assert.equal(check.rfb.qualityLevel, 6);
  check.context.window.fennecComputerQuality(-1);
  assert.equal(check.rfb.qualityLevel, 6);
});

test('fullscreen allows input, leaving releases capture, closing stays readonly', () => {
  const check = client();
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
