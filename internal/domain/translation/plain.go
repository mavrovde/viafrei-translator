package translation

import (
	"maps"
	"regexp"
	"slices"
	"strings"
)

// A service alert is no road message: its places are stops, named after the
// words of a journey ("Fahrt entfällt von Zoo bis Quillblick", "Richtung Platz
// der Jugend"), and most of them are common nouns too. Read by the road's
// table or left to the machine they become words ("South View"). So each is
// masked where the text says it is a place, beside those every text has masked
// (MaskPlaces), and one text of many stops is one sentence of the cache.

// PlainPlanOf plans a text that is no road message for lang: its stops'
// names (StopNames) masked beside names, the safety glossary's words as its
// terms, and no sentence read by the road's template table.
func PlainPlanOf(text, lang string, names NameSet) Plan {
	return plainPlan([]string{text}, lang, names, StopNames)
}

// StreetPlanOf is PlainPlanOf of a text of no journey, from its publisher's
// lines: its places are streets (StreetNames), and no sentence runs over a
// line's end.
func StreetPlanOf(lines []string, lang string, names NameSet) Plan {
	return plainPlan(lines, lang, names, StreetNames)
}

func plainPlan(lines []string, lang string, names NameSet, places func(string) NameSet) Plan {
	p := Plan{Lang: lang}
	var whole []string
	for _, l := range lines {
		whole = append(whole, joined(Sentences(l), cutShort)...)
	}
	for _, de := range whole {
		all := places(de)
		for n := range names {
			if !saysMore(n) {
				all[n] = true
			}
		}
		m := MaskPlaces(de, all)
		s := Sentence{De: de, Masked: m, Key: Key(Normalise(m.Text))}
		if wordless(m.Text) {
			s.Template, s.Templated = Unmask(m.Text, m.Slots, lang)
		}
		p.Sentences = append(p.Sentences, s)
	}
	return p
}

var (
	shortEnds  = regexp.MustCompile(`(?:^|[ (/])(?:St|Str|Ri|Hbf|Bf|Bhf|ca|bzw|Nr|zw|u|inkl|einschl|halbs|gem|ggü|Fußg|Gl|Bstg|Absch|Abschn|Vz|östl|westl|nördl|südl|[Zz]|B)\.$`)
	dayEnds    = regexp.MustCompile(`(?:^|[^\d.])\d{1,2}\.$`)
	monthFirst = regexp.MustCompile(`^(?:Januar|Februar|März|April|Mai|Juni|Juli|August|September|Oktober|November|Dezember)(?:[^\p{L}]|$)`)
)

// cutShort tells whether a sentence was cut from the next inside a date ("am
// 31. | Dezember") or after an abbreviation ("im St. | Pauli").
func cutShort(before, next string) bool {
	return shortEnds.MatchString(before) || dayEnds.MatchString(before) && monthFirst.MatchString(next)
}

// placeWords are the words of a journey, and the stop's sign, a stop's name follows, and inName
// those that may stand inside such a name.
var (
	placeWords = []string{"von", "bis", "ab", "nach", "in", "über", "Richtung", "zwischen", "Haltestelle", "Haltestellen", "Halt", "Halte", "Bahnhof", "Station", "Ri.", "H)"}
	inName     = []string{"am", "an", "auf", "der", "den", "dem", "des", "im", "ob", "vorm"}
)

// noStop is a word that names no place, after a place word or after a name: a
// time, a cause, a means of travel, a part of a station.
var noStop = regexp.MustCompile(`^(?:(?:Mon|Diens|Donners|Frei|Sams|Sonn)tags?|Mittwochs?|Sonnabends?|Januar|Februar|März|April|Mai|Juni|Juli|August|September|Oktober|November|Dezember|Heiligabend|Silvester|Neujahr|Weihnachten|Ostern|Pfingsten|` +
	`(?:Nord|Süd|Ost|West)(?:en|ost|west|osten|westen)?|Innenstadt|Stadtmitte|Fahrbahn\p{L}*|Fahrstreifen|Fahrspur(?:en)?|Mittelstreifen|Gehwege?s?|Radwege?s?|Parkpl\p{L}*|Kreuzung(?:sbereich)?|Einmündung|Brücke|Tunnel|Hausnummern?|Anschlussstellen?|(?:Zu|Ein|Aus|Auf|Ab)fahrt(?:en)?|` +
	`Weiteres|Ende|Anfang|Mitte|Folge|Kürze|Betrieb|Betriebs\p{L}+|Uhr|Minuten?|Stunden?|Tagen?|Wochen?|Linien?|Richtung(?:en)?|Haltestellen?|Halte?|Bahnhof|Bahnhöfen?|Station(?:en)?|Bus(?:sen?)?|Zug|Züge[ns]?|Bahn(?:en)?|Tram|Fahrt(?:en)?|Teilen|Aufzug|Aufzüge[ns]?|Fahrst[uü]hle?n?|(?:Fahr|Roll)treppen?|Grund|Gründen?|Ersatz|Ersatzhalt\p{L}*|(?:Ein|Aus|Um)stieg|(?:Zu|Ein|Aus|Ab)g[aä]nge?n?|Gleis\p{L}*|(?:Bahn)?[Ss]teige?n?|Fahrg[aä]st\p{L}*|` +
	`Achtung|Hinweise?|Defekte?|Signal\p{L}*|Weichen?\p{L}*|Personen\p{L}*|Polizei\p{L}*|Feuerwehr\p{L}*|Notarzt\p{L}*|Verletzte\p{L}*|Witterung\p{L}*|Streiks?|Krankheit|Unfall(?:ort)?|Bauarbeiten|\p{L}+(?:ung|ungen|keit|heit|arbeiten|mangel|ausfall|ausfälle|ausfällen|unfall|plan|verkehr|stellen?))$`)

