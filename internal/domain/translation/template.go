package translation

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// The template table, the platform's first step: a sentence the table
// reads whole (an optional location of names around connectors, then
// nothing but phrases of the table) is translated from it, names kept
// German, values in the page's numbers, and never sent to the machine
// translation. One clause the table does not hold and the sentence is a
// miss, masked and keyed instead.

// renderValue is one value of a phrase in the page's numbers; false when
// it does not read as its type.
func renderValue(typ, raw, lang string, p Pack) (string, bool) {
	switch typ {
	case "DT":
		v, ok := parseDateTime(raw)
		if !ok {
			return "", false
		}
		return formatDateTime(p, v), true
	case "TIME":
		v, ok := parseDateTime(raw)
		if !ok || v.time == nil {
			return "", false
		}
		if v.approx {
			return p.Approx + " " + formatTime(*v.time), true
		}
		return formatTime(*v.time), true
	}
	return formatMeasure(lang, raw), true
}

// fill puts the values into a pack string's {name} holes (the tables are
// held at load to name only holes their patterns have).
func fill(template string, values map[string]string) string {
	return fillHole.ReplaceAllStringFunc(template, func(m string) string { return values[m[1:len(m)-1]] })
}

// translatePhrase is a whole clause as one phrase of the table; false when
// none reads it.
func translatePhrase(clause, lang string, p Pack) (string, bool) {
	return matchPhrase(roadText.compiled, p.Phrases, jsTrim(clause), lang, p)
}

// matchPhrase is a text as one of the phrases, in words, its values in the
// page's numbers; false when none of them reads it or words has it not.
func matchPhrase(phrases []compiled, words map[string]string, text, lang string, p Pack) (string, bool) {
	for _, c := range phrases {
		if !c.mayMatch(text) {
			continue
		}
		values, ok := c.read(text, lang, p)
		if words, there := words[c.key]; ok && there {
			return fill(words, values), true
		}
	}
	return "", false
}

// read are the pattern's values in text, in the page's numbers; false when it
// does not read the text or a value is none.
func (c compiled) read(text, lang string, p Pack) (map[string]string, bool) {
	m := c.re.FindStringSubmatchIndex(text)
	if m == nil {
		return nil, false
	}
	values := map[string]string{}
	for _, h := range c.holes {
		i := c.re.SubexpIndex(h[0])
		raw := ""
		if m[2*i] >= 0 {
			raw = text[m[2*i]:m[2*i+1]]
		}
		v, ok := renderValue(h[1], raw, lang, p)
		if !ok {
			return nil, false
		}
		values[h[0]] = v
	}
	return values, true
}

// splitClauses are a sentence's clauses: split at ", " outside brackets.
func splitClauses(sentence string) []string {
	var out []string
	depth := 0
	var cur strings.Builder
	for i := 0; i < len(sentence); i++ {
		ch := sentence[i]
		if ch == '(' {
			depth++
		}
		if ch == ')' {
			depth = max(0, depth-1)
		}
		if ch == ',' && depth == 0 && i+1 < len(sentence) && sentence[i+1] == ' ' {
			if t := jsTrim(cur.String()); t != "" {
				out = append(out, t)
			}
			cur.Reset()
			i++
			continue
		}
		cur.WriteByte(ch)
	}
	if t := jsTrim(cur.String()); t != "" {
		out = append(out, t)
	}
	return out
}

// phrasesFrom are the clauses as phrases (a phrase may span up to three
// clauses, its own commas); false when one is none.
func phrasesFrom(clauses []string, lang string, p Pack) ([]string, bool) {
	var out []string
	for i := 0; i < len(clauses); {
		hit, next := "", 0
		for j := min(len(clauses), i+3); j > i; j-- {
			if t, ok := translatePhrase(strings.Join(clauses[i:j], ", "), lang, p); ok {
				hit, next = t, j
				break
			}
		}
		if next == 0 {
			return nil, false
		}
		out = append(out, hit)
		i = next
	}
	return out, true
}

