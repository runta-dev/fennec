import RFB from '@novnc/novnc/lib/rfb.js';
import {releaseCapture} from '@novnc/novnc/lib/util/events.js';
import {getKeysym} from '@novnc/novnc/lib/input/util.js';

const target = document.getElementById('screen');
const status = document.getElementById('status');
const reconnecting = new URLSearchParams(location.search).get('reconnecting') || '';
const id = location.pathname.split('/').pop();
let rfb;
let retry;
let framePoll;
let frameTimeout;
let interactive = false;
let stopped = false;
let paused = false;
let generation = 0;
let lastCanvas;
const prefix = location.pathname.slice(0, location.pathname.lastIndexOf('/s/'));
const pressed = new Map();
let pointer = {clientX: 0, clientY: 0};
window.fennecComputerState = () => ({interactive, viewOnly: rfb?.viewOnly, captured: !!document.captureElement, quality: rfb?.qualityLevel, compression: rfb?.compressionLevel, cursor: target.querySelector('canvas')?.style.cursor});
window.fennecComputerQuality = quality => { if (rfb && Number.isInteger(quality) && quality >= 0 && quality <= 9) rfb.qualityLevel = quality; };
function releaseInput() {
  const canvas = target.querySelector('canvas');
  if (document.captureElement) for (const button of [0, 1, 2]) canvas?.dispatchEvent(new MouseEvent('mouseup', {...pointer, button, bubbles: true}));
  for (const [code, keysym] of pressed) rfb?.sendKey(keysym, code, false);
  pressed.clear();
  releaseCapture();
  rfb?.blur();
  if (rfb) rfb.viewOnly = true;
}
window.fennecComputerMode = active => {
  releaseInput();
  interactive = active;
  if (rfb) { rfb.viewOnly = !active; rfb.focusOnClick = active; }
  if (active && paused && !stopped) connect(true);
};
window.fennecComputerStop = () => {
  stopped = true;
  generation++;
  clearTimeout(retry);
  clearInterval(framePoll);
  clearTimeout(frameTimeout);
  releaseInput();
  rfb?.disconnect();
  status.hidden = true;
};
document.addEventListener('mousedown', () => {
  if (paused && interactive && !stopped) connect(true);
  if (rfb && interactive) rfb.viewOnly = false;
}, true);
document.documentElement.addEventListener('mouseenter', () => { if (rfb && interactive) rfb.viewOnly = false; });
document.addEventListener('mousemove', event => { pointer = {clientX: event.clientX, clientY: event.clientY}; }, true);
document.documentElement.addEventListener('mouseleave', () => {
  releaseInput();
  window.webkit?.messageHandlers.computer.postMessage('blur');
});
window.addEventListener('blur', releaseInput);
document.addEventListener('keydown', event => {
  if (paused && interactive && !stopped) connect(true);
  if (event.key !== 'Escape') {
    if (interactive && !rfb?.viewOnly && event.code) pressed.set(event.code, getKeysym(event));
    return;
  }
  if (event.isComposing || event.keyCode === 229) return;
  event.preventDefault();
  event.stopImmediatePropagation();
  releaseInput();
  window.webkit?.messageHandlers.computer.postMessage('close');
}, true);
document.addEventListener('keyup', event => { pressed.delete(event.code); }, true);
async function connect(resume = false, retrying = false) {
  if (stopped) return;
  if (resume) paused = false;
  const current = ++generation;
  clearTimeout(retry);
  clearInterval(framePoll);
  clearTimeout(frameTimeout);
  try {
    const response = await fetch(`${prefix}/view-status?id=${encodeURIComponent(id)}`, {cache: 'no-store'});
    if (current !== generation || stopped) return;
    if (response.status === 404 || response.status === 410) { window.fennecComputerStop(); return; }
    if (!response.ok) throw new Error('unavailable');
    const {state} = await response.json();
    if (current !== generation || stopped) return;
    if (state === 'idle' && !resume && !interactive) { paused = true; status.hidden = true; return; }
    if (state === 'idle' && interactive) resume = true;
    if (state !== 'active' && state !== 'idle') { window.fennecComputerStop(); return; }
  } catch {
    if (current === generation && !stopped) retry = setTimeout(() => connect(resume), 1500);
    return;
  }
  if (retrying) { retry = setTimeout(() => connect(resume), 1500); return; }
  paused = false;
  status.hidden = false;
  target.replaceChildren();
  rfb = new RFB(target, `ws://${location.host}${prefix}/vnc?id=${encodeURIComponent(id)}${resume ? '&resume=1' : ''}`, {shared: true, wsProtocols: ['binary']});
  rfb.viewOnly = !interactive;
  rfb.focusOnClick = interactive;
  rfb.scaleViewport = true;
  rfb.resizeSession = false;
  // FEN-708: the lowest JPEG quality gets a changed page to the Mac in the
  // fewest bytes; TigerVNC refreshes those regions at higher quality once it
  // is still, so text sharpens a moment later instead of arriving late.
  rfb.qualityLevel = 0;
  // FEN-1295: level 1 avoids TigerVNC pixel-comparison fragmentation.
  // Larger JPEG regions reduced changed-page bytes on the measured workload.
  rfb.compressionLevel = 1;
  rfb.addEventListener('connect', () => {
    lastCanvas = target.querySelector('canvas');
    framePoll = setInterval(() => {
      const canvas = target.querySelector('canvas');
      if (!canvas?.width || !canvas.height) return;
      const context = canvas.getContext('2d', {willReadFrequently: true});
      if (!context) return;
      const fractions = [0, 0.25, 0.5, 0.75, 1];
      const xs = fractions.map(fraction => Math.floor((canvas.width - 1) * fraction));
      const ys = fractions.map(fraction => Math.floor((canvas.height - 1) * fraction));
      const samples = xs.flatMap(x => ys.map(y => context.getImageData(x, y, 1, 1).data));
      const visible = [0, 1, 2].some(channel => {
        const values = samples.map(pixel => pixel[channel]);
        return Math.max(...values) - Math.min(...values) > 6;
      });
      if (!visible) return;
      status.hidden = true;
      clearInterval(framePoll);
      clearTimeout(frameTimeout);
    }, 100);
    frameTimeout = setTimeout(() => { status.textContent = reconnecting; }, 8000);
  });
  rfb.addEventListener('disconnect', () => {
    if (current !== generation || stopped) return;
    clearInterval(framePoll);
    clearTimeout(frameTimeout);
    if (lastCanvas) target.replaceChildren(lastCanvas);
    status.hidden = true;
    connect(false, true);
  });
  // FEN-1199: text copied in the remote browser goes to the Mac pasteboard
  // (plain text only, never logged). noVNC drops it while view-only, so the
  // inline preview never touches the Mac clipboard.
  rfb.addEventListener('clipboard', event => {
    const text = event.detail?.text;
    if (current !== generation || stopped || !interactive || typeof text !== 'string' || !text) return;
    window.webkit?.messageHandlers.computer.postMessage({clipboard: text});
  });
  rfb.addEventListener('securityfailure', () => { status.hidden = false; });
}
// FEN-1199: the remote browser is Linux Chromium, where copy, cut and select
// all are Ctrl shortcuts; noVNC forwards Command as Super, which Chromium
// ignores. Release Super and send the Ctrl shortcut instead.
const shortcuts = {c: [0x63, 'KeyC'], x: [0x78, 'KeyX'], a: [0x61, 'KeyA']};
window.fennecComputerShortcut = key => {
  const shortcut = shortcuts[key];
  if (!shortcut || !rfb || !interactive || rfb.viewOnly) return;
  rfb.sendKey(0xffeb, 'MetaLeft', false);
  rfb.sendKey(0xffec, 'MetaRight', false);
  rfb.sendKey(0xffe3, 'ControlLeft', true);
  rfb.sendKey(...shortcut);
  rfb.sendKey(0xffe3, 'ControlLeft', false);
};
document.addEventListener('keydown', event => {
  if (!event.metaKey) return;
  if (event.code === 'KeyV') { event.stopImmediatePropagation(); return; }
  if (event.ctrlKey || event.altKey || event.shiftKey) return;
  const key = {KeyC: 'c', KeyX: 'x', KeyA: 'a'}[event.code];
  if (!key || !interactive || !rfb || rfb.viewOnly) return;
  event.preventDefault();
  event.stopImmediatePropagation();
  window.fennecComputerShortcut(key);
}, true);
document.addEventListener('paste', event => {
  const text = event.clipboardData?.getData('text/plain');
  if (!text || !rfb || !interactive || rfb.viewOnly) return;
  event.preventDefault();
  rfb.sendKey(0xffeb, 'MetaLeft', false);
  rfb.sendKey(0xffec, 'MetaRight', false);
  rfb.clipboardPasteFrom(text);
  rfb.sendKey(0xffe3, 'ControlLeft', true);
  rfb.sendKey(0x76, 'KeyV');
  rfb.sendKey(0xffe3, 'ControlLeft', false);
});
window.addEventListener('pagehide', () => window.fennecComputerStop());
window.addEventListener('resize', () => { if (rfb) rfb.scaleViewport = true; });
connect();
window.webkit?.messageHandlers.computer.postMessage('ready');
