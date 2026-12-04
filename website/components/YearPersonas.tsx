"use client";
import { useEffect, useRef, useState } from "react";
import type { CSSProperties } from "react";

export type PersonaTile = { id: string; name: string; line: string; set: string; rest: string };
export type RecapCard = { id: string; src: string; alt: string };

const ADVANCE_MS = 3200;
// The generated sample cards (public/year/*.webp) are a Conductor year.
const SAMPLE_PERSONA = "conductor";

// A persona's own cards live in /year/<id>/. The persona and words cards are
// each persona's own (how much someone writes is the brief/chatty axis), and
// so is the playbook, whose tips fire on that year's numbers;
// tokens, crew and rhythm come from its set and by-agent and notes from its
// rest (both in page.tsx), so a step along the row swaps only the cards that
// read differently.
const OWN_CARDS = ["persona", "words", "advice"];
const SET_CARDS = ["tokens", "crew", "rhythm"];
const CARD_NAMES: Record<string, string> = { tokens: "tokens", words: "words", crew: "crew", rhythm: "rhythm", models_by_agent: "by-agent models", persona: "persona", notes: "notes", advice: "playbook" };

// The picture of card for persona p: its own copy when have lists one, else null (the Conductor's).
const ownSrc = (card: RecapCard, p: PersonaTile, have: string[]) => {
  const from = OWN_CARDS.includes(card.id) ? p.id : SET_CARDS.includes(card.id) ? p.set : p.rest;
  const file = card.src.slice(card.src.lastIndexOf("/") + 1);
  return from !== SAMPLE_PERSONA && have.includes(from + "/" + file) ? "/year/" + from + "/" + file : null;
};

const art = (id: string) => "/year/personas/" + id + ".webp";
const article = (name: string) => (/^[aeiou]/i.test(name) ? "an" : "a");

// Persona lineup plus the sample recap it drives. All eight personas stand in
// one row with one in the spotlight; its name and line show in a fixed slot
// below. The spotlight walks the row until the visitor hovers, focuses or
// taps a persona, then it stays where they put it. The recap's subtitle and persona
// card follow the spotlight.
export default function YearPersonas({ personas, cards, have }: { personas: PersonaTile[]; cards: RecapCard[]; have: string[] }) {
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

  // Fetch every card a pick can show ahead of time, so a swap never shows a gap.
  useEffect(() => {
    const timer = window.setTimeout(() => {
      for (const p of personas) for (const card of cards) {
        const src = ownSrc(card, p, have);
        if (src) new Image().src = src;
      }
    }, 1200);
    return () => window.clearTimeout(timer);
  }, [personas, cards, have]);

  const shown = personas.find((p) => p.id === active) ?? personas[0];

  const pick = (id: string) => {
    touched.current = true;
    setActive(id);
  };

  // The card as this persona's year shows it, or null to keep the Conductor one.
  const own = (card: RecapCard) => {
    const src = ownSrc(card, shown, have);
    return src ? { src, alt: "Sample " + CARD_NAMES[card.id] + " card from " + article(shown.name) + " " + shown.name + " year" } : null;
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
      </div>
    </section>

    <section className="year-recap">
      <p className="year-recap-sub">A sample year from {article(shown.name)} {shown.name}. Demo numbers, not a real person.</p>
      <ul className="year-cards" style={{ "--n": cards.length } as CSSProperties}>
        {cards.map((card, i) => (
          <li key={card.id} style={{ "--i": i } as CSSProperties}>
            {card.id === "persona" && shown.id !== SAMPLE_PERSONA && !own(card) ? (
              // Stand-in for a persona whose own cards have not been generated.
              <div className="year-card-standin" key={shown.id} role="img" aria-label={"Sample persona card: Alex, you're the " + shown.name}>
                <span className="year-card-standin-label"><i>07</i> / YOUR TITLE</span>
                <img src={art(shown.id)} width="320" height="320" alt="" draggable={false}/>
                <span className="year-card-standin-you"><b>Alex,</b> you&rsquo;re the</span>
                <strong>{shown.name}</strong>
                <span className="year-card-standin-line">{shown.line}</span>
              </div>
            ) : (
              // Only the persona card remounts (and so animates); the others keep
              // their element, so a new picture replaces the old one in place.
              <img key={card.id === "persona" ? shown.id : undefined} className={card.id === "persona" ? "year-card-swap" : undefined} src={own(card)?.src ?? card.src} width="720" height="1280" alt={own(card)?.alt ?? card.alt}/>
            )}
          </li>
        ))}
      </ul>
    </section>
  </>;
}
