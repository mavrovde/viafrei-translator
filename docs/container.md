# Running the images

## The service

`ghcr.io/mavrovde/viafrei-translator-service`, linux/amd64. A static binary on distroless: no shell. It runs as
`nonroot`, needs no writable file system and no capability.

| port | what | who may reach it |
|-|-|-|
| 8080 | the contract | the client alone |
| 8082 | `/healthz`, `/readyz`, `/metrics` | probes and monitoring |

It reaches out to the database, the model server and the name service, and to nothing else. Every setting is a variable
([configuration.md](configuration.md)); these decide what it does:

| set | what works |
|-|-|
| nothing | the reviewed tables translate; every other text is `none` |
| `VFTR_DB_URL` | the stored translations are shown too; nothing new is translated and nothing written |
| `VFTR_DB_URL` and `VFTR_TRANSLATION_TRANSLATOR_URL` | everything (a model server without a database is refused) |
| `VFTR_DB_URL` and `VFTR_TRANSLATION_READ_ONLY=true` | it answers from the store, asks no model and writes nothing: to run beside another writer and compare |

**Database.** The schema is [viafrei-database](https://github.com/mavrovde/viafrei-database)'s; [database.pin](../database.pin)
names the release the tests run against. The URL is that of the role `viafrei_translate`. It reads and writes
`translation_cache` and reads `osm_addresses` and `gazetteer_places`. One instance opens at most
`VFTR_DB_READ_POOL_MAX` + `VFTR_DB_WRITE_POOL_MAX` connections (5 by default), and twice that during a rollout.

**One instance.** The queue, the tickets and the plans are in memory. A second instance works (rows are locked in the database),
but a client must ask `/v1/landings` where it got the ticket. After a restart every ticket counts as landed and nothing is lost but
the queue; the next answer fills it again.

**Stopping.** On SIGTERM it becomes unready, ends the requests being answered (`VFTR_SERVER_SHUTDOWN_GRACE`, 5 s) and stores what the
models are translating (`VFTR_TRANSLATION_DRAIN_TIMEOUT`, 5 s). Give it more than both together.

**Verbs.** `serve` (the default), `healthcheck`, `config check`, `config show` (secrets hidden), `config docs`, `openapi`,
`version`.

## The model server

`ghcr.io/mavrovde/viafrei-translator-models`, port 8793: `POST /translate` and `GET /healthz`. It runs as its own user, needs no
network once it is built and writes nothing. It holds two models in memory at a time (`TRANSLATOR_MAX_LOADED`), and reads one in
when it is asked. One CPU and 1 GiB of memory are enough for it.

A model has 512 positions, for the pieces it reads and for those it writes. The server cuts a sentence of more than 64 pieces
(`TRANSLATOR_PIECES_MAX`, 16 to 512) after a semicolon, a part that is still too long after a comma, translates the parts and joins
them. A part with no such place is given whole while it has a position for every piece, and refused with 422
`{"error": "too_long", "limit": 512, "unit": "pieces"}` when it has not.

The 64 rest on a measurement of 25 December 2026 with long sentences of 32 or 40 numbered clauses. `opus-mt-tc-big-en-lv` kept
every clause at up to 64 pieces, left out 3 of 32 at 96, 6 of 40 at 128 and 24 of 40 at 256. `opus-mt-de-hu` left out its first at
192, `opus-mt-de-en` none. The other models were not measured. About 4 in 100 sentences are longer than 64 pieces. Measure again
before raising it, or when a model changes.

An answer that fills all 512, or is more than 4 times as long as its text (`TRANSLATOR_GROWTH_MAX`, 2 to 32), was cut off or
repeats itself. It is never served: its part is cut smaller, and where that cannot be the refusal is 422 `answer_too_long`. After
either refusal the service does not ask again for `VFTR_TRANSLATION_LONG_COOL`. The server does not start with a setting outside
its bounds.

It has no authentication and translates whatever it is sent: let only the service reach it.

The image carries `/models/MANIFEST.sha256`, the checksums of the fetched and the converted files.

## Building them

```sh
make image           # the service, and a smoke test
make image-models    # the model server: downloads several gigabytes, once
```

The images are for linux/amd64. On an ARM laptop Docker emulates that (`docker run --platform linux/amd64`): it works, slowly.

Both images carry `LICENSE` and `NOTICE` under `/licenses`, the service's image the texts of Go and of every module in it, the
models image those of Python and of every Python package. A build stops when a module or a package has no text.

The models image holds the CTranslate2 of this repository's release `ctranslate2-4.5.0-1`, not the published wheel: that one holds
NVIDIA's CUDA runtime, whose terms allow it only on systems with NVIDIA's graphics cards. Ours is built for the CPU alone,
with Intel MKL and oneDNN, and carries the licence text of everything inside: in the
image under `/licenses/packages/ctranslate2`, summed up in `NOTICE`. The image's build stops for a CTranslate2 without its texts,
and the release's build (`RELEASE=1`) also when it finds the CUDA runtime, before anything is pushed.

`ctranslate2/` builds these wheels from the source, and the workflow `CTranslate2` asks the published wheel and the own
builds for the same translations: a report per model says how many are identical, which lines differ and how long a text takes. A
maintainer then publishes them as a release of their own (a prerelease, never the latest; docs/releasing.md says how).
`models/requirements.txt` and `models/convert.txt` name them by address and checksum.

To try a wheel before it is published, give the image the directory it lies in. The image then holds that CTranslate2 instead of
the one its lock file names, and its build looks for the CUDA runtime as a release does:

```sh
docker build --build-arg VARIANT=mkl --platform linux/amd64 --output wheels ctranslate2
docker build --platform linux/amd64 --build-arg RELEASE=1 --build-context wheels=wheels --build-context papers=. -t viafrei-translator-models:new models
scripts/models-smoke.sh viafrei-translator-models:new
scripts/compare-images.sh <the image in use> viafrei-translator-models:new > report.md
```

The last command sends the same texts through both images, model by model, with one CPU and 1024 MiB each. Its report lists every
translation that differs, the seconds per text and the memory. It pulls nothing. Run it on an Intel processor, because
CTranslate2 uses Intel MKL only there.

The first stage of `models/Dockerfile` fetches the 21 models from huggingface.co at the revisions of `models/models.json` and
compares every file with its checksum there. One difference and there is no image.
Every Python package is pinned with its hashes: `models/requirements.txt` for the server and
`models/convert.txt` for the conversion. The checksums of the converted files are written to the manifest but compared with
nothing yet.