func startsWith(w []string, at int, words []string) bool {
	if at+len(words) > len(w) {
		return false
	}
	return slices.Equal(w[at:at+len(words)], words)
}

func findConnector(cs []connector, w []string, at int) (connector, bool) {
	for _, c := range cs {
		if startsWith(w, at, c.words) {
			return c, true
		}
	}
	return connector{}, false
}

func isConnectorAt(w []string, at int) bool {
	if at < len(w) && (w[at] == "zwischen" || w[at] == "und" || w[at] == "bis") {
		return true
	}
	_, pre := findConnector(roadText.prefix, w, at)
	_, alone := findConnector(roadText.alone, w, at)
	return pre || alone
}

func isNameToken(t string) bool {
	r, _ := utf8.DecodeRuneInString(t)
	return (unicode.IsUpper(r) || (r >= '0' && r <= '9') || r == '(') && !roadText.phraseWords[strings.ToLower(t)]
}

// nameRun is a run of name tokens from at (particles only between two
// names); false when there is none.
func nameRun(w []string, at int) (string, int, bool) {
	i := at
	var got []string
	for i < len(w) {
		t := w[i]
		if isConnectorAt(w, i) {
			break
		}
		if isNameToken(t) {
			got = append(got, t)
			i++
			continue
		}
		if roadText.particles[t] && len(got) > 0 && i+1 < len(w) && isNameToken(w[i+1]) && !isConnectorAt(w, i+1) {
			got = append(got, t)
			i++
			continue
		}
		break
	}
	if len(got) == 0 {
		return "", 0, false
	}
	return strings.Join(got, " "), i, true
}

// slotAt is a slot's filler: a name, or a connector with its name.
func slotAt(w []string, at int, p Pack) (string, int, bool) {
	if c, ok := findConnector(roadText.prefix, w, at); ok {
		x, next, ok := nameRun(w, at+len(c.words))
		if !ok {
			return "", 0, false
		}
		return fill(p.Loc[c.key], map[string]string{"x": x}), next, true
	}
	return nameRun(w, at)
}

// locationSegment is one comma-free segment of a location in the pack's
// words (it holds a word: splitClauses gives no empty one); false when a
// word in it is neither a name nor a connector.
func locationSegment(segment string, p Pack) (string, bool) {
	var w []string
	for x := range strings.SplitSeq(segment, " ") {
		if x != "" {
			w = append(w, x)
		}
	}
	var out []string
	for i := 0; i < len(w); {
		say, next, ok := locationPart(w, i, p)
		if !ok {
			return "", false
		}
		out = append(out, say)
		i = next
	}
	return strings.Join(out, " "), true
}

// locationPart is the part of a location that begins at word i, in the pack's
// words, and the word after it: a connector alone, "zwischen" with two names, a
// connector with its name, or a name with or without "bis" and another.
func locationPart(w []string, i int, p Pack) (string, int, bool) {
	if c, ok := findConnector(roadText.alone, w, i); ok {
		return p.Loc[c.key], i + len(c.words), true
	}
	if w[i] == "zwischen" {
		a, an, ok := slotAt(w, i+1, p)
		if !ok || an >= len(w) || w[an] != "und" {
			return "", 0, false
		}
		b, bn, ok := slotAt(w, an+1, p)
		return fill(p.Loc["between"], map[string]string{"a": a, "b": b}), bn, ok
	}
	if c, ok := findConnector(roadText.prefix, w, i); ok {
		var x string
		var next int
		if c.key == "toward" || c.key == "at" {
			x, next, ok = slotAt(w, i+len(c.words), p)
		} else {
			x, next, ok = nameRun(w, i+len(c.words))
		}
		return fill(p.Loc[c.key], map[string]string{"x": x}), next, ok
	}
	a, an, ok := nameRun(w, i)
	if !ok || an >= len(w) || w[an] != "bis" {
		return a, an, ok
	}
	b, bn, ok := nameRun(w, an+1)
	return fill(p.Loc["stretch"], map[string]string{"a": a, "b": b}), bn, ok
}

