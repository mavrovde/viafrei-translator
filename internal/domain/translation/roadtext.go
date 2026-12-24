package translation

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// roadtextJSON is the platform's road text tables: the phrases of its
// template table and their German patterns, the location connectors, the
// name particles, the value patterns, and every language's pack (its
// phrases, its connectors, its date style). It is written from the
// platform's own tables by test/parity/translation/gen.mjs, never by hand.
//
//go:embed roadtext.json
var roadtextJSON []byte

// DateStyle is how a language writes a calendar date in numbers.
type DateStyle struct {
	Order string `json:"order"`
	Sep   string `json:"sep"`
	End   string `json:"end"`
	Pad   bool   `json:"pad"`
}

// Pack is one language's road message pack.
type Pack struct {
	// Intl is the language's locale, the one its capitals are made in.
	Intl        string            `json:"intl"`
	Phrases     map[string]string `json:"phrases"`
	Loc         map[string]string `json:"loc"`
	Date        DateStyle         `json:"date"`
	Approx      string            `json:"approx"`
	DateTimeSep string            `json:"dateTimeSep"`
}

type keyed struct {
	Key string   `json:"key"`
	De  []string `json:"de"`
}

type tablesJSON struct {
	ValueRe       map[string]string `json:"valueRe"`
	Phrases       []keyed           `json:"phrases"`
	LocPrefix     []keyed           `json:"locPrefix"`
	LocAlone      []keyed           `json:"locAlone"`
	NameParticles []string          `json:"nameParticles"`
	Packs         map[string]Pack   `json:"packs"`
}

// compiled is one German pattern of a phrase: its key, its holes in order
// (name and value type), and the pattern as an anchored expression.
type compiled struct {
	key   string
	holes [][2]string
	re    *regexp.Regexp
	// de is the pattern as the table writes it.
	de string
	// head is the pattern's literal text before its first hole, its first
	// letter in either case (as re): a text that does not begin with it is
	// no match, and re is not run on it.
	head string
}

// mayMatch is whether text begins with the pattern's literal head, its
// first letter in either case: re's anchored literal, read without the
// expression engine.
func (c compiled) mayMatch(text string) bool {
	if c.head == "" {
		return true
	}
	r, n := utf8.DecodeRuneInString(c.head)
	t, m := utf8.DecodeRuneInString(text)
	cased := unicode.IsLetter(r) && unicode.ToLower(r) != unicode.ToUpper(r)
	if t != r && (!cased || (t != unicode.ToLower(r) && t != unicode.ToUpper(r))) {
		return false
	}
	return strings.HasPrefix(text[m:], c.head[n:])
}

// connector is one spelling of a location connector, as its words.
type connector struct {
	key   string
	words []string
}

type tables struct {
	compiled    []compiled
	phraseWords map[string]bool
	prefix      []connector
	alone       []connector
	particles   map[string]bool
	packs       map[string]Pack
}

var (
	hole     = regexp.MustCompile(`\{(\w+):(\w+)\}`)
	fillHole = regexp.MustCompile(`\{(\w+)\}`)
)

