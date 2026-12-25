package translation

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func bookFile(t *testing.T) phrasesFile {
	t.Helper()
	var f phrasesFile
	if err := json.Unmarshal(phrasesJSON, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// leftOut are the languages whose words for a phrase nobody could vouch for:
// the machine translates it there.
var leftOut = map[string][]string{
	"shoulderBlocked": {"hu"}, "rightBlocked": {"hu"}, "leftBlocked": {"hu"}, "middleBlocked": {"hu"}, "laneBlocked": {"hu"},
	"lanesBlocked": {"hu"}, "carriagewayBlocked": {"hu"}, "junctionBlocked": {"hu", "lt"},
	"accidentDamage": {"ru", "uk"}, "trafficDiverted": {"tr"}, "roadCleared": {"el", "hu", "lt", "pl"},
	"residentsOnly": {"lt", "tr"}, "junctionRebuild": {"lt"},
}

// TestTheFrequentPhrasesAreInEveryLanguage: each phrase, thing and lane has
// its words in every language the API translates into; a language left out
// must be named here, so none is by oversight.
func TestTheFrequentPhrasesAreInEveryLanguage(t *testing.T) {
	f := bookFile(t)
	if len(f.Phrases) < 45 || len(f.Things) < 40 || len(f.Lanes) < 8 {
		t.Fatalf("%d phrases, %d things, %d lanes", len(f.Phrases), len(f.Things), len(f.Lanes))
	}
	for _, e := range slices.Concat(f.Lanes, f.Things, f.Phrases) {
		if len(e.Of) > 0 {
			madeOfPhrases(t, e)
			continue
		}
		if gaps := without(e.Key); !slices.Equal(gaps, leftOut[e.Key]) {
			t.Errorf("%s: no words in %v, named here %v", e.Key, gaps, leftOut[e.Key])
		}
		for lang := range e.Text {
			if _, ok := Routes[lang]; !ok {
				t.Errorf("%s: %s is no language of the API", e.Key, lang)
			}
		}
	}
}

// madeOfPhrases holds an entry to parts that there are.
func madeOfPhrases(t *testing.T, e phraseEntry) {
	t.Helper()
	for _, k := range e.Of {
		if thePhrases.words["en"][k] == "" {
			t.Errorf("%s is made of %s, which there is not", e.Key, k)
		}
	}
}

// without are the languages that have no words for key.
func without(key string) []string {
	var gaps []string
	for _, lang := range slices.Sorted(maps.Keys(Routes)) {
		if thePhrases.words[lang][key] == "" {
			gaps = append(gaps, lang)
		}
	}
	return gaps
}

// letters is the script a language writes in, beside the names it keeps.
var letters = map[string]*regexp.Regexp{
	"bg": regexp.MustCompile(`\p{Latin}`), "ru": regexp.MustCompile(`\p{Latin}`), "uk": regexp.MustCompile(`\p{Latin}`),
	"sr": regexp.MustCompile(`\p{Latin}`), "el": regexp.MustCompile(`\p{Latin}|\p{Cyrillic}`),
}

// foreign are letters a language does not write: a word in it was taken
// from the language beside it.
var foreign = map[string]string{"bg": "ыэёіїєґ", "ru": "іїєґђјљњћџ", "uk": "ыэёъђјљњћџ", "sr": "ыэёіїєґйщъьюя",
	"cs": "ľĺŕôäß", "sk": "ěřůß", "hr": "ěřůľßąęł", "pl": "ěřůčšžß", "lt": "āēīōķļņģß", "lv": "ąęėįųß", "es": "ãõçß", "pt": "ñß", "nl": "ß", "da": "ßäöü", "en": "äöüß",
	"fr": "ßäö", "it": "ßäöü", "hu": "ßä", "ro": "ßäöşţ", "tr": "ßäășț"}

// TestNoGermanIsLeftInAFrequentPhrase: no text is or holds a German word of
// the phrases, and each is written in its language's own letters, so a slip
// of a column shows.
func TestNoGermanIsLeftInAFrequentPhrase(t *testing.T) {
	f := bookFile(t)
	all := slices.Concat(f.Lanes, f.Things, f.Phrases)
	german := germanWords(all)
	// Words the language shares with German, read one by one.
	shared := map[string][]string{"nl": {"personen", "alle", "rechts"}, "da": {"alle", "hund", "situation", "person"},
		"en": {"situation", "person"}, "fr": {"situation", "palette"}, "it": {"alle"}}
	for _, e := range all {
		for lang, text := range e.Text {
			saysNoGerman(t, e.Key, lang, text, german, shared[lang])
		}
	}
}

// saysNoGerman holds a phrase's words in a language to that language's letters
// and to no German word but the shared ones.
func saysNoGerman(t *testing.T, key, lang, text string, german map[string]bool, shared []string) {
	t.Helper()
	plain := reference.ReplaceAllString(fillHoles(text), "")
	for _, w := range longWord.FindAllString(plain, -1) {
		if german[strings.ToLower(w)] && !slices.Contains(shared, strings.ToLower(w)) {
			t.Errorf("%s in %s: %q holds the German %q", key, lang, text, w)
		}
	}
	if re := letters[lang]; re != nil && re.MatchString(plain) {
		t.Errorf("%s in %s: %q in other letters", key, lang, text)
	}
	if strings.ContainsAny(strings.ToLower(plain), foreign[lang]) {
		t.Errorf("%s in %s: %q holds a letter the language does not write", key, lang, text)
	}
	if strings.TrimSpace(text) != text || strings.HasSuffix(text, ".") {
		t.Errorf("%s in %s: %q", key, lang, text)
	}
}

var longWord = regexp.MustCompile(`\p{L}{4,}`)

// germanWords are the longer words of the entries' German, in small letters.
func germanWords(entries []phraseEntry) map[string]bool {
	german := map[string]bool{}
	for _, e := range entries {
		for _, de := range e.De {
			for _, w := range longWord.FindAllString(fillHoles(de), -1) {
				german[strings.ToLower(w)] = true
			}
		}
	}
	return german
}

// numbers are the numbers of a text by value: Czech writes 5.11. for 05.11.
func numbers(s string) []int {
	var out []int
	for _, d := range regexp.MustCompile(`\d+`).FindAllString(s, -1) {
		n, _ := strconv.Atoi(d)
		out = append(out, n)
	}
	return out
}

func fillHoles(s string) string {
	return fillHole.ReplaceAllString(hole.ReplaceAllString(s, ""), "")
}

// TestAFrequentPhraseIsReadWithItsValues: a phrase and its German variants,
// a thing on a lane, how many, whether a danger, and a remark in brackets;
// the publisher's numbers, dates and road signs stand in every language.
func TestAFrequentPhraseIsReadWithItsValues(t *testing.T) {
	for _, c := range []struct{ de, lang, want string }{
		{"Anschlussstelle blockiert", "en", "junction blocked"},
		{"Anschlussstelle blockiert", "de", ""},
		{"Standstreifen blockiert", "fr", "bande d’arrêt d’urgence bloquée"},
		{"am 22.12.2026 von 08:00 Uhr bis ca. 18:00 Uhr", "en", "22/12/2026, 08:00–approx. 18:00"},
		{"Gefahr durch defekten LKW", "en", "danger: broken-down lorry"},
		{"Gefahr durch 2 defekte LKW auf dem Standstreifen", "en", "danger: 2 × broken-down lorries (hard shoulder)"},
		{"2 defekte PKW auf dem Standstreifen", "pl", "2 × uszkodzone samochody osobowe (pas awaryjny)"},
		{"Gefahr durch Reifenteile auf dem linken und dem mittleren Fahrstreifen", "en", "danger: tyre debris (left lane, middle lane)"},
		{"Gefahr durch ein totes Tier auf der Fahrbahn", "ru", "опасность: мёртвое животное (проезжая часть)"},
		{"Gefahr von stockendem Verkehr", "en", "danger: slow-moving traffic"},
		{"Unfall mit mehreren Fahrzeugen", "en", "accident involving several vehicles"},
		{"(Reifenteile)", "en", "(tyre debris)"},
		{"(eine Holzpalette)", "de", ""},
		{"mehrere Personen", "en", "people"},
		{"mehrere Reifen", "en", ""},
		{"3 km Stau auf dem rechten Fahrstreifen und dem Standstreifen", "en", "traffic jam: 3 km (right lane, hard shoulder)"},
		{"Unfall mit 3 Fahrzeugen auf dem linken Fahrstreifen", "en", "accident (3 × vehicles) (left lane)"},
		{"Hang abgerutscht auf dem linken Fahrstreifen", "en", ""},
		{"2 rechte Fahrstreifen gesperrt", "en", "right lanes closed: 2"},
		{"bis auf weiteres Richtungsfahrbahn gesperrt", "en", "carriageway closed in this direction, until further notice"},
		{"3 km stockender Verkehr im Baustellenbereich", "en", "slow-moving traffic: 3 km (roadworks)"},
		{"empfohlene Umleitung: U88", "en", "recommended diversion: U88"},
		{"empfohlene Umleitungen: U69, U71", "en", "recommended diversion: U69, U71"},
		{"empfohlene Umleitung: über Kassel", "en", ""},
		{"Gefahr durch Schwertransport", "en", ""},
		{"2 Gefahr durch 3 Personen", "en", ""},
		{"am 45.12.2026 von 08:00 Uhr bis 18:00 Uhr", "en", ""},
		{"(Vorsicht", "en", ""},
	} {
		p, _ := PackOf(c.lang)
		if got, ok := frequentPhrase(c.de, c.lang, p); (ok && got != c.want) || ok != (c.want != "") {
			t.Errorf("%q in %s: %q %v, want %q", c.de, c.lang, got, ok, c.want)
		}
	}
}

func TestEveryFrequentPhraseKeepsItsNumbers(t *testing.T) {
	f := bookFile(t)
	sample := map[string]string{"DT": "05.11.2026", "TIME": "07:30 Uhr", "N": "3", "MEASURE": "4 km", "SIGN": "U 88"}
	read := 0
	for _, e := range f.Phrases {
		for _, de := range e.De {
			for lang, p := range roadText.packs {
				text := hole.ReplaceAllStringFunc(de, func(h string) string { return sample[hole.FindStringSubmatch(h)[2]] })
				got, ok := frequentPhrase(text, lang, p)
				if ok == slices.Contains(leftOut[e.Key], lang) {
					t.Errorf("%q in %s: read %v", text, lang, ok)
				}
				if ok {
					read++
					sameNumbers(t, text, lang, got)
				}
			}
		}
	}
	if read < 21*48 {
		t.Errorf("%d read", read)
	}
}

// sameNumbers holds a phrase in a language to the numbers of its German.
func sameNumbers(t *testing.T, text, lang, got string) {
	t.Helper()
	want, have := numbers(text), numbers(got)
	slices.Sort(want)
	slices.Sort(have)
	if !slices.Equal(want, have) {
		t.Errorf("%q in %s: %q lost or changed a number", text, lang, got)
	}
}

// TestALanguageLeftOutGoesToTheMachine: a phrase, a lane or a thing without
// words in the language is no phrase of the book there.
func TestALanguageLeftOutGoesToTheMachine(t *testing.T) {
	words := map[string]string{"danger": "danger", "thing_lorry": "broken-down lorry"}
	if got, ok := thingAt("Gefahr durch defekten LKW auf dem Standstreifen", words); ok {
		t.Errorf("a lane without words: %q", got)
	}
	if got, ok := thingAt("Gefahr durch Personen", words); ok {
		t.Errorf("a thing without words: %q", got)
	}
	if got, ok := matchPhrase(thePhrases.phrases, words, "Vorsicht", "en", Pack{}); ok {
		t.Errorf("a phrase without words: %q", got)
	}
}

// everywhere is text in every language, as the file writes it.
func everywhere(text string) string {
	all := map[string]string{}
	for lang := range roadText.packs {
		all[lang] = text
	}
	raw, _ := json.Marshal(all)
	return string(raw)
}

// TestABrokenPhraseFileIsRefused: the loader names each defect and never
// starts on it.
func TestABrokenPhraseFileIsRefused(t *testing.T) {
	const rest = `"lanes":[{"key":"l","de":["auf der Spur"],"all":"x"}],"things":[{"key":"t","de":["Ding"],"all":"y"}]`
	values := map[string]string{"N": `\d+`}
	for name, raw := range map[string]string{
		"no json":                  `{`,
		"no German":                `{"phrases":[{"key":"a","all":"x"}]}`,
		"a key twice":              `{"phrases":[{"key":"danger","de":["Gefahr"],"all":"x"}]}`,
		"an empty text":            `{"phrases":[{"key":"a","de":["A"],"all":" "}]}`,
		"a reference to none":      `{"phrases":[{"key":"a","de":["A"],"all":"@nothing"}]}`,
		"an unknown value":         `{"phrases":[{"key":"a","de":["A {x:NO}"],"all":"{x}"}]}`,
		"a value left out":         `{"phrases":[{"key":"a","de":["A {n:N}"],"all":"x"}]}`,
		"a value of no German":     `{"phrases":[{"key":"a","de":["A {n:N}"],"all":"{m}"}]}`,
		"a connector of no German": `{` + rest + `,"connectors":[{"key":"a","text":{}}]}`,
		"a connector twice":        `{` + rest + `,"connectors":[{"key":"at","de":["A"],"text":` + everywhere("a {x}") + `}]}`,
		"a connector left out":     `{` + rest + `,"connectors":[{"key":"a","de":["A"],"text":{"en":"a {x}"}}]}`,
		"a connector with no name": `{` + rest + `,"connectors":[{"key":"a","de":["A"],"text":` + everywhere("a") + `}]}`,
		"no thing and no lane":     `{"phrases":[{"key":"a","de":["A"],"all":"x"}]}`,
	} {
		if _, err := loadPhrases([]byte(raw), values, roadText); err == nil {
			t.Errorf("%s: read", name)
		}
	}
	if b, err := loadPhrases([]byte(`{`+rest+`,"connectors":[{"key":"a","de":["A"],"text":`+everywhere("a {x}")+`}]}`), values, roadText); err != nil || len(b.connectors) != 1 {
		t.Errorf("a whole connector: %v", err)
	}
	b, err := loadPhrases([]byte(`{`+rest+`,"phrases":[{"key":"a","de":["A {n:N}"],"text":{"en":"x {n}"}}]}`), values, roadText)
	if err != nil || b.words["en"]["a"] != "x {n}" || b.words["fr"]["a"] != "" {
		t.Errorf("%v", err)
	}
	defer func() {
		if recover() == nil {
			t.Error("no panic on a broken build")
		}
	}()
	mustPhrases([]byte(`{`), roadtextJSON, roadText)
}

// TestATableOfHoursThatIsNoneStopsTheStart: the embedded table is read once,
// when the package loads.
func TestATableOfHoursThatIsNoneStopsTheStart(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a broken table was taken")
		}
	}()
	mustHours([]byte("[]"))
}
