// Package translate is the background fill of the translation cache: an
// answer that shows a message sentence the cache does not hold hands it
// here and is answered at once in German; this queue, never an answer, asks
// the translator, checks the translation and stores it, so the next answer
// reads it.
//
//   - Bounded. At most Settings.MaxPending sentences wait; a new one beyond
//     is refused and counted. Settings.Workers sentences are translated at a
//     time (the translator has one CPU and holds two models).
//   - Single flight. One job per (language, key) in this process; across
//     processes a transaction-scoped advisory lock per row, taken with try,
//     so a second writer skips instead of asking twice.
//   - Pivot. A language served through English translates the German into
//     English first, and that is the English row itself, made once and
//     reused by every pivot language.
//   - Names near the text. Before the machine is asked, the streets and
//     quarters the sentence names near its own point (Job.At) are read
//     (Names) and masked too, in each step of a pivot, and the stored text
//     holds them as published. A read that fails puts the sentence off
//     (Settings.RetryCool): it is never asked with a name left bare.
//   - Never a wrong name. A translation is stored only when it comes from
//     the model version the row names and carries every placeholder of its
//     masked sentence exactly once; a translation that breaks one is asked
//     again in the next placeholder form (translation.Forms), then with
//     fewer placeholders (translation.Group), and one nothing
//     carries is dropped, counted, and not asked again for
//     Settings.RefusedCool: the same model answers the same sentence the
//     same way, so an early second asking is a call for nothing. One too long
//     for the model, with no place to cut it, waits for Settings.LongCool. A
//     pivot language does not ask for the English of a sentence that ended
//     either way. Any other failure is not asked again for
//     Settings.FailureCool.
//   - What many answers show goes first. Within a rank the sentence shown most
//     is taken first, and one shown Settings.OftenAfter times counts as a
//     message at least and takes the place of one shown less often where the
//     queue is full.
//   - Waits for an answer that is coming. Taken (the translator keeps the
//     answer) and loading (it reads the model in) are asked again after
//     Settings.WaitPoll, at most Settings.WaitAsks times, and only then
//     counted as failed; the answers it gave by then are kept. A
//     sentence of many calls waits the same way: it lets go of its row
//     after Settings.AskTime and goes on. A translator that cannot take the sentence just
//     now (busy, too slow, unreachable) is asked again after
//     Settings.RetryCool.
//   - Closures and dangers first. A sentence of a higher rank
//     (translation.Rank) is translated before every waiting one of a lower,
//     and where MaxPending are waiting takes the place of the newest of
//     these.
//   - One model at a time where it can. The next job of a rank is one whose
//     route ends in the model just used, when one waits.
//   - Visitors first. Sentences no answer has shown yet (Early) wait in a
//     list of their own, served one at a time and only while no sentence an
//     answer showed waits or is in flight, within Settings.EarlyCalls calls
//     an hour; one under way lets go before its next call when such a
//     sentence comes, and becomes a visitor's own when an answer shows it.
//   - Says what is there now. An answer that showed a sentence pending asks
//     Landed whether the cache holds it since: by this process's asking, or
//     by another's, whose row the fill waits for as for an answer that is
//     coming.
//   - Touches. The rows an answer read have their last use moved at most
//     once a day each, written every Settings.TouchFlush.
//   - Drains on shutdown. Once the queue's context ends no sentence is
//     begun and none is asked again; the sentences in flight end on a
//     context of their own, so their answers are stored, and Shutdown
//     waits for them at most Settings.DrainTimeout before it cuts them
//     off (#105 C3).
//   - Says what it did. Every Settings.StatsEvery one line counts the
//     window: the sentences answers showed pending and what became of
//     them (Report, #105 E1).
package translate

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// Translator translates one sentence with one model (its short name).
type Translator interface {
	Translate(ctx context.Context, model, text string) translation.Outcome
}

// Writer is the cache as its writer role reaches it.
type Writer interface {
	// Has is the row's text, false when there is none.
	Has(ctx context.Context, key, lang, model string) (string, bool, error)
	// Locked runs fill in one transaction under the row's advisory lock,
	// taken with try: false, without running fill, when another holds it.
	// fill is handed the row's text when the row is there by then, and
	// answers the text to insert (insert once: an existing row is never
	// rewritten), or false to insert nothing.
	Locked(ctx context.Context, key, lang, model string, fill func(have string, found bool) (string, bool)) (bool, error)
	// Touch moves the last use of the rows (lang, model, keys) to now, a
	// row used within the day left alone.
	Touch(ctx context.Context, lang, model string, keys []string) error
}

// Names are the streets and places of the map.
type Names interface {
	// NamesNear are those of words that are the name of a street within
	// streetM metres of at or of a quarter, a town or a station within placeM.
	NamesNear(ctx context.Context, at translation.Point, words []string, streetM, placeM float64) ([]string, error)
}

// Settings bound the queue.
type Settings struct {
	MaxPending, CoolingMax, TouchedMax, WaitAsks, Workers int
	// OldestEvery is how often the oldest waiting sentence is taken whatever
	// its rank: one in so many; 0: never.
	OldestEvery int
	// RunMost is the most sentences taken in a row in one language while any
	// of it waits, before the rank chooses the next language: the translator
	// holds two models and reads another in for longer than a sentence takes
	// it. A sentence the translator did not translate ends the run. 0 or 1:
	// the rank chooses each time.
	RunMost int
	// OftenAfter is how many answers show a waiting sentence until it counts
	// as one shown often (weight); 0: how often it was shown is not asked.
	OftenAfter int
	// EarlyCalls is the most calls an hour for sentences no answer has
	// shown yet (Early); 0: none.
	EarlyCalls int
	// AskTime is how long one ask may hold the row's lock before it begins
	// no other call: it is held in a transaction, which the database ends
	// when it idles too long.
	FailureCool, RefusedCool, LongCool, RetryCool, WaitPoll, TouchFlush, DrainTimeout, StatsEvery, AskTime time.Duration
	// NameStreetM and NamePlaceM are how far from a sentence's point the
	// streets, and the quarters and towns, are looked up (Names).
	NameStreetM, NamePlaceM float64
	// Length is how long a translation may be: a longer one is refused, and
	// one stored before serves neither an answer nor as the English step.
	Length translation.Length
}

