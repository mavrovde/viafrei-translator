package translate_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/app/translate"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

type row struct{ key, lang, model string }

// cache is the writer's stand-in: rows, a lock someone else may hold, and
// failures on demand.
type cache struct {
	mu        sync.Mutex
	rows      map[row]string
	lockedOut bool
	hasErr    error
	lockErr   error
	touchErr  error
	// sneak is a row another writer stores between Has and the lock.
	sneak   map[row]string
	touched map[string][]string
}

func newCache() *cache { return &cache{rows: map[row]string{}, touched: map[string][]string{}} }

func (c *cache) Has(_ context.Context, key, lang, model string) (string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hasErr != nil {
		return "", false, c.hasErr
	}
	t, ok := c.rows[row{key, lang, model}]
	return t, ok, nil
}

func (c *cache) Locked(_ context.Context, key, lang, model string, fill func(string, bool) (string, bool)) (bool, error) {
	c.mu.Lock()
	if c.lockErr != nil {
		defer c.mu.Unlock()
		return false, c.lockErr
	}
	if c.lockedOut {
		defer c.mu.Unlock()
		return false, nil
	}
	r := row{key, lang, model}
	if t, ok := c.sneak[r]; ok {
		c.rows[r] = t
	}
	have, found := c.rows[r]
	c.mu.Unlock()
	text, ok := fill(have, found)
	if ok {
		c.mu.Lock()
		if _, there := c.rows[r]; !there {
			c.rows[r] = text
		}
		c.mu.Unlock()
	}
	return true, nil
}

func (c *cache) Touch(_ context.Context, lang, model string, keys []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.touchErr != nil {
		return c.touchErr
	}
	slices.Sort(keys)
	c.touched[lang+"|"+model] = append(c.touched[lang+"|"+model], keys...)
	return nil
}

// stub is the translator's stand-in: an answer per model, or a script of
// answers.
type stub struct {
	mu     sync.Mutex
	calls  []string
	script []translation.Outcome
	answer func(model, text string) translation.Outcome
}

func (s *stub) Translate(_ context.Context, model, text string) translation.Outcome {
	s.mu.Lock()
	s.calls = append(s.calls, model+":"+text)
	if len(s.script) > 0 {
		o := s.script[0]
		s.script = s.script[1:]
		s.mu.Unlock()
		return o
	}
	s.mu.Unlock()
	if s.answer == nil {
		return translation.Outcome{Reason: translation.Unavailable}
	}
	return s.answer(model, text)
}

func (s *stub) asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// echo translates by tagging the text with the target.
func echo(model, text string) translation.Outcome {
	return translation.Outcome{Model: translation.ModelVersion(model), Text: " " + translation.Models[model].Tgt + "(" + text + ") "}
}

var settings = translate.Settings{MaxPending: 4, CoolingMax: 3, TouchedMax: 100, WaitAsks: 3, Workers: 1,
	FailureCool: time.Hour, RefusedCool: 24 * time.Hour, RetryCool: time.Minute, WaitPoll: time.Millisecond, TouchFlush: time.Minute, DrainTimeout: time.Minute, AskTime: 5 * time.Second}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func queue(t *testing.T, c *cache, s *stub, set translate.Settings) (*translate.Queue, *clock, *bytes.Buffer) {
	t.Helper()
	clk := &clock{t: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}
	var log bytes.Buffer
	q := translate.New(context.Background(), c, s, set, clk.now, slog.New(slog.NewTextHandler(&log, nil))).
		WithSleep(func(context.Context, time.Duration) {})
	return q, clk, &log
}

func job(lang, text string) translation.Job {
	return translation.Job{Key: translation.Key(text), Lang: lang, Text: text}
}

func model(lang string) string { m, _ := translation.CacheModel(lang); return m }

// TestTheFillStoresAndPivotsThroughEnglish: a direct route stores one row;
// a pivot language stores the English row first and translates it, the
// English row reused by the next pivot language; a row already there is
// not asked again.
func TestTheFillStoresAndPivotsThroughEnglish(t *testing.T) {
	c, s := newCache(), &stub{answer: echo}
	q, _, _ := queue(t, c, s, settings)
	j := job("ru", "Unfall.")
	if r := q.Enqueue(j); r != translate.Queued {
		t.Fatal(r)
	}
	q.Drain(context.Background())
	if c.rows[row{j.Key, "en", model("en")}] != "en(Unfall.)" || c.rows[row{j.Key, "ru", model("ru")}] != "ru(en(Unfall.))" {
		t.Errorf("rows %v", c.rows)
	}
	q.Enqueue(job("tr", "Unfall."))
	q.Enqueue(job("ru", "Unfall."))
	q.Drain(context.Background())
	if got := s.asked(); !slices.Equal(got, []string{"opus-mt-de-en:Unfall.", "opus-mt-en-ru:en(Unfall.)", "opus-mt-tc-big-en-tr:en(Unfall.)"}) {
		t.Errorf("asked %v", got)
	}
	if n := q.Counts(); n.Stored != 3 || n.Failed != 0 {
		t.Errorf("%+v", n)
	}
	if q.Pending() != 0 {
		t.Error("pending")
	}
}

