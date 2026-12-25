// Package config holds the service's settings. Every limit, timeout and pool
// size is declared here with its default, its bounds and what it does; nothing
// is hard-coded elsewhere. A setting is read from one environment variable,
// VFTR_<SECTION>_<NAME>; a secret may be read from the file named by
// VFTR_<SECTION>_<NAME>_FILE instead. A variable with the prefix that names no
// setting is refused, so a misspelt one is never silently ignored.
package config

import "time"

// Prefix begins the name of every variable the service reads.
const Prefix = "VFTR_"

// Config is every setting.
type Config struct {
	Log         Log         `name:"log"`
	Server      Server      `name:"server"`
	Limits      Limits      `name:"limits"`
	DB          DB          `name:"db"`
	Translation Translation `name:"translation"`
}

// Log holds the log's settings.
type Log struct {
	Level  string `name:"level" default:"info" oneof:"debug info warn error" desc:"The least level logged."`
	Format string `name:"format" default:"json" oneof:"json text" desc:"One JSON object a line, or text for a terminal."`
}

// Server holds the listeners' settings.
type Server struct {
	ListenAddr    string        `name:"listen_addr" default:":8080" desc:"Address of the contract's listener (POST /v1/translate, GET /v1/landings)."`
	OpsAddr       string        `name:"ops_addr" default:":8082" desc:"Address of the operations listener (GET /healthz, /readyz, /metrics). Differs from server.listen_addr, so a network policy can admit the client to one and the probes to the other."`
	HeaderTimeout time.Duration `name:"header_timeout" default:"5s" min:"100ms" max:"1m" desc:"The longest a request's header may take to arrive."`
	ReadTimeout   time.Duration `name:"read_timeout" default:"10s" min:"100ms" max:"5m" desc:"The longest a whole request may take to arrive."`
	WriteTimeout  time.Duration `name:"write_timeout" default:"45s" min:"1s" max:"10m" desc:"The longest from a request's header to its answer's end. More than limits.early_budget_max."`
	IdleTimeout   time.Duration `name:"idle_timeout" default:"90s" min:"1s" max:"10m" desc:"How long an idle connection is kept."`
	ShutdownGrace time.Duration `name:"shutdown_grace" default:"5s" min:"100ms" max:"1m" desc:"How long the shutdown waits for the requests being answered; translation.drain_timeout follows it."`
	ReadyTimeout  time.Duration `name:"ready_timeout" default:"1s" min:"50ms" max:"10s" desc:"The longest GET /readyz waits for the database's answer, which it reports and does not depend on."`
}

// Limits holds the bounds of one request.
type Limits struct {
	RequestsMax     int           `name:"requests_max" default:"64" min:"1" max:"10000" desc:"How many requests are answered at once; one more is refused with 503 busy."`
	BodyMax         int           `name:"body_max" default:"4194304" min:"1024" max:"67108864" desc:"The most bytes of a request's body; a longer one is refused with 413."`
	TextsMax        int           `name:"texts_max" default:"5000" min:"1" max:"100000" desc:"The most texts of one request; one with more is refused with 400."`
	TextMax         int           `name:"text_max" default:"20000" min:"100" max:"1000000" desc:"The most characters of one text, of its lines together and of its second text; a longer one is refused with 400."`
	AnswerBudget    time.Duration `name:"answer_budget" default:"140ms" min:"10ms" max:"10s" desc:"The time an answer's request is given when it names none (budgetMs)."`
	AnswerBudgetMax time.Duration `name:"answer_budget_max" default:"500ms" min:"10ms" max:"10s" desc:"The most time an answer's request is given, whatever it names."`
	EarlyBudgetMax  time.Duration `name:"early_budget_max" default:"30s" min:"100ms" max:"5m" desc:"The most time a request for early translation is given; also what it is given when it names none."`
}

