package answer

import (
	"context"
	"encoding/json"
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
		Texts  []struct {
			Request struct {
				Text, Under, Kind string
				Lines             []string
				Names             translation.Row
				Point             *translation.Point
				AskStreet         bool
			}
			Answers map[string]map[string]recordedAnswer
		}
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	compared, kinds := 0, map[Kind]bool{}
	for _, c := range g.Texts {
		q := c.Request
		text := Text{Text: q.Text, Lines: q.Lines, Under: q.Under, Kind: Kind(q.Kind), Row: q.Names, Point: q.Point, AskStreet: q.AskStreet}
		kinds[text.Kind] = true
		if len(c.Answers) != len(translation.Routes) {
			t.Fatalf("%d languages", len(c.Answers))
		}
		for lang, states := range c.Answers {
			stored := map[string]string{}
			half := map[string]string{}
			ask := func(rows map[string]string) (recordedAnswer, []translation.Job) {
				f := &fillFake{}
				a := translating(&cacheFake{rows: rows, streets: map[string]string{"0": g.Street}}, f).Translate(context.Background(), lang, []Text{text})[0]
				if (a.Ticket != "") != (a.State == translation.Pending) {
					t.Errorf("%q %s: %s with ticket %q", q.Text, lang, a.State, a.Ticket)
				}
				got := recordedAnswer{State: string(a.State), Text: a.Text, Machine: a.Machine, Terms: a.Terms, LeftOut: a.LeftOut}
				for _, j := range f.jobs {
					got.Jobs = append(got.Jobs, j.Key[:16])
				}
				for _, j := range f.renewed {
					got.Renewed = append(got.Renewed, j.Key[:16])
				}
				return got, f.jobs
			}
			got, jobs := ask(nil)
			compare := func(state string, got recordedAnswer) {
				t.Helper()
				want, ok := states[state]
				if !ok || got.State != want.State || got.Text != want.Text || got.Machine != want.Machine || got.LeftOut != want.LeftOut ||
					!slices.Equal(got.Terms, want.Terms) || !slices.Equal(got.Jobs, want.Jobs) || !slices.Equal(got.Renewed, want.Renewed) {
					t.Errorf("%s %q in %s, %s store:\n got %+v\nwant %+v", q.Kind, q.Text, lang, state, got, want)
				}
				compared++
			}
			compare("empty", got)
			if len(jobs) == 0 {
				continue
			}
			for _, j := range jobs {
				stored[j.Key] = "~" + j.Text + "~"
			}
			keys := compact(func() (k []string) {
				for key := range stored {
					k = append(k, key)
				}
				return k
			}())
			for i, k := range keys {
				if i%2 == 1 {
					half[k] = stored[k]
				}
			}
			got, _ = ask(half)
			compare("half", got)
			got, _ = ask(stored)
			compare("full", got)
			if !strings.Contains(got.Text, "~") {
				t.Errorf("%q in %s: nothing stored is shown: %q", q.Text, lang, got.Text)
			}
		}
	}
	if compared < 3000 || len(kinds) != len(Kinds) {
		t.Errorf("%d answers of %d kinds compared", compared, len(kinds))
	}
}
