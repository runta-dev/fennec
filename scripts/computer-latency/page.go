package main

// The synthetic page in the measured browser. Every key press or click
// advances seq, paints the marker square in palette[seq % len] and reports
// browser timestamps (wall clock, ms) to /log. Typing appends the glyph to a
// line of text, like typing into a chat box (a small screen change); a click
// redraws the whole area below the marker with new busy content, like opening
// another channel (a large change). With ?animate a corner canvas also keeps
// changing, like an animated avatar or a video, so the stream is never idle.
const page = `<!doctype html><html><head><meta charset="utf-8"><title>Latency</title><style>
html,body{margin:0;height:100%;background:#313338;color:#dbdee1;font:15px/1.4 sans-serif;overflow:hidden}
#marker{position:fixed;left:12px;top:12px;width:40px;height:40px;background:#ff00ff;z-index:3}
#text{position:fixed;left:70px;top:16px;right:20px;height:32px;white-space:nowrap;overflow:hidden;font:22px monospace}
#scene{position:fixed;left:0;top:64px}
#anim{position:fixed;right:24px;bottom:24px;width:160px;height:160px;z-index:2}
</style></head><body><div id="marker"></div><div id="text"></div><canvas id="scene"></canvas><canvas id="anim" width="160" height="160" hidden></canvas>
<script>
const palette = PALETTE;
let seq = 0;
const marker = document.getElementById('marker'), text = document.getElementById('text');
const scene = document.getElementById('scene'), anim = document.getElementById('anim');
const now = () => performance.timeOrigin + performance.now();
function sizeScene() { scene.width = innerWidth; scene.height = innerHeight - 64; }
function drawScene(n) {
  let s = n * 2654435761 >>> 0;
  const rnd = () => (s = (s * 1664525 + 1013904223) >>> 0) / 4294967296;
  const g = scene.getContext('2d');
  g.fillStyle = '#313338'; g.fillRect(0, 0, scene.width, scene.height);
  for (let i = 0; i < 26; i++) {
    const y = 12 + i * 26;
    g.fillStyle = 'hsl(' + Math.floor(rnd() * 360) + ',60%,55%)';
    g.beginPath(); g.arc(28, y + 9, 10, 0, 7); g.fill();
    g.fillStyle = '#f2f3f5'; g.font = '600 14px sans-serif';
    g.fillText('user' + Math.floor(rnd() * 9999), 48, y + 6);
    g.fillStyle = '#b5bac1'; g.font = '14px sans-serif';
    let line = '';
    for (let w = 0; w < 14; w++) line += Math.floor(rnd() * 1e9).toString(36) + ' ';
    g.fillText(line, 140, y + 6);
  }
  for (let i = 0; i < 4; i++) {
    const x = 520 + i * 180, y = 40 + Math.floor(rnd() * 300);
    const grad = g.createLinearGradient(x, y, x + 160, y + 120);
    grad.addColorStop(0, 'hsl(' + Math.floor(rnd() * 360) + ',70%,50%)');
    grad.addColorStop(1, 'hsl(' + Math.floor(rnd() * 360) + ',70%,30%)');
    g.fillStyle = grad; g.fillRect(x, y, 160, 120);
    for (let k = 0; k < 400; k++) { g.fillStyle = 'rgba(255,255,255,' + rnd() * 0.3 + ')'; g.fillRect(x + rnd() * 160, y + rnd() * 120, 3, 3); }
  }
}
function report(kind, event) {
  const s = ++seq;
  const handler = now();
  marker.style.background = palette[s % palette.length];
  requestAnimationFrame(() => {
    const raf = now();
    setTimeout(() => fetch('/log', {method: 'POST', keepalive: true, body: JSON.stringify({seq: s, kind, event: performance.timeOrigin + event.timeStamp, handler, raf, paint: now()})}), 0);
  });
}
document.addEventListener('keydown', event => {
  if (event.repeat) return;
  event.preventDefault();
  text.textContent = (text.textContent + event.key).slice(-60);
  report('key', event);
}, true);
document.addEventListener('mousedown', event => { drawScene(seq + 1); report('click', event); }, true);
addEventListener('resize', () => { sizeScene(); drawScene(seq); });
sizeScene(); drawScene(0);
if (location.search.includes('animate')) {
  anim.hidden = false;
  const g = anim.getContext('2d');
  const tick = t => {
    const a = t / 400;
    const grad = g.createRadialGradient(80 + 50 * Math.cos(a), 80 + 50 * Math.sin(a), 4, 80, 80, 90);
    grad.addColorStop(0, 'hsl(' + (t / 20 % 360) + ',80%,60%)'); grad.addColorStop(1, '#1e1f22');
    g.fillStyle = grad; g.fillRect(0, 0, 160, 160);
    requestAnimationFrame(tick);
  };
  requestAnimationFrame(tick);
}
</script></body></html>`

// palette is the marker colour per seq; index 0 is never used for a sample
// after calibration because seq starts at 1. Calibration is magenta.
var palette = [][3]byte{{255, 255, 255}, {255, 0, 0}, {0, 200, 0}, {0, 0, 255}, {255, 255, 0}, {0, 255, 255}, {255, 128, 0}, {128, 0, 255}}

var calibration = [3]byte{255, 0, 255}
