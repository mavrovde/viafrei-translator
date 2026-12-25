# Configuration

Written by `viafrei-translator config docs`; do not edit by hand.

Every setting is one environment variable. The process refuses to start when a value is outside its bounds or a `VFTR_` variable names no setting, and names every fault at once. A secret is never printed; it can be read from the file named by the same variable with `_FILE` added.

## log

| Variable | Default | Allowed | What it does |
|---|---|---|---|
| `VFTR_LOG_LEVEL` | `info` | debug, info, warn, error | The least level logged. |
| `VFTR_LOG_FORMAT` | `json` | json, text | One JSON object a line, or text for a terminal. |

## server

| Variable | Default | Allowed | What it does |
|---|---|---|---|
| `VFTR_SERVER_LISTEN_ADDR` | `:8080` | text | Address of the contract's listener (POST /v1/translate, GET /v1/landings). |
| `VFTR_SERVER_OPS_ADDR` | `:8082` | text | Address of the operations listener (GET /healthz, /readyz, /metrics). Differs from server.listen_addr, so a network policy can admit the client to one and the probes to the other. |
| `VFTR_SERVER_HEADER_TIMEOUT` | `5s` | 100ms to 1m | The longest a request's header may take to arrive. |
| `VFTR_SERVER_READ_TIMEOUT` | `10s` | 100ms to 5m | The longest a whole request may take to arrive. |
| `VFTR_SERVER_WRITE_TIMEOUT` | `45s` | 1s to 10m | The longest from a request's header to its answer's end. More than limits.early_budget_max. |
| `VFTR_SERVER_IDLE_TIMEOUT` | `90s` | 1s to 10m | How long an idle connection is kept. |
| `VFTR_SERVER_SHUTDOWN_GRACE` | `5s` | 100ms to 1m | How long the shutdown waits for the requests being answered; translation.drain_timeout follows it. |
| `VFTR_SERVER_READY_TIMEOUT` | `1s` | 50ms to 10s | The longest GET /readyz waits for the database's answer, which it reports and does not depend on. |

## limits

| Variable | Default | Allowed | What it does |
|---|---|---|---|
| `VFTR_LIMITS_REQUESTS_MAX` | `64` | 1 to 10000 | How many requests are answered at once; one more is refused with 503 busy. |
| `VFTR_LIMITS_BODY_MAX` | `4194304` | 1024 to 67108864 | The most bytes of a request's body; a longer one is refused with 413. |
| `VFTR_LIMITS_TEXTS_MAX` | `5000` | 1 to 100000 | The most texts of one request; one with more is refused with 400. |
| `VFTR_LIMITS_TEXT_MAX` | `20000` | 100 to 1000000 | The most characters of one text, of its lines together and of its second text; a longer one is refused with 400. |
| `VFTR_LIMITS_ANSWER_BUDGET` | `140ms` | 10ms to 10s | The time an answer's request is given when it names none (budgetMs). |
| `VFTR_LIMITS_ANSWER_BUDGET_MAX` | `500ms` | 10ms to 10s | The most time an answer's request is given, whatever it names. |
| `VFTR_LIMITS_EARLY_BUDGET_MAX` | `30s` | 100ms to 5m | The most time a request for early translation is given; also what it is given when it names none. |

## db

| Variable | Default | Allowed | What it does |
|---|---|---|---|
| `VFTR_DB_URL` | none | secret | Connection URL of the role that reads and writes the stored translations and reads the streets and places. Without it nothing is stored or read: only what the reviewed tables translate is translated. Secret. |
| `VFTR_DB_READ_POOL_MAX` | `4` | 1 to 50 | The most connections that read. |
| `VFTR_DB_WRITE_POOL_MAX` | `1` | 1 to 20 | The most connections that write. One is held while a model translates a sentence, so no more sentences are translated at once than this, whatever translation.workers says. During a rollout two instances run: twice the two pools together must fit into the role's connection limit. |
| `VFTR_DB_CONNECT_TIMEOUT` | `2s` | 50ms to 30s | The longest a new connection may take. |
| `VFTR_DB_APPLICATION_NAME` | `viafrei-translator` | text | The name the database sees. |

## translation