// translateLocation is a location (segments separated by commas) in the
// pack's words; false when one is not.
func translateLocation(location string, p Pack) (string, bool) {
	var out []string
	for _, s := range splitClauses(location) {
		t, ok := locationSegment(s, p)
		if !ok {
			return "", false
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return "", false
	}
	return strings.Join(out, ", "), true
}

// capitalise is the text with its first character a capital, as the
// language writes one.
func capitalise(s string, p Pack) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return cases.Upper(language.Make(p.Intl)).String(string(r)) + s[n:]
}

var stop = regexp.MustCompile(`[.!]$`)

// TemplateOf is one sentence by the table; false when the table does not
// read it whole. A final "." or "!" ends the sentence, unless it is a
// date's own ("bis 12.10."): both readings are tried.
func TemplateOf(sentence, lang string) (string, bool) {
	p, ok := PackOf(lang)
	if !ok {
		return "", false
	}
	s := jsTrim(sentence)
	type reading struct{ body, stop string }
	readings := []reading{{s, ""}}
	if stop.MatchString(s) {
		readings = []reading{{jsTrim(s[:len(s)-1]), s[len(s)-1:]}, {s, ""}}
	}
	for _, r := range readings {
		if t, ok := sentenceBody(r.body, lang, p); ok {
			return t + r.stop, true
		}
	}
	return "", false
}

// sentenceBody is a sentence without its stop by the table: the location
// the longest prefix that parses as names and connectors, ending where the
// first phrase begins (inside a clause or at a clause's boundary), every
// clause after it a phrase.
func sentenceBody(body, lang string, p Pack) (string, bool) {
	clauses := splitClauses(body)
	for k, clause := range clauses {
		// each split of the clause at a space, as offsets: the head and the
		// tail are slices of it, never joined anew per split (a clause of a
		// thousand words was quadratic, #105)
		at := 0
		for i := 0; at >= 0; i++ {
			var head, tail string
			head, tail, at = splitAt(clause, i, at)
			phrases, ok := phrasesFrom(append([]string{tail}, clauses[k+1:]...), lang, p)
			if !ok {
				continue
			}
			if say, ok := locatedPhrases(clauses[:k], head, phrases, p); ok {
				return say, true
			}
		}
	}
	// a sentence that is a location alone: read when it parses and says at
	// least one connector; a run of names alone is left to the machine
	// translation
	if l, ok := translateLocation(body, p); ok && l != body {
		return l, true
	}
	return "", false
}

// splitAt is split i of a clause, before its first word (0) or at the space at
// offset at, and the offset of the next space; -1 when none follows.
func splitAt(clause string, i, at int) (head, tail string, next int) {
	tail, begin := clause, 0
	if i > 0 {
		head, tail, begin = clause[:at], clause[at+1:], at+1
	}
	if next = strings.IndexByte(tail, ' '); next >= 0 {
		next += begin
	}
	return head, tail, next
}

// locatedPhrases are phrases behind the location before them, the clauses and
// the head of the phrases' own; false when that is no location.
func locatedPhrases(before []string, head string, phrases []string, p Pack) (string, bool) {
	// the German's own colon after the location ("A7 Bad
	// Hersfeld: Stau") is the one the join writes, never a second
	head = strings.TrimRight(head, ":")
	loc := slices.Clone(before)
	if head != "" {
		loc = append(loc, head)
	}
	locText := strings.Join(loc, ", ")
	if locText == "" {
		return capitalise(strings.Join(phrases, ", "), p), true
	}
	l, ok := translateLocation(locText, p)
	return l + ": " + strings.Join(phrases, ", "), ok
}