// Result is what Enqueue did with a sentence.
type Result string

// The results.
const (
	Queued      Result = "queued"
	InFlight    Result = "inflight"
	Full        Result = "full"
	Unsupported Result = "unsupported"
	Cooling     Result = "cooling"
)

// Counts are the queue's counters since it started. Shown is every
// sentence an answer showed pending and handed over: Queued, Joined to one
// in flight, Held while cooling, or Full. Displaced is one queued before
// that gave its place to one of a higher rank or shown more often, and Often
// how many of these places went to one shown often. TooLong is a sentence
// longer than the model reads. Stopped is a sentence whose
// asking the shutdown ended. RescuedCurly, RescuedX and RescuedHash are the stored
// sentences a later placeholder form carried after the brackets broke
// (translation.Forms, #105 E1), and FormCalls the translator calls made in
// a form after the brackets. RescuedTogether are those no form carried
// until placeholders that belong together were written as one
// (translation.Group), and TogetherCalls the calls made for them.
//
// RefusedLength are those of the refused, early ones too, that were longer
// than their German text allows (Settings.Length).
//
// The Early counts are of the sentences no answer had shown (Early), none of
// them in the counts before: queued (again after it was left), and of these
// stored, refused and failed; Left is one given up for the next hand-over,
// because its row is another process's, a visitor's sentence came or the
// hour's calls were spent; Calls the translator calls made for them. One an answer shows
// meanwhile is counted as a visitor's from then on.
type Counts struct {
	Stored, Refused, Failed, Full, Skipped int
	Shown, Queued, Joined, Held, Stopped   int
	Displaced, Often, TooLong              int
	RescuedCurly, RescuedX, RescuedHash    int
	FormCalls                              int
	RescuedTogether, TogetherCalls         int
	RefusedLength                          int
	EarlyQueued, EarlyStored, EarlyRefused int
	EarlyFailed, EarlyLeft, EarlyCalls     int
}

// Queue is the background fill.
type Queue struct {
	w     Writer
	tr    Translator
	names Names
	set   Settings
	now   func() time.Time
	sleep func(context.Context, time.Duration)
	log   *slog.Logger

	mu        sync.Mutex
	order     []string
	jobs      map[string]translation.Job
	busy      map[string]bool
	cooling   map[string]cooled
	coolOrder []string
	// asked is how many answers showed each sentence that has no translation
	// yet, at most Settings.CoolingMax of them: over it only those waiting
	// are kept.
	asked   map[string]int
	touches map[string]map[string]bool
	touched map[string]string
	// landed are the sentences found in the cache or stored since landedFrom,
	// each with the number of its landing (landings), at most
	// Settings.TouchedMax: over it the memory starts again.
	landed               map[string]uint64
	landings, landedFrom uint64
	lastModel            string
	// runLang is the language whose sentences are being taken, run how many
	// were in a row (Settings.RunMost), and runs how often one was chosen
	// (Settings.OldestEvery).
	runLang   string
	run, runs int
	// failing are the languages whose last sentence the translator did not
	// translate: within a rank the others are chosen first.
	failing   map[string]bool
	lastFlush time.Time
	running   int
	idle      chan struct{}
	n         Counts
	reported  Counts
	// shown are the sentences answers showed pending in the window, each
	// once, at most Settings.CoolingMax.
	shown map[string]bool
	// early are the sentences no answer has shown yet, in their order, and
	// earlyJobs these by id; earlyNow the one in flight, empty for none;
	// earlyCalls when the calls of the last hour were made; earlyLangs the
	// languages they were chosen for.
	early []string
	// renew are the sentences of messages shown in a translation held from
	// before, by id, with how many answers showed each; at most
	// Settings.CoolingMax.
	renew map[string]renewal
	// renewNow is the one in flight that no reader waits for, renewing what
	// it was handed over as; renewAfter when the next may begin.
	renewNow   string
	renewing   renewal
	renewAfter time.Time
	earlyJobs  map[string]translation.Job
	earlyNow   string
	earlyCalls []time.Time
	earlyLangs []string
	// ctx is the queue's: its end stops it (no sentence begun, none asked
	// again). inflight is the context of the calls in flight, ended only by
	// abort.
	ctx      context.Context
	inflight context.Context
	abort    context.CancelFunc
}

// cooled is when a sentence may be asked again, and the outcome that ended it
// where another asking would end the same way (outcome.final).
type cooled struct {
	until time.Time
	got   outcome
}

// renewal is a sentence to renew and how many answers showed it.
type renewal struct {
	job   translation.Job
	shown int
}

// New is a queue writing through w and asking tr; it works on ctx, whose
// end stops it.
func New(ctx context.Context, w Writer, tr Translator, set Settings, now func() time.Time, log *slog.Logger) *Queue {
	work, abort := context.WithCancel(context.WithoutCancel(ctx))
	return &Queue{w: w, tr: tr, set: set, now: now, log: log, ctx: ctx, inflight: work, abort: abort,
		sleep: func(ctx context.Context, d time.Duration) {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
			case <-t.C:
			}
		},
		renew: map[string]renewal{}, jobs: map[string]translation.Job{}, busy: map[string]bool{}, failing: map[string]bool{}, cooling: map[string]cooled{}, asked: map[string]int{},
		touches: map[string]map[string]bool{}, touched: map[string]string{}, landed: map[string]uint64{}, shown: map[string]bool{}, lastFlush: now()}
}

// WithNames looks the names near a sentence's point up in names; without it
// none is.
func (q *Queue) WithNames(names Names) *Queue {
	q.names = names
	return q
}

// WithSleep replaces the pause between two asks (the tests' door).
func (q *Queue) WithSleep(sleep func(context.Context, time.Duration)) *Queue {
	q.sleep = sleep
	return q
}

func idOf(lang, key string) string { return lang + "|" + key }