// loadTables reads the tables and holds every pack to its patterns: a
// pack's phrase may name only the holes every German pattern of its key
// has, a connector only its own; a table that breaks either is refused.
func loadTables(raw []byte) (*tables, error) {
	var j tablesJSON
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, err
	}
	t := &tables{phraseWords: map[string]bool{}, particles: map[string]bool{}, packs: j.Packs}
	holesOfKey := map[string][]map[string]bool{}
	for _, p := range j.Phrases {
		for _, de := range p.De {
			names, err := t.addPattern(p.Key, de, j.ValueRe)
			if err != nil {
				return nil, err
			}
			holesOfKey[p.Key] = append(holesOfKey[p.Key], names)
		}
	}
	t.prefix = connectors(j.LocPrefix)
	t.alone = connectors(j.LocAlone)
	for _, p := range j.NameParticles {
		t.particles[p] = true
	}
	for lang, pack := range j.Packs {
		if err := pack.check(lang, holesOfKey); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// addPattern compiles one German pattern of a phrase and answers the names of
// its holes.
func (t *tables) addPattern(key, de string, values map[string]string) (map[string]bool, error) {
	c, err := compile(de, values)
	if err != nil {
		return nil, err
	}
	c.key = key
	t.compiled = append(t.compiled, c)
	names := map[string]bool{}
	for _, h := range c.holes {
		names[h[0]] = true
	}
	if !strings.Contains(de, " ") && !strings.Contains(de, "{") {
		t.phraseWords[strings.ToLower(de)] = true
	}
	return names, nil
}

// check holds a pack to the patterns: holes are, by phrase, the names of each
// German pattern's holes.
func (p Pack) check(lang string, holes map[string][]map[string]bool) error {
	for key, all := range holes {
		text, ok := p.Phrases[key]
		if !ok {
			return fmt.Errorf("road text: %s has no phrase %s", lang, key)
		}
		for _, names := range all {
			if h, ok := holesWithin(text, names); !ok {
				return fmt.Errorf("road text: %s phrase %s names {%s}, which a German pattern of it does not have", lang, key, h)
			}
		}
	}
	for key, s := range p.Loc {
		allowed := map[string]bool{"x": true}
		if key == "between" || key == "stretch" {
			allowed = map[string]bool{"a": true, "b": true}
		}
		if h, ok := holesWithin(s, allowed); !ok {
			return fmt.Errorf("road text: %s connector %s names {%s}", lang, key, h)
		}
	}
	return nil
}

// holesWithin says whether every hole of text has one of the names, else which
// has not.
func holesWithin(text string, names map[string]bool) (string, bool) {
	for _, m := range fillHole.FindAllStringSubmatch(text, -1) {
		if !names[m[1]] {
			return m[1], false
		}
	}
	return "", true
}

// connectors are the spellings of a connector table, the longest first
// (stable, as the platform sorts them).
func connectors(in []keyed) []connector {
	var out []connector
	for _, c := range in {
		for _, d := range c.De {
			out = append(out, connector{key: c.Key, words: strings.Split(d, " ")})
		}
	}
	return longestFirst(out)
}

func longestFirst(in []connector) []connector {
	slices.SortStableFunc(in, func(a, b connector) int { return len(b.words) - len(a.words) })
	return in
}

// compile is a German pattern as an anchored expression: its literals
// quoted, its first letter in either case, each hole captured by name.
func compile(pattern string, values map[string]string) (compiled, error) {
	var src strings.Builder
	var c compiled
	last := 0
	c.head, c.de = pattern, pattern
	for _, m := range hole.FindAllStringSubmatchIndex(pattern, -1) {
		if last == 0 {
			c.head = pattern[:m[0]]
		}
		name, typ := pattern[m[2]:m[3]], pattern[m[4]:m[5]]
		v, ok := values[typ]
		if !ok {
			return compiled{}, fmt.Errorf("road text: pattern %q names an unknown type %q", pattern, typ)
		}
		src.WriteString(regexp.QuoteMeta(pattern[last:m[0]]))
		src.WriteString("(?P<" + name + ">" + v + ")")
		c.holes = append(c.holes, [2]string{name, typ})
		last = m[1]
	}
	src.WriteString(regexp.QuoteMeta(pattern[last:]))
	s := src.String()
	if r, n := utf8.DecodeRuneInString(pattern); unicode.IsLetter(r) && unicode.ToLower(r) != unicode.ToUpper(r) {
		s = "[" + string(unicode.ToLower(r)) + string(unicode.ToUpper(r)) + "]" + s[n:]
	}
	re, err := regexp.Compile("^" + s + "$")
	if err != nil {
		return compiled{}, err
	}
	c.re = re
	return c, nil
}

// mustLoad is loadTables, its error a defect of the build.
func mustLoad(raw []byte) *tables {
	t, err := loadTables(raw)
	if err != nil {
		panic(err)
	}
	return t
}

var roadText = mustLoad(roadtextJSON)

// PackOf is a language's pack; false for a language no pack serves
// (German among them).
func PackOf(lang string) (Pack, bool) {
	p, ok := roadText.packs[lang]
	return p, ok
}
