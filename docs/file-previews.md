# Private file previews

Register a file inside the session workspace:

```sh
fen preview --session amber-cedar --title "Sales chart" ~/.fen/amber-cedar/chart.png
```

`fennec-terminal preview` accepts the same arguments. Registration snapshots the
file and returns an immutable reference:

```json
{"session":"amber-cedar","ref":"pv_0123456789abcdef0123456789abcdef","title":"Sales chart"}
```

Pass that object in the `previews` array of the owner agent's `post`, `form`, or
`thread` with `action: "ask"`. A thread reply accepts structured JSON on stdin:

```json
{"body":"The chart is ready.","previews":[{"session":"amber-cedar","ref":"pv_0123456789abcdef0123456789abcdef","title":"Sales chart"}]}
```

Keep preview URLs and Markdown links out of the question/report text. The clients
render attachments as cards. Forms validate the question independently of its
attachments. Register changed content again; ordinary paths do not register previews.

## Local viewing

Desktop opens the channel's preview cards using
`request_attachments::Viewer` / `image_viewer_view`: its full-window overlay,
entrance and exit animation, top-right close button, Escape and backdrop dismissal.
Images use the existing image renderer; files and HTML embed Quick Look or
nonpersistent WebKit content inside the same stage. There is no separate preview sheet.
iOS reuses Quick Look and `WebPagePreview` (including plain-text documents). Neither
client delegates preview content to an external browser. Downloads show progress.

Both clients fetch directly through their authenticated cloud resident connection.
iOS does not need the MacBook online. There is no reverse-forwarded preview port.
The daemon no longer starts the legacy port 47823 server.

The Go cache verifies the cloud manifest (reference, filename, media type, size,
SHA-256), streams into a private staging file, checks length and digest, and
publishes the completed file atomically. Identical content shares a payload using
hard links. Reference manifests persist across app restarts. Cache hits read local
files without contacting the cloud.

- Desktop: `~/.cache/fennec/previews/<account>/`.
- iOS: the application's caches directory, `workspace-previews-v2/`.
- Content budget: 512 MiB with least-recently-used directory eviction.
- Maximum individual snapshot: 64 MiB.
- Background work: one transfer at a time, paced at 256 KiB/s, with bounded
  pending work. Opening a pending preview promotes it to foreground delivery.
- iOS disables speculative downloads on expensive or constrained networks.

The budget is conservative: hard-linked filenames count towards its accounting.
An evicted reference is downloaded again when opened. This is a disposable private
cache, not an export directory or `/tmp`.

## Audio and ordinary files

Audio cards have an inline play/pause control and elapsed/total duration. Selecting
another card stops the previous player, including a pending download. Switching
accounts stops Desktop playback; iOS stops when its project watch leaves the foreground.
Both clients finish the private cache download before starting native playback.
Ordinary documents and videos use the existing in-app viewer rather than an external app.

iOS board attachments use `Fennec/Attachments/<account>/` under the application's
caches directory, with digest verification and a 512 MiB LRU budget. Desktop reads
its private board attachment store and can pull a requested file before the initial
board sync finishes. The six original FEN-796 WAVs are regression fixtures.

Ogg/Vorbis is decoded locally by the shared Go implementation into PCM WAV, leaving
the source intact. Derived playback files have a separate 128 MiB LRU budget and
decoded output is limited to 64 MiB per file. WAV, MP3, M4A and AAC use native decoding.
Ogg containers with other codecs are not covered by the Vorbis decoder.

## Offline HTML

Registration embeds workspace-relative HTML `src`/`href` resources as data URLs.
Stylesheets recursively embed their local `url(...)` resources, including images
and fonts. Resources remain confined to the session workspace through `os.Root`;
recursion and total snapshot size are bounded. The resulting snapshot is a single
offline file, so clients do not need to extract an archive.

New HTML snapshots prohibit network access through a Content Security Policy.
Use inline scripts/data or local resources. Remote CDNs, dynamic `fetch()` calls,
module imports, CSS string-form `@import`, and `srcset` are not bundled. Convert
these to a self-contained export before registering the page. Existing snapshots
remain immutable; re-register older pages to embed the newer offline policy.

## Compatibility

Existing custom-scheme links and Markdown links using `http://localhost:47823/p/<session>/<ref>` or
`http://127.0.0.1:47823/p/<session>/<ref>` are interpreted as resource references
inside the apps. Their original session ID is retained, including when shown in
a project channel or another thread. Board UI projections extract legacy links
into cards and hide their raw addresses. No message history rewrite is required.
The legacy `![title](fennec-preview:pv_...)` marker remains supported on iOS in
its containing session. Opening an old localhost URL in an external browser is
no longer supported; open the message in Fennec.

The registration command and flags are unchanged; its output is now a structured
reference, never a custom-protocol URL. Updated session and owner instructions
describe the attachment fields. Deploy the updated board/CLI and both clients
together: older clients do not understand the new `attachment.preview` field.
Previously written instructions describing links are obsolete.

## Transport

HTTP is carried by the private `preview_http_v1` resident socket capability:

- `PUT /v1/sessions/{session}/uploads/{uploadID}?name=...`
- `GET /v1/sessions/{session}/previews/{ref}`
- `GET|HEAD /v1/sessions/{session}/previews/{ref}/content`

The client does not use public ingress, a browser origin, or a separate bearer
token. Cloud snapshots live under `~/.local/fennec/previews/<session>/<ref>`.
Uploads remain under the session's `uploads/<uploadID>/<name>` directory.
Upload UUIDs are idempotent and conflicting content is rejected.

For file attachments in iOS chat, the agent receives the user's text and the
uploaded file paths. Preview references stay in the app and the upload receipts.
The cloud reader matches trailing paths to receipts in the same session and
returns the cards in a separate `uploads` field on the transcript item.

Go coverage includes private transport registration/download, immutable snapshots,
traversal rejection, cache reuse after restart without a network connection,
download integrity, and legacy/new reference parsing. Native compilation and
Desktop/iOS image, document and HTML acceptance are separate required checks.
