import type { CSSProperties } from 'react';
import './hero-loop.css';

// Five-second seamless loop for the landing hero: Codex, Claude Code and
// Antigravity are launched on the Mac as usual, each session hands off to the
// cloud over one shared connection, the lid closes while every agent's lane
// keeps streaming toward a fading horizon, an iPhone follows the same sessions,
// and the lid reopens on them. Pure SVG + CSS keyframes, so every element
// shares one clock.
//
// The scene is drawn twice from the same parts: a wide layout (Mac, iPhone and
// Cloud side by side) and a tall one for phones (Mac and iPhone above the
// Cloud), so text stays near its design size on a narrow screen. The tall
// layout moves whole groups with CSS (hero-loop.css, `.is-tall`) and only swaps
// the connection paths and the capsule flight.

// Each row's work stream advances exactly one period (LANE_WIDTH) per loop.
// The orange checkpoint is placed so it enters the lane as that agent's
// capsule lands (Codex at 23%, Claude Code at 32%, Antigravity at 41%).
const LANE_X = 582;
const LANE_WIDTH = 120;
type Block = [x: number, w: number, accent?: boolean];

// dy: where each capsule ends relative to its start in the wide layout;
// dyTall: the same for the tall layout, where the Cloud sits below the Mac.
type Agent = { name: string; cmd: string; icon: string; y: number; dy: number; dyTall: number; blocks: Block[] };
const agents: Agent[] = [
  { name: 'Codex', cmd: 'codex', icon: '/icons/codex-color.svg', y: 78, dy: -14, dyTall: 182,
    blocks: [[0, 20], [26, 26], [58, 10], [72, 8], [86, 12, true], [104, 10]] },
  { name: 'Claude Code', cmd: 'claude', icon: '/icons/claudecode-color.svg', y: 102, dy: 10, dyTall: 206,
    blocks: [[0, 14], [20, 30], [56, 14], [76, 12, true], [94, 18]] },
  { name: 'Antigravity', cmd: 'agy', icon: '/icons/antigravity.svg', y: 126, dy: 34, dyTall: 230,
    blocks: [[0, 24], [30, 12], [48, 11], [65, 12, true], [83, 30]] },
];

const layouts = {
  // Wide: Laptop, Cloud (moved 132 left in CSS), then iPhone (moved 322 right and
  // 31 up, so all three share one center line at y≈95).
  wide: { viewBox: '0 0 730 210', arc: 'M214 92Q290 3 357 102',
    phoneOut: 'M612 87H648', phoneOutHead: 'M644 83.5L648 87L644 90.5',
    phoneIn: 'M648 103H612', phoneInHead: 'M616 99.5L612 103L616 106.5', phoneLabel: [683, 196] },
  tall: { viewBox: '0 0 380 392', arc: 'M204 82C270 110 290 250 82 288',
    phoneOut: 'M316 200V153', phoneOutHead: 'M312.5 157L316 153L319.5 157',
    phoneIn: 'M326 153V200', phoneInHead: 'M322.5 196L326 200L329.5 196', phoneLabel: [321, 146] },
};
type Layout = keyof typeof layouts;

function LanePeriod({ offset, blocks }: { offset: number; blocks: Block[] }) {
  return (
    <g transform={`translate(${offset} 0)`}>
      {blocks.map(([x, w, accent]) => (
        <rect key={x} className={accent ? 'hl-block hl-block-accent' : 'hl-block'} x={x} y={-4} width={w} height={8} rx={2.5}/>
      ))}
    </g>
  );
}

