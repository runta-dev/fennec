// Properties of the browser view client (internal/computer/web/client.js):
// the first-frame check over generated frames and paste routing over
// generated key and clipboard input.
const test = require('node:test');
const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');
const { propertyAsync } = require('./lib/proptest.cjs');

const script = new vm.Script(fs.readFileSync('internal/computer/web/client.js', 'utf8').replace(/^import .*;\n/gm, ''), { filename: 'client.js' });

async function connected(canvas) {
  let framePoll = null;
  const status = {};
  const listeners = [];
  class RFB {
    constructor() { this.handlers = {}; this.keys = []; this.pastes = []; RFB.current = this; }
    addEventListener(name, callback) { this.handlers[name] = callback; }
    disconnect() {} blur() {}
    sendKey(...values) { this.keys.push(values); }
    clipboardPasteFrom(text) { this.pastes.push(text); }
  }
  const target = { querySelector: () => canvas, replaceChildren() {} };
  const listen = (name, callback) => listeners.push({ name, callback });
  const ctx = {
    RFB, URLSearchParams, clearTimeout() {}, setTimeout: () => 0, clearInterval() {}, setInterval(callback) { framePoll = callback; return 1; }, getKeysym: () => 0,
    fetch: async () => ({ ok: true, json: async () => ({ state: 'active' }) }),
    MouseEvent: class {},
    location: { pathname: '/user-capability/s/test', host: '127.0.0.1:54321', search: '' },
    document: { captureElement: null, getElementById: id => ({ screen: target, status }[id]), addEventListener: listen, documentElement: { addEventListener: listen } },
    window: { addEventListener: listen, webkit: { messageHandlers: { computer: { postMessage() {} } } } },
    releaseCapture() {},
  };
  script.runInContext(vm.createContext(ctx));
  await new Promise(setImmediate);
  RFB.current.handlers.connect();
  framePoll();
  const dispatch = (name, props) => {
    const event = { ...props, stopped: false, preventDefault() {}, stopImmediatePropagation() { this.stopped = true; } };
    for (const listener of listeners) {
      if (event.stopped) break;
      if (listener.name === name) listener.callback(event);
    }
    return event;
  };
  return { status, ctx, rfb: RFB.current, dispatch };
}

// A frame that is one shade within noise never counts as painted.
test('property: any content block a quarter of the frame in size clears the browser spinner', async () => {
  await propertyAsync(300, async (r, seed) => {
    const width = 64 + r.int(1900), height = 64 + r.int(1200);
    const bw = Math.min(width, Math.ceil((width - 1) / 4) + 1 + r.int(Math.ceil(width / 8)));
    const bh = Math.min(height, Math.ceil((height - 1) / 4) + 1 + r.int(Math.ceil(height / 8)));
    const block = { x: r.int(width - bw + 1), y: r.int(height - bh + 1), w: bw, h: bh };
    const background = [r.int(256), r.int(256), r.int(256)];
    const channel = r.int(3);
    const ink = background.slice();
    ink[channel] = background[channel] > 127 ? background[channel] - 10 - r.int(background[channel] - 10) : background[channel] + 10 + r.int(245 - background[channel]);
    const painted = r.int(4) > 0;
    const noise = (x, y) => ((x * 31 + y * 17 + seed) % 4) - 1;
    const canvas = {
      width, height,
      getContext: () => ({
        getImageData(x, y) {
          const inside = painted && x >= block.x && x < block.x + block.w && y >= block.y && y < block.y + block.h;
          const base = inside ? ink : background;
          return { data: [...base.map(v => (inside ? v : Math.max(0, Math.min(255, v + noise(x, y))))), 255] };
        },
      }),
    };
    const { status } = await connected(canvas);
    const where = `frame ${width}x${height} block ${JSON.stringify(block)} background ${background} ink ${ink}`;
    assert.equal(status.hidden === true, painted, `${painted ? 'painted frame not recognized' : 'blank frame counted as painted'}: ${where}`);
  });
});

