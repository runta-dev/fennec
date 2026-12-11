# Your Year with Agents

This package collects a person's local agent history for one year and turns
it into the cards of Your Year with Agents. `render/` draws the cards and the
story page. The website's page for it is `website/app/year/`.

## Where it shows

The website shows it with no switch: the `/year/` page, the footer link and
the banner on the home page. In the app it is behind `SEASON_OPEN` in
`native/macos/UI/wrapped.js` (now `true`): the gift button in the header and
the Your Year with Agents entry in Settings. `fen year` on the command line
has no switch.

Pushing does not deploy the website. Deploy it from `website/` with
`npm run deploy`, which needs access to the `fennec-website` Worker.

## Things to check after launch

- The share preview of `https://runfennec.com/year/` on X and Discord. Both
  cache previews; a link they have seen before keeps its old picture until the
  cache expires. Adding a query string (`/year/?v=2`) makes them fetch again.
- The bars of the secret title in `secret.go` (`SecretMinTokens`,
  `SecretMinPrompts`, `SecretMinAgents`). They were set from public usage
  figures and are meant to be retuned once real years come in.
- The sample cards on the page. Regenerate them after any change to the cards:
  `go run website/scripts/year-sample/main.go -persona all`
