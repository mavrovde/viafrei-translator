package translate_test

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/app/translate"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// early are the settings with calls for sentences no answer has shown.
func early(calls int) translate.Settings {
	set := settings
	set.EarlyCalls = calls
	return set
}

// TestEarlySentencesAreTranslatedWhenNobodyWaits (#105 E1): sentences no
// answer has shown are stored like any other, counted apart, one after the
// other, of the model just used first; one unserved, over the placeholder
// limit or handed over twice is left out.
func TestEarlySentencesAreTranslatedWhenNobodyWaits(t *testing.T) {
	c, s := newCache(), &stub{answer: echo}
	set := early(100)
	set.StatsEvery = time.Hour
	q, _, log := queue(t, c, s, set)
	over := job("en", "zu viel")
	over.Slots = translation.MaxSlots + 1
	q.Early([]string{"fr", "en"}, []translation.Job{job("fr", "Eins"), job("en", "Zwei"), job("fr", "Drei"), job("fr", "Eins"), job("xx", "Vier"), over})
	q.Drain(context.Background())
	want := translate.Counts{EarlyQueued: 3, EarlyStored: 3, EarlyCalls: 3}
	if got := q.Counts(); got != want || len(c.rows) != 3 {
		t.Errorf("counts %+v, rows %v", got, c.rows)
	}
	if got := s.asked(); !slices.Equal(got, []string{"opus-mt-de-fr:Eins", "opus-mt-de-fr:Drei", "opus-mt-de-en:Zwei"}) {
		t.Errorf("asked %q", got)
	}
	q.LogStats()
	if w := "early_queued=3 early_stored=3 early_refused=0 early_failed=0 early_left=0 early_calls=3 early_languages=fr,en early_now=0"; !strings.Contains(log.String(), w) {
		t.Errorf("no %s in %s", w, log)
	}
}

// TestAVisitorsSentenceGoesFirst (#105 E1): with one worker, a sentence an
// answer shows while others wait early is asked before them; an early one
// in flight makes no further call, is given up and is not kept from being
// asked again.
func TestAVisitorsSentenceGoesFirst(t *testing.T) {
	c, s := newCache(), &stub{}
	q, _, _ := queue(t, c, s, early(100))
	s.answer = func(m, text string) translation.Outcome {
		if text == "Die [1] ruht" {
			// the brackets break, and a visitor comes before the next form
			q.Enqueue(job("en", "Besuch"))
			return translation.Outcome{Model: translation.ModelVersion(m), Text: "rests"}
		}
		return echo(m, text)
	}
	first := job("en", "Die [1] ruht")
	first.Slots = 1
	q.Early([]string{"en"}, []translation.Job{first, job("en", "Danach")})
	q.Drain(context.Background())
	if got := s.asked(); !slices.Equal(got, []string{"opus-mt-de-en:Die [1] ruht", "opus-mt-de-en:Besuch", "opus-mt-de-en:Danach"}) {
		t.Errorf("asked %q", got)
	}
	want := translate.Counts{Shown: 1, Queued: 1, Stored: 1, EarlyQueued: 2, EarlyStored: 1, EarlyLeft: 1, EarlyCalls: 2}
	if got := q.Counts(); got != want {
		t.Errorf("counts %+v, want %+v", got, want)
	}
	if n, _ := q.Held(); n != 0 {
		t.Errorf("%d cooling: a sentence that gave way is kept from being asked", n)
	}
}

// TestAnEarlySentenceGivesWayWithAWorkerFree (#105 E1): it holds the writer's
// connection, so it makes no further call while a visitor's sentence is in
// flight, though another worker has taken that one.
func TestAnEarlySentenceGivesWayWithAWorkerFree(t *testing.T) {
	s := &stub{}
	set := early(100)
	set.Workers = 3
	q, _, _ := queue(t, newCache(), s, set)
	s.answer = func(m, text string) translation.Outcome {
		if text == "Die [1] ruht" {
			q.Enqueue(job("en", "Besuch"))
			return translation.Outcome{Model: translation.ModelVersion(m), Text: "rests"}
		}
		// the visitor's sentence is in flight until the other has given way
		for end := time.Now().Add(5 * time.Second); q.Counts().EarlyLeft == 0; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Error("the early sentence goes on beside a visitor's")
				break
			}
		}
		return echo(m, text)
	}
	first := job("en", "Die [1] ruht")
	first.Slots = 1
	q.Early(nil, []translation.Job{first})
	q.Drain(context.Background())
	want := translate.Counts{Shown: 1, Queued: 1, Stored: 1, EarlyQueued: 1, EarlyLeft: 1, EarlyCalls: 1}
	if got := q.Counts(); got != want {
		t.Errorf("counts %+v, want %+v", got, want)
	}
}

