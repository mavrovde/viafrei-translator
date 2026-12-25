// Package translation is the machine translation of a provider message's
// German text into a page language, as the platform's sentence planner
// makes it, so the API and the platform read and write the same rows of
// the translation cache: the split into sentences, the template table, the
// masking of names and values, the cache key, the models that serve each
// language, the unmasking, and the rule that decides whether a translation
// may be shown.
//
// A message is split into its sentences. A sentence the template table
// reads whole is translated from it; every other one is masked (its names
// and values become [1], [2], …), keyed by the SHA-256 of the masked
// sentence, and read from the translation cache under the language and the
// model value of the language's route: the very rows the platform keys. A
// message whose every sentence is held is answered translated, the cached
// text's placeholders filled back with the names verbatim and the values
// in the page's numbers; one that misses a sentence is answered in its
// German original, its missing sentences handed to a background fill that
// asks the self-hosted translator, never on the answer's path. A cached or
// a fresh translation is used only when it carries each placeholder of its
// sentence exactly once.
package translation

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Model is one pinned translation model: its revision, the language it
// translates from and the one it translates into.
type Model struct {
	Revision string
	Src, Tgt string
}

// intoEnglish is the first step of every route through English.
const intoEnglish = "opus-mt-de-en"

// Models are the translator's pinned models by their short name, the
// models the platform's translator image is built from.
var Models = map[string]Model{
	intoEnglish:            {Revision: "1a922f3b32a8e809e17a47d4b32142d8105924e5", Src: "de", Tgt: "en"},
	"opus-mt-de-pl":        {Revision: "039c47d0cb7563cd885a1e9d79aa28ada0bae34a", Src: "de", Tgt: "pl"},
	"opus-mt-de-nl":        {Revision: "cff6d195ed0708e0ca965c4401372af990462e82", Src: "de", Tgt: "nl"},
	"opus-mt-en-ru":        {Revision: "bb09c99d180016eac6819df3dae68edb1690fdee", Src: "en", Tgt: "ru"},
	"opus-mt-tc-big-en-tr": {Revision: "e539fc16a8a1a0ea5950eb339b595bfcce990e90", Src: "en", Tgt: "tr"},
	"opus-mt-de-bg":        {Revision: "44d6eebfb313a15614b4885c11b46b4d4c9f822d", Src: "de", Tgt: "bg"},
	"opus-mt-de-cs":        {Revision: "017f7b89949eaa566cdc88fe07477d9e50070b1d", Src: "de", Tgt: "cs"},
	"opus-mt-de-da":        {Revision: "4f9dbae7897032895de6aee3b9dee0da4d15d117", Src: "de", Tgt: "da"},
	"opus-mt-de-el":        {Revision: "d18aca3b8bd32e5b2986ffa8cb7d984b3e833d7c", Src: "de", Tgt: "el"},
	"opus-mt-de-es":        {Revision: "0c0187af74abb222c9d53a672e41dec7dc867b3f", Src: "de", Tgt: "es"},
	"opus-mt-de-fr":        {Revision: "2b4fe242d21e50e89d2917fa4d0b3616d157e339", Src: "de", Tgt: "fr"},
	"opus-mt-de-hr":        {Revision: "7c7bf5dc3549d2f6eec92a3f3f816226ee6fdfc3", Src: "de", Tgt: "hr"},
	"opus-mt-de-hu":        {Revision: "069dd9617b1b782b265aaf26c5c368e0eef683a2", Src: "de", Tgt: "hu"},
	"opus-mt-de-it":        {Revision: "9038fd00f2ee9f1671c14f5be664477f78222c39", Src: "de", Tgt: "it"},
	"opus-mt-de-lt":        {Revision: "7edb19c0d4631916c6c9844216e8a6a532a0dce2", Src: "de", Tgt: "lt"},
	"opus-mt-de-uk":        {Revision: "a8ddab4329046d95e695b0f8193964f70bb90c65", Src: "de", Tgt: "uk"},
	"opus-mt-en-ro":        {Revision: "96e8fea9e44dae942c2e8a9078dc1615dd871ed9", Src: "en", Tgt: "ro"},
	"opus-mt-en-sk":        {Revision: "04d19ccd4566720bceeff93623d5cf93be659816", Src: "en", Tgt: "sk"},
	"opus-mt-en-zls":       {Revision: "f127a88f95d3550a38f6fe8075f91d0548220f3a", Src: "en", Tgt: "sr"},
	"opus-mt-tc-big-en-pt": {Revision: "9f2863d807ecf91a374bdbecb8d01e402e90622e", Src: "en", Tgt: "pt"},
	"opus-mt-tc-big-en-lv": {Revision: "ab7643b9b00a02b4495ad5925ba5e3d0d0f938e5", Src: "en", Tgt: "lv"},
}