// StopNames are the names of places a text gives after the words of a
// journey: the capitalised words after "von", "bis", "Richtung", "zwischen
// ... und", in a list to its end, with the small words inside a name ("Platz
// der Jugend"), and what stands in quotation marks. A common noun taken for
// one stays German; a name left out would be translated. A word that says a
// closure or stands in the safety glossary is none (saysMore).
func StopNames(text string) NameSet { return namesAfter(text, placeWords) }

// streetWords are the words a street's or a town's name follows in a text of
// no journey.
var streetWords = []string{"zwischen", "zw.", "Richtung", "Fahrtrichtung", "Ecke", "Höhe", "Kreuzung", "Kreuzungsbereich", "Haltestelle", "Haltestellen", "Bahnhof", "Anschlussstelle"}

// streets are the shapes of a street's name of more than one word: "Berliner
// Straße", "Alter Markt"; and "Am Dornbusch" where it stands alone, between
// commas, slashes or brackets.
var (
	streets     = regexp.MustCompile(`(?:\p{Lu}[\p{L}-]*er|(?:Alt|Neu|Groß|Klein|Ober|Unter|Hoh|Lang|Breit|Kurz|Mittler|Äußer|Inner|Schwarz|Weiß|Rot|Grün)e[rnms]?|Sankt|St\.) (?:\p{Lu}[\p{L}-]*)?(?:[Ss]traße|[Ss]tr\.|[Aa]llee|[Pp]latz|[Ww]eg|[Rr]ing|[Dd]amm|[Uu]fer|[Bb]rücke|[Cc]haussee|[Tt]or|[Mm]arkt|[Bb]erg|[Gg]raben|[Dd]eichs?|[Hh]of|[Gg]asse|[Ss]teig|[Tt]unnel|[Kk]reuz)|\p{Lu}[\p{L}-]*(?:pl|Pl)\.`)
	streetAlone = regexp.MustCompile(`(?:^|[,/;(]\s*)((?:Am|An der|An den|Im|In der|In den|Auf der|Auf dem|Hinter dem|Hinter der|Zum|Zur|Unter den|Beim) (\p{Lu}[\p{L}-]+))\s*(?:\d{1,3}(?:[^\d.]|$)|$|[,/;)])`)
	// aStreet begins with a street's one word.
	aStreet = regexp.MustCompile(`^(\p{Lu}[\p{L}-]*(?:straße|str\.|allee|weg|platz|damm|ring|chaussee|ufer|gasse|markt))(?:[^\p{L}]|$)`)
	// aTown is a segment that may be the town or the quarter before a street.
	aTown = regexp.MustCompile(`^\p{Lu}[\p{L}-]+(?: \p{Lu}[\p{L}-]+)?$`)
)

// StreetNames are the names of places a text of no journey gives (works in a
// city, a lift, a sign): the streets by their shape and after the words for
// where, and what stands in quotation marks; none of them a word that is no
// name (mayBePlace: "zwischen Schule und Kirche").
func StreetNames(text string) NameSet {
	out := namesAfter(text, streetWords)
	maps.DeleteFunc(out, func(n string, _ bool) bool { return !mayBePlace(n) })
	for _, t := range townsBefore(text) {
		out[t] = true
	}
	for _, n := range streets.FindAllString(text, -1) {
		out[n] = true
	}
	for at := 0; ; {
		m := streetAlone.FindStringSubmatchIndex(text[at:])
		if m == nil {
			return out
		}
		if noun := text[at+m[4] : at+m[5]]; !noStop.MatchString(noun) && !saysMore(noun) {
			out[text[at+m[2]:at+m[3]]] = true
		}
		at += m[3]
	}
}

