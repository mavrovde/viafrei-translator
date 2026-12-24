package translation

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// The words of days and hours ("Mo - Fr 8 - 18 Uhr") by language. A machine
// is not asked for them: a wrong day would let someone park where it is
// forbidden, and every one of them is in this table.
//
//go:embed hours.json
var hoursJSON []byte

var hoursWords = func() map[string]map[string]string {
	var out map[string]map[string]string
	if err := json.Unmarshal(hoursJSON, &out); err != nil {
		panic("translation: hours.json: " + err.Error())
	}
	return out
}()

var (
	hoursToken = regexp.MustCompile(`^(?:\p{L}+|\d+(?:[.:]\d+)?|[-–,;+])`)
	hoursTime  = regexp.MustCompile(`^(?:([01]?\d|2[0-3])(?:[.:]([0-5]\d))?|(24)(?:[.:](00))?)$`)
	weekdays   = []string{"Mo", "Di", "Mi", "Do", "Fr", "Sa", "So"}
)

// workdays is the word of a sign for its days: Monday to Saturday but public
// holidays, not the days most people work.
const workdays = "werktags"

// workdaysIn is workdays in a language's words, and what it adds to days
// named beside it ("Mo - Fr"): but public holidays.
func workdaysIn(lang string) (all, but string) {
	w := hoursWords[lang]
	return w["Mo"] + "-" + w["Sa"] + w[workdays], strings.TrimLeft(w[workdays], ", ")
}

// HoursPlanOf plans a text of days and hours alone for lang: every word from
// the table, its times written out ("8" is 8:00). False for a language
// without words, and for a text that holds anything else, an hour that is none
// ("2024", "9.75") or words in no order the table reads: it stays as
// published.
func HoursPlanOf(text, lang string) (Plan, bool) {
	words, ok := hoursWords[lang]
	de := Normalise(text)
	var ts []string
	var gaps []bool
	for rest := de; rest != ""; {
		trimmed := strings.TrimLeft(rest, " ")
		t := hoursToken.FindString(trimmed)
		if t == "" {
			return Plan{}, false
		}
		ts, gaps, rest = append(ts, t), append(gaps, len(trimmed) < len(rest)), trimmed[len(t):]
	}
	if !ok || len(ts) == 0 {
		return Plan{}, false
	}
	at := func(i int) string {
		if i < 0 || i >= len(ts) {
			return ""
		}
		return ts[i]
	}
	var out strings.Builder
	for i, t := range ts {
		say := ""
		m := hoursTime.FindStringSubmatch(t)
		switch {
		case m != nil:
			if hoursTime.MatchString(at(i-1)) || m[2]+m[4] == "" && !saysHours(ts[i+1:]) {
				return Plan{}, false
			}
			say = m[1] + m[3] + ":" + cmp.Or(m[2]+m[4], "00")
		case t == "bis":
			before, after := at(i-1), at(i+1)
			hour := hoursTime.MatchString(after)
			switch {
			case hour && (hoursTime.MatchString(before) || before == "Uhr"), slices.Contains(weekdays, before) && slices.Contains(weekdays, after):
				say = "–"
			case hour:
				say = words[t]
			default:
				return Plan{}, false
			}
		case t == workdays:
			if slices.ContainsFunc(ts, func(d string) bool { return slices.Contains(weekdays, d) }) {
				return Plan{}, false
			}
			say, _ = workdaysIn(lang)
			if hoursTime.MatchString(at(i + 1)) {
				say += ","
			}
		case t == "Uhr":
			if !hoursTime.MatchString(at(i - 1)) {
				return Plan{}, false
			}
			continue // the minutes say that these are hours
		case words[t] != "":
			say = words[t]
		case unicode.IsLetter([]rune(t)[0]), unicode.IsDigit([]rune(t)[0]):
			return Plan{}, false
		default:
			say = t
		}
		if gaps[i] && out.Len() > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(say)
	}
	return Plan{Lang: lang, Sentences: []Sentence{{De: de, Template: out.String(), Templated: true}}}, true
}

// saysHours reports whether "Uhr" closes the times that follow a bare number.
func saysHours(rest []string) bool {
	for _, t := range rest {
		switch {
		case t == "Uhr":
			return true
		case t == ";" || slices.Contains(weekdays, t):
			return false
		}
	}
	return false
}

// workdaySpans are the words for workdays in a text a machine translates: it
// would say the days most people work, and a sign means Saturday too.
var workdayWord = regexp.MustCompile(`(?:^|[^\p{L}])((?:an )?[Ww]erk(?:tags|tagen|täglich))(?:$|[^\p{L}])`)

func workdaySpans(text string) []span {
	var out []span
	for _, m := range workdayWord.FindAllStringSubmatchIndex(text, -1) {
		out = append(out, span{m[2], m[3], workdayKind(text, m[2], m[3])})
	}
	return out
}

// dayNamed is a weekday a text names, short or in full.
var dayNamed = regexp.MustCompile(`(?:^|[^\p{L}])(?:(?:Mo|Di|Mi|Do|Fr|Sa|So)|(?:Mon|Diens|Donners|Frei|Sams|Sonn)tags?|Mittwochs?|Sonnabends?)(?:$|[^\p{L}])`)

// workdayKind is what the word between start and end says: all workdays, or,
// where the same clause names its days, that public holidays are none.
func workdayKind(text string, start, end int) SlotKind {
	from, to := strings.LastIndexAny(text[:start], ",;")+1, len(text)
	if i := strings.IndexAny(text[end:], ",;"); i >= 0 {
		to = end + i
	}
	if dayNamed.MatchString(text[from:to]) {
		return SlotNoHolidays
	}
	return SlotWorkdays
}
