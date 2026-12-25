package translation_test

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// asked are the masked texts a plan asks of the machine, in order.
func asked(p translation.Plan) []string {
	var out []string
	for _, s := range p.Sentences {
		if !s.Templated {
			out = append(out, s.Masked.Text)
		}
	}
	return out
}

func lines(text string) []string { return strings.Split(text, "\n") }

// TestAPlaceIsNeverAskedOfTheMachine: a message's place is read by the
// template table and only the phrases the table does not hold are asked, so
// two motorways with the same phrase ask one sentence (#105 E1). Before,
// each place made its own.
func TestAPlaceIsNeverAskedOfTheMachine(t *testing.T) {
	for _, c := range []struct {
		name, text string
		asked      []string
	}{
		{"a stretch", "A70 Celle/Peine Richtung Unna\nzwischen Gifhorn und Soest\nHang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"another stretch", "A3 Nürnberg Richtung Passau\nzwischen Celle und Bogen\nHang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"the table's phrases are not asked, the date neither", "A3 Köln Richtung Frankfurt\nzwischen Königsforst und Lohmar\nBaustelle, Hang abgerutscht, bis 22.12.2026 16:30 Uhr",
			[]string{"Hang abgerutscht"}},
		{"both directions belong to the place", "Soest-Mitte, Quillauer Straße\nin Höhe Zobelstraße\nin beiden Richtungen Hang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"a remark is apart from its phrase", "A96 Unna Richtung Celle\nzwischen Peine und Soest-Zobrau\nGegenstände auf der Fahrbahn (eine Schaufel)",
			[]string{"(eine Schaufel)"}},
		{"a remark after a phrase the table does not hold", "A96 Unna Richtung Celle\nzwischen Peine und Soest-Zobrau\nHang abgerutscht (eine Schaufel)",
			[]string{"Hang abgerutscht", "(eine Schaufel)"}},
		{"a phrase with no word but the glossary's is not asked", "A3 Köln Richtung Frankfurt\nzwischen Königsforst und Lohmar\nNebel, Hang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"a clause that goes on stays with its phrase", "A3 Köln Richtung Frankfurt\nzwischen Königsforst und Lohmar\nbitte beachten Sie, dass der Hang abgerutscht ist, Hang abgerutscht",
			[]string{"bitte beachten Sie, dass der Hang abgerutscht ist", "Hang abgerutscht"}},
		{"the sentences after the list stay whole", "Soest-Zobrau, Quillower Straße\nzwischen Kranichweg und Zobelstraße\ngesperrt, Bauarbeiten\nAnwohner, Lieferverkehr und Rettungsdienst sind frei. Bitte langsam fahren.",
			[]string{"Anwohner, Lieferverkehr und Rettungsdienst sind frei."}},
		{"names of several words", "A3 Nürnberg Richtung Passau\nzwischen Quilla vorm Wald und Zobrau an der Donau/Wiesent\nHang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"an interchange's own name", "A3 Köln Richtung Frankfurt\nzwischen Raststätte Zobrau West und Quillfelder Kreuz\nHang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"an abbreviation inside a name", "A33 Celle Richtung Peine\nzwischen Quilla a.T.W. und Zobrau\nHang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"a comma inside the first end", "St2999 Unna\nzwischen B99, Zobrauer Straße und Hintere Gasse\nHang abgerutscht",
			[]string{"Hang abgerutscht"}},
		{"one line: a phrase of the table ends the place", "Soest, Quillwiesenstraße zwischen Zobelstraße und Marktplatz Baustelle, gesperrt, Baustellenausfahrt beachten. Bitte langsam fahren.",
			[]string{"Baustellenausfahrt beachten."}},
		{"one line of known phrases alone", "A61 Celle Richtung Unna zwischen Zobeltalbrücke und Peine Grünpflege, 1 rechter Fahrstreifen gesperrt, bis 22.12.2026 16:30 Uhr", nil},
		{"one line, one frequent phrase", "A3 zwischen Königsforst und Lohmar ungesicherte Unfallstelle", nil},
		{"a known line after the list is a phrase, the next is not", "A3 Köln Richtung Frankfurt\nzwischen Königsforst und Lohmar\ngesperrt, Hang abgerutscht\n(Streckenweise stockender Verkehr)\nBitte Geduld haben.",
			[]string{"Hang abgerutscht", "Bitte Geduld haben."}},
		{"a road's word taken for a name by the table", "A93 Zobrau Richtung Celle\nzwischen Rastplatz Quillmuß-Ost und Zobelhaupt\nFahrbahn auf 1 Fahrstreifen verengt, Baustelle", nil},
		{"names of the landscape", "B22 Celle Richtung Peine\nzwischen Weiden in der Oberpfalz und Altenstadt an der Waldnaab\nHang abgerutscht", []string{"Hang abgerutscht"}},
		{"a name before the end's connector", "A3 Nürnberg Richtung Passau\nzwischen Quilla vorm Wald und Passau-Nord\nHang abgerutscht", []string{"Hang abgerutscht"}},
		{"a name before the Rhön", "B285 Celle Richtung Zobrau\nzwischen Nordheim vor der Rhön und Quillfurt\nHang abgerutscht", []string{"Hang abgerutscht"}},
		{"a signed detour keeps its number", "A448 Peine-West Richtung Unna\nin Höhe Kreuz Peine\ngesperrt, Umfahrung mit U88 frei",
			[]string{"Umfahrung mit [1] frei"}},
	} {
		p := translation.MessagePlanOf(lines(c.text), "en", nil)
		if got := asked(p); !slices.Equal(got, c.asked) {
			t.Errorf("%s: asked %q, want %q", c.name, got, c.asked)
		}
	}
}