// Enqueue hands a sentence over; it never waits.
func (q *Queue) Enqueue(j translation.Job) Result {
	if _, ok := translation.Routes[j.Lang]; !ok {
		return Unsupported
	}
	if j.Slots > translation.MaxSlots {
		// no translation of it could carry its placeholders: never asked
		return Unsupported
	}
	id := idOf(j.Lang, j.Key)
	q.mu.Lock()
	defer q.mu.Unlock()
	q.n.Shown++
	if q.set.StatsEvery > 0 && len(q.shown) < q.set.CoolingMax {
		q.shown[id] = true
	}
	if q.earlyNow == id {
		// asked already for nobody: from now on for this visitor
		q.jobs[id], q.earlyNow = j, ""
		q.kick()
	}
	q.noteAsked(id)
	if have, ok := q.jobs[id]; ok {
		have.Rank = max(have.Rank, j.Rank)
		q.jobs[id] = have
		if q.renewNow == id {
			q.renewNow = "" // from now on for this visitor
		}
		q.n.Joined++
		return InFlight
	}
	if c, ok := q.cooling[id]; ok {
		if c.until.After(q.now()) {
			q.n.Held++
			return Cooling
		}
		delete(q.cooling, id)
	}
	if len(q.jobs) >= q.set.MaxPending && !q.displace(id, j) {
		q.n.Full++
		return Full
	}
	q.wait(id, j)
	q.kick()
	return Queued
}

// noteAsked counts one more answer that showed the sentence. Under q.mu.
func (q *Queue) noteAsked(id string) {
	if _, ok := q.asked[id]; !ok && len(q.asked) >= q.set.CoolingMax {
		for k := range q.asked {
			if _, waits := q.jobs[k]; !waits {
				delete(q.asked, k)
			}
		}
	}
	q.asked[id]++
}

// turn is how soon a sentence is wanted, the higher the sooner: twice its rank,
// which leaves room for one between two ranks.
type turn int

const (
	turnMessage = turn(2 * translation.RankMessage)
	// turnDanger is that of a closure or a danger in a text beside the
	// messages where a text shown often goes with them: before both.
	turnDanger = turnMessage + 1
)

// weight is what a sentence's turn and place depend on: its rank, and where
// Settings.OftenAfter is set how many answers showed it. Under q.mu.
func (q *Queue) weight(id string, j translation.Job) (turn, int) {
	t, n := turn(2*j.Rank), q.asked[id]
	switch {
	case q.set.OftenAfter <= 0:
		n = 0
	case j.Rank == translation.RankBesideSafety:
		t = turnDanger
	case n >= q.set.OftenAfter:
		t = max(t, turnMessage)
	}
	return t, n
}

// displace takes out the waiting sentence of the lowest rank under that of j,
// of these the one fewest answers showed, then the newest, for j to take its
// place: the next answer that shows it hands it over again. Where j is shown
// often, one of its own rank shown less often gives way too. False when none
// does. The oldest waiting is never taken out where it has its turn
// (Settings.OldestEvery): each sentence that stays becomes it. Under q.mu.
func (q *Queue) displace(id string, j translation.Job) bool {
	rank, shown := q.weight(id, j)
	often := q.set.OftenAfter > 0 && shown >= q.set.OftenAfter
	at, oldest := -1, q.set.OldestEvery > 0
	var low turn
	var least int
	for i, w := range q.order {
		if q.busy[w] {
			continue
		}
		if oldest {
			oldest = false
			continue
		}
		r, n := q.weight(w, q.jobs[w])
		if gives := r < rank || often && r == rank && n < shown; gives && (at < 0 || r < low || r == low && n <= least) {
			at, low, least = i, r, n
		}
	}
	if at < 0 {
		return false
	}
	delete(q.jobs, q.order[at])
	q.order = slices.Delete(q.order, at, at+1)
	q.n.Displaced++
	if often {
		q.n.Often++
	}
	return true
}

// wait puts a sentence among those that wait. Under q.mu.
func (q *Queue) wait(id string, j translation.Job) {
	q.n.Queued++
	q.dropEarly(id)
	delete(q.renew, id)
	q.jobs[id] = j
	q.order = append(q.order, id)
}

// Renew hands over a sentence an answer showed in a translation held from
// before. It waits until no sentence a reader waits for does, and none no
// answer has shown may be asked; then the one most answers showed is asked, one
// at a time, and counts as any other from then on. One the translator could
// not take is put back, and after any that failed none begins for
// Settings.RetryCool: an outage costs one attempt a pause, not one a sentence.
func (q *Queue) Renew(j translation.Job) {
	if _, ok := translation.Routes[j.Lang]; !ok || j.Slots > translation.MaxSlots {
		return
	}
	id := idOf(j.Lang, j.Key)
	q.mu.Lock()
	defer q.mu.Unlock()
	r, held := q.renew[id]
	if _, waits := q.jobs[id]; waits || q.earlyNow == id || q.cooling[id].until.After(q.now()) || !held && len(q.renew) >= q.set.CoolingMax {
		return
	}
	q.renew[id] = renewal{job: j, shown: r.shown + 1}
	q.kick()
}

// mayRenew is whether a sentence to renew may begin now. Under q.mu.
func (q *Queue) mayRenew() bool { return len(q.renew) > 0 && !q.now().Before(q.renewAfter) }

// renewed ends the renewal in flight that no reader came to wait for: after
// one that failed none begins for Settings.RetryCool, and one the translator
// could not take waits again; true for that one. A refused sentence and one
// another process holds say nothing about the next. Under q.mu.
func (q *Queue) renewed(got outcome) bool {
	id := q.renewNow
	q.renewNow = ""
	if got.ok || got.final() || got.stopped || got.retry && !got.down {
		return false
	}
	q.renewAfter = q.now().Add(q.set.RetryCool)
	if got.down {
		q.renew[id] = q.renewing
	}
	return got.down
}

// mostShown is the sentence to renew most answers showed, of those shown as
// often one whose route ends in the model just used. Under q.mu.
func (q *Queue) mostShown() string {
	best, rank := "", 0
	for id, r := range q.renew {
		n := 2 * r.shown
		if route := translation.Routes[r.job.Lang]; route[len(route)-1] == q.lastModel {
			n++
		}
		if n > rank || n == rank && id < best {
			best, rank = id, n
		}
	}
	return best
}

