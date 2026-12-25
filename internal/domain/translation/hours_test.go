package translation_test

import (
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// TestDaysAndHoursAreReadFromTheTable: no machine is asked, and a text that
// holds any other word is not read at all.
func TestDaysAndHoursAreReadFromTheTable(t *testing.T) {
	for de, want := range map[string]string{
		"durchgehend":                                  "at all times",
		"Mo - Fr 8 - 18 Uhr":                           "Mon - Fri 8:00 - 18:00",
		"Mo-Fr 7:30 bis 17 Uhr":                        "Mon-Fri 7:30 – 17:00",
		"werktags 8-18 Uhr":                            "Mon-Sat except public holidays, 8:00-18:00",
		"Mo - Mi, Fr 8-16.30 Uhr; Do 8-18 Uhr":         "Mon - Wed, Fri 8:00-16:30; Thu 8:00-18:00",
		"Mo - Fr 8:30 - 15 Uhr und Mo + Do bis 19 Uhr": "Mon - Fri 8:30 - 15:00 and Mon + Thu until 19:00",
		"Sa, So":                       "Sat, Sun",
		"Mo - Fr 8 - 18 Uhr außer Mai": "",
		"Mo bis Fr":                    "Mon – Fri",
		"Mo bis Fr 8 bis 18 Uhr":       "Mon – Fri 8:00 – 18:00",
		"bis 24 Uhr":                   "until 24:00",
		"werktags":                     "Mon-Sat except public holidays",
		"bis 2024":                     "",
		"bis 9.75 Uhr":                 "",
		"bis 24:30 Uhr":                "",
		"8 18 Uhr":                     "",
		"Mo 25 Uhr":                    "",
		"Mo - Fr 8 - 18":               "",
		"Mo - Fr werktags":             "",
		"Uhr":                          "",
		"bis Fr":                       "",
		"Mo - Fr (Schule)":             "",
		"":                             "",
	} {
		p, ok := translation.HoursPlanOf(de, "en")
		got, _, _ := p.Assemble(nil)
		if ok != (want != "") || got != want || len(p.Keys()) != 0 {
			t.Errorf("%q: %q %v, want %q", de, got, ok, want)
		}
	}
	if _, ok := translation.HoursPlanOf("Mo", "xx"); ok {
		t.Error("a language without words")
	}
}

// TestARoadMessagesWorkdaysAreMondayToSaturday: a traffic message and a
// roadwork's words keep the word from the machine too, read line by line, in a
// remark and as one text, as a translation held from before was asked: none
// that says the days most people work is found again.
func TestARoadMessagesWorkdaysAreMondayToSaturday(t *testing.T) {
	const works = "Hang abgerutscht, werktags 9-15 Uhr einspurig"
	for name, p := range map[string]translation.Plan{
		"a message":     translation.MessagePlanOf([]string{works}, "en", nil),
		"as one text":   translation.TextPlanOf(works, "en", nil),
		"with a town":   translation.MessagePlanOf([]string{"Hang abgerutscht bei Melle, werktags 9-15 Uhr einspurig"}, "en", nil),
		"with a remark": translation.MessagePlanOf([]string{"Hang abgerutscht (werktags 9-15 Uhr einspurig)"}, "en", nil),
	} {
		said := map[string]string{}
		for _, s := range p.Sentences {
			if strings.Contains(s.Masked.Text, "werktags") {
				t.Errorf("%s: the machine is asked %q", name, s.Masked.Text)
			}
			said[s.Key] = s.Masked.Text
		}
		if got, _, ok := p.Assemble(said); !ok || !strings.Contains(got, "Mon-Sat except public holidays") {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// TestWorkdaysAreMondayToSaturday: a sign's "werktags" is never left to a
// machine, which says the days most people work; beside named days it only
// takes the public holidays out.
func TestWorkdaysAreMondayToSaturday(t *testing.T) {
	for _, c := range []struct{ de, asked, machine, want string }{
		{"Halteverbot 8-19 Uhr werktags, sonst frei", "Halteverbot [1]-[2] Uhr [3], sonst frei", "No stopping [1]-[2] [3], otherwise free", "No stopping 8-19 Mon-Sat except public holidays, otherwise free"},
		{"Halteverbot werktags Montag bis Freitag, sonst frei", "Halteverbot [1] Montag bis Freitag, sonst frei", "No stopping [1] Monday to Friday, otherwise free", "No stopping except public holidays Monday to Friday, otherwise free"},
	} {
		p := translation.StreetPlanOf([]string{c.de}, "en", nil)
		if got := asked(p); len(got) != 1 || got[0] != c.asked {
			t.Fatalf("asked %q, want %q", got, c.asked)
		}
		if got, _, ok := p.Assemble(map[string]string{p.Keys()[0]: c.machine}); !ok || got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

// A bare number no "Uhr" follows before the next day is no time.
func TestABareNumberIsNoTime(t *testing.T) {
	for _, de := range []string{"Mo 8", "Mo 8 Di 9 Uhr"} {
		if p, ok := translation.HoursPlanOf(de, "en"); ok {
			t.Errorf("%q: %+v", de, p)
		}
	}
}
