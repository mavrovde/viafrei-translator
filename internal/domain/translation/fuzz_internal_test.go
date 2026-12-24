package translation

import (
	"strings"
	"testing"
)

// FuzzLoadTables (TEST-006, TST-016): the road text tables are read by
// loadTables: any bytes read without a crash, to tables or an error, never
// both, never neither.
func FuzzLoadTables(f *testing.F) {
	for _, s := range []string{string(roadtextJSON), `{}`, `{`, `{"valueRe": {"N": "("}}`,
		`{"valueRe": {"N": "\\d"}, "phrases": [{"key": "closed", "de": ["{v:N} gesperrt"]}], "packs": {}}`,
		`{"phrases": [{"key": "x", "de": ["{v:Q} y"]}]}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		tb, err := loadTables(raw)
		if (tb == nil) == (err == nil) {
			t.Fatalf("%q: tables %v, error %v", raw, tb != nil, err)
		}
	})
}

// FuzzParseDateTime (TEST-006, TST-016): a date or time value of a
// message is read by parseDateTime, as the platform's: any text reads
// without a crash, and a value read holds a date or a time.
func FuzzParseDateTime(f *testing.F) {
	for _, s := range []string{"12.10.2026 05:00 Uhr", "ca. 20.00 Uhr", "31.13.", "25:70", "", "12.10.", "Sa 25.10., 20:00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if v, ok := parseDateTime(text); ok && v.date == nil && v.time == nil {
			t.Fatalf("%q: read as neither a date nor a time", text)
		}
	})
}

// FuzzLoadGlossary (TEST-006, TST-016): the safety glossary is read by
// loadGlossary: any bytes read without a crash, to a glossary or an
// error, never both, never neither.
func FuzzLoadGlossary(f *testing.F) {
	for _, s := range []string{string(glossaryJSON), `{}`, `{`, `{"terms":[]}`,
		`{"terms":[{"key":"jam","de":["Stau"],"terms":{"en":"jam"}}]}`,
		`{"terms":[{"key":"jam","de":["St(au"],"terms":{"en":"jam"}}]}`} {
		f.Add([]byte(s))
	}
	packs := map[string]Pack{"en": {}}
	f.Fuzz(func(t *testing.T, raw []byte) {
		g, err := loadGlossary(raw, packs)
		if (g == nil) == (err == nil) {
			t.Fatalf("%q: glossary %v, error %v", raw, g != nil, err)
		}
	})
}

// FuzzForms (TEST-006, TST-016, #105 E1): a placeholder form reads the
// translator's answer, untrusted text, back into brackets (Form.Decode):
// any text is written and read without a crash; a sentence a form fits
// reads back exactly as the brackets write it, every placeholder with its
// own number and none added; and the brackets fit every sentence. Cut into
// parts and joined unanswered, it is the sentence again (Part).
func FuzzForms(f *testing.F) {
	for _, s := range []string{"Die Linie [1] endet an [2].", "Linie X77 ab [1].", "Gleis {2} statt [1].", "Linie[1] fährt.",
		"[1]5 Minuten", "{[1]}", "[ 1 ] und [\u00a02 ]", "X1 X2 {3} [4]", "", "In [1], [2] und [3] - Bis [ 4 ]: Zu [5] (Stand [6]).; [7]", "[999] [1000]"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		brackets := Forms[0].Encode(text)
		if !Forms[0].Fits(text) {
			t.Fatalf("%q: the brackets do not fit", text)
		}
		for _, form := range Forms {
			readsBack(t, form, text, brackets)
		}
		if len(placeholder.FindAllString(text, -1)) > MaxSlots {
			return
		}
		// no kinds and no pair of languages: nothing is reworded
		p := Group(text, nil, Model{})
		p.capital = false
		if got, ok := p.Read(p.Text); text == strings.TrimSpace(text) && (!ok || got != text) {
			t.Fatalf("%q: asked %q, read back %v %q", text, p.Text, ok, got)
		}
	})
}

// readsBack holds a form to what the brackets write, and to refusing no text it
// could carry.
func readsBack(t *testing.T, form Form, text, brackets string) {
	t.Helper()
	back := form.Decode(form.Encode(text))
	if form.Fits(text) {
		if back != brackets {
			t.Fatalf("%s %q: read back %q, the brackets write %q", form.Name, text, back, brackets)
		}
		return
	}
	if form.Name != "brackets" && form.Decode(text) == text && back == brackets {
		t.Fatalf("%s %q: refused though it holds no token and reads back", form.Name, text)
	}
}

// FuzzLoadPhrases (TEST-006, TST-016): the frequent phrases are read by
// loadPhrases: any bytes read without a crash, to a book or an error, never
// both, never neither.
func FuzzLoadPhrases(f *testing.F) {
	for _, s := range []string{string(phrasesJSON), `{}`, `{`, `{"phrases":[{"key":"a","de":["{v:N"],"all":"@a"}]}`,
		`{"lanes":[{"key":"l","de":["("],"all":"x"}],"things":[{"key":"t","de":[""],"all":"y"}]}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		b, err := loadPhrases(raw, map[string]string{"N": `\d+`}, roadText)
		if (b == nil) == (err == nil) {
			t.Fatalf("%q: phrases %v, error %v", raw, b != nil, err)
		}
	})
}
