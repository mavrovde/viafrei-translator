package translate_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// places are the names of the map near one point.
type places struct {
	at    translation.Point
	names []string
	err   error
	reads int
	metre [2]float64
}

func (p *places) NamesNear(_ context.Context, at translation.Point, words []string, streetM, placeM float64) ([]string, error) {
	p.reads++
	p.metre = [2]float64{streetM, placeM}
	if p.err != nil || at != p.at {
		return nil, p.err
	}
	return slices.DeleteFunc(slices.Clone(p.names), func(n string) bool { return !slices.Contains(words, n) }), nil
}

// TestTheNamesNearATextStayAsPublished (#551 B): a street or a quarter near a
// text's own point is masked before the machine is asked, in both steps of a
// pivot, read once for the sentence, and stored as published under the
// sentence's own key; elsewhere, and for a text of no point, nothing is.
func TestTheNamesNearATextStayAsPublished(t *testing.T) {
	here := translation.Point{Lat: 53.55, Lon: 9.96}
	const text = "Reeperbahn ab [1] in Eimsbüttel gesperrt."
	set := settings
	set.NameStreetM, set.NamePlaceM = 500, 10000
	for _, c := range []struct {
		name  string
		at    *translation.Point
		want  string
		reads int
	}{
		{"near", &here, "[2] ab [1] in [3] gesperrt.", 1},
		{"elsewhere", &translation.Point{Lat: 48, Lon: 11}, text, 1},
		{"no point", nil, text, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := &places{at: here, names: []string{"Reeperbahn", "Eimsbüttel", "Quillau"}}
			held, s := newCache(), &stub{answer: echo}
			q, _, _ := queue(t, held, s, set)
			q.WithNames(p)
			j := job("ru", text)
			j.Slots, j.Kinds, j.At = 1, []translation.SlotKind{translation.SlotDateTime}, c.at
			q.Enqueue(j)
			q.Drain(context.Background())
			if got := s.asked(); !slices.Equal(got, []string{"opus-mt-de-en:" + c.want, "opus-mt-en-ru:en(" + c.want + ")"}) {
				t.Errorf("asked %q", got)
			}
			if got := held.rows[row{j.Key, "ru", model("ru")}]; got != "ru(en("+text+"))" {
				t.Errorf("stored %q", got)
			}
			if p.reads != c.reads || c.reads > 0 && p.metre != [2]float64{500, 10000} {
				t.Errorf("%d reads, %v m", p.reads, p.metre)
			}
		})
	}
}

// TestATextOfNamesAloneAsksNoMachine: one that is nothing but names near it is
// stored as it is.
func TestATextOfNamesAloneAsksNoMachine(t *testing.T) {
	here := translation.Point{Lat: 53.55, Lon: 9.96}
	c, s := newCache(), &stub{answer: echo}
	q, _, _ := queue(t, c, s, settings)
	q.WithNames(&places{at: here, names: []string{"Reeperbahn"}})
	j := job("en", "Reeperbahn")
	j.At = &here
	q.Enqueue(j)
	q.Drain(context.Background())
	if len(s.asked()) != 0 || c.rows[row{j.Key, "en", model("en")}] != "Reeperbahn" {
		t.Errorf("asked %q, stored %v", s.asked(), c.rows)
	}
}

// TestASentenceWaitsForTheNamesNearIt: while the names cannot be read the
// machine is not asked, for it would translate them; the sentence is asked
// again after the retry pause.
func TestASentenceWaitsForTheNamesNearIt(t *testing.T) {
	here := translation.Point{Lat: 53.55, Lon: 9.96}
	p := &places{at: here, names: []string{"Reeperbahn"}, err: errors.New("down")}
	c, s := newCache(), &stub{answer: echo}
	q, clk, log := queue(t, c, s, settings)
	q.WithNames(p)
	j := job("en", "Reeperbahn gesperrt.")
	j.At = &here
	q.Enqueue(j)
	q.Drain(context.Background())
	if len(s.asked()) != 0 || len(c.rows) != 0 || q.Counts().Failed != 1 || !strings.Contains(log.String(), "reason=names") {
		t.Errorf("asked %q, stored %v, %+v, %s", s.asked(), c.rows, q.Counts(), log)
	}
	p.err = nil
	clk.add(time.Minute + time.Second)
	q.Enqueue(j)
	q.Drain(context.Background())
	if c.rows[row{j.Key, "en", model("en")}] != "en(Reeperbahn gesperrt.)" {
		t.Errorf("stored %v", c.rows)
	}
}

// TestATextWithoutANameAsksForNone: a sentence at a point with no word that
// may be a name reads none and is asked as it is.
func TestATextWithoutANameAsksForNone(t *testing.T) {
	here := translation.Point{Lat: 53.55, Lon: 9.96}
	c, s := newCache(), &stub{answer: echo}
	q, _, _ := queue(t, c, s, settings)
	q.WithNames(&places{at: here, err: errors.New("down")})
	j := job("en", "gesperrt")
	j.At = &here
	q.Enqueue(j)
	q.Drain(context.Background())
	if c.rows[row{j.Key, "en", model("en")}] != "en(gesperrt)" {
		t.Errorf("stored %v", c.rows)
	}
}
