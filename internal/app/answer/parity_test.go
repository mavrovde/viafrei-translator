package features

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// statesGolden is what this test reads of test/parity/translation/golden.json:
// the messages' rows, and the platform's place render's translation step
// run on one of them per case (gen.mjs).
type statesGolden struct {
	Messages []struct {
		Text string `json:"text"`
		Item struct {
			Road, Section, Direction, Junction, NearStreet *string
		} `json:"item"`
		Place *string `json:"place"`
	} `json:"messages"`
	States []struct {
		Name    string            `json:"name"`
		Message int               `json:"message"`
		Lang    string            `json:"lang"`
		Queue   bool              `json:"queue"`
		Cache   map[string]string `json:"cache"`
		Reads   []struct {
			Model string
			Keys  []string
		} `json:"reads"`
		Result struct {
			State   string  `json:"state"`
			Text    *string `json:"text"`
			Machine *bool   `json:"machine"`
		} `json:"result"`
		Jobs []struct {
			Key, Lang, Masked string
			Slots             int
		} `json:"jobs"`
	} `json:"states"`
}

// TestTheTranslationStatesAreThePlatforms: for each case of the golden
// (done from the template table, done from the cache through the English
// pivot, pending, pending with one sentence held, none without a fill, and
// a cached translation that doubles a placeholder, refused and pending
// again; without a fill a warm cache unread and none, a table sentence
// done), the API answers the state, the text and the machine mark the
// platform answers, reads the cache under its model value and keys, and
// hands the fill the very masked sentences it hands its queue.
func TestTheTranslationStatesAreThePlatforms(t *testing.T) {
	raw, err := os.ReadFile("../../../test/parity/translation/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g statesGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.States) < 9 {
		t.Fatalf("%d cases", len(g.States))
	}
	// Planned as the platform plans: the safety glossary's term slots are
	// the API's own (#105 B2), held by the glossary's tests, and so is the
	// reading of a message's lines (#105 E1), held by its own.
	defer func(p func([]string, string, translation.NameSet) translation.Plan) { planMessage = p }(planMessage)
	planMessage = func(lines []string, lang string, names translation.NameSet) translation.Plan {
		return translation.PlanOf(strings.Join(lines, " "), lang, names)
	}
	defer func(p func([]string, string, string, translation.NameSet) []translation.Plan) { planHeld = p }(planHeld)
	planHeld = func([]string, string, string, translation.NameSet) []translation.Plan { return nil }
	for _, c := range g.States {
		m := g.Messages[c.Message]
		row := translation.Row{Road: str(m.Item.Road), Place: str(m.Place), Junction: str(m.Item.Junction),
			NearStreet: str(m.Item.NearStreet), Section: str(m.Item.Section), Direction: str(m.Item.Direction)}
		cache := &cacheFake{rows: c.Cache}
		var fill TranslationFill
		f := &fillFake{}
		if c.Queue {
			fill = f
		}
		s := translating(cache, fill)
		got := s.translate(WithMessageLanguage(context.Background(), c.Lang), []translation.Message{{Text: m.Text, Family: "traffic_kassel", Row: row}})[0]
		want := translation.Result{State: translation.State(c.Result.State), Lang: c.Lang, Text: str(c.Result.Text), Machine: c.Result.Machine != nil && *c.Result.Machine}
		if got != nil {
			// The glossary's terms are the API's own (#105 B2), no platform's.
			got.Terms, got.LeftOut = nil, false
		}
		if got == nil || !reflect.DeepEqual(*got, want) {
			t.Errorf("%s: %+v, the platform %+v", c.Name, got, want)
		}
		if cache.reads != len(c.Reads) {
			t.Errorf("%s: %d reads, the platform %d", c.Name, cache.reads, len(c.Reads))
		}
		for _, r := range c.Reads {
			if cache.got.model != r.Model || !slices.Equal(cache.got.keys, r.Keys) {
				t.Errorf("%s: read %q %q, the platform %q %q", c.Name, cache.got.model, cache.got.keys, r.Model, r.Keys)
			}
		}
		jobs := make([]translation.Job, len(c.Jobs))
		for i, j := range c.Jobs {
			jobs[i] = translation.Job{Key: j.Key, Lang: j.Lang, Text: j.Masked, Slots: j.Slots}
		}
		for i := range f.jobs {
			// What the placeholders stand for is the API's own (#105 E1), and
			// so is how soon a sentence is wanted (#551).
			f.jobs[i].Kinds, f.jobs[i].Rank = nil, 0
		}
		if !reflect.DeepEqual(f.jobs, jobs) && (len(f.jobs) > 0 || len(jobs) > 0) {
			t.Errorf("%s: jobs %+v, the platform %+v", c.Name, f.jobs, jobs)
		}
	}
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
