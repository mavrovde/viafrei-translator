package translation

import (
	"slices"
	"testing"
)

var (
	deEn = Models["opus-mt-de-en"]
	deUk = Models["opus-mt-de-uk"]
	enTr = Models["opus-mt-tc-big-en-tr"]
)

// TestAGroupedSentenceHoldsFewerPlaceholders (#105 E1): what belongs together is
// one placeholder for the machine and is filled back in the sentence's own,
// a span of the table in the language's words.
func TestAGroupedSentenceHoldsFewerPlaceholders(t *testing.T) {
	const n, d, num = SlotName, SlotDateTime, SlotNumber
	for _, k := range []struct {
		name, masked string
		kinds        []SlotKind
		m            Model
		asked        string
		answer, want string
	}{
		{"from a date to a date", "Die [1] wird vom [2] bis [3] gesperrt.", []SlotKind{n, d, d}, deEn,
			"Die [1] wird [2] gesperrt.", "The [1] will be closed [2].", "The [1] will be closed from [2] to [3]."},
		{"in another language", "Die [1] wird vom [2] bis zum [3] gesperrt.", []SlotKind{n, d, d}, deUk,
			"Die [1] wird [2] gesperrt.", "[1] закрито [2].", "[1] закрито з [2] до [3]."},
		{"a day and its hours", "Halt entfällt am [1] von [2] bis [3].", []SlotKind{d, d, d}, deEn,
			"Halt entfällt [1].", "Stop cancelled [1].", "Stop cancelled [1], [2]–[3]."},
		{"from the pivot's English", "The [1] will be closed from [2] to [3].", []SlotKind{n, d, d}, enTr,
			"The [1] will be closed [2].", "[1], [2] kapatılacak.", "[1], [2] ile [3] arasında kapatılacak."},
		{"a stretch at the beginning", "Zwischen [1] und [2] kommt es an der [3] zu Lärm.", []SlotKind{n, n, n}, deEn,
			"[1] kommt es an der [2] zu Lärm.", "[1] there is noise at the [2].", "Between [1] and [2] there is noise at the [3]."},
		{"a stretch the machine puts at the end", "Zwischen [1] und [2] ruht die Linie [3].", []SlotKind{n, n, n}, deEn,
			"[1] ruht die Linie [2].", "The line [2] is at rest [1].", "The line [3] is at rest between [1] and [2]."},
		{"names are no span of time", "Busse von [1] bis [2] halten in [3].", []SlotKind{n, n, n}, deEn,
			"Busse von [1] bis [2] halten in [3].", "Buses from [1] to [2] stop in [3].", "Buses from [1] to [2] stop in [3]."},
		{"a word that ends like a span's", "Davon [1] bis [2] in [3].", []SlotKind{d, d, n}, deEn,
			"Davon [1] bis [2] in [3].", "Of it [1] to [2] in [3].", "Of it [1] to [2] in [3]."},
		{"a list of names", "In [1], [2] und [3] entfällt der Halt.", []SlotKind{n, n, n}, deEn,
			"In [1] und [2] entfällt der Halt.", "In [1] and [2] the stop is cancelled.", "In [1], [2] and [3] the stop is cancelled."},
		{"a comma that ends a clause", "Die Linie [1] endet in [2], [3] entfällt.", []SlotKind{n, n, n}, deEn,
			"Die Linie [1] endet in [2], [3] entfällt.", "Line [1] ends in [2], [3] is cancelled.", "Line [1] ends in [2], [3] is cancelled."},
		{"a full stop, a slash and a dash between spaces", "Linie [1] - [2]. [3].[4] zu", []SlotKind{n, n, n, n}, deEn,
			"Linie [1] - [2]. [3].[4] zu", "Line [1] - [2]. [3].[4] shut", "Line [1] - [2]. [3].[4] shut"},
		{"a dash from a date to a date", "Linie [1]: [2] - [3] / [4] zu", []SlotKind{n, d, d, n}, deEn,
			"Linie [1]: [2] zu", "Line [1]: [2] shut", "Line [1]: [2] - [3] / [4] shut"},
		{"a list of dates", "Am [1], [2] und [3] zu", []SlotKind{d, d, d}, deEn,
			"Am [1], [2] und [3] zu", "On [1], [2] and [3] shut", "On [1], [2] and [3] shut"},
		{"an expected end", "Die [1] ist von [2] bis voraussichtlich [3] zu.", []SlotKind{n, d, d}, deEn,
			"Die [1] ist von [2] bis voraussichtlich [3] zu.", "The [1] is shut from [2] to probably [3].", "The [1] is shut from [2] to probably [3]."},
		{"a number counts the word after it", "Auf der [1], [2] Fahrstreifen frei, [3] km/h", []SlotKind{n, num, num}, deEn,
			"Auf der [1], [2] Fahrstreifen frei, [3] km/h", "On the [1], [2] lanes free, [3] km/h", "On the [1], [2] lanes free, [3] km/h"},
		{"a number without a space", "Hotline [1]-[2]/[3] der Stadt", []SlotKind{num, num, num}, deEn,
			"Hotline [1] der Stadt", "City hotline [1]", "City hotline [1]-[2]/[3]"},
		{"a span and its neighbours", "[1] [2] zwischen [3] und [4] gesperrt", []SlotKind{n, n, n, n}, deEn,
			"[1] gesperrt", "[1] closed.", "[1] [2] between [3] and [4] closed"},
	} {
		p := Group(k.masked, k.kinds, k.m)
		if p.Text != k.asked {
			t.Errorf("%s: asked %q, want %q", k.name, p.Text, k.asked)
			continue
		}
		if got, ok := p.Read(k.answer); !ok || got != k.want || !PlaceholdersIntact(got, len(k.kinds)) {
			t.Errorf("%s: %v %q, want %q", k.name, ok, got, k.want)
		}
	}
}

