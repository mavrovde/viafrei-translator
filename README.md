# viafrei-translator

Translates the German texts of traffic and transport messages into 21 languages for [ViaFrei](https://viafrei.de).

A message on a road says where, what and until when. A translation that changes a street's name or drops a time is worse than
the German original, so this service never shows one:

- **Reviewed tables first.** Common sentences, places, hours and safety terms come from tables that people have checked. They are
  answered at once and need no machine.
- **Names stay as published.** In every other sentence the names and values are replaced by numbered placeholders before a model
  sees it. A translation is kept only when it carries every placeholder exactly once.
- **An answer never waits for a model.** What is not translated yet is answered as pending; it is translated in the background
  and is there for the next reader.

## Two programs

| | what it is | image |
|-|-|-|
| the service | Go; the tables, the masks, the queue, the stored translations, the HTTP contract | `ghcr.io/mavrovde/viafrei-translator-service` |
| the model server ([models/](models)) | Python; 21 [OPUS-MT](https://huggingface.co/Helsinki-NLP) models on CTranslate2 | `ghcr.io/mavrovde/viafrei-translator-models` |

The code is public, the images are private: build them yourself with `make image` and `make image-models`. The repository holds no
model; the build of the second image downloads the 21 at pinned revisions, checks every file against
[models/models.json](models/models.json), and converts them.

Only the service talks to the model server. Its own only client is
[viafrei-api](https://github.com/mavrovde/viafrei-api). The API decides which text may be translated, from the licence of its
source; this service refuses a text without an author.

## Try it

```sh
make image
docker run --rm -p 8080:8080 viafrei-translator-service:local
curl -s localhost:8080/v1/translate -d '{"lang":"en","texts":[{"id":"1","text":"Stau.","kind":"message","authors":["me"]}]}'
```

Without a database and a model server only the tables translate. [docs/container.md](docs/container.md) says how to run all of it.

## Documentation

- [The contract](docs/contract.md) and its [OpenAPI file](api/openapi.json)
- [Configuration](docs/configuration.md)
- [Running the images](docs/container.md)
- [Releasing](docs/releasing.md)
- [Contributing](CONTRIBUTING.md), [security](SECURITY.md), [changes](CHANGELOG.md)

## Where the code comes from

The service was part of viafrei-api and was moved here in December 2026 with its tests. [moved.txt](moved.txt) names each file's
source and the commit, and `make moved API=<checkout>` lists what changed there since. An issue number in a code comment of
`internal/domain/translation`, `internal/app/translate` or `internal/adapters` is an issue of viafrei-api.

## Licence

Apache-2.0 for the code, see [LICENSE](LICENSE). It covers neither the translation models, of which 18 are under Apache-2.0 and three
under CC BY 4.0, nor the texts sent through the service, which keep their publishers' terms. [NOTICE](NOTICE) names every model, Go
module, Python package and source of names with its licence, and says what is not listed yet: the libraries compiled into a Python
package. No models image is released before that list is complete.
