"use client";
import { useCallback, useEffect, useRef, useState } from "react";
import type { CSSProperties } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";

export type PersonaTile = { id: string; name: string; line: string };

const ADVANCE_MS = 2500;
const COPIES = 3;
const wrap = (i: number, n: number) => ((i % n) + n) % n;

// Horizontal, snap-to-card row of the eight personas of Your Year with
// Agents, in the 16Personalities / Spotify Listening Personality style. The list is
// rendered three times and the row rests in the middle copy; after any
// scroll settles outside it, the position jumps by one copy to the same
// card, so the row loops with no end. The active dot fills like a story
// progress bar and advances the row when full. Hover, focus or touch
// pause the fill; reduced motion leaves manual snap only.
export default function PersonaMarquee({ personas }: { personas: PersonaTile[] }) {
  const scroller = useRef<HTMLDivElement>(null);
  const pos = useRef(0);
  const reduce = useRef(false);
  const [active, setActive] = useState(0);
  const [arrived, setArrived] = useState(false);
  const [cycle, setCycle] = useState(0);
  const [auto, setAuto] = useState(false);
  const [paused, setPaused] = useState(false);
  const count = personas.length;

  const cardStep = () => {
    const el = scroller.current;
    const item = el?.querySelector("li");
    if (!el || !item) return 0;
    const style = getComputedStyle(el.querySelector("ul") as HTMLElement);
    const gap = parseFloat(style.columnGap || style.gap) || 0;
    return (item as HTMLElement).offsetWidth + gap;
  };

  // Move the resting index back into the middle copy without visible motion.
  const rebase = useCallback(() => {
    const el = scroller.current;
    const step = cardStep();
    if (!el || !step) return;
    const mid = wrap(pos.current, count) + count;
    // Shift by whole copies so an in-flight smooth scroll continues from the same view.
    if (mid !== pos.current) el.scrollLeft += (mid - pos.current) * step;
    pos.current = mid;
  }, [count]);

  const goTo = useCallback((index: number, instant = false) => {
    const el = scroller.current;
    const step = cardStep();
    if (!el || !step) return;
    pos.current = index;
    el.scrollTo({ left: index * step, behavior: instant || reduce.current ? "auto" : "smooth" });
    setActive(wrap(index, count));
    if (!instant && !reduce.current) setArrived(true);
    setCycle((c) => c + 1);
  }, [count]);

  useEffect(() => {
    const el = scroller.current;
    if (!el) return;
    reduce.current = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    const shot = new URLSearchParams(window.location.search).get("shot") === "mid";
    // Conductor is the third persona; ?shot=mid keeps the row still on it for screenshots.
    const start = shot ? Math.max(0, personas.findIndex((p) => p.id === "conductor")) : 0;
    requestAnimationFrame(() => goTo(count + start, true));
    setAuto(!shot && !reduce.current);
    if (shot) return;
    let timer = 0;
    const settle = () => {
      const step = cardStep();
      if (!step) return;
      pos.current = Math.round(el.scrollLeft / step);
      rebase();
      setActive(wrap(pos.current, count));
    };
    const onScroll = () => { window.clearTimeout(timer); timer = window.setTimeout(settle, 120); };
    const onResize = () => { el.scrollLeft = pos.current * cardStep(); };
    el.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("resize", onResize);
    return () => {
      window.clearTimeout(timer);
      el.removeEventListener("scroll", onScroll);
      window.removeEventListener("resize", onResize);
    };
  }, [count, goTo, personas, rebase]);

  // Hover, touch and focus each hold the row still; it resumes only when all end.
  const held = useRef({ hover: false, focus: false });
  const hold = (key: "hover" | "focus", on: boolean) => {
    held.current[key] = on;
    setPaused(held.current.hover || held.current.focus);
  };
  const nudge = (by: number) => { rebase(); goTo(pos.current + by); };
  const pick = (i: number) => { rebase(); goTo(count + i); };

  return (
    <section className="year-personas-section" aria-label="Personas in Your Year with Agents" onMouseEnter={() => hold("hover", true)} onMouseLeave={() => hold("hover", false)} onTouchStart={() => hold("hover", true)} onTouchEnd={() => hold("hover", false)} onFocus={() => hold("focus", true)} onBlur={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node | null)) hold("focus", false); }}>
      <div className="year-personas" ref={scroller}>
        <ul>
          {Array.from({ length: COPIES }, (_, copy) => personas.map((p, i) => (
            <li key={copy + "-" + p.id} className={arrived && active === i ? "is-active" : undefined} aria-hidden={copy === 1 ? undefined : true}>
              <img src={"/year/personas/" + p.id + ".webp"} width="320" height="320" alt="" draggable={false} />
              <h2>{p.name}</h2>
              <p>{p.line}</p>
            </li>
          )))}
        </ul>
      </div>
      <div className={"year-persona-nav" + (auto ? " auto" : "") + (paused ? " held" : "")} style={{ "--advance": ADVANCE_MS + "ms" } as CSSProperties}>
        <button type="button" className="year-persona-arrow" aria-label="Previous persona" onClick={() => nudge(-1)}><ChevronLeft size={18} aria-hidden/></button>
        <div className="year-persona-dots" role="tablist" aria-label="Personas">
        {personas.map((p, i) => (
          <button
            key={p.id}
            type="button"
            role="tab"
            aria-label={p.name}
            aria-selected={active === i}
            className={active === i ? "on" : undefined}
            onClick={() => pick(i)}
          >
            {active === i && <i key={cycle} aria-hidden onAnimationEnd={() => { rebase(); goTo(pos.current + 1); }}/>}
          </button>
        ))}
        </div>
        <button type="button" className="year-persona-arrow" aria-label="Next persona" onClick={() => nudge(1)}><ChevronRight size={18} aria-hidden/></button>
      </div>
    </section>
  );
}
