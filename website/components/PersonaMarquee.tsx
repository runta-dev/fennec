"use client";
import { useEffect, useRef } from "react";

export type PersonaTile = { id: string; name: string; line: string };

const SPEED_PX_PER_SEC = 30;
const COPIES = 2;

// Continuous constant-speed marquee of the eight personas of Your Year with
// Agents. The list renders twice (second copy aria-hidden) and loops via a
// CSS translateX(-50%) animation whose duration is computed from half the
// track width. Hover or focus pauses it; reduced motion leaves a plain
// swipeable row.
export default function PersonaMarquee({ personas }: { personas: PersonaTile[] }) {
  const track = useRef<HTMLUListElement>(null);

  useEffect(() => {
    const el = track.current;
    if (!el) return;
    const syncDuration = () => {
      const distance = el.scrollWidth / COPIES;
      if (distance > 0) {
        el.style.setProperty("--marquee-duration", `${(distance / SPEED_PX_PER_SEC).toFixed(2)}s`);
      }
    };
    syncDuration();
    const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(syncDuration) : null;
    ro?.observe(el);
    window.addEventListener("resize", syncDuration);
    return () => {
      ro?.disconnect();
      window.removeEventListener("resize", syncDuration);
    };
  }, [personas.length]);

  return (
    <section className="year-personas-section" aria-label="Personas in Your Year with Agents">
      <div className="year-personas" tabIndex={0}>
        <ul ref={track}>
          {Array.from({ length: COPIES }, (_, copy) => personas.map((p) => (
            <li key={copy + "-" + p.id} data-persona={p.id} aria-hidden={copy === 1 ? true : undefined}>
              <img src={"/year/personas/" + p.id + ".webp"} width="320" height="320" alt="" draggable={false} />
              <h2>{p.name}</h2>
              <p>{p.line}</p>
            </li>
          )))}
        </ul>
      </div>
    </section>
  );
}
