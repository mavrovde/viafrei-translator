package translation

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// The phrases of a traffic message that the template table does not hold and
// the publishers write most (#105 E1). The machine translates such a phrase
// without its context and gets the road words wrong ("Anschlussstelle" is a
// junction, never a terminal), and the wrong word would stand in every
// message that has the phrase; so the frequent ones are written here, in the
// template table's own terms. They are read only in the list of phrases of a
// message whose place is known (planList), never in prose.
//
// Most of the many are made of few: a danger from a thing on a lane. A
// thing and a lane are written once, in their basic form, and put beside
// each other without grammar between them ("danger: broken-down lorry (hard
// shoulder)"), which is right in every language.
//
// "@key" in a text is the template table's phrase or this file's of that
// key, so a term is written once. A language a phrase leaves out is
// translated by the machine as before.
//
//go:embed phrases.json
var phrasesJSON []byte

// phraseEntry is a phrase, a thing or a lane: its German and its words in
// each language, or in all of them when they are the same, or (a place of
// two lanes) the lanes it is made of.
type phraseEntry struct {
	Key  string            `json:"key"`
	De   []string          `json:"de"`
	Text map[string]string `json:"text"`
	All  string            `json:"all"`
	Of   []string          `json:"of"`
}

type phrasesFile struct {
	Lanes   []phraseEntry `json:"lanes"`
	Things  []phraseEntry `json:"things"`
	Phrases []phraseEntry `json:"phrases"`
	// Connectors stand before a name in a place, as the template table's.
	Connectors []phraseEntry `json:"connectors"`
}

// phraseBook is the phrases read: every language's words by key, the
// patterns of the whole phrases, the thing and the lanes each German names,
// and the expression of a thing with what stands around it.
type phraseBook struct {
	words   map[string]map[string]string
	phrases []compiled
	things  map[string]string
	lanes   map[string][]string
	thing   *regexp.Regexp
	onLane  *regexp.Regexp
	// connectors are the location connectors the template table does not
	// have, and loc their words in each language by key.
	connectors []keyed
	loc        map[string]map[string]string
}

// signValue is a signed detour's number, the one kind of value the template
// table's patterns do not have.
const signValue = `U ?\d{1,3}(?:, U ?\d{1,3})*`

var reference = regexp.MustCompile(`@(\w+)`)

// loadPhrases reads the phrases and holds them to the tables t: every key
// new, every reference to a phrase there is, no word empty, and every text
// with exactly the values of its German patterns.
func loadPhrases(raw []byte, values map[string]string, t *tables) (*phraseBook, error) {
	var f phrasesFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, err
	}
	b := &phraseBook{words: map[string]map[string]string{}, things: map[string]string{}, lanes: map[string][]string{}, loc: map[string]map[string]string{}}
	for lang, p := range t.packs {
		b.words[lang] = maps.Clone(p.Phrases)
	}
	if err := b.resolveAll(slices.Concat(f.Lanes, f.Things, f.Phrases)); err != nil {
		return nil, err
	}
	values = maps.Clone(values)
	values["SIGN"] = signValue
	for _, e := range f.Phrases {
		if err := b.addPhrase(e, values); err != nil {
			return nil, err
		}
	}
	b.addGerman(f.Lanes, f.Things)
	for _, e := range f.Connectors {
		if err := b.addConnector(e, t.packs); err != nil {
			return nil, err
		}
	}
	if len(b.things) == 0 || len(b.lanes) == 0 {
		return nil, errors.New("phrases: no thing or no lane")
	}
	b.thing = regexp.MustCompile(`^(?:(\d{1,2}) )?(Gefahr (?:durch|von) )?(?:(\d{1,2}) )?(?:(?:ein|eine|einen) )?(` + alternatives(b.things) + `)(?: (` + alternatives(b.lanes) + `))?$`)
	b.onLane = regexp.MustCompile(`^(.+) (` + alternatives(b.lanes) + `)$`)
	return b, nil
}

// addGerman adds the lanes and the thing each German names.
func (b *phraseBook) addGerman(lanes, things []phraseEntry) {
	for _, e := range lanes {
		of := e.Of
		if len(of) == 0 {
			of = []string{e.Key}
		}
		for _, de := range e.De {
			b.lanes[de] = of
		}
	}
	for _, e := range things {
		for _, de := range e.De {
			b.things[de] = e.Key
		}
	}
}

// resolveAll resolves the entries that have words of their own.
func (b *phraseBook) resolveAll(entries []phraseEntry) error {
	var order []phraseEntry
	for _, e := range entries {
		if len(e.De) == 0 {
			return fmt.Errorf("phrases: %s has no German", e.Key)
		}
		if len(e.Of) == 0 {
			order = append(order, e)
		}
	}
	// A text that refers to another follows it, so one pass resolves all.
	slices.SortStableFunc(order, func(a, b phraseEntry) int { return strings.Count(a.All, "@") - strings.Count(b.All, "@") })
	for _, e := range order {
		if err := b.resolve(e); err != nil {
			return err
		}
	}
	return nil
}

// addPhrase compiles a phrase's German patterns; every language's words must
// have the values of each.
func (b *phraseBook) addPhrase(e phraseEntry, values map[string]string) error {
	for _, de := range e.De {
		c, err := compile(de, values)
		if err != nil {
			return err
		}
		c.key = e.Key
		for lang, w := range b.words {
			if text, ok := w[e.Key]; ok && !sameHoles(text, c.holes) {
				return fmt.Errorf("phrases: %s in %s: %q has not the values of %q", e.Key, lang, text, de)
			}
		}
		b.phrases = append(b.phrases, c)
	}
	return nil
}