// Early hands over the sentences no answer has shown yet, the most wanted
// first, with the languages they were chosen for: they take the place of
// those handed over before that still wait, so one no longer wanted is not
// asked. One a visitor waits for, one in flight and one cooling are left
// out, and so are those over Settings.MaxPending.
func (q *Queue) Early(langs []string, jobs []translation.Job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	was := q.earlyJobs
	q.early, q.earlyJobs, q.earlyLangs = nil, map[string]translation.Job{}, langs
	for _, j := range jobs {
		if len(q.early) >= q.set.MaxPending {
			break
		}
		id := idOf(j.Lang, j.Key)
		_, served := translation.Routes[j.Lang]
		_, shown := q.jobs[id]
		_, twice := q.earlyJobs[id]
		if !served || shown || twice || j.Slots > translation.MaxSlots || q.earlyNow == id || q.cooling[id].until.After(q.now()) {
			continue
		}
		if _, ok := was[id]; !ok {
			q.n.EarlyQueued++
		}
		q.early, q.earlyJobs[id] = append(q.early, id), j
	}
	q.kick()
}

// dropEarly takes a sentence out of those no answer has shown. Under q.mu.
func (q *Queue) dropEarly(id string) {
	if _, ok := q.earlyJobs[id]; ok {
		delete(q.earlyJobs, id)
		q.early = slices.DeleteFunc(q.early, func(e string) bool { return e == id })
	}
}

// earlyLeft is how many calls for sentences no answer has shown may still
// be made in the hour before now. Under q.mu.
func (q *Queue) earlyLeft() int {
	since := q.now().Add(-time.Hour)
	q.earlyCalls = slices.DeleteFunc(q.earlyCalls, func(t time.Time) bool { return !t.After(since) })
	return q.set.EarlyCalls - len(q.earlyCalls)
}

// mayCall is whether the asking's next call may be made: always for a
// visitor's sentence; for one no answer has shown only while no visitor's
// waits or is in flight, for it holds a writer connection the visitor's
// needs, and while the hour's calls are not spent; and it is counted.
func (q *Queue) mayCall(a *asking) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.earlyNow != a.id {
		return true
	}
	if len(q.jobs) > 0 || q.earlyLeft() <= 0 {
		return false
	}
	q.earlyCalls = append(q.earlyCalls, q.now())
	q.n.EarlyCalls++
	return true
}

// tally counts one sentence of the asking: in visitor, or in early while no
// answer has shown it.
func (q *Queue) tally(a *asking, visitor, early *int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.earlyNow == a.id {
		visitor = early
	}
	*visitor++
}

// Touch records that an answer read the rows (lang, model, keys): each is
// touched at most once a day, on the next flush.
func (q *Queue) Touch(lang, model string, keys []string) {
	day := q.now().UTC().Format(time.DateOnly)
	k := lang + "|" + model
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, key := range keys {
		id := k + "|" + key
		if q.touched[id] == day {
			continue
		}
		if len(q.touched) >= q.set.TouchedMax {
			clear(q.touched)
		}
		q.touched[id] = day
		if q.touches[k] == nil {
			q.touches[k] = map[string]bool{}
		}
		q.touches[k][key] = true
	}
}

// Mark is the moment an answer reads the cache at, for Landed.
func (q *Queue) Mark() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.landings
}

// Landed reports whether the cache holds the translation of one of keys in
// lang that it did not at mark, as far as this fill knows; true too for a
// mark older than its memory.
func (q *Queue) Landed(mark uint64, lang string, keys []string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return mark < q.landedFrom || slices.ContainsFunc(keys, func(k string) bool { return q.landed[idOf(lang, k)] > mark })
}

// land records that the cache holds a sentence.
func (q *Queue) land(lang, key string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.landed) >= q.set.TouchedMax {
		clear(q.landed)
		q.landedFrom = q.landings + 1
	}
	q.landings++
	q.landed[idOf(lang, key)] = q.landings
}

// Pending is how many sentences wait or are in flight.
func (q *Queue) Pending() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.jobs)
}

// Counts are the counters since start.
func (q *Queue) Counts() Counts {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.n
}

// Held is how many sentences are cooling and how many touches of the day
// are remembered.
func (q *Queue) Held() (cooling, touched int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.cooling), len(q.touched)
}

// Drain waits until no sentence waits or is in flight, then writes the
// touches: the tests' door, and the shutdown's (Shutdown). Once the
// queue's context has ended it waits only for the sentences in flight.
// When ctx ends first, the sentences in flight are cut off (the context
// of their calls ends) and Drain returns.
func (q *Queue) Drain(ctx context.Context) {
	q.mu.Lock()
	q.kick()
	idle := q.idle
	q.mu.Unlock()
	if idle != nil {
		select {
		case <-idle:
		case <-ctx.Done():
			q.abort()
		}
	}
	q.flush(ctx)
}

// Shutdown is the process's last door, called once the queue's context has
// ended: Drain, for at most Settings.DrainTimeout.
func (q *Queue) Shutdown(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, q.set.DrainTimeout)
	defer cancel()
	q.Drain(ctx)
}

// Report logs the window's counts (LogStats) every Settings.StatsEvery
// until ctx ends; it returns at once when StatsEvery is 0.
func (q *Queue) Report(ctx context.Context) {
	if q.set.StatsEvery <= 0 {
		return
	}
	t := time.NewTicker(q.set.StatsEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			q.LogStats()
		}
	}
}

