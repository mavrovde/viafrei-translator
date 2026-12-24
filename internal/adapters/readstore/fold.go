package readstore

import (
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// diacritics is a new chain per call: a transform.Chain keeps its buffers in
// itself, so one shared by concurrent callers would mix their names.
func diacritics() transform.Transformer {
	return transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
}

// NameFold is the search form of a name the database keeps in its name_norm
// column: lower case, ß as ss, every diacritic dropped (ä → a), every run of
// other characters one space. The same function as in viafrei-api
// (internal/domain/places), which needs it for its own search.
func NameFold(s string) string {
	s = strings.ReplaceAll(strings.ToLower(s), "ß", "ss")
	s, _, _ = transform.String(diacritics(), s)
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}
