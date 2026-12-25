package translate_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// TestWhatIsShownHeldIsRenewedLast: a sentence shown in a translation held
// from before is asked after every one a reader waits for and after those no
// answer has shown, the most shown first; once a reader waits for it, it is
// his; one cooling, one of no language served or with more placeholders than a
// translation can carry is not kept, nor are more than the most.
func TestWhatIsShownHeldIsRenewedLast(t *testing.T) {
	hold := make(chan struct{})
	s := &stub{answer: func(model, text string) translation.Outcome {
		if text == "Erstens" {
			<-hold
		}
		if text == "Fehler" {
			return translation.Outcome{Reason: translation.Unavailable}
		}
		return echo(model, text)
	}}
	set := settings
	set.CoolingMax, set.EarlyCalls = 3, 5
	q, _, log := queue(t, newCache(), s, set)
	ctx, asked := context.Background(), func() []string {
		var out []string
		for _, a := range s.asked() {
			_, text, _ := strings.Cut(a, ":")
			out = append(out, text)
		}
		return out
	}
	// one is in flight while the others are handed over
	q.Enqueue(job("en", "Erstens"))
	q.Renew(job("en", "Erstens"))
	many := job("en", "Viele")
	many.Slots = translation.MaxSlots + 1
	q.Renew(many)
	for _, text := range []string{"Rar", "Oft", "Gefragt", "Zu viel", "Oft"} {
		q.Renew(job("en", text))
	}
	q.Renew(job("xx", "Oft"))
	q.Early([]string{"en"}, []translation.Job{job("en", "Neu")})
	q.Enqueue(job("en", "Gefragt"))
	close(hold)
	q.Drain(ctx)
	if got, want := asked(), []string{"Erstens", "Gefragt", "Neu", "Oft", "Rar"}; !slices.Equal(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}
	if n := q.Counts(); n.Shown != 2 || n.Queued != 4 || n.Stored != 4 || n.EarlyStored != 1 || n.Skipped != 0 {
		t.Errorf("counts %+v", n)
	}
	q.LogStats()
	if !strings.Contains(log.String(), "renew_now=0") {
		t.Error("what waits to be renewed is not logged")
	}
	// one the translator failed on cools and is not asked again
	q.Renew(job("en", "Fehler"))
	q.Drain(ctx)
	n := len(asked())
	if !slices.Contains(asked(), "Fehler") {
		t.Error("not renewed by a queue with nothing else to do")
	}
	q.Renew(job("en", "Fehler"))
	q.Drain(ctx)
	if len(asked()) != n {
		t.Errorf("asked again while cooling: %q", asked())
	}
}

// TestOfThoseShownAsOftenTheLoadedModelsComeFirst: the translator holds two
// models, so of the sentences shown as often those of the model it used last
// are renewed first, each language's by their keys.
func TestOfThoseShownAsOftenTheLoadedModelsComeFirst(t *testing.T) {
	hold := make(chan struct{})
	s := &stub{answer: func(model, text string) translation.Outcome {
		if text == "Erstens" {
			<-hold
		}
		return echo(model, text)
	}}
	set := settings
	set.CoolingMax = 20
	q, _, _ := queue(t, newCache(), s, set)
	q.Enqueue(job("fr", "Erstens"))
	var want []string
	for _, lang := range []string{"fr", "en"} {
		texts := []string{"Eins", "Zwei", "Drei", "Vier", "Fünf", "Sechs", "Sieben", "Acht"}
		slices.SortFunc(texts, func(a, b string) int { return strings.Compare(translation.Key(a), translation.Key(b)) })
		for _, text := range texts {
			want = append(want, "opus-mt-de-"+lang+":"+text)
		}
	}
	for _, text := range []string{"Eins", "Zwei", "Drei", "Vier", "Fünf", "Sechs", "Sieben", "Acht"} {
		q.Renew(job("en", text))
		q.Renew(job("fr", text))
	}
	close(hold)
	q.Drain(context.Background())
	if got := s.asked(); !slices.Equal(got[1:], want) {
		t.Errorf("asked %q, want %q", got[1:], want)
	}
}

// TestASentenceInFlightForNobodyIsNotRenewedToo: an answer that shows it
// meanwhile, held from before, does not have it done twice.
func TestASentenceInFlightForNobodyIsNotRenewedToo(t *testing.T) {
	begun, hold := make(chan struct{}), make(chan struct{})
	s := &stub{answer: func(model, text string) translation.Outcome {
		close(begun)
		<-hold
		return echo(model, text)
	}}
	set := settings
	set.EarlyCalls = 5
	q, _, _ := queue(t, newCache(), s, set)
	q.Early([]string{"en"}, []translation.Job{job("en", "Neu")})
	<-begun
	q.Renew(job("en", "Neu"))
	close(hold)
	q.Drain(context.Background())
	if n := q.Counts(); n.EarlyStored != 1 || n.Queued != 0 {
		t.Errorf("counts %+v", n)
	}
}

