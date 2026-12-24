package translation_test

import (
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// A message that says a closure or a danger is wanted before every other,
// every message before the texts beside it, whatever these say; works are no
// danger.
func TestTheRankOfAText(t *testing.T) {
	for _, c := range []struct {
		text   string
		beside bool
		want   translation.Rank
	}{
		{"Die A1 ist voll gesperrt.", false, translation.RankSafety},
		{"Unfall", false, translation.RankSafety},
		{"Straßensperrung", true, translation.RankBesideSafety},
		{"Unfall", true, translation.RankBesideSafety},
		{"Bauarbeiten", false, translation.RankMessage},
		{"Tagesbaustelle", true, translation.RankBeside},
		{"Vollsperrung wegen Bauarbeiten", false, translation.RankSafety},
		{"Bitte langsam fahren.", false, translation.RankMessage},
		{"Deckenerneuerung", true, translation.RankBeside},
	} {
		if got := translation.RankOf(translation.Message{Text: c.text, Beside: c.beside}); got != c.want {
			t.Errorf("%s: %d, want %d", c.text, got, c.want)
		}
	}
}

// A place is read by the table or left as published, never asked of the
// machine: its connectors are the language's words, its names stay.
func TestAPlaceKeepsItsNames(t *testing.T) {
	if p, ok := translation.PlacePlanOf("zwischen Gifhorn und Bogen", "en"); !ok || len(p.Keys()) != 0 {
		t.Errorf("%+v %t", p, ok)
	} else if text, _, done := p.Assemble(nil); !done || text != "between Gifhorn and Bogen" {
		t.Errorf("%q %t", text, done)
	}
	for _, left := range []string{"Bogen", "Hang abgerutscht zwischen Gifhorn und Bogen, Fahrbahn", ""} {
		if p, ok := translation.PlacePlanOf(left, "en"); ok {
			t.Errorf("%q: %+v", left, p)
		}
	}
	if _, ok := translation.PlacePlanOf("zwischen Gifhorn und Bogen", "xx"); ok {
		t.Error("a language with no pack")
	}
}
