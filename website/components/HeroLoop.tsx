import type { CSSProperties, ReactNode } from 'react';
import './hero-loop.css';

// Landing hero: Fennec Cloud sits in the center, running every agent around
// the clock, with six machines around it. Worker computers (Mac mini, Windows
// PC, Linux build box) sit on one side and your screens (laptop, iPad, iPhone)
// on the other. Each machine has a two-lane link to the cloud: work goes out
// on one lane and results come back on the other. Each link runs the same
// 6-second cycle, offset by one second per machine, so traffic never stops.
// Pure SVG + CSS keyframes (hero-loop.css).
//
// The scene is drawn twice from the same parts: a wide layout (workers left,
// screens right) and a tall one for phones (workers above, screens below), so
// text stays near its design size on a narrow screen.

type Pt = [x: number, y: number];

// Cloud agent lanes: each row's work stream advances one period per loop.
const LANE_X = 10;
const LANE_VIEW = 76;
const LANE_PERIOD = 120;
type Block = [x: number, w: number, accent?: boolean];
const agents: { name: string; icon: string; blocks: Block[] }[] = [
  { name: 'Codex', icon: '/icons/codex-color.svg', blocks: [[0, 20], [26, 26], [58, 10], [72, 8], [86, 12, true], [104, 10]] },
  { name: 'Claude Code', icon: '/icons/claudecode-color.svg', blocks: [[0, 14], [20, 30], [56, 14], [76, 12, true], [94, 18]] },
  { name: 'Antigravity', icon: '/icons/antigravity.svg', blocks: [[0, 24], [30, 12], [48, 11], [65, 12, true], [83, 30]] },
];

// Each device is drawn around (0, 0). hw/top/bottom give its extent, so links
// start just outside it; badge is where its working/done badge sits.
type Device = {
  key: string; name: string; role: string; delay: number;
  hw: number; top: number; bottom: number; badge: Pt; shape: ReactNode;
};

