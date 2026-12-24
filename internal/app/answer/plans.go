package answer

import (
	"container/list"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"sync"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// planMessage plans a message from its lines: its place by the template table
// and its phrases one by one, with the safety glossary's term slots.
var planMessage = translation.MessagePlanOf

// planHeld plans a message as its held translations were asked before.
var planHeld = translation.HeldPlansOf

// plan is a text as it is planned in a language: line by line, and, when it
// has a sentence for the store, as its held translations were asked before;
// with what every answer says of it. It is never changed once made.
type plan struct {
	lines   translation.Plan
	held    []translation.Plan
	machine bool
	terms   []string
	outside bool
	rank    translation.Rank
}

// nothing is the plan of a text nothing of which is translated.
var nothing = &plan{}

// planOf plans a text in lang; nothing when the tables cannot read what has to
// be read whole.
func planOf(lang string, t Text, m translation.Message) *plan {
	names, note := translation.NamesOf(m.Row), noteOf(t)
	p := &plan{}
	ok := true
	switch {
	case m.Place:
		p.lines, ok = translation.PlacePlanOf(note, lang)
	case m.Hours:
		p.lines, ok = translation.HoursPlanOf(note, lang)
	case m.Plain:
		p.lines = translation.PlainPlanOf(note, lang, names)
	case m.Streets:
		var lines []string
		for i, n := range marks(t) {
			lines = append(lines, linesFor(t, i, n)...)
		}
		p.lines = translation.StreetPlanOf(lines, lang, names)
	default:
		p.lines, p.held = messagePlans(t, lang, names)
	}
	if !ok {
		return nothing
	}
	p.machine = len(p.lines.Keys()) > 0
	p.terms, p.outside = translation.TermsOf(note, lang, names)
	p.rank = translation.RankOf(m)
	return p
}

// messagePlans are a message's plan and, when it has a sentence for the
// machine, the plans of its sentences as they were keyed before.
func messagePlans(t Text, lang string, names translation.NameSet) (lines translation.Plan, held []translation.Plan) {
	lines = translation.Plan{Lang: lang}
	texts := marks(t)
	for i, n := range texts {
		lines = lines.Under(planMessage(linesFor(t, i, n), lang, names))
	}
	if len(lines.Keys()) == 0 {
		return lines, nil
	}
	for i, n := range texts {
		for j, h := range planHeld(linesFor(t, i, n), n, lang, names) {
			if i == 0 {
				held = append(held, translation.Plan{Lang: lang})
			}
			held[j] = held[j].Under(h)
		}
	}
	return lines, held
}

// linesFor are the lines of a message's i-th text: the publisher's for its own
// text, one for the text under it.
func linesFor(t Text, i int, text string) []string {
	if i > 0 || t.Text == "" {
		return []string{text}
	}
	return linesOf(t.Lines, text)
}

// wanted is keys with those to read for the text: its lines' and those it may
// be held under from before; seen holds the keys.
func (p *plan) wanted(keys []string, seen map[string]bool) []string {
	for _, one := range append([]translation.Plan{p.lines}, p.held...) {
		for _, k := range one.Keys() {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	return keys
}

// assemble is the text from the stored sentences, those its lines miss, and
// whether it is whole: by its lines or, while these miss any, as it is held
// from before.
func (p *plan) assemble(cached map[string]string) (string, []translation.Sentence, bool) {
	text, missing, done := p.lines.Assemble(cached)
	if done {
		return text, nil, true
	}
	for _, h := range p.held {
		if t, _, held := h.Assemble(cached); held {
			return t, missing, true
		}
	}
	return "", missing, false
}

// planKey names a plan: the hash of everything it is made from.
type planKey [sha256.Size]byte

func keyOf(lang string, t Text, m translation.Message) planKey {
	// strings and lists of them: it always marshals
	raw, _ := json.Marshal([]any{lang, t.Kind, t.Text, t.Lines, t.Under, m.Row})
	return sha256.Sum256(raw)
}

// plans keeps finished plans, at most max; over it the one unused for longest
// goes.
type plans struct {
	mu           sync.Mutex
	max          int
	by           map[planKey]*list.Element
	order        *list.List
	hits, misses uint64
}

type keptPlan struct {
	key  planKey
	plan *plan
}

func newPlans(most int) *plans {
	return &plans{max: max(1, most), by: map[planKey]*list.Element{}, order: list.New()}
}

// of is the plan of a text in lang, kept or made now.
func (c *plans) of(lang string, t Text, m translation.Message) *plan {
	key := keyOf(lang, t, m)
	c.mu.Lock()
	if e, ok := c.by[key]; ok {
		c.order.MoveToFront(e)
		c.hits++
		c.mu.Unlock()
		return e.Value.(*keptPlan).plan
	}
	c.misses++
	c.mu.Unlock()
	p := planOf(lang, t, m)
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.by[key]; !ok {
		c.by[key] = c.order.PushFront(&keptPlan{key, p})
		for c.order.Len() > c.max {
			last := c.order.Back()
			delete(c.by, last.Value.(*keptPlan).key)
			c.order.Remove(last)
		}
	}
	return p
}

// PlanCounts are how many plans are kept, and how often one was and was not.
func (s *Service) PlanCounts() (kept int, hits, misses uint64) {
	s.plans.mu.Lock()
	defer s.plans.mu.Unlock()
	return s.plans.order.Len(), s.plans.hits, s.plans.misses
}

// compact are keys sorted, each once.
func compact(keys []string) []string {
	out := slices.Clone(keys)
	slices.Sort(out)
	return slices.Compact(out)
}
