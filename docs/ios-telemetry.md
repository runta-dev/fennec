# iOS usage and performance reporting

The iOS sender is `ios/Fennec/Telemetry.swift`. It posts directly to the
Cloudflare Worker at `/api/telemetry`, using the common contract in
`website/deploy/telemetry-schema.json`. It has no third-party analytics SDK.
It requires schema 2 or later; an absent or older bundled contract disables
sending rather than labeling account-linked events as schema 1.

Account settings contain **Share analytics**, enabled by default, a disclosure
that signed-in events are associated with the internal account ID. Settings is
only reachable while signed in, so it shows no installation ID; signed out, the
sign-in failure Details include it for troubleshooting. Turning reporting off deletes the installation ID,
discards the in-memory queue, cancels the active request, and invalidates
operations started before the change. Turning it back on creates a new ID.
Already delivered events cannot be recalled by canceling a request.

The sender uses an ephemeral URL session without account credentials, cookies,
or a disk cache. At most 64 events wait in memory, in batches of 16. Failed
requests are discarded rather than retried. Only typed operations and fixed
fields can reach the sender; error descriptions are never serialized.

`app_started` records startup. `operation_finished` measures:

| Operation | Boundary |
| --- | --- |
| `login` | Starting interactive authorization through completion and profile resolution; canceled and failed attempts also finish |
| `channel_open` | First channel load attempt through decoded data being applied to the view |
| `project_switch` | Selection change through the selected project's refreshed lists being applied |
| `message_send` | Board POST for a channel message, request, or reply through response completion |
| `projects_load` | Project list request through decoding |
| `threads_load` | Request list read through decoding |
| `messages_load` | Channel or request detail read through decoding |

Durations use a monotonic clock. These are application operation boundaries,
not measurements of the first rendered frame. UI hang monitoring is not included.
The sign-in failure Details display includes the current installation ID for
user-initiated troubleshooting; the app has no general feedback/export action.

## Identity

Only the internal `user_id` from the authenticated profile is eligible for
telemetry. Email, name, access keys, organization, project, thread, messages,
paths, and server error text never enter event payloads. Operations retain the
identity present when they start; login uses the resolved identity at completion.
Queued events are never relabeled when a batch is sent. Signing out or switching
environments clears the current identity, and stale profile reads cannot restore it. Events
before the profile resolves carry only `install_id` and `session_id`.

## App Store privacy label update

Before submitting this build, update App Store Connect's App Privacy answers:

- Usage Data / Product Interaction: collected for Analytics, linked to the user,
  not used for tracking.
- Diagnostics / Performance Data: collected for Analytics, linked to the user,
  not used for tracking.
- Identifiers / User ID: add Analytics to the existing App Functionality purpose;
  linked to the user, not used for tracking.
- Identifiers / Device ID: include the installation identifier's Analytics purpose;
  signed-in events link it to the user, not used for tracking.

`PrivacyInfo.xcprivacy` declares these purposes and linkage. Updating that file
does not automatically change App Store Connect's questionnaire. Existing
account and user-content disclosures remain applicable to the app's normal
functionality. The reporting toggle does not stop account-service requests.

## Verification

`TelemetryTests` exercises event fields, ID rotation, opt-out persistence,
cancellation, and event-time identity. `TelemetryUITests` captures the actual
settings in light and dark themes and exercises the toggle and ID replacement.
Run `bash scripts/qa/ios-telemetry.sh ui` to repeat only the settings UI checks.
Debug UI tests set `FENNEC_TELEMETRY_TEST=1`, which selects only the test Worker
and `fennec_telemetry_test`; ordinary previews and unit tests suppress reporting.
`testTestWorkerDelivery` requires `FENNEC_TELEMETRY_LIVE_TEST=1` and uses a
synthetic account ID. It prints the installation ID for a weighted Analytics
Engine query, sends nine events, then disables reporting and attempts more.
No production account or production telemetry dataset is used for validation.
