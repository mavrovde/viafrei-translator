package translate_test

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/app/translate"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// TestTheFillAsksAgainWithFewerPlaceholders (#105 E1): a sentence no form
// carried is asked again with what belongs together as one placeholder; it
// is stored only when every placeholder came back once, beside a word.
func TestTheFillAsksAgainWithFewerPlaceholders(t *testing.T) {
	en := translation.ModelVersion("opus-mt-de-en")
	broken := translation.Outcome{Model: en, Text: "closed."}
	said := func(text string) translation.Outcome { return translation.Outcome{Model: en, Text: text} }
	const dated = "Die [1] wird vom [2] bis [3] gesperrt."
	n, d := translation.SlotName, translation.SlotDateTime
	for _, k := range []struct {
		name, text string
		kinds      []translation.SlotKind
		script     []translation.Outcome
		asked      []string
		row, log   string
		counts     translate.Counts
	}{
		{"a span as one", dated, []translation.SlotKind{n, d, d},
			[]translation.Outcome{broken, broken, broken, broken, said(" The [1] will be closed [2]. ")},
			[]string{"Die [1] wird [2] gesperrt."}, "The [1] will be closed from [2] to [3].", "kind=translation_rescued key=" + translation.Key(dated) + " lang=en model=" + en + " way=together",
			translate.Counts{Stored: 1, RescuedTogether: 1, FormCalls: 3, TogetherCalls: 1}},
		{"in another form", dated, []translation.SlotKind{n, d, d},
			[]translation.Outcome{broken, broken, broken, broken, broken, said("The {1} will be closed {2}.")},
			[]string{"Die [1] wird [2] gesperrt.", "Die {1} wird {2} gesperrt."}, "The [1] will be closed from [2] to [3].", "way=together",
			translate.Counts{Stored: 1, RescuedTogether: 1, FormCalls: 3, TogetherCalls: 2}},
		{"broken again", dated, []translation.SlotKind{n, d, d},
			[]translation.Outcome{broken, broken, broken, broken, broken, broken, broken, broken},
			[]string{"Die [1] wird [2] gesperrt.", "Die {1} wird {2} gesperrt.", "Die X1 wird X2 gesperrt.", "Die #1 wird #2 gesperrt."}, "", "kind=translation_refused key=" + translation.Key(dated) + " lang=en model=opus-mt-de-en served=" + en + " why=placeholders placeholders=3 together=2",
			translate.Counts{Refused: 1, FormCalls: 3, TogetherCalls: 4}},
		{"nothing belongs together, and no clause is asked alone", "Die [1] an [2] ruht; Ende der [3]", []translation.SlotKind{n, n, n},
			[]translation.Outcome{broken, broken, broken, broken}, nil, "", "why=placeholders placeholders=3 together=3",
			translate.Counts{Refused: 1, FormCalls: 3}},
		{"an answer without a word is none", dated, []translation.SlotKind{n, d, d},
			[]translation.Outcome{broken, broken, broken, broken, said("[1] [2]."), said("{1} {2}"), said("X1 - X2"), said("#1, #2")},
			[]string{"Die [1] wird [2] gesperrt.", "Die {1} wird {2} gesperrt.", "Die X1 wird X2 gesperrt.", "Die #1 wird #2 gesperrt."}, "", "why=placeholders",
			translate.Counts{Refused: 1, FormCalls: 3, TogetherCalls: 4}},
		{"nothing left for the machine", "Vom [1] bis [2]", []translation.SlotKind{d, d},
			[]translation.Outcome{broken, broken, broken, broken}, nil, "From [1] to [2]", "way=together",
			translate.Counts{Stored: 1, RescuedTogether: 1, FormCalls: 3}},
		{"no answer is no refusal", dated, []translation.SlotKind{n, d, d},
			[]translation.Outcome{broken, broken, broken, broken, {Reason: translation.Busy}},
			[]string{"Die [1] wird [2] gesperrt."}, "", "reason=busy",
			translate.Counts{Failed: 1, FormCalls: 3, TogetherCalls: 1}},
		{"another model ends it", dated, []translation.SlotKind{n, d, d},
			[]translation.Outcome{broken, broken, broken, broken, {Model: "opus-mt-de-en@000000000000", Text: "The [1] will be closed [2]."}},
			[]string{"Die [1] wird [2] gesperrt."}, "", "why=model",
			translate.Counts{Refused: 1, FormCalls: 3, TogetherCalls: 1}},
	} {
		c, s := newCache(), &stub{script: k.script}
		q, _, log := queue(t, c, s, settings)
		j := job("en", k.text)
		j.Slots, j.Kinds = len(k.kinds), k.kinds
		q.Enqueue(j)
		q.Drain(context.Background())
		var asked []string
		for _, a := range s.asked()[len(translation.Forms):] {
			asked = append(asked, strings.TrimPrefix(a, "opus-mt-de-en:"))
		}
		if !slices.Equal(asked, k.asked) {
			t.Errorf("%s: asked %q, want %q", k.name, asked, k.asked)
		}
		if got := c.rows[row{j.Key, "en", model("en")}]; got != k.row {
			t.Errorf("%s: row %q, want %q", k.name, got, k.row)
		}
		k.counts.Shown, k.counts.Queued = 1, 1
		if got := q.Counts(); got != k.counts {
			t.Errorf("%s: counts %+v, want %+v", k.name, got, k.counts)
		}
		if !strings.Contains(log.String(), k.log) || strings.Contains(log.String(), "gesperrt") {
			t.Errorf("%s: log %s, want %q", k.name, log, k.log)
		}
	}
}