// TestTheFillWaitsForAnAnswerThatIsComing: taken and loading are asked
// again; past WaitAsks the sentence fails and cools for RetryCool.
func TestTheFillWaitsForAnAnswerThatIsComing(t *testing.T) {
	c := newCache()
	s := &stub{answer: echo, script: []translation.Outcome{{Reason: translation.Taken}, {Reason: translation.Loading}}}
	q, clk, _ := queue(t, c, s, settings)
	j := job("en", "Stau.")
	q.Enqueue(j)
	q.Drain(context.Background())
	if c.rows[row{j.Key, "en", model("en")}] != "en(Stau.)" || len(s.asked()) != 3 {
		t.Errorf("rows %v asked %v", c.rows, s.asked())
	}
	s.script = []translation.Outcome{{Reason: translation.Taken}, {Reason: translation.Taken}, {Reason: translation.Taken}}
	k := job("en", "Glätte.")
	q.Enqueue(k)
	q.Drain(context.Background())
	if q.Counts().Failed != 1 || q.Enqueue(k) != translate.Cooling {
		t.Errorf("%+v", q.Counts())
	}
	clk.add(time.Minute + time.Second)
	if q.Enqueue(k) != translate.Queued {
		t.Error("not asked again after the retry cool")
	}
	q.Drain(context.Background())
}

// TestTheFillCoolsWhatTheTranslatorRefuses: busy, too slow or unreachable
// is asked again after RetryCool; unsupported and a wrong model after
// FailureCool; an invented placeholder, which the same model would invent
// again, after RefusedCool (#105 E1); and nothing is stored.
func TestTheFillCoolsWhatTheTranslatorRefuses(t *testing.T) {
	for _, k := range []struct {
		out  translation.Outcome
		cool time.Duration
	}{
		{translation.Outcome{Reason: translation.Busy}, time.Minute},
		{translation.Outcome{Reason: translation.Timeout}, time.Minute},
		{translation.Outcome{Reason: translation.Unavailable}, time.Minute},
		{translation.Outcome{Reason: translation.Unsupported}, time.Hour},
		{translation.Outcome{Reason: translation.Malformed}, time.Hour},
		{translation.Outcome{Model: "opus-mt-de-en@000000000000", Text: "x"}, time.Hour},
		{translation.Outcome{Model: translation.ModelVersion("opus-mt-de-en"), Text: "x [1]"}, 24 * time.Hour},
	} {
		c := newCache()
		q, clk, log := queue(t, c, &stub{script: slices.Repeat([]translation.Outcome{k.out}, len(translation.Forms))}, settings)
		j := job("en", "Sperrung.")
		q.Enqueue(j)
		q.Drain(context.Background())
		if len(c.rows) != 0 || !strings.Contains(log.String(), "shown German-only") {
			t.Errorf("%+v: rows %v log %s", k.out, c.rows, log)
		}
		clk.add(k.cool - time.Second)
		if q.Enqueue(j) != translate.Cooling {
			t.Errorf("%+v: not cooling", k.out)
		}
		clk.add(2 * time.Second)
		if q.Enqueue(j) != translate.Queued {
			t.Errorf("%+v: still cooling", k.out)
		}
		q.Drain(context.Background())
	}
}

// TestTheFillKeepsEveryNameOnce: a masked sentence's translation is stored
// only when it carries each of its placeholders exactly once; one that
// drops or doubles a name in every placeholder form is refused and nothing is stored, as the
// platform's queue refuses it.
func TestTheFillKeepsEveryNameOnce(t *testing.T) {
	en := translation.ModelVersion("opus-mt-de-en")
	j := translation.Job{Key: translation.Key("[1] zwischen [2] gesperrt."), Lang: "en", Text: "[1] zwischen [2] gesperrt.", Slots: 2}
	for text, stored := range map[string]bool{
		"[1] closed between [2].":     true,
		"[1] closed.":                 false,
		"[1] closed between [1].":     false,
		"[1] closed between [2] [3].": false,
	} {
		c := newCache()
		q, _, _ := queue(t, c, &stub{script: slices.Repeat([]translation.Outcome{{Model: en, Text: text}}, len(translation.Forms))}, settings)
		q.Enqueue(j)
		q.Drain(context.Background())
		if (len(c.rows) == 1) != stored || (q.Counts().Refused == 1) == stored {
			t.Errorf("%q: rows %v counts %+v", text, c.rows, q.Counts())
		}
	}
}

