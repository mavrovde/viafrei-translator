package translation_test

import (
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// TestEveryPlaceIsAPlaceholder: a phrase is one template whichever towns,
// streets and junctions it names; a word that is a town's name too, or that
// only follows a word a place follows, stays a word.
func TestEveryPlaceIsAPlaceholder(t *testing.T) {
	for text, want := range map[string]string{
		"zwischen Peine und Melle": "zwischen [1] und [2]",
		// what stands between is no place for that alone
		"zwischen Abzweig nach Melle und Abzweig nach Aachen": "zwischen Abzweig nach [1] und Abzweig nach [2]",
		"zwischen Tor 3 und Höhe P53":                         "zwischen Tor [1] und Höhe P53",
		"zwischen Frauen und Männern":                         "zwischen Frauen und Männern",
		"zwischen Wohnzwecken und Nichtwohnzwecken":           "zwischen Wohnzwecken und Nichtwohnzwecken",
		"zwischen Montag und Freitag":                         "zwischen Montag und Freitag",
		"zwischen Januar und Mai":                             "zwischen Januar und Mai",
		"zwischen Ostern und Pfingsten":                       "zwischen Ostern und Pfingsten",
		"zwischen Schule und Kirche":                          "zwischen Schule und Kirche",
		// nor is a common noun behind a word a place follows
		"Richtung Tunnel, Richtung Klinikum":          "Richtung Tunnel, Richtung Klinikum",
		"Richtung Grenzübergang und Richtung Am Zoll": "Richtung Grenzübergang und Richtung Am Zoll",
		"Richtung Autotunnel":                         "Richtung Autotunnel",
		"Richtung Überholspur und Richtung Fahrbahn":  "Richtung Überholspur und Richtung Fahrbahn",
		// nor a word a town is called by
		"Waren auf der Fahrbahn, Schilder in Rot, laut Bescheid": "Waren auf der Fahrbahn, Schilder in Rot, laut Bescheid",
		"Bauzaun in Frankfurt am Main":                           "Bauzaun in [1]",
		"Bauzaun in Frankfurt":                                   "Bauzaun in [1]",
		"Umleitung über Zobelsdorfer Straße und Alte Allee":      "Umleitung über [1] und [2]",
		"Arbeiten an der AS Celle und in der OD Bad Orb":         "Arbeiten an der AS [1] und in der OD [2]",
		"Sperrung Richtung Innenstadt und Richtung Weidenhof":    "[1] Richtung Innenstadt und Richtung [2]",
		"Neubau der Halle, Ausbau im Wald, Nebel auf dem Berg":   "Neubau der Halle, Ausbau im Wald, [1] auf dem Berg",
		"zwischen Fahrbahn und Gehweg":                           "zwischen Fahrbahn und Gehweg",
		"Dieser Weg ist frei":                                    "Dieser Weg ist frei",
		"zwischen Bad Hersfeld und Kirchheim am [Bauzaun]":       "zwischen [1] und [2] am [3]",
	} {
		if got := translation.MaskPlaces(text, nil).Text; got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	// a glossary word is a term, though a place's word stands before it
	if got := translation.MaskPlaces("Richtung Stau", nil); got.Text != "Richtung [1]" || got.Slots[0].Kind != translation.SlotTerm {
		t.Errorf("a term behind a place's word: %+v", got)
	}
	// the rows held from before are keyed without the register
	if got := translation.MaskTerms("Bauzaun in Gesmold und Aachen", nil).Text; got != "Bauzaun in Gesmold und Aachen" {
		t.Errorf("MaskTerms %q", got)
	}
}

// TestATwoDigitYearIsPartOfItsDate: "16.01.26" is one date, its year written
// out; read as "16.01." and 26 it was shown as "16/0126". Its sentence has one
// placeholder and the key of the same sentence with the year written out.
func TestATwoDigitYearIsPartOfItsDate(t *testing.T) {
	for text, want := range map[string]string{
		"Hang rutscht bis 16.01.26":                   "Hang rutscht bis [1]",
		"Hang rutscht bis 16.01.26.":                  "Hang rutscht bis [1].",
		"Hang rutscht ab Fr, 16.01.26, 8:30 Uhr früh": "Hang rutscht ab [1] früh",
		"Hang rutscht bis 16.01.2026":                 "Hang rutscht bis [1]",
		"Hang rutscht im Abschnitt 1.2.10":            "Hang rutscht im Abschnitt [1]",
		"Hang rutscht im Abschnitt 1.2.10.3.":         "Hang rutscht im Abschnitt [1].",
		"Hang rutscht am 16.01. 26 Mal":               "Hang rutscht am [1] [2] Mal",
		"Hang rutscht 16.01.20:00 Uhr":                "Hang rutscht [1][2]",
	} {
		for name, mask := range map[string]func(string, translation.NameSet) translation.Masked{"Mask": translation.Mask, "MaskTerms": translation.MaskTerms, "MaskPlaces": translation.MaskPlaces} {
			if got := mask(text, nil).Text; got != want {
				t.Errorf("%s %q: %q, want %q", name, text, got, want)
			}
		}
	}
	short, long := translation.TextPlanOf("Hang rutscht bis 16.01.26", "en", nil), translation.TextPlanOf("Hang rutscht bis 16.01.2026", "en", nil)
	if short.Sentences[0].Key != long.Sentences[0].Key {
		t.Error("two keys for one sentence")
	}
	got, _, ok := short.Assemble(map[string]string{short.Sentences[0].Key: "Slope slipping until [1]"})
	if !ok || got != "Slope slipping until 16/01/2026" {
		t.Errorf("shown %q %v", got, ok)
	}
	section := translation.TextPlanOf("Hang rutscht im Abschnitt 1.2.10", "en", nil)
	if got, _, ok := section.Assemble(map[string]string{section.Sentences[0].Key: "Slope slipping in section [1]"}); !ok || got != "Slope slipping in section 1.2.10" {
		t.Errorf("a section shown %q %v", got, ok)
	}
	if got, ok := translation.TemplateOf("gesperrt, bis 16.01.26, 08:00 Uhr", "en"); !ok || got != "Closed, until 16/01/2026, 08:00" {
		t.Errorf("by the table %q %v", got, ok)
	}
}
