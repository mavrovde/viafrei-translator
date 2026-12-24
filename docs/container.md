# Running the images

## The service

`ghcr.io/mavrovde/viafrei-translator-service`, linux/amd64 and linux/arm64. A static binary on distroless: no shell. It runs as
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

It has no authentication and translates whatever it is sent: let only the service reach it.

The image carries `/models/MANIFEST.sha256`, the checksums of the fetched and the converted files.

## Building them

```sh
make image           # the service, and a smoke test
make image-models    # the model server: downloads several gigabytes, once
```

Both images carry `LICENSE` and `NOTICE` under `/licenses`, the service's image the texts of Go and of every module in it, the
models image those of Python and of every Python package. A build stops when a module or a package has no text.

**No models image is released yet.** The libraries compiled into the published wheel of CTranslate2 are not fully listed; on amd64
NVIDIA's CUDA runtime and Intel MKL are among them. The first released image will hold a CTranslate2 built from source without
CUDA, with a complete list. The release's build (`RELEASE=1`) stops, before anything is pushed, when the CUDA runtime is found.

The first stage of `models/Dockerfile` fetches the 21 models from huggingface.co at the revisions of `models/models.json`, one after
the other, and compares every file with its checksum there. One difference and there is no image.
Every Python package is pinned with its hashes, for amd64 and arm64: `models/requirements.txt` for the server and
`models/convert.txt` for the conversion. The checksums of the converted files are written to the manifest but compared with
nothing yet.
