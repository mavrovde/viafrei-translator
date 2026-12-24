package translation

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A Grouped is a masked sentence written with fewer placeholders than it
// holds, for a sentence the machine breaks in every form (#105 E1). A model
// copies one or two placeholders well and begins to drop them at three, so
// the sentence is asked again with a stretch or a span of time the template
// table has words for ("vom [2] bis [3]", "zwischen [1] und [2]") written as
// one placeholder and filled back with the table's words in the language,
// and neighbours ("[4] [5]", a list "[1], [2] und [3]") written as one. The
// sentence is never cut: a clause apart from its verb or its denial would
// say something else.
//
// Like a Form it is only the wire to the translator: the key and the row
// are the sentence's, and the answer read back (Read) is checked like any
// other.
type Grouped struct {
	// Text is what the machine is asked, its placeholders numbered from
	// [1] in the order they occur, and Slots how many it holds.
	Text  string
	Slots int
	// stands is what each placeholder of Text stands for, in the
	// sentence's own placeholders; capital whether the sentence begins
	// with a capital letter.
	stands  []string
	capital bool
}

var (
	// tight is what may stand between any two neighbours, and spaced what
	// may between two where the second is no number. A comma and a full
	// stop are neither: a clause may end there ("endet in [2], [3]
	// entfällt"). Nor is a dash between spaces, but from one date to
	// another (dateDash).
	tight    = regexp.MustCompile(`^[/+&–—-]?$`)
	spaced   = regexp.MustCompile(`^ (?:[/+&] )?$`)
	dateDash = regexp.MustCompile(`^ [–—-] $`)
	// nameList is a list written out to its last name, the only place where
	// a comma joins neighbours.
	nameList = regexp.MustCompile(`\[\d+\](?:, \[\d+\])+,? (?:und|oder|sowie|and|or) \[\d+\]`)
	// spanHole is a hole of a phrase, with its type or without.
	spanHole = regexp.MustCompile(`\{(\w+)(?::\w+)?\}`)
)

// spanWords is a phrase of the tables made of nothing but its holes and what
// joins them: its key and one wording of it. Its holes are dates and times,
// or, in a stretch, anything.
type spanWords struct {
	key, words string
	stretch    bool
}

// stretchKey is the key of a pack's words for a stretch, and stretchDe their
// German, which the template table reads word by word and does not hold.
const (
	stretchKey = "between"
	stretchDe  = "zwischen {a} und {b}"
)

// spansDe are the German spans of the tables, those of the most holes
// first.
var spansDe = func() []spanWords {
	var out []spanWords
	for _, c := range slices.Concat(roadText.compiled, thePhrases.phrases) {
		// "bis voraussichtlich" is no plain span: the table leaves the
		// "expected" out
		if len(c.holes) > 1 && !strings.Contains(c.de, "voraussichtlich") {
			out = append(out, spanWords{key: c.key, words: c.de})
		}
	}
	slices.SortStableFunc(out, func(a, b spanWords) int { return strings.Count(b.words, "{") - strings.Count(a.words, "{") })
	return append(out, spanWords{stretchKey, stretchDe, true})
}()

// wordsIn are the span's words in a language; empty when it has none.
func (s spanWords) wordsIn(lang string) string {
	if s.stretch {
		return roadText.packs[lang].Loc[s.key]
	}
	return thePhrases.words[lang][s.key]
}

// reading is one span as it is read in the language a model translates
// from and written in the one it translates into.
type reading struct {
	re      *regexp.Regexp
	into    string
	stretch bool
}

// readings are the spans of each pair of languages a model serves.
var readings = func() map[[2]string][]reading {
	out := map[[2]string][]reading{}
	for _, m := range Models {
		pair := [2]string{m.Src, m.Tgt}
		seen := map[string]bool{}
		for _, s := range spansDe {
			from, into := s.words, s.wordsIn(m.Tgt)
			if m.Src != "de" {
				from = s.wordsIn(m.Src)
			}
			if from == "" || into == "" || seen[from] {
				continue
			}
			seen[from] = true
			out[pair] = append(out[pair], reading{readSpan(from), into, s.stretch})
		}
	}
	return out
}()

// readSpan is a span's words as an expression, its first letter in either
// case, each hole a placeholder captured by the hole's name.
func readSpan(words string) *regexp.Regexp {
	var src strings.Builder
	if r, n := utf8.DecodeRuneInString(words); unicode.IsLetter(r) {
		src.WriteString(`\b[` + string(unicode.ToLower(r)) + string(unicode.ToUpper(r)) + `]`)
		words = words[n:]
	}
	last := 0
	for _, m := range spanHole.FindAllStringSubmatchIndex(words, -1) {
		src.WriteString(regexp.QuoteMeta(words[last:m[0]]))
		src.WriteString(`(?P<` + words[m[2]:m[3]] + `>\[\d{1,3}\])`)
		last = m[1]
	}
	src.WriteString(regexp.QuoteMeta(words[last:]))
	return regexp.MustCompile(src.String())
}

// Group is the masked sentence as the model m is asked for it with what
// belongs together as one placeholder; kinds are what its placeholders
// stand for.
func Group(masked string, kinds []SlotKind, m Model) Grouped {
	p := Grouped{Text: masked}
	first, _ := utf8.DecodeRuneInString(masked)
	p.capital = unicode.IsUpper(first)
	p = p.regroup(placeholder.FindAllStringIndex(p.Text, -1), func(one string) string { return one })
	for _, r := range readings[[2]string{m.Src, m.Tgt}] {
		p = p.regroup(r.re.FindAllStringIndex(p.Text, -1), func(found string) string { return p.spanned(r, found, kinds) })
	}
	return p.neighbours(kinds)
}

