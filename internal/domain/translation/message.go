package translation

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A traffic message is no prose (#105 E1): it says where it is
// ("A70 Celle/Peine Richtung Unna", "zwischen Gifhorn und
// Soest") and then lists what happens ("Gefahr durch defekten LKW,
// Standstreifen blockiert, bis 16:30 Uhr"). Read as one sentence, every
// place and every list of the same few phrases is a sentence nobody has
// translated before: the message is shown pending although each of its
// phrases was translated an hour ago for the next motorway. And the towns
// its row does not name go to the machine as words, which translates them
// ("Bogen" becomes an arch).
//
// So the message is read as it is written. Its place is read by the
// template table, names kept, the connectors in the language's words. Each
// phrase of the list is read by the table or, if the table does not hold
// it, is a sentence of its own for the machine and the cache. The
// publisher's sentences after the list stay whole. What says for certain
// where the place ends is the publisher's line break or a phrase of the
// table; a message that has neither is planned as one text, as before.

// MessagePlanOf plans a message's note for lang from its lines, each
// through the entry rule: TextPlanOf, but for the place and the phrases
// of a traffic message, which are planned one by one. A first sentence the
// table reads whole is planned as TextPlanOf plans it, unless it took a
// road's word for a name ("... und Zobelhaupt Fahrbahn auf 1: lane
// narrowing"): then only if the message cannot be read better.
//
// The lines are the publisher's: a line that begins a text of its own
// (textsOf) is never joined to the one before it into one sentence, and every
// place in what is left for the machine is a placeholder (MaskPlaces), so one
// phrase is one sentence of the cache wherever it stands.
func MessagePlanOf(lines []string, lang string, names NameSet) Plan {
	note := strings.Join(lines, " ")
	names = withDetourSigns(names, note)
	p := asWritten(note, lang, names)
	pack, ok := PackOf(lang)
	if !ok || len(p.Sentences) == 0 || len(p.Keys()) == 0 && !roadWordNamed(p.Sentences[0]) {
		return p
	}
	texts := textsOf(lines)
	inTexts := func() Plan {
		if len(texts) == 1 {
			return placed(p, lang, names, pack)
		}
		return textsPlan(texts, lang, names)
	}
	if first := &p.Sentences[0]; first.Templated {
		if !roadWordNamed(*first) {
			return inTexts()
		}
		if s := closureFirst(first.De, lang, pack); s != nil {
			q := Plan{Lang: lang, Sentences: s}
			q.add(" ", placesPlan(strings.Join(sentencesDe(p.Sentences[1:]), " "), lang, names))
			return q
		}
	}
	if n := placeLines(lines); n > 0 {
		q, n := planLines(lines, n, lang, names, pack, MaskPlaces)
		q.add(" ", textsPlan(textsOf(lines[n:]), lang, names))
		return q
	}
	head, phrases, rest, ok := placeBefore(wholeSentences(texts[0])[0], lang, pack)
	if !ok {
		return inTexts()
	}
	q := planPlace(head, lang, pack)
	q.add(": ", planList(phrases, lang, names, pack, MaskPlaces))
	q.add(", ", placesPlan(rest, lang, names))
	q.add(" ", placesPlan(strings.Join(wholeSentences(texts[0])[1:], " "), lang, names))
	q.add(" ", textsPlan(texts[1:], lang, names))
	return q
}

// planLines plans the place in a message's first n lines and the list of
// phrases after it, a phrase the table does not hold masked by mask; and
// tells the line its publisher's sentences begin at.
func planLines(lines []string, n int, lang string, names NameSet, pack Pack, mask masking) (Plan, int) {
	head, list := alsoPlace(Normalise(strings.Join(lines[:n], " ")), Normalise(lines[n]))
	q := planPlace(head, lang, pack)
	q.add(": ", planList(splitClauses(list), lang, names, pack, mask))
	// lines after the list that are phrases too ("(streckenweise stockender
	// Verkehr)")
	for n++; n < len(lines); n++ {
		s, _ := phraseAt([]string{Normalise(lines[n])}, 0, lang, pack)
		if s == nil {
			break
		}
		q.add(" ", Plan{Sentences: s})
	}
	return q, n
}

// masking is how a sentence's names and values become placeholders.
type masking func(string, NameSet) Masked

// roadWordNamed tells whether the table read a sentence with a road's word
// taken for a name.
func roadWordNamed(s Sentence) bool {
	if !s.Templated {
		return false
	}
	en, _ := TemplateOf(s.De, "en")
	return roadWord.MatchString(en)
}

func sentencesDe(s []Sentence) []string {
	out := make([]string, len(s))
	for i, v := range s {
		out[i] = v.De
	}
	return out
}

// unfinished ends a line whose text goes on in the next, whatever that begins
// with: a sign that joins, or a word that asks for another.
var unfinished = regexp.MustCompile(`(?:[-,/&+(]|(?:^|[^\p{L}])(?:und|oder|sowie|bzw\.|der|die|das|des|dem|den|ein|eine|einen|einem|einer|von|vom|bis|zu|zum|zur|in|im|an|am|auf|für|mit|bei|nach|über|unter|durch|aus|zwischen|ab|um|ca\.|Nr\.|Richtung|Höhe|` +
	`wegen|ohne|gegen|zwecks|infolge|aufgrund|während|trotz|seit|vor|hinter|neben|gemäß|laut|inkl\.|zzgl\.|pro|je|als|wie|dass|nicht|nur|auch|noch|kein|keine|keinen|keinem|keiner|` +
	`ist|sind|wird|werden|wurde|wurden|war|waren|sein|kann|können|muss|müssen|soll|sollen|darf|dürfen|` +
	`(?:ein|eine|einen|einem|einer|eines|der|die|das|des|dem|den)(?: \p{Ll}[\p{L}-]*(?:e|en|em|er|es))+))$`)

// textsOf are a message's lines as its texts, each the lines that belong
// together, by a space: a line begins a text of its own when it begins with a
// capital letter or a digit and the line before it is finished, or when the
// line before it says where the road is and no more ("zwischen A und B") and it
// does not go on with that; a line that names a part of the road ("... auf der
// Gegenfahrbahn") keeps what follows, for that says what is closed there. A
// line that begins with a small letter goes on otherwise.
func textsOf(lines []string) []string {
	var out []string
	before := ""
	for _, l := range lines {
		l = Normalise(l)
		if l == "" {
			continue
		}
		first, _ := utf8.DecodeRuneInString(l)
		begins := unicode.IsUpper(first) || isDigit(first) || isWhere(before) && isPlace(before) && !isWhere(l)
		if len(out) == 0 || begins && !unfinished.MatchString(before) {
			out = append(out, l)
		} else {
			out[len(out)-1] += " " + l
		}
		before = l
	}
	return splitValidity(out)
}

// splitValidity splits each text behind a time of validity, unless "Uhr" follows it.
func splitValidity(lines []string) []string {
	var texts []string
	for _, t := range lines {
		last := 0
		for _, m := range validity.FindAllStringSubmatchIndex(t, -1) {
			if !strings.HasPrefix(t[m[4]:], "Uhr") {
				texts = append(texts, t[last:m[3]])
				last = m[4]
			}
		}
		texts = append(texts, t[last:])
	}
	return texts
}

// validity is the span of dates a publisher's own form ends with; what it
// writes behind it with a capital letter is a text of its own (", bis
// 12.02.2027 Einrichtung Halteverbot").
var validity = regexp.MustCompile(`(, (?:(?:von|vom) ` + dateWords + ` )?bis (?:voraussichtlich )?` + dateWords + `) (\p{Lu}\p{Ll})`)

const dateWords = `\d{1,2}\.\d{1,2}\.(?:\d{4}|\d{2})(?:,? \d{1,2}:\d{2}(?: Uhr)?)?`

// abbreviated ends a sentence cut at the full stop of an abbreviation
// ("Sperrung zw. Aachen und Düren") or of a street's day ("Straße des 17.
// Juni"): it is none.
var abbreviated = regexp.MustCompile(`(?:^|[^\p{L}])(?:\p{L}|zw|bzw|ca|inkl|exkl|einschl|ggf|evtl|gem|lt|des \d{1,2}|max|min|prov|tlw|halbs|ehem|Nr|Hnr|Abs|Stat|Str|Inst|Einm|Krzg|Kreuzg|Einf|Ausf|Auff|Abf|Geh|Fahrtr|Ri|Bf|Hst|St|[NnSsOoWw](?:ö|ü|e|o)rdl|[Ss]üdl|[Ww]estl|[Öö]stl|\p{Lu}\p{Ll}+br)\.$`)

// wholeSentences are a text's sentences with those cut at an abbreviation
// put together again.
func wholeSentences(text string) []string {
	return joined(Sentences(text), func(before, _ string) bool { return abbreviated.MatchString(before) })
}

// joined are the sentences with each that was cut from the one before it put
// to it again.
func joined(in []string, cut func(before, next string) bool) []string {
	var out []string
	for _, s := range in {
		if n := len(out) - 1; n >= 0 && cut(out[n], s) {
			out[n] += " " + s
		} else {
			out = append(out, s)
		}
	}
	return out
}

// isWhere tells whether a line begins with a connector ("zwischen", "in
// Höhe"): it says where.
func isWhere(line string) bool { return line != "" && isConnectorAt(strings.Split(line, " "), 0) }

// textsPlan plans each text by itself, one after the other. A place cut off
// from what follows it is read whole by the table with a road's word in it
// taken for a name ("zwischen A und B auf der Gegenfahrbahn"): it goes to the
// machine, which says which carriageway it is.
func textsPlan(texts []string, lang string, names NameSet) Plan {
	q := Plan{Lang: lang}
	for i, t := range texts {
		join := " "
		if first, _ := utf8.DecodeRuneInString(t); i == 0 {
			join = ""
		} else if unicode.IsLower(first) {
			join = ": " // what happens, after where
		}
		p := placesPlan(t, lang, names)
		for j := range p.Sentences {
			if s := &p.Sentences[j]; roadWordNamed(*s) {
				// one read with its places standing for themselves has
				// no masked text of its own yet
				m := MaskPlaces(s.De, names)
				s.Template, s.Templated, s.Masked, s.Key = "", false, m, Key(Normalise(m.Text))
			}
		}
		q.add(join, p)
	}
	return q
}

// placesPlan is TextPlanOf with every place a placeholder (MaskPlaces) and no
// sentence cut at an abbreviation. A sentence the table does not read as it is
// written is read once more with its places standing for themselves
// (readPlaced): the table then knows for certain what is a name.
func placesPlan(text, lang string, names NameSet) Plan {
	pack, _ := PackOf(lang) // MessagePlanOf serves no language without one
	return placed(asWritten(text, lang, names), lang, names, pack)
}

// asWritten is placesPlan before the sentences the table did not read are read
// once more. A sentence the table read with a word for works or for a kind of
// place taken for a name's ("Lohmar Hangpflege: closed", "between Abzweig nach
// Lohmar and ...") is not read by it: the reader would be left with the German
// word.
func asWritten(text, lang string, names NameSet) Plan {
	p := readRight(planOf(wholeSentences(text), lang, names, MaskPlaces, true))
	for i := range p.Sentences {
		if s := &p.Sentences[i]; s.Templated && worksNamed(s.De) {
			s.Template, s.Templated = "", false
		}
		if s := &p.Sentences[i]; !s.Templated {
			if t, ok := phrasesAlone(s.De, lang); ok {
				*s = Sentence{De: s.De, Template: t, Templated: true, Join: s.Join}
			}
		}
	}
	return p
}

// phrasesAlone is a sentence that is nothing but phrases of the table and the
// frequent ones, by their words: false for one with a clause neither holds. A
// thing alone ("Stein") is no sentence: a town may be called so.
func phrasesAlone(de, lang string) (string, bool) {
	p, ok := PackOf(lang)
	if !ok {
		return "", false
	}
	body := strings.TrimRight(de, ".!")
	clauses := splitClauses(body)
	var out []string
	for i := 0; i < len(clauses); {
		_, t, next := longestPhrase(clauses, i, func(c string) (string, bool) {
			if t, ok := translatePhrase(c, lang, p); ok {
				return t, true
			}
			return matchPhrase(thePhrases.phrases, thePhrases.words[lang], c, lang, p)
		})
		if next == 0 {
			return "", false
		}
		out, i = append(out, t), next
	}
	return capitalise(strings.Join(out, ", "), p) + de[len(body):], len(out) > 0
}

// worksNamed tells whether the table's reading of a sentence leaves a word for
// works or one that is no name (notNames) in it: the English one holds no other German than its names.
func worksNamed(de string) bool {
	en, _ := TemplateOf(de, "en")
	for w := range strings.FieldsSeq(en) {
		if isWorks(strings.Trim(w, ",.:;()")) {
			return true
		}
	}
	return noNameIn(en)
}

// placed is the plan p with each sentence the table did not read read once
// more (readPlaced).
func placed(p Plan, lang string, names NameSet, pack Pack) Plan {
	out := Plan{Lang: lang}
	for i, s := range p.Sentences {
		join := s.Join
		if join == "" && i > 0 {
			join = " "
		}
		if q := readPlaced(s, lang, names, pack); q != nil {
			out.add(join, *q)
		} else {
			out.add(join, Plan{Sentences: []Sentence{s}})
		}
	}
	return out
}

// standIn is a capital word no text holds, standing for the n-th name of a
// sentence while the table reads it.
func standIn(n int) string { return "Qx" + string(rune('a'+n/26%26)) + string(rune('a'+n%26)) + "q" }

var standsIn = regexp.MustCompile(`Qx([a-z])([a-z])q`)

// readPlaced reads a sentence the table did not, each of its names written as
// one word (standIn): a sentence of the table, a place alone among them, or a
// place before what happens, which is then planned phrase by phrase as after a
// line that ends the place. Nil when it is none of these.
func readPlaced(s Sentence, lang string, names NameSet, pack Pack) *Plan {
	if s.Templated || len(s.Masked.Slots) == 0 || standsIn.MatchString(s.De) {
		return nil
	}
	text := placeholder.ReplaceAllStringFunc(s.Masked.Text, func(m string) string {
		n := number(placeholder, m) - 1
		if v := s.Masked.Slots[n]; v.Kind != SlotName {
			return v.De
		}
		return standIn(n)
	})
	back := func(t string) string {
		return standsIn.ReplaceAllStringFunc(t, func(m string) string {
			return s.Masked.Slots[int(m[2]-'a')*26+int(m[3]-'a')].De
		})
	}
	read := func(de, t string) *Plan {
		return &Plan{Lang: lang, Sentences: []Sentence{{De: back(de), Template: back(t), Templated: true}}}
	}
	if !hasConnector(text) {
		return nil // no place the table could not see
	}
	if t, ok := TemplateOf(text, lang); ok && namesAlone(text, func(s string) (string, bool) { return TemplateOf(s, "en") }) {
		return read(text, t)
	}
	head, rest := placedHead(text, lang, pack)
	if head == "" {
		return nil
	}
	t, _ := placeIn(head, pack)
	q := read(head, t)
	q.add(": ", planList(splitClauses(back(rest)), lang, names, pack, MaskPlaces))
	return q
}

// namesAlone tells whether the table's reading of a text whose names are
// stand-ins leaves no other German word in it: "zwischen Abzweig nach A und B"
// read as a place would show the reader "Abzweig nach". The English reading
// holds no German but what it took for a name; what an interchange or a rest
// area is called by belongs to its name. read is the table's reading of the
// text in English.
func namesAlone(text string, read func(string) (string, bool)) bool {
	en, _ := read(text)
	for w := range strings.FieldsFuncSeq(en, func(r rune) bool { return !unicode.IsLetter(r) && (r < '0' || r > '9') }) {
		first, _ := utf8.DecodeRuneInString(w)
		if unicode.IsUpper(first) && !strings.ContainsAny(w, "0123456789") && !standsIn.MatchString(w) && !ofAName[w] && strings.Contains(text, w) {
			return false
		}
	}
	return true
}

// noNameIn tells whether an English reading holds a German word that is no
// name.
func noNameIn(en string) bool {
	for w := range strings.FieldsSeq(en) {
		if notNames[strings.Trim(w, ",.:;()")] {
			return true
		}
	}
	return false
}

// ofAName are the words for a kind of place that are part of its name.
var ofAName = map[string]bool{"Kreuz": true, "Dreieck": true, "Raststätte": true, "Rastplatz": true}

// placedHead cuts a sentence whose names are stand-ins after its place: the
// names and connectors it begins with, up to its last name, with a connector
// among them. What follows begins with a phrase of the table or
// with a word for works; any other word may be the rest of a name
// ("zwischen A und B Süd").
func placedHead(text, lang string, p Pack) (head, rest string) {
	at := standsIn.FindAllStringIndex(text, -1)
	for i := len(at) - 1; i >= 0; i-- {
		head, rest = text[:at[i][1]], text[at[i][1]:]
		if !hasConnector(head) || !isPlace(head) {
			continue
		}
		after := strings.TrimPrefix(strings.TrimPrefix(rest, ","), " ")
		first, _, _ := strings.Cut(strings.TrimRight(after, ","), " ")
		first = strings.TrimRight(first, ",.:")
		if !namesAlone(head, func(s string) (string, bool) { return placeIn(s, roadText.packs["en"]) }) {
			return "", ""
		}
		if _, held := phraseAt(splitClauses(after), 0, lang, p); held > 0 || isWorks(first) {
			return head, after
		}
		return "", ""
	}
	return "", ""
}

// works and noWorks tell a word for works or an order by its end
// ("Hangpflege", "Beschränkungen"), but not one a place is called by or that
// closes a road, which the table reads itself (closureFirst).
var (
	works   = regexp.MustCompile(`^\p{Lu}[\p{L}/-]*(?:arbeiten|arbeit|ung|ungen|bau|pflege|abriss)$`)
	noWorks = regexp.MustCompile(`(?i)(?:sperrung|leitung|anbindung|kreuzung|mündung|siedlung|zweigung|steigung)$`)
)

func isWorks(word string) bool { return works.MatchString(word) && !noWorks.MatchString(word) }

// opposite is a German word for the other direction or carriageway
// ("Gegenrichtung", "Gegenfahrbahn") left in what the table read.
var opposite = regexp.MustCompile(`(?i)(?:^|[^\p{L}])gegen\p{L}`)

// TextPlanOf plans a message as one text: GlossaryPlanOf, but a sentence the
// table read with the opposite direction taken for a name ("in
// Gegenrichtung: closed") goes to the machine whole: its answer would put
// the closure on the wrong side of the road.
func TextPlanOf(text, lang string, names NameSet) Plan {
	return readRight(planOf(Sentences(text), lang, names, MaskTerms, true))
}

// readRight is the plan with no opposite direction taken for a name.
func readRight(p Plan) Plan {
	for i := range p.Sentences {
		s := &p.Sentences[i]
		if !s.Templated {
			continue
		}
		if en, _ := TemplateOf(s.De, "en"); opposite.MatchString(en) {
			s.Template, s.Templated = "", false
		}
	}
	return p
}

// detourSign is the number of a signed detour ("U88"), a road's name on its
// signs.
var detourSign = regexp.MustCompile(`\bU ?\d{1,3}\b`)

// withDetourSigns are the names and the note's detour signs, which its row
// never names: a number the machine must not touch.
func withDetourSigns(names NameSet, note string) NameSet {
	signs := detourSign.FindAllString(note, -1)
	if len(signs) == 0 {
		return names
	}
	out := NameSet{}
	maps.Copy(out, names)
	for _, s := range signs {
		out[s] = true
	}
	return out
}

// add appends the sentences of q, the first joined to p by join.
func (p *Plan) add(join string, q Plan) {
	if len(q.Sentences) == 0 {
		return
	}
	q.Sentences[0].Join = join
	p.Sentences = append(p.Sentences, q.Sentences...)
}

// Under is p with q, planned as a text of its own, on the line under it: q
// alone when p says nothing.
func (p Plan) Under(q Plan) Plan {
	p.Sentences = slices.Clone(p.Sentences)
	join := "\n"
	if len(p.Sentences) == 0 {
		join = ""
	}
	p.add(join, q)
	return p
}

// placeLines is how many of a message's lines say where it is, 0 when that
// is not certain or no line follows them: the road, town or street, then at
// least one line that begins with a connector ("zwischen", "in Höhe",
// "Ausfahrt"), each read whole as a place. A first line alone may as well
// be the publisher's word for what happens ("Deckenerneuerung"), no name.
func placeLines(lines []string) int {
	if len(lines) < 3 || !isPlace(lines[0]) {
		return 0
	}
	n := 1
	for n < len(lines) && isPlace(lines[n]) && isConnectorAt(strings.Split(Normalise(lines[n]), " "), 0) {
		n++
	}
	if n == 1 || n == len(lines) {
		return 0
	}
	return n
}

// isPlace tells whether a line is read whole as a place. The words of a
// pack do not decide it, so any pack answers; the English one leaves no
// German word but the names, so a road's word left in it was taken for one
// ("Lohmar auf der Gegenfahrbahn") and the line is no place.
func isPlace(line string) bool {
	en, ok := placeIn(Normalise(line), roadText.packs["en"])
	return ok && !roadWord.MatchString(en) && !noNameIn(en)
}

// PlacePlanOf plans a text that says only where for lang: read whole by the
// template table, its connectors ("zwischen", "Richtung") in the language's
// words and its names kept. False when the table does not read it, or leaves
// it as it is: the names are the publisher's, and no machine is asked.
func PlacePlanOf(text, lang string) (Plan, bool) {
	pack, ok := PackOf(lang)
	de := Normalise(text)
	if !ok || !isPlace(de) {
		return Plan{}, false
	}
	p := planPlace(de, lang, pack)
	return p, p.Sentences[0].Template != de
}

// roadWord is a German word for a part of the road or for what happens on
// it, at the end of a word: a name that ends in one is none for certain. A
// street called so ("Horner Rampe") is only asked of the machine.
var roadWord = regexp.MustCompile(`(?i)(?:(?:^|[^\p{L}])gegen\p{L}*|fahrbahn|spur|streifen|rampe|stelle|(?:aus|ein|auf|ab|über|zu)fahrt|fahrtrichtung|überleitung|sperrung|arbeit|(?:hoch|tief|neu|aus|um|leitungs|straßen|brücken)bau|kreuzung|einmündung|ampel| an de[rmn] \p{L}*brücke)(?:en|n|e)?(?:[^\p{L}]|$)`)

// closures are the words for a closure that may stand before a place
// ("Straßensperrung Zobelhauser Straße Baustelle"): no part of its name.
var closures = []string{"Straßensperrung ", "Teilsperrung ", "Brückensperrung "}

// closureFirst is a sentence that begins with a closure and is read whole
// by the table without it: the closure, then the sentence. Nil when it is
// not so.
func closureFirst(de, lang string, p Pack) []Sentence {
	for _, c := range closures {
		rest, found := strings.CutPrefix(de, c)
		closure, held := phraseAt([]string{strings.TrimSpace(c)}, 0, lang, p)
		en, read := TemplateOf(rest, "en")
		if found && held > 0 && read && !roadWord.MatchString(en) {
			t, _ := TemplateOf(rest, lang)
			return append(closure, Sentence{De: rest, Template: t, Templated: true, Join: ": "})
		}
	}
	return nil
}

// alsoPlace moves a connector that needs no name ("in beiden Richtungen")
// from the beginning of the list to the end of the place.
func alsoPlace(place, list string) (string, string) {
	w := strings.Split(list, " ")
	if c, ok := findConnector(roadText.alone, w, 0); ok && len(w) > len(c.words) {
		return place + " " + strings.Join(w[:len(c.words)], " "), strings.Join(w[len(c.words):], " ")
	}
	return place, list
}

// planPlace is a place isPlace reads, as a sentence of the table.
func planPlace(place, lang string, p Pack) Plan {
	t, _ := placeIn(place, p)
	return Plan{Lang: lang, Sentences: []Sentence{{De: place, Template: t, Templated: true}}}
}

// glue stands for a space inside a name while a place is read, so the name
// is one word of it; no normalised text holds one.
const glue = " "

var (
	// "Wörth an der Donau", "Quilla vorm Wald"
	// only: the words after the other prepositions are the landscapes such
	// names hold, for "auf der" and "in der" say where on the road it is
	nameWithin = regexp.MustCompile(`(\p{Lu}\S*) (?:(?:an|ob) (?:der|den|dem) \p{Lu}|(?:in der (?:Oberpfalz|Pfalz|Eifel|Heide|Rhön|Wetterau|Au)|vor der (?:Rhön|Höhe)|vorm Wald)(?:[^\p{L}]|$))`)
	// "Quilla a.T.W.", "Wörth a.d. Donau"
	nameShort = regexp.MustCompile(` (\p{Ll}\.\p{L}+\.(?:\p{L}+\.)*)`)
	// "Quillfelder Kreuz": a proper name; "Kreuz Hilden" is a connector's
	nameCross = regexp.MustCompile(`(\p{Lu}\p{L}*er) (Kreuz|Dreieck)( |$)`)
	// "zwischen B286, Kissinger Straße und": the comma is inside the name
	firstEnd = regexp.MustCompile(`zwischen .*? und `)
)

// placeIn is a place in the pack's words (translateLocation), the names
// translateLocation cannot tell from words read as one word each. isPlace
// has refused a road's word among them.
func placeIn(place string, p Pack) (string, bool) {
	g := nameWithin.ReplaceAllStringFunc(place, func(m string) string {
		name := strings.TrimRight(m, " ")
		return strings.ReplaceAll(name, " ", glue) + m[len(name):]
	})
	g = nameShort.ReplaceAllString(g, glue+"$1")
	g = nameCross.ReplaceAllString(g, "$1"+glue+"$2$3")
	g = firstEnd.ReplaceAllStringFunc(g, func(m string) string { return strings.ReplaceAll(m, ", ", ","+glue) })
	out, ok := translateLocation(g, p)
	return strings.ReplaceAll(out, glue, " "), ok
}

// goesOn begins a clause that is no phrase of its own: it goes on with the
// clause before it.
var goesOn = regexp.MustCompile(`^(?:der|die|das|den|dem|des|dass|daß|deren|dessen|um|damit|weil|da|wenn|falls|sodass|so|und|oder|sowie|bzw\.|wo|wobei|welche[rsnm]?|jedoch|aber|sondern|ohne|statt)(?: |$)`)

// remark is a phrase with the publisher's remark in brackets after it.
var remark = regexp.MustCompile(`^(.*[^ (]) (\([^()]*\p{L}{2}[^()]*\))$`)

// planList plans a list of phrases, joined by ", ": each phrase the table
// holds from it (translatePhrase: up to three clauses, its own commas), any
// other clause as a sentence of its own, the clauses that go on with it
// too, a remark in brackets apart from its phrase.
func planList(clauses []string, lang string, names NameSet, p Pack, mask masking) Plan {
	var out Plan
	for i := 0; i < len(clauses); {
		s, next := phraseAt(clauses, i, lang, p)
		if next == 0 {
			next = i + 1
			for next < len(clauses) && goesOn.MatchString(clauses[next]) {
				next++
			}
			s = planPhrase(strings.Join(clauses[i:next], ", "), lang, names, p, mask)
		}
		out.add(", ", Plan{Sentences: s})
		i = next
	}
	return out
}

// phraseAt is the longest phrase that begins at clause i, of the template
// table or of the frequent ones (frequentPhrase), and the clause after it; 0
// when there is none.
func phraseAt(clauses []string, i int, lang string, p Pack) ([]Sentence, int) {
	de, t, next := longestPhrase(clauses, i, func(c string) (string, bool) {
		if t, ok := translatePhrase(c, lang, p); ok {
			return t, true
		}
		return frequentPhrase(c, lang, p)
	})
	if next == 0 {
		return nil, 0
	}
	return []Sentence{{De: de, Template: t, Templated: true}}, next
}

// longestPhrase is the longest run of up to three clauses from clause i that
// read reads, its words, and the clause after it; 0 when there is none.
func longestPhrase(clauses []string, i int, read func(string) (string, bool)) (de, words string, next int) {
	for j := min(len(clauses), i+3); j > i; j-- {
		de = strings.Join(clauses[i:j], ", ")
		if t, ok := read(de); ok {
			return de, t, j
		}
	}
	return "", "", 0
}

// planPhrase is a phrase the table does not hold: masked and keyed, its own
// translation when no word is left (wordless).
func planPhrase(de, lang string, names NameSet, p Pack, mask masking) []Sentence {
	if m := remark.FindStringSubmatch(de); m != nil {
		var q Plan
		for _, part := range m[1:] {
			s, _ := phraseAt([]string{part}, 0, lang, p)
			if s == nil {
				s = planPhrase(part, lang, names, p, mask)
			}
			q.add(" ", Plan{Sentences: s})
		}
		return q.Sentences
	}
	m := mask(de, names)
	s := Sentence{De: de, Masked: m, Key: Key(Normalise(m.Text))}
	if wordless(m.Text) {
		s.Template, s.Templated = Unmask(m.Text, m.Slots, lang)
	}
	return []Sentence{s}
}

// placeBefore reads a sentence written on one line: the place it begins
// with, the phrases of the table right after it, and the rest, which the
// table does not hold. The place must hold a connector and the first phrase
// follow it without a comma ("zwischen A und B Baustelle, gesperrt"): a
// capital word between them ("B Wartungsarbeiten, gesperrt") may be the
// publisher's word for what happens, and "Halbseitige" alone is no town.
// False when the sentence is not so.
func placeBefore(sentence, lang string, p Pack) (place string, phrases []string, rest string, ok bool) {
	clauses := splitClauses(sentence)
	for k := range clauses {
		tail := slices.Clone(clauses[k:])
		for at, r := range clauses[k] {
			if r != ' ' || !beginsPhrase(clauses[k][at+1:]) {
				continue
			}
			tail[0] = clauses[k][at+1:]
			n := phrasesIn(tail, lang, p)
			if !standAlone(tail, n) || !endsPlace(tail[0], lang, p) {
				continue
			}
			head := strings.TrimRight(strings.Join(slices.Concat(clauses[:k], []string{clauses[k][:at]}), ", "), ":")
			if hasConnector(head) && isPlace(head) {
				return head, tail[:n], strings.Join(tail[n:], ", "), true
			}
		}
	}
	return "", nil, "", false
}

// standAlone says whether the first n clauses of tail are phrases the next does
// not go on with.
func standAlone(tail []string, n int) bool {
	return n > 0 && (n == len(tail) || !goesOn.MatchString(tail[n]))
}

// phrasesIn is how many clauses at the head of tail are read as phrases.
func phrasesIn(tail []string, lang string, p Pack) int {
	n := 0
	for n < len(tail) {
		_, next := phraseAt(tail, n, lang, p)
		if next == 0 {
			break
		}
		n = next
	}
	return n
}

// endsPlace tells whether a phrase may end a place on one line: any of the
// template table, and a frequent one of two words at least. A thing's word
// alone may be the place's own ("Richtung Bad Stein, gesperrt" is a town,
// no stone).
func endsPlace(clause, lang string, p Pack) bool {
	_, ok := translatePhrase(clause, lang, p)
	return ok || strings.Contains(clause, " ")
}

// beginsPhrase tells whether a phrase may begin the text, by its first
// word: read before the clauses are joined for every word.
func beginsPhrase(text string) bool {
	first, _, _ := strings.Cut(text, " ")
	return first != "" && (isDigit(rune(first[0])) || phraseStarts[strings.ToLower(first)])
}

// phraseStarts are the first words of the phrases, those of the template
// table and the frequent ones, in lower case; a phrase that begins with a
// value begins with a digit.
var phraseStarts = startsOf(roadText.compiled, thePhrases)

func startsOf(table []compiled, b *phraseBook) map[string]bool {
	out := map[string]bool{"gefahr": true, "ein": true, "eine": true, "einen": true}
	add := func(de string) {
		first, _, _ := strings.Cut(strings.ToLower(de), " ")
		out[first] = true
	}
	for _, c := range slices.Concat(table, b.phrases) {
		add(c.head)
	}
	for de := range b.things {
		add(de)
	}
	return out
}

// hasConnector tells whether a place holds a connector.
func hasConnector(place string) bool {
	w := strings.Split(place, " ")
	for i := range w {
		if isConnectorAt(w, i) {
			return true
		}
	}
	return false
}
