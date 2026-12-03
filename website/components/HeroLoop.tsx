import type { CSSProperties, ReactNode } from 'react';
import './hero-loop.css';

// Landing hero: Fennec sits in the center, running every agent around the
// clock, with four machines around it. Your screens (laptop, iPhone) sit on
// one side and your worker computers (Mac mini, a spare machine) on the
// other, in a dashed box marked Optional, since Fennec runs without them.
// Each machine has a two-lane link to Fennec: work goes out on one lane and
// results come back on the other. Two stories take turns, one
// 8-second round each: the laptop asks Fennec to build the iPhone app, gets
// an answer at once, and Fennec hands the build to the Mac mini, which
// reports back when it is done; then the laptop asks Fennec to compile the
// project and Fennec hands it to the spare machine the same way. Each round
// ends with Fennec sending the result to the laptop and the iPhone.
// Pure SVG + CSS keyframes (hero-loop.css).
//
// The scene is drawn twice from the same parts: a wide layout (screens left,
// workers right) and a tall one for phones (screens above, workers below), so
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
// start just outside it; badge is where its working/done badge sits. Story
// devices (all four) play the two story rounds in
// hero-loop.css instead of the generic cycle, so delay does not apply to them.
type Device = {
  key: string; name: string; delay: number; story?: boolean;
  hw: number; top: number; bottom: number; badge: Pt; shape: ReactNode;
};

// Messages shown in the stories, round by round and in order: the
// laptop asks, Fennec answers at once, Fennec hands the job to a worker, the
// worker reports back, Fennec passes the result to the laptop and iPhone.
// Each chip sits on top of the device that sends or receives it (chipAt);
// its timing is in hero-loop.css, where round b runs half a loop after
// round a.
const chips: { key: string; round: 'a' | 'b'; on: string; text: string; ok?: boolean }[] = [
  { key: 'ask', round: 'a', on: 'laptop', text: 'Build the iPhone app' },
  { key: 'ack', round: 'a', on: 'laptop', text: 'On it', ok: true },
  { key: 'job', round: 'a', on: 'mini', text: 'Build the iPhone app' },
  { key: 'done', round: 'a', on: 'mini', text: 'Build succeeded', ok: true },
  { key: 'notify', round: 'a', on: 'laptop', text: 'Build succeeded', ok: true },
  { key: 'notify', round: 'a', on: 'iphone', text: 'Build succeeded', ok: true },
  { key: 'ask', round: 'b', on: 'laptop', text: 'Compile the project' },
  { key: 'ack', round: 'b', on: 'laptop', text: 'On it', ok: true },
  { key: 'job', round: 'b', on: 'spare', text: 'Compile the project' },
  { key: 'done', round: 'b', on: 'spare', text: 'Compiled', ok: true },
  { key: 'notify', round: 'b', on: 'laptop', text: 'Compiled', ok: true },
  { key: 'notify', round: 'b', on: 'iphone', text: 'Compiled', ok: true },
];