// TestAnAnswerIsReadBackInTheSentencesPlaceholders: what the machine adds
// is taken back, and an answer that drops, doubles or invents a placeholder
// of the text asked is no translation.
func TestAnAnswerIsReadBackInTheSentencesPlaceholders(t *testing.T) {
	p := Group("ab [1] ist die [2] an [3] [4] zu", []SlotKind{SlotDateTime, SlotName, SlotName, SlotName}, deEn)
	if p.Text != "ab [1] ist die [2] an [3] zu" || p.Slots != 3 {
		t.Fatalf("asked %+v", p)
	}
	const want = "from [1] the [2] at [3] [4] is closed"
	if got, ok := p.Read(" From [1] the [2] at [3] is closed. "); !ok || got != want {
		t.Errorf("read %v %q, want %q", ok, got, want)
	}
	for _, broken := range []string{"Closed.", "From [1] the [2].", "From [1] the [2] at [3] and [3].", "From [1] the [2] at [4].", "From [1] the [2] at 3]."} {
		if got, ok := p.Read(broken); ok {
			t.Errorf("%q read as %q", broken, got)
		}
	}
	for in, out := range map[string]string{"The bus": "the bus", "EU [1]": "EU [1]", "I go": "I go", "[1] The": "[1] The", "Über": "über", "": ""} {
		if got := lowerFirst(in); got != out {
			t.Errorf("%q in lower case %q, want %q", in, got, out)
		}
	}
}

// TestAClauseIsNeverTakenApart (#105 E1): a sentence whose verb or whose
// "nicht" stands behind a sign is asked whole, every word of it in place.
func TestAClauseIsNeverTakenApart(t *testing.T) {
	for _, masked := range []string{
		"Die Linie [1] fährt die Halte [2] (Nord), [3] (Tor) und [4] nicht an.",
		"Die Linie [1] wird ab [2], wie am [3] gemeldet, umgeleitet.",
		"Die Linie [1] hält an [2] - nicht an [3].",
		"Die Linie [1] hält an [2]; Halt [3] und Markt [4] entfallen.",
	} {
		if p := Group(masked, []SlotKind{SlotName, SlotName, SlotName, SlotName}, deEn); p.Text != masked {
			t.Errorf("%q asked as %q", masked, p.Text)
		}
	}
}

// TestEveryModelReadsSpans: every pair of languages a model serves has the
// words for a stretch and for a span of time.
func TestEveryModelReadsSpans(t *testing.T) {
	for name, m := range Models {
		r := readings[[2]string{m.Src, m.Tgt}]
		if !slices.ContainsFunc(r, func(r reading) bool { return r.stretch }) || !slices.ContainsFunc(r, func(r reading) bool { return !r.stretch }) {
			t.Errorf("%s: %d spans, a kind of them missing", name, len(r))
		}
	}
	if (spanWords{key: "none"}).wordsIn("en") != "" {
		t.Error("words for no span")
	}
}

// TestAMaskedTextTellsItsKindsAndItsWords: the kinds of its slots in their
// order, and whether a letter is left outside them.
func TestAMaskedTextTellsItsKindsAndItsWords(t *testing.T) {
	m := Masked{Text: "[1]: [2]", Slots: []Slot{{Kind: SlotName}, {Kind: SlotDateTime}}}
	if got := m.Kinds(); !slices.Equal(got, []SlotKind{SlotName, SlotDateTime}) || (Masked{}).Kinds() != nil {
		t.Errorf("kinds %v", got)
	}
	if HasWord(m.Text) || !HasWord("ab [1]") {
		t.Error("a word is found where none is, or missed")
	}
}