const devices: Device[] = [
  { key: 'mini', name: 'Your Mac mini', role: 'iOS & macOS builds', delay: 0, hw: 30, top: -11, bottom: 11, badge: [30, -11], shape: <>
    <rect className="hl-dev-body" x="-30" y="-11" width="60" height="22" rx="7"/>
    <path className="hl-dev-line" d="M-25 5H25"/>
    <circle className="hl-led" cx="22" cy="-2" r="1.6"/>
    <circle className="hl-led hl-led-on hl-blink" cx="22" cy="-2" r="1.6"/>
  </> },
  { key: 'pc', name: 'Your PC', role: 'Windows', delay: -2, hw: 32, top: -26, bottom: 25, badge: [32, -26], shape: <>
    <rect className="hl-dev-body" x="-32" y="-26" width="64" height="40" rx="4"/>
    <rect className="hl-dev-screen" x="-28" y="-22" width="56" height="32" rx="2"/>
    <g className="hl-dev-mark">
      <rect x="-6" y="-16" width="5.5" height="5.5" rx=".6"/><rect x=".5" y="-16" width="5.5" height="5.5" rx=".6"/>
      <rect x="-6" y="-9.5" width="5.5" height="5.5" rx=".6"/><rect x=".5" y="-9.5" width="5.5" height="5.5" rx=".6"/>
    </g>
    <rect className="hl-dev-detail" x="-17" y="1" width="34" height="2.5" rx="1.25"/>
    <rect className="hl-progress" x="-17" y="1" width="34" height="2.5" rx="1.25"/>
    <path className="hl-dev-body" d="M-5 14L-7 21H7L5 14Z"/>
    <rect className="hl-dev-body" x="-14" y="21" width="28" height="3.5" rx="1.75"/>
  </> },
  { key: 'linux', name: 'Your Linux box', role: 'Compiling', delay: -4, hw: 32, top: -21, bottom: 20, badge: [32, -21], shape: <>
    <rect className="hl-dev-body" x="-32" y="-21" width="64" height="18" rx="3"/>
    <rect className="hl-dev-body" x="-32" y="2" width="64" height="18" rx="3"/>
    <path className="hl-dev-line" d="M-26-16V-8M-22-16V-8M-18-16V-8M-26 7V15M-22 7V15M-18 7V15"/>
    <rect className="hl-dev-detail" x="-11" y="-13.25" width="27" height="2.5" rx="1.25"/>
    <rect className="hl-progress" x="-11" y="-13.25" width="27" height="2.5" rx="1.25"/>
    <rect className="hl-dev-detail" x="-11" y="9.75" width="27" height="2.5" rx="1.25"/>
    <rect className="hl-progress hl-progress-late" x="-11" y="9.75" width="27" height="2.5" rx="1.25"/>
    <circle className="hl-led" cx="24" cy="-12" r="1.6"/><circle className="hl-led" cx="24" cy="11" r="1.6"/>
    <circle className="hl-led hl-led-on hl-blink" cx="24" cy="-12" r="1.6"/>
    <circle className="hl-led hl-led-on hl-blink hl-blink-late" cx="24" cy="11" r="1.6"/>
  </> },
  { key: 'laptop', name: 'Your laptop', role: 'Terminal & editor', delay: -1, hw: 38, top: -26, bottom: 20, badge: [30, -26], shape: <>
    <rect className="hl-dev-body" x="-30" y="-26" width="60" height="39" rx="4"/>
    <rect className="hl-dev-screen" x="-26" y="-22" width="52" height="31" rx="2"/>
    <text className="hl-dev-mono" x="-21" y="-11">› fen</text>
    <rect className="hl-dev-cursor" x="1" y="-17.5" width="3.5" height="7.5" rx=".6"/>
    <rect className="hl-dev-detail hl-work" x="-21" y="-5" width="34" height="2.5" rx="1.25"/>
    <rect className="hl-dev-detail hl-work hl-work-late" x="-21" y="1" width="24" height="2.5" rx="1.25"/>
    <path className="hl-dev-body" d="M-38 13H38L35 18Q34 20 31 20H-31Q-34 20-35 18Z"/>
    <rect className="hl-dev-detail" x="-7" y="13" width="14" height="2" rx="1"/>
  </> },
  { key: 'ipad', name: 'Your iPad', role: 'Every session at a glance', delay: -3, hw: 31, top: -22, bottom: 22, badge: [31, -22], shape: <>
    <rect className="hl-dev-body" x="-31" y="-22" width="62" height="44" rx="6"/>
    <rect className="hl-dev-screen" x="-27" y="-18" width="54" height="36" rx="3"/>
    <rect className="hl-row-hi hl-work" x="-25" y="-15.5" width="50" height="8" rx="2"/>
    {[-11.5, -1.5, 8.5].map((y, i) => <g key={y}>
      <circle className="hl-running-dot" cx="-20" cy={y} r="1.8"/>
      <rect className="hl-dev-detail" x="-15" y={y - 1.5} width={[32, 24, 28][i]} height="3" rx="1.5"/>
    </g>)}
  </> },
  { key: 'iphone', name: 'Your iPhone', role: 'Reply anywhere', delay: -5, hw: 14, top: -27, bottom: 27, badge: [14, -27], shape: <>
    <rect className="hl-dev-body" x="-14" y="-27" width="28" height="54" rx="7"/>
    <rect className="hl-dev-screen" x="-11" y="-24" width="22" height="48" rx="5"/>
    <rect className="hl-island" x="-4" y="-21.5" width="8" height="2.6" rx="1.3"/>
    <rect className="hl-dev-detail" x="-8" y="-13" width="13" height="5" rx="2.5"/>
    <rect className="hl-bubble-out" x="-3" y="-5" width="11" height="5" rx="2.5"/>
    <rect className="hl-dev-detail hl-work" x="-8" y="3" width="15" height="5" rx="2.5"/>
  </> },
];

// Placement per layout: where each device sits, which way its link leaves it,
// and where the link docks on the cloud panel.
type Side = 'left' | 'right' | 'top' | 'bottom';
type Place = { at: Pt; side: Side; dock: Pt };
type Layout = { viewBox: string; cloud: Pt; cloudLabel: boolean; place: Record<string, Place> };

const PANEL_W = 236;
const PANEL_H = 154;
const LANE_GAP = 2.5;

