package translation_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// TestASentenceWithNoPlaceholder (#105 D1): a sentence with nothing to
// mask is keyed and asked whole; a translation with no placeholder is
// intact, one that brings a placeholder is not.
func TestASentenceWithNoPlaceholder(t *testing.T) {
	p := translation.GlossaryPlanOf("Die Ursache ist noch unbekannt.", "pl", nil)
	s := p.Sentences[0]
	if s.Templated || len(s.Masked.Slots) != 0 || len(p.Keys()) != 1 {
		t.Fatalf("%+v", p)
	}
	if text, _, done := p.Assemble(map[string]string{s.Key: "Przyczyna jest jeszcze nieznana."}); !done || text != "Przyczyna jest jeszcze nieznana." {
		t.Fatalf("%q %v", text, done)
	}
	if _, missing, done := p.Assemble(map[string]string{s.Key: "Przyczyna [1]."}); done || len(missing) != 1 {
		t.Fatal("a placeholder the sentence has not")
	}
}

// TestASentenceAtThePlaceholderLimit (#105 D1): a sentence of MaxSlots
// names fills every one back; one more is beyond what a translation can
// carry.
func TestASentenceAtThePlaceholderLimit(t *testing.T) {
	for _, n := range []int{translation.MaxSlots, translation.MaxSlots + 1} {
		names := translation.NameSet{}
		words := make([]string, n)
		for i := range n {
			words[i] = "Ort" + strconv.Itoa(i)
			names[words[i]] = true
		}
		m := translation.Mask("Gesperrt "+strings.Join(words, " ")+".", names)
		if len(m.Slots) != n {
			t.Fatalf("%d slots of %d", len(m.Slots), n)
		}
		got, ok := translation.Unmask(strings.Replace(m.Text, "Gesperrt", "Zamknięte", 1), m.Slots, "pl")
		if want := n <= translation.MaxSlots; ok != want || (ok && got != "Zamknięte "+strings.Join(words, " ")+".") {
			t.Fatalf("%d slots: %v", n, ok)
		}
	}
}

// TestASentenceOnlyOfPlaceholders (#105 D1): a sentence whose masked text
// holds no word is its own translation, filled back here and never asked
// of the machine; the platform's planner (PlanOf) still keys it.
func TestASentenceOnlyOfPlaceholders(t *testing.T) {
	names := translation.NamesOf(translation.Row{Place: "Bad Hersfeld"})
	p := translation.GlossaryPlanOf("Bad Hersfeld, 12:30 Uhr. Die Ursache ist noch unbekannt.", "pl", names)
	if s := p.Sentences[0]; !s.Templated || s.Template != "Bad Hersfeld, 12:30." || s.Masked.Text != "[1], [2]." {
		t.Fatalf("%+v", s)
	}
	if keys := p.Keys(); len(keys) != 1 || keys[0] != p.Sentences[1].Key {
		t.Fatalf("keys %v", keys)
	}
	if platform := translation.PlanOf("Bad Hersfeld, 12:30 Uhr.", "pl", names); platform.Sentences[0].Templated || len(platform.Keys()) != 1 {
		t.Fatalf("the platform's planner: %+v", platform)
	}
	// a language with no pack keeps it for the machine
	if q := translation.GlossaryPlanOf("Bad Hersfeld, 12:30 Uhr.", "xx", names); q.Sentences[0].Templated {
		t.Fatalf("no pack: %+v", q)
	}
}

// TestTheLocationsColonIsWrittenOnce (#105): a sentence that puts its own
// colon after the location ("A7 Bad Hersfeld: Stau.") reads with one colon
// in every language, as the one without it does.
func TestTheLocationsColonIsWrittenOnce(t *testing.T) {
	for lang := range translation.Routes {
		with, ok := translation.TemplateOf("A7 Bad Hersfeld: Stau.", lang)
		without, ok2 := translation.TemplateOf("A7 Bad Hersfeld Stau.", lang)
		if !ok || !ok2 || strings.Contains(with, "::") || with != without || !strings.HasPrefix(with, "A7 Bad Hersfeld: ") {
			t.Errorf("%s: %q (%v), without the colon %q (%v)", lang, with, ok, without, ok2)
		}
		if two, ok := translation.TemplateOf("A7, Bad Hersfeld: Stau.", lang); !ok || strings.Contains(two, "::") {
			t.Errorf("%s: %q", lang, two)
		}
	}
}