| Variable | Default | Allowed | What it does |
|---|---|---|---|
| `VFTR_TRANSLATION_TRANSLATOR_URL` | none | url | Base URL of the model server (POST <base>/translate). Needs db.url. Empty: no sentence is translated anew; the stored translations are still shown, and a text not held is answered in German (state none). Never a public translator: the texts are sent to it. |
| `VFTR_TRANSLATION_READ_ONLY` | `false` | boolean | Answer as always and do nothing else: no sentence is queued, none is translated and no row is written. For running beside another writer to compare the answers. |
| `VFTR_TRANSLATION_TIMEOUT` | `1800ms` | 100ms to 1800ms | Deadline of one call to the model server. |
| `VFTR_TRANSLATION_MAX_BODY` | `65536` | 1024 to 16777216 | The most bytes of one answer of the model server read; a longer answer is cut there and refused as malformed. |
| `VFTR_TRANSLATION_WORKERS` | `3` | 1 to 32 | How many sentences are translated at a time, as far as db.write_pool_max allows: one a model server, which has one CPU. |
| `VFTR_TRANSLATION_QUEUE_MAX` | `200` | 1 to 10000 | How many sentences may wait; beyond, a sentence waits for the next answer that shows it. |
| `VFTR_TRANSLATION_OLDEST_EVERY` | `5` | 2 to 100 | One in how many sentences taken is the oldest waiting, whatever it says: closures and dangers go first, and no other text waits without end. |
| `VFTR_TRANSLATION_RUN_MOST` | `100` | 1 to 10000 | The most sentences taken in a row in one language while any of it waits, before what the sentences say chooses the next language: a model server holds two models, and reading another in takes longer than a sentence. Within a language closures and dangers go first. 1: what they say chooses each time. |
| `VFTR_TRANSLATION_OFTEN_AFTER` | `10` | 0 to 100000 | How many answers show a sentence without a translation until it counts as shown often: it then goes with the messages if it is a text beside them, and where translation.queue_max wait it takes the place of one shown less often. Closures and dangers stay first, and of two that say the same kind of thing the one shown more goes first. 0: how often a sentence is shown does not matter. |
| `VFTR_TRANSLATION_FAILURE_COOL` | `1h` | 1s to 24h | How long a sentence the model server failed on is not asked again. |
| `VFTR_TRANSLATION_REFUSED_COOL` | `24h` | 1s to 168h | How long a sentence is not asked again whose translation was refused: in every form it dropped, doubled or invented the placeholder of a name or a value, or it is longer than translation.length_factor allows. |
| `VFTR_TRANSLATION_LONG_COOL` | `168h` | 1s to 720h | How long a sentence is not asked again that is longer than the model reads and that the model server found no place to cut (its setting TRANSLATOR_PIECES_MAX). |
| `VFTR_TRANSLATION_LENGTH_FACTOR` | `2` | 1 to 10 | How many times as long as its German text a translation may be, both without their placeholders; translation.length_extra comes on top. A longer one is none (the model repeated itself, or wrote a sentence of its own for a short note): it is refused, and one stored before is not shown, its German text stands. |
| `VFTR_TRANSLATION_LENGTH_EXTRA` | `25` | 0 to 1000 | How many characters more than translation.length_factor allows a translation may have: the room of a short note, whose one German word takes several in another language. |
| `VFTR_TRANSLATION_RETRY_COOL` | `60s` | 1s to 1h | How long a sentence the model server could not take just now (busy, too slow, unreachable) waits before it is asked again. |
| `VFTR_TRANSLATION_COOLING_MAX` | `20000` | 1 to 1000000 | The most sentences held cooling; over it the lapsed entries go, then the oldest. As many wait at most to be renewed. |
| `VFTR_TRANSLATION_WAIT_POLL` | `400ms` | 10ms to 10s | The pause before asking again for a sentence the model server has taken or whose model it is loading. |
| `VFTR_TRANSLATION_WAIT_ASKS` | `20` | 1 to 100 | How many times one sentence is asked while the model server has taken it or loads its model, before it counts as failed. |
| `VFTR_TRANSLATION_ASK_TIME` | `5s` | 1s to 9s | How long one sentence may be asked for with its row locked before no other call begins. The database ends a transaction idle for 10 seconds, so this and translation.timeout together stay below it. |
| `VFTR_TRANSLATION_TOUCH_FLUSH` | `60s` | 1s to 1h | How often the last use of the rows the answers read is written (each row at most once a day). |
| `VFTR_TRANSLATION_DRAIN_TIMEOUT` | `5s` | 100ms to 20s | How long the shutdown waits for the sentences being translated to end and be stored. At least translation.timeout. |
| `VFTR_TRANSLATION_STATS_EVERY` | `15m` | 0s to 24h | How often one line logs what the fill did (kind translation_fill_stats). 0: no such line. |
| `VFTR_TRANSLATION_TOUCHED_MAX` | `50000` | 1 to 1000000 | The most rows whose touch of the day is remembered, and the most translations remembered as new; over it each memory starts again. |
| `VFTR_TRANSLATION_NAME_STREET_M` | `500` | 1 to 2000 | How many metres from a text's own point the streets are looked up that it may name with no word saying so; these names stay as published. Read once for a sentence the model server is asked for, never for an answer. |
| `VFTR_TRANSLATION_NAME_PLACE_M` | `10000` | 1 to 50000 | The same for the quarters, towns and stations a text may name. |
| `VFTR_TRANSLATION_STREET_NEAR_M` | `150` | 1 to 1000 | How many metres a street may lie from a text's point and still name it (askStreet). |
| `VFTR_TRANSLATION_STREET_READS` | `12` | 1 to 100 | How many texts of one answer get their nearest street read, in the request's order. |
| `VFTR_TRANSLATION_PLAN_WORKERS` | `2` | 1 to 64 | How many texts of one request are planned at once: as many as the service has cores. |
| `VFTR_TRANSLATION_PLANS_MAX` | `5000` | 1 to 1000000 | The most finished plans kept, one a text and language; over it the one unused for longest goes. |
| `VFTR_TRANSLATION_TICKETS_MAX` | `20000` | 1 to 1000000 | The most tickets of pending texts remembered; over it the memory starts again, and every ticket given before counts as landed. |
| `VFTR_TRANSLATION_TICKET_HOLD` | `10m` | 10s to 24h | How long a ticket is remembered. Longer than a client keeps an answer that shows a text pending. |
| `VFTR_TRANSLATION_LANDINGS_PAGE` | `1000` | 1 to 100000 | The most tickets one GET /v1/landings answers; the rest come with the next. |
| `VFTR_TRANSLATION_EARLY_LANGUAGES` | `0` | 0 to 21 | In how many languages new messages are translated before an answer shows them: those the readers ask most, counted from the answers, so a new instance begins with none. 0: a request for early translation does nothing. |
| `VFTR_TRANSLATION_EARLY_CALLS` | `300` | 1 to 10000 | The most calls an hour to the model server for sentences no answer has shown yet; they are asked one at a time, and only while no sentence an answer showed waits. |
| `VFTR_TRANSLATION_EARLY_LANGUAGE_MEMORY` | `6h` | 1m to 168h | The time after which a reader's asking counts half in the choice of the languages. |
