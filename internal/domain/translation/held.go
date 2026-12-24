package translation

import (
	"slices"
	"strings"
)

// HeldPlansOf are a message's plans as its sentences were keyed before every
// place was a placeholder (MaskPlaces): by its phrases, and as one text (its
// note). A reader of a message whose sentences are not translated yet is
// answered with the translation held under one of these, so a new masking
// never takes a translation away. A sentence the table read then with a word
// taken for a name that is none is not read by it here either: what was wrong
// is not shown again.
func HeldPlansOf(lines []string, note, lang string, names NameSet) []Plan {
	plans := []Plan{heldPlan(lines, lang, names), TextPlanOf(note, lang, names)}
	for _, p := range plans {
		for i := range p.Sentences {
			if s := &p.Sentences[i]; s.Templated && worksNamed(s.De) || roadWordNamed(*s) {
				m := MaskTerms(s.De, names)
				s.Template, s.Templated, s.Masked, s.Key = "", false, m, Key(Normalise(m.Text))
			}
		}
	}
	return plans
}

// heldPlan is MessagePlanOf as it was: the lines after the place one text,
// only the row's names and the glossary's words placeholders.
func heldPlan(lines []string, lang string, names NameSet) Plan {
	note := strings.Join(lines, " ")
	names = withDetourSigns(names, note)
	p := TextPlanOf(note, lang, names)
	pack, _ := PackOf(lang) // no language without one is planned for
	if len(p.Sentences) == 0 {
		return p
	}
	if first := p.Sentences[0]; first.Templated {
		if !roadWordNamed(first) {
			return p
		}
		if s := closureFirst(first.De, lang, pack); s != nil {
			return Plan{Lang: lang, Sentences: append(s, p.Sentences[1:]...)}
		}
	}
	if n := placeLines(lines); n > 0 {
		q, n := planLines(lines, n, lang, names, pack, MaskTerms)
		q.add(" ", TextPlanOf(strings.Join(lines[n:], " "), lang, names))
		return q
	}
	head, phrases, rest, ok := placeBefore(p.Sentences[0].De, lang, pack)
	if !ok {
		return p
	}
	q := planPlace(head, lang, pack)
	q.add(": ", planList(phrases, lang, names, pack, MaskTerms))
	q.add(", ", TextPlanOf(rest, lang, names))
	q.add(" ", Plan{Sentences: slices.Clone(p.Sentences[1:])})
	return q
}