function Scene({ layout }: { layout: Layout }) {
  const { viewBox, arc, phoneOut, phoneOutHead, phoneIn, phoneInHead, phoneLabel } = layouts[layout];
  const id = (name: string) => `hl-${name}-${layout}`;
  return (
    <svg className={`hero-loop is-${layout}`} viewBox={viewBox} role="img" aria-label="Codex, Claude Code and Antigravity sessions started on your Mac move to the cloud and keep running while the laptop sleeps; your iPhone follows them, and the Mac reopens on the same sessions.">
      <defs>
        <clipPath id={id('term-clip')}><rect x="40" y="34" width="160" height="104" rx="5"/></clipPath>
        <clipPath id={id('lane-clip')}><rect x={LANE_X} y="66" width={LANE_WIDTH} height="72"/></clipPath>
        <linearGradient id={id('horizon')} x1="0" x2="1">
          <stop className="hl-horizon-stop" offset="0" stopOpacity="0"/>
          <stop className="hl-horizon-stop" offset="1"/>
        </linearGradient>
      </defs>

      {/* Your laptop */}
      <g className="hl-mac">
        <g className="hl-lid">
          <rect className="hl-bezel" x="30" y="24" width="180" height="124" rx="9"/>
          <g clipPath={`url(#${id('term-clip')})`}>
            <rect className="hl-term" x="40" y="34" width="160" height="104"/>
            <circle className="hl-dot" cx="52" cy="46" r="3"/>
            <circle className="hl-dot" cx="62" cy="46" r="3"/>
            <circle className="hl-dot" cx="72" cy="46" r="3"/>
            {agents.map((a, i) => (
              <g key={a.cmd} className={`hl-cmd hl-cmd-${i + 1}`}>
                <text className="hl-mono" x="50" y={64 + i * 16}>$ {a.cmd}</text>
                <rect className="hl-type-cover" x="63" y={54 + i * 16} width="60" height="14"/>
              </g>
            ))}
            <g className="hl-cmd hl-cmd-1"><g className="hl-cursor-move"><rect className="hl-cursor" x="63.5" y="54" width="6.5" height="12" rx="1"/></g></g>
            <text className="hl-mono hl-line hl-line-handoff" x="50" y="114">↗ 3 agents in the cloud</text>
            <text className="hl-mono hl-line hl-line-close" x="50" y="130">✓ safe to close the lid</text>
            <text className="hl-mono hl-line hl-line-return" x="50" y="64">↺ reattached · 9h later</text>
          </g>
        </g>
        <path className="hl-base" d="M14 150H226L219 159Q216 163 211 163H29Q24 163 21 159Z"/>
        <rect className="hl-notch" x="104" y="150" width="32" height="3" rx="1.5"/>
        <text className="hl-zz hl-z1" x="132" y="134">z</text>
        <text className="hl-zz hl-z2" x="143" y="122">Z</text>
        <text className="hl-label" x="120" y="196" textAnchor="middle">Your Laptop</text>
      </g>

      {/* Your iPhone: wakes while the Mac sleeps and follows the same cloud sessions. */}
      {/* Two-way link: updates flow out to the iPhone, replies come back. */}
      <path className="hl-phone-link" d={phoneOut}/>
      <path className="hl-phone-link" d={phoneIn}/>
      <path className="hl-phone-arrow" d={phoneOutHead}/>
      <path className="hl-phone-arrow" d={phoneInHead}/>
      <path className="hl-phone-pulse" d={phoneOut} pathLength={100}/>
      <path className="hl-phone-pulse hl-phone-pulse-in" d={phoneIn} pathLength={100}/>
      <g className="hl-phone">
        <rect className="hl-phone-body" x="330" y="76" width="62" height="100" rx="12"/>
        <rect className="hl-phone-screen" x="334" y="80" width="54" height="92" rx="9"/>
        {/* Asleep: a quiet lock screen, never a black panel. */}
        <g className="hl-phone-lock">
          <text className="hl-phone-clock" x="361" y="113" textAnchor="middle">9:41</text>
          <text className="hl-phone-date" x="361" y="123" textAnchor="middle">1 December</text>
          <rect className="hl-phone-home" x="350" y="166" width="22" height="2" rx="1"/>
        </g>
        <g className="hl-phone-on">
          <rect className="hl-phone-lit" x="334" y="80" width="54" height="92" rx="9"/>
          <image href="/fennec.svg" x="339" y="91" width="9" height="9"/>
          <text className="hl-phone-head" x="351" y="98">3 running</text>
          {agents.map((a, i) => (
            <g key={a.cmd}>
              <image href={a.icon} x="339" y={108 + i * 15} width="9" height="9"/>
              <circle className="hl-running-dot" cx="353" cy={112.5 + i * 15} r="1.6"/>
              <rect className="hl-phone-bar" x="357" y={110.5 + i * 15} width={[26, 20, 24][i]} height="4" rx="2"/>
            </g>
          ))}
          <g className="hl-phone-toast">
            <rect x="336" y="151" width="50" height="15" rx="7.5"/>
            <text x="361" y="160.7" textAnchor="middle">✓ tests pass</text>
          </g>
        </g>
        <rect className="hl-phone-island" x="352" y="83" width="18" height="5" rx="2.5"/>
      </g>
      {/* Outside the moved phone group, so it shares the other labels' baseline. */}
      <text className="hl-label" x={phoneLabel[0]} y={phoneLabel[1]} textAnchor="middle">Your iPhone</text>

      {/* One shared connection carries every session. */}
      <path className="hl-arc" d={arc}/>
      <path className="hl-arc-trail" d={arc} pathLength={1}/>

      {/* Cloud */}
      <g className="hl-cloud">
        <rect className="hl-panel" x="452" y="14" width="290" height="166" rx="14"/>
        <path className="hl-cloud-icon" d="M476.5 46.5h-9a5 5 0 0 1-.7-9.95 6.5 6.5 0 0 1 12.4 1.7 4.2 4.2 0 0 1-2.7 8.25Z"/>
        <text className="hl-title" x="490" y="44">Cloud</text>
        <circle className="hl-live hl-live-ring" cx="690" cy="40" r="3.5"/>
        <circle className="hl-live" cx="690" cy="40" r="3.5"/>
        <text className="hl-meta" x="724" y="44" textAnchor="end">24/7</text>

        <rect className="hl-card" x="468" y="58" width="258" height="106" rx="10"/>
        {agents.map((a, i) => (
          <g key={a.cmd}>
            <rect className={`hl-row-flash hl-fly-${i + 1}`} x="474" y={a.y - 11} width="246" height="22" rx="6"/>
            <image href={a.icon} x="482" y={a.y - 7} width="14" height="14"/>
            <text className="hl-row" x="502" y={a.y + 4}>{a.name}</text>
            <rect className="hl-now" x={LANE_X - 1} y={a.y - 6} width="1.5" height="12" rx=".75"/>
            <circle className="hl-running-dot" cx="714" cy={a.y} r="2.5"/>
          </g>
        ))}
        <g clipPath={`url(#${id('lane-clip')})`}>
          {agents.map(a => (
            <g key={a.cmd} transform={`translate(${LANE_X} ${a.y})`}>
              <g className="hl-stream">
                <LanePeriod offset={0} blocks={a.blocks}/>
                <LanePeriod offset={LANE_WIDTH} blocks={a.blocks}/>
              </g>
            </g>
          ))}
          <rect x={LANE_X + LANE_WIDTH - 44} y="66" width="44" height="72" fill={`url(#${id('horizon')})`}/>
        </g>

        <text className="hl-caption hl-caption-live" x="482" y="152">Attached to your terminal</text>
        <text className="hl-caption hl-caption-away" x="482" y="152">Mac asleep · agents keep working</text>
        <text className="hl-label" x="597" y="196" textAnchor="middle">Cloud or self-hosted</text>
      </g>

      {/* Session capsules: outer group moves along x, inner along y, so together
          they trace the arc; each lands on its agent's row. */}
      <g className="hl-flights">
        {agents.map((a, i) => (
          <g key={a.cmd} transform="translate(214 92)">
            <g className={`hl-fly-x hl-fly-${i + 1}`}>
              <g className={`hl-fly-y hl-fly-${i + 1}`} style={{ '--hl-dy': `${a.dy}px`, '--hl-dy-tall': `${a.dyTall}px` } as CSSProperties}>
                <g className={`hl-capsule hl-fly-${i + 1}`}>
                  <rect x="-14" y="-14" width="28" height="28" rx="8"/>
                  <image href={a.icon} x="-9" y="-9" width="18" height="18"/>
                </g>
              </g>
            </g>
          </g>
        ))}
      </g>
    </svg>
  );
}

export default function HeroLoop() {
  return <><Scene layout="wide"/><Scene layout="tall"/></>;
}
