# Standalone service read verification

FEN-915, 2026-12-04 (UTC+8). Executed on the project cloud computer with
Bun from /root/.local/share/fen915-tools/node_modules/.bin/bun. The commands below run from .agent/skills with Bun on PATH.
Seven reads also passed from copied directories outside the checkout.
Google Docs succeeded in the checkout; its later copied-directory run hit shared quota.
Only result counts/shapes are recorded; service content and credentials are omitted.

## discord

```sh
bun run discord/discord.ts read --summary
```

Exit 0; {"items":3}.

Additional authenticated browser reads also passed:

```sh
bun run discord/discord.ts web-read --summary
bun run discord/discord.ts web-read --channel "$CHANNEL_ID" --summary
```

Exit 0; 16 conversations listed, then 10 loaded messages read from one
conversation. The channel ID and message/image content are omitted here.

## gmail

```sh
bun run gmail/gmail.ts read --summary
```

Exit 0; {"fields":["authenticated","messages"],"authenticated":true,"messages":{"items":10}}.

## google-account

```sh
bun run google-account/google-account.ts read --summary
```

Exit 0; {"fields":["authenticated","title","text","character_count"],"authenticated":true,"character_count":530}.

## google-docs

```sh
bun run google-docs/google-docs.ts read --summary
```

Exit 0; {"fields":["files","nextPageToken"],"files":{"items":10}}.

## notion

```sh
bun run notion/notion.ts read --summary
```

Exit 0; {"fields":["content","structuredContent"],"content":{"items":1}}.

## linear

```sh
bun run linear/linear.ts read --summary
```

Exit 0; {"fields":["viewer","teams"]}.

## github

```sh
bun run github/github.ts read --repo runta-dev/fennec --summary
```

Exit 0; {"items":10}.

## fennec-analytics

```sh
bun run fennec-analytics/fennec-analytics.ts read --summary
```

Exit 0; {"fields":["environment","dataset","meta","data","rows","rows_before_limit_at_least"],"environment":"prod","dataset":"fennec_telemetry","meta":{"items":2},"data":{"items":1},"rows":1}.

Google Docs initially returned a quota-related 403 (rateLimitExceeded), not
an expired login. The script now retries limited GETs with bounded backoff;
its document listing succeeded once; later repeated reads hit the shared project
quota again. No sign-in was requested for that response. The existing shared OAuth
project has the Docs API disabled; structured Docs reads and batchUpdate require
a client project with that API enabled. Drive listing is the verified operation.

Product-reference audit:

```sh
rg -n --fixed-strings .agent/skills cmd internal desktop/src native mobile ios scripts deploy .github
```

No matches (exit 1). Repository AGENTS.md and developer documentation are outside
this product-source audit. No write operation was sent to a real service.