// TestAMessageWithNoCertainPlaceIsPlannedInItsTexts: where the lines and the
// table do not say where the place ends, nothing is guessed: each of the
// publisher's texts is planned by itself, never two in one sentence, and a
// word of the publisher's for what happens is never taken for a name, which
// would leave it German. What says which carriageway stays with what happens
// on it, and every place is a placeholder.
func TestAMessageWithNoCertainPlaceIsPlannedInItsTexts(t *testing.T) {
	for _, c := range []struct {
		text  string
		asked []string
	}{
		{"Deckenerneuerung\nFahrtrichtung Nord halbseitig frei", []string{"Fahrtrichtung Nord halbseitig frei"}},
		{"Pflanzungen\nzwischen Bernau und Eberswalde halbseitige Verkehrsführung", []string{"Pflanzungen zwischen [1] und [2] halbseitige Verkehrsführung"}},
		{"Tiere auf der Fahrbahn, bitte langsam fahren", []string{"Tiere auf der Fahrbahn, bitte langsam fahren"}},
		{"A3 Köln Richtung Frankfurt\nzwischen Siegburg und Lohmar", nil},
		{"A3 Köln Richtung Frankfurt\nHang abgerutscht\nbitte langsam fahren", []string{"Hang abgerutscht bitte langsam fahren"}},
		{"stadtauswärts halbseitig\nzwischen Siegburg und Lohmar\nHang abgerutscht", []string{"stadtauswärts halbseitig zwischen [1] und [2]", "Hang abgerutscht"}},
		{"stadtauswärts frei\nzwischen Siegburg und Lohmar\nnur nachts befahrbar", []string{"stadtauswärts frei zwischen [1] und [2]", "nur nachts befahrbar"}},
		{"stadtauswärts frei\nzwischen Siegburg und Lohmar auf der Gegenfahrbahn\nnur nachts befahrbar", []string{"stadtauswärts frei zwischen [1] und [2] auf der Gegenfahrbahn nur nachts befahrbar"}},
		{"Bauphase von\n12.10.2026 an frei", []string{"Bauphase von [1] an frei"}},
		{"A3 zwischen Siegburg und Lohmar Hang abgerutscht", []string{"[1] zwischen [2] und [3] Hang abgerutscht"}},
		{"Hang abgerutscht, bis 12.02.2027 Einrichtung Lagerfläche", []string{"Hang abgerutscht, bis [1]", "Einrichtung Lagerfläche"}},
		{"Hang abgerutscht, von 12.02.2027 08:00 Uhr bis 13.02.2027 16:30 Uhr Bauzaun steht. Bitte warten.", []string{"Hang abgerutscht, von [1] bis [2]", "Bauzaun steht.", "Bitte warten."}},
		{"Bauzaun zw. Aachen und Düren, Inst. Rheinbr. Süd. Bitte warten.", []string{"Bauzaun zw. [1] und [2], Inst. Rheinbr. Süd.", "Bitte warten."}},
		{"B9 Köln Richtung Bad Stein, Umfahrung ist frei", []string{"Umfahrung ist frei"}},
		{"A3 Köln Richtung Innenstadt gesperrt, die Umfahrung ist frei", []string{"[1] [2] Richtung Innenstadt gesperrt, die Umfahrung ist frei"}},
		{"Soest, Obergasse zwischen Quillheimer Straße und Pfarrgasse Böschungsarbeiten, gesperrt, Umfahrung ist frei",
			[]string{"Böschungsarbeiten", "Umfahrung ist frei"}},
		{"Halbseitige Sperrung, Umfahrung ist frei", nil},
		{"Beschränkungen, von 12.02.2027 08:00 Uhr bis 13.02.2027 16:30 Uhr", nil},
		{"Hangpflege, von 12.02.2027 08:00 Uhr bis 13.02.2027 16:30 Uhr", []string{"Hangpflege, von [1] bis [2]"}},
		{"Bauzaun zwischen Montag und Freitag", []string{"Bauzaun zwischen Montag und Freitag"}},
		{"B8 zwischen Ostern und Pfingsten gesperrt", []string{"[1] zwischen Ostern und Pfingsten gesperrt"}},
		{"B8 Lohmar\nzwischen Tor 3 und Tor 5\nHang abgerutscht", []string{"[1] [2] zwischen Tor [3] und Tor [4]", "Hang abgerutscht"}},
		{"Stein, gesperrt", nil},
		{"Hang abgerutscht\n3 Bäume im Weg", []string{"Hang abgerutscht", "[1] Bäume im Weg"}},
		{"Pflanzungen frei\nzwischen Siegburg und Lohmar\nin Höhe Melle", []string{"Pflanzungen frei zwischen [1] und [2] in Höhe [3]"}},
		{"stadtauswärts frei\nzwischen Siegburg und Lohmar\n\nnur nachts befahrbar", []string{"stadtauswärts frei zwischen [1] und [2]", "nur nachts befahrbar"}},
		{"Straße des 17. Juni bleibt frei. Bitte warten.", []string{"Straße des [1]. Juni bleibt frei.", "Bitte warten."}},
		{"A3 zwischen Siegburg und Lohmar Hangpflege, gesperrt", []string{"Hangpflege"}},
		{"K68 zwischen Abzweig nach Lohmar und Siegburg", nil},
		{"K68 zwischen Kreisverkehr Zum kühlen Grund und Siegburg Hangpflege", []string{"[1] zwischen Kreisverkehr Zum kühlen Grund und [2] Hangpflege"}},
		{"A3 Köln Richtung Frankfurt\n\nzwischen Siegburg und Überleitung B8, Siedlung", nil},
		{"A8 München Richtung Stuttgart\nKreuz Ulm Überleitung zur A7 Richtung Unna\nHang abgerutscht", []string{"Kreuz [1] Überleitung zur [2] Richtung [3]", "Hang abgerutscht"}},
		{"", nil},
	} {
		got := asked(translation.MessagePlanOf(lines(c.text), "en", nil))
		if c.text == "Halbseitige Sperrung, Umfahrung ist frei" {
			c.asked = asked(translation.TextPlanOf(c.text, "en", nil))
		}
		if !slices.Equal(got, c.asked) {
			t.Errorf("%q: %q, want %q", c.text, got, c.asked)
		}
	}
	if p := translation.MessagePlanOf(lines("A3 Köln Richtung Frankfurt\nzwischen A und B\nHang abgerutscht"), "xx", nil); len(p.Sentences) != 1 || p.Sentences[0].Templated {
		t.Errorf("a language no pack serves: %+v", p)
	}
}

