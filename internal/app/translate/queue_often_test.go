package translate_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/app/translate"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// TestATextShownOftenGetsAPlace: a queue full of messages turns a text beside
// them away until Settings.OftenAfter answers have shown it; then it takes the
// place of the newest of the messages shown least, and is translated before
// those shown less often. Without the setting it never gets one.
func TestATextShownOftenGetsAPlace(t *testing.T) {
	for after, place := range map[int]int{3: 3, 5: 5, 0: 0} {
		s, begun, open := held()
		set := settings
		set.MaxPending, set.CoolingMax, set.OftenAfter = 4, 100, after
		q, _, log := queue(t, newCache(), s, set)
		q.Enqueue(ranked("pl", "Eins.", translation.RankMessage))
		<-begun
		for _, m := range []string{"Zwei.", "Drei.", "Vier.", "Vier."} {
			q.Enqueue(ranked("pl", m, translation.RankMessage))
		}
		got := 0
		for n := 1; n <= 9 && got == 0; n++ {
			if q.Enqueue(ranked("pl", "Hinweis.", translation.RankBeside)) == translate.Queued {
				got = n
			}
		}
		if got != place {
			t.Errorf("after %d: a place the %d. time, want %d", after, got, place)
		}
		close(open)
		q.Drain(context.Background())
		want := []string{"Eins.", "Hinweis.", "Vier.", "Zwei."}
		if after == 0 {
			want = []string{"Eins.", "Zwei.", "Drei.", "Vier."}
		}
		for i := range want {
			want[i] = "opus-mt-de-pl:" + want[i]
		}
		if !slices.Equal(s.asked(), want) {
			t.Errorf("after %d: asked %v, want %v", after, s.asked(), want)
		}
		q.LogStats()
		if n := min(after, 1); q.Counts().Often != n || !strings.Contains(log.String(), "often="+strconv.Itoa(n)) {
			t.Errorf("after %d: %+v %s", after, q.Counts(), log)
		}
	}
}

// TestShownOftenIsNoClosure: neither the place nor the turn of a closure goes
// to a text shown often, nor the place of one shown as often, nor that of the
// oldest where it has its turn.
func TestShownOftenIsNoClosure(t *testing.T) {
	for _, k := range []struct {
		name   string
		waits  translation.Rank
		shown  int
		oldest int
		want   translate.Result
	}{
		{"a closure", translation.RankSafety, 1, 0, translate.Full},
		{"one shown as often", translation.RankMessage, 4, 0, translate.Full},
		{"one shown less often", translation.RankMessage, 3, 0, translate.Queued},
		{"the oldest", translation.RankMessage, 1, 5, translate.Full},
	} {
		s, begun, open := held()
		set := settings
		set.MaxPending, set.CoolingMax, set.OftenAfter, set.OldestEvery = 2, 100, 2, k.oldest
		q, _, _ := queue(t, newCache(), s, set)
		q.Enqueue(ranked("pl", "Eins.", translation.RankSafety))
		<-begun
		for range k.shown {
			q.Enqueue(ranked("pl", "Zwei.", k.waits))
		}
		var got translate.Result
		for range 4 {
			got = q.Enqueue(ranked("pl", "Hinweis.", translation.RankBeside))
		}
		if got != k.want {
			t.Errorf("%s: %s, want %s", k.name, got, k.want)
		}
		close(open)
		q.Drain(context.Background())
	}
}

// TestHowOftenATextWasShownIsForgotten: with its translation, and over
// Settings.CoolingMax where it does not wait.
func TestHowOftenATextWasShownIsForgotten(t *testing.T) {
	s, begun, open := held()
	set := settings
	set.MaxPending, set.CoolingMax, set.OftenAfter = 2, 3, 3
	q, _, _ := queue(t, newCache(), s, set)
	q.Enqueue(ranked("pl", "Eins.", translation.RankMessage))
	<-begun
	for range 4 {
		q.Enqueue(ranked("pl", "Zwei.", translation.RankMessage))
	}
	show := func(text string, times int) (got translate.Result) {
		for range times {
			got = q.Enqueue(ranked("pl", text, translation.RankBeside))
		}
		return got
	}
	show("Hinweis.", 2)
	show("Anderer.", 1) // the fourth: only those that wait are kept
	if got := show("Hinweis.", 4); got != translate.Full {
		t.Errorf("shown as often as the one that waits since the memory was full: %s", got)
	}
	if got := show("Hinweis.", 1); got != translate.Queued {
		t.Errorf("shown more often: %s", got)
	}
	close(open)
	q.Drain(context.Background())
}

