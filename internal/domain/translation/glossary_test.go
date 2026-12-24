package translation_test

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// glossaryPins are the safety glossary's terms pinned per language (#105
// B1): the first 16 hex digits of the SHA-256 of its "key=term" lines, in
// the glossary's order ("de": its German words, joined by "|"). A changed,
// added or removed term changes its language's pin: the test goes red and
// prints the language's terms, for the change to be read and pinned.
var glossaryPins = map[string]string{
	"de": "90d4d74f2936d520",
	"bg": "952537d4e00a94f9",
	"cs": "109aa810aef859fa",
	"da": "a8db91a1d1ecdf0c",
	"el": "17a429c57d8a1567",
	"en": "d52a063d25a3b6ae",
	"es": "3d5b7e6de1c5ad04",
	"fr": "62fc31397bd72f52",
	"hr": "c8313805756573aa",
	"hu": "21632cba08a58644",
	"it": "f4893cfdf73ff8f3",
	"lt": "a08e3c1a4718d1ed",
	"lv": "8a5543a3e51514c6",
	"nl": "77698980f53e3ce3",
	"pl": "221b122a9c2e4f29",
	"pt": "0754b4ea25399448",
	"ro": "733cc32f644d910a",
	"ru": "a438ee02dff1eabb",
	"sk": "6ca5b459fe1de786",
	"sr": "28524608f8470537",
	"tr": "4385812226c68053",
	"uk": "451d80d165de23f3",
}

func TestTheGlossaryIsPinnedPerLanguage(t *testing.T) {
	g := translation.Glossary()
	for lang, want := range glossaryPins {
		lines := make([]string, len(g))
		for i, term := range g {
			w := term.Terms[lang]
			if lang == "de" {
				w = strings.Join(term.De, "|")
			}
			lines[i] = term.Key + "=" + w
		}
		sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
		if got := hex.EncodeToString(sum[:])[:16]; got != want {
			t.Errorf("%s: the glossary's terms changed (pin %s, now %s):\n%s", lang, want, got, strings.Join(lines, "\n"))
		}
	}
	// Every language the road text serves is pinned, and German.
	for lang := range g[0].Terms {
		if _, ok := glossaryPins[lang]; !ok {
			t.Errorf("%s: no pin", lang)
		}
	}
	if len(glossaryPins) != len(g[0].Terms)+1 {
		t.Errorf("%d pins for %d languages and German", len(glossaryPins), len(g[0].Terms))
	}
}

// A term carried from the phrase table is the table's own word for it, so
// a sentence reads the same whether the table or the machine translated
// it; the safety words the issue names are each a term.
func TestTheGlossaryCarriesThePhraseTable(t *testing.T) {
	carried := 0
	var words []string
	for _, term := range translation.Glossary() {
		words = append(words, term.De...)
		if !term.Phrase {
			continue
		}
		carried++
		for lang, w := range term.Terms {
			p, _ := translation.PackOf(lang)
			if p.Phrases[term.Key] != w {
				t.Errorf("%s %s: %q, the phrase table %q", term.Key, lang, w, p.Phrases[term.Key])
			}
		}
	}
	if carried < 10 {
		t.Errorf("%d terms carried", carried)
	}
	for _, w := range []string{"Vollsperrung", "Sperrung", "Stau", "Unfall", "Baustelle", "Gefahr", "Falschfahrer", "Glätte", "Nebel"} {
		if !slices.Contains(words, w) {
			t.Errorf("%s: no term", w)
		}
	}
}

