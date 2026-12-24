package translation_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// The names a service alert gives after the words of a journey are places,
// whatever they mean as words; a time, a cause or a means of travel is none.
func TestTheStopsOfAnAlertAreNames(t *testing.T) {
	for text, want := range map[string][]string{
		"15:36 - Linie 1 - Fahrt entfällt von Zoo bis Platz der Jugend":                                   {"Platz der Jugend", "Zoo"},
		"Linie 1 Richtung Quillblick verspätet sich ab Hafenallee um ca. 10 Minuten.":                     {"Hafenallee", "Quillblick"},
		"RB99: Fahrtausfall zwischen Soest-Zobrau und Unna wegen einer Störung und Bauarbeiten":           {"Soest-Zobrau", "Unna"},
		"Linie 99 Richtung S Zobel Klein (Zentrum)":                                                       {"S Zobel Klein"},
		"bis auf Weiteres können die Halte Markt, Hafen und Zobelmünde nicht bedient werden.":             {"Hafen", "Markt", "Zobelmünde"},
		"Haltausfall (H) Zobhusen, Quillkamp":                                                             {"Quillkamp", "Zobhusen"},
		"Umleitung in Zobwarden vom 5. bis 9. Januar":                                                     {"Zobwarden"},
		"Ausfall von Haltestellen, bis Samstag, von Bus und Bahn, nach Unfall, in Kürze, ab Mitte Januar": nil,
		"Haltestellen Marktplatz, Rathaus und Kirche entfallen":                                           {"Kirche", "Marktplatz", "Rathaus"},
		"Haltestelle Rathaus und Kirche entfällt":                                                         {"Kirche", "Rathaus"},
		"Haltestelle Rathaus und Busse":                                                                   {"Rathaus"},
		"Der Halt \"Alte Mühle\" und „Neue Welt“ entfallen, \"Vollsperrung\"":                             {"Alte Mühle", "Neue Welt"},
		"Bahnhof Gesperrt, in Gefahr, Haltestelle Straßensperrung":                                        nil,
		"Haltestelle Zobelplatz Aufzug defekt":                                                            {"Zobelplatz"},
		"ab Hamburg Grund Personenschaden":                                                                {"Hamburg"},
		"kein WC":                                                                                         nil, "Richtung": nil, "": nil,
	} {
		if got := slices.Sorted(maps.Keys(translation.StopNames(text))); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// The names of a text of no journey are streets, squares and towns, by their
// shape, their place and the words for where; what happens there is none.
func TestTheStreetsOfATextAreNames(t *testing.T) {
	for text, want := range map[string][]string{
		"Leck, Zobelstraße 3, Gehwegsperrung":                                    {"Leck"},
		"Einengung, Gehweg, Fahrbahn":                                            nil,
		"Berliner Straße / Alter Markt, Sperrung":                                {"Alter Markt", "Berliner Straße"},
		"Am Dornbusch, Kanalbau":                                                 {"Am Dornbusch"},
		"Am Zobel 1-2":                                                           {"Am Zobel"},
		"Im Herbst 2026, Am Sonntag, Zur Sperrung":                               nil,
		"Quillenweg zw. Quiller Tor u. Rondell":                                  {"Quiller Tor", "Rondell"},
		"Wegfall von Parkplätzen, Fahrtrichtung Süden, Höhe Hausnummer 3":        nil,
		"Arbeiten zwischen Schule und Kirche, Richtung Klinikum":                 nil,
		"Verkehr zwischen Gehweg und Fahrbahn, Umleitung \"Neue Welt\" beachten": {"Neue Welt"},
	} {
		if got := slices.Sorted(maps.Keys(translation.StreetNames(text))); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	p := translation.StreetPlanOf([]string{"Gehweg gesperrt", "Quillenweg zw. Quiller Tor u. Rondell frei. Ampel in Betrieb"}, "en", nil)
	if got := asked(p); !slices.Equal(got, []string{"Gehweg gesperrt", "[1] zw. [2] u. [3] frei.", "Ampel in Betrieb"}) {
		t.Errorf("%q", got)
	}
}

// Alerts of many stops and lines are one sentence of the cache, the road's
// table reads none of them, and a date or an abbreviation cuts none.
func TestAnAlertIsPlannedAsNoRoadMessage(t *testing.T) {
	one := asked(translation.PlainPlanOf("15:36 - Linie 1 - Fahrt entfällt von Zoo bis Quillblick", "en", nil))
	two := asked(translation.PlainPlanOf("07:03 - Linie 31 - Fahrt entfällt von Zobel Klein bis Platz der Jugend", "en", nil))
	if !slices.Equal(one, []string{"[1] - Linie [2] - Fahrt entfällt von [3] bis [4]"}) || !slices.Equal(one, two) {
		t.Errorf("%q %q", one, two)
	}
	for text, want := range map[string][]string{
		"Unregelmässiger Betrieb zwischen Zoo und Hafen":    {"Unregelmässiger Betrieb zwischen [1] und [2]"},
		"Pendelbus zwischen Zoo und Unfallstelle":           {"Pendelbus zwischen [1] und Unfallstelle"},
		"Am 24. und 31. Dezember fährt kein Bus.":           {"Am [1]. und [2]. Dezember fährt kein Bus."},
		"Fussballspiel im St. Zobel-Park. Linie verlängert": {"Fussballspiel im St. [1].", "Linie verlängert"},
		"Fahrt endet vor Gesmold, Schule offen":             {"Fahrt endet vor Gesmold, Schule offen"},
		"Fahrt endet vor Aachen, Schule offen":              {"Fahrt endet vor [1], Schule offen"},
		"Stau":                                              nil,
	} {
		if got := asked(translation.PlainPlanOf(text, "en", nil)); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	closed := translation.PlainPlanOf("Zoo: Vollsperrung", "en", translation.NameSet{"Vollsperrung": true, "Zoo": true})
	if text, _, done := closed.Assemble(nil); !done || text != "Zoo: fully closed" {
		t.Errorf("a closure among the row's names: %q %t", text, done)
	}
	p := translation.PlainPlanOf("Halt an der Hochbrücke entfällt", "en", translation.NameSet{"Hochbrücke": true})
	if got := asked(p); !slices.Equal(got, []string{"Halt an der [1] entfällt"}) {
		t.Errorf("the row's own name: %q", got)
	}
}