// TestNamesOfTheRowNeverBreakAReading: the row's names may hold more than a
// name ("B999 in beiden Richtungen", "Überleitung B37"). What the table reads as
// written is not read again with them; what goes back to the machine for a
// road's word in it goes with a text and a key of its own.
func TestNamesOfTheRowNeverBreakAReading(t *testing.T) {
	names := translation.NameSet{"Kreis Unna": true, "Straße": true, "Zobelsiel": true, "B999 in beiden Richtungen": true, "B44 Eltville am Rhein": true, "Quillstraße": true, "Überleitung B37": true, "A650": true}
	p := translation.MessagePlanOf(lines("Kreis Unna\nStraße zwischen Zobelsiel und B999\nin beiden Richtungen gesperrt, Baustelle, bis voraussichtlich 15.03.2028\nHang rutscht"), "en", names)
	if got, want := p.Sentences[1].Template, "Straße between Zobelsiel and B999: closed in both directions, roadworks, probably until 15/03/2028"; got != want {
		t.Errorf("read %q, want %q", got, want)
	}
	p = translation.MessagePlanOf(lines("B44 Eltville am Rhein zwischen Quillstraße und Überleitung B37, A650, Eltville Wartungsarbeiten, bis 31.12.2028 23:30 Uhr Hang rutscht"), "en", names)
	if got, want := asked(p), []string{"[1] zwischen [2] und [3], [4], [5]", "Hang rutscht"}; !slices.Equal(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}
	for _, s := range p.Sentences {
		if !s.Templated && s.Key != translation.Key(s.Masked.Text) {
			t.Errorf("%q has the key %q", s.De, s.Key)
		}
	}
}