const devices: Device[] = [
  // Mac mini seen slightly from above: top face, front with two USB-C ports
  // and a headphone jack on the left, status light on the right, recessed foot.
  { key: 'mini', name: 'Your Mac mini', delay: 0, story: true, hw: 28, top: -16, bottom: 10, badge: [28, -16], shape: <>
    <path className="hl-dev-foot" d="M-22 7H22V10Q22 10.5 21.5 10.5H-21.5Q-22 10.5-22 10Z"/>
    <path className="hl-dev-top" d="M-23-16H23Q25.5-16 26.6-13.6L28-9H-28L-26.6-13.6Q-25.5-16-23-16Z"/>
    <path className="hl-dev-body" d="M-28-9H28V4.5Q28 8 24.5 8H-24.5Q-28 8-28 4.5Z"/>
    <rect className="hl-dev-port" x="-22.5" y="-1.9" width="4.6" height="1.9" rx=".95"/>
    <rect className="hl-dev-port" x="-16.3" y="-1.9" width="4.6" height="1.9" rx=".95"/>
    <circle className="hl-dev-port" cx="-8.6" cy="-.95" r="1.05"/>
    <circle className="hl-led" cx="22.5" cy="-.95" r="1.3"/>
    <circle className="hl-led hl-led-on hl-blink" cx="22.5" cy="-.95" r="1.3"/>
  </> },
  { key: 'spare', name: 'Your spare machine', delay: 0, story: true, hw: 32, top: -21, bottom: 20, badge: [32, -21], shape: <>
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
  // The lid (hl-lid) folds down onto the base while the laptop sleeps each
  // round; the z's (hl-sleep) show over the closed laptop meanwhile.
  { key: 'laptop', name: 'Your laptop', delay: 0, story: true, hw: 38, top: -26, bottom: 20, badge: [30, -26], shape: <>
    <path className="hl-dev-body" d="M-38 13H38L35 18Q34 20 31 20H-31Q-34 20-35 18Z"/>
    <rect className="hl-dev-detail" x="-7" y="13" width="14" height="2" rx="1"/>
    <g className="hl-lid">
      <rect className="hl-dev-body" x="-30" y="-26" width="60" height="39" rx="4"/>
      <rect className="hl-dev-screen" x="-26" y="-22" width="52" height="31" rx="2"/>
      <text className="hl-dev-mono" x="-21" y="-11">› codex</text>
      <rect className="hl-dev-cursor" x="11.5" y="-17.5" width="3.5" height="7.5" rx=".6"/>
      <rect className="hl-dev-detail hl-work" x="-21" y="-5" width="34" height="2.5" rx="1.25"/>
      <rect className="hl-dev-detail hl-work hl-work-late" x="-21" y="1" width="24" height="2.5" rx="1.25"/>
    </g>
    <g className="hl-sleep">
      <text className="hl-z" x="16" y="5">z</text>
      <text className="hl-z hl-z-late" x="23" y="-3">z</text>
    </g>
  </> },
  { key: 'iphone', name: 'Your iPhone', delay: 0, story: true, hw: 14, top: -27, bottom: 27, badge: [14, -27], shape: <>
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
// optional: the dashed box around the worker computers, which marks them as
// optional: Fennec runs without them. It wraps the workers, their chips and
// their names.
type Box = { x: number; y: number; w: number; h: number };
type Layout = { viewBox: string; cloud: Pt; cloudLabel: boolean; place: Record<string, Place>; optional: Box };

const PANEL_W = 236;
const PANEL_H = 154;
const LANE_GAP = 2.5;

const layouts: Record<'wide' | 'tall', Layout> = {
  wide: {
    viewBox: '0 0 760 320', cloud: [380, 155], cloudLabel: true,
    place: {
      laptop: { at: [90, 95], side: 'left', dock: [262, 135] },
      iphone: { at: [90, 225], side: 'left', dock: [262, 175] },
      mini: { at: [670, 95], side: 'right', dock: [498, 135] },
      spare: { at: [670, 225], side: 'right', dock: [498, 175] },
    },
    optional: { x: 590, y: 30, w: 160, h: 248 },
  },
  tall: {
    viewBox: '0 0 380 462', cloud: [190, 230], cloudLabel: false,
    place: {
      laptop: { at: [110, 60], side: 'top', dock: [150, 153] },
      iphone: { at: [270, 60], side: 'top', dock: [230, 153] },
      mini: { at: [110, 400], side: 'bottom', dock: [150, 307] },
      spare: { at: [270, 400], side: 'bottom', dock: [230, 307] },
    },
    optional: { x: 36, y: 340, w: 308, h: 112 },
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
  // The bottom row of the tall layout shares one label line; the spare machine is the tallest.
  const below = y + (p.side === 'bottom' ? 20 : d.bottom);
  return (
    <g className={`hl-node${d.story ? ` hl-story-${d.key}` : ''}`} style={{ '--d': `${d.delay}s` } as CSSProperties}>
      <path className="hl-lane" d={out}/>
      <path className="hl-lane" d={back}/>
      <path className="hl-pulse hl-pulse-out" d={out} pathLength={100}/>
      <path className="hl-pulse hl-pulse-back" d={back} pathLength={100}/>
      <g transform={`translate(${x} ${y})`}>
        {d.shape}
        <Badge at={badge}/>
      </g>
      <text className="hl-label" x={x} y={above ? y - 37 : below + 18} textAnchor="middle">{d.name}</text>
    </g>
  );
}

// Drawn after the cloud panel so the dots sit on its edge, not under it.
function Docks({ d, p }: { d: Device; p: Place }) {
  const { outDock, backDock } = lanes(d, p);
  return (
    <g className={d.story ? `hl-story-${d.key}` : undefined} style={{ '--d': `${d.delay}s` } as CSSProperties}>
      <circle className="hl-dock hl-dock-out" cx={outDock[0]} cy={outDock[1]} r="2.6"/>
      <circle className="hl-dock hl-dock-back" cx={backDock[0]} cy={backDock[1]} r="2.6"/>
    </g>
  );
}

// Where a device's chips sit: just above it, or, in the tall layout's top
// row, whose name is above, just below it over the start of its link.
// Devices that share a row (same y) share one chip line, set by the row's
// tallest device, so chips shown together line up.
function chipAt(d: Device, p: Place, place: Record<string, Place>): Pt {
  const [x, y] = p.at;
  const row = devices.filter(v => place[v.key].at[1] === y);
  return p.side === 'top'
    ? [x, y + Math.max(...row.map(v => v.bottom)) + 19]
    : [x, y + Math.min(...row.map(v => v.top)) - 20];
}

// A message on top of a story device. Width follows the text at about 5.4 px a
// character, since the SVG is rendered on the server and cannot measure it.
function Chip({ at, text, cls, round, ok }: { at: Pt; text: string; cls: string; round: string; ok?: boolean }) {
  const w = Math.round(text.length * 5.4 + 16);
  return (
    <g className={`hl-chip hl-chip-${cls} hl-chip-${round}${ok ? ' hl-chip-ok' : ''}`} transform={`translate(${at[0]} ${at[1]})`}>
      <rect x={-w / 2} y="-7.5" width={w} height="15" rx="7.5"/>
      <text y="3.3" textAnchor="middle">{text}</text>
    </g>
  );
}

// The dashed box around the worker computers, with "Optional" set into its top
// edge on a patch of page background.
function OptionalGroup({ box: { x, y, w, h } }: { box: Box }) {
  const lw = 58;
  return (
    <g className="hl-optional">
      <rect className="hl-optional-box" x={x} y={y} width={w} height={h} rx="14"/>
      <rect className="hl-optional-gap" x={x + w / 2 - lw / 2} y={y - 7} width={lw} height="14"/>
      <text className="hl-optional-label" x={x + w / 2} y={y + 3.5} textAnchor="middle">Optional</text>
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
        <text className="hl-title" x="-80" y="-57.5">Fennec</text>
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
  const { viewBox, cloud, cloudLabel, place, optional } = layouts[layout];
  const id = (name: string) => `hl-${name}-${layout}`;
  return (
    <svg className={`hero-loop is-${layout}`} viewBox={viewBox} role="img" aria-label="Fennec in the center runs your agents around the clock. Your laptop asks Fennec to build the iPhone app and hears back at once; Fennec hands the build to your Mac mini, which reports back when it succeeds, and Fennec tells your laptop and iPhone. Next, your laptop asks Fennec to compile the project; Fennec hands it to your spare machine and tells your laptop and iPhone when it is compiled. The Mac mini and spare machine are optional.">
      <defs>
        <clipPath id={id('lane-clip')}><rect x={LANE_X} y="-40" width={LANE_VIEW} height="96"/></clipPath>
        <linearGradient id={id('horizon')} x1="0" x2="1">
          <stop className="hl-horizon-stop" offset="0" stopOpacity="0"/>
          <stop className="hl-horizon-stop" offset="1"/>
        </linearGradient>
      </defs>
      <OptionalGroup box={optional}/>
      {devices.map(d => <Node key={d.key} d={d} p={place[d.key]}/>)}
      <Cloud at={cloud} label={cloudLabel} id={id}/>
      {devices.map(d => <Docks key={d.key} d={d} p={place[d.key]}/>)}
      {chips.map(c => {
        const d = devices.find(v => v.key === c.on)!;
        return <Chip key={c.round + c.key + c.on} at={chipAt(d, place[d.key], place)} text={c.text} cls={c.key} round={c.round} ok={c.ok}/>;
      })}
    </svg>
  );
}

export default function HeroLoop() {
  return <><Scene layout="wide"/><Scene layout="tall"/></>;
}
