# viafrei-translator

All translation of ViaFrei: a Go service (`cmd`, `internal`) and a Python model server (`models`). Read README.md, then
docs/contract.md. CONTRIBUTING.md holds the rules and where things are.

- This repository and its images are public. No private link, host, address, credential or person in a file, a commit message or an
  image: `scripts/image-public.sh` looks at each image. The models go out only with their credits: keep `NOTICE` complete.
- Only this service reaches the models; only viafrei-api reaches this service. The API decides what may be translated.
- Never log or return a text in an error.
- `test/parity` is the behaviour. Do not regenerate a record to make a test pass.
- A new limit is a setting (`internal/runtime/config`), then `make docs`.
- Before a push: `make lint test race models`; `make integration` when a store or `database.pin` changed.
- The schema belongs to viafrei-database: a change there first, then `database.pin`.
- Moved code: `moved.txt`, `make moved API=<checkout>`.
