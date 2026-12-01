import type { CSSProperties } from 'react';
import './hero-loop.css';

// Five-second seamless loop for the landing hero. Codex, Claude Code and
// Antigravity are launched in the Mac's terminal as usual; each session slides
// over one shared connection into its row in the cloud. The Mac then sleeps
// and the connection goes quiet, but every agent's activity keeps streaming;
// the Mac wakes on the same sessions. Pure SVG + CSS keyframes on one clock.

const W = 760;
const H = 220;
const MAC = { x: 20, y: 20, w: 230, h: 180 };
const CLOUD = { x: 510, y: 20, w: 230, h: 180 };
const BEAM_Y = 110;
const LANE_X = 644;
const LANE_W = 80; // one activity period; each lane scrolls exactly this far per loop

type Agent = { name: string; cmd: string; icon: string; tint: string; elapsed: string; y: number; wave: number[] };
const agents: Agent[] = [
  { name: 'Codex', cmd: 'codex', icon: '/icons/codex-color.svg', tint: '#5b62ff', elapsed: '2h 14m', y: 80,
    wave: [0.2, -0.5, 0.1, 0.8, -0.2, -0.9, 0.4, 0.6] },
  { name: 'Claude Code', cmd: 'claude', icon: '/icons/claudecode-color.svg', tint: '#d97757', elapsed: '5h 03m', y: 120,
    wave: [-0.3, 0.6, 0.9, -0.1, -0.7, 0.2, -0.4, 0.5] },
  { name: 'Antigravity', cmd: 'agy', icon: '/icons/antigravity.svg', tint: '#3186ff', elapsed: '9h 41m', y: 160,
    wave: [0.7, 0.1, -0.6, -0.2, 0.5, 0.9, -0.3, -0.8] },
];

// Smooth periodic sparkline (Catmull-Rom → cubic Bézier) spanning two periods,
// so translating it by one period is seamless.
function wavePath(values: number[], amp: number) {
  const n = values.length;
  const step = LANE_W / n;
  const pt = (i: number) => [i * step, -values[((i % n) + n) % n] * amp] as const;
  let d = `M${pt(0).join(' ')}`;
  for (let i = 0; i < n * 2; i++) {
    const [x0, y0] = pt(i - 1), [x1, y1] = pt(i), [x2, y2] = pt(i + 1), [x3, y3] = pt(i + 2);
    const c1 = [x1 + (x2 - x0) / 6, y1 + (y2 - y0) / 6];
    const c2 = [x2 - (x3 - x1) / 6, y2 - (y3 - y1) / 6];
    d += `C${c1[0].toFixed(2)} ${c1[1].toFixed(2)} ${c2[0].toFixed(2)} ${c2[1].toFixed(2)} ${x2.toFixed(2)} ${y2.toFixed(2)}`;
  }
  return d;
}