// TestASentenceGoesOnBehindALineBreak: a line that ends with a word that asks
// for another is never cut from the next, whatever that begins with; a
// finished one is.
func TestASentenceGoesOnBehindALineBreak(t *testing.T) {
	for _, end := range []string{"Zufahrt frei wegen", "Zufahrt ohne", "Zufahrt gegen", "Hier ist kein", "Hier ist keine", "Zufahrt nicht", "Zufahrt ist", "Die Rampen sind",
		"Zufahrt wird", "Die Rampen werden", "Bauzaun mit einer halbseitigen", "Bauzaun auf der gesamten nördlichen", "Bauzaun für den", "Zufahrt zur", "Bauzaun sowie", "Zufahrt über B8 -"} {
		if got := asked(translation.MessagePlanOf([]string{end, "", "Umfahrung frei"}, "en", nil)); len(got) != 1 || !strings.HasSuffix(got[0], " Umfahrung frei") {
			t.Errorf("%q is cut: %q", end, got)
		}
	}
	for _, end := range []string{"Zufahrt frei", "Zufahrt Nord", "Bauzaun steht", "Zufahrt von Westen"} {
		if got := asked(translation.MessagePlanOf([]string{end, "Umfahrung frei"}, "en", nil)); !slices.Equal(got, []string{end, "Umfahrung frei"}) {
			t.Errorf("%q is not cut: %q", end, got)
		}
	}
}

// TestAFrequentPhraseAloneIsReadByItsWords: a sentence that is nothing but
// frequent phrases is never asked, wherever it stands and with its stop; one
// with another clause is, and so is one in a language the phrase leaves out: it is
// never shown as nothing.
func TestAFrequentPhraseAloneIsReadByItsWords(t *testing.T) {
	for _, c := range []struct{ text, lang, shown string }{
		{"Gültig an Freitagen, Samstagen, Sonntagen und Feiertagen.", "en", "Applies on Fridays, Saturdays, Sundays and public holidays."},
		{"Beschränkungen, von 16.01.26 08:00 Uhr bis 17.01.2026", "en", "Restrictions, from 16/01/2026, 08:00 to 17/01/2026"},
		{"Hang rutscht.\nFahrbahn auf 2 Fahrstreifen verengt", "en", ""},
		{"Bauphase 3", "ru", "Этап строительства 3"},
		{"Anlieger frei", "lt", ""},
		{"Beschränkungen, Hang rutscht", "en", ""},
	} {
		p := translation.MessagePlanOf(lines(c.text), c.lang, nil)
		got, missing, ok := p.Assemble(nil)
		if ok != (c.shown != "") || got != c.shown || ok != (len(missing) == 0) {
			t.Errorf("%q in %s: %q %v, missing %+v, want %q", c.text, c.lang, got, ok, missing, c.shown)
		}
	}
}

