package translation_test

import (
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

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
		Place     *string  `json:"place"`
		Names     []string `json:"names"`
		Sentences []string `json:"sentences"`
		Plans     map[string]struct {
			Keys      []string `json:"keys"`
			Assembled *string  `json:"assembled"`
			Sentences []struct {
				De            string  `json:"de"`
				Template      *string `json:"template"`
				Masked        string  `json:"masked"`
				Slots         []struct{ Kind, De string }
				Key           string  `json:"key"`
				Kept          string  `json:"kept"`
				KeptFilled    *string `json:"keptFilled"`
				Doubled       string  `json:"doubled"`
				DoubledFilled *string `json:"doubledFilled"`
			} `json:"sentences"`
		} `json:"plans"`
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
		for i, m := range g.Messages {
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				names := translation.NamesOf(rowOf(g, i))
				got := make([]string, 0, len(names))
				for n := range names {
					got = append(got, n)
				}
				slices.Sort(got)
				if !slices.Equal(got, m.Names) && (len(got) > 0 || len(m.Names) > 0) {
					t.Errorf("message %d: names %q, the platform %q", i, got, m.Names)
				}
				if s := translation.Sentences(m.Text); !slices.Equal(s, m.Sentences) {
					t.Errorf("message %d: sentences %q, the platform %q", i, s, m.Sentences)
				}
				for lang, want := range m.Plans {
					langs++
					p := translation.PlanOf(m.Text, lang, names)
					if len(p.Sentences) != len(want.Sentences) {
						t.Fatalf("message %d %s: %d sentences, the platform %d", i, lang, len(p.Sentences), len(want.Sentences))
					}
					if k := p.Keys(); !slices.Equal(k, want.Keys) && (len(k) > 0 || len(want.Keys) > 0) {
						t.Errorf("message %d %s: keys %q, the platform %q", i, lang, k, want.Keys)
					}
					cached := map[string]string{}
					for j, w := range want.Sentences {
						s := p.Sentences[j]
						if s.De != w.De || s.Templated != (w.Template != nil) || s.Template != str(w.Template) {
							t.Errorf("message %d %s sentence %d: template %q, the platform %q", i, lang, j, s.Template, str(w.Template))
						}
						if s.Masked.Text != w.Masked || s.Key != w.Key {
							t.Errorf("message %d %s sentence %d: masked %q, the platform %q", i, lang, j, s.Masked.Text, w.Masked)
						}
						slots := make([]struct{ Kind, De string }, len(s.Masked.Slots))
						for k, sl := range s.Masked.Slots {
							slots[k] = struct{ Kind, De string }{string(sl.Kind), sl.De}
						}
						if !slices.Equal(slots, w.Slots) && (len(slots) > 0 || len(w.Slots) > 0) {
							t.Errorf("message %d %s sentence %d: slots %v, the platform %v", i, lang, j, slots, w.Slots)
						}
						if f, ok := translation.Unmask(w.Kept, s.Masked.Slots, lang); ok != (w.KeptFilled != nil) || f != str(w.KeptFilled) {
							t.Errorf("message %d %s sentence %d: filled %q, the platform %q", i, lang, j, f, str(w.KeptFilled))
						}
						if f, ok := translation.Unmask(w.Doubled, s.Masked.Slots, lang); ok != (w.DoubledFilled != nil) || f != str(w.DoubledFilled) {
							t.Errorf("message %d %s sentence %d: doubled filled %q, the platform %q", i, lang, j, f, str(w.DoubledFilled))
						}
						cached[s.Key] = w.Kept
					}
					if a, _, ok := p.Assemble(cached); ok != (want.Assembled != nil) || a != str(want.Assembled) {
						t.Errorf("message %d %s: assembled %q, the platform %q", i, lang, a, str(want.Assembled))
					}
				}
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