const layouts: Record<'wide' | 'tall', Layout> = {
  wide: {
    viewBox: '0 0 760 320', cloud: [380, 155], cloudLabel: true,
    place: {
      mini: { at: [90, 48], side: 'left', dock: [262, 125] },
      pc: { at: [90, 150], side: 'left', dock: [262, 155] },
      linux: { at: [90, 258], side: 'left', dock: [262, 185] },
      laptop: { at: [670, 48], side: 'right', dock: [498, 125] },
      ipad: { at: [670, 150], side: 'right', dock: [498, 155] },
      iphone: { at: [670, 258], side: 'right', dock: [498, 185] },
    },
  },
  tall: {
    viewBox: '0 0 380 462', cloud: [190, 230], cloudLabel: false,
    place: {
      mini: { at: [66, 60], side: 'top', dock: [130, 153] },
      pc: { at: [190, 60], side: 'top', dock: [190, 153] },
      linux: { at: [314, 60], side: 'top', dock: [250, 153] },
      laptop: { at: [66, 400], side: 'bottom', dock: [130, 307] },
      ipad: { at: [190, 400], side: 'bottom', dock: [190, 307] },
      iphone: { at: [314, 400], side: 'bottom', dock: [250, 307] },
    },
  },
};

// The two lanes of one link, as smooth S-curves. `out` runs cloud → device,
// `back` runs device → cloud, so both pulses use the same forward keyframes.
function lanes(d: Device, p: Place) {
  const [x, y] = p.at;
  const [dx, dy] = p.dock;
  const o = LANE_GAP;
  if (p.side === 'left' || p.side === 'right') {
    const ex = p.side === 'left' ? x + d.hw + 8 : x - d.hw - 8;
    const mx = (ex + dx) / 2;
    return {
      out: `M${dx} ${dy - o}C${mx} ${dy - o} ${mx} ${y - o} ${ex} ${y - o}`,
      back: `M${ex} ${y + o}C${mx} ${y + o} ${mx} ${dy + o} ${dx} ${dy + o}`,
      outDock: [dx, dy - o] as Pt, backDock: [dx, dy + o] as Pt,
    };
  }
  const ey = p.side === 'top' ? y + d.bottom + 8 : y + d.top - 8;
  const my = (ey + dy) / 2;
  return {
    out: `M${dx - o} ${dy}C${dx - o} ${my} ${x - o} ${my} ${x - o} ${ey}`,
    back: `M${x + o} ${ey}C${x + o} ${my} ${dx + o} ${my} ${dx + o} ${dy}`,
    outDock: [dx - o, dy] as Pt, backDock: [dx + o, dy] as Pt,
  };
}

function Badge({ at }: { at: Pt }) {
  return (
    <g transform={`translate(${at[0]} ${at[1]})`}>
      <g className="hl-badge-work">
        <circle className="hl-badge-ring" r="5.5"/>
        <circle className="hl-badge-spin" r="2.8" pathLength={100}/>
      </g>
      <g className="hl-badge-done">
        <circle className="hl-badge-ok" r="5.5"/>
        <path className="hl-badge-check" d="M-2.4.2-.7 1.9 2.5-1.6"/>
      </g>
    </g>
  );
}

function Node({ d, p }: { d: Device; p: Place }) {
  const { out, back } = lanes(d, p);
  const [x, y] = p.at;
  // Wide layout: badges on the left column sit on the outer edge, away from the link.
  const badge: Pt = p.side === 'left' ? [-d.badge[0], d.badge[1]] : d.badge;
  const above = p.side === 'top';
  // The bottom row of the tall layout shares one label line; the iPhone is the tallest.
  const below = y + (p.side === 'bottom' ? 27 : d.bottom);
  return (
    <g className={`hl-node hl-node-${d.key}`} style={{ '--d': `${d.delay}s` } as CSSProperties}>
      <path className="hl-lane" d={out}/>
      <path className="hl-lane" d={back}/>
      <path className="hl-pulse hl-pulse-out" d={out} pathLength={100}/>
      <path className="hl-pulse hl-pulse-back" d={back} pathLength={100}/>
      <g transform={`translate(${x} ${y})`}>
        {d.shape}
        <Badge at={badge}/>
      </g>
      <text className="hl-label" x={x} y={above ? y - 49 : below + 17} textAnchor="middle">{d.name}</text>
      <text className="hl-role" x={x} y={above ? y - 36 : below + 30} textAnchor="middle">{d.role}</text>
    </g>
  );
}

