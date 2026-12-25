package translation

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// Names are never translated, as on the platform: before a sentence goes
// to the machine translation its roads, junctions, towns, streets, dates,
// times, measures and numbers are replaced by numbered placeholders, [1],
// [2], in the order they occur, and filled back after it, the names
// verbatim and the values in the page's numeric style. The cache key is the
// masked sentence's, so "Hamburg-Horn gesperrt" and "Kiel-Wik gesperrt" are
// one row, and a translation is shown only when it carries every
// placeholder exactly once.

// SlotKind is what a masked span was.
type SlotKind string

// The slot kinds.
const (
	SlotName     SlotKind = "name"
	SlotDateTime SlotKind = "datetime"
	SlotMeasure  SlotKind = "measure"
	SlotNumber   SlotKind = "number"
	// SlotTerm is a word of the safety glossary (#105 B), filled back
	// with its pinned term in the language.
	SlotTerm SlotKind = "term"
	// SlotWorkdays is a sign's word for Monday to Saturday but public
	// holidays, and SlotNoHolidays the same word beside the days it is for.
	SlotWorkdays   SlotKind = "workdays"
	SlotNoHolidays SlotKind = "no_holidays"
)

// Slot is one masked span: its kind and its German.
type Slot struct {
	Kind SlotKind
	De   string
}

// Masked is a sentence with its names and values replaced by placeholders,
// and the spans they replaced, in order.
type Masked struct {
	Text  string
	Slots []Slot
}

// Kinds are the kinds of the slots, in order.
func (m Masked) Kinds() []SlotKind {
	var out []SlotKind
	for _, s := range m.Slots {
		out = append(out, s.Kind)
	}
	return out
}

// NameSet is the names a message's row carries, read by exact membership.
type NameSet map[string]bool