// TestFewShowingsTakeNoPlace: a sentence shown more than one that waits, but
// not yet often, does not take its place; and how often one was shown that the
// model could not read does not count when it may be asked again.
func TestFewShowingsTakeNoPlace(t *testing.T) {
	s := &stub{script: []translation.Outcome{{Reason: translation.TooLong}}}
	set := settings
	set.MaxPending, set.CoolingMax, set.OftenAfter, set.LongCool = 2, 100, 3, time.Hour
	q, clk, _ := queue(t, newCache(), s, set)
	q.Enqueue(ranked("pl", "Hinweis.", translation.RankMessage))
	q.Drain(context.Background())
	clk.add(time.Hour)
	begun, open := make(chan struct{}), make(chan struct{})
	s.answer = func(m, x string) translation.Outcome {
		if x == "Eins." {
			close(begun)
			<-open
		}
		return echo(m, x)
	}
	q.Enqueue(ranked("pl", "Eins.", translation.RankMessage))
	<-begun
	q.Enqueue(ranked("pl", "Zwei.", translation.RankMessage))
	for n, want := range []translate.Result{translate.Full, translate.Full, translate.Queued} {
		if got := q.Enqueue(ranked("pl", "Hinweis.", translation.RankMessage)); got != want {
			t.Errorf("showing %d: %s, want %s", n+1, got, want)
		}
	}
	close(open)
	q.Drain(context.Background())
}

// TestATextTooLongIsAskedOnce: the reason of its own cools a sentence for
// Settings.LongCool, says so, and every pivot language that needs its English
// is spared the call; and so it is where the English lost a placeholder.
func TestATextTooLongIsAskedOnce(t *testing.T) {
	for _, k := range []struct {
		name  string
		out   translation.Outcome
		cool  time.Duration
		count func(translate.Counts) int
		calls int
	}{
		{"too long", translation.Outcome{Reason: translation.TooLong}, 48 * time.Hour, func(n translate.Counts) int { return n.TooLong }, 1},
		{"refused", translation.Outcome{Text: "Works.", Model: translation.ModelVersion("opus-mt-de-en")}, 24 * time.Hour, func(n translate.Counts) int { return n.Refused }, len(translation.Forms)},
	} {
		s := &stub{answer: func(string, string) translation.Outcome { return k.out }}
		set := settings
		set.CoolingMax, set.LongCool = 100, 48*time.Hour
		q, clk, log := queue(t, newCache(), s, set)
		show := func(lang string) translate.Result {
			j := job(lang, "Arbeiten am [1]")
			j.Slots, j.Kinds = 1, []translation.SlotKind{translation.SlotName}
			got := q.Enqueue(j)
			q.Drain(context.Background())
			return got
		}
		for _, lang := range []string{"ru", "tr", "sk"} {
			if got := show(lang); got != translate.Queued {
				t.Errorf("%s, %s: %s", k.name, lang, got)
			}
		}
		if got := show("en"); got != translate.Cooling {
			t.Errorf("%s: its English %s", k.name, got)
		}
		if len(s.asked()) != k.calls || k.count(q.Counts()) != 3 || q.Counts().Failed != 0 {
			t.Errorf("%s: asked %v, %+v", k.name, s.asked(), q.Counts())
		}
		if !strings.Contains(log.String(), "kind=translation_refused") || strings.Contains(log.String(), "Arbeiten") {
			t.Errorf("%s: %s", k.name, log)
		}
		clk.add(k.cool - time.Second)
		if got := show("ru"); got != translate.Cooling {
			t.Errorf("%s: before its time %s", k.name, got)
		}
		clk.add(time.Second)
		if show("ru"); len(s.asked()) != 2*k.calls {
			t.Errorf("%s: after its time asked %v", k.name, s.asked())
		}
	}
}

// TestABusyTranslatorSparesNoPivot: only what would end the same way is kept
// from the other languages.
func TestABusyTranslatorSparesNoPivot(t *testing.T) {
	s := &stub{answer: func(string, string) translation.Outcome { return translation.Outcome{Reason: translation.Busy} }}
	set := settings
	set.CoolingMax = 100
	q, _, _ := queue(t, newCache(), s, set)
	for _, lang := range []string{"en", "ru", "tr"} {
		q.Enqueue(job(lang, "Unfall."))
		q.Drain(context.Background())
	}
	if len(s.asked()) != 3 {
		t.Errorf("asked %v", s.asked())
	}
}
