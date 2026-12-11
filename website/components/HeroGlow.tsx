// A soft orange glow behind the first screen: a few blurred radial gradients
// in the fox's oranges (fennec.css, .hero-glow), static and script-free.
// Place it first inside a <main> that fennec.css positions (.hero-bg); it is
// decorative, so screen readers skip it.
export default function HeroGlow() {
  return <div className="hero-bg hero-glow" aria-hidden="true"/>;
}