// TestEarlySentencesTakeOneWorker (#105 E1): however many workers there are,
// one sentence no answer has shown is asked at a time.
func TestEarlySentencesTakeOneWorker(t *testing.T) {
	s := &stub{}
	set := early(100)
	set.Workers = 4
	q, _, _ := queue(t, newCache(), s, set)
	under := make(chan struct{}, 1)
	s.answer = func(m, text string) translation.Outcome {
		select {
		case under <- struct{}{}:
		default:
			t.Error("two early sentences are asked at a time")
			return echo(m, text)
		}
		time.Sleep(time.Millisecond)
		<-under
		return echo(m, text)
	}
	q.Early(nil, []translation.Job{job("en", "Eins"), job("en", "Zwei"), job("en", "Drei"), job("en", "Vier")})
	q.Drain(context.Background())
	if got := q.Counts(); got.EarlyStored != 4 {
		t.Errorf("counts %+v", got)
	}
}

// TestTheEarlyCallsOfAnHourAreBounded (#105 E1): translation.early_calls
// bounds the calls of any hour, forms and pivots counted; what is over waits
// and goes on when the hour has passed; 0 asks nothing.
func TestTheEarlyCallsOfAnHourAreBounded(t *testing.T) {
	jobs := []translation.Job{job("en", "Eins"), job("en", "Zwei"), job("en", "Drei")}
	for calls, stored := range map[int]int{0: 0, 1: 1, 2: 2, 3: 3} {
		c, s := newCache(), &stub{answer: echo}
		q, clk, _ := queue(t, c, s, early(calls))
		q.Early(nil, jobs)
		q.Drain(context.Background())
		if got := q.Counts(); got.EarlyStored != stored || got.EarlyCalls != stored || len(s.asked()) != stored {
			t.Errorf("%d calls: counts %+v", calls, got)
		}
		clk.add(time.Hour)
		q.Drain(context.Background())
		if got := q.Counts(); got.EarlyStored != min(3, 2*stored) {
			t.Errorf("%d calls, an hour on: counts %+v", calls, got)
		}
	}
}

// TestAnEarlyPivotStaysWithinTheHour (#105 E1): a language served through
// English takes two calls; the English row is kept, and the second call
// waits for the next hour.
func TestAnEarlyPivotStaysWithinTheHour(t *testing.T) {
	c, s := newCache(), &stub{answer: echo}
	q, clk, _ := queue(t, c, s, early(1))
	q.Early(nil, []translation.Job{job("ru", "Eins")})
	q.Drain(context.Background())
	if got := q.Counts(); got.EarlyStored != 1 || got.EarlyLeft != 1 || len(c.rows) != 1 {
		t.Errorf("counts %+v, rows %v", got, c.rows)
	}
	clk.add(time.Hour)
	q.Early(nil, []translation.Job{job("ru", "Eins")})
	q.Drain(context.Background())
	if got := q.Counts(); got.EarlyStored != 2 || got.EarlyQueued != 2 || len(c.rows) != 2 || len(s.asked()) != 2 {
		t.Errorf("an hour on: counts %+v, rows %v", got, c.rows)
	}
}

