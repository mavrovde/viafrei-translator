package translation

import (
	"regexp"
	"strconv"
)

// A Form is how a masked sentence's placeholders are written on their way
// to the machine and read back from its answer (#105 E1). The masked text,
// its key and every cached row keep the bracket form, [1] to [n]: a form is
// only the wire between the fill and the translator, written by Encode and
// read back into brackets by Decode before the answer is checked
// (PlaceholdersIntact), so a row is stored exactly as before, whichever form
// carried it.
//
// Why more than one: an Opus-MT model drops, doubles or half-writes a
// bracket token it does not copy well ("[5]" coming back as "5]" or not at
// all), and which token a model copies depends on the model and the
// sentence. Measured on 215 masked transit-alert sentences (2026-12-21, the
// pinned int8 models): brackets alone were refused 63 times by de-hr, 47 by
// de-lt and 32 by de-fr; asking again in the curly form, then the X form,
// only for the refused ones, left 12, 9 and 9. The hash form came later: of 74
// message sentences the three before it left (2026-12-24, all pairs) it
// carried 39, the most of thirteen forms tried.
type Form struct {
	// Name is the form's name in the fill's counts: brackets, curly, x, hash.
	Name  string
	write func(n int) string
	read  *regexp.Regexp
}

// Forms are the placeholder forms in the order the fill tries them: the
// brackets first, so a sentence the machine already answered in brackets is
// asked exactly as before.
var Forms = []Form{
	{Name: "brackets", write: func(n int) string { return "[" + strconv.Itoa(n) + "]" }, read: placeholder},
	{Name: "curly", write: func(n int) string { return "{" + strconv.Itoa(n) + "}" }, read: regexp.MustCompile(`\{[` + jsSpaceClass + `]*(\d{1,3})[` + jsSpaceClass + `]*\}`)},
	{Name: "x", write: func(n int) string { return "X" + strconv.Itoa(n) }, read: regexp.MustCompile(`\bX(\d{1,3})\b`)},
	{Name: "hash", write: func(n int) string { return "#" + strconv.Itoa(n) }, read: regexp.MustCompile(`#[` + jsSpaceClass + `]*(\d{1,3})\b`)},
}

// Fits tells whether masked can be sent in the form: the brackets always;
// another form only when masked holds nothing its reading would take for a
// placeholder (a line named X77, a brace of the publisher's), which would
// otherwise come back as a placeholder the sentence never had, and when
// its own writing reads back exactly as the brackets: a placeholder the
// form would weld to the text beside it ("Linie[1]" written "LinieX1",
// "[1]5" written "X15") is lost or read as another number, so such a
// sentence is never sent in that form.
func (f Form) Fits(masked string) bool {
	return f.read == placeholder || !f.read.MatchString(masked) && f.Decode(f.Encode(masked)) == Forms[0].Encode(masked)
}

// Encode writes masked's bracket placeholders in the form.
func (f Form) Encode(masked string) string {
	return placeholder.ReplaceAllStringFunc(masked, func(p string) string {
		return f.write(number(placeholder, p))
	})
}

// Decode reads the form's placeholders in a translation back as brackets;
// anything else is left as the machine wrote it, so a dropped, doubled or
// foreign placeholder still fails PlaceholdersIntact.
func (f Form) Decode(translated string) string {
	return f.read.ReplaceAllStringFunc(translated, func(p string) string {
		return "[" + strconv.Itoa(number(f.read, p)) + "]"
	})
}

// number is the placeholder number a match of re holds (at most three
// digits, so it always parses).
func number(re *regexp.Regexp, match string) int {
	n, _ := strconv.Atoi(re.FindStringSubmatch(match)[1])
	return n
}