// TestTheFillSkipsALockedRowAndKeepsARowAnotherStored: a row whose lock
// another writer holds is skipped; one another writer stored before the
// lock is kept and not asked; a failed read or write is counted and logged.
func TestTheFillSkipsALockedRowAndKeepsARowAnotherStored(t *testing.T) {
	c, s := newCache(), &stub{answer: echo}
	c.lockedOut = true
	q, _, log := queue(t, c, s, settings)
	q.Enqueue(job("en", "Eins."))
	q.Drain(context.Background())
	if q.Counts().Skipped != 1 || len(s.asked()) != 0 {
		t.Errorf("%+v", q.Counts())
	}
	c.lockedOut = false
	j := job("pl", "Zwei.")
	c.sneak = map[row]string{{j.Key, "pl", model("pl")}: "dwa."}
	q.Enqueue(j)
	q.Drain(context.Background())
	if len(s.asked()) != 0 || c.rows[row{j.Key, "pl", model("pl")}] != "dwa." {
		t.Errorf("asked %v", s.asked())
	}
	c.hasErr = errors.New("down")
	q.Enqueue(job("en", "Drei."))
	q.Drain(context.Background())
	c.hasErr, c.lockErr = nil, errors.New("down")
	q.Enqueue(job("en", "Vier."))
	q.Drain(context.Background())
	if q.Counts().Failed != 2 || !strings.Contains(log.String(), "could not be stored") {
		t.Errorf("%+v %s", q.Counts(), log)
	}
}

// TestEnqueueRefusesWhatItCannotTake: a language no route serves, a
// sentence in flight, and one beyond MaxPending.
func TestEnqueueRefusesWhatItCannotTake(t *testing.T) {
	c := newCache()
	hold := make(chan struct{})
	s := &stub{answer: func(m, x string) translation.Outcome { <-hold; return echo(m, x) }}
	set := settings
	set.MaxPending = 2
	q, _, _ := queue(t, c, s, set)
	if q.Enqueue(job("de", "x.")) != translate.Unsupported {
		t.Error("de")
	}
	a, b := job("en", "A."), job("en", "B.")
	if q.Enqueue(a) != translate.Queued || q.Enqueue(a) != translate.InFlight || q.Enqueue(b) != translate.Queued || q.Enqueue(job("en", "C.")) != translate.Full {
		t.Error("bounds")
	}
	if q.Counts().Full != 1 || q.Pending() != 2 {
		t.Errorf("%+v %d", q.Counts(), q.Pending())
	}
	close(hold)
	q.Drain(context.Background())
}

// TestTheFillKeepsToTheModelJustUsed: of the waiting jobs, one whose route
// ends in the model just used goes first.
func TestTheFillKeepsToTheModelJustUsed(t *testing.T) {
	c := newCache()
	gate := make(chan struct{})
	first := true
	var mu sync.Mutex
	s := &stub{answer: func(m, x string) translation.Outcome {
		mu.Lock()
		f := first
		first = false
		mu.Unlock()
		if f {
			<-gate
		}
		return echo(m, x)
	}}
	q, _, _ := queue(t, c, s, settings)
	q.Enqueue(job("pl", "Eins."))
	q.Enqueue(job("nl", "Zwei."))
	q.Enqueue(job("fr", "Drei."))
	q.Enqueue(job("pl", "Vier."))
	close(gate)
	q.Drain(context.Background())
	if got := s.asked(); !slices.Equal(got, []string{"opus-mt-de-pl:Eins.", "opus-mt-de-pl:Vier.", "opus-mt-de-nl:Zwei.", "opus-mt-de-fr:Drei."}) {
		t.Errorf("order %v", got)
	}
}

// TestTouchesAreWrittenOnceADay: a key read twice a day is touched once;
// the next day again; the memory is cleared at TouchedMax; a flush that
// fails is logged; the work loop flushes every TouchFlush.
func TestTouchesAreWrittenOnceADay(t *testing.T) {
	c := newCache()
	set := settings
	set.TouchedMax = 2
	q, clk, log := queue(t, c, &stub{answer: echo}, set)
	q.Touch("en", "m", []string{"k1", "k2"})
	q.Touch("en", "m", []string{"k1"})
	if _, touched := q.Held(); touched != 2 {
		t.Errorf("held %d", touched)
	}
	q.Drain(context.Background())
	if got := c.touched["en|m"]; !slices.Equal(got, []string{"k1", "k2"}) {
		t.Errorf("touched %v", got)
	}
	q.Touch("en", "m", []string{"k3"}) // over the bound: the day's memory starts again
	clk.add(24 * time.Hour)
	q.Touch("en", "m", []string{"k1"})
	c.touchErr = errors.New("down")
	q.Drain(context.Background())
	if !strings.Contains(log.String(), "last use not recorded") {
		t.Error(log.String())
	}
	c.touchErr = nil
	q.Touch("ru", "m", []string{"k9"})
	clk.add(2 * time.Minute)
	q.Enqueue(job("en", "Fünf."))
	q.Drain(context.Background())
	if !slices.Contains(c.touched["ru|m"], "k9") {
		t.Errorf("%v", c.touched)
	}
}

