package translate_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/app/translate"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

const invented = "Rental and leasing services of other machinery and equipment for the works"

// A translation longer than its German text allows is refused with its own
// reason and not stored, nor is one stored before taken as the sentence's or
// as the step of another language; its row stays, and the sentence cools as
// any refused one. Without the limit each is taken.
func TestTheFillRefusesATranslationFarLongerThanItsText(t *testing.T) {
	de := "Dacharbeiten"
	for name, k := range map[string]struct {
		lang, stored string
		limit        translation.Length
		rows, calls  int
		refused      bool
	}{
		"just made":           {"en", "", translation.Length{Factor: 2, Extra: 25}, 0, 1, true},
		"stored before":       {"en", "en", translation.Length{Factor: 2, Extra: 25}, 1, 0, true},
		"stored English step": {"ru", "en", translation.Length{Factor: 2, Extra: 25}, 1, 0, true},
		"room enough":         {"en", "", translation.Length{Factor: 2, Extra: 50}, 1, 1, false},
		"no limit":            {"en", "", translation.Length{}, 1, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCache()
			s := &stub{answer: func(m, _ string) translation.Outcome {
				return translation.Outcome{Model: translation.ModelVersion(m), Text: invented}
			}}
			set := settings
			set.Length = k.limit
			q, clk, log := queue(t, c, s, set)
			j := job(k.lang, de)
			if k.stored != "" {
				c.rows[row{j.Key, k.stored, model(k.stored)}] = invented
			}
			mark := q.Mark()
			q.Enqueue(j)
			q.Drain(context.Background())
			n := q.Counts()
			if len(c.rows) != k.rows || len(s.asked()) != k.calls || (n.Refused == 1) != k.refused || n.RefusedLength != n.Refused || n.Failed != 0 {
				t.Errorf("rows %v, asked %v, counts %+v", c.rows, s.asked(), n)
			}
			if got := strings.Contains(log.String(), "why=length stored="); got != k.refused || strings.Contains(log.String(), invented) {
				t.Errorf("log %s", log)
			}
			if q.Landed(mark, k.lang, []string{j.Key}) == k.refused {
				t.Errorf("landed %v", !k.refused)
			}
			if !k.refused {
				return
			}
			clk.add(24*time.Hour - time.Second)
			if q.Enqueue(j) != translate.Cooling {
				t.Error("not cooling")
			}
		})
	}
}

// An English step refused for its length is asked once for all the languages
// that need it, and each counts it with that reason.
func TestAnEnglishStepTooLongIsAskedOnce(t *testing.T) {
	c := newCache()
	s := &stub{answer: func(m, _ string) translation.Outcome {
		return translation.Outcome{Model: translation.ModelVersion(m), Text: invented}
	}}
	set := settings
	set.Length, set.CoolingMax = translation.Length{Factor: 2, Extra: 25}, 100
	q, _, _ := queue(t, c, s, set)
	for _, lang := range []string{"ru", "tr"} {
		q.Enqueue(job(lang, "Dacharbeiten"))
		q.Drain(context.Background())
	}
	if n := q.Counts(); len(s.asked()) != 1 || len(c.rows) != 0 || n.Refused != 2 || n.RefusedLength != 2 {
		t.Errorf("asked %v, rows %v, %+v", s.asked(), c.rows, n)
	}
}
