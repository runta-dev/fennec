import RFB from '@novnc/novnc/lib/rfb.js';

const target = document.getElementById('screen');
const status = document.getElementById('status');
const id = location.pathname.split('/').pop();
let rfb;
let retry;
function connect() {
  clearTimeout(retry);
  rfb?.disconnect();
  status.hidden = false;
  rfb = new RFB(target, `ws://${location.host}/vnc?id=${encodeURIComponent(id)}`, {shared: true, wsProtocols: ['binary']});
  rfb.scaleViewport = true;
  rfb.resizeSession = false;
  rfb.addEventListener('connect', () => { status.hidden = true; });
  rfb.addEventListener('disconnect', () => { status.hidden = false; retry = setTimeout(connect, 1500); });
  rfb.addEventListener('securityfailure', () => { status.hidden = false; });
}
document.addEventListener('keydown', event => {
  if (event.metaKey && event.code === 'KeyV') event.stopImmediatePropagation();
}, true);
document.addEventListener('paste', event => {
  const text = event.clipboardData?.getData('text/plain');
  if (!text || !rfb) return;
  event.preventDefault();
  rfb.sendKey(0xffeb, 'MetaLeft', false);
  rfb.sendKey(0xffec, 'MetaRight', false);
  rfb.clipboardPasteFrom(text);
  rfb.sendKey(0xffe3, 'ControlLeft', true);
  rfb.sendKey(0x76, 'KeyV');
  rfb.sendKey(0xffe3, 'ControlLeft', false);
});
window.addEventListener('pagehide', () => { clearTimeout(retry); rfb?.disconnect(); });
window.addEventListener('resize', () => { if (rfb) rfb.scaleViewport = true; });
connect();
