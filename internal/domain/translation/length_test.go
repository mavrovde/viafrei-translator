package translation_test

import (
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// A translation is as long as its German text allows, counted in characters
// and without the placeholders: a short note's may be several times as long, a
// sentence written for a note is none.
func TestATranslationIsAsLongAsItsTextAllows(t *testing.T) {
	length := translation.Length{Factor: 2, Extra: 25}
	for _, k := range []struct {
		de, text string
		tooLong  bool
	}{
		{"Fahrbahnverengung", "Rétrécissement de la chaussée", false},
		{"Tiefbauarbeiten", "Roboty budowlane w zakresie inżynierii lądowej i wodnej", false},
		{"Bauabschnitt)", "O pojemności skokowej nieprzekraczającej 2500 cm3", false},
		{"Bauabschnitt)", "Voor de toepassing van deze afdeling wordt verstaan onder:", true},
		{"Dacharbeiten", strings.Repeat("д", 2*12+25), false},
		{"Dacharbeiten", strings.Repeat("д", 2*12+26), true},
		{"[1] der [2].", "[1] " + strings.Repeat("a", 2*5+25-2) + " [2].", false},
		{"[1] der [2].", "[1] " + strings.Repeat("a", 2*5+25) + " [2].", true},
		{" Bau ", "  " + strings.Repeat("a", 31) + "  ", false},
	} {
		if got := length.TooLong(k.de, k.text); got != k.tooLong {
			t.Errorf("%q => %q: %v", k.de, k.text, got)
		}
	}
	if (translation.Length{}).TooLong("Bau", strings.Repeat("a", 5000)) {
		t.Error("no factor is no limit")
	}
}

func BenchmarkTooLong(b *testing.B) {
	length := translation.Length{Factor: 2, Extra: 25}
	for name, k := range map[string][2]string{
		"plain":  {"Einengung der Fahrbahn", "The carriageway is narrowed."},
		"masked": {"Zwischen [1] und [2] ist die Fahrbahn gesperrt.", "Between [1] and [2] the carriageway is closed."},
		"long":   {"Dacharbeiten", strings.Repeat("услуги по ремонт ", 40)},
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				length.TooLong(k[0], k[1])
			}
		})
	}
}
