"use client";
import { useEffect, useRef, useState } from "react";
import type { CSSProperties } from "react";

export type PersonaTile = { id: string; name: string; line: string };
export type RecapCard = { id: string; src: string; alt: string };

const ADVANCE_MS = 3200;
// The generated sample cards (public/year/*.webp) are a Conductor year.
const SAMPLE_PERSONA = "conductor";

// Cards that differ by persona; a persona's own copies live in /year/<id>/.
// Tokens is one of them because a solo persona's card does not say "crew";
// the token total is the same in every sample year, since a persona does not
// depend on how much anyone used their agents. Words and notes are shared.
const PERSONA_CARDS: Record<string, string> = { tokens: "tokens", persona: "persona", rhythm: "rhythm", crew: "crew", models_by_agent: "by-agent models" };

const art = (id: string) => "/year/personas/" + id + ".webp";
const article = (name: string) => (/^[aeiou]/i.test(name) ? "an" : "a");

// Persona lineup plus the sample recap it drives. All eight personas stand in
// one row with one in the spotlight; its name and line show in a fixed slot
// below. The spotlight walks the row until the visitor hovers, focuses or
// taps a persona, then it stays where they put it. The recap's subtitle and persona
// card follow the spotlight.
export default function YearPersonas({ personas, cards, sampled }: { personas: PersonaTile[]; cards: RecapCard[]; sampled: string[] }) {
  const [active, setActive] = useState(SAMPLE_PERSONA);
  const touched = useRef(false);
  const visible = useRef(true);
  const row = useRef<HTMLUListElement>(null);

  useEffect(() => {
    const el = row.current;
    if (!el || typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver(([entry]) => { visible.current = entry.isIntersecting; }, { threshold: 0.6 });
    io.observe(el);
    return () => io.disconnect();
  }, []);

  useEffect(() => {
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    const timer = window.setInterval(() => {
      if (touched.current || !visible.current || document.hidden) return;
      setActive((current) => personas[(personas.findIndex((p) => p.id === current) + 1) % personas.length].id);
    }, ADVANCE_MS);
    return () => window.clearInterval(timer);
  }, [personas]);

  const shown = personas.find((p) => p.id === active) ?? personas[0];

  const pick = (id: string) => {
    touched.current = true;
    setActive(id);
  };

  // The card as this persona's year shows it, or null to keep the Conductor one.
  const own = (card: RecapCard) => {
    if (shown.id === SAMPLE_PERSONA || !PERSONA_CARDS[card.id] || !sampled.includes(shown.id)) return null;
    return { src: card.src.replace("/year/", "/year/" + shown.id + "/"), alt: "Sample " + PERSONA_CARDS[card.id] + " card from " + article(shown.name) + " " + shown.name + " year" };
  };

  return <>
    <p className="year-personas-lead">Your recap names your persona. Which one are you?</p>
    <section className="year-lineup" aria-label="Personas in Your Year with Agents">
      <ul ref={row}>
        {personas.map((p) => (
          <li key={p.id}>
            <button type="button" aria-pressed={active === p.id} onPointerEnter={(e) => { if (e.pointerType === "mouse") pick(p.id); }} onFocus={() => pick(p.id)} onClick={() => pick(p.id)}>
              <span className="year-lineup-art"><img src={art(p.id)} width="320" height="320" alt="" draggable={false}/></span>
              <span className="year-lineup-ground" aria-hidden/>
              <span className="year-lineup-name">{p.name}</span>
            </button>
          </li>
        ))}
      </ul>
      <div className="year-lineup-detail" aria-live="polite">
        <div key={active}>
          <h2>{shown.name}</h2>
          <p>{shown.line}</p>
        </div>
        <p className="year-lineup-guess">Big year or small, one of these is you. <a href="#year-get">Get your recap</a></p>
      </div>
    </section>

    <section className="year-recap">
      <p className="year-recap-lead">This is your recap.</p>
      <p className="year-recap-sub">A sample year from {article(shown.name)} {shown.name}. Demo numbers, not a real person.</p>
      <ul className="year-cards" style={{ "--n": cards.length } as CSSProperties}>
        {cards.map((card, i) => (
          <li key={card.id} style={{ "--i": i } as CSSProperties}>
            {own(card) ? (
              <img key={shown.id} className={card.id === "persona" ? "year-card-swap" : "year-card-fade"} src={own(card)!.src} width="720" height="1280" alt={own(card)!.alt}/>
            ) : card.id === "persona" && shown.id !== SAMPLE_PERSONA ? (
              // Stand-in until this persona has its own generated cards.
              <div className="year-card-standin" key={shown.id} role="img" aria-label={"Sample persona card: Alex, you're the " + shown.name}>
                <span className="year-card-standin-label"><i>07</i> / YOUR TITLE</span>
                <img src={art(shown.id)} width="320" height="320" alt="" draggable={false}/>
                <span className="year-card-standin-you"><b>Alex,</b> you&rsquo;re the</span>
                <strong>{shown.name}</strong>
                <span className="year-card-standin-line">{shown.line}</span>
              </div>
            ) : (
              <img className={card.id === "persona" ? "year-card-swap" : undefined} src={card.src} width="720" height="1280" alt={card.alt}/>
            )}
          </li>
        ))}
      </ul>
    </section>
  </>;
}