// townsBefore are the towns and quarters a text lists before its first street
// ("Leck, Zobelstraße 3, ..."); none when no street follows them.
func townsBefore(text string) []string {
	var out []string
	for seg := range strings.SplitSeq(text, ", ") {
		if m := aStreet.FindStringSubmatch(seg); m != nil && !notStreets[m[1]] || streets.MatchString(seg) {
			return out
		}
		if !aTown.MatchString(seg) || noStop.MatchString(seg) || saysMore(seg) {
			return nil
		}
		out = append(out, seg)
	}
	return nil
}

// namesAfter are the names after one of words, and those in quotation marks.
func namesAfter(text string, after []string) NameSet {
	out := NameSet{}
	for _, m := range quoted.FindAllStringSubmatch(text, -1) {
		if n := strings.TrimSpace(m[1]); !saysMore(n) {
			out[n] = true
		}
	}
	words := strings.Fields(text)
	between := false
	for i := 0; i < len(words); i++ {
		w := strings.TrimLeft(words[i], "(„\"")
		if w == "u." {
			w = "und"
		}
		lower := strings.ToLower(w)
		isPlaceWord := slices.Contains(after, w) || slices.Contains(after, lower)
		if !isPlaceWord && (!between || w != "und") {
			continue
		}
		between = lower == "zwischen" || lower == "zw." || between && w != "und"
		i, between = out.takeAfter(words, i, between)
	}
	return out
}

// takeAfter adds the names that follow word i, over the words of a list, and
// says at which word it ended and whether "zwischen" still holds.
func (s NameSet) takeAfter(words []string, i int, between bool) (int, bool) {
	for {
		name, n, more := nameAt(words[i+1:])
		if n == 0 {
			return i, between
		}
		s[name] = true
		i += n
		if more {
			continue
		}
		if i+1 >= len(words) || !slices.Contains(lists, words[i+1]) {
			return i, between
		}
		i++
		between = false
	}
}

// lists are the words before a list's last name.
var lists = []string{"und", "u.", "oder", "sowie"}

// quoted is what a text puts in quotation marks and begins with a capital.
var quoted = regexp.MustCompile(`["„“”»«](\p{Lu}[^"„“”»«]{1,60})["“”«»]`)

// saysSomething is a word in small letters that is no article, preposition or
// unit.
var (
	smallWord = regexp.MustCompile(`(?:^|[^\p{L}])(\p{Ll}{3,})(?:$|[^\p{L}])`)
	placeTalk = []string{"der", "den", "dem", "des", "die", "das", "vor", "bei", "auf", "von", "zum", "zur", "und", "unter", "ober", "hinter", "über"}
)

// NamesAlone reports whether a sign's text holds names and figures alone
// ("Unter den Eichen: 3,8 m"): nothing in it is to translate.
func NamesAlone(text string) bool {
	for _, m := range smallWord.FindAllStringSubmatch(Normalise(text), -1) {
		if !slices.Contains(placeTalk, m[1]) {
			return false
		}
	}
	return true
}

// saysMore reports whether a text taken for a name says a closure or a word
// of the safety glossary, which a reader must understand.
func saysMore(name string) bool {
	return saysClosed.MatchString(name) || len(theGlossary.termSpans(name)) > 0
}

// nameAt is the name words begin with, how many of them it takes, and
// whether a comma or slash after it lets another name follow; 0 for none.
func nameAt(words []string) (string, int, bool) {
	var name []string
	taken := 0
	for i, w := range words {
		bare := strings.TrimRight(w, ",;:)!?")
		if strings.HasSuffix(bare, ".") && len([]rune(bare)) > 5 {
			bare = strings.TrimSuffix(bare, ".")
		}
		ends := bare != w
		switch {
		case capital.MatchString(bare) && !noStop.MatchString(bare) && !saysMore(bare):
			name, taken = append(append(name, words[taken:i]...), bare), i+1
		case len(name) > 0 && !ends && slices.Contains(inName, w):
			continue
		default:
			return strings.Join(name, " "), taken, false
		}
		if ends {
			return strings.Join(name, " "), taken, strings.HasSuffix(w, ",")
		}
	}
	return strings.Join(name, " "), taken, false
}

// capital begins a name.
var capital = regexp.MustCompile(`^\p{Lu}`)