// Routes are the steps that translate German into each language: German
// into the language directly where a model of the pair is published, else
// through English, whose first step is the English route itself, so the
// English translation is made once and reused by every language that
// pivots through it.
var Routes = map[string][]string{
	"en": {intoEnglish},
	"pl": {"opus-mt-de-pl"},
	"nl": {"opus-mt-de-nl"},
	"ru": {intoEnglish, "opus-mt-en-ru"},
	"tr": {intoEnglish, "opus-mt-tc-big-en-tr"},
	"bg": {"opus-mt-de-bg"},
	"cs": {"opus-mt-de-cs"},
	"da": {"opus-mt-de-da"},
	"el": {"opus-mt-de-el"},
	"es": {"opus-mt-de-es"},
	"fr": {"opus-mt-de-fr"},
	"hr": {"opus-mt-de-hr"},
	"hu": {"opus-mt-de-hu"},
	"it": {"opus-mt-de-it"},
	"lt": {"opus-mt-de-lt"},
	"uk": {"opus-mt-de-uk"},
	"lv": {intoEnglish, "opus-mt-tc-big-en-lv"},
	"pt": {intoEnglish, "opus-mt-tc-big-en-pt"},
	"ro": {intoEnglish, "opus-mt-en-ro"},
	"sk": {intoEnglish, "opus-mt-en-sk"},
	"sr": {intoEnglish, "opus-mt-en-zls"},
}

// ModelVersion is a model's version as the translator answers it and the
// cache carries it: its short name and the first twelve digits of its
// revision; empty for a model not pinned.
func ModelVersion(name string) string {
	m, ok := Models[name]
	if !ok {
		return ""
	}
	return name + "@" + m.Revision[:12]
}

// CacheModel is the model value a language's rows are stored under, the
// platform's own: every step's version joined by "+"; false for a language
// no route serves (German among them).
func CacheModel(lang string) (string, bool) {
	steps, ok := Routes[lang]
	if !ok {
		return "", false
	}
	v := make([]string, len(steps))
	for i, s := range steps {
		v[i] = ModelVersion(s)
	}
	return strings.Join(v, "+"), true
}

var (
	singleQuotes = regexp.MustCompile("[‘’‚‛′´`]")
	doubleQuotes = regexp.MustCompile("[“”„‟«»″]")
	dashes       = regexp.MustCompile("[‐‑‒–—―−]")
	space        = regexp.MustCompile(`[` + jsSpaceClass + `]+`)
	// boundary is a full stop, a question or an exclamation mark that a
	// space and an upper-case letter follow (in a normalised text, whose
	// every space is one).
	boundary = regexp.MustCompile(`([.!?]) +(\p{Lu})`)
)

// Normalise is the one spelling of a text before it is keyed: Unicode NFC,
// every run of white space one space, the typographic quotes and dashes
// folded to their ASCII forms, trimmed.
func Normalise(text string) string {
	s := norm.NFC.String(text)
	s = singleQuotes.ReplaceAllString(s, "'")
	s = doubleQuotes.ReplaceAllString(s, `"`)
	s = dashes.ReplaceAllString(s, "-")
	s = space.ReplaceAllString(s, " ")
	return strings.Trim(s, " ")
}

