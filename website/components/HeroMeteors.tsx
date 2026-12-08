import type { CSSProperties } from 'react';

// Meteors streaking across the first screen, after Aceternity UI's Meteors
// (ui.aceternity.com), redone in plain CSS (fennec.css, .hero-meteors) so the
// site needs no Tailwind or client script. Each meteor is a small amber head
// with an orange tail, sliding down and to the left at its own position,
// pace and delay. The positions come from a fixed seed, so the server and the
// browser render the same markup. Place it first inside a <main> that
// fennec.css positions (.hero-bg); it is decorative, so screen readers skip it.
const count = 28;

function seeded(seed: number) {
  return () => { seed = (seed * 1664525 + 1013904223) % 4294967296; return seed / 4294967296; };
}

const random = seeded(20261208);
const meteors = Array.from({ length: count }, () => ({
  left: (random() * 120 - 5).toFixed(1) + '%',
  top: (random() * 45 - 10).toFixed(1) + '%',
  delay: (random() * 8).toFixed(2) + 's',
  duration: (4 + random() * 7).toFixed(2) + 's',
}));

export default function HeroMeteors() {
  return <div className="hero-bg hero-meteors" aria-hidden="true">{meteors.map((m, i) =>
    <span key={i} style={{ left: m.left, top: m.top, animationDelay: m.delay, animationDuration: m.duration } as CSSProperties}/>
  )}</div>;
}