// Drawn after the cloud panel so the dots sit on its edge, not under it.
function Docks({ d, p }: { d: Device; p: Place }) {
  const { outDock, backDock } = lanes(d, p);
  return (
    <g style={{ '--d': `${d.delay}s` } as CSSProperties}>
      <circle className="hl-dock hl-dock-out" cx={outDock[0]} cy={outDock[1]} r="2.6"/>
      <circle className="hl-dock hl-dock-back" cx={backDock[0]} cy={backDock[1]} r="2.6"/>
    </g>
  );
}

function LanePeriod({ offset, blocks }: { offset: number; blocks: Block[] }) {
  return (
    <g transform={`translate(${offset} 0)`}>
      {blocks.map(([x, w, accent]) => (
        <rect key={x} className={accent ? 'hl-block hl-block-accent' : 'hl-block'} x={x} y={-3.5} width={w} height={7} rx={2.5}/>
      ))}
    </g>
  );
}

function Cloud({ at, label, id }: { at: Pt; label: boolean; id: (n: string) => string }) {
  const rows = [-18, 8, 34];
  return (
    <g className="hl-cloud" transform={`translate(${at[0]} ${at[1]})`}>
      <rect className="hl-panel" x={-PANEL_W / 2} y={-PANEL_H / 2} width={PANEL_W} height={PANEL_H} rx="12"/>
      {/* Nudge the contents down so the margins above the title and below the card match. */}
      <g transform="translate(0 7)">
        <image href="/fennec.svg" x="-104" y="-71" width="18" height="18"/>
        <text className="hl-title" x="-80" y="-57.5">Fennec Cloud</text>
        <circle className="hl-live hl-live-ring" cx="70" cy="-62" r="3.5"/>
        <circle className="hl-live" cx="70" cy="-62" r="3.5"/>
        <text className="hl-meta" x="105" y="-58" textAnchor="end">24/7</text>

        <rect className="hl-card" x="-106" y="-40" width="212" height="96" rx="6"/>
        {agents.map((a, i) => (
          <g key={a.name}>
            <image href={a.icon} x="-96" y={rows[i] - 7} width="14" height="14"/>
            <text className="hl-row" x="-76" y={rows[i] + 4}>{a.name}</text>
            <circle className="hl-running-dot" cx="94" cy={rows[i]} r="2.5"/>
          </g>
        ))}
        <g clipPath={`url(#${id('lane-clip')})`}>
          {agents.map((a, i) => (
            <g key={a.name} transform={`translate(${LANE_X} ${rows[i]})`}>
              <g className="hl-stream">
                <LanePeriod offset={0} blocks={a.blocks}/>
                <LanePeriod offset={LANE_PERIOD} blocks={a.blocks}/>
              </g>
            </g>
          ))}
          <rect x={LANE_X + LANE_VIEW - 30} y="-40" width="30" height="96" fill={`url(#${id('horizon')})`}/>
        </g>
      </g>
      {label && <text className="hl-label hl-label-muted" x="0" y={PANEL_H / 2 + 20} textAnchor="middle">Cloud or self-hosted</text>}
    </g>
  );
}

function Scene({ layout }: { layout: 'wide' | 'tall' }) {
  const { viewBox, cloud, cloudLabel, place } = layouts[layout];
  const id = (name: string) => `hl-${name}-${layout}`;
  return (
    <svg className={`hero-loop is-${layout}`} viewBox={viewBox} role="img" aria-label="Fennec Cloud in the center runs your agents around the clock. Your Mac mini, Windows PC and Linux build box take work from it and send results back; your laptop, iPad and iPhone stay in sync with the same sessions, in both directions.">
      <defs>
        <clipPath id={id('lane-clip')}><rect x={LANE_X} y="-40" width={LANE_VIEW} height="96"/></clipPath>
        <linearGradient id={id('horizon')} x1="0" x2="1">
          <stop className="hl-horizon-stop" offset="0" stopOpacity="0"/>
          <stop className="hl-horizon-stop" offset="1"/>
        </linearGradient>
      </defs>
      {devices.map(d => <Node key={d.key} d={d} p={place[d.key]}/>)}
      <Cloud at={cloud} label={cloudLabel} id={id}/>
      {devices.map(d => <Docks key={d.key} d={d} p={place[d.key]}/>)}
    </svg>
  );
}

export default function HeroLoop() {
  return <><Scene layout="wide"/><Scene layout="tall"/></>;
}
