# The contract

[api/openapi.json](../api/openapi.json) names every field; `viafrei-translator openapi` prints it. A test holds the file equal to
the code. The service has no authentication: only its client may reach it.

## POST /v1/translate

One call for all texts of one answer.

```json
{
  "lang": "en",
  "purpose": "answer",
  "budgetMs": 140,
  "texts": [
    {
      "id": "0",
      "text": "Vollsperrung wegen Bauarbeiten.",
      "kind": "message",
      "authors": ["example_source"],
      "names": { "road": "B7", "place": "Musterstadt" },
      "point": { "lat": 50.1, "lon": 8.6 }
    }
  ]
}
```

What the client does before:

- It decides whether the text may be translated, for every author of it, and names them. A text without `authors` is refused.
- It cleans the text: one line, no markup. `lines` may hold the same text as its publisher broke it; it helps to find the
  sentences and is ignored when its lines, joined with one space, are not the text.
- It sends the names its row carries. They are never translated.

What it does with the answer, by `state`:

| state | show | meaning |
|-|-|-|
| `done` | `text` | `machine` says whether a model wrote any of it |
| `pending` | the German text | a sentence is being translated; `ticket` names it |
| `none` | the German text | no translation is coming |
| `names` | the German text, with no mark of a translation | nothing of it is translated |

`terms` are the text's reviewed safety terms in the language, whatever the state. `leftOut` says that the text holds more than
these terms.

**Time.** The service answers within `budgetMs`, up to its own limit. A text it did not reach is `pending` without a ticket; the
next request goes on from there. A client gives the call a little longer than the budget and treats no answer, an error and a
body it cannot read alike: it shows the German text.

**Edition.** `edition` changes with the tables, the models and the build. Keep answers under it and compare it, nothing else.

**Failures** are `{"error": "...", "message": "..."}`: 400 the request is wrong (it says which text, by its place in the list), 413
the body is too long, 500 the service broke on it, 503 `busy` or `unavailable`. No failure and no log line quotes a text.

## GET /v1/landings?after=

Which pending texts are worth asking again? Ask about once a second and send `next` of the answer before as `after`:

```json
{ "next": "k3v9...-17", "all": false, "landed": ["5f1c..."] }
```

A ticket in `landed` has at least one sentence more in the store. `all: true` means that every ticket given before counts as
landed: this was the first asking, or the service started again or forgot them. The list may be cut at a limit; the rest comes with
the next asking.

## Early translation

With `"purpose": "early"` the client sends the new messages an answer would show, before a reader asks. `lang` is not needed: the
service takes the languages its readers ask most. Every such request takes the place of the one before, so a message that ended is
no longer translated, and an empty list takes everything back. These sentences wait behind every sentence a reader has seen
pending. The answer's `texts` are empty.

## Health and metrics

On the second listener: `GET /healthz` (the process answers), `GET /readyz` (503 only while it shuts down; it also says whether the
database answers, which it does not depend on, because the tables translate without it), `GET /metrics` (Prometheus text).
