package translate_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/app/translate"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// TestADangerBesideTheMessagesStaysBeforeATextShownOften: shown once, it is
// translated first and takes the other's place in a full queue.
func TestADangerBesideTheMessagesStaysBeforeATextShownOften(t *testing.T) {
	s, begun, open := held()
	set := settings
	set.MaxPending, set.CoolingMax, set.OftenAfter = 3, 100, 2
	q, _, _ := queue(t, newCache(), s, set)
	q.Enqueue(ranked("pl", "Eins.", translation.RankMessage))
	<-begun
	for range 5 {
		q.Enqueue(ranked("pl", "Hinweis.", translation.RankBeside))
	}
	q.Enqueue(ranked("pl", "Brücke gesperrt.", translation.RankBesideSafety))
	if got := q.Enqueue(ranked("pl", "Rampe gesperrt.", translation.RankBesideSafety)); got != translate.Queued {
		t.Errorf("the second danger: %s", got)
	}
	if got := q.Enqueue(ranked("pl", "Hinweis.", translation.RankBeside)); got != translate.Full {
		t.Errorf("shown often, for a danger's place: %s", got)
	}
	close(open)
	q.Drain(context.Background())
	if got := s.asked(); !slices.Equal(got, []string{"opus-mt-de-pl:Eins.", "opus-mt-de-pl:Brücke gesperrt.", "opus-mt-de-pl:Rampe gesperrt."}) {
		t.Errorf("asked %v", got)
	}
}

// TestARefusedEnglishIsAskedAgainInItsTime: other languages that need it
// meanwhile do not put it off, and wait no longer than it does themselves.
func TestARefusedEnglishIsAskedAgainInItsTime(t *testing.T) {
	for name, out := range map[string]translation.Outcome{
		"too long": {Reason: translation.TooLong},
		"refused":  {Text: "[7]", Model: translation.ModelVersion("opus-mt-de-en")},
	} {
		s := &stub{answer: func(string, string) translation.Outcome { return out }}
		set := settings
		set.CoolingMax, set.LongCool, set.RefusedCool = 100, 10*time.Hour, 10*time.Hour
		q, clk, _ := queue(t, newCache(), s, set)
		show := func(lang string) translate.Result {
			got := q.Enqueue(job(lang, "Unfall."))
			q.Drain(context.Background())
			return got
		}
		show("ru")
		for _, lang := range []string{"tr", "sk", "ro"} {
			clk.add(3 * time.Hour)
			show(lang)
		}
		if n := len(s.asked()); n != 1 {
			t.Errorf("%s: asked %d times within its pause", name, n)
		}
		s.answer = echo // a better model
		clk.add(time.Hour)
		for _, lang := range []string{"ro", "ru"} {
			if got := show(lang); got != translate.Queued {
				t.Errorf("%s: %s after the pause of its English: %s", name, lang, got)
			}
		}
		if q.Counts().Stored != 3 {
			t.Errorf("%s: %+v", name, q.Counts())
		}
	}
}

// TestAnAnswerWithoutAnEndIsTriedInTheNextForm: the model may find one there; a
// sentence without a placeholder is the same in every form and asked once.
func TestAnAnswerWithoutAnEndIsTriedInTheNextForm(t *testing.T) {
	endless := translation.Outcome{Reason: translation.Endless}
	s := &stub{answer: func(m, x string) translation.Outcome {
		if strings.Contains(x, "[1]") {
			return endless
		}
		return echo(m, x)
	}}
	c := newCache()
	set := settings
	set.LongCool = time.Hour
	q, _, _ := queue(t, c, s, set)
	j := job("en", "Arbeiten am [1]")
	j.Slots, j.Kinds = 1, []translation.SlotKind{translation.SlotName}
	q.Enqueue(j)
	q.Drain(context.Background())
	if c.rows[row{j.Key, "en", model("en")}] != "en(Arbeiten am [1])" || len(s.asked()) != 2 {
		t.Errorf("%v, asked %v", c.rows, s.asked())
	}
	s.answer = func(string, string) translation.Outcome { return endless }
	q.Enqueue(job("en", "Unfall."))
	q.Drain(context.Background())
	if n := q.Counts(); n.TooLong != 1 || len(s.asked()) != 3 || q.Enqueue(job("en", "Unfall.")) != translate.Cooling {
		t.Errorf("%+v, asked %v", n, s.asked())
	}
}