// LogStats logs one line: what the queue did since the line before (or its
// start), and what it holds now.
func (q *Queue) LogStats() {
	q.mu.Lock()
	n, was := q.n, q.reported
	q.reported = n
	pending, cooling, renew := len(q.jobs), len(q.cooling), len(q.renew)
	shown, early, langs := len(q.shown), len(q.early), strings.Join(q.earlyLangs, ",")
	clear(q.shown)
	q.mu.Unlock()
	q.log.Info("translation fill: the window's sentences", "kind", "translation_fill_stats", "window", q.set.StatsEvery.String(),
		"shown_pending", n.Shown-was.Shown, "shown_sentences", shown, "queued", n.Queued-was.Queued, "joined", n.Joined-was.Joined, "cooling_hit", n.Held-was.Held,
		"full", n.Full-was.Full, "displaced", n.Displaced-was.Displaced, "often", n.Often-was.Often, "too_long", n.TooLong-was.TooLong, "stored", n.Stored-was.Stored, "refused", n.Refused-was.Refused, "refused_length", n.RefusedLength-was.RefusedLength, "failed", n.Failed-was.Failed,
		"skipped", n.Skipped-was.Skipped, "stopped", n.Stopped-was.Stopped,
		"rescued_curly", n.RescuedCurly-was.RescuedCurly, "rescued_x", n.RescuedX-was.RescuedX, "rescued_hash", n.RescuedHash-was.RescuedHash, "form_calls", n.FormCalls-was.FormCalls,
		"rescued_together", n.RescuedTogether-was.RescuedTogether, "together_calls", n.TogetherCalls-was.TogetherCalls,
		"early_queued", n.EarlyQueued-was.EarlyQueued, "early_stored", n.EarlyStored-was.EarlyStored, "early_refused", n.EarlyRefused-was.EarlyRefused,
		"early_failed", n.EarlyFailed-was.EarlyFailed, "early_left", n.EarlyLeft-was.EarlyLeft, "early_calls", n.EarlyCalls-was.EarlyCalls,
		"early_languages", langs, "early_now", early,
		"pending_now", pending, "cooling_now", cooling, "renew_now", renew)
}

// kick starts workers up to Settings.Workers while jobs wait, one of them
// for the sentences no answer has shown and those to renew. Under q.mu.
func (q *Queue) kick() {
	early := 0
	if q.earlyNow != "" || len(q.jobs) == 0 && (q.mayRenew() || len(q.early) > 0 && q.earlyLeft() > 0) {
		early = 1
	}
	for q.running < min(q.set.Workers, len(q.jobs)+early) {
		if q.running == 0 {
			q.idle = make(chan struct{})
		}
		q.running++
		go q.work()
	}
}

// pick is the visitors' sentence to take (choose); when none waits nor is in flight, one no
// answer has shown is picked the same way, one at a time and within the
// hour's calls; and else the one to renew most answers showed. Under q.mu.
func (q *Queue) pick() (string, translation.Job, bool) {
	if q.ctx.Err() != nil {
		// Shutting down: no new sentence is begun; those waiting are
		// asked again by the next process's answers.
		return "", translation.Job{}, false
	}
	if id := q.choose(); id != "" {
		return id, q.jobs[id], true
	}
	if len(q.jobs) > 0 || q.earlyNow != "" {
		return "", translation.Job{}, false
	}
	if len(q.early) > 0 && q.earlyLeft() > 0 {
		id := q.next(q.early, q.earlyJobs, q.lastModel)
		job := q.earlyJobs[id]
		q.dropEarly(id)
		q.earlyNow = id
		return id, job, true
	}
	if !q.mayRenew() {
		return "", translation.Job{}, false
	}
	id := q.mostShown()
	q.renewNow, q.renewing = id, q.renew[id]
	q.wait(id, q.renewing.job)
	return id, q.renewing.job, true
}

// choose is the waiting sentence to take, empty when none waits: the next of
// the language being taken, for at most Settings.RunMost in a row, then the
// oldest of the highest rank, whose language is taken from then on. One in
// Settings.OldestEvery, of a language's sentences and of the choices of a
// language, is the oldest waiting, whatever its rank: none waits without end.
// A sentence the translator did not translate ends its language's run, and the
// other languages of the rank go before it (healthy).
// Where a language has no such run, that of the model just used goes first
// within the rank. Under q.mu.
func (q *Queue) choose() string {
	waiting := slices.DeleteFunc(slices.Clone(q.order), func(id string) bool { return q.busy[id] })
	oldest := func(n int) bool { return q.set.OldestEvery > 0 && n%q.set.OldestEvery == 0 }
	model := q.lastModel
	if q.set.RunMost > 1 {
		model = ""
		if q.run < q.set.RunMost {
			same := slices.DeleteFunc(slices.Clone(waiting), func(id string) bool { return q.jobs[id].Lang != q.runLang })
			if len(same) > 0 {
				if q.run++; oldest(q.run) {
					return same[0]
				}
				return q.next(same, q.jobs, model)
			}
		}
	}
	if len(waiting) == 0 {
		return ""
	}
	id := waiting[0]
	if q.runs++; !oldest(q.runs) {
		id = q.next(q.healthy(waiting), q.jobs, model)
	}
	q.runLang, q.run = q.jobs[id].Lang, 1
	return id
}

// healthy are the sentences of the highest rank of waiting in a language that is
// not failing; when there is none, waiting, and no language is failing any more,
// so each is tried again in its turn. Under q.mu.
func (q *Queue) healthy(waiting []string) []string {
	if len(q.failing) == 0 {
		return waiting
	}
	var top turn
	for _, id := range waiting {
		r, _ := q.weight(id, q.jobs[id])
		top = max(top, r)
	}
	out := slices.DeleteFunc(slices.Clone(waiting), func(id string) bool {
		r, _ := q.weight(id, q.jobs[id])
		return r < top || q.failing[q.jobs[id].Lang]
	})
	if len(out) == 0 {
		clear(q.failing)
		return waiting
	}
	return out
}

// ran notes how the asking of a sentence in lang ended: one the translator did
// not translate ends the run of its language, one it did makes the language
// whole again. A sentence another process holds, or one refused for its own
// text, says nothing of the translator. Under q.mu.
func (q *Queue) ran(lang string, got outcome) {
	switch {
	case got.ok:
		delete(q.failing, lang)
	case q.set.RunMost > 1 && (got.down || got == outcome{}):
		q.failing[lang] = true
		if q.runLang == lang {
			q.runLang = ""
		}
	}
}

// next is, of order's jobs of the highest rank, one whose route ends in model
// before the others, then the one most answers showed (weight), then the
// oldest; empty when there is none. None of them is in flight:
// choose leaves those out, and a sentence no answer has shown is taken out when
// it is picked. Under q.mu.
func (q *Queue) next(order []string, jobs map[string]translation.Job, model string) string {
	first, same := "", false
	var rank turn
	var shown int
	for _, id := range order {
		r, n := q.weight(id, jobs[id])
		route := translation.Routes[jobs[id].Lang]
		fits := route[len(route)-1] == model
		if first == "" || r > rank || r == rank && (fits && !same || fits == same && n > shown) {
			first, same, rank, shown = id, fits, r, n
		}
	}
	return first
}

