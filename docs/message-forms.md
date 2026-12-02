# Inline message forms (FEN-556 draft)

This implementation is not ready for release. Password forms fail closed until
a protected secret service is configured. The board does not generate an
encryption key beside encrypted credentials or expose a secret-reading endpoint.

The owner uses `form` with `question` and `form`. The form's `kind` is `form`,
`decision` (approve/decline), or `task` (done/cannot). Optional `number` associates
the answer with a thread. A form has ordered fields with stable IDs, labels,
required flags, and kinds `single`, `multi`, `text`, or `password`. Choice fields
have `{id,label}` options and an optional `other` input. Text fields support
`email`, `url`, and `number` formats. `stepwise` displays one field at a time.

Thread agents can send the same schema as JSON on stdin:

```sh
fennec-terminal queue form PROJECT NUMBER AGENT SESSION < question.json
```

```json
{
  "question": "Choose a region.",
  "form": {
    "kind": "form",
    "fields": [{
      "id": "region", "label": "Region", "kind": "single", "required": true,
      "options": [{"id": "sg", "label": "Singapore"}, {"id": "jp", "label": "Tokyo"}],
      "other": true
    }]
  }
}
```

Clients submit to `POST /v1/projects/PROJECT/main/forms/MESSAGE`. The board
validates the complete response under the channel lock and commits the response
and owner wake together. A second submission cannot change a settled answer.
Thread replies use a deterministic message UID for retry-safe delivery; the
normal thread event pass retries interrupted delivery. `cannot` wakes the owner
with an explicit instruction to ask what is blocking the person.

The desktop and iOS use the app's language for control labels and preserve the
author's language for question/option text. Submitted controls collapse into a
trailing state label. Existing approval proposals and Mark done remain intact.

## Remaining release gates

- Implement protected credential custody and a scoped reference-consumption
  mechanism. `FormSecretStore` is an injection boundary, not a completed vault.
- Map native waiting questions to their exact question IDs; exercise late
  answers, replacement questions, crash recovery, and offline retries.
- Integrate legacy decision and Mark done actions with the same response model.
- Validate live owner initiation, person response, and actual agent delivery.
- Finish desktop background-window and iOS simulator interaction acceptance,
  screenshots, development installation, and TestFlight publication.

No real credentials should be used with the draft or its visual fixtures.
