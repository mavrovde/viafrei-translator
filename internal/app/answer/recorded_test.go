package answer

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// recordedAnswer is what viafrei-api answered for one text in one language with
// one state of the store.
type recordedAnswer struct {
	State, Text   string
	Machine       bool
	Terms         []string
	LeftOut       bool
	Jobs, Renewed []string
}

// TestTheAnswersAreThoseOfTheAPI: for real and made-up messages of every kind,
// in all 21 languages, with an empty, a half-filled and a full store, the
// service answers byte for byte what viafrei-api answered before the move, and
// hands the fill the same sentences (test/parity/answers/README.md says how it
// was recorded).
func TestTheAnswersAreThoseOfTheAPI(t *testing.T) {
	raw, err := os.ReadFile("../../../test/parity/answers/answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Street string
		Texts  []recordedText
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, c := range g.Texts {
		kinds[c.Request.Kind] = true
		if len(c.Answers) != len(translation.Routes) {
			t.Fatalf("%d languages", len(c.Answers))
		}
	}
	if len(g.Texts) < 100 || len(kinds) != len(Kinds) {
		t.Errorf("%d texts of %d kinds", len(g.Texts), len(kinds))
	}
	for lang := range translation.Routes {
		t.Run(lang, func(t *testing.T) {
			t.Parallel()
			store, fill := &cacheFake{streets: map[string]string{"0": g.Street}}, &fillFake{}
			r := replay{t: t, lang: lang, store: store, fill: fill, s: translating(store, fill)}
			for _, c := range g.Texts {
				r.text(c)
			}
		})
	}
}

// recordedText is a request's text and its answers by language and by what the
// store held.
type recordedText struct {
	Request struct {
		Text, Under, Kind string
		Lines             []string
		Names             translation.Row
		Point             *translation.Point
		AskStreet         bool
	}
	Answers map[string]map[string]recordedAnswer
}

// replay asks the service for recorded texts in one language.
type replay struct {
	t     *testing.T
	lang  string
	store *cacheFake
	fill  *fillFake
	s     *Service
}

// text asks for c with a store that holds nothing, half and all of it.
func (r replay) text(c recordedText) {
	r.ask(c, "empty", nil)
	if len(r.fill.jobs) == 0 {
		return
	}
	stored, half := map[string]string{}, map[string]string{}
	for _, j := range r.fill.jobs {
		stored[j.Key] = "~" + j.Text + "~"
	}
	for i, k := range slices.Sorted(maps.Keys(stored)) {
		if i%2 == 1 {
			half[k] = stored[k]
		}
	}
	r.ask(c, "half", half)
	if got := r.ask(c, "full", stored); !strings.Contains(got.Text, "~") {
		r.t.Errorf("%q: nothing stored is shown: %q", c.Request.Text, got.Text)
	}
}

// ask holds one answer to the recorded one.
func (r replay) ask(c recordedText, state string, rows map[string]string) recordedAnswer {
	q := c.Request
	r.store.rows, r.fill.jobs, r.fill.renewed = rows, nil, nil
	a := r.s.Translate(context.Background(), r.lang, []Text{{Text: q.Text, Lines: q.Lines, Under: q.Under, Kind: Kind(q.Kind), Row: q.Names, Point: q.Point, AskStreet: q.AskStreet}})[0]
	if (a.Ticket != "") != (a.State == translation.Pending) {
		r.t.Errorf("%q: %s with ticket %q", q.Text, a.State, a.Ticket)
	}
	got := recordedAnswer{State: string(a.State), Text: a.Text, Machine: a.Machine, Terms: a.Terms, LeftOut: a.LeftOut}
	for _, j := range r.fill.jobs {
		got.Jobs = append(got.Jobs, j.Key[:16])
	}
	for _, j := range r.fill.renewed {
		got.Renewed = append(got.Renewed, j.Key[:16])
	}
	want, ok := c.Answers[r.lang][state]
	if !ok || got.State != want.State || got.Text != want.Text || got.Machine != want.Machine || got.LeftOut != want.LeftOut ||
		!slices.Equal(got.Terms, want.Terms) || !slices.Equal(got.Jobs, want.Jobs) || !slices.Equal(got.Renewed, want.Renewed) {
		r.t.Errorf("%s %q, %s store:\n got %+v\nwant %+v", q.Kind, q.Text, state, got, want)
	}
	return got
}