// TestAPlaceWithANameTheTableCannotReadIsReadOnceMore: a name the table takes
// for words ("Zur alten Mühle") is known from the row, so the place is
// read with it standing for itself: a place alone is never asked, and what
// happens behind it is asked by itself. A word that may belong to the name,
// or goes on, is never cut off.
func TestAPlaceWithANameTheTableCannotReadIsReadOnceMore(t *testing.T) {
	var roads string
	for n := 1; n <= 30; n++ {
		roads += ", K" + strconv.Itoa(n)
	}
	names := translation.NameSet{"Zur alten Mühle": true, "Zum kühlen Grund": true}
	for _, c := range []struct {
		text  string
		asked []string
		shown string
	}{
		{"B8 zwischen Zum kühlen Grund und Zur alten Mühle", nil, "B8 between Zum kühlen Grund and Zur alten Mühle"},
		{"B8 zwischen Zum kühlen Grund und Zur alten Mühle.", nil, "B8 between Zum kühlen Grund and Zur alten Mühle."},
		{"B8 zwischen Zum kühlen Grund und Zur alten Mühle gesperrt", nil, "B8 between Zum kühlen Grund and Zur alten Mühle: closed"},
		{"B8 zwischen Zum kühlen Grund und Zur alten Mühle Hangpflege, gesperrt", []string{"Hangpflege"}, "B8 between Zum kühlen Grund and Zur alten Mühle: Hangpflege, closed"},
		{"B8 zwischen Zum kühlen Grund und Zur alten Mühle, gesperrt, Hang rutscht", []string{"Hang rutscht"}, "B8 between Zum kühlen Grund and Zur alten Mühle: closed, Hang rutscht"},
		{"B8 zwischen Zum kühlen Grund und Zur alten Mühle Süd ist frei", []string{"[1] zwischen [2] und [3] Süd ist frei"}, ""},
		{"B8 zwischen Zum kühlen Grund und Zur alten Mühle/Nord ist frei", []string{"[1] zwischen [2] und [3]/Nord ist frei"}, ""},
		{"B8 zwischen Abzweig nach Lohmar und Zum kühlen Grund Hangpflege, Hang rutscht", []string{"Hangpflege", "Hang rutscht"}, "B8 between turn-off to Lohmar and Zum kühlen Grund: Hangpflege, Hang rutscht"},
		{"B8 zwischen Zum kühlen Grund und Zur alten Mühle, bis 16.01.2026", nil, "B8 between Zum kühlen Grund and Zur alten Mühle: until 16/01/2026"},
		{"B8 zwischen Zum kühlen Grund und Zur alten Mühle, der Verkehr wird abgeleitet, Hang rutscht", []string{"Hang rutscht"}, "B8 between Zum kühlen Grund and Zur alten Mühle: traffic is being diverted, Hang rutscht"},
		{"B8 zwischen Zum kühlen Grund und Zur alten Mühle" + roads + " gesperrt, Hang rutscht", []string{"Hang rutscht"}, "B8 between Zum kühlen Grund and Zur alten Mühle" + roads + ": closed, Hang rutscht"},
		{"B8 zwischen Zum kühlen Grund und Zur alten Mühle/Hangpflege", []string{"[1] zwischen [2] und [3]/Hangpflege"}, ""},
		{"B8 zwischen Altort Zum kühlen Grund und Zur alten Mühle Hangpflege", []string{"[1] zwischen Altort [2] und [3] Hangpflege"}, ""},
		{"Gegenrichtung zwischen Zum kühlen Grund und Zur alten Mühle gesperrt", []string{"Gegenrichtung zwischen [1] und [2] gesperrt"}, ""},
		{"Am Zum kühlen Grund ist frei", []string{"Am [1] ist frei"}, ""},
	} {
		p := translation.MessagePlanOf(lines(c.text), "en", names)
		if got := asked(p); !slices.Equal(got, c.asked) {
			t.Errorf("%q: asked %q, want %q", c.text, got, c.asked)
			continue
		}
		rows := map[string]string{}
		for _, s := range p.Sentences {
			if !s.Templated {
				rows[s.Key] = s.Masked.Text
			}
		}
		if got, _, ok := p.Assemble(rows); c.shown != "" && (!ok || got != c.shown) {
			t.Errorf("%q: shown %q %v, want %q", c.text, got, ok, c.shown)
		}
	}
}

