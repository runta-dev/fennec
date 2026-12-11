"use client";
import { useEffect, useRef, useState } from "react";
import type { CSSProperties, PointerEvent } from "react";

export type PersonaTile = { id: string; name: string; line: string; set: string; rest: string };
export type RecapCard = { id: string; src: string; alt: string };

const ADVANCE_MS = 3200;
// After the visitor picks a persona or leaves the lineup and cards, the walk waits this long, then goes on.
const RESUME_MS = 8000;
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
const CARD_NAMES: Record<string, string> = { tokens: "tokens", words: "words", crew: "crew", rhythm: "rhythm", models: "models", models_by_agent: "by-agent models", persona: "title", notes: "notes", advice: "playbook" };

// The picture of card for persona p: its own copy when have lists one, else null (the Conductor's).
const ownSrc = (card: RecapCard, p: PersonaTile, have: string[]) => {
  const from = OWN_CARDS.includes(card.id) ? p.id : SET_CARDS.includes(card.id) ? p.set : p.rest;
  const file = card.src.slice(card.src.lastIndexOf("/") + 1);
  return from !== SAMPLE_PERSONA && have.includes(from + "/" + file) ? "/year/" + from + "/" + file : null;
};

// The secret persona's place in the lineup, like a blind box's secret figure:
// a shadow and a tease. Its name, art and unlock rule stay off this page.
const SECRET: PersonaTile = { id: "secret", name: "Secret", line: "One more is out there. Not everyone gets it.", set: SAMPLE_PERSONA, rest: SAMPLE_PERSONA };

const art = (id: string) => "/year/personas/" + id + ".webp";
const article = (name: string) => (/^[aeiou]/i.test(name) ? "an" : "a");

// How long the fan takes to deal out, stagger included (year.css .year-cards-dealing).
const DEAL_MS = 1600;

// Persona lineup plus the sample recap it drives. All eight personas stand in
// one row with one in the spotlight; its name and line show in a fixed slot
// below. The spotlight walks the row. When the visitor hovers, focuses or taps
// a persona it stays there while their pointer is on the lineup or the cards,
// and for a few seconds after, then walks on. The recap's subtitle and persona
// card follow the spotlight.
export default function YearPersonas({ personas, cards, have }: { personas: PersonaTile[]; cards: RecapCard[]; have: string[] }) {
  const [active, setActive] = useState(SAMPLE_PERSONA);
  const tiles = [...personas, SECRET];
  const heldUntil = useRef(0);
  const inside = useRef(false);
  const visible = useRef(true);
  const row = useRef<HTMLUListElement>(null);
  // The sample fan starts as one stack and deals out the first time it comes
  // into view: "stack" until then, "deal" while the cards fly out, "done" after.
  const fan = useRef<HTMLUListElement>(null);
  const [deal, setDeal] = useState<"stack" | "deal" | "done">("stack");

  useEffect(() => {
    const el = fan.current;
    if (!el || typeof IntersectionObserver === "undefined" || window.matchMedia("(prefers-reduced-motion: reduce)").matches) { setDeal("done"); return; }
    let timer = 0;
    const io = new IntersectionObserver(([entry]) => {
      if (!entry.isIntersecting) return;
      io.disconnect();
      // One frame in the stack first, so the browser has a start to animate from.
      requestAnimationFrame(() => requestAnimationFrame(() => setDeal("deal")));
      timer = window.setTimeout(() => setDeal("done"), DEAL_MS);
    }, { threshold: 0.35 });
    io.observe(el);
    return () => { io.disconnect(); window.clearTimeout(timer); };
  }, []);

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
      if (inside.current || Date.now() < heldUntil.current || !visible.current || document.hidden) return;
      setActive((current) => tiles[(tiles.findIndex((p) => p.id === current) + 1) % tiles.length].id);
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

  const shown = tiles.find((p) => p.id === active) ?? tiles[0];
  const secret = shown.id === SECRET.id;

  const pick = (id: string) => {
    heldUntil.current = Date.now() + RESUME_MS;
    setActive(id);
  };

  // A mouse resting on the lineup or the cards holds the walk; touch has no
  // leave event to rely on, so there the timer alone resumes it.
  const hold = {
    onPointerEnter: (e: PointerEvent) => { if (e.pointerType === "mouse") inside.current = true; },
    onPointerLeave: () => { inside.current = false; heldUntil.current = Date.now() + RESUME_MS; },
  };

  // The card as this persona's year shows it, or null to keep the Conductor one.
  const own = (card: RecapCard) => {
    const src = ownSrc(card, shown, have);
    return src ? { src, alt: "Sample " + CARD_NAMES[card.id] + " card from " + article(shown.name) + " " + shown.name + " year" } : null;
  };

  return <>
    <p className="year-personas-lead">Your agents have a title for you. Which one are you?</p>
    <section className="year-lineup" aria-label="Titles in Your Year with Agents" {...hold}>
      <ul ref={row}>
        {tiles.map((p) => (
          <li key={p.id} className={p.id === SECRET.id ? "year-lineup-secret" : undefined}>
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

    <section className="year-recap" {...hold}>
      <p className="year-recap-sub">{secret ? "No sample for this one. You have to unlock it." : "A sample year from " + article(shown.name) + " " + shown.name + ". Demo numbers, not a real person."}</p>
      <ul ref={fan} className={"year-cards" + (secret ? " year-cards-locked" : "") + (deal === "stack" ? " year-cards-stacked" : deal === "deal" ? " year-cards-dealing" : "")} style={{ "--n": cards.length } as CSSProperties}>
        {cards.map((card, i) => (
          <li key={card.id} style={{ "--i": i } as CSSProperties}>
            {card.id === "persona" && shown.id !== SAMPLE_PERSONA && !own(card) ? (
              // Stand-in for a persona whose own cards have not been generated.
              <div className={secret ? "year-card-standin year-card-secret" : "year-card-standin"} key={shown.id} role="img" aria-label={secret ? "The secret title card, still locked" : "Sample title card: Alex, you're the " + shown.name}>
                <span className="year-card-standin-label"><i>07</i> / {secret ? "YOUR SECRET TITLE" : "YOUR TITLE"}</span>
                <img src={art(shown.id)} width="320" height="320" alt="" draggable={false}/>
                <span className="year-card-standin-you"><b>Alex,</b> you&rsquo;re the{secret && <em className="year-card-secret-seal" aria-hidden>SECRET</em>}</span>
                <strong>{secret ? "???" : shown.name}</strong>
                {!secret && <span className="year-card-standin-line">{shown.line}</span>}
                {secret && <span className="year-card-secret-label">HIGHLIGHTS</span>}
                {secret && <span className="year-card-secret-stats" aria-hidden><b>?</b><b>?</b><b>?</b></span>}
              </div>
            ) : (
              // A card whose picture changes remounts and fades in over the li's
              // white backing, so a swap never dips towards the dark page behind
              // it; a card that reads the same for the next persona keeps its
              // element and does not move.
              <img key={own(card)?.src ?? card.src} className="year-card-swap" src={own(card)?.src ?? card.src} width="720" height="1280" alt={own(card)?.alt ?? card.alt}/>
            )}
          </li>
        ))}
      </ul>
    </section>
  </>;
}
