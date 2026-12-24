package translation

import (
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// A broken glossary is refused at load, so the package does not start:
// unreadable, empty, a term without German words or short of a language,
// a language no pack serves, an empty word, a word of a code's shape, an
// empty or doubled German word, in any case.
func TestABrokenGlossaryIsRefused(t *testing.T) {
	packs := map[string]Pack{"en": {}, "fr": {}}
	ok := `{"key":"jam","de":["Stau"],"terms":{"en":"jam","fr":"bouchon"}}`
	for name, raw := range map[string]string{
		"json":       `{`,
		"empty":      `{"terms":[]}`,
		"no German":  `{"terms":[{"key":"jam","de":[],"terms":{"en":"jam","fr":"bouchon"}}]}`,
		"short":      `{"terms":[{"key":"jam","de":["Stau"],"terms":{"en":"jam"}}]}`,
		"unknown":    `{"terms":[{"key":"jam","de":["Stau"],"terms":{"en":"jam","xx":"bouchon"}}]}`,
		"blank":      `{"terms":[{"key":"jam","de":["Stau"],"terms":{"en":" ","fr":"bouchon"}}]}`,
		"code":       `{"terms":[{"key":"jam","de":["Stau"],"terms":{"en":"abnormalTraffic","fr":"bouchon"}}]}`,
		"empty de":   `{"terms":[{"key":"jam","de":[""],"terms":{"en":"jam","fr":"bouchon"}}]}`,
		"doubled de": `{"terms":[` + ok + `,` + ok + `]}`,
		"case de":    `{"terms":[{"key":"jam","de":["Stau","STAU"],"terms":{"en":"jam","fr":"bouchon"}}]}`,
	} {
		if _, err := loadGlossary([]byte(raw), packs); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
	g, err := loadGlossary([]byte(`{"terms":[`+ok+`]}`), packs)
	if err != nil || len(g.terms) != 1 || g.byDe[fold("STAU")].Terms["fr"] != "bouchon" {
		t.Fatalf("%+v %v", g, err)
	}
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(error).Error(), "no term") {
			t.Errorf("must: %v", r)
		}
	}()
	mustGlossary([]byte(`{"terms":[]}`), packs)
}

// A word the matching finds with no term in the glossary is no term,
// never a fault: it is left out of the terms, counts as a word outside the
// glossary and is filled back in the publisher's German.
func TestAWordWithoutItsTermIsNoFault(t *testing.T) {
	kept := theGlossary
	t.Cleanup(func() { theGlossary = kept })
	theGlossary = &glossary{byDe: map[string]*Term{}, re: regexp.MustCompile("Stau")}
	if terms, outside := TermsOf("Stau", "en", nil); len(terms) != 0 || !outside {
		t.Errorf("terms %q, outside %v", terms, outside)
	}
	m := MaskTerms("Stau.", nil)
	if got, ok := Unmask("[1].", m.Slots, "en"); !ok || got != "Stau." {
		t.Errorf("filled %q %v", got, ok)
	}
}

// Every German word of the glossary, in every spelling the matching folds
// to it (upper case, lower case, each rune swapped for another of its fold
// orbit), is found and resolves to its term: matching and lookup read one
// folding, so no input the expression matches misses the map.
func TestEveryFoldedSpellingResolves(t *testing.T) {
	for de, term := range theGlossary.byDe {
		for _, word := range wordsFolded(de) {
			for _, s := range spellings(word) {
				if got, outside := TermsOf(s, "en", nil); outside || len(got) != 1 || got[0] != term.Terms["en"] {
					t.Errorf("%q (%s): %q, outside %v", s, word, got, outside)
				}
			}
		}
	}
}

// wordsFolded are the glossary's German words that fold to de.
func wordsFolded(de string) []string {
	var words []string
	for _, t := range theGlossary.terms {
		for _, w := range t.De {
			if fold(w) == de {
				words = append(words, w)
			}
		}
	}
	return words
}

// spellings are a word in capitals, in small letters, and with each letter in
// each of its other cases.
func spellings(word string) []string {
	all := []string{strings.ToUpper(word), strings.ToLower(word)}
	for i, r := range word {
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			all = append(all, word[:i]+string(f)+word[i+utf8.RuneLen(r):])
		}
	}
	return all
}