// TestAMessageIsPutTogetherInItsOwnOrder: the place, a colon, the phrases
// with commas (the full stop the machine ends one with left out), a remark
// and the sentences after a space; every name, road
// and value the publisher wrote is there word for word, in every language;
// and one phrase missing leaves the message pending with that phrase alone.
func TestAMessageIsPutTogetherInItsOwnOrder(t *testing.T) {
	text := "A3 Nürnberg Richtung Passau\nzwischen Celle und Bogen\nHang abgerutscht (eine Schaufel), 1 km Stau, bis 22.12.2026 16:30 Uhr\nUmfahrung über die B8 bei Aach."
	p := translation.MessagePlanOf(lines(text), "en", nil)
	cached := map[string]string{
		translation.Key("Hang abgerutscht"):                "slope slipped.",
		translation.Key("(eine Schaufel)"):                 "(a shovel)",
		translation.Key("Umfahrung über die [1] bei [2]."): "Bypass via the [1] near [2].",
	}
	got, missing, ok := p.Assemble(cached)
	want := "A3 Nürnberg towards Passau between Celle and Bogen: slope slipped (a shovel), traffic jam: 1 km, until 22/12/2026, 16:30 Bypass via the B8 near Aach."
	if !ok || got != want || len(missing) != 0 {
		t.Errorf("%q %v %v, want %q", got, missing, ok, want)
	}
	delete(cached, translation.Key("(eine Schaufel)"))
	if got, missing, ok := p.Assemble(cached); ok || got != "" || len(missing) != 1 || missing[0].Masked.Text != "(eine Schaufel)" {
		t.Errorf("one missing: %q %+v %v", got, missing, ok)
	}
	for lang := range translation.Routes {
		p := translation.MessagePlanOf(lines(text), lang, nil)
		got, _, ok := p.Assemble(asAsked(p))
		if !ok {
			t.Errorf("%s: not assembled", lang)
		}
		for _, name := range []string{"A3 Nürnberg", "Passau", "Celle", "Bogen", "16:30", "B8"} {
			if !strings.Contains(got, name) {
				t.Errorf("%s: %q lost %q", lang, got, name)
			}
		}
	}
}

// asAsked are a plan's sentences for the machine, each its own translation.
func asAsked(p translation.Plan) map[string]string {
	rows := map[string]string{}
	for _, s := range p.Sentences {
		if !s.Templated {
			rows[s.Key] = s.Masked.Text
		}
	}
	return rows
}

// TestTheRowsNamesAreStillMasked: a name the row carries stays a name in a
// phrase and in the sentences after the list.
func TestTheRowsNamesAreStillMasked(t *testing.T) {
	names := translation.NameSet{"Am Stau": true}
	p := translation.MessagePlanOf(lines("Kleve\nin Höhe Markt\nZufahrt Am Stau frei\nBitte Am Stau langsam fahren."), "en", names)
	if got := asked(p); !slices.Equal(got, []string{"Zufahrt [1] frei", "Bitte [1] langsam fahren."}) {
		t.Errorf("asked %q", got)
	}
	if len(names) != 1 {
		t.Errorf("the row's names were changed: %v", names)
	}
}

// TestALongLineIsPlannedInTime: a line of hundreds of words is no place and
// is found to be none in work that grows with its length (#105: a scan that
// joins the rest anew at every word is quadratic). The work is the bytes it
// allocates, which no load on the machine changes, against those of the same
// text planned as one: 1.2 to 1.45 times as many (the race detector drops
// pooled buffers at random), and 1.9 to 3.5 times with a
// scan that reads the rest as phrases at every word.
func TestALongLineIsPlannedInTime(t *testing.T) {
	const words, most = 300, 1.6
	text := "A3 " + strings.Repeat("Wort ", words) + ", gesperrt, frei"
	allocated := func(plan func() translation.Plan) float64 {
		var before, after runtime.MemStats
		plan() // what is built once is built here
		runtime.ReadMemStats(&before)
		p := plan()
		runtime.ReadMemStats(&after)
		if len(p.Sentences) != 1 {
			t.Errorf("%d sentences", len(p.Sentences))
		}
		return float64(after.TotalAlloc - before.TotalAlloc)
	}
	message := allocated(func() translation.Plan { return translation.MessagePlanOf([]string{text}, "en", nil) })
	whole := allocated(func() translation.Plan { return translation.TextPlanOf(text, "en", nil) })
	t.Logf("%d words: %.0f bytes as a message, %.0f as one text: %.2f times", words, message, whole, message/whole)
	if message > most*whole {
		t.Errorf("a line of %d words allocates %.2f times what it does as one text, more than %.1f: the scan is quadratic", words, message/whole, most)
	}
}

