"use client";
import { useEffect } from "react";

// A glowing arc on card borders that points at the cursor, after Aceternity
// UI's Glowing Effect (ui.aceternity.com), redone as one pointer listener
// plus CSS (fennec.css, "Glowing cards") so the site needs no extra
// package. As the pointer comes within `reach` px of a card, the card's
// --glow-active rises from 0 to 1 and --glow-angle aims the arc at the
// pointer. It only runs where there is a hovering pointer; touch screens see
// plain cards.
// Renders nothing: it decorates the elements matching `selector` on the page,
// the same list fennec.css styles.
const selector = ".benefit-proof, .permission-showcase, .mobile-stage, .setup-costs, .plan";
const reach = 80;

export default function GlowingCards() {
  useEffect(() => {
    if (!matchMedia("(hover: hover) and (pointer: fine)").matches) return;
    const cards = [...document.querySelectorAll<HTMLElement>(selector)];
    let x = -1e5, y = -1e5, frame = 0;
    const update = () => {
      frame = 0;
      for (const card of cards) {
        const r = card.getBoundingClientRect();
        const outside = Math.max(0, r.left - x, x - r.right, r.top - y, y - r.bottom);
        const active = Math.max(0, 1 - outside / reach);
        card.style.setProperty("--glow-active", active.toFixed(3));
        if (active > 0) {
          const angle = Math.atan2(x - (r.left + r.width / 2), (r.top + r.height / 2) - y) * 180 / Math.PI;
          card.style.setProperty("--glow-angle", angle.toFixed(1) + "deg");
        }
      }
    };
    const schedule = () => { if (!frame) frame = requestAnimationFrame(update); };
    const move = (e: PointerEvent) => { x = e.clientX; y = e.clientY; schedule(); };
    const leave = () => { x = y = -1e5; schedule(); };
    addEventListener("pointermove", move, { passive: true });
    addEventListener("scroll", schedule, { passive: true });
    document.documentElement.addEventListener("pointerleave", leave);
    return () => {
      cancelAnimationFrame(frame);
      removeEventListener("pointermove", move);
      removeEventListener("scroll", schedule);
      document.documentElement.removeEventListener("pointerleave", leave);
    };
  }, []);
  return null;
}