// Sentences are a text's sentences: split after a full stop, a question or
// an exclamation mark that a space and an upper-case letter follow, so
// "ca. 05:00" and "12.10." stay inside their sentence (and "z. B." splits,
// as it does on the platform).
func Sentences(text string) []string {
	s := boundary.ReplaceAllString(Normalise(text), "$1\x00$2")
	var out []string
	for p := range strings.SplitSeq(s, "\x00") {
		if p = strings.Trim(p, " "); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Key is a sentence's cache key: 64 lower-case hex digits of the SHA-256 of
// its UTF-8 bytes.
func Key(sentence string) string {
	h := sha256.Sum256([]byte(sentence))
	return hex.EncodeToString(h[:])
}

// Sentence is one sentence of a message, planned: its German, the template
// table's translation when the table reads it whole (Templated), else the
// sentence masked and its key.
type Sentence struct {
	De        string
	Template  string
	Templated bool
	Masked    Masked
	Key       string
	// Join is what stands between the sentence and the one before it; empty
	// for one space.
	Join string
}

// Plan is a message planned for a language: its sentences, in order.
type Plan struct {
	Lang      string
	Sentences []Sentence
}

// PlanOf plans a message's text for lang, the names of its row masked as
// names: the template table first, every other sentence masked and keyed.
func PlanOf(text, lang string, names NameSet) Plan {
	return planOf(Sentences(text), lang, names, Mask, false)
}

// GlossaryPlanOf is PlanOf with the safety glossary's words masked as
// term slots (MaskTerms): a sentence the template table does not read
// whole goes to the machine with its glossary words as placeholders and
// is filled back term by term, so no safety word is machine-translated
// (#105 B2). A sentence whose masked text holds no word, only placeholders
// (its names, values and terms) and signs, is its own translation: filled
// back here, never asked of the machine (#105 D1). Its keys differ from
// PlanOf's only for a sentence that holds a glossary word or no word.
func GlossaryPlanOf(text, lang string, names NameSet) Plan {
	return planOf(Sentences(text), lang, names, MaskTerms, true)
}

// wordless is a masked text with no letter outside its placeholders.
func wordless(masked string) bool {
	return !anyLetter.MatchString(placeholder.ReplaceAllString(masked, ""))
}

var anyLetter = regexp.MustCompile(`\pL`)

func planOf(sentences []string, lang string, names NameSet, mask func(string, NameSet) Masked, local bool) Plan {
	p := Plan{Lang: lang}
	for _, de := range sentences {
		t, ok := TemplateOf(de, lang)
		m := mask(de, names)
		if !ok && local && wordless(m.Text) {
			t, ok = Unmask(m.Text, m.Slots, lang)
		}
		p.Sentences = append(p.Sentences, Sentence{De: de, Template: t, Templated: ok, Masked: m, Key: Key(Normalise(m.Text))})
	}
	return p
}

// Keys are the keys of the sentences the template table did not
// translate, each once: the rows the cache must hold for the message.
func (p Plan) Keys() []string {
	var out []string
	for _, s := range p.Sentences {
		if !s.Templated && !slices.Contains(out, s.Key) {
			out = append(out, s.Key)
		}
	}
	return out
}

// Assemble is the message in the plan's language, its sentences joined by
// one space or their own Join: each from the table, or from the cache's
// masked translation with its names and values filled back; false, with the
// sentences still missing (each key once), when one is not held or its
// cached text does not carry its placeholders exactly once. Never half a
// translation.
func (p Plan) Assemble(cached map[string]string) (string, []Sentence, bool) {
	var out strings.Builder
	add := func(s Sentence, text string) {
		if out.Len() > 0 {
			out.WriteString(cmp.Or(s.Join, " "))
		}
		out.WriteString(text)
	}
	var missing []Sentence
	for _, s := range p.Sentences {
		if s.Templated {
			add(s, s.Template)
			continue
		}
		filled, ok := s.filled(cached, p.Lang)
		if !ok {
			if !slices.ContainsFunc(missing, func(m Sentence) bool { return m.Key == s.Key }) {
				missing = append(missing, s)
			}
			continue
		}
		add(s, filled)
	}
	if len(missing) > 0 {
		return "", missing, false
	}
	return out.String(), nil, true
}

// filled is the sentence's stored translation with its names and values; false
// when none is held or it does not carry its placeholders exactly once.
func (s Sentence) filled(cached map[string]string, lang string) (string, bool) {
	hit, ok := cached[s.Key]
	if !ok {
		return "", false
	}
	if s.Join != "" && !strings.HasSuffix(s.De, ".") {
		// the machine ends a phrase of a list like a sentence
		hit = strings.TrimSuffix(hit, ".")
	}
	return Unmask(hit, s.Masked.Slots, lang)
}

// State is how far a message's translation is.
type State string

// The states: done, the text is translated; pending, a sentence is being
// translated and the German original is shown meanwhile; none, no
// translator serves the language here, the German original is shown.
const (
	Done    State = "done"
	Pending State = "pending"
	None    State = "none"
)

// States lists every state.
var States = []State{Done, Pending, None}

// Result is one message's translation: its state, and for done the text,
// machine-translated; the safety glossary's terms of the message in the
// language, each once (#105 B2); and, unless done, whether the message
// holds words outside the glossary, left out of a translated page.
type Result struct {
	State   State
	Lang    string
	Text    string
	Machine bool
	Terms   []string
	LeftOut bool
}

// Point is where a text's place lies, in degrees.
type Point struct{ Lat, Lon float64 }

// Message is one message's German text as published, the family that
// wrote it and the publishers a relay names (their licence ids), and the
// fields of the row it is shown on that name places: it is translated only
// when MayTranslate permits it. Lines is Text as the publisher breaks its
// lines, when Text has lost them. Beside is a text beside the messages, no
// message itself: it waits for theirs (Rank). Place is a text that says only
// where: names, which no machine is asked for (PlacePlanOf). Plain is a text
// that is no road message (PlainPlanOf); Streets one that is no road message
// and tells no journey (StreetPlanOf); Hours one of days and hours alone
// (HoursPlanOf). Under is the last line of Text when it is a text of its own
// under the others (the kind of works under their name).
type Message struct {
	Text    string
	Lines   string
	Under   string
	Family  string
	Credits []string
	Row     Row
	Beside  bool
	Place   bool
	Plain   bool
	Streets bool
	Hours   bool
	// At is the text's own point: the names of the streets and quarters near
	// it are kept as published (Job.At). Nil when it has none.
	At *Point
}

// MaxSlots is the most placeholders a sentence's translation can carry: a
// placeholder is read with at most three digits ([1] to [999]). A sentence
// with more is never asked of the translator.
const MaxSlots = 999

// Job is one sentence for the background fill: its key, its language, its
// masked German (Text), how many placeholders it carries, what each of them
// stands for (Masked.Kinds), how soon it is wanted, and the point near which
// the streets and quarters it names lie (nil: none is looked up).
type Job struct {
	Key, Lang, Text string
	Slots           int
	Kinds           []SlotKind
	Rank            Rank
	At              *Point
}

// Rank is how soon a sentence is wanted: the fill translates one of a higher
// rank before every waiting one of a lower.
type Rank int

// The ranks: a text beside the messages (a title, a cause, an alert), one
// that says a closure or a danger, a message, and one that says so. A road
// message is never behind a text beside it.
const (
	RankBeside Rank = iota
	RankBesideSafety
	RankMessage
	RankSafety
)

// saysClosed is a closure in a verb's words ("ist voll gesperrt") or a
// compound's ("Straßensperrung"), which the glossary, of nouns alone, lacks.
var saysClosed = regexp.MustCompile(`(?i)gesperrt|sperrung`)

// saysDanger reports whether a text says a closure, or holds a word of the
// safety glossary that names more than works (Term.Works), its row's names
// apart ("Am Stau" is a street).
func saysDanger(text string, names NameSet) bool {
	return saysClosed.MatchString(text) || slices.ContainsFunc(MaskTerms(text, names).Slots, func(s Slot) bool {
		return s.Kind == SlotTerm && !theGlossary.byDe[fold(s.De)].Works
	})
}

// RankOf is the rank of a message's sentences.
func RankOf(m Message) Rank {
	danger := saysDanger(m.Text, NamesOf(m.Row))
	switch {
	case m.Beside && danger:
		return RankBesideSafety
	case m.Beside:
		return RankBeside
	case danger:
		return RankSafety
	}
	return RankMessage
}

// Reason is why the translator did not answer a sentence.
type Reason string

// The reasons: Timeout, the call ran past its deadline; Busy, the
// translator refused it for now (its queue is full); Taken, it took the
// sentence and keeps the answer for the next ask; Loading, it is reading
// the model in; Unsupported, it serves no such model; Unavailable, it did
// not answer; Malformed, it answered something else than a translation;
// TooLong, the sentence is longer than the model reads and has no place to
// cut it, so it will never be translated; Endless, the model found no end of
// its answer to these words, and may to the sentence in another form.
const (
	Timeout     Reason = "timeout"
	Busy        Reason = "busy"
	Taken       Reason = "pending"
	Loading     Reason = "loading"
	Unsupported Reason = "unsupported"
	Unavailable Reason = "unavailable"
	Malformed   Reason = "malformed"
	TooLong     Reason = "too_long"
	Endless     Reason = "answer_too_long"
)

// Outcome is the translator's answer for one sentence: the model version
// that translated it and the text, or the reason it did not.
type Outcome struct {
	Model, Text string
	Reason      Reason
}

// OK tells whether the outcome is a translation.
func (o Outcome) OK() bool { return o.Reason == "" }
