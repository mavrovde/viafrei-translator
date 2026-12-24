package translation_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// GoldenSentence is a sentence of a plan, with its translations filled back.
type GoldenSentence struct {
	De            string  `json:"de"`
	Template      *string `json:"template"`
	Masked        string  `json:"masked"`
	Slots         []struct{ Kind, De string }
	Key           string  `json:"key"`
	Kept          string  `json:"kept"`
	KeptFilled    *string `json:"keptFilled"`
	Doubled       string  `json:"doubled"`
	DoubledFilled *string `json:"doubledFilled"`
}

// GoldenPlan is a message's plan in one language.
type GoldenPlan struct {
	Keys      []string         `json:"keys"`
	Assembled *string          `json:"assembled"`
	Sentences []GoldenSentence `json:"sentences"`
}

// Golden is test/parity/translation/golden.json: the platform's own
// sentence planner and its place render's translation step run on a set of
// German traffic messages, recorded while the platform still translated.
type Golden struct {
	Routes   map[string]*string `json:"routes"`
	Messages []struct {
		Text string `json:"text"`
		Item struct {
			Road, Section, Direction, Junction, NearStreet *string
		} `json:"item"`
		Place     *string               `json:"place"`
		Names     []string              `json:"names"`
		Sentences []string              `json:"sentences"`
		Plans     map[string]GoldenPlan `json:"plans"`
	} `json:"messages"`
	Intact []struct {
		Text   string `json:"text"`
		N      int    `json:"n"`
		Intact bool   `json:"intact"`
	} `json:"intact"`
	States []struct {
		Name    string            `json:"name"`
		Message int               `json:"message"`
		Lang    string            `json:"lang"`
		Queue   bool              `json:"queue"`
		Cache   map[string]string `json:"cache"`
		Reads   []struct {
			Lang, Model string
			Keys        []string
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

// LoadGolden reads the golden from a package directory's depth.
func LoadGolden(t *testing.T, path string) Golden {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var g Golden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// RowOf is the golden row's fields.
func rowOf(g Golden, i int) translation.Row {
	m := g.Messages[i]
	return translation.Row{Road: str(m.Item.Road), Place: str(m.Place), Junction: str(m.Item.Junction), NearStreet: str(m.Item.NearStreet),
		Section: str(m.Item.Section), Direction: str(m.Item.Direction)}
}

// TestThePlannerIsThePlatforms: for every message and every language, byte
// for byte the platform's: the row's names, the sentences, the template
// table's translation, the masked sentence, its slots, its key; the text a
// cached translation that keeps its placeholders fills back, and none from
// one that doubles a placeholder; the assembled message; the model value
// of every route.
func TestThePlannerIsThePlatforms(t *testing.T) {
	g := LoadGolden(t, "../../../test/parity/translation/golden.json")
	if len(g.Routes) != len(translation.Routes) {
		t.Errorf("%d routes, the platform %d", len(translation.Routes), len(g.Routes))
	}
	for lang, want := range g.Routes {
		if m, ok := translation.CacheModel(lang); !ok || m != str(want) {
			t.Errorf("%s: model %q, the platform %q", lang, m, str(want))
		}
	}
	// One subtest a message: each is a leaf held to TST-012's bound on its
	// own (run in parallel, a leaf's time would count the others' too).
	langs := 0
	t.Run("messages", func(t *testing.T) {
		for i := range g.Messages {
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				langs += sameMessage(t, g, i)
			})
		}
	})
	for _, c := range g.Intact {
		if translation.PlaceholdersIntact(c.Text, c.N) != c.Intact {
			t.Errorf("intact %q %d: the platform %v", c.Text, c.N, c.Intact)
		}
	}
	if langs < 300 {
		t.Errorf("%d plans compared", langs)
	}
}

// sameMessage holds a message's names, sentences and plans to the platform's,
// and answers how many plans it compared.
func sameMessage(t *testing.T, g Golden, i int) int {
	t.Helper()
	m, names := g.Messages[i], translation.NamesOf(rowOf(g, i))
	if got := slices.Sorted(maps.Keys(names)); !slices.Equal(got, m.Names) {
		t.Errorf("message %d: names %q, the platform %q", i, got, m.Names)
	}
	if s := translation.Sentences(m.Text); !slices.Equal(s, m.Sentences) {
		t.Errorf("message %d: sentences %q, the platform %q", i, s, m.Sentences)
	}
	for lang, want := range m.Plans {
		samePlan(t, fmt.Sprintf("message %d %s", i, lang), lang, translation.PlanOf(m.Text, lang, names), want)
	}
	return len(m.Plans)
}

// samePlan holds a plan to the platform's.
func samePlan(t *testing.T, what, lang string, p translation.Plan, want GoldenPlan) {
	t.Helper()
	if len(p.Sentences) != len(want.Sentences) {
		t.Fatalf("%s: %d sentences, the platform %d", what, len(p.Sentences), len(want.Sentences))
	}
	if k := p.Keys(); !slices.Equal(k, want.Keys) {
		t.Errorf("%s: keys %q, the platform %q", what, k, want.Keys)
	}
	cached := map[string]string{}
	for j, w := range want.Sentences {
		sameSentence(t, fmt.Sprintf("%s sentence %d", what, j), lang, p.Sentences[j], w)
		cached[p.Sentences[j].Key] = w.Kept
	}
	if a, _, ok := p.Assemble(cached); ok != (want.Assembled != nil) || a != str(want.Assembled) {
		t.Errorf("%s: assembled %q, the platform %q", what, a, str(want.Assembled))
	}
}

// sameSentence holds a sentence of a plan to the platform's.
func sameSentence(t *testing.T, what, lang string, s translation.Sentence, w GoldenSentence) {
	t.Helper()
	if s.De != w.De || s.Templated != (w.Template != nil) || s.Template != str(w.Template) {
		t.Errorf("%s: template %q, the platform %q", what, s.Template, str(w.Template))
	}
	if s.Masked.Text != w.Masked || s.Key != w.Key {
		t.Errorf("%s: masked %q, the platform %q", what, s.Masked.Text, w.Masked)
	}
	slots := make([]struct{ Kind, De string }, len(s.Masked.Slots))
	for k, sl := range s.Masked.Slots {
		slots[k] = struct{ Kind, De string }{string(sl.Kind), sl.De}
	}
	if !slices.Equal(slots, w.Slots) {
		t.Errorf("%s: slots %v, the platform %v", what, slots, w.Slots)
	}
	if f, ok := translation.Unmask(w.Kept, s.Masked.Slots, lang); ok != (w.KeptFilled != nil) || f != str(w.KeptFilled) {
		t.Errorf("%s: filled %q, the platform %q", what, f, str(w.KeptFilled))
	}
	if f, ok := translation.Unmask(w.Doubled, s.Masked.Slots, lang); ok != (w.DoubledFilled != nil) || f != str(w.DoubledFilled) {
		t.Errorf("%s: doubled filled %q, the platform %q", what, f, str(w.DoubledFilled))
	}
}
