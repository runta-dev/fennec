// Aurora light behind the top of the page, after Aceternity UI's Aurora
// Background (ui.aceternity.com), redone in plain CSS (fennec.css,
// .hero-aurora) so the site needs no Tailwind, animation library or client
// script, and coloured in the fox's oranges instead of blue and violet. Place
// it first inside a <main> that fennec.css positions; it is decorative, so
// screen readers skip it.
export default function HeroAurora() {
  return <div className="hero-aurora" aria-hidden="true"><div className="hero-aurora-bands"/></div>;
}