func (q *Queue) work() {
	for {
		q.mu.Lock()
		id, job, ok := q.pick()
		if !ok {
			q.running--
			if q.running == 0 {
				close(q.idle)
				q.idle = nil
			}
			q.mu.Unlock()
			return
		}
		q.busy[id] = true
		q.mu.Unlock()

		a := &asking{id: id, answers: map[string]translation.Outcome{}}
		got := q.patiently(a, job)
		if q.settle(id, job.Lang, got) {
			q.flush(q.inflight)
		}
	}
}

// patiently is ensure, asked again while the translator says to wait.
func (q *Queue) patiently(a *asking, job translation.Job) outcome {
	got := q.ensure(a, job, job.Lang)
	for asked := 1; got.wait != "" && asked < q.set.WaitAsks; asked++ {
		q.sleep(q.ctx, q.set.WaitPoll)
		if q.ctx.Err() != nil {
			// shutting down: not asked again; the next process's
			// answers hand the sentence over again
			q.tally(a, &q.n.Stopped, &q.n.EarlyLeft)
			return outcome{stopped: true}
		}
		got = q.ensure(a, job, job.Lang)
	}
	if got.wait == elsewhere {
		// whoever held the row let go of it without a translation, or
		// holds it still: asked again soon
		return outcome{retry: true}
	}
	if got.wait != "" {
		q.tally(a, &q.n.Failed, &q.n.EarlyFailed)
		q.log.Warn("the translator did not translate a message sentence: shown German-only", "kind", "translation_failed", "reason", got.wait, "model", got.model, "asks", q.set.WaitAsks)
		return outcome{retry: true, down: true}
	}
	return got
}

// settle takes the sentence that was worked on out of the queue, sets when it
// may be asked again, and says whether the uses are due to be written.
func (q *Queue) settle(id, lang string, got outcome) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.ran(lang, got)
	delete(q.jobs, id)
	delete(q.busy, id)
	if q.earlyNow == id {
		q.earlyNow = ""
	}
	if i := slices.Index(q.order, id); i >= 0 {
		q.order = append(q.order[:i], q.order[i+1:]...)
	}
	again := q.renewNow == id && q.renewed(got)
	if got.ok || got.final() {
		delete(q.asked, id)
	}
	switch {
	case got.stopped, got.left, again:
	case !got.ok:
		q.cool(id, got)
	}
	return q.now().Sub(q.lastFlush) >= q.set.TouchFlush
}

func (q *Queue) count(f func(*Counts)) {
	q.mu.Lock()
	defer q.mu.Unlock()
	f(&q.n)
}

// cool keeps a sentence from being asked again, for as long as what ended its
// asking says, and one whose English was refused before no longer than that
// English (outcome.until); over Settings.CoolingMax the lapsed entries go, then the
// oldest. Under q.mu.
func (q *Queue) cool(id string, got outcome) {
	pause := q.set.FailureCool
	switch {
	case got.retry:
		pause = q.set.RetryCool
	case got.refused:
		pause = q.set.RefusedCool
	case got.long:
		pause = q.set.LongCool
	}
	until := got.until
	if until.IsZero() {
		until = q.now().Add(pause)
	}
	if _, ok := q.cooling[id]; !ok && len(q.cooling) >= q.set.CoolingMax {
		now := q.now()
		kept := q.coolOrder[:0]
		for _, k := range q.coolOrder {
			if c, ok := q.cooling[k]; ok && c.until.After(now) {
				kept = append(kept, k)
			} else {
				delete(q.cooling, k)
			}
		}
		q.coolOrder = kept
		for len(q.cooling) >= q.set.CoolingMax {
			delete(q.cooling, q.coolOrder[0])
			q.coolOrder = q.coolOrder[1:]
		}
	}
	if _, ok := q.cooling[id]; !ok {
		q.coolOrder = append(q.coolOrder, id)
	}
	q.cooling[id] = cooled{until: until, got: got}
}

// outcome is ensure's answer: the text (ok), or a retry soon, or a wait
// for an answer that is coming, or left for the next hand-over (a sentence
// no answer has shown), or refused (the pinned model's own answer
// breaks a placeholder in every form, grouped too), or nothing (none of these).
type outcome struct {
	text               string
	ok, retry, stopped bool
	// down is a retry because the translator could not take the sentence, or
	// the names near it could not be read: the next would fare no better.
	down    bool
	left    bool
	refused bool
	// long is a sentence longer than the model reads, with no place to cut
	// it, or whose answer found no end.
	long bool
	// length is a refused one whose translation was longer than its German
	// text allows.
	length bool
	// until is when a final outcome ends that was not asked for now but
	// taken from the asking before (ended).
	until       time.Time
	wait, model string
}

// final tells whether the same model would answer the sentence the same way.
func (o outcome) final() bool { return o.refused || o.long }

// counter is the count of the sentences that ended as o, a final outcome.
func (o outcome) counter(n *Counts) *int {
	if o.long {
		return &n.TooLong
	}
	return &n.Refused
}

// ended is how the sentence's last asking in lang ended, while it cools and
// where another would end the same way.
func (q *Queue) ended(lang, key string) (outcome, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	c := q.cooling[idOf(lang, key)]
	c.got.until = c.until
	return c.got, c.got.final() && c.until.After(q.now())
}

