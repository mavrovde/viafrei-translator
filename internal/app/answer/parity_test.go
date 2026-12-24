package answer

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// stateCase is one case of the golden's translation step.
type stateCase struct {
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
}

// statesGolden is what this test reads of test/parity/translation/golden.json:
// the messages' rows, and the translation step of the platform's place render
// run on one of them per case, recorded while the platform still translated.
type statesGolden struct {
	Messages []struct {
		Text string `json:"text"`
		Item struct {
			Road, Section, Direction, Junction, NearStreet *string
		} `json:"item"`
		Place *string `json:"place"`
	} `json:"messages"`
	States []stateCase `json:"states"`
}

// withoutFill are the cases the service answers otherwise than the platform,
// on purpose. Without a fill the platform did not read its cache, so that a warm
// one was answered in German; the service reads it and shows what it holds.
var withoutFill = map[string]translation.Result{
	"none": {State: translation.None, Lang: "tr"},
	"none, cache warm": {State: translation.Done, Lang: "fr", Machine: true,
		Text: "<fr> Die Klara-Zobel-Allee ist zwischen Quillstraße und Bahnhof Quillau voll gesperrt. <fr> Eine Umleitung ist ausgeschildert."},
}

// TestTheTranslationStatesAreThePlatforms: for each case of the golden
// (done from the template table, done from the cache through the English
// pivot, pending, pending with one sentence held, none without a fill, and
// a cached translation that doubles a placeholder, refused and pending
// again; without a fill a table sentence done), the service answers the state, the text and the machine mark the
// platform answers, reads the cache under its model value and keys, and
// hands the fill the very masked sentences it hands its queue. In two cases
// it answers otherwise on purpose (withoutFill).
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
	// the service's own, held by the glossary's tests, and so is the
	// reading of a message's lines, held by its own.
	defer func(p func([]string, string, translation.NameSet) translation.Plan) { planMessage = p }(planMessage)
	planMessage = func(lines []string, lang string, names translation.NameSet) translation.Plan {
		return translation.PlanOf(strings.Join(lines, " "), lang, names)
	}
	defer func(p func([]string, string, string, translation.NameSet) []translation.Plan) { planHeld = p }(planHeld)
	planHeld = func([]string, string, string, translation.NameSet) []translation.Plan { return nil }
	otherwise := 0
	for _, c := range g.States {
		m := g.Messages[c.Message]
		row := translation.Row{Road: str(m.Item.Road), Place: str(m.Place), Junction: str(m.Item.Junction),
			NearStreet: str(m.Item.NearStreet), Section: str(m.Item.Section), Direction: str(m.Item.Direction)}
		if _, ok := withoutFill[c.Name]; ok {
			otherwise++
		}
		c.answered(t, Text{Text: m.Text, Kind: Message, Row: row})
	}
	if otherwise != len(withoutFill) {
		t.Errorf("%d of the %d cases answered otherwise are in the golden", otherwise, len(withoutFill))
	}
}

// answered holds the service's answer, reads and jobs for a case to the platform's.
func (c stateCase) answered(t *testing.T, text Text) {
	t.Helper()
	cache := &cacheFake{rows: c.Cache}
	var fill Fill
	f := &fillFake{}
	if c.Queue {
		fill = f
	}
	s := translating(cache, fill)
	got := s.Translate(context.Background(), c.Lang, []Text{text})[0].Result
	want := translation.Result{State: translation.State(c.Result.State), Lang: c.Lang, Text: str(c.Result.Text), Machine: c.Result.Machine != nil && *c.Result.Machine}
	reads := len(c.Reads)
	if ours, ok := withoutFill[c.Name]; ok {
		if c.Queue || want.State != translation.None || reads != 0 {
			t.Errorf("%s: the platform answers %+v after %d reads", c.Name, want, reads)
		}
		want, reads = ours, 1
	}
	// The glossary's terms are the service's own, no platform's.
	got.Terms, got.LeftOut = nil, false
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: %+v, not %+v", c.Name, got, want)
	}
	if cache.reads != reads {
		t.Errorf("%s: %d reads, not %d", c.Name, cache.reads, reads)
	}
	for _, r := range c.Reads {
		if cache.got.model != r.Model || !slices.Equal(cache.got.keys, r.Keys) {
			t.Errorf("%s: read %q %q, the platform %q %q", c.Name, cache.got.model, cache.got.keys, r.Model, r.Keys)
		}
	}
	c.handedOver(t, f.jobs)
}

// handedOver holds the jobs handed to the fill to the platform's.
func (c stateCase) handedOver(t *testing.T, got []translation.Job) {
	t.Helper()
	jobs := make([]translation.Job, len(c.Jobs))
	for i, j := range c.Jobs {
		jobs[i] = translation.Job{Key: j.Key, Lang: j.Lang, Text: j.Masked, Slots: j.Slots}
	}
	for i := range got {
		// What the placeholders stand for is the service's own, and
		// so is how soon a sentence is wanted.
		got[i].Kinds, got[i].Rank = nil, 0
	}
	if !reflect.DeepEqual(got, jobs) && (len(got) > 0 || len(jobs) > 0) {
		t.Errorf("%s: jobs %+v, the platform %+v", c.Name, got, jobs)
	}
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
