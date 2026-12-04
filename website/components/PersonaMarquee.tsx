"use client";
import { useCallback, useEffect, useRef, useState } from "react";

export type PersonaTile = { id: string; name: string; line: string };

const ADVANCE_MS = 4500;

// Horizontal, snap-to-card row of the eight Wrapped personas, in the
// 16Personalities / Spotify Listening Personality style. Auto-advance
// pauses on hover or touch; reduced motion leaves manual snap only.
export default function PersonaMarquee({ personas }: { personas: PersonaTile[] }) {
  const scroller = useRef<HTMLDivElement>(null);
  const paused = useRef(false);
  const reduce = useRef(false);
  const [active, setActive] = useState(0);
  const count = personas.length;

  const cardStep = () => {
    const el = scroller.current;
    const item = el?.querySelector("li");
    if (!el || !item) return 0;
    const style = getComputedStyle(el.querySelector("ul") as HTMLElement);
    const gap = parseFloat(style.columnGap || style.gap) || 0;
    return (item as HTMLElement).offsetWidth + gap;
  };

  const syncActive = useCallback(() => {
    const el = scroller.current;
    const step = cardStep();
    if (!el || !step) return;
    const i = Math.round(el.scrollLeft / step) % count;
    setActive((i + count) % count);
  }, [count]);

  const goTo = useCallback((index: number, instant = false) => {
    const el = scroller.current;
    const step = cardStep();
    if (!el || !step) return;
    const target = ((index % count) + count) % count;
    el.scrollTo({ left: target * step, behavior: instant ? "auto" : "smooth" });
    setActive(target);
  }, [count]);

  useEffect(() => {
    const el = scroller.current;
    if (!el) return;
    reduce.current = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    const shot = new URLSearchParams(window.location.search).get("shot") === "mid";
    if (shot) {
      // Conductor is the third persona; keep the row still for screenshots.
      const conductor = Math.max(0, personas.findIndex((p) => p.id === "conductor"));
      requestAnimationFrame(() => goTo(conductor, true));
      paused.current = true;
      return;
    }
    el.addEventListener("scroll", syncActive, { passive: true });
    return () => el.removeEventListener("scroll", syncActive);
  }, [goTo, personas, syncActive]);

  useEffect(() => {
    if (reduce.current) return;
    if (new URLSearchParams(window.location.search).get("shot") === "mid") return;
    const id = window.setInterval(() => {
      if (paused.current) return;
      const el = scroller.current;
      const step = cardStep();
      if (!el || !step) return;
      const at = Math.round(el.scrollLeft / step);
      const next = at + 1;
      if (next >= count) {
        el.scrollTo({ left: 0, behavior: "smooth" });
        setActive(0);
      } else {
        el.scrollTo({ left: next * step, behavior: "smooth" });
        setActive(next % count);
      }
    }, ADVANCE_MS);
    return () => window.clearInterval(id);
  }, [count]);

  const pause = () => { paused.current = true; };
  const resume = () => { if (!reduce.current) paused.current = false; };

  return (
    <section className="wrapped-personas-section" onMouseEnter={pause} onMouseLeave={resume} onTouchStart={pause} onTouchEnd={resume}>
      <div className="wrapped-personas" ref={scroller}>
        <ul>
          {personas.map((p) => (
            <li key={p.id}>
              <img src={"/wrapped/personas/" + p.id + ".webp"} width="320" height="320" alt="" draggable={false} />
              <h2>{p.name}</h2>
              <p>{p.line}</p>
            </li>
          ))}
        </ul>
      </div>
      <div className="wrapped-persona-dots" role="tablist" aria-label="Personas">
        {personas.map((p, i) => (
          <button
            key={p.id}
            type="button"
            role="tab"
            aria-label={p.name}
            aria-selected={active === i}
            className={active === i ? "on" : undefined}
            onClick={() => { pause(); goTo(i); }}
          />
        ))}
      </div>
    </section>
  );
}
