package translation

import "testing"

// A table that cannot be read, names an unknown value type, carries an
// expression that does not compile, or a pack that names a hole its
// patterns lack (or lacks a phrase), is refused; the build's own panics.
func TestABrokenTableIsRefused(t *testing.T) {
	pack := `"en": {"intl": "en-GB", "phrases": {"closed": "closed {v}"}, "loc": {"toward": "towards {x}"}}`
	for name, raw := range map[string]string{
		"json":       `{`,
		"type":       `{"valueRe": {}, "phrases": [{"key": "closed", "de": ["{v:NOPE}"]}]}`,
		"expression": `{"valueRe": {"N": "("}, "phrases": [{"key": "closed", "de": ["{v:N}"]}]}`,
		"hole":       `{"valueRe": {"N": "\\d"}, "phrases": [{"key": "closed", "de": ["{w:N} gesperrt"]}], "packs": {` + pack + `}}`,
		"phrase":     `{"valueRe": {}, "phrases": [{"key": "jam", "de": ["Stau"]}], "packs": {` + pack + `}}`,
		"connector":  `{"valueRe": {}, "phrases": [], "packs": {"en": {"loc": {"between": "between {x}"}}}}`,
	} {
		if _, err := loadTables([]byte(raw)); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	if _, err := loadTables([]byte(`{"valueRe": {"N": "\\d"}, "phrases": [{"key": "closed", "de": ["{v:N} gesperrt"]}], "packs": {` + pack + `}}`)); err != nil {
		t.Error(err)
	}
	defer func() {
		if recover() == nil {
			t.Error("a broken build did not panic")
		}
	}()
	mustLoad([]byte(`{`))
}

// The edges no message reaches: an empty text capitalised, a date-time of
// neither, the platform's white space trimmed (and NEL, which it does not
// count as space, kept).
func TestTheEdges(t *testing.T) {
	p, _ := PackOf("tr")
	if capitalise("", p) != "" || capitalise("istanbul", p) != "\u0130stanbul" {
		t.Error("capitalise")
	}
	if _, ok := parseDateTime("ca."); ok {
		t.Error("a date-time of neither")
	}
	if got := jsTrim("\u00a0\u3000\vx\ufeff"); got != "x" {
		t.Errorf("trim %q", got)
	}
	if got := jsTrim("\u0085x"); got != "\u0085x" {
		t.Errorf("trim %q", got)
	}
}