// DB holds the database's settings.
type DB struct {
	URL             Secret        `name:"url" desc:"Connection URL of the role that reads and writes the stored translations and reads the streets and places. Without it nothing is stored or read: only what the reviewed tables translate is translated. Secret."`
	ReadPoolMax     int           `name:"read_pool_max" default:"4" min:"1" max:"50" desc:"The most connections that read."`
	WritePoolMax    int           `name:"write_pool_max" default:"1" min:"1" max:"20" desc:"The most connections that write. One is held while a model translates a sentence, so no more sentences are translated at once than this, whatever translation.workers says. During a rollout two instances run: twice the two pools together must fit into the role's connection limit."`
	ConnectTimeout  time.Duration `name:"connect_timeout" default:"2s" min:"50ms" max:"30s" desc:"The longest a new connection may take."`
	ApplicationName string        `name:"application_name" default:"viafrei-translator" desc:"The name the database sees."`
}

// Translation holds the settings of the plans, the fill and the early
// translation. The names of those the fill reads are the ones they had in
// viafrei-api.
type Translation struct {
	TranslatorURL string        `name:"translator_url" kind:"url" desc:"Base URL of the model server (POST <base>/translate). Needs db.url. Empty: no sentence is translated anew; the stored translations are still shown, and a text not held is answered in German (state none). Never a public translator: the texts are sent to it."`
	ReadOnly      bool          `name:"read_only" default:"false" desc:"Answer as always and do nothing else: no sentence is queued, none is translated and no row is written. For running beside another writer to compare the answers."`
	Timeout       time.Duration `name:"timeout" default:"1800ms" min:"100ms" max:"1800ms" desc:"Deadline of one call to the model server."`
	MaxBody       int           `name:"max_body" default:"65536" min:"1024" max:"16777216" desc:"The most bytes of one answer of the model server read; a longer answer is cut there and refused as malformed."`
	Workers       int           `name:"workers" default:"3" min:"1" max:"32" desc:"How many sentences are translated at a time, as far as db.write_pool_max allows: one a model server, which has one CPU."`
	QueueMax      int           `name:"queue_max" default:"200" min:"1" max:"10000" desc:"How many sentences may wait; beyond, a sentence waits for the next answer that shows it."`
	OldestEvery   int           `name:"oldest_every" default:"5" min:"2" max:"100" desc:"One in how many sentences taken is the oldest waiting, whatever it says: closures and dangers go first, and no other text waits without end."`
	RunMost       int           `name:"run_most" default:"100" min:"1" max:"10000" desc:"The most sentences taken in a row in one language while any of it waits, before what the sentences say chooses the next language: a model server holds two models, and reading another in takes longer than a sentence. Within a language closures and dangers go first. 1: what they say chooses each time."`
	OftenAfter    int           `name:"often_after" default:"10" min:"0" max:"100000" desc:"How many answers show a sentence without a translation until it counts as shown often: it then goes with the messages if it is a text beside them, and where translation.queue_max wait it takes the place of one shown less often. Closures and dangers stay first, and of two that say the same kind of thing the one shown more goes first. 0: how often a sentence is shown does not matter."`
	FailureCool   time.Duration `name:"failure_cool" default:"1h" min:"1s" max:"24h" desc:"How long a sentence the model server failed on is not asked again."`
	RefusedCool   time.Duration `name:"refused_cool" default:"24h" min:"1s" max:"168h" desc:"How long a sentence is not asked again whose translation was refused: in every form it dropped, doubled or invented the placeholder of a name or a value, or it is longer than translation.length_factor allows."`
	LongCool      time.Duration `name:"long_cool" default:"168h" min:"1s" max:"720h" desc:"How long a sentence is not asked again that is longer than the model reads and that the model server found no place to cut (its setting TRANSLATOR_PIECES_MAX)."`
	LengthFactor  float64       `name:"length_factor" default:"2" min:"1" max:"10" desc:"How many times as long as its German text a translation may be, both without their placeholders; translation.length_extra comes on top. A longer one is none (the model repeated itself, or wrote a sentence of its own for a short note): it is refused, and one stored before is not shown, its German text stands."`
	LengthExtra   int           `name:"length_extra" default:"25" min:"0" max:"1000" desc:"How many characters more than translation.length_factor allows a translation may have: the room of a short note, whose one German word takes several in another language."`
	RetryCool     time.Duration `name:"retry_cool" default:"60s" min:"1s" max:"1h" desc:"How long a sentence the model server could not take just now (busy, too slow, unreachable) waits before it is asked again."`
	CoolingMax    int           `name:"cooling_max" default:"20000" min:"1" max:"1000000" desc:"The most sentences held cooling; over it the lapsed entries go, then the oldest. As many wait at most to be renewed."`
	WaitPoll      time.Duration `name:"wait_poll" default:"400ms" min:"10ms" max:"10s" desc:"The pause before asking again for a sentence the model server has taken or whose model it is loading."`
	WaitAsks      int           `name:"wait_asks" default:"20" min:"1" max:"100" desc:"How many times one sentence is asked while the model server has taken it or loads its model, before it counts as failed."`
	AskTime       time.Duration `name:"ask_time" default:"5s" min:"1s" max:"9s" desc:"How long one sentence may be asked for with its row locked before no other call begins. The database ends a transaction idle for 10 seconds, so this and translation.timeout together stay below it."`
	TouchFlush    time.Duration `name:"touch_flush" default:"60s" min:"1s" max:"1h" desc:"How often the last use of the rows the answers read is written (each row at most once a day)."`
	DrainTimeout  time.Duration `name:"drain_timeout" default:"5s" min:"100ms" max:"20s" desc:"How long the shutdown waits for the sentences being translated to end and be stored. At least translation.timeout."`
	StatsEvery    time.Duration `name:"stats_every" default:"15m" min:"0s" max:"24h" desc:"How often one line logs what the fill did (kind translation_fill_stats). 0: no such line."`
	TouchedMax    int           `name:"touched_max" default:"50000" min:"1" max:"1000000" desc:"The most rows whose touch of the day is remembered, and the most translations remembered as new; over it each memory starts again."`
	NameStreetM   int           `name:"name_street_m" default:"500" min:"1" max:"2000" desc:"How many metres from a text's own point the streets are looked up that it may name with no word saying so; these names stay as published. Read once for a sentence the model server is asked for, never for an answer."`
	NamePlaceM    int           `name:"name_place_m" default:"10000" min:"1" max:"50000" desc:"The same for the quarters, towns and stations a text may name."`
	StreetNearM   int           `name:"street_near_m" default:"150" min:"1" max:"1000" desc:"How many metres a street may lie from a text's point and still name it (askStreet)."`
	StreetReads   int           `name:"street_reads" default:"12" min:"1" max:"100" desc:"How many texts of one answer get their nearest street read, in the request's order."`
	PlanWorkers   int           `name:"plan_workers" default:"2" min:"1" max:"64" desc:"How many texts of one request are planned at once: as many as the service has cores."`
	PlansMax      int           `name:"plans_max" default:"5000" min:"1" max:"1000000" desc:"The most finished plans kept, one a text and language; over it the one unused for longest goes."`
	TicketsMax    int           `name:"tickets_max" default:"20000" min:"1" max:"1000000" desc:"The most tickets of pending texts remembered; over it the memory starts again, and every ticket given before counts as landed."`
	TicketHold    time.Duration `name:"ticket_hold" default:"10m" min:"10s" max:"24h" desc:"How long a ticket is remembered. Longer than a client keeps an answer that shows a text pending."`
	LandingsPage  int           `name:"landings_page" default:"1000" min:"1" max:"100000" desc:"The most tickets one GET /v1/landings answers; the rest come with the next."`

	EarlyLanguages      int           `name:"early_languages" default:"0" min:"0" max:"21" desc:"In how many languages new messages are translated before an answer shows them: those the readers ask most, counted from the answers, so a new instance begins with none. 0: a request for early translation does nothing."`
	EarlyCalls          int           `name:"early_calls" default:"300" min:"1" max:"10000" desc:"The most calls an hour to the model server for sentences no answer has shown yet; they are asked one at a time, and only while no sentence an answer showed waits."`
	EarlyLanguageMemory time.Duration `name:"early_language_memory" default:"6h" min:"1m" max:"168h" desc:"The time after which a reader's asking counts half in the choice of the languages."`
}
