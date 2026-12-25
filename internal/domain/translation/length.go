package translation

import (
	"strings"
	"unicode/utf8"
)

// Length is how long a translation may be: Factor times its German text and
// Extra characters more, which leave a word or two their room. A longer one is
// no translation: the machine repeated itself, or wrote a sentence of its own
// for a short note. Factor 0: any length.
type Length struct {
	Factor float64
	Extra  int
}

// TooLong tells whether text is longer than a translation of de may be. The
// placeholders count in neither, both masked alike.
func (l Length) TooLong(de, text string) bool {
	if l.Factor == 0 {
		return false
	}
	most := int(l.Factor*float64(wordsLen(de))) + l.Extra
	// no text has more characters than bytes: most are told by that alone
	return len(text) > most && wordsLen(text) > most
}

// wordsLen is the characters of a text without its placeholders and the space
// around it.
func wordsLen(s string) int {
	if strings.Contains(s, "[") {
		s = placeholder.ReplaceAllString(s, "")
	}
	return utf8.RuneCountInString(strings.TrimSpace(s))
}