// TestAnOutageCostsARenewalOneAttemptAPause: while the translator is down one
// sentence is tried, then none until the pause has passed, and it waits again
// with the others; a reader's sentence is asked meanwhile. All are renewed once
// the translator is back.
func TestAnOutageCostsARenewalOneAttemptAPause(t *testing.T) {
	for _, reason := range []translation.Reason{translation.Unavailable, translation.Busy, translation.Timeout, translation.Loading} {
		outage(t, reason)
	}
}

// outage renews 500 sentences through three pauses of a translator that is away.
func outage(t *testing.T, reason translation.Reason) {
	t.Helper()
	down, perTry := true, 1
	s := &stub{answer: func(model, text string) translation.Outcome {
		if down {
			return translation.Outcome{Reason: reason}
		}
		return echo(model, text)
	}}
	set := settings
	set.CoolingMax = 1000
	if reason == translation.Loading {
		perTry = set.WaitAsks
	}
	q, clk, log := queue(t, newCache(), s, set)
	ctx := context.Background()
	for pause := range 3 {
		for i := range 500 {
			q.Renew(job("en", "Satz "+strconv.Itoa(i)))
		}
		q.Drain(ctx)
		if got := len(s.asked()); got != (pause+1)*perTry {
			t.Fatalf("%s: %d calls after %d pauses", reason, got, pause)
		}
		if w := strings.Count(log.String(), "translation_failed"); w != pause+1 {
			t.Errorf("%s: %d warnings after %d pauses", reason, w, pause)
		}
		clk.add(set.RetryCool)
	}
	// back, but the pause is not over: only a reader's is asked
	clk.add(-time.Second)
	down = false
	n := len(s.asked())
	q.Enqueue(job("en", "Gefragt"))
	q.Drain(ctx)
	if got := s.asked()[n:]; !slices.Equal(got, []string{"opus-mt-de-en:Gefragt"}) {
		t.Errorf("%s: asked in the pause: %q", reason, got)
	}
	clk.add(time.Second)
	q.Drain(ctx)
	if got := len(s.asked()) - n - 1; got != 500 {
		t.Errorf("%s: %d of 500 renewed once it is back", reason, got)
	}
}

// TestAFailedRenewalPausesTheOthers: an answer that is none pauses the
// renewals too, its own sentence cooling; a refused or too long one says nothing about the
// next; and one a reader came to wait for is his: it cools and pauses none.
func TestAFailedRenewalPausesTheOthers(t *testing.T) {
	begun, hold := make(chan struct{}, 1), make(chan struct{})
	for name, c := range map[string]struct {
		out           translation.Outcome
		joined        bool
		calls, cooled int
	}{
		"malformed":  {out: translation.Outcome{Reason: translation.Malformed}, calls: 1, cooled: 1},
		"refused":    {out: translation.Outcome{Model: translation.ModelVersion("opus-mt-de-en"), Text: "[7]"}, calls: 2, cooled: 2},
		"too long":   {out: translation.Outcome{Reason: translation.TooLong}, calls: 2, cooled: 2},
		"a reader's": {out: translation.Outcome{Reason: translation.Unavailable}, joined: true, calls: 2, cooled: 1},
	} {
		s := &stub{answer: func(string, string) translation.Outcome {
			if c.joined {
				begun <- struct{}{}
				<-hold
			}
			return c.out
		}}
		q, _, _ := queue(t, newCache(), s, settings)
		q.Renew(job("en", "Eins"))
		if c.joined {
			<-begun
			q.Renew(job("en", "Zwei"))
			q.Enqueue(job("en", "Eins"))
			close(hold)
		} else {
			q.Renew(job("en", "Zwei"))
		}
		q.Drain(context.Background())
		if cooled, _ := q.Held(); len(s.asked()) != c.calls || cooled != c.cooled {
			t.Errorf("%s: asked %q, %d cooling", name, s.asked(), cooled)
		}
	}
}

// TestNamesThatCannotBeReadPauseTheRenewals: the next sentence to renew would
// fare no better, so one is tried a pause, and it waits again.
func TestNamesThatCannotBeReadPauseTheRenewals(t *testing.T) {
	s := &stub{answer: echo}
	set := settings
	set.CoolingMax = 100
	q, clk, log := queue(t, newCache(), s, set)
	near := &places{err: errors.New("down")}
	q.WithNames(near)
	for i := range 20 {
		j := job("en", "Hang bei Dornbusch "+strconv.Itoa(i))
		j.At = &translation.Point{Lat: 50, Lon: 8}
		q.Renew(j)
	}
	q.Drain(context.Background())
	if n := strings.Count(log.String(), "reason=names"); n != 1 || len(s.asked()) != 0 {
		t.Fatalf("%d warnings, asked %q", n, s.asked())
	}
	near.err = nil
	clk.add(set.RetryCool)
	q.Drain(context.Background())
	if n := q.Counts().Stored; n != 20 {
		t.Errorf("%d of 20 renewed", n)
	}
}