const KEYS = [['v', 'KeyV'], ['c', 'KeyC'], ['x', 'KeyX'], ['a', 'KeyA'], ['Meta', 'MetaLeft'], ['Meta', 'MetaRight'], ['Control', 'ControlLeft'], ['Shift', 'ShiftLeft'], ['Enter', 'Enter']];
const SHORTCUT_CODES = ['KeyC', 'KeyX', 'KeyA'];

// Command-V never reaches the remote as a keystroke; an interactive paste
// releases any held Command key before it sends Control-V. An interactive
// Command-C/X/A is withheld and sent as Control-C/X/A with no key left held.
test('property: a Mac paste reaches the browser as Control-V with no key left held', async () => {
  const blank = { width: 1, height: 1, getContext: () => ({ getImageData: () => ({ data: [0, 0, 0, 255] }) }) };
  await propertyAsync(150, async r => {
    const steps = Array.from({ length: 1 + r.int(12) }, () => {
      if (r.int(3) === 0) return { paste: r.int(5) ? r.text(30) : '' };
      const [key, code] = r.pick(KEYS);
      return { key, code, metaKey: r.bool(), ctrlKey: r.bool() };
    });
    const interactive = r.int(4) > 0;
    const { ctx, rfb, dispatch } = await connected(blank);
    if (interactive) ctx.window.fennecComputerMode(true);
    const where = `interactive ${interactive} steps ${JSON.stringify(steps)}`;
    for (const step of steps) {
      if (!('paste' in step)) {
        const before = rfb.keys.length;
        const event = dispatch('keydown', step);
        // FEN-1199: an interactive Command-C/X/A becomes the remote's Ctrl shortcut.
        const shortcut = interactive && step.metaKey && !step.ctrlKey && SHORTCUT_CODES.includes(step.code);
        assert.equal(event.stopped, step.metaKey && (step.code === 'KeyV' || shortcut), `keydown ${JSON.stringify(step)} ${event.stopped ? 'withheld from' : 'sent to'} the remote: ${where}`);
        const sent = rfb.keys.slice(before);
        if (!shortcut) {
          assert.deepEqual(sent, [], `keydown ${JSON.stringify(step)} sent keys directly: ${where}`);
          continue;
        }
        const held = new Set(['MetaLeft', 'MetaRight']);
        let tapped = false;
        for (const [, code, down] of sent) {
          if (down === false) held.delete(code);
          else if (down === true) held.add(code);
          else {
            assert.equal(code, step.code, `shortcut ${step.code} tapped ${code}: ${where}`);
            assert.deepEqual([...held], ['ControlLeft'], `${code} tapped with held keys ${[...held]}: ${where}`);
            tapped = true;
          }
        }
        assert.ok(tapped, `Command-${step.key} never sent its Ctrl shortcut: ${where}`);
        assert.deepEqual([...held], [], `keys left held after shortcut: ${[...held]}: ${where}`);
        continue;
      }
      const before = rfb.keys.length, pastes = rfb.pastes.length;
      dispatch('paste', { clipboardData: { getData: type => (type === 'text/plain' ? step.paste : '') } });
      const sent = rfb.keys.slice(before);
      if (!interactive || !step.paste) {
        assert.deepEqual(sent, [], `paste sent keys while it should be ignored: ${where}`);
        assert.equal(rfb.pastes.length, pastes, `ignored paste reached the clipboard: ${where}`);
        continue;
      }
      assert.deepEqual(rfb.pastes.slice(pastes), [step.paste], `clipboard text not delivered: ${where}`);
      const held = new Set(['MetaLeft', 'MetaRight']);
      let vPressed = false;
      for (const [, code, down] of sent) {
        if (down === false) held.delete(code);
        else if (down === true) held.add(code);
        else {
          assert.equal(code, 'KeyV', `unexpected tapped key ${code}: ${where}`);
          assert.deepEqual([...held], ['ControlLeft'], `V tapped with held keys ${[...held]}: ${where}`);
          vPressed = true;
        }
      }
      assert.ok(vPressed, `paste never sent Control-V: ${where}`);
      assert.deepEqual([...held], [], `keys left held after paste: ${[...held]}: ${where}`);
    }
  });
});