// TestARoadsWordIsNoName: "zwischen Königsforst und Lohmar auf der
// Gegenfahrbahn" says on which carriageway, it is no town: such a line is no
// place, and the message is no answer of the table with a German road word
// in it. Real names with the same small words stay names.
func TestARoadsWordIsNoName(t *testing.T) {
	for _, where := range []string{"auf der Gegenfahrbahn", "auf der Fahrbahn", "auf der Überholspur", "auf der Abbiegespur", "in der Baustelle", "in der Ausfahrt",
		"in der Einfahrt", "auf der Auffahrt", "in der Zufahrt", "auf der Rampe", "an der Rampe", "an der Baustelle", "an der Anschlussstelle", "an der Unfallstelle",
		"an der Engstelle", "an der Überfahrt", "an der Kreuzung", "an der Ampel", "an der Brücke", "an der Einmündung", "vor der Kreuzung", "auf dem Standstreifen", "auf den Fahrstreifen", "an den Fahrbahnen", "in der Überleitung",
		"unter der Brücke", "beim Tunnel"} {
		lines := []string{"A3 Köln Richtung Frankfurt", "zwischen Königsforst und Lohmar " + where, "gesperrt"}
		for _, l := range [][]string{lines, {strings.Join(lines, " ")}} {
			for _, s := range translation.MessagePlanOf(l, "en", nil).Sentences {
				if s.Templated {
					t.Errorf("%q: answered by the table as %q", l, s.Template)
				}
			}
		}
	}
	for _, name := range []string{"Wörth an der Donau", "Rothenburg ob der Tauber", "Neumarkt in der Oberpfalz", "Ostheim vor der Rhön", "Homburg vor der Höhe", "Neunburg vorm Wald", "Neustadt an der Weinstraße"} {
		p := translation.MessagePlanOf([]string{"A3 Köln Richtung Frankfurt", "zwischen Königsforst und " + name, "gesperrt"}, "en", nil)
		if got, _, ok := p.Assemble(nil); !ok || got != "A3 Köln towards Frankfurt between Königsforst and "+name+": closed" {
			t.Errorf("%s: %q %v", name, got, ok)
		}
	}
}

// TestAClosureBeforeThePlaceIsWords: the closure a publisher writes before
// the street is translated, never a part of the street's name.
func TestAClosureBeforeThePlaceIsWords(t *testing.T) {
	for de, want := range map[string]string{
		"Straßensperrung Zobelhauser Straße Baustelle":                "road closed: Zobelhauser Straße: roadworks",
		"Teilsperrung Zobelhauser Straße Baustelle":                   "partially closed: Zobelhauser Straße: roadworks",
		"Brückensperrung Zobelhauser Straße Baustelle. Bitte Geduld.": "",
		"Straßensperrung Baustelle":                                   "road closed: Roadworks",
	} {
		p := translation.MessagePlanOf([]string{de}, "en", nil)
		got, _, ok := p.Assemble(nil)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v, want %q", de, got, ok, want)
		}
		if p.Sentences[0].Template == de || !p.Sentences[0].Templated {
			t.Errorf("%q: %+v", de, p.Sentences[0])
		}
	}
}

// TestTheOppositeDirectionIsNeverLeftGerman: a closure in the opposite
// direction or on the opposite carriageway is no answer of the table with
// the German word in it, on lines, on one line, alone or in a later
// sentence; the machine gets the word. The table's own phrase for traffic
// led onto that carriageway stays its phrase.
func TestTheOppositeDirectionIsNeverLeftGerman(t *testing.T) {
	const where = "A3 Köln Richtung Frankfurt"
	for _, l := range [][]string{
		{where, "zwischen Königsforst und Lohmar in Gegenrichtung", "gesperrt, Hang abgerutscht"},
		{where, "zwischen Königsforst und Lohmar in Gegenrichtung", "gesperrt"},
		{where, "zwischen Königsforst und Lohmar", "in Gegenrichtung gesperrt"},
		{where, "zwischen Königsforst und Lohmar", "Gegenfahrbahn gesperrt"},
		{where + " zwischen Königsforst und Lohmar in Gegenrichtung gesperrt"},
		{where + " zwischen Königsforst und Lohmar auf Gegenfahrbahn gesperrt"},
		{where + " auf Gegenfahrbahn gesperrt"},
		{where + " Gegenrichtung gesperrt"},
		{"in Gegenrichtung gesperrt"},
		{"In Gegenrichtung gesperrt"},
		{"auf Gegenfahrbahn gesperrt"},
		{"Gegenrichtung gesperrt"},
		{"Gegenfahrbahn gesperrt"},
		{"Baustelle. Gegenrichtung gesperrt."},
	} {
		for _, lang := range []string{"en", "ru"} {
			for name, p := range map[string]translation.Plan{"message": translation.MessagePlanOf(l, lang, nil), "text": translation.TextPlanOf(strings.Join(l, " "), lang, nil)} {
				asksOpposite(t, fmt.Sprintf("%s %s %q", name, lang, l), p)
			}
		}
	}
	p := translation.MessagePlanOf([]string{"Verkehr wird über die Gegenfahrbahn geleitet"}, "en", nil)
	if got, _, ok := p.Assemble(nil); !ok || got != "Traffic is routed onto the opposite carriageway" {
		t.Errorf("%q %v", got, ok)
	}
}