// TestAHandOverTakesThePlaceOfTheOneBefore (#105 E1): a sentence handed over
// before and no longer wanted is not asked; one still wanted is counted
// once; one an answer shows leaves the list for the visitors'; and at most
// Settings.MaxPending wait.
func TestAHandOverTakesThePlaceOfTheOneBefore(t *testing.T) {
	c, s := newCache(), &stub{answer: echo}
	q, clk, _ := queue(t, c, s, early(1))
	q.Early(nil, []translation.Job{job("en", "zuerst")})
	q.Drain(context.Background()) // the hour's call is spent
	q.Early(nil, []translation.Job{job("en", "Eins"), job("en", "Zwei"), job("en", "Drei")})
	q.Early(nil, []translation.Job{job("en", "Zwei"), job("en", "Drei")})
	if got := q.Counts(); got.EarlyQueued != 4 {
		t.Errorf("counts %+v", got)
	}
	if got := q.Enqueue(job("en", "Drei")); got != translate.Queued {
		t.Errorf("a visitor's sentence is %s", got)
	}
	q.Drain(context.Background())
	clk.add(time.Hour)
	q.Drain(context.Background())
	if got := s.asked(); !slices.Equal(got, []string{"opus-mt-de-en:zuerst", "opus-mt-de-en:Drei", "opus-mt-de-en:Zwei"}) {
		t.Errorf("asked %q", got)
	}
	before := q.Counts().EarlyQueued
	q.Early(nil, []translation.Job{job("en", "1a"), job("en", "2a"), job("en", "3a"), job("en", "4a"), job("en", "5a")})
	if got := q.Counts().EarlyQueued - before; got != settings.MaxPending {
		t.Errorf("%d wait, want %d", got, settings.MaxPending)
	}
}

// TestAnEarlySentenceAVisitorSeesIsTheVisitors (#105 E1): one in flight that
// an answer shows is asked on as a visitor's, whatever calls are left, and
// counts as one.
func TestAnEarlySentenceAVisitorSeesIsTheVisitors(t *testing.T) {
	c, s := newCache(), &stub{}
	q, _, _ := queue(t, c, s, early(1))
	j := job("en", "Die [1] ruht")
	j.Slots = 1
	s.answer = func(m, text string) translation.Outcome {
		out := translation.Outcome{Model: translation.ModelVersion(m), Text: "{1} rests"}
		if text == j.Text {
			// handed over again while in flight: not queued twice
			q.Early(nil, []translation.Job{j})
			if got := q.Enqueue(j); got != translate.InFlight {
				t.Errorf("a sentence in flight is %s", got)
			}
			q.Early(nil, []translation.Job{j})
			out.Text = "rests"
		}
		return out
	}
	q.Early(nil, []translation.Job{j})
	q.Drain(context.Background())
	want := translate.Counts{Shown: 1, Joined: 1, Stored: 1, RescuedCurly: 1, FormCalls: 1, EarlyQueued: 1, EarlyCalls: 1}
	if got := q.Counts(); got != want {
		t.Errorf("counts %+v, want %+v", got, want)
	}
}

// TestAnEarlySentenceThatFailsIsNotAskedAgainAtOnce (#105 E1): a refusal and
// a failure cool as a visitor's do and are counted apart; one whose row
// another process holds is left, and may be handed over again.
func TestAnEarlySentenceThatFailsIsNotAskedAgainAtOnce(t *testing.T) {
	j := job("en", "Die [1] ruht")
	j.Slots = 1
	says := func(o translation.Outcome) func(string, string) translation.Outcome {
		return func(m, _ string) translation.Outcome {
			if o.Text != "" {
				o.Model = translation.ModelVersion(m)
			}
			return o
		}
	}
	lost := says(translation.Outcome{Text: "rests"})
	for _, k := range []struct {
		name    string
		answer  func(string, string) translation.Outcome
		locked  bool
		cooling int
		counts  translate.Counts
	}{
		{"refused", lost, false, 1, translate.Counts{EarlyQueued: 1, EarlyRefused: 1, FormCalls: 3, EarlyCalls: 4}},
		{"down", says(translation.Outcome{Reason: translation.Unavailable}), false, 1, translate.Counts{EarlyQueued: 1, EarlyFailed: 1, EarlyCalls: 1}},
		{"never ready", says(translation.Outcome{Reason: translation.Taken}), false, 1, translate.Counts{EarlyQueued: 1, EarlyFailed: 1, EarlyCalls: 3}},
		{"another process's", lost, true, 0, translate.Counts{EarlyQueued: 1, EarlyLeft: 1}},
	} {
		c := newCache()
		c.lockedOut = k.locked
		q, _, _ := queue(t, c, &stub{answer: k.answer}, early(100))
		q.Early(nil, []translation.Job{j})
		q.Drain(context.Background())
		if got := q.Counts(); got != k.counts {
			t.Errorf("%s: counts %+v, want %+v", k.name, got, k.counts)
		}
		if n, _ := q.Held(); n != k.cooling {
			t.Errorf("%s: %d cooling, want %d", k.name, n, k.cooling)
		}
		q.Early(nil, []translation.Job{j})
		if got := q.Counts().EarlyQueued; got != 2-k.cooling {
			t.Errorf("%s: handed over again, %d queued", k.name, got)
		}
		q.Drain(context.Background())
	}
}