// ensure is the cached translation of the job in lang under its route's
// model, translated (and its English pivot) when absent.
func (q *Queue) ensure(a *asking, job translation.Job, lang string) outcome {
	steps := translation.Routes[lang]
	model, _ := translation.CacheModel(lang)
	have, found, err := q.w.Has(q.inflight, job.Key, lang, model)
	if err != nil {
		return q.stored(a, err)
	}
	if found {
		return q.held(a, job, lang, model, have)
	}
	if got, ok := q.ended(lang, job.Key); ok {
		// its English was asked for before, for another language
		q.tally(a, got.counter(&q.n), &q.n.EarlyRefused)
		if got.length {
			q.count(func(n *Counts) { n.RefusedLength++ })
		}
		return got
	}
	input := job.Text
	if len(steps) == 2 {
		en := q.ensure(a, job, "en")
		if en.final() {
			q.mu.Lock()
			q.cool(idOf("en", job.Key), en)
			q.mu.Unlock()
		}
		if !en.ok {
			return en
		}
		input = en.text
	}
	step := steps[len(steps)-1]
	near, err := q.near(a, job)
	if err != nil {
		q.tally(a, &q.n.Failed, &q.n.EarlyFailed)
		q.log.Warn("the names near a sentence could not be read: it is asked later", "kind", "translation_failed", "reason", "names", "err", err.Error())
		return outcome{retry: true, down: true}
	}
	masked, given := translation.MaskNames(input, near, job.Slots)
	sent := job
	sent.Slots += len(given)
	sent.Kinds = append(slices.Clone(job.Kinds), slices.Repeat([]translation.SlotKind{translation.SlotName}, len(given))...)
	var got outcome
	inserted, form := false, ""
	locked, err := q.w.Locked(q.inflight, job.Key, lang, model, func(have string, found bool) (string, bool) {
		if found {
			got = q.held(a, job, lang, model, have)
			return "", false
		}
		a.since = q.now()
		out, intact, used := q.translate(a, step, masked, sent)
		q.mu.Lock()
		q.lastModel = step
		q.mu.Unlock()
		switch {
		case !out.OK():
			got = q.unanswered(a, job, lang, out.Reason, step)
		case out.Model != translation.ModelVersion(step) || !intact:
			got = q.refuse(a, job, lang, step, out.Model, masked, sent)
		default:
			text := translation.FillNames(strings.TrimSpace(out.Text), job.Slots, given)
			if q.set.Length.TooLong(job.Text, text) {
				got = q.tooLong(a, job, lang, model, false)
				break
			}
			got, inserted, form = outcome{text: text, ok: true}, true, used
			return got.text, true
		}
		return "", false
	})
	if err != nil {
		return q.stored(a, err)
	}
	if !locked {
		return q.leave(a)
	}
	if inserted {
		q.wrote(a, job, lang, model, form)
	}
	return got
}

// held is a stored translation as ensure answers it: refused when it is longer
// than its German text allows. Its row stays as it is.
func (q *Queue) held(a *asking, job translation.Job, lang, model, text string) outcome {
	if q.set.Length.TooLong(job.Text, text) {
		return q.tooLong(a, job, lang, model, true)
	}
	q.land(lang, job.Key)
	return outcome{text: text, ok: true}
}

// tooLong refuses a translation longer than its German text allows, one just
// made or one stored before.
func (q *Queue) tooLong(a *asking, job translation.Job, lang, model string, stored bool) outcome {
	q.tally(a, &q.n.Refused, &q.n.EarlyRefused)
	q.count(func(n *Counts) { n.RefusedLength++ })
	q.log.Warn("a translation was refused: shown German-only", "kind", "translation_refused", "key", job.Key, "lang", lang, "model", model, "why", "length", "stored", stored)
	return outcome{refused: true, length: true}
}

// wrote counts a translation stored now, and logs the way it came when that
// was not the first.
func (q *Queue) wrote(a *asking, job translation.Job, lang, model, form string) {
	q.land(lang, job.Key)
	if form != translation.Forms[0].Name {
		q.log.Info("a translation the brackets broke was stored another way", "kind", "translation_rescued", "key", job.Key, "lang", lang, "model", model, "way", form)
	}
	q.tally(a, &q.n.Stored, &q.n.EarlyStored)
	q.count(func(n *Counts) { n.rescued(form) })
}

// refuse is the outcome of a translation of another model version, or one that
// lost a placeholder.
func (q *Queue) refuse(a *asking, job translation.Job, lang, step, served, masked string, sent translation.Job) outcome {
	q.tally(a, &q.n.Refused, &q.n.EarlyRefused)
	why := "placeholders"
	if served != translation.ModelVersion(step) {
		why = "model"
	}
	q.log.Warn("a translation was refused: shown German-only", "kind", "translation_refused", "key", job.Key, "lang", lang, "model", step, "served", served, "why", why,
		"placeholders", sent.Slots, "together", translation.Group(masked, sent.Kinds, translation.Models[step]).Slots)
	return outcome{refused: why == "placeholders"}
}

// unanswered is the outcome of a call that brought no translation.
func (q *Queue) unanswered(a *asking, job translation.Job, lang string, reason translation.Reason, step string) outcome {
	switch reason {
	case translation.Taken, translation.Loading, later:
		return outcome{wait: string(reason), model: step}
	case yielded:
		return q.leave(a)
	case translation.TooLong, translation.Endless:
		q.tally(a, &q.n.TooLong, &q.n.EarlyRefused)
		q.log.Warn("a sentence, or the model's answer to it, is longer than the model takes: shown German-only", "kind", "translation_refused", "key", job.Key, "lang", lang, "model", step, "why", string(reason))
		return outcome{long: true}
	}
	q.tally(a, &q.n.Failed, &q.n.EarlyFailed)
	q.log.Warn("the translator did not translate a message sentence: shown German-only", "kind", "translation_failed", "reason", string(reason), "model", step)
	down := reason == translation.Busy || reason == translation.Timeout || reason == translation.Unavailable
	return outcome{retry: down, down: down}
}

// rescued counts a translation stored in another form than the first.
func (n *Counts) rescued(form string) {
	switch form {
	case "curly":
		n.RescuedCurly++
	case "x":
		n.RescuedX++
	case "hash":
		n.RescuedHash++
	case together:
		n.RescuedTogether++
	}
}

// near are the names near the job's point its German holds, read once for the
// sentence's asking.
func (q *Queue) near(a *asking, job translation.Job) (translation.NameSet, error) {
	if a.near != nil || q.names == nil || job.At == nil {
		return a.near, nil
	}
	words := translation.NameCandidates(job.Text)
	if len(words) == 0 {
		return nil, nil
	}
	found, err := q.names.NamesNear(q.inflight, *job.At, words, q.set.NameStreetM, q.set.NamePlaceM)
	if err != nil {
		return nil, err
	}
	a.near = translation.NameSet{}
	for _, n := range found {
		a.near[n] = true
	}
	return a.near, nil
}

