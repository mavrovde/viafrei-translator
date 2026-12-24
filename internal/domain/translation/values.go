package translation

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The values of a road message (dates, clock times, measures) are read from
// the publisher's German and written in the page's numeric style, by the
// pack and never by a locale library, so a translated message is the same
// on every machine, as the platform writes it.

type calendarDate struct {
	d, m int
	y    *int
}

type clockTime struct{ h, mi int }

type dateTime struct {
	date   *calendarDate
	time   *clockTime
	approx bool
}

var (
	dateRe   = regexp.MustCompile(`(\d{1,2})\.(\d{1,2})\.(\d{4}|\d{2})?`)
	timeRe   = regexp.MustCompile(`(\d{1,2})[:.](\d{2})`)
	approxRe = regexp.MustCompile(`\bca\.`)
	decimal  = regexp.MustCompile(`(\d),(\d)`)
)

// parseDateTime is a German date-time expression ("Sa 25.10., 20:00 Uhr",
// "ca. 12.10.2026 05:00", "17:00 Uhr") as its parts; false when it holds
// neither a date nor a time, or one out of range.
func parseDateTime(text string) (dateTime, bool) {
	v := dateTime{approx: approxRe.MatchString(text)}
	rest := text
	if m := dateRe.FindStringSubmatchIndex(text); m != nil {
		d, _ := strconv.Atoi(text[m[2]:m[3]])
		mo, _ := strconv.Atoi(text[m[4]:m[5]])
		v.date = &calendarDate{d: d, m: mo}
		if m[6] >= 0 {
			y, _ := strconv.Atoi(text[m[6]:m[7]])
			if y < 100 {
				y += 2000 // "16.01.26"
			}
			v.date.y = &y
		}
		rest = text[m[1]:]
	}
	if m := timeRe.FindStringSubmatch(rest); m != nil {
		h, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		v.time = &clockTime{h: h, mi: mi}
	}
	switch {
	case v.date == nil && v.time == nil:
		return dateTime{}, false
	case v.date != nil && (v.date.d < 1 || v.date.d > 31 || v.date.m < 1 || v.date.m > 12):
		return dateTime{}, false
	case v.time != nil && (v.time.h > 24 || v.time.mi > 59):
		return dateTime{}, false
	}
	return v, true
}

func two(n int) string { return fmt.Sprintf("%02d", n) }

// formatDate is a calendar date in a language's numeric style; a date
// without its year is written without one.
func formatDate(s DateStyle, d calendarDate) string {
	dd, mm := strconv.Itoa(d.d), strconv.Itoa(d.m)
	if s.Pad {
		dd, mm = two(d.d), two(d.m)
	}
	var parts []string
	if s.Order == "dmy" {
		parts = []string{dd, mm}
		if d.y != nil {
			parts = append(parts, strconv.Itoa(*d.y))
		}
	} else {
		if d.y != nil {
			parts = append(parts, strconv.Itoa(*d.y))
		}
		parts = append(parts, mm, dd)
	}
	return strings.Join(parts, s.Sep) + s.End
}

// formatTime is a clock time on the 24-hour clock ("05:00").
func formatTime(t clockTime) string { return two(t.h) + ":" + two(t.mi) }

// formatDateTime is a date-time in the pack's words and numbers:
// "approx. 25/10/2026, 20:00".
func formatDateTime(p Pack, v dateTime) string {
	var body string
	switch {
	case v.date != nil && v.time != nil:
		body = formatDate(p.Date, *v.date) + p.DateTimeSep + formatTime(*v.time)
	case v.date != nil:
		body = formatDate(p.Date, *v.date)
	default:
		body = formatTime(*v.time)
	}
	if v.approx {
		return p.Approx + " " + body
	}
	return body
}

// formatMeasure is a German measure ("3,5 t") with the page's decimal mark:
// a point in English, a comma, as German writes it, in every other
// language; the unit symbols are international.
func formatMeasure(lang, text string) string {
	t := jsTrim(text)
	if lang == "en" {
		return decimal.ReplaceAllString(t, "$1.$2")
	}
	return t
}
