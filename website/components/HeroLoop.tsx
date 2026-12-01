import './hero-loop.css';

// Five-second seamless loop for the landing hero: a session typed on the Mac
// hands off to the cloud, the lid closes, the cloud lane keeps streaming work
// toward a fading horizon, and the lid reopens on the same session. Pure
// SVG + CSS keyframes, so every element shares one clock and never drifts.

// One period of the cloud lane's work stream. The stream advances exactly one
// period per loop; the orange checkpoint enters the lane as the capsule lands.
const LANE_WIDTH = 230;
const blocks: Array<[x: number, w: number, accent?: boolean]> = [
  [0, 22], [28, 40], [74, 14], [94, 28], [128, 18, true], [152, 32], [190, 12], [208, 16],
];
const ticks = Array.from({ length: 10 }, (_, i) => i * 23);

function LanePeriod({ offset }: { offset: number }) {
  return (
    <g transform={`translate(${offset} 0)`}>
      {blocks.map(([x, w, accent]) => (
        <rect key={x} className={accent ? 'hl-block hl-block-accent' : 'hl-block'} x={x} y={-5} width={w} height={10} rx={3}/>
      ))}
      {ticks.map(x => <rect key={'t' + x} className="hl-tick" x={x} y={17} width={1} height={4}/>)}
    </g>
  );
}

export default function HeroLoop() {
  return (
    <svg className="hero-loop" viewBox="0 0 760 210" role="img" aria-labelledby="hero-loop-title">
      <title id="hero-loop-title">A coding session started on your Mac moves to the cloud and keeps running while the laptop sleeps, then reopens on the same session.</title>
      <defs>
        <clipPath id="hl-term-clip"><rect x="40" y="34" width="160" height="104" rx="5"/></clipPath>
        <clipPath id="hl-lane-clip"><rect x="482" y="92" width={LANE_WIDTH} height="44"/></clipPath>
        <linearGradient id="hl-horizon" x1="0" x2="1">
          <stop offset="0" stopColor="var(--hl-card-bg, #fff)" stopOpacity="0"/>
          <stop offset="1" stopColor="var(--hl-card-bg, #fff)"/>
        </linearGradient>
      </defs>

      {/* Your Mac */}
      <g className="hl-mac">
        <g className="hl-lid">
          <rect className="hl-bezel" x="30" y="24" width="180" height="124" rx="9"/>
          <g clipPath="url(#hl-term-clip)">
            <rect className="hl-term" x="40" y="34" width="160" height="104"/>
            <circle className="hl-dot" cx="52" cy="46" r="3"/>
            <circle className="hl-dot" cx="62" cy="46" r="3"/>
            <circle className="hl-dot" cx="72" cy="46" r="3"/>
            <g className="hl-prompt">
              <text className="hl-mono" x="50" y="76">$ fen codex</text>
              <rect className="hl-type-cover" x="64" y="64" width="110" height="16"/>
              <g className="hl-cursor-move"><rect className="hl-cursor" x="65" y="66" width="7" height="13" rx="1"/></g>
            </g>
            <text className="hl-mono hl-line hl-line-handoff" x="50" y="98">↗ running in the cloud</text>
            <text className="hl-mono hl-line hl-line-close" x="50" y="118">✓ safe to close the lid</text>
            <text className="hl-mono hl-line hl-line-return" x="50" y="76">↺ reattached · 9h later</text>
          </g>
        </g>
        <path className="hl-base" d="M14 150H226L219 159Q216 163 211 163H29Q24 163 21 159Z"/>
        <rect className="hl-notch" x="104" y="150" width="32" height="3" rx="1.5"/>
        <text className="hl-zz hl-z1" x="132" y="134">z</text>
        <text className="hl-zz hl-z2" x="143" y="122">Z</text>
        <text className="hl-label" x="120" y="196" textAnchor="middle">Your Mac</text>
      </g>

      {/* Handoff arc */}
      <path className="hl-arc" d="M214 92Q354 0 488 112"/>
      <path className="hl-arc-trail" d="M214 92Q354 0 488 112" pathLength={1}/>

      {/* Cloud */}
      <g className="hl-cloud">
        <rect className="hl-panel" x="452" y="14" width="290" height="166" rx="14"/>
        <path className="hl-cloud-icon" d="M476.5 46.5h-9a5 5 0 0 1-.7-9.95 6.5 6.5 0 0 1 12.4 1.7 4.2 4.2 0 0 1-2.7 8.25Z"/>
        <text className="hl-title" x="490" y="44">Cloud</text>
        <circle className="hl-live hl-live-ring" cx="690" cy="40" r="3.5"/>
        <circle className="hl-live" cx="690" cy="40" r="3.5"/>
        <text className="hl-meta" x="724" y="44" textAnchor="end">24/7</text>

        <rect className="hl-card" x="468" y="58" width="258" height="106" rx="10"/>
        <image href="/fennec.svg" x="482" y="69" width="16" height="16"/>
        <text className="hl-row" x="504" y="81">codex · refactor auth</text>
        <circle className="hl-running-dot" cx="664" cy="77" r="2.5"/>
        <text className="hl-running" x="712" y="81" textAnchor="end">running</text>

        <g clipPath="url(#hl-lane-clip)">
          <g transform="translate(482 112)">
            <g className="hl-stream">
              <LanePeriod offset={0}/>
              <LanePeriod offset={LANE_WIDTH}/>
            </g>
          </g>
          <rect x="632" y="92" width="80" height="44" fill="url(#hl-horizon)"/>
        </g>
        <rect className="hl-now" x="481" y="103" width="1.5" height="18" rx=".75"/>

        <text className="hl-caption hl-caption-live" x="482" y="152">Attached to your terminal</text>
        <text className="hl-caption hl-caption-away" x="482" y="152">Mac asleep · agent keeps working</text>
        <text className="hl-label" x="597" y="196" textAnchor="middle">Cloud or self-hosted · always on</text>
      </g>

      {/* Session capsule: outer group moves along x, inner along y, so together they trace the arc. */}
      <g transform="translate(214 92)">
        <g className="hl-fly-x">
          <g className="hl-fly-y">
            <g className="hl-capsule">
              <rect x="-15" y="-15" width="30" height="30" rx="8"/>
              <image href="/fennec.svg" x="-10" y="-10" width="20" height="20"/>
            </g>
          </g>
        </g>
      </g>
    </svg>
  );
}
