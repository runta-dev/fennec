import type { CSSProperties } from 'react';
import { AppWindow, Download, FolderDown, Lock, Share } from 'lucide-react';
import { SiteHeader, SiteFooter } from '../../components/SiteChrome';
import PersonaMarquee from '../../components/PersonaMarquee';
import './year.css';

const title = 'Your Year with Agents | Fennec';
const description = 'See how you worked with Codex, Claude Code, Cursor and more in 2026, all in one recap. Generated on your Mac from local agent history.';

export const metadata = {
  alternates: { canonical: '/year/' },
  title,
  description,
  openGraph: { url: 'https://fennec.runta.com/year/', title, description, type: 'website', siteName: 'Fennec', images: [{ url: '/og-image.png', width: 1024, height: 1024, alt: 'Fennec' }] },
};

// Same URL as the homepage Download button (website/app/page.tsx). The how-to's
// Download is the page's only one: no header button, no hero button.
const download = '/download/fennec/latest';

// Sample pages from render.Write of a made-up Conductor year (name Alex, at
// least 2B tokens: Codex 1B, Claude 600M, Cursor 400M, plus Kimi without local
// token counts). Regenerate them with `go run website/scripts/year-sample/main.go`.
// Card IDs are from internal/wrapped/cards.go CardOrder.
const recapCards = [
  { id: 'tokens', src: '/year/tokens.webp', alt: 'Sample tokens card: at least 2 billion tokens across Codex, Claude, and Cursor, with Kimi not tracked locally' },
  { id: 'words', src: '/year/words.webp', alt: 'Sample words card: Kimi says 91,825 words to me, more than The Great Gatsby' },
  { id: 'crew', src: '/year/crew.webp', alt: 'Sample crew card: Cursor says you run a whole crew, listing Cursor, Codex, Claude, and Kimi' },
  { id: 'rhythm', src: '/year/rhythm.webp', alt: 'Sample rhythm card: Codex says busiest hour Tuesday 10 AM' },
  { id: 'models_by_agent', src: '/year/models-by-agent.webp', alt: 'Sample by-agent models card: The All-Rounder, 3 agents and 4 models' },
  { id: 'persona', src: '/year/persona.webp', alt: "Sample persona card: Alex, you're the Conductor. Highlights: 2B tokens, 4 agents, 13 sessions in one day" },
  { id: 'notes', src: '/year/notes.webp', alt: 'Sample notes card: Your agents signed your card, with notes from Codex, Claude, and Cursor' },
];

// Titles, praise lines and art keys from internal/wrapped/persona.go (Personas).
const personas = [
  { id: 'sprinter', name: 'Sprinter', line: 'Quick asks, fast ships. You make it look easy.' },
  { id: 'storyteller', name: 'Storyteller', line: 'You give your agent the whole story, and it shows in every answer.' },
  { id: 'conductor', name: 'Conductor', line: 'A few words from you and the whole crew moves in time.' },
  { id: 'dungeon_master', name: 'Dungeon Master', line: 'You build the world, set the quest, and your crew plays it out.' },
  { id: 'midnight_tinker', name: 'Midnight Tinker', line: 'While the world sleeps, you quietly fix everything.' },
  { id: 'night_philosopher', name: 'Night Philosopher', line: 'Big questions, late hours, and answers worth staying up for.' },
  { id: 'dj', name: 'Afterhours DJ', line: 'You drop commands. Your agents drop results.' },
  { id: 'vampire_ceo', name: 'Vampire CEO', line: 'You run the whole company before the sun comes up.' },
];

export default function YearWithAgents() {
  return <>
    <SiteHeader cta={null}/>
    <main>
      <section className="hero year-hero">
        <h1>Your Year with Agents.</h1>
        <p>{description}</p>
      </section>

      <p className="year-personas-lead">Your recap names your persona. Which one are you?</p>
      <PersonaMarquee personas={personas}/>

      <section className="year-recap">
        <p className="year-recap-lead">This is your recap.</p>
        <p className="year-recap-sub">A sample year from a Conductor. Demo numbers, not a real person.</p>
        <ul className="year-cards" style={{ '--n': recapCards.length } as CSSProperties}>
          {recapCards.map((card, i) => (
            <li key={card.id} style={{ '--i': i } as CSSProperties}><img src={card.src} width="720" height="1280" alt={card.alt}/></li>
          ))}
        </ul>
      </section>

      <section className="year-how">
        <ol>
          <li><Download size={16} strokeWidth={2} aria-hidden/>Download</li>
          <li><AppWindow size={16} strokeWidth={2} aria-hidden/>Open Fennec</li>
          <li className="year-how-gift">
            <span className="year-how-gift-label">
              Tap 🎁
              <img className="year-how-thumb" src="/year/open-gift-thumb.webp" width="560" height="220" alt="The gift icon in the Fennec header, to the left of the bell"/>
            </span>
          </li>
        </ol>
        <div className="year-how-cta">
          <a className="button primary" href={download}><Download size={17}/>Download</a>
          <span className="platform-note">macOS · Apple Silicon · Free</span>
        </div>
      </section>

      {/* Save/share and privacy: what happens after the 3 steps, not a 4th step. Buttons mirror the story page (render/assets/deck.html.tmpl). */}
      <section className="year-keep">
        <div>
          <h2>Keep it, share it.</h2>
          <p>Every card has its own save button, and Save all downloads the whole year as images. Share sends your persona card.</p>
          <ul className="year-keep-actions" aria-label="On every card">
            <li><Download size={15} aria-hidden/>Save image</li>
            <li><FolderDown size={15} aria-hidden/>Save all</li>
            <li><Share size={15} aria-hidden/>Share</li>
          </ul>
        </div>
        <div>
          <h2><Lock size={18} aria-hidden/>Stays on your Mac.</h2>
          <p>Your Year with Agents is built on your computer and makes no network requests of its own. Optional: you can let your agents write you a short note. They get only a fixed, generic question, never your usage history. Skip it and nothing is sent.</p>
        </div>
      </section>

      <section className="year-made">
        <h2>Your Year with Agents is made by Fennec, the always-on home for your agents.</h2>
        <p>Fennec runs Codex, Claude Code, and Antigravity on a cloud computer that stays on.</p>
        <a className="button secondary" href="/">Learn more</a>
      </section>

    </main>
    <SiteFooter/>
  </>;
}
