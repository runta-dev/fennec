# Website visual system

FEN-826 aligns the website with the visual language observed on multica.ai on
2026-12-04 (UTC+8). `app/design-system.css` owns the marketing tokens and overrides;
the native product preview remains the shipping UI in its isolated frame.
Homepage copy, section order, links, agent list, prompt, and animation semantics
are unchanged. No reference-site logos, illustrations, or copy are included.

## Reference measurements

At 1280px, the reference uses Inter 400 headings at 40/42px with -1.2px tracking.
At 375px they measure 32.175/33.784px with -0.965px tracking. Body text is
16/24px; supporting text is 14px. Geist Mono supplies the UI monospace family;
JetBrains Mono and Source Serif 4 are also loaded by the reference but are not
needed for Fennec's existing content. The final heading scales from 40px to 64px.

The reference has a roughly 1152px desktop content grid, 20px mobile gutters,
neutral white/off-white surfaces, near-black text, cool gray supporting text,
1px separators, 8px small cards, 12px illustration frames, and pill-shaped
black/outlined actions. Hover feedback is subtle; functional demos animate
without decorative floating cards. Fennec keeps its orange fox and authentic
agent logos, with green reserved for live/completed states.

Both OS color schemes were inspected at desktop and phone widths. The reference
sets a dark root class and dark tokens but its `.landing-light` marketing wrapper
continues to render light in dark mode. Reference screenshots labelled dark
therefore mean **dark OS preference**, not a fabricated dark redesign. Fennec
retains its actual theme toggle and applies the reference's neutral dark tokens
to the complete marketing page and vector diagrams.

## Fonts and illustration assets

Site text uses Geist Variable (Latin subset, from Google Fonts' `Geist`
family); code uses Geist Mono Variable from `vercel/geist-font`,
`fonts/GeistMono/webfonts/GeistMono[wght].woff2`. Both are self-hosted under
`public/fonts/` with the Geist SIL Open Font License alongside, and a
size-matched Arial fallback (`Geist Fallback` in `app/design-system.css`)
keeps text from reflowing while Geist loads. No third-party font request is
needed at runtime. The Year page adds Bricolage Grotesque for its cards, and
the "Fennec" wordmark uses Inter SemiBold (`Inter-SemiBold.woff2`, Latin) to
match the "Runta" wordmark on runta.com.

HeroLoop, WorkflowArchitecture, MagpieArchitecture, permission and worker
figures retain their original vector/HTML geometry and information. Their
surfaces, strokes, typography, radii, shadows, and agent presentation use the
new system. Raster regeneration is unnecessary for these code-native assets.
Existing reduced-motion behavior remains available.

## Verification and delivery

Run `npm run typecheck` and `npm run build` in `website` through `fennec-server run`.
The FEN-826 request explicitly requires these website checks and preview
verification. Follow-up #3400 approves deployment after aligning the backgrounds;
the earlier preview-only deployment restriction is superseded.

The background layer follows the reference's near-white canvas, continuous
section rails and small junction marks, and frosted grayscale illustration
backdrops. `public/textures/frost-noise.svg` generates original grayscale noise;
layered CSS radial gradients provide the soft light/shade treatment. No reference
image assets are copied. Dark mode uses the same layers with neutral dark values.
The header and final CTA share the page canvas rather than separate color bands.

The website is checked by the person on the deployed preview; there is no
scripted acceptance script.

## README images

FEN-948 re-exported every website-derived README image from the deployed site
in this visual system (light theme, 1280px viewport). All 10 README files share
them; re-export rather than edit the files when the website figures change:

- `docs/images/hero-loop.gif`: `.hero-loop.is-wide`, one 16s loop (both story
  rounds) at 15fps, 1200px wide.
- `feature-cloud.png` `.workflow-architecture`, `feature-reattach.png`
  `.resume-proof`, `feature-permissions.png` `.permission-showcase`,
  `feature-workers.png` `.worker-showcase`, `feature-magpie.png`
  `.magpie-architecture`: 2x clips with 8px of page canvas around them.
- `feature-demo.png` `.demo-wrap` and `feature-mobile.png` `.mobile-stage`:
  the Codex session ~10s into the walkthrough. Headless Chrome reports
  `devicePixelContentBoxSize` at 1x, which makes xterm's canvas draw oversized,
  cropped text at 2x; correct the ResizeObserver entries before capturing.

The logo and wordmark assets are branding, not website screenshots; keep them.
