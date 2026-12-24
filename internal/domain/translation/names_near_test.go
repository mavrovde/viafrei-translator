package translation_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// TestTheNamesATextMayHold: the parts looked up near a text's point begin and
// end like a name; a word that names no place or that a reader must
// understand is none.
func TestTheNamesATextMayHold(t *testing.T) {
	for text, want := range map[string][]string{
		"Reeperbahn ab [1] gesperrt":             {"Reeperbahn"},
		"in Eimsbüttel wegen Bauarbeiten":        {"Eimsbüttel"},
		"am Platz der Republik, Ecke Dornbusch.": {"Platz", "Platz der Republik", "Republik", "Ecke", "Ecke Dornbusch", "Dornbusch"},
		"an der Unfallstelle [1] Vollsperrung":   nil,
		"heute gesperrt":                         nil,
		"an der Schule, bis Ostern":              nil,
	} {
		if got := translation.NameCandidates(text); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// TestNamesMaskedAndFilledBack: each occurrence takes the next placeholder
// after the text's own, up to the most a sentence may carry.
func TestNamesMaskedAndFilledBack(t *testing.T) {
	names := translation.NameSet{"Reeperbahn": true, "Am Dornbusch": true}
	const text = "Reeperbahn [1], Am Dornbusch, Reeperbahn"
	masked, given := translation.MaskNames(text, names, 1)
	if masked != "[2] [1], [3], [4]" || !slices.Equal(given, []string{"Reeperbahn", "Am Dornbusch", "Reeperbahn"}) {
		t.Errorf("%q %q", masked, given)
	}
	if got := translation.FillNames("[4] [1] [3] [2] [5]", 1, given); got != "Reeperbahn [1] Am Dornbusch Reeperbahn [5]" {
		t.Errorf("filled %q", got)
	}
	if masked, given = translation.MaskNames(text, names, translation.MaxSlots-1); masked != "[999] [1], Am Dornbusch, Reeperbahn" || len(given) != 1 {
		t.Errorf("over the limit: %q %q", masked, given)
	}
}