// addConnector adds a location connector the template table does not have.
func (b *phraseBook) addConnector(e phraseEntry, packs map[string]Pack) error {
	if len(e.De) == 0 {
		return fmt.Errorf("phrases: %s has no German", e.Key)
	}
	for lang, p := range packs {
		if _, twice := p.Loc[e.Key]; twice || !sameHoles(e.Text[lang], [][2]string{{"x", ""}}) {
			return fmt.Errorf("phrases: the connector %s in %s: twice, or not with one name", e.Key, lang)
		}
	}
	b.connectors, b.loc[e.Key] = append(b.connectors, keyed{Key: e.Key, De: e.De}), e.Text
	return nil
}

// resolve writes e's words into the book, its references replaced.
func (b *phraseBook) resolve(e phraseEntry) error {
	for lang, words := range b.words {
		text, ok := e.Text[lang]
		if e.All != "" {
			text, ok = e.All, true
		}
		if !ok {
			continue
		}
		if _, twice := words[e.Key]; twice || strings.TrimSpace(text) == "" {
			return fmt.Errorf("phrases: %s in %s: twice or empty", e.Key, lang)
		}
		missing := ""
		words[e.Key] = reference.ReplaceAllStringFunc(text, func(r string) string {
			w, ok := words[r[1:]]
			if !ok {
				missing = r
			}
			return w
		})
		if missing != "" {
			return fmt.Errorf("phrases: %s in %s refers to %s, which there is not", e.Key, lang, missing)
		}
	}
	return nil
}

// sameHoles tells whether a text has each of holes and no other.
func sameHoles(text string, holes [][2]string) bool {
	got := fillHole.FindAllStringSubmatch(text, -1)
	if len(got) != len(holes) {
		return false
	}
	return !slices.ContainsFunc(holes, func(h [2]string) bool {
		return !slices.ContainsFunc(got, func(g []string) bool { return g[1] == h[0] })
	})
}

// alternatives are the keys of m as an expression, the longest first.
func alternatives[V any](m map[string]V) string {
	keys := slices.SortedFunc(maps.Keys(m), func(a, b string) int { return len(b) - len(a) })
	for i, k := range keys {
		keys[i] = regexp.QuoteMeta(k)
	}
	return strings.Join(keys, "|")
}

// addConnectors puts the book's connectors beside the table's own: a place is
// read by one list, the longest spelling first.
func (t *tables) addConnectors(b *phraseBook) {
	t.prefix = longestFirst(append(t.prefix, connectors(b.connectors)...))
	for key, words := range b.loc {
		for lang, p := range t.packs {
			p.Loc[key] = words[lang]
		}
	}
}

func mustPhrases(raw []byte, tableRaw []byte, t *tables) *phraseBook {
	var j tablesJSON
	err := json.Unmarshal(tableRaw, &j)
	b, more := loadPhrases(raw, j.ValueRe, t)
	if err := errors.Join(err, more); err != nil {
		panic(err)
	}
	t.addConnectors(b)
	return b
}

var thePhrases = mustPhrases(phrasesJSON, roadtextJSON, roadText)

// frequentPhrase is a phrase of the book in lang, its values in the page's
// numbers; false when the book does not hold it in the language. A remark
// in brackets that is a thing ("(Reifenteile)") keeps them.
func frequentPhrase(clause, lang string, p Pack) (string, bool) {
	words := thePhrases.words[lang]
	if inner, ok := strings.CutPrefix(clause, "("); ok {
		if inner, ok = strings.CutSuffix(inner, ")"); ok {
			text, ok := frequentPhrase(inner, lang, p)
			return "(" + text + ")", ok
		}
	}
	if text, ok := matchPhrase(thePhrases.phrases, words, clause, lang, p); ok {
		return text, true
	}
	if text, ok := thingAt(clause, words); ok {
		return text, true
	}
	return phraseOnLane(clause, lang, p)
}

// phraseOnLane is a phrase of the template table or the book with the lane
// after it: "traffic jam: 3 km (right lane, hard shoulder)".
func phraseOnLane(clause, lang string, p Pack) (string, bool) {
	m := thePhrases.onLane.FindStringSubmatch(clause)
	if m == nil {
		return "", false
	}
	text, ok := translatePhrase(m[1], lang, p)
	if !ok {
		text, ok = matchPhrase(thePhrases.phrases, thePhrases.words[lang], m[1], lang, p)
	}
	at, there := laneWords(m[2], thePhrases.words[lang])
	return text + at, ok && there
}

// laneWords are the lanes a German place names, in brackets.
func laneWords(de string, words map[string]string) (string, bool) {
	var at []string
	for _, l := range thePhrases.lanes[de] {
		w, ok := words[l]
		if !ok {
			return "", false
		}
		at = append(at, w)
	}
	return " (" + strings.Join(at, ", ") + ")", true
}

// thingAt is a clause that names a thing, with how many, where and whether
// it is a danger: "danger: 2 × broken-down lorry (hard shoulder)".
func thingAt(clause string, words map[string]string) (string, bool) {
	m := thePhrases.thing.FindStringSubmatch(clause)
	if m == nil || (m[1] != "" && (m[2] != "" || m[3] != "")) {
		return "", false
	}
	out, ok := words[thePhrases.things[m[4]]]
	if n := m[1] + m[3]; n != "" {
		out = n + " × " + out
	}
	if m[5] != "" {
		at, there := laneWords(m[5], words)
		out, ok = out+at, ok && there
	}
	if m[2] != "" {
		out = words["danger"] + ": " + out
	}
	return out, ok
}
