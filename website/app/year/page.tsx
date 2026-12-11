import { existsSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import type { CSSProperties } from 'react';
import { AppWindow, Bell, Download, FolderDown, Lock, Settings, Share } from 'lucide-react';
import { SiteHeader, SiteFooter } from '../../components/SiteChrome';
import YearPersonas from '../../components/YearPersonas';
import TextGenerate from '../../components/TextGenerate';
import HeroGlow from '../../components/HeroGlow';
import { YEAR_LIVE } from '../../components/yearLive';
import './year.css';

const title = 'Your Year with Agents | Fennec';
const description = 'See how you worked with Codex, Claude Code, Cursor and more in 2026, all in one recap. Generated on your Mac from local agent history.';

// Until launch (components/yearLive.ts) the page carries no title, preview or
// description of its own and asks search engines to leave it out.
export const metadata = !YEAR_LIVE ? { title: 'Fennec', robots: { index: false, follow: false } } : {
  alternates: { canonical: '/year/' },
  title,
  description,
  // The page's own share preview (public/year/og.png, 1200x630): the wide card on X, with this page's title and description instead of the site's.
  openGraph: { url: 'https://runfennec.com/year/', title, description, type: 'website', siteName: 'Fennec', images: [{ url: '/year/og.png', width: 1200, height: 630, alt: 'The eight fox titles of Your Year with Agents and the shadow of a secret ninth, under the question: which one are you?' }] },
  twitter: { card: 'summary_large_image', title, description, images: ['/year/og.png'] },
};

// Same URL as the homepage Download button (website/app/page.tsx). The how-to's
// Download is the page's only one: no header button, no hero button.
const download = '/download/fennec/latest';

// Sample pages from render.Write of a made-up Conductor year (name Alex, at
// least 2B tokens: Codex 1B, Claude 600M, Cursor 400M, plus Kimi without local
// token counts). Regenerate them with `go run website/scripts/year-sample/main.go`.
// Card IDs are from internal/wrapped/cards.go CardOrder. A card whose picture
// has not been generated yet is left out of the fan.
const recapCards = [
  { id: 'tokens', src: '/year/tokens.webp', alt: 'Sample tokens card: at least 2 billion tokens across Codex, Claude, and Cursor, with Kimi not tracked locally' },
  { id: 'words', src: '/year/words.webp', alt: 'Sample words card: Kimi says 91,825 words to me, more than The Great Gatsby' },
  { id: 'crew', src: '/year/crew.webp', alt: 'Sample crew card: Cursor says you run a whole crew, listing Cursor, Codex, Claude, and Kimi' },
  { id: 'rhythm', src: '/year/rhythm.webp', alt: 'Sample rhythm card: Codex says busiest hour Tuesday 10 AM' },
  { id: 'models', src: '/year/models.webp', alt: 'Sample models card: most-used model GPT 5.6 Sol, 8 models tried, mostly GPT 5.6 Sol in January to March and GPT 6 Astra by October to December' },
  { id: 'models_by_agent', src: '/year/models-by-agent.webp', alt: 'Sample by-agent models card: The Matchmaker, 3 agents and 8 models' },
  { id: 'persona', src: '/year/persona.webp', alt: "Sample title card: Alex, you're the Conductor. Highlights: 2B tokens, 4 agents, and the tokens of work behind every word typed" },
  { id: 'notes', src: '/year/notes.webp', alt: 'Sample notes card: Your agents signed your card, with notes from Codex, Claude, and Cursor' },
  { id: 'advice', src: '/year/playbook.webp', alt: 'Sample playbook card: tips for next year, each picked from the numbers of the year itself' },
].filter((card) => existsSync(join(process.cwd(), 'public', card.src)));

// Titles, praise lines and art keys from internal/wrapped/persona.go (Personas).
// Ordered so each neighbour, and the wrap from last to first, differs on one
// persona axis only (day/night, solo/squad, brief/chatty): walking the row
// then swaps as few sample cards as possible at each step. set names the
// persona whose tokens, crew and rhythm cards this one shows: those cards read
// the same for a brief persona and its chatty twin, so the pair shares them.
// rest names the one whose by-agent and notes cards it shows: a solo
// year has a single agent (Claude Code by day, Codex by night), so those
// differ from the squad years, which all share the Conductor's.
const personas = [
  { id: 'sprinter', name: 'Sprinter', line: 'Quick asks, fast ships. You make it look easy.', set: 'sprinter', rest: 'sprinter' },
  { id: 'storyteller', name: 'Storyteller', line: 'You give your agent the whole story, and it shows in every answer.', set: 'sprinter', rest: 'sprinter' },
  { id: 'dungeon_master', name: 'Game Master', line: 'You build the world, set the quest, and your crew plays it out.', set: 'conductor', rest: 'conductor' },
  { id: 'conductor', name: 'Conductor', line: 'A few words from you and the whole crew moves in time.', set: 'conductor', rest: 'conductor' },
  { id: 'dj', name: 'Afterhours DJ', line: 'You drop commands. Your agents drop results.', set: 'dj', rest: 'conductor' },
  { id: 'vampire_lord', name: 'Vampire Lord', line: 'You run the whole company before the sun comes up.', set: 'dj', rest: 'conductor' },
  { id: 'night_philosopher', name: 'Night Philosopher', line: 'Big questions, late hours, and answers worth staying up for.', set: 'midnight_tinker', rest: 'midnight_tinker' },
  { id: 'midnight_tinker', name: 'Midnight Tinker', line: 'While the world sleeps, you quietly fix everything.', set: 'midnight_tinker', rest: 'midnight_tinker' },
];

// Sample cards that exist per persona, as "<id>/<file>" (public/year/<id>/,
// written by `go run website/scripts/year-sample/main.go -persona <id>`). The
// page shows a persona's own card where there is one and the Conductor's
// otherwise.
const sampleDir = (id: string) => join(process.cwd(), 'public/year', id);
const have = personas.flatMap((p) => existsSync(sampleDir(p.id)) ? readdirSync(sampleDir(p.id)).map((f) => p.id + '/' + f) : []);

export default function Page() {
  if (YEAR_LIVE) return <YearWithAgents/>;
  return <>
    <SiteHeader/>
    <main className="year-page">
      <HeroGlow/>
      <section className="hero year-hero year-closed">
        <h1>Nothing here yet.</h1>
        <p><a href="/">Back to Fennec</a></p>
      </section>
    </main>
    <SiteFooter/>
  </>;
}

function YearWithAgents() {
  return <>
    <SiteHeader cta={null}/>
    <main className="year-page">
      <HeroGlow/>
      <section className="hero year-hero">
        <h1><TextGenerate text="Your Year with Agents." step={90}/></h1>
        <p>{description}</p>
      </section>

      <YearPersonas personas={personas} cards={recapCards} have={have}/>

      <section className="year-how" id="year-get">
        {/* The visitor's own persona card, not dealt yet: the eight silhouettes shuffle under a question mark, the praise line is a blank, the three axis markers have not settled, and the highlights are question marks. */}
        <div className="year-card-standin year-yours" role="img" aria-label="Your title card, not revealed yet">
          <span className="year-card-standin-label"><i>07</i> / YOUR TITLE</span>
          <span className="year-yours-art">
            {personas.map((p, i) => <img key={p.id} src={'/year/personas/' + p.id + '.webp'} width="320" height="320" alt="" style={{ '--i': i } as CSSProperties}/>)}
            <b>?</b>
          </span>
          <span className="year-card-standin-you">You&rsquo;re the</span>
          <span className="year-yours-blank"/>
          <span className="year-yours-lines"><i/></span>
          <span className="year-yours-axes" aria-hidden>
            {[['🌙 NIGHT', '☀️ DAY'], ['🗡️ SOLO', '🛡️ SQUAD'], ['⚡ BRIEF', '📜 CHATTY']].map(([from, to]) => <span key={from}><i><u/></i><span><em>{from}</em><em>{to}</em></span></span>)}
          </span>
          <span className="year-yours-label">HIGHLIGHTS</span>
          <span className="year-yours-stats">
            <span><b>⚡ <s>?</s></b><i/></span>
            <span><b>🤖 <s>?</s></b><i/></span>
            <span><b>🚀 <s>?</s></b><i/></span>
          </span>
        </div>
        <ol>
          <li><Download size={16} strokeWidth={2} aria-hidden/>Download</li>
          <li><AppWindow size={16} strokeWidth={2} aria-hidden/>Open Fennec</li>
          <li>Click 🎁</li>
        </ol>
        {/* A drawn copy of the Fennec header, so it follows the site theme. */}
        <div className="year-how-bar" role="img" aria-label="The gift icon is at the top of Fennec, next to the bell">
          <span className="year-how-bar-brand"><img src="/fennec.svg" width="18" height="18" alt=""/>Fennec</span>
          <span className="year-how-bar-side"><i>You</i><b>🎁</b><Bell size={15} strokeWidth={2} aria-hidden/><Settings size={15} strokeWidth={2} aria-hidden/></span>
        </div>
        <div className="year-how-cta">
          <a className="button primary" href={download}><Download size={17}/>Download</a>
          <span className="platform-note">macOS · Apple Silicon · Free</span>
        </div>
      </section>

      {/* Save/share and privacy: what happens after the 3 steps, not a 4th step. Buttons mirror the story page (render/assets/deck.html.tmpl). */}
      <section className="year-keep">
        <div>
          <h2>Keep it, share it.</h2>
          <p>Save any card as an image, or the whole year at once. Share sends your title card.</p>
          <ul className="year-keep-actions" aria-label="On every card">
            <li><Download size={15} aria-hidden/>Save image</li>
            <li><FolderDown size={15} aria-hidden/>Save all</li>
            <li><Share size={15} aria-hidden/>Share</li>
          </ul>
        </div>
        <div>
          <h2><Lock size={18} aria-hidden/>Stays on your Mac.</h2>
          <p>Your Year with Agents is built on your computer and makes no network requests of its own. It counts sessions, messages and tokens. Your words are never kept or uploaded. Optional: you can let your agents write you a short note. They get only a fixed, generic question, never your usage history. Skip it and nothing is sent.</p>
        </div>
        <div className="year-keep-wide">
          <h2>Your real year was bigger.</h2>
          <p>Your recap counts only what your agents keep on this Mac. Agents keep history differently: some clear old sessions, and some record no token counts. Sessions on other computers or in the cloud are not included. So every number here is a lower bound.</p>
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
