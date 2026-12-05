// The one switch for everything on the site that points at Your Year with
// Agents: the footer link, the banner on the home page, and the /year/ page
// itself, which shows a plain "nothing here yet" notice while it is off.
//
// To launch:
//   1. Set LAUNCHED to true here.
//   2. Add <url><loc>https://runfennec.com/year/</loc></url> back to
//      public/sitemap.xml.
//   3. In the app, set SEASON_OPEN to true in native/macos/UI/wrapped.js (and
//      copy that file over public/demo-native/wrapped.js) so the gift button
//      and the Settings entry come back.
//
// To work on the page before launch, start the dev server with
// YEAR_PREVIEW=1 (YEAR_PREVIEW=1 npm run dev). Never set it for a deploy.
const LAUNCHED = false;

export const YEAR_LIVE = LAUNCHED || process.env.YEAR_PREVIEW === '1';