// TestAPivotThatLostAPlaceholderIsNotMended (#105 E1): an English row that
// does not carry every placeholder of the German is never stored in another
// language, however well its own ones come back.
func TestAPivotThatLostAPlaceholderIsNotMended(t *testing.T) {
	c := newCache()
	s := &stub{answer: func(m, text string) translation.Outcome {
		return translation.Outcome{Model: translation.ModelVersion(m), Text: text}
	}}
	q, _, _ := queue(t, c, s, settings)
	j := job("ru", "Die [1] ruht vom [2] bis [3], [4] auch")
	j.Slots, j.Kinds = 4, []translation.SlotKind{translation.SlotName, translation.SlotDateTime, translation.SlotDateTime, translation.SlotName}
	c.rows[row{j.Key, "en", model("en")}] = "The [1] rests from [2] to [3]"
	q.Enqueue(j)
	q.Drain(context.Background())
	if got := q.Counts(); got.Stored != 0 || got.Refused != 1 || got.TogetherCalls == 0 || len(c.rows) != 1 {
		t.Errorf("counts %+v, rows %v", got, c.rows)
	}
}

// TestTheStatsLineCountsTheGrouped (#105 E1): the window's line names the
// sentences carried with fewer placeholders and the calls made for them.
func TestTheStatsLineCountsTheGrouped(t *testing.T) {
	en := translation.ModelVersion("opus-mt-de-en")
	broken := translation.Outcome{Model: en, Text: "closed."}
	s := &stub{script: []translation.Outcome{broken, broken, broken, broken, {Model: en, Text: "[1] rests"}}}
	set := settings
	set.StatsEvery = time.Hour
	q, _, log := queue(t, newCache(), s, set)
	j := job("en", "[1] [2] [3] ruht")
	j.Slots = 3
	q.Enqueue(j)
	q.Drain(context.Background())
	q.LogStats()
	q.LogStats()
	for _, w := range []string{"rescued_together=1 together_calls=1", "rescued_together=0 together_calls=0"} {
		if !strings.Contains(log.String(), w) {
			t.Errorf("no %s in %s", w, log)
		}
	}
}

// TestASentenceOfManyCallsLetsGoOfItsRow (#105 E1): no call begins once the
// row's lock is held for Settings.AskTime; the asking goes on under a new
// lock with the answers it has, none asked for twice.
func TestASentenceOfManyCallsLetsGoOfItsRow(t *testing.T) {
	for _, k := range []struct {
		askTime time.Duration
		locks   []int
		stored  int
	}{
		{5 * time.Second, []int{3, 2}, 1},
		{2 * time.Second, []int{2, 2, 1}, 1},
		// one call each time, and Settings.WaitAsks are 3
		{time.Second, []int{1, 1, 1}, 0},
	} {
		c := &locks{cache: newCache()}
		s := &stub{}
		set := settings
		set.AskTime = k.askTime
		clk := &clock{t: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}
		s.answer = func(m, text string) translation.Outcome {
			clk.add(1800 * time.Millisecond)
			c.calls[len(c.calls)-1]++
			answer := "closed."
			if text == "Die [1] ruht" {
				answer = "The [1] rests."
			}
			return translation.Outcome{Model: translation.ModelVersion(m), Text: answer}
		}
		var log bytes.Buffer
		q := translate.New(context.Background(), c, s, set, clk.now, slog.New(slog.NewTextHandler(&log, nil))).WithSleep(func(context.Context, time.Duration) {})
		j := job("en", "Die [1] [2] [3] ruht")
		j.Slots = 3
		q.Enqueue(j)
		q.Drain(context.Background())
		if !slices.Equal(c.calls, k.locks) {
			t.Errorf("%s: calls under each lock %v, want %v", k.askTime, c.calls, k.locks)
		}
		if got := q.Counts(); got.Stored != k.stored || got.Failed != 1-k.stored || got.Refused != 0 {
			t.Errorf("%s: counts %+v, log %s", k.askTime, got, &log)
		}
	}
}

// locks is a cache that counts the calls made under each lock of a row.
type locks struct {
	*cache
	calls []int
}

func (l *locks) Locked(ctx context.Context, key, lang, model string, fill func(string, bool) (string, bool)) (bool, error) {
	l.calls = append(l.calls, 0)
	return l.cache.Locked(ctx, key, lang, model, fill)
}

// TestASlowAnswerNeverStartsTheSentenceAnew (#105 E1): a grouped text the
// translator has taken or reads its model in for is asked again alone, the
// answers before it kept.
func TestASlowAnswerNeverStartsTheSentenceAnew(t *testing.T) {
	en := translation.ModelVersion("opus-mt-de-en")
	broken := translation.Outcome{Model: en, Text: "closed."}
	s := &stub{script: []translation.Outcome{broken, broken, broken, broken, {Reason: translation.Taken}, {Reason: translation.Loading}, {Model: en, Text: "The [1] rests."}}}
	q, _, _ := queue(t, newCache(), s, settings)
	j := job("en", "Die [1] [2] [3] ruht")
	j.Slots = 3
	q.Enqueue(j)
	q.Drain(context.Background())
	want := translate.Counts{Shown: 1, Queued: 1, Stored: 1, RescuedTogether: 1, FormCalls: 3, TogetherCalls: 3}
	if got := q.Counts(); got != want || len(s.asked()) != 7 {
		t.Errorf("%d calls, counts %+v, want 7 and %+v", len(s.asked()), got, want)
	}
}
