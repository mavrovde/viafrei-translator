package translation_test

import (
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// TestPlaceholderFormsRoundTrip (#105 E1): each form writes a masked
// sentence's brackets its own way and reads its own tokens back as
// brackets, white space inside a delimited token included; the brackets come
// first and write the sentence unchanged.
func TestPlaceholderFormsRoundTrip(t *testing.T) {
	masked := "Die Linie [1] endet an [2], nicht an [12]."
	for i, k := range []struct{ written, answer, read string }{
		{masked, "Linija [ 1 ] ide do [2], ne do [12].", "Linija [1] ide do [2], ne do [12]."},
		{"Die Linie {1} endet an {2}, nicht an {12}.", "Linija { 1 } ide do {2}, ne do {12}.", "Linija [1] ide do [2], ne do [12]."},
		{"Die Linie X1 endet an X2, nicht an X12.", "Linija X1 ide do X2, ne do X12.", "Linija [1] ide do [2], ne do [12]."},
		{"Die Linie #1 endet an #2, nicht an #12.", "Linija #1 ide do # 2, ne do #12.", "Linija [1] ide do [2], ne do [12]."},
	} {
		f := translation.Forms[i]
		if got := f.Encode(masked); got != k.written {
			t.Errorf("form %d: wrote %q, want %q", i, got, k.written)
		}
		got := f.Decode(k.answer)
		if got != k.read {
			t.Errorf("form %d: read %q, want %q", i, got, k.read)
		}
	}
	if len(translation.Forms) != 4 {
		t.Errorf("%d forms", len(translation.Forms))
	}
}

// TestAPlaceholderFormNeverInventsOrRepairs: a form is not sent for a
// sentence that already holds text its reading takes for a placeholder;
// a token the machine broke is left broken, so the answer is refused.
func TestAPlaceholderFormNeverInventsOrRepairs(t *testing.T) {
	brackets, curly, x := translation.Forms[0], translation.Forms[1], translation.Forms[2]
	for _, k := range []struct {
		masked                 string
		brackets, curly, xFits bool
	}{
		{"Linie [1] fährt.", true, true, true},
		{"Linie X77 ab [1].", true, true, false},
		{"Linie AX7 ab [1].", true, true, true},
		{"Gleis {2} statt [1].", true, false, true},
		{"Linie[1] fährt.", true, true, false},
		{"[1]5 Minuten", true, true, false},
	} {
		if brackets.Fits(k.masked) != k.brackets || curly.Fits(k.masked) != k.curly || x.Fits(k.masked) != k.xFits {
			t.Errorf("%q: fits %v %v %v", k.masked, brackets.Fits(k.masked), curly.Fits(k.masked), x.Fits(k.masked))
		}
	}
	if hash := translation.Forms[3]; hash.Fits("Gleis #2 statt [1].") || hash.Fits("[1]5 Minuten") || !hash.Fits("Linie X77 ab [1].") {
		t.Error("the hash form fits a sentence it would misread, or not one it reads")
	}
	if got := translation.Forms[3].Decode("#1234"); got != "#1234" {
		t.Errorf("a longer number read as %q", got)
	}
	for i, broken := range []string{"do 2] i [1]", "do 2} i {1}", "do X 2 i X1", "do 2 i #1"} {
		if got := translation.Forms[i].Decode(broken); translation.PlaceholdersIntact(got, 2) {
			t.Errorf("%q read as intact %q", broken, got)
		}
	}
}