// A sentence's glossary words are masked as term slots, whole words only
// and the longest first, after the row's names (a name that holds one
// stays a name), and filled back term by term in the language.
func TestGlossaryWordsAreMaskedAndFilledTermByTerm(t *testing.T) {
	m := translation.MaskTerms("Staugefahr und Stau, Stauende bei Unfall-Ort am 12.10. wegen Nebel.", translation.NameSet{"Unfall-Ort": true})
	if m.Text != "[1] und [2], Stauende bei [3] am [4] wegen [5]." {
		t.Fatalf("masked %q", m.Text)
	}
	kinds := make([]translation.SlotKind, len(m.Slots))
	for i, s := range m.Slots {
		kinds[i] = s.Kind
	}
	if !slices.Equal(kinds, []translation.SlotKind{translation.SlotTerm, translation.SlotTerm, translation.SlotName, translation.SlotDateTime, translation.SlotTerm}) {
		t.Fatalf("slots %+v", m.Slots)
	}
	got, ok := translation.Unmask("[1] and [2], end of jam near [3] on [4] due to [5].", m.Slots, "en")
	if !ok || got != "risk of congestion and traffic jam, end of jam near Unfall-Ort on 12/10 due to fog." {
		t.Errorf("filled %q %v", got, ok)
	}
	// Capitals are the same term, filled in the language's own case.
	if c := translation.MaskTerms("NEBEL bei Fulda.", nil); c.Text != "[1] bei Fulda." {
		t.Errorf("capitals masked %q", c.Text)
	} else if got, ok := translation.Unmask("[1] near Fulda.", c.Slots, "en"); !ok || got != "fog near Fulda." {
		t.Errorf("capitals filled %q %v", got, ok)
	}
	if pl, ok := translation.Unmask("[5] [1] [2] [3] [4]", m.Slots, "pl"); !ok || !strings.HasPrefix(pl, "mgła ryzyko korka korek") {
		t.Errorf("pl %q %v", pl, ok)
	}
	// Without the glossary (the platform's mask) the words stay.
	if p := translation.Mask("Stau wegen Nebel.", nil); p.Text != "Stau wegen Nebel." {
		t.Errorf("platform mask %q", p.Text)
	}
	// The glossary planner's sentence goes to the machine with the term
	// slots; the platform planner's with the words.
	g, p := translation.GlossaryPlanOf("Nebel bei Fulda.", "en", nil), translation.PlanOf("Nebel bei Fulda.", "en", nil)
	if g.Sentences[0].Masked.Text != "[1] bei Fulda." || p.Sentences[0].Masked.Text != "Nebel bei Fulda." || g.Sentences[0].Key == p.Sentences[0].Key {
		t.Errorf("glossary %+v, platform %+v", g.Sentences[0], p.Sentences[0])
	}
}

// A message's terms in the language, in order and each once, and whether
// it holds a word outside the glossary: those are left out of a
// translated page, which names that once (#105 B2).
func TestTermsOfAMessage(t *testing.T) {
	for _, c := range []struct {
		text, lang string
		names      translation.NameSet
		terms      []string
		outside    bool
	}{
		{"Stau. Unfall! Stau", "en", nil, []string{"traffic jam", "accident"}, false},
		{"Vollsperrung wegen Unfallaufnahme", "fr", nil, []string{"fermeture totale", "constat d’accident en cours"}, true},
		{"StauUnfall", "en", nil, []string{}, true},
		{"Falschfahrer auf der A7", "nl", nil, []string{"spookrijder"}, true},
		{"", "en", nil, []string{}, false},
		// A row's name wins over a glossary word inside it: "Am Stau" is
		// a street, not a jam, and a word outside the glossary.
		{"Unfall Am Stau.", "en", translation.NameSet{"Am Stau": true}, []string{"accident"}, true},
		// Any case: a publisher's capitals are the same terms.
		{"VOLLSPERRUNG. stau", "en", nil, []string{"fully closed", "traffic jam"}, false},
		// Every spelling the matching folds to a word is that word's
		// term: a long s (ſ folds to s, though not by ToLower) and the
		// capital ẞ.
		{"Bau\u017ftelle. STRA\u1e9eENGL\u00c4TTE", "en", nil, []string{"roadworks", "icy roads"}, false},
	} {
		terms, outside := translation.TermsOf(c.text, c.lang, c.names)
		if !slices.Equal(terms, c.terms) || outside != c.outside {
			t.Errorf("%q %s: %q %v, want %q %v", c.text, c.lang, terms, outside, c.terms, c.outside)
		}
	}
}
