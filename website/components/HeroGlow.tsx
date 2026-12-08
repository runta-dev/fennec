// A soft glow behind the top of the page: large blurred blobs in the fox's
// oranges drifting slowly, after Aceternity UI's Background Gradient Animation
// (ui.aceternity.com), redone in plain CSS (fennec.css, .hero-glow) so the site
// needs no animation library or client script. Place it first inside a <main>
// that fennec.css positions; it is decorative, so screen readers skip it.
export default function HeroGlow() {
  return <div className="hero-glow" aria-hidden="true"><span/><span/><span/></div>;
}
