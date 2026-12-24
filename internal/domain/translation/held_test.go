package translation_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// TestTheHeldPlansKeyAsBefore: what a message asked before every place was a
// placeholder: its towns words, the lines after its place one text, its phrases
// apart; and as one text. A reading that leaves a German word is none.
func TestTheHeldPlansKeyAsBefore(t *testing.T) {
	for _, c := range []struct {
		text         string
		lines, whole []string
	}{
		{"Bauzaun bei Melle", []string{"Bauzaun bei Melle"}, []string{"Bauzaun bei Melle"}},
		{"Kreis Harburg\nHang rutscht\nUmfahrung frei", []string{"Kreis Harburg Hang rutscht Umfahrung frei"}, []string{"Kreis Harburg Hang rutscht Umfahrung frei"}},
		{"A3 Köln Richtung Frankfurt\nzwischen Siegburg und Lohmar\nHang bei Melle rutscht, gesperrt\nBitte Melle meiden.",
			[]string{"Hang bei Melle rutscht", "Bitte Melle meiden."},
			[]string{"[1] Köln Richtung Frankfurt zwischen Siegburg und Lohmar Hang bei Melle rutscht, gesperrt Bitte Melle meiden."}},
		{"A3 zwischen Siegburg und Lohmar Baustelle, Hang bei Melle rutscht. Bitte Melle meiden.",
			[]string{"Hang bei Melle rutscht.", "Bitte Melle meiden."},
			[]string{"[1] zwischen Siegburg und Lohmar [2], Hang bei Melle rutscht.", "Bitte Melle meiden."}},
		{"Straßensperrung Zobelhauser Straße Baustelle. Bitte Melle meiden.", []string{"Bitte Melle meiden."}, []string{"Straßensperrung Zobelhauser Straße [1].", "Bitte Melle meiden."}},
		{"Lohmar Hangpflege, gesperrt", []string{"Lohmar Hangpflege, gesperrt"}, []string{"Lohmar Hangpflege, gesperrt"}},
		{"gesperrt", nil, nil},
		{"", nil, nil},
	} {
		got := translation.HeldPlansOf(lines(c.text), translation.Normalise(c.text), "en", nil)
		if len(got) != 2 || !slices.Equal(asked(got[0]), c.lines) || !slices.Equal(asked(got[1]), c.whole) {
			t.Errorf("%q: %q and %q, want %q and %q", c.text, asked(got[0]), asked(got[1]), c.lines, c.whole)
		}
		for _, p := range got {
			for _, s := range p.Sentences {
				if !s.Templated && s.Key != translation.Key(s.Masked.Text) {
					t.Errorf("%q has the key %q", s.De, s.Key)
				}
			}
		}
	}
}
