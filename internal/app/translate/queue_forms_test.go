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

// TestTheFillAsksAgainInTheNextPlaceholderForm (#105 E1): a translation that
// breaks a placeholder is asked again in the next form that fits the
// sentence, and the first answer that carries every placeholder once is
// stored read back into brackets; the asking ends at a form the translator
// does not answer or answers from another model version, and a sentence no
// form carries is refused once, after every fitting form was asked.
func TestTheFillAsksAgainInTheNextPlaceholderForm(t *testing.T) {
	en := translation.ModelVersion("opus-mt-de-en")
	broken := translation.Outcome{Model: en, Text: "closed."}
	for _, k := range []struct {
		name, text string
		script     []translation.Outcome
		asked      []string
		row        string
		counts     translate.Counts
	}{
		{"brackets carry it", "[1] gesperrt.",
			[]translation.Outcome{{Model: en, Text: " [ 1 ] closed. "}},
			[]string{"[1] gesperrt."}, "[1] closed.",
			translate.Counts{Stored: 1, Shown: 1, Queued: 1}},
		{"curly carries it", "[1] zwischen [2] gesperrt.",
			[]translation.Outcome{broken, {Model: en, Text: " {1} closed between { 2 }. "}},
			[]string{"[1] zwischen [2] gesperrt.", "{1} zwischen {2} gesperrt."}, "[1] closed between [2].",
			translate.Counts{Stored: 1, Shown: 1, Queued: 1, RescuedCurly: 1, FormCalls: 1}},
		{"X carries it", "[1] zwischen [2] gesperrt.",
			[]translation.Outcome{broken, {Model: en, Text: "{1} closed"}, {Model: en, Text: "X2 closed after X1."}},
			[]string{"[1] zwischen [2] gesperrt.", "{1} zwischen {2} gesperrt.", "X1 zwischen X2 gesperrt."}, "[2] closed after [1].",
			translate.Counts{Stored: 1, Shown: 1, Queued: 1, RescuedX: 1, FormCalls: 2}},
		{"the hash carries it", "[1] zwischen [2] gesperrt.",
			[]translation.Outcome{broken, broken, {Model: en, Text: "X1 closed"}, {Model: en, Text: "# 1 closed between #2."}},
			[]string{"[1] zwischen [2] gesperrt.", "{1} zwischen {2} gesperrt.", "X1 zwischen X2 gesperrt.", "#1 zwischen #2 gesperrt."}, "[1] closed between [2].",
			translate.Counts{Stored: 1, Shown: 1, Queued: 1, RescuedHash: 1, FormCalls: 3}},
		{"no form carries it", "Linie X77 ab [1].",
			[]translation.Outcome{broken, broken, broken, broken},
			[]string{"Linie X77 ab [1].", "Linie X77 ab {1}.", "Linie X77 ab #1."}, "",
			translate.Counts{Refused: 1, Shown: 1, Queued: 1, FormCalls: 2}},
		{"a form that does not fit is passed over", "Gleis {2} statt [1].",
			[]translation.Outcome{broken, {Model: en, Text: "Track {2} instead of X1."}},
			[]string{"Gleis {2} statt [1].", "Gleis {2} statt X1."}, "Track {2} instead of [1].",
			translate.Counts{Stored: 1, Shown: 1, Queued: 1, RescuedX: 1, FormCalls: 1}},
		{"another model ends it", "[1] gesperrt.",
			[]translation.Outcome{{Model: "opus-mt-de-en@000000000000", Text: "closed."}, {Model: en, Text: "{1} closed."}},
			[]string{"[1] gesperrt."}, "",
			translate.Counts{Refused: 1, Shown: 1, Queued: 1}},
		{"another model ends it after a broken form", "[1] gesperrt.",
			[]translation.Outcome{broken, {Model: "opus-mt-de-en@000000000000", Text: "{1} closed."}},
			[]string{"[1] gesperrt.", "{1} gesperrt."}, "",
			translate.Counts{Refused: 1, Shown: 1, Queued: 1, FormCalls: 1}},
		{"no answer ends it", "[1] gesperrt.",
			[]translation.Outcome{broken, {Reason: translation.Busy}},
			[]string{"[1] gesperrt.", "{1} gesperrt."}, "",
			translate.Counts{Failed: 1, Shown: 1, Queued: 1, FormCalls: 1}},
	} {
		c, s := newCache(), &stub{script: k.script}
		q, _, log := queue(t, c, s, settings)
		j := job("en", k.text)
		j.Slots = strings.Count(k.text, "[")
		q.Enqueue(j)
		q.Drain(context.Background())
		var asked []string
		for _, a := range s.asked() {
			asked = append(asked, strings.TrimPrefix(a, "opus-mt-de-en:"))
		}
		if !slices.Equal(asked, k.asked) {
			t.Errorf("%s: asked %q, want %q", k.name, asked, k.asked)
		}
		if got := c.rows[row{j.Key, "en", model("en")}]; got != k.row {
			t.Errorf("%s: row %q, want %q", k.name, got, k.row)
		}
		if got := q.Counts(); got != k.counts {
			t.Errorf("%s: counts %+v, want %+v", k.name, got, k.counts)
		}
		why := "why=placeholders"
		if strings.HasPrefix(k.name, "another model") {
			why = "why=model"
		}
		if (k.counts.Refused == 1) != strings.Contains(log.String(), why) {
			t.Errorf("%s: log %s, want %s", k.name, log, why)
		}
	}
}

// TestTheStatsLineCountsTheRescues (#105 E1): the window's line names the
// sentences each later form carried and the translator calls made in a
// form after the brackets, and the next line starts again from zero.
func TestTheStatsLineCountsTheRescues(t *testing.T) {
	en := translation.ModelVersion("opus-mt-de-en")
	broken := translation.Outcome{Model: en, Text: "closed."}
	s := &stub{script: []translation.Outcome{
		broken, {Model: en, Text: "{1} closed."},
		broken, broken, {Model: en, Text: "X1 shut."},
		broken, broken, broken, {Model: en, Text: "#1 done."},
	}}
	set := settings
	set.StatsEvery = time.Hour
	q, _, log := queue(t, newCache(), s, set)
	for _, text := range []string{"[1] gesperrt.", "[1] zu.", "[1] fertig."} {
		j := job("en", text)
		j.Slots = 1
		q.Enqueue(j)
		q.Drain(context.Background())
	}
	q.LogStats()
	for _, w := range []string{"stored=3", "rescued_curly=1", "rescued_x=1", "rescued_hash=1", "form_calls=6"} {
		if !strings.Contains(log.String(), w) {
			t.Errorf("no %s in %s", w, log)
		}
	}
	log.Reset()
	q.LogStats()
	for _, w := range []string{"rescued_curly=0", "rescued_x=0", "rescued_hash=0", "form_calls=0"} {
		if !strings.Contains(log.String(), w) {
			t.Errorf("no %s in %s", w, log)
		}
	}
}