export default function HeroLoop() {
  return (
    <svg className="hero-loop" viewBox={`0 0 ${W} ${H}`} role="img" aria-label="Codex, Claude Code and Antigravity sessions started in your Mac's terminal move to the cloud and keep working while the Mac sleeps, then reattach to the same sessions.">
      <defs>
        <pattern id="hl-grid" width="16" height="16" patternUnits="userSpaceOnUse">
          <circle className="hl-grid-dot" cx="1" cy="1" r=".9"/>
        </pattern>
        <radialGradient id="hl-grid-fade" cx="50%" cy="50%" r="55%">
          <stop offset="0" stopColor="#fff"/>
          <stop offset="1" stopColor="#000"/>
        </radialGradient>
        <mask id="hl-grid-mask"><rect width={W} height={H} fill="url(#hl-grid-fade)"/></mask>
        <linearGradient id="hl-lane-fade" x1="0" x2="1">
          <stop offset="0" stopColor="#fff" stopOpacity="0"/>
          <stop offset=".18" stopColor="#fff"/>
          <stop offset=".75" stopColor="#fff"/>
          <stop offset="1" stopColor="#fff" stopOpacity="0"/>
        </linearGradient>
        <mask id="hl-lane-mask"><rect x={LANE_X} y="0" width={LANE_W} height={H} fill="url(#hl-lane-fade)"/></mask>
        {agents.map(a => (
          <linearGradient key={a.cmd} id={`hl-area-${a.cmd}`} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0" stopColor={a.tint} stopOpacity=".22"/>
            <stop offset="1" stopColor={a.tint} stopOpacity="0"/>
          </linearGradient>
        ))}
        <clipPath id="hl-mac-clip"><rect x={MAC.x} y={MAC.y} width={MAC.w} height={MAC.h} rx="12"/></clipPath>
      </defs>

      <rect width={W} height={H} fill="url(#hl-grid)" mask="url(#hl-grid-mask)"/>

      {/* One shared connection; pulses run while the Mac is awake. */}
      <path className="hl-beam" d={`M${MAC.x + MAC.w} ${BEAM_Y}H${CLOUD.x}`}/>
      <g className="hl-beam-live">
        <path className="hl-beam-pulse hl-beam-glow" d={`M${MAC.x + MAC.w} ${BEAM_Y}H${CLOUD.x}`} pathLength={100}/>
        <path className="hl-beam-pulse" d={`M${MAC.x + MAC.w} ${BEAM_Y}H${CLOUD.x}`} pathLength={100}/>
      </g>

      {/* Your Mac: terminal window */}
      <g>
        <rect className="hl-window" x={MAC.x} y={MAC.y} width={MAC.w} height={MAC.h} rx="12"/>
        <circle className="hl-light hl-light-r" cx="36" cy="37" r="3.5"/>
        <circle className="hl-light hl-light-y" cx="48" cy="37" r="3.5"/>
        <circle className="hl-light hl-light-g" cx="60" cy="37" r="3.5"/>
        <text className="hl-window-title" x={MAC.x + MAC.w / 2} y="41" textAnchor="middle">Your Mac</text>
        <path className="hl-divider" d={`M${MAC.x} 52.5H${MAC.x + MAC.w}`}/>
        <g clipPath="url(#hl-mac-clip)">
          {agents.map((a, i) => (
            <g key={a.cmd} className={`hl-cmd hl-cmd-${i + 1}`}>
              <text className="hl-mono" x="36" y={80 + i * 22}><tspan className="hl-prompt">$</tspan> {a.cmd}</text>
              <rect className="hl-type-cover" x="50" y={68 + i * 22} width="70" height="16"/>
              <text className={`hl-chip hl-fly-${i + 1}`} x="234" y={80 + i * 22} textAnchor="end">→ cloud</text>
            </g>
          ))}
          <g className="hl-cmd hl-cmd-1"><g className="hl-cursor-move"><rect className="hl-cursor" x="51" y="69" width="7" height="14" rx="1.5"/></g></g>
          <text className="hl-status hl-status-1" x="36" y="158">✓ 3 sessions running in the cloud</text>
          <text className="hl-status hl-status-2" x="36" y="178">Safe to close your Mac</text>
          <text className="hl-mono hl-return" x="36" y="80">↺ reattached · 9h later</text>
          <g className="hl-sleep">
            <rect className="hl-sleep-veil" x={MAC.x} y="53" width={MAC.w} height={MAC.h - 33}/>
            <path className="hl-moon" d="M144.5 106a10 10 0 1 1-11-11.4 7.8 7.8 0 0 0 11 11.4Z"/>
            <text className="hl-sleep-text" x={MAC.x + MAC.w / 2} y="140" textAnchor="middle">Mac asleep</text>
          </g>
        </g>
      </g>

      {/* Cloud window */}
      <g>
        <rect className="hl-window" x={CLOUD.x} y={CLOUD.y} width={CLOUD.w} height={CLOUD.h} rx="12"/>
        <path className="hl-cloud-icon" d="M534.5 42.5h-9a5 5 0 0 1-.7-9.95 6.5 6.5 0 0 1 12.4 1.7 4.2 4.2 0 0 1-2.7 8.25Z"/>
        <text className="hl-window-head" x="546" y="41">Cloud</text>
        <rect className="hl-pill" x="672" y="29" width="54" height="17" rx="8.5"/>
        <circle className="hl-live hl-live-ring" cx="684" cy="37.5" r="3"/>
        <circle className="hl-live" cx="684" cy="37.5" r="3"/>
        <text className="hl-pill-text" x="716" y="41.5" textAnchor="end">24/7</text>
        <path className="hl-divider" d={`M${CLOUD.x} 52.5H${CLOUD.x + CLOUD.w}`}/>

        {agents.map((a, i) => (
          <g key={a.cmd}>
            <rect className="hl-tile" x="524" y={a.y - 13} width="26" height="26" rx="7"/>
            <image href={a.icon} x="530" y={a.y - 7} width="14" height="14"/>
            <rect className={`hl-tile-ring hl-fly-${i + 1}`} x="524" y={a.y - 13} width="26" height="26" rx="7"/>
            <text className="hl-agent" x="560" y={a.y - 2}>{a.name}</text>
            <circle className="hl-running" cx="563" cy={a.y + 9} r="2.5"/>
            <text className="hl-elapsed" x="570" y={a.y + 12.5}>{a.elapsed}</text>
          </g>
        ))}
        <g mask="url(#hl-lane-mask)">
          {agents.map(a => {
            const line = wavePath(a.wave, 7);
            return (
              <g key={a.cmd} transform={`translate(${LANE_X} ${a.y})`}>
                <g className="hl-stream">
                  <path d={`${line}L${LANE_W * 2} 12L0 12Z`} fill={`url(#hl-area-${a.cmd})`}/>
                  <path className="hl-wave" d={line} style={{ stroke: a.tint } as CSSProperties}/>
                </g>
              </g>
            );
          })}
        </g>
      </g>

      {/* Session tiles: x and y move on separate groups so each tile runs
          along the connection, then turns into its agent's row. */}
      {agents.map((a, i) => (
        <g key={a.cmd} transform={`translate(${MAC.x + MAC.w} ${BEAM_Y})`}>
          <g className={`hl-fly-x hl-fly-${i + 1}`}>
            <g className={`hl-fly-y hl-fly-${i + 1}`} style={{ '--hl-dy': `${a.y - BEAM_Y}px` } as CSSProperties}>
              <g className={`hl-token hl-fly-${i + 1}`}>
                <rect x="-13" y="-13" width="26" height="26" rx="7"/>
                <image href={a.icon} x="-7" y="-7" width="14" height="14"/>
              </g>
            </g>
          </g>
        </g>
      ))}
    </svg>
  );
}