// TestTheShutdownBeginsNoEarlySentence (#105 C3): once the queue's context
// has ended none is begun.
func TestTheShutdownBeginsNoEarlySentence(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &stub{answer: echo}
	q := translate.New(ctx, newCache(), s, early(100), time.Now, nil)
	cancel()
	q.Early(nil, []translation.Job{job("en", "Eins")})
	q.Shutdown(context.Background())
	if got := s.asked(); len(got) != 0 {
		t.Errorf("asked %q", got)
	}
}

// TestTheStatsLineCountsTheSentencesShown (#105 E1): beside the showings, how
// many different sentences they were, a sentence in two languages two; the
// next window begins anew.
func TestTheStatsLineCountsTheSentencesShown(t *testing.T) {
	set := settings
	set.StatsEvery = time.Hour
	q, _, log := queue(t, newCache(), &stub{}, set)
	for range 3 {
		q.Enqueue(job("en", "Eins"))
		q.Enqueue(job("fr", "Eins"))
	}
	q.Drain(context.Background())
	q.LogStats()
	q.LogStats()
	for _, w := range []string{"shown_pending=6 shown_sentences=2", "shown_pending=0 shown_sentences=0"} {
		if !strings.Contains(log.String(), w) {
			t.Errorf("no %s in %s", w, log)
		}
	}
}

// rowLocks is a cache that lets one writer at a time hold a row, as the
// database's locks do, whoever the others are.
type rowLocks struct {
	*cache
	mu   sync.Mutex
	held map[row]bool
}

func (l *rowLocks) Locked(ctx context.Context, key, lang, model string, fill func(string, bool) (string, bool)) (bool, error) {
	r := row{key, lang, model}
	l.mu.Lock()
	if l.held[r] {
		l.mu.Unlock()
		return false, nil
	}
	l.held[r] = true
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.held, r)
	}()
	return l.cache.Locked(ctx, key, lang, model, fill)
}

// TestTwoProcessesNeverDoTheSameWork (#105 E1): two queues handed the same
// sentences at the same moment ask the translator for each once, a pivot's
// English too, and between them store every row.
func TestTwoProcessesNeverDoTheSameWork(t *testing.T) {
	c := &rowLocks{cache: newCache(), held: map[row]bool{}}
	s := &stub{answer: func(m, text string) translation.Outcome {
		time.Sleep(time.Millisecond)
		return echo(m, text)
	}}
	set := early(1000)
	set.MaxPending = 100
	var jobs []translation.Job
	for i := range 10 {
		for _, l := range []string{"ru", "tr", "fr"} {
			jobs = append(jobs, job(l, "Satz "+strconv.Itoa(i)))
		}
	}
	pods := []*translate.Queue{}
	for range 2 {
		pods = append(pods, translate.New(context.Background(), c, s, set, time.Now, slog.New(slog.DiscardHandler)))
	}
	// a sentence left because the other held its row comes with the next
	// hand-over
	for range 3 {
		for _, q := range pods {
			q.Early(nil, jobs)
		}
		for _, q := range pods {
			q.Drain(context.Background())
		}
	}
	asked := s.asked()
	slices.Sort(asked)
	if n := len(slices.Compact(slices.Clone(asked))); n != len(asked) || len(c.rows) != 40 || len(asked) != 40 {
		t.Errorf("%d calls, %d different, %d rows, want 40 of each", len(asked), n, len(c.rows))
	}
}
