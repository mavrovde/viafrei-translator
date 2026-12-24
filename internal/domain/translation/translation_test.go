package translation_test

import (
	"regexp"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// TestNormaliseFoldsAsThePlatformDoes: the platform's normalisation cases:
// NFC, quotes and dashes folded, white space single, idempotent.
func TestNormaliseFoldsAsThePlatformDoes(t *testing.T) {
	raw := "  Hamburg, „Quillau“ – B5’s\n\tStraße "
	n := translation.Normalise(raw)
	if n != `Hamburg, "Quillau" - B5's Straße` {
		t.Errorf("%q", n)
	}
	if translation.Normalise(n) != n {
		t.Error("not idempotent")
	}
	if translation.Key(translation.Normalise("Brücke gesperrt")) != translation.Key(translation.Normalise("Brücke gesperrt")) {
		t.Error("NFD and NFC key apart")
	}
}

// TestKeyIsTheSentencesHash: 64 lower-case hex digits, equal for equal
// texts, apart for different ones; the platform's key of "abc".
func TestKeyIsTheSentencesHash(t *testing.T) {
	k := translation.Key("Brücke gesperrt.")
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(k) || k == translation.Key("Brücke gesperrt") {
		t.Errorf("%s", k)
	}
	if translation.Key("abc") != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Error("sha256")
	}
}

// TestSentencesSplitAsThePlatformDoes: after a stop and a capital, never
// inside a date or a time (the platform's rule: "z. B." splits, a capital follows).
func TestSentencesSplitAsThePlatformDoes(t *testing.T) {
	for in, want := range map[string][]string{
		"Die A98 wird vom 12.10., 05:00 Uhr bis 16.10.2026 gesperrt. Hintergrund sind Felsarbeiten.": {
			"Die A98 wird vom 12.10., 05:00 Uhr bis 16.10.2026 gesperrt.", "Hintergrund sind Felsarbeiten."},
		"bis ca. 17:00 Uhr":                     {"bis ca. 17:00 Uhr"},
		"Achtung! Unfall. Stau?  Über 5 km.":    {"Achtung!", "Unfall.", "Stau?", "Über 5 km."},
		"z. B. die Brücke. A. B. C":             {"z.", "B. die Brücke.", "A.", "B.", "C"},
		"  ":                                    nil,
		"Sperrung\nder Zufahrt.\nUmleitung U1.": {"Sperrung der Zufahrt.", "Umleitung U1."},
	} {
		if got := translation.Sentences(in); !slices.Equal(got, want) {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// TestCacheModelIsTheRoute: one step or the pivot through English, every
// step's version, the platform's own model value; German and an
// unknown language have none; every route's steps are pinned models, a
// pivot's first step the English route, its target the language.
func TestCacheModelIsTheRoute(t *testing.T) {
	if m, ok := translation.CacheModel("en"); !ok || m != "opus-mt-de-en@1a922f3b32a8" {
		t.Errorf("en %q", m)
	}
	if m, ok := translation.CacheModel("ru"); !ok || m != "opus-mt-de-en@1a922f3b32a8+opus-mt-en-ru@bb09c99d1800" {
		t.Errorf("ru %q", m)
	}
	for _, l := range []string{"de", "xx"} {
		if _, ok := translation.CacheModel(l); ok {
			t.Errorf("%s served", l)
		}
	}
	if translation.ModelVersion("nope") != "" {
		t.Error("unknown model")
	}
}

func TestEveryRouteEndsInItsLanguage(t *testing.T) {
	check := regexp.MustCompile(`^[a-z0-9][a-z0-9.@+_-]{2,199}$`)
	for lang, steps := range translation.Routes {
		last := translation.Models[steps[len(steps)-1]]
		if last.Tgt != lang || (len(steps) == 2 && (steps[0] != translation.Routes["en"][0] || last.Src != "en")) || len(steps) > 2 {
			t.Errorf("%s: %v", lang, steps)
		}
		if m, _ := translation.CacheModel(lang); !check.MatchString(m) {
			t.Errorf("%s: the cache refuses %q", lang, m)
		}
	}
	if len(translation.Routes) != 21 {
		t.Errorf("%d routes", len(translation.Routes))
	}
}

// TestPlanAssemblesOnlyWhenEverySentenceIsHeld: the keys once each, the
// template table's sentences keyless; the translation joined by a space; a
// miss names each missing sentence once; an empty text is done, empty.
func TestPlanAssemblesOnlyWhenEverySentenceIsHeld(t *testing.T) {
	p := translation.PlanOf("Hier liegt was. Unfall. Hier liegt was.", "en", nil)
	if len(p.Sentences) != 3 || len(p.Keys()) != 1 || !p.Sentences[1].Templated || p.Sentences[0].Templated {
		t.Fatalf("%+v", p)
	}
	if _, missing, ok := p.Assemble(nil); ok || len(missing) != 1 || missing[0].De != "Hier liegt was." {
		t.Errorf("missing %+v", missing)
	}
	cached := map[string]string{p.Sentences[0].Key: "Something lies here."}
	if s, missing, ok := p.Assemble(cached); !ok || s != "Something lies here. Accident. Something lies here." || missing != nil {
		t.Errorf("%q", s)
	}
	if s, _, ok := translation.PlanOf(" ", "en", nil).Assemble(cached); !ok || s != "" {
		t.Error("an empty text")
	}
	if _, ok := translation.Unmask("x", nil, "de"); ok {
		t.Error("German has no pack")
	}
	if _, ok := translation.TemplateOf("Unfall.", "de"); ok {
		t.Error("German has no table")
	}
	if _, ok := translation.TemplateOf(".", "en"); ok {
		t.Error("a stop alone")
	}
}

// TestPlaceholdersIntact: each of [1]..[n] once and no other.
func TestPlaceholdersIntact(t *testing.T) {
	for text, n := range map[string]int{"no slot": 0, "a [1] b [ 2 ]": 2, "[2] [1]": 2} {
		if !translation.PlaceholdersIntact(text, n) {
			t.Errorf("%q %d refused", text, n)
		}
	}
	for text, n := range map[string]int{"[1]": 0, "[1] [1]": 2, "[3] [1]": 2, "[0]": 1, "x": 1} {
		if translation.PlaceholdersIntact(text, n) {
			t.Errorf("%q %d taken", text, n)
		}
	}
}

// TestThreeStates: done, pending, none.
func TestThreeStates(t *testing.T) {
	if len(translation.States) != 3 {
		t.Error(translation.States)
	}
}

// An outcome is a translation only without a reason.
func TestAnOutcomeIsATranslationWithoutAReason(t *testing.T) {
	if !(translation.Outcome{Model: "m", Text: "t"}).OK() || (translation.Outcome{Reason: translation.Busy}).OK() {
		t.Error("OK reads the reason")
	}
}