// leave is the outcome of a sentence not asked for now: another holds its
// row, or it gave way (yielded). One no answer has shown is left for the next
// hand-over; a visitor's is waited for (elsewhere), counted skipped once: the
// answer that showed it pending is told as soon as the other stored it.
func (q *Queue) leave(a *asking) outcome {
	q.mu.Lock()
	early := q.earlyNow == a.id
	q.mu.Unlock()
	if early || !a.skipped {
		q.tally(a, &q.n.Skipped, &q.n.EarlyLeft)
	}
	if early {
		return outcome{left: true}
	}
	a.skipped = true
	return outcome{wait: elsewhere}
}

// elsewhere is the wait for a row another process holds.
const elsewhere = "elsewhere"

// together is the way after the forms that carried a sentence, named as a
// form is: what belongs together as one placeholder.
const together = "together"

// later is the reason of a sentence whose asking stopped at
// Settings.AskTime: it goes on with the next ask.
const later translation.Reason = "time"

// yielded is the reason of a sentence no answer has shown that made no
// further call (mayCall).
const yielded translation.Reason = "yielded"

// asking is what one sentence's asking keeps while it lasts, over every ask
// of it (Settings.WaitAsks) and both steps of a pivot: the answers the
// translator gave, by step and text, so none is asked for twice. since is
// when the ask that holds the row's lock began.
type asking struct {
	// id is the sentence's in the queue.
	id      string
	answers map[string]translation.Outcome
	since   time.Time
	// skipped is set once another held the sentence's row.
	skipped bool
	// near are the names near the sentence's point; nil until read.
	near translation.NameSet
}

// translate asks the translator for input in step until an answer carries
// every placeholder of the job exactly once (#105 E1): in each form (ask),
// then with what belongs together as one placeholder (translation.Group).
// It answers the translation, whether it did, and the name of the form or
// the way that carried it. A call the translator does not answer, or
// answers from another model version, ends the asking.
func (q *Queue) translate(a *asking, step, input string, job translation.Job) (translation.Outcome, bool, string) {
	if !translation.HasWord(input) {
		// names alone: nothing is left for the machine
		return translation.Outcome{Text: input, Model: translation.ModelVersion(step)}, true, translation.Forms[0].Name
	}
	out, intact, form := q.ask(a, step, input, job.Slots, false)
	if intact || !pinned(out, step) {
		return out, intact, form
	}
	g := translation.Group(input, job.Kinds, translation.Models[step])
	if g.Slots >= job.Slots {
		return out, false, ""
	}
	if translation.HasWord(g.Text) {
		if out, intact, _ = q.ask(a, step, g.Text, g.Slots, true); !intact {
			return out, false, ""
		}
	} else {
		// nothing is left for the machine: the table's words are all of it
		out.Text = g.Text
	}
	out.Text, intact = g.Read(out.Text)
	return out, intact && translation.PlaceholdersIntact(out.Text, job.Slots), together
}

// pinned tells whether an outcome is a translation by step's pinned model.
func pinned(out translation.Outcome, step string) bool {
	return out.OK() && out.Model == translation.ModelVersion(step)
}

// ask asks the translator for input in step, in each placeholder form that
// fits it (translation.Forms) until an answer carries every one of its slots
// placeholders exactly once and, for a grouped text, holds a word: the
// answer, read back into brackets, whether it did, and the name of the form
// that carried it. A form whose call the translator does not answer, or
// answers from another model version, ends the asking with that answer; the
// next form is asked only for a translation that dropped, doubled or broke
// a placeholder, or that found no end (translation.Endless). An answer the asking already holds is not asked for again.
// No call begins once the lock is held for Settings.AskTime (later), nor for
// a sentence no answer has shown that has to give way (yielded).
func (q *Queue) ask(a *asking, step, input string, slots int, grouped bool) (translation.Outcome, bool, string) {
	out := translation.Outcome{Model: translation.ModelVersion(step)}
	for i, f := range translation.Forms {
		if !f.Fits(input) {
			continue
		}
		text := f.Encode(input)
		got, held := a.answers[step+":"+text]
		if !held {
			if got = q.call(a, step, text, i, grouped); !pinned(got, step) && got.Reason != translation.Endless {
				return got, false, ""
			}
			a.answers[step+":"+text] = got
		}
		if out = got; !out.OK() {
			continue
		}
		out.Text = f.Decode(out.Text)
		if translation.PlaceholdersIntact(out.Text, slots) && (!grouped || translation.HasWord(out.Text)) {
			return out, true, f.Name
		}
	}
	return out, false, ""
}

// call asks the translator for text once, written in the form at place form,
// unless the sentence's time is over or a reader's sentence waits.
func (q *Queue) call(a *asking, step, text string, form int, grouped bool) translation.Outcome {
	if q.now().Sub(a.since) >= q.set.AskTime {
		return translation.Outcome{Reason: later}
	}
	if !q.mayCall(a) {
		return translation.Outcome{Reason: yielded}
	}
	switch {
	case grouped:
		q.count(func(n *Counts) { n.TogetherCalls++ })
	case form > 0:
		q.count(func(n *Counts) { n.FormCalls++ })
	}
	return q.tr.Translate(q.inflight, step, text)
}

// stored counts and logs a cache that could not be read or written.
func (q *Queue) stored(a *asking, err error) outcome {
	q.tally(a, &q.n.Failed, &q.n.EarlyFailed)
	q.log.Warn("a translation could not be stored", "kind", "translation_failed", "reason", "db", "err", err.Error())
	return outcome{}
}

// flush writes the touches held.
func (q *Queue) flush(ctx context.Context) {
	q.mu.Lock()
	q.lastFlush = q.now()
	batch := q.touches
	q.touches = map[string]map[string]bool{}
	q.mu.Unlock()
	for k, keys := range batch {
		lang, model, _ := strings.Cut(k, "|")
		list := make([]string, 0, len(keys))
		for key := range keys {
			list = append(list, key)
		}
		if err := q.w.Touch(ctx, lang, model, list); err != nil {
			q.log.Warn("translation cache: last use not recorded", "kind", "translation_touch_failed", "err", err.Error())
		}
	}
}
