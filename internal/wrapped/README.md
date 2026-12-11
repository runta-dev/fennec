# Your Year with Agents

This package collects a person's local agent history for one year and turns
it into the cards of Your Year with Agents. `render/` draws the cards and the
story page. The website's page for it is `website/app/year/`.

## The website is switched off until launch

The feature is built and tested. The app shows it (`SEASON_OPEN` is `true`);
the website keeps it out of sight until launch. Nothing was removed.

| Where | Switch | What it hides |
| --- | --- | --- |
| Website | `LAUNCHED` in `website/components/yearLive.ts` | The footer link, the banner on the home page, and the `/year/` page, which shows "Nothing here yet." and asks search engines to leave it out |
| App | `SEASON_OPEN` in `native/macos/UI/wrapped.js` | The gift button in the header and the Your Year with Agents entry in Settings |

`fen year` on the command line is not switched off.

## To launch

1. Set `LAUNCHED` to `true` in `website/components/yearLive.ts`.
2. Add the page back to `website/public/sitemap.xml`:
   `<url><loc>https://runfennec.com/year/</loc></url>`
3. `SEASON_OPEN` in `native/macos/UI/wrapped.js` is already `true`.
4. Copy that file over the website's copy of the panel:
   `cp native/macos/UI/wrapped.js website/public/demo-native/wrapped.js`
5. Check the app's panel test still passes: `node scripts/tests/agents-wrapped.cjs`
6. Commit and push to `main`.
7. Deploy the website from `website/` with `npm run deploy`. Pushing does not
   deploy it, and the deploy needs access to the `fennec-website` Worker.
8. Ship an app build. People see the gift button once they have that build.

To hide it again, set both switches back to `false`, remove the sitemap line,
and repeat steps 4 to 8.

## Working on the page before launch

Start the website's dev server with the preview variable and the page shows
in full locally:

```sh
cd website
YEAR_PREVIEW=1 npm run dev
```

Never set `YEAR_PREVIEW` for a deploy.

## Things to check at launch

- The share preview of `https://runfennec.com/year/` on X and Discord. Both
  cache previews; a link they have seen before keeps its old picture until the
  cache expires. Adding a query string (`/year/?v=2`) makes them fetch again.
- The bars of the secret title in `secret.go` (`SecretMinTokens`,
  `SecretMinPrompts`, `SecretMinAgents`). They were set from public usage
  figures and are meant to be retuned once real years come in.
- The sample cards on the page. Regenerate them after any change to the cards:
  `go run website/scripts/year-sample/main.go -persona all`