// TestCoolingIsBounded: over CoolingMax the lapsed entries go first, then
// the oldest.
func TestCoolingIsBounded(t *testing.T) {
	c := newCache()
	q, clk, _ := queue(t, c, &stub{answer: func(string, string) translation.Outcome { return translation.Outcome{Reason: translation.Busy} }}, settings)
	for i, text := range []string{"A.", "B.", "C."} {
		q.Enqueue(job("en", text))
		q.Drain(context.Background())
		if i == 0 {
			clk.add(2 * time.Minute) // A. lapses
		}
	}
	q.Enqueue(job("en", "D."))
	q.Drain(context.Background())
	if cooling, _ := q.Held(); cooling != 3 {
		t.Errorf("cooling %d", cooling)
	}
	q.Enqueue(job("en", "E.")) // nothing lapsed: the oldest (B.) goes
	q.Drain(context.Background())
	// C. first: B., asked again, cools again and takes C.'s place
	if q.Enqueue(job("en", "C.")) != translate.Cooling || q.Enqueue(job("en", "B.")) != translate.Queued {
		t.Error("eviction order")
	}
	q.Drain(context.Background())
}

// TestDrainAndSleepEndWithTheirContext: a drain whose context ends returns;
// the default pause ends with its context or its time.
func TestDrainAndSleepEndWithTheirContext(t *testing.T) {
	c := newCache()
	hold := make(chan struct{})
	s := &stub{answer: func(m, x string) translation.Outcome { <-hold; return echo(m, x) }}
	ctx, cancel := context.WithCancel(context.Background())
	set := settings
	set.WaitPoll = time.Hour
	q := translate.New(ctx, c, s, set, time.Now, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	q.Enqueue(job("en", "Eins."))
	done, stop := context.WithCancel(context.Background())
	stop()
	q.Drain(done)
	close(hold)
	q.Drain(context.Background())

	// the default pause: a taken answer waits WaitPoll, cut short by the
	// queue's context
	s2 := &stub{answer: func(string, string) translation.Outcome { return translation.Outcome{Reason: translation.Taken} }}
	q2 := translate.New(ctx, newCache(), s2, set, time.Now, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	q2.Enqueue(job("en", "Zwei."))
	cancel()
	q2.Drain(context.Background())
	// once the queue's context ends, no waiting sentence is begun
	q2.Enqueue(job("en", "Vier."))
	q2.Drain(context.Background())
	s2.mu.Lock()
	asked := strings.Join(s2.calls, "|")
	s2.mu.Unlock()
	if q2.Pending() == 0 || strings.Contains(asked, "Vier") {
		t.Errorf("after the end: pending %d, asked %s", q2.Pending(), asked)
	}
	set.WaitPoll = time.Millisecond
	q3 := translate.New(context.Background(), newCache(), s2, set, time.Now, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	q3.Enqueue(job("en", "Drei."))
	q3.Drain(context.Background())
	if q3.Counts().Failed != 1 {
		t.Errorf("%+v", q3.Counts())
	}
}

// TestAPivotStopsAtItsEnglishStepAndWorkersShareTheJobs: a pivot language
// whose English step fails stores nothing and asks no second model; two
// workers each take a job, neither the one in flight.
func TestAPivotStopsAtItsEnglishStepAndWorkersShareTheJobs(t *testing.T) {
	c := newCache()
	q, _, _ := queue(t, c, &stub{script: []translation.Outcome{{Reason: translation.Unsupported}}}, settings)
	q.Enqueue(job("ru", "Eins."))
	q.Drain(context.Background())
	if len(c.rows) != 0 || q.Counts().Failed != 1 {
		t.Errorf("%v %+v", c.rows, q.Counts())
	}

	hold := make(chan struct{})
	var mu sync.Mutex
	inside := 0
	s := &stub{answer: func(m, x string) translation.Outcome {
		mu.Lock()
		inside++
		mu.Unlock()
		<-hold
		return echo(m, x)
	}}
	set := settings
	set.Workers = 2
	q2, _, _ := queue(t, newCache(), s, set)
	q2.Enqueue(job("en", "A."))
	q2.Enqueue(job("en", "B."))
	q2.Enqueue(job("en", "C."))
	for {
		mu.Lock()
		n := inside
		mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(hold)
	q2.Drain(context.Background())
	if got := s.asked(); len(got) != 3 || q2.Counts().Stored != 3 {
		t.Errorf("%v", got)
	}
}