// jsSpaceClass is the white space of the platform's expressions (its \s):
// wider than Go's, which holds the ASCII spaces only.
const jsSpaceClass = `\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

func isJSSpace(r rune) bool {
	switch {
	case r >= '\t' && r <= '\r', r == ' ', r == 0xa0, r == 0x1680, r >= 0x2000 && r <= 0x200a,
		r == 0x2028, r == 0x2029, r == 0x202f, r == 0x205f, r == 0x3000, r == 0xfeff:
		return true
	}
	return false
}

// jsTrim trims the platform's white space.
func jsTrim(s string) string { return strings.TrimFunc(s, isJSSpace) }

// jsLen is a text's length as the platform counts it, in UTF-16 units.
func jsLen(s string) int { return len(utf16.Encode([]rune(s))) }

var (
	partSplit      = regexp.MustCompile(`[` + jsSpaceClass + `]+(?:-|–|→|bis|zwischen|und)[` + jsSpaceClass + `]+|,[` + jsSpaceClass + `]*`)
	directionSplit = regexp.MustCompile(`[` + jsSpaceClass + `]*→[` + jsSpaceClass + `]*|[` + jsSpaceClass + `]*/[` + jsSpaceClass + `]*`)
)

// Row is the fields of the row a message is shown on that name places:
// its road, the place it is listed for, its junction, the street it lies
// near, its stretch and its direction; empty when the row has none.
type Row struct {
	Road, Place, Junction, NearStreet, Section, Direction string
}

// NamesOf are the names a row carries, as the platform reads them off its
// road rows: each field trimmed and two characters at least, the stretch
// split at its connectors and commas, the direction at its arrow and slash.
func NamesOf(r Row) NameSet {
	out := NameSet{}
	add := func(s string) {
		if t := jsTrim(s); jsLen(t) >= 2 {
			out[t] = true
		}
	}
	add(r.Road)
	add(r.Place)
	add(r.Junction)
	add(r.NearStreet)
	for _, p := range partSplit.Split(r.Section, -1) {
		add(p)
	}
	for _, p := range directionSplit.Split(r.Direction, -1) {
		add(p)
	}
	return out
}

// notStreets are common nouns that end like a street and are none.
var notStreets = map[string]bool{"Gehweg": true, "Radweg": true, "Fußweg": true, "Feldweg": true, "Wirtschaftsweg": true,
	"Radfahrweg": true, "Umweg": true, "Parkplatz": true, "Rastplatz": true, "Arbeitsplatz": true, "Spielplatz": true, "Ring": true}

var laeufer = regexp.MustCompile(`äufer$`)

// shape is one kind of span masked without a register: the expression of
// its body, anchored (where a letter, or a letter or a digit, may not
// follow it, the expression reads one more character or the end, and the
// span ends before it); what may not precede it; and a last check of the
// span's words.
type shape struct {
	kind   SlotKind
	re     *regexp.Regexp
	before func(rune) bool
	accept func(string) bool
	// starts is whether the body may begin with the rune: a position whose
	// rune it may not is no match, so the expression is not run there (run
	// at every position, its matcher's state for the rest of the text made
	// the scan quadratic).
	starts func(rune) bool
}

func isLetter(r rune) bool        { return unicode.IsLetter(r) }
func isLetterOrDigit(r rune) bool { return unicode.IsLetter(r) || (r >= '0' && r <= '9') }
func isDigit(r rune) bool         { return r >= '0' && r <= '9' }
func isUpper(r rune) bool         { return unicode.Is(unicode.Lu, r) }
func isRune(set string) func(rune) bool {
	return func(r rune) bool { return strings.ContainsRune(set, r) }
}

// anchored is a shape's body anchored, followed, when notAfter is set, by a
// character that is not in notAfter or by the end.
func anchored(body, notAfter string) *regexp.Regexp {
	if notAfter == "" {
		return regexp.MustCompile(`^(` + body + `)`)
	}
	return regexp.MustCompile(`^(` + body + `)(?:[^` + notAfter + `]|$)`)
}

// shortYear is a date with a year of two digits ("16.01.26"), which reads no
// clock time ("16.01.20:00") and no longer number for one. Its day and month
// have two digits: a shorter one may be a section's number ("1.2.10",
// sectionNumber), which is kept as it is written, true of a date as well.
var shortYear = regexp.MustCompile(`^((?:(?:Mo|Di|Mi|Do|Fr|Sa|So)\.?,? )?\d{2}\.\d{2}\.\d{2}(?:,? (?:ca\. )?\d{1,2}[:.]\d{2}(?: Uhr)?)?)(?:[^\d:.]|[:.](?:\D|$)|$)`)

var sectionNumber = regexp.MustCompile(`^(\d{1,2}(?:\.\d{1,2}){2,})(?:[^\d:.]|[:.](?:\D|$)|$)`)

var shapes = []shape{
	// a span the publisher already bracketed: kept whole
	{kind: SlotName, re: anchored(`\[[^\]]*\]`, ""), starts: isRune("[")},
	// a date with its optional weekday and time; "ca." stays outside
	{kind: SlotDateTime, re: shortYear, starts: func(r rune) bool { return isDigit(r) || isRune("MDFS")(r) }},
	{kind: SlotNumber, re: sectionNumber, before: isLetterOrDigit, starts: isDigit},
	{kind: SlotDateTime, re: anchored(`(?:(?:Mo|Di|Mi|Do|Fr|Sa|So)\.?,? )?\d{1,2}\.\d{1,2}\.(?:\d{4})?(?:,? (?:ca\. )?\d{1,2}[:.]\d{2}(?: Uhr)?)?`, ""), starts: func(r rune) bool { return isDigit(r) || isRune("MDFS")(r) }},
	{kind: SlotDateTime, re: anchored(`\d{1,2}:\d{2}(?: Uhr)?`, ""), starts: isDigit},
	{kind: SlotMeasure, re: anchored(`\d+(?:,\d+)? ?(?:km/h|km|m|t|%)`, `\p{L}\d`), starts: isDigit},
	// a road number: A 7, A7, B96A, L998, K 69, St2144, S 1
	{kind: SlotName, re: anchored(`(?:A|B|L|K|St|S|E)\s?\d{1,4}[a-z]?`, `\p{L}\d`), before: isLetterOrDigit, starts: isRune("ABLKSE")},
	// a junction number in brackets: "(13)", "(8, 12)"
	{kind: SlotName, re: anchored(`\(\d{1,3}(?:,\s?\d{1,3})*\)`, ""), starts: isRune("(")},
	// a street: capitalised parts, the last ending like a street
	{kind: SlotName, re: anchored(`\p{Lu}[\p{L}]*(?:-[\p{L}]+)*(?:straße|strasse|str\.|allee|weg|platz|damm|ring|chaussee|ufer|gasse|steige|stieg|deich|kai)`, `\p{L}`),
		before: isLetter, starts: isUpper, accept: func(m string) bool { return !notStreets[m] && !laeufer.MatchString(m) }},
	// a hyphenated proper name: HH-Horn, Hamburg-Jenfeld, Klara-Zobel-Allee
	{kind: SlotName, re: anchored(`\p{Lu}[\p{L}]*(?:-\p{Lu}[\p{L}]*)+`, `\p{L}`), before: isLetter, starts: isUpper},
	{kind: SlotNumber, re: anchored(`\d+(?:,\d+)?`, `\p{L}\d`), before: isLetterOrDigit, starts: isDigit},
}

type span struct {
	start, end int
	kind       SlotKind
}

// matches are a shape's spans in text, in order, scanned as the platform's
// expression engine scans: from each position a match may start at, the
// first reading of the body the character after allows, the next scan
// from its end.
func (s shape) matches(text string) []span {
	var out []span
	for at := 0; at < len(text); {
		if s.before != nil && at > 0 {
			if r, _ := utf8.DecodeLastRuneInString(text[:at]); s.before(r) {
				_, n := utf8.DecodeRuneInString(text[at:])
				at += n
				continue
			}
		}
		var m []int
		if r, _ := utf8.DecodeRuneInString(text[at:]); s.starts(r) {
			m = s.re.FindStringSubmatchIndex(text[at:])
		}
		if m == nil {
			_, n := utf8.DecodeRuneInString(text[at:])
			at += n
			continue
		}
		end := at + m[3]
		if s.accept == nil || s.accept(text[at:end]) {
			out = append(out, span{at, end, s.kind})
		}
		at = end
	}
	return out
}

var word = regexp.MustCompile(`[\p{L}\d][\p{L}\d'.-]*`)

// joining is a word that says how two places lie to each other, with the
// space around it. "Quillfelder Höhe Ost" is a name, no place near "Ost".
var joining = regexp.MustCompile(`(?:^| (?:(?:in|auf) )?)(?:Richtung|Fahrtrichtung|Ri\.|zwischen|zw\.|bei|nach|Höhe) `)

var compass = regexp.MustCompile(`^(?:Nord|Süd|Ost|West)(?:[^\p{L}]|$)`)

// apart are the names in text[start:end], a name of a set: a row's place may
// be written with a joining word in it ("Celle Richtung Unna"), which
// is no part of a name and stays in the sentence to be translated. One inside
// an official name (officialSpans) is part of it.
func apart(text string, start, end int, official []span) []span {
	var out []span
	at := start
	for _, m := range joining.FindAllStringIndex(text[start:end], -1) {
		from, to := start+m[0], start+m[1]
		if strings.HasSuffix(text[:to], "Höhe ") && compass.MatchString(text[to:end]) {
			continue
		}
		if slices.ContainsFunc(official, func(o span) bool { return o.start < to && from < o.end }) {
			continue
		}
		if from > at {
			out = append(out, span{at, from, SlotName})
		}
		at = to
	}
	return append(out, span{at, end, SlotName})
}

// joinedPlaces are the towns whose official name has a joining word in it
// ("Bernau bei Berlin").
var joinedPlaces = func() []string {
	var out []string
	for name := range thePlaces {
		if joining.MatchString(name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}()

// officialSpans are the names of joinedPlaces in a text, each whole.
func officialSpans(text string) []span {
	if !joining.MatchString(text) {
		return nil
	}
	var out []span
	for _, name := range joinedPlaces {
		for from := 0; ; {
			i := strings.Index(text[from:], name)
			if i < 0 {
				break
			}
			start, end := from+i, from+i+len(name)
			before, _ := utf8.DecodeLastRuneInString(text[:start])
			after, _ := utf8.DecodeRuneInString(text[end:])
			if !isLetterOrDigit(before) && !isLetterOrDigit(after) {
				out = append(out, span{start, end, SlotName})
			}
			from = end
		}
	}
	return out
}

// registerSpans are the row's names in a sentence: the longest window of up
// to four words, capitalised, that the set holds, or the official name of a
// town that begins there and goes on longer (officialSpans).
func registerSpans(text string, names NameSet) []span {
	type w struct{ start, end int }
	var words []w
	for _, m := range word.FindAllStringIndex(text, -1) {
		words = append(words, w{m[0], m[0] + len(strings.TrimRight(text[m[0]:m[1]], "."))})
	}
	official := officialSpans(text)
	var out []span
	for i := 0; i < len(words); i++ {
		first := words[i]
		if r, _ := utf8.DecodeRuneInString(text[first.start:]); !unicode.IsUpper(r) {
			continue
		}
		end, held := first.start, 0
		for n := min(4, len(words)-i); n >= 1 && held == 0; n-- {
			if names[text[first.start:words[i+n-1].end]] {
				end, held = words[i+n-1].end, n
			}
		}
		o := slices.IndexFunc(official, func(o span) bool { return o.start == first.start && o.end > end })
		switch {
		case o >= 0:
			out = append(out, official[o])
			for i+1 < len(words) && words[i+1].start < official[o].end {
				i++
			}
		case held > 0:
			out = append(out, apart(text, first.start, end, official)...)
			i += held - 1
		}
	}
	return out
}

// Mask is the sentence with every name and value replaced by [1], [2], …
// in the order they occur: the row's names first (they win over a shape
// that would split them, "Bad Hersfeld"), then the shapes. A sentence with
// nothing to mask comes back unchanged with no slots.
func Mask(text string, names NameSet) Masked { return mask(text, names, nil) }

// MaskTerms is Mask with the safety glossary's words masked too, after the
// names and values (a name that holds one stays a name): each a term slot
// filled back with its pinned term (#105 B2). So is a word for workdays,
// which a machine makes the days most people work (SlotWorkdays).
func MaskTerms(text string, names NameSet) Masked {
	return mask(text, names, append(workdaySpans(text), theGlossary.termSpans(text)...))
}

func mask(text string, names NameSet, terms []span) Masked {
	var spans []span
	add := func(s span) {
		for _, b := range spans {
			if s.start < b.end && b.start < s.end {
				return
			}
		}
		spans = append(spans, s)
	}
	for _, s := range registerSpans(text, names) {
		add(s)
	}
	for _, sh := range shapes {
		for _, s := range sh.matches(text) {
			add(s)
		}
	}
	for _, s := range terms {
		add(s)
	}
	slices.SortStableFunc(spans, func(a, b span) int { return a.start - b.start })
	var out strings.Builder
	var slots []Slot
	last := 0
	for _, s := range spans {
		out.WriteString(text[last:s.start])
		slots = append(slots, Slot{Kind: s.kind, De: text[s.start:s.end]})
		out.WriteString("[" + strconv.Itoa(len(slots)) + "]")
		last = s.end
	}
	out.WriteString(text[last:])
	return Masked{Text: out.String(), Slots: slots}
}

var placeholder = regexp.MustCompile(`\[[` + jsSpaceClass + `]*(\d{1,3})[` + jsSpaceClass + `]*\]`)

// PlaceholdersIntact tells whether a translation of a sentence of n
// placeholders carries each of [1] to [n] exactly once and no other: the
// condition for storing it and for showing it at all.
func PlaceholdersIntact(text string, n int) bool {
	got := placeholder.FindAllStringSubmatch(text, -1)
	if len(got) != n {
		return false
	}
	seen := map[int]bool{}
	for _, m := range got {
		i, _ := strconv.Atoi(m[1])
		if i < 1 || i > n || seen[i] {
			return false
		}
		seen[i] = true
	}
	return true
}

// renderSlot is how a slot is written in a language: a name verbatim, a
// value in the language's numeric style.
func renderSlot(s Slot, lang string, p Pack) string {
	switch s.Kind {
	case SlotDateTime:
		if v, ok := parseDateTime(s.De); ok {
			return formatDateTime(p, v)
		}
		return s.De
	case SlotMeasure, SlotNumber:
		return formatMeasure(lang, s.De)
	case SlotWorkdays:
		all, _ := workdaysIn(lang)
		return all
	case SlotNoHolidays:
		_, but := workdaysIn(lang)
		return but
	case SlotTerm:
		if t, ok := termIn(s.De, lang); ok {
			return t
		}
	}
	return s.De
}

// Unmask is the translation with every placeholder filled back; false when
// a placeholder is missing, doubled or foreign, or the language has no
// pack.
func Unmask(translated string, slots []Slot, lang string) (string, bool) {
	p, ok := PackOf(lang)
	if !ok || !PlaceholdersIntact(translated, len(slots)) {
		return "", false
	}
	return placeholder.ReplaceAllStringFunc(translated, func(m string) string {
		i, _ := strconv.Atoi(placeholder.FindStringSubmatch(m)[1])
		return renderSlot(slots[i-1], lang, p)
	}), true
}