// kindOf is what a placeholder of the text stands for; empty when it stands
// for more than one of the sentence's.
func (p Grouped) kindOf(one string, kinds []SlotKind) SlotKind {
	for i, k := range kinds {
		if p.fill(one) == "["+strconv.Itoa(i+1)+"]" {
			return k
		}
	}
	return ""
}

// neighbours is the text with neighbouring placeholders as one. A number
// after a space is no neighbour, for it counts the word that follows ("[1]
// [2] Fahrstreifen gesperrt").
func (p Grouped) neighbours(kinds []SlotKind) Grouped {
	lists := nameList.FindAllStringIndex(p.Text, -1)
	kind := func(m []int) SlotKind { return p.kindOf(p.Text[m[0]:m[1]], kinds) }
	joined := func(a, b []int) bool {
		gap := p.Text[a[1]:b[0]]
		switch {
		case tight.MatchString(gap):
			return true
		case spaced.MatchString(gap):
			return kind(b) != SlotNumber
		case dateDash.MatchString(gap):
			return kind(a) == SlotDateTime && kind(b) == SlotDateTime
		}
		return gap == ", " && kind(a) == SlotName && kind(b) == SlotName &&
			slices.ContainsFunc(lists, func(l []int) bool { return l[0] <= a[0] && b[1] <= l[1] })
	}
	var runs [][]int
	var before []int
	for _, m := range placeholder.FindAllStringIndex(p.Text, -1) {
		if before != nil && joined(before, m) {
			runs[len(runs)-1][1] = m[1]
		} else {
			runs = append(runs, slices.Clone(m))
		}
		before = m
	}
	return p.regroup(runs, p.fill)
}

// spanned is what a span found in the text stands for: its words in the
// language it is translated into; empty when a hole that takes a date holds
// something else.
func (p Grouped) spanned(r reading, found string, kinds []SlotKind) string {
	m := r.re.FindStringSubmatch(found)
	ok := true
	out := spanHole.ReplaceAllStringFunc(r.into, func(h string) string {
		one := m[r.re.SubexpIndex(strings.Trim(h, "{}"))]
		ok = ok && (r.stretch || p.kindOf(one, kinds) == SlotDateTime)
		return p.fill(one)
	})
	if !ok {
		return ""
	}
	return out
}

// regroup is the text with each piece of its text at the places found
// written as one placeholder that stands for what as says of it, a piece as
// says nothing of left as it is, and every placeholder numbered anew.
func (p Grouped) regroup(found [][]int, as func(string) string) Grouped {
	out := p
	out.stands = nil
	var text strings.Builder
	rest := func(s string) {
		text.WriteString(placeholder.ReplaceAllStringFunc(s, func(one string) string { return out.stand(p.fill(one)) }))
	}
	last := 0
	for _, m := range found {
		stand := as(p.Text[m[0]:m[1]])
		if stand == "" {
			continue
		}
		rest(p.Text[last:m[0]])
		text.WriteString(out.stand(stand))
		last = m[1]
	}
	rest(p.Text[last:])
	out.Text, out.Slots = text.String(), len(out.stands)
	return out
}

// stand is the text's next placeholder, standing for what.
func (p *Grouped) stand(what string) string {
	p.stands = append(p.stands, what)
	return "[" + strconv.Itoa(len(p.stands)) + "]"
}

// fill is a text of its placeholders in those they stand for.
func (p Grouped) fill(text string) string {
	if p.stands == nil {
		return text
	}
	return placeholder.ReplaceAllStringFunc(text, func(one string) string { return p.stands[number(placeholder, one)-1] })
}

// HasWord tells whether a masked text holds a letter outside its
// placeholders.
func HasWord(masked string) bool { return !wordless(masked) }

// Read is the sentence's translation from the machine's answer to the
// grouped text, in the sentence's placeholders again; false when the answer
// does not carry each placeholder asked exactly once. A full stop the
// machine adds at the end and a capital it adds at the beginning are taken
// back.
func (p Grouped) Read(answer string) (string, bool) {
	a := strings.TrimSpace(answer)
	if !PlaceholdersIntact(a, p.Slots) {
		return "", false
	}
	if !strings.HasSuffix(p.Text, ".") {
		a = strings.TrimSuffix(a, ".")
	}
	if first, _ := utf8.DecodeRuneInString(p.Text); unicode.IsLower(first) {
		a = lowerFirst(a)
	}
	a = p.fill(a)
	if p.capital {
		first, n := utf8.DecodeRuneInString(a)
		a = string(unicode.ToUpper(first)) + a[n:]
	}
	return a, true
}

// lowerFirst is the text with its first letter in lower case, unless the
// letter after it is a capital too or none follows ("EU", "I").
func lowerFirst(s string) string {
	first, n := utf8.DecodeRuneInString(s)
	if next, _ := utf8.DecodeRuneInString(s[n:]); !unicode.IsUpper(first) || !unicode.IsLower(next) {
		return s
	}
	return string(unicode.ToLower(first)) + s[n:]
}