// asksOpposite holds a plan to asking the machine for the opposite direction.
func asksOpposite(t *testing.T, what string, p translation.Plan) {
	t.Helper()
	asked := false
	for _, s := range p.Sentences {
		if s.Templated && strings.Contains(strings.ToLower(s.Template), "gegen") {
			t.Errorf("%s: answered by the table as %q", what, s.Template)
		}
		asked = asked || !s.Templated && strings.Contains(strings.ToLower(s.Masked.Text), "gegen")
	}
	if _, _, done := p.Assemble(nil); done || !asked {
		t.Errorf("%s: done %v, the word asked %v", what, done, asked)
	}
}

// TestAJoiningWordIsNoPartOfAName: a row's place is written with the word that
// joins two of them ("Celle Richtung Unna"). Taken for one name it was
// shown in German in the middle of a translated line; the names are masked,
// and the word is the table's or the machine's.
func TestAJoiningWordIsNoPartOfAName(t *testing.T) {
	names := translation.NamesOf(translation.Row{Section: "A1 Celle Richtung Unna zwischen Raststätte Zobrau Ost und Rastplatz Quillfelder Höhe"})
	for lang, want := range map[string]string{
		"en": "A1 Celle towards Unna between Raststätte Zobrau Ost and Rastplatz Quillfelder Höhe: roadworks, until 28/02/2027, 07:00",
		"ru": "A1 Celle в направлении Unna между Raststätte Zobrau Ost и Rastplatz Quillfelder Höhe: дорожные работы, до 28.02.2027, 07:00",
	} {
		p := translation.MessagePlanOf([]string{"A1 Celle Richtung Unna zwischen Raststätte Zobrau Ost und Rastplatz Quillfelder Höhe Baustelle, bis 28.02.2027 07:00 Uhr"}, lang, names)
		if got, _, whole := p.Assemble(nil); !whole || got != want {
			t.Errorf("%s: %q, asked %q, want %q", lang, got, asked(p), want)
		}
	}
	for name, want := range map[string]string{
		"Quillfeld Richtung Zobrau":      "[1] Richtung [2]",
		"Quillfeld in Richtung Zobrau":   "[1] in Richtung [2]",
		"Richtung Zobrau":                "Richtung [1]",
		"Quillfeld zwischen Zobrau":      "[1] zwischen [2]",
		"Quillfeld Höhe Zobrau":          "[1] Höhe [2]",
		"Quillfeld in Höhe Zobrau":       "[1] in Höhe [2]",
		"Quillfeld bei Zobrau":           "[1] bei [2]",
		"Quillfeld nach Zobrau":          "[1] nach [2]",
		"Rastplatz Quillfelder Höhe":     "[1]",
		"Rastplatz Quillfelder Höhe Ost": "[1]",
		"Quillfeld am Bach":              "[1]",
		"Quillfeld Höhenweg":             "[1]",
		"Quillfeld Höhe Ostheim":         "[1] Höhe [2]",
	} {
		if m := translation.MaskPlaces(name, translation.NameSet{name: true}); m.Text != want {
			t.Errorf("%q: %q, want %q", name, m.Text, want)
		}
	}
	// a joining word in a town's official name is part of it, whatever part of
	// the name the row holds; between two other places it is not
	for text, want := range map[string]string{
		"Bauzaun in Bernau bei Berlin":                            "Bauzaun in [1]",
		"Bernau bei Berlin Richtung Zobrau":                       "[1] Richtung [2]",
		"Bernau bei Berliner Ring":                                "[1] bei [2]",
		"Bauzaun in Ilbesheim bei Landau in der Pfalz bis Montag": "Bauzaun in [1] bis Montag",
		"Bauzaun in Seelbach bei Hamm (Sieg) bis Montag":          "Bauzaun in [1] bis Montag",
		"Bernau bei Zobrau":                                       "[1] bei [2]",
	} {
		for _, row := range []string{"Bernau", "Bernau bei Berlin", "Bernau bei Berlin Richtung Zobrau"} {
			if m := translation.MaskPlaces(text, translation.NameSet{row: true, "Zobrau": true, "Berliner Ring": true}); m.Text != want {
				t.Errorf("%q beside %q: %q, want %q", text, row, m.Text, want)
			}
		}
	}
}
