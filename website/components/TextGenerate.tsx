import type { CSSProperties } from 'react';

// Words fade in one after another, un-blurring as they appear: the Text
// Generate Effect from Aceternity UI (ui.aceternity.com), redone in plain CSS
// (fennec.css, .tg-word) so the site needs no animation library or client
// script. It plays once on load and is skipped under prefers-reduced-motion.
// delay is when the first word starts and step the gap between words, in ms.
export default function TextGenerate({ text, delay = 0, step = 80 }: { text: string; delay?: number; step?: number }) {
  return <>{text.split(' ').map((word, i) => <span key={i}>{i > 0 && ' '}<span className="tg-word" style={{ '--tg-delay': `${delay + i * step}ms` } as CSSProperties}>{word}</span></span>)}</>;
}
