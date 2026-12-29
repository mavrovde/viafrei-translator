# Contributing

Thank you for helping. Please open an issue before a larger change.

## What you need

Go (the version in `go.mod`), Python 3.11 or newer for the model server's tests, and Docker for the integration tests and the images.
No test calls a model, a provider of data or ViaFrei itself.

```sh
make test          # unit tests; also that every link, file and target the documents name exists
make race          # with the race detector, as CI runs them
make lint          # the linters CI runs
make models        # the model server's tests, and mutants that must fail them
make integration   # the stores against PostGIS, in containers of its own
make docs          # after a change of a setting
```

## Where things are

| path | what |
|-|-|
| `internal/domain/translation` | the tables, masks, keys and routes; imports no adapter |
| `internal/app/answer` | one request: plan, read, answer, tickets, early translation |
| `internal/app/translate` | the queue that asks the models |
| `internal/adapters` | HTTP, the two stores, the model server's client |
| `internal/runtime` | settings and wiring |
| `models` | the model server and its image |
| `cmd/viafrei-translator` | the program and its verbs |
| `ctranslate2` | how the wheels of CTranslate2 are built without CUDA |
| `test/parity` | recorded answers the code is held to |

## Rules

- **An answer must not change by accident.** `test/parity` holds what the code answered before. A wanted change updates the record in
  the same commit and says why.
- **Every phrase in the tables is reviewed** by someone who reads the language. Say in the pull request who that was.
- **A change of a mask or a sentence's form changes its key,** and with it which stored translations are found. Say what happens to
  those already stored.
- **A new dependency brings its licence:** name it in NOTICE. The images' builds collect the texts and stop when
  one is missing; a package that brings none gets it from `THIRD_PARTY_LICENSES`.
- **Limits are settings.** Declare one in `internal/runtime/config` with its default and bounds.
- **Never log a text.** Log its kind, its language, a count or a key.
- Test data is made up: no message of a publisher, no real place where something happened. No private person, no real e-mail address, no key.
- Commits follow Conventional Commits; the title of a pull request too.

An issue number in a comment of the code that was moved here is an issue of
[viafrei-api](https://github.com/mavrovde/viafrei-api/issues).
