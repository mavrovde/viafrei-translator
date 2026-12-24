package httpapi

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/mavrovde/viafrei-translator/internal/app/answer"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// The purposes of a request: the texts of one answer a reader waits for, or
// the new messages an answer would show, to be translated before one does.
const (
	purposeAnswer = "answer"
	purposeEarly  = "early"
)

// Request is the body of POST /v1/translate (api/openapi.json says what each
// field means; a test holds the two equal).
type Request struct {
	Lang     string `json:"lang"`
	Purpose  string `json:"purpose"`
	BudgetMs int    `json:"budgetMs"`
	Texts    []Text `json:"texts"`
}

// Text is one German text of a request.
type Text struct {
	ID        string   `json:"id"`
	Text      string   `json:"text"`
	Lines     []string `json:"lines"`
	Under     string   `json:"under"`
	Kind      string   `json:"kind"`
	Authors   []string `json:"authors"`
	Names     Names    `json:"names"`
	Point     *Point   `json:"point"`
	AskStreet bool     `json:"askStreet"`
}

// Names are the names the text's row carries; they stay as published.
type Names struct {
	Road      string `json:"road"`
	Section   string `json:"section"`
	Direction string `json:"direction"`
	Place     string `json:"place"`
	Junction  string `json:"junction"`
}

// Point is where the text's place lies, in degrees.
type Point struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// Response is the answer of POST /v1/translate.
type Response struct {
	Edition string       `json:"edition"`
	Texts   []Translated `json:"texts"`
}

// Translated is the answer for one text.
type Translated struct {
	ID      string   `json:"id"`
	State   string   `json:"state"`
	Text    string   `json:"text,omitempty"`
	Machine bool     `json:"machine,omitempty"`
	Terms   []string `json:"terms,omitempty"`
	LeftOut bool     `json:"leftOut,omitempty"`
	Ticket  string   `json:"ticket,omitempty"`
}

// Landings is the answer of GET /v1/landings.
type Landings struct {
	Next   string   `json:"next"`
	All    bool     `json:"all"`
	Landed []string `json:"landed"`
}

// Failure is every answer that is no success.
type Failure struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

// Limits bound one request's content.
type Limits struct{ Texts, Text int }

// check reads the request's texts. Its error says what is wrong with which
// text by its place in the list, and quotes nothing of it.
func (q *Request) check(l Limits) ([]answer.Text, error) {
	q.Purpose = cmp.Or(q.Purpose, purposeAnswer)
	if q.Purpose != purposeAnswer && q.Purpose != purposeEarly {
		return nil, fmt.Errorf("purpose must be %s or %s", purposeAnswer, purposeEarly)
	}
	if _, ok := translation.Routes[q.Lang]; !ok && q.Purpose == purposeAnswer {
		return nil, fmt.Errorf("lang is no language this service translates into")
	}
	if q.BudgetMs < 0 {
		return nil, fmt.Errorf("budgetMs must not be negative")
	}
	if len(q.Texts) > l.Texts {
		return nil, fmt.Errorf("at most %d texts in one request", l.Texts)
	}
	kinds := map[string]answer.Kind{}
	for _, k := range answer.Kinds {
		kinds[string(k)] = k
	}
	out, ids := make([]answer.Text, len(q.Texts)), make(map[string]bool, len(q.Texts))
	for i, t := range q.Texts {
		kind, known := kinds[t.Kind]
		if err := t.check(ids[t.ID], known, l.Text); err != nil {
			return nil, fmt.Errorf("texts[%d]: %w", i, err)
		}
		ids[t.ID] = true
		out[i] = answer.Text{Text: t.Text, Lines: t.Lines, Under: t.Under, Kind: kind, AskStreet: t.AskStreet,
			Row: translation.Row{Road: t.Names.Road, Place: t.Names.Place, Junction: t.Names.Junction, Section: t.Names.Section, Direction: t.Names.Direction}}
		if t.Point != nil {
			out[i].Point = &translation.Point{Lat: t.Point.Lat, Lon: t.Point.Lon}
		}
	}
	return out, nil
}

// check is what is wrong with one text: used says that its id was given
// before, known that its kind is one of the service's.
func (t Text) check(used, known bool, most int) error {
	lines := 0
	for _, s := range t.Lines {
		lines += utf8.RuneCountInString(s)
	}
	switch {
	case t.ID == "" || used:
		return errors.New("id must be given and used once")
	case !known:
		return errors.New("kind is none this service knows")
	case strings.TrimSpace(strings.Join(t.Authors, "")) == "":
		return errors.New("authors must name who wrote the text: a text of an unknown author is not translated")
	case utf8.RuneCountInString(t.Text)+utf8.RuneCountInString(t.Under) > most || lines > most:
		return fmt.Errorf("longer than %d characters", most)
	case t.Point != nil && !t.Point.inTheWorld():
		return errors.New("point lies outside the world")
	}
	return nil
}

func (p Point) inTheWorld() bool {
	return p.Lat >= -90 && p.Lat <= 90 && p.Lon >= -180 && p.Lon <= 180
}
