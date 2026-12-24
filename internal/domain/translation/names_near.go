package translation

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The names near a text's own point: the streets and quarters a text names
// with no word before them that says so ("Reeperbahn", "in Eimsbüttel") are
// known only by looking them up. The background fill does, once for a
// sentence it asks the machine for, never an answer: the sentence's key and
// its row stay as they are, and the row's text holds the names as published.

// NameCandidates are the parts of a masked text that may be the name of a
// street or a quarter: up to four words from a capitalised one to a
// capitalised one or a number, no placeholder and no break in between, each
// once. A word that is no name (notNames), that names no place, that says a closure or that stands in the
// safety glossary is none.
func NameCandidates(masked string) []string {
	ws := word.FindAllStringIndex(masked, -1)
	var out []string
	for i, first := range ws {
		if !startsName(masked[first[0]:]) {
			continue
		}
		for _, last := range ws[i:min(i+4, len(ws))] {
			c := strings.TrimRight(masked[first[0]:last[1]], ".")
			if strings.ContainsAny(c, "[],;:()/") {
				break
			}
			if r, _ := utf8.DecodeRuneInString(masked[last[0]:]); !unicode.IsUpper(r) && !unicode.IsDigit(r) ||
				noStop.MatchString(c) || notNames[c] || saysMore(c) || slices.Contains(out, c) {
				continue
			}
			out = append(out, c)
		}
	}
	return out
}

func startsName(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsUpper(r)
}

// MaskNames is a masked text of n placeholders with the names in it replaced
// too, by [n+1], [n+2], ... in the order they occur, and those names; at most
// as many as a sentence may carry (MaxSlots).
func MaskNames(masked string, names NameSet, n int) (string, []string) {
	var out strings.Builder
	var given []string
	last := 0
	for _, s := range registerSpans(masked, names) {
		if n+len(given) == MaxSlots {
			break
		}
		given = append(given, masked[s.start:s.end])
		out.WriteString(masked[last:s.start] + "[" + strconv.Itoa(n+len(given)) + "]")
		last = s.end
	}
	return out.String() + masked[last:], given
}

// FillNames is a translation of a text of n placeholders and the names given
// (MaskNames) with these filled back.
func FillNames(text string, n int, given []string) string {
	return placeholder.ReplaceAllStringFunc(text, func(one string) string {
		if i := number(placeholder, one); i > n && i <= n+len(given) {
			return given[i-n-1]
		}
		return one
	})
}
