package translation

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The safety glossary (#105 B): the words of a road message a wrong
// translation makes a safety problem (a closure, a jam, an accident, a
// danger, ice, fog, a wrong-way driver) are never left to the machine
// translation. Each is one term of glossary.json: its German words and its
// word in every language the road text serves, pinned by a test, so a
// changed term goes red. A sentence's glossary words are masked as term
// slots before it goes to the machine and filled back term by term; a
// term carried from the phrase table ("phrase": true) is the table's own
// word for it, so a sentence reads the same whether the table or the
// machine translated it.

//go:embed glossary.json
var glossaryJSON []byte

// Term is one term of the glossary: its key, its German words and its
// word in each language.
type Term struct {
	Key    string   `json:"key"`
	De     []string `json:"de"`
	Phrase bool     `json:"phrase"`
	// Works is a term for works on a road: a safety word, but no danger that
	// must be said first.
	Works bool              `json:"works"`
	Terms map[string]string `json:"terms"`
}

type glossaryFile struct {
	Terms []Term `json:"terms"`
}

// glossary is the loaded glossary: its terms, each German word's term,
// and the expression that finds the German words, the longest first.
type glossary struct {
	terms []Term
	byDe  map[string]*Term
	re    *regexp.Regexp
}

// loadGlossary reads the glossary: every term's German words unique and
// non-empty, and its word in exactly the languages the packs serve, none
// empty and none a code's shape (a raw publisher code is never a word).
func loadGlossary(raw []byte, packs map[string]Pack) (*glossary, error) {
	var f glossaryFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, err
	}
	if len(f.Terms) == 0 {
		return nil, errors.New("glossary: no term")
	}
	g := &glossary{byDe: map[string]*Term{}}
	var words []string
	for i := range f.Terms {
		t := &f.Terms[i]
		if err := t.check(packs); err != nil {
			return nil, err
		}
		for _, de := range t.De {
			if de == "" || g.byDe[fold(de)] != nil {
				return nil, fmt.Errorf("glossary: %s: German word %q empty or twice", t.Key, de)
			}
			g.byDe[fold(de)] = t
			words = append(words, regexp.QuoteMeta(de))
		}
	}
	// The longest first: Staugefahr is one term, not Stau and a remainder.
	slices.SortStableFunc(words, func(a, b string) int { return len(b) - len(a) })
	g.terms = f.Terms
	g.re = regexp.MustCompile("(?i)" + strings.Join(words, "|"))
	return g, nil
}

// check holds a term to German words and a word in exactly the packs' languages.
func (t *Term) check(packs map[string]Pack) error {
	if len(t.De) == 0 || len(t.Terms) != len(packs) {
		return fmt.Errorf("glossary: %s: %d German words, %d languages of %d", t.Key, len(t.De), len(t.Terms), len(packs))
	}
	for lang, w := range t.Terms {
		if _, ok := packs[lang]; !ok || strings.TrimSpace(w) == "" || codeShape.MatchString(w) {
			return fmt.Errorf("glossary: %s: %s %q", t.Key, lang, w)
		}
	}
	return nil
}

// codeShape is a raw publisher code's shape: a lower-case word with an
// upper-case letter inside (roadworks codes such as maintenanceWorks).
var codeShape = regexp.MustCompile(`^\p{Ll}+\p{Lu}`)

func mustGlossary(raw []byte, packs map[string]Pack) *glossary {
	g, err := loadGlossary(raw, packs)
	if err != nil {
		panic(err)
	}
	return g
}

var theGlossary = mustGlossary(glossaryJSON, roadText.packs)

// Glossary is every term of the glossary, in its order.
func Glossary() []Term { return slices.Clone(theGlossary.terms) }

// termSpans are the glossary's German words in a sentence, in any case,
// whole words only: neither a letter nor a digit right before or after one.
func (g *glossary) termSpans(text string) []span {
	var out []span
	for _, m := range g.re.FindAllStringIndex(text, -1) {
		before, _ := utf8.DecodeLastRuneInString(text[:m[0]])
		after, _ := utf8.DecodeRuneInString(text[m[1]:])
		if isLetterOrDigit(before) || isLetterOrDigit(after) {
			continue
		}
		out = append(out, span{m[0], m[1], SlotTerm})
	}
	return out
}

// termIn is a term slot's word in lang: the term its German word names,
// in any case, and whether the glossary names it. A word the expression
// matched always has its term (both read one folding, fold); a word it
// has none for is no term, never a fault.
func termIn(de, lang string) (string, bool) {
	t := theGlossary.byDe[fold(de)]
	if t == nil {
		return "", false
	}
	return t.Terms[lang], true
}

// fold is a German word's case-free form, by the folding the expression's
// (?i) matches with (Unicode simple folding): each rune is the least rune
// of its fold orbit, so every spelling the expression matches ("STAU",
// "Bauſtelle" with a long s) is the same key. A publisher's capitals are
// the same term; an upper-case ß written as SS is not matched (#105).
func fold(de string) string {
	return strings.Map(func(r rune) rune {
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			least = min(least, f)
		}
		return least
	}, de)
}

// TermsOf are the glossary's terms of a text in lang, in the order they
// occur, each once, and whether the text holds a word outside the
// glossary (a name, a value or the publisher's other words): those stay
// the publisher's German and are left out of a translated page, which
// names that once. The text is read as MaskTerms masks it, so a row's
// name wins over a glossary word inside it ("Am Stau" is a street, not a
// jam).
func TermsOf(text, lang string, names NameSet) ([]string, bool) {
	m := MaskTerms(text, names)
	out := []string{}
	outside := false
	for _, s := range m.Slots {
		if s.Kind != SlotTerm {
			outside = true
			continue
		}
		if t, ok := termIn(s.De, lang); !ok {
			outside = true
		} else if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	rest := placeholder.ReplaceAllString(m.Text, "")
	return out, outside || strings.ContainsFunc(rest, isLetterOrDigit)
}
