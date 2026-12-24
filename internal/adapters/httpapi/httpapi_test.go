package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/api"
	"github.com/mavrovde/viafrei-translator/internal/app/answer"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// private stands in every text of these tests: no log line and no error
// answer may hold it.
const private = "Geheimwort"

type fake struct {
	lang   string
	texts  []answer.Text
	budget time.Duration
	early  int
	err    error
	do     func()
	after  string
}

func (f *fake) Translate(ctx context.Context, lang string, texts []answer.Text) []answer.Answer {
	at, _ := ctx.Deadline()
	f.lang, f.texts, f.budget = lang, texts, time.Until(at)
	if f.do != nil {
		f.do()
	}
	out := make([]answer.Answer, len(texts))
	for i := range out {
		out[i] = answer.Answer{Result: translation.Result{State: translation.Pending, Terms: []string{"<closed>"}, LeftOut: true}, Ticket: "t"}
	}
	return out
}

func (f *fake) Early(ctx context.Context, texts []answer.Text) error {
	at, _ := ctx.Deadline()
	f.early, f.budget = f.early+len(texts), time.Until(at)
	return f.err
}

func (f *fake) Landings(cursor string) answer.Landings {
	f.after = cursor
	return answer.Landings{Next: "e-1", Tickets: []string{"t"}}
}

func serving(f *fake) (*API, *Metrics, *bytes.Buffer) {
	var log bytes.Buffer
	m := NewMetrics(func() []Gauge {
		return []Gauge{{Name: "g", Help: "G.", Value: 1.5}, {Name: "c_total", Help: "C.", Counter: true, Value: 2}}
	})
	return New(f, Settings{Edition: "ed", Requests: 1, Body: 2000, Limits: Limits{Texts: 2, Text: 60},
		AnswerBudget: time.Second, AnswerBudgetMax: 2 * time.Second, EarlyBudgetMax: 20 * time.Second}, m, slog.New(slog.NewJSONHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))), m, &log
}

func ask(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

const one = `{"id":"a","text":"` + private + `","kind":"message","authors":["x"]`

func TestAnAnswersTexts(t *testing.T) {
	f := &fake{}
	a, m, log := serving(f)
	w := ask(a, "POST", "/v1/translate", `{"lang":"en","budgetMs":1500,"later":1,"texts":[`+one+`,"lines":["l"],"under":"u","names":{"road":"r","section":"s","direction":"d","place":"p","junction":"j"},"point":{"lat":50,"lon":8},"askStreet":true}]}`)
	want := `{"edition":"ed","texts":[{"id":"a","state":"pending","terms":["<closed>"],"leftOut":true,"ticket":"t"}]}` + "\n"
	if w.Code != 200 || w.Body.String() != want || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	text := answer.Text{Text: private, Lines: []string{"l"}, Under: "u", Kind: answer.Message, AskStreet: true, Point: &translation.Point{Lat: 50, Lon: 8},
		Row: translation.Row{Road: "r", Section: "s", Direction: "d", Place: "p", Junction: "j"}}
	if f.lang != "en" || !reflect.DeepEqual(f.texts, []answer.Text{text}) || f.budget > 1500*time.Millisecond || f.budget < time.Second {
		t.Errorf("%s %+v %v", f.lang, f.texts, f.budget)
	}
	ask(a, "POST", "/v1/translate", `{"lang":"en","budgetMs":99999,"texts":[]}`)
	if f.budget > 2*time.Second || f.budget < time.Second {
		t.Errorf("over the limit: %v", f.budget)
	}
	if w := ask(a, "POST", "/v1/translate", `{"lang":"en"}`); w.Body.String() != `{"edition":"ed","texts":[]}`+"\n" || f.budget > time.Second {
		t.Errorf("no texts: %s %v", w.Body, f.budget)
	}
	var b strings.Builder
	m.write(&b)
	for _, line := range []string{`translator_requests_total{path="/v1/translate",status="200"} 3`, `translator_texts_total{lang="en",state="pending"} 1`,
		`translator_request_seconds_bucket{path="/v1/translate",le="+Inf"} 3`, `translator_request_seconds_count{path="/v1/translate"} 3`, "# TYPE g gauge\ng 1.5", "# TYPE c_total counter\nc_total 2"} {
		if !strings.Contains(b.String(), line+"\n") {
			t.Errorf("no %q in\n%s", line, b.String())
		}
	}
	if strings.Contains(log.String(), private) || !strings.Contains(log.String(), `"kind":"translated"`) {
		t.Errorf("log: %s", log)
	}
}

func TestEarlyTexts(t *testing.T) {
	f := &fake{}
	a, _, log := serving(f)
	if w := ask(a, "POST", "/v1/translate", `{"purpose":"early","texts":[`+one+`}]}`); w.Code != 200 || f.early != 1 || f.budget < 10*time.Second {
		t.Errorf("%d %s, %d taken in %v", w.Code, w.Body, f.early, f.budget)
	}
	f.err = errors.New("down")
	if w := ask(a, "POST", "/v1/translate", `{"purpose":"early","budgetMs":100}`); w.Code != 503 || !strings.Contains(w.Body.String(), `"unavailable"`) || f.budget > time.Second || !strings.Contains(log.String(), "early_failed") {
		t.Errorf("%d %s in %v: %s", w.Code, w.Body, f.budget, log)
	}
}

func TestLandings(t *testing.T) {
	f := &fake{}
	a, _, _ := serving(f)
	if w := ask(a, "GET", "/v1/landings?after=e-0", ""); w.Body.String() != `{"next":"e-1","all":false,"landed":["t"]}`+"\n" || f.after != "e-0" {
		t.Errorf("%s after %q", w.Body, f.after)
	}
}

func TestWhatIsRefused(t *testing.T) {
	f := &fake{}
	a, _, log := serving(f)
	texts := func(s string) string { return `{"lang":"en","texts":[` + s + `]}` }
	for body, says := range map[string]string{
		`{"lang":"en","texts":[` + private:  "not the JSON",
		`{"lang":"de"}`:                     "lang is no language",
		`{"lang":"en","purpose":"x"}`:       "purpose must be",
		`{"lang":"en","budgetMs":-1}`:       "budgetMs",
		texts(one + `},{},{}`):              "at most 2 texts",
		texts(`{"text":"` + private + `"}`): "texts[0]: id",
		texts(one + `},` + one + `}`):       "texts[1]: id",
		texts(`{"id":"a","text":"` + private + `","kind":"poem","authors":["x"]}`):                     "texts[0]: kind",
		texts(`{"id":"a","text":"` + private + `","kind":"message"}`):                                  "texts[0]: authors",
		texts(`{"id":"a","text":"` + private + `","kind":"message","authors":[" "]}`):                  "texts[0]: authors",
		texts(one + `,"under":"` + strings.Repeat("ä", 51) + `"}`):                                     "longer than 60",
		texts(one + `,"lines":["` + strings.Repeat("ä", 61) + `"]}`):                                   "longer than 60",
		texts(one + `,"point":{"lat":91,"lon":8}}`):                                                    "point lies outside",
		texts(one + `,"point":{"lat":50,"lon":-181}}`):                                                 "point lies outside",
		`{"lang":"en","purpose":"early","texts":[{"id":"a","text":"` + private + `","kind":"hours"}]}`: "authors",
	} {
		w := ask(a, "POST", "/v1/translate", body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), says) || strings.Contains(w.Body.String(), private) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if w := ask(a, "POST", "/v1/translate", texts(one+`,"under":"`+strings.Repeat("x", 50)+`"}`)); w.Code != 200 {
		t.Errorf("60 characters: %d %s", w.Code, w.Body)
	}
	f.texts = nil
	if w := ask(a, "POST", "/v1/translate", texts(strings.Repeat(" ", 2000))); w.Code != 413 || f.texts != nil {
		t.Errorf("a long body: %d %s", w.Code, w.Body)
	}
	for _, r := range [][2]string{{"GET", "/v1/translate"}, {"GET", "/" + private}} {
		if w := ask(a, r[0], r[1], ""); w.Code != 404 {
			t.Errorf("%v: %d", r, w.Code)
		}
	}
	if strings.Contains(log.String(), private) {
		t.Errorf("log: %s", log)
	}
}

func TestOneRequestTooManyIsBusy(t *testing.T) {
	f := &fake{}
	a, _, log := serving(f)
	f.do = func() {
		if w := ask(a, "GET", "/v1/landings", ""); w.Code != 503 || !strings.Contains(w.Body.String(), `"busy"`) || w.Header().Get("Retry-After") != "1" {
			t.Errorf("the second at once: %d %s", w.Code, w.Body)
		}
	}
	ask(a, "POST", "/v1/translate", `{"lang":"en"}`)
	if w := ask(a, "GET", "/v1/landings", ""); w.Code != 200 || !strings.Contains(log.String(), "request_refused_busy") {
		t.Errorf("afterwards: %d", w.Code)
	}
}

// A request the service breaks on answers 500 and gives its place back; the
// log names the panic's type and not its value.
func TestABrokenRequestAnswers500(t *testing.T) {
	f := &fake{do: func() { panic("on " + private) }}
	a, _, log := serving(f)
	for range 2 {
		if w := ask(a, "POST", "/v1/translate", `{"lang":"en"}`); w.Code != 500 || !strings.Contains(w.Body.String(), `"internal"`) {
			t.Errorf("%d %s", w.Code, w.Body)
		}
	}
	if s := log.String(); strings.Contains(s, private) || !strings.Contains(s, `"type":"string"`) || !strings.Contains(s, "request_panicked") {
		t.Errorf("log: %s", s)
	}
}

func TestHealthAndReadiness(t *testing.T) {
	var down error
	o := NewOps(Health{Version: "v", Commit: "c", Edition: "e"}, NewMetrics(nil), func(context.Context) error { return down }, time.Second)
	expect := func(path string, status int, says ...string) {
		t.Helper()
		w := ask(o, "GET", path, "")
		for _, s := range says {
			if w.Code != status || !strings.Contains(w.Body.String(), s) {
				t.Errorf("%s: %d %s", path, w.Code, w.Body)
			}
		}
	}
	expect("/healthz", 200, `"status":"ok"`, `"edition":"e"`)
	expect("/readyz", 200, `"status":"ready"`, `"database":"ok"`)
	down = errors.New("no")
	expect("/readyz", 200, `"status":"ready"`, `"database":"unreachable"`)
	expect("/metrics", 200, "# TYPE translator_requests_total counter")
	o.Stopping()
	expect("/readyz", 503, `"status":"stopping"`)
	expect("/healthz", 200, `"status":"ok"`)
	if w := ask(NewOps(Health{}, NewMetrics(nil), nil, time.Second), "GET", "/readyz", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"database":"none"`) {
		t.Errorf("without a database: %s", w.Body)
	}
}

// TestTheContractIsWhatIsServed: api/openapi.json names exactly the fields the
// code reads and writes, their required ones, the kinds, the states and the
// languages.
func TestTheContractIsWhatIsServed(t *testing.T) {
	var doc struct {
		Paths      map[string]map[string]any
		Components struct{ Schemas map[string]schema }
	}
	if err := json.Unmarshal(api.OpenAPI, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Paths["/v1/translate"]["post"] == nil || doc.Paths["/v1/landings"]["get"] == nil || len(doc.Paths) != 2 {
		t.Errorf("paths: %v", doc.Paths)
	}
	types := []any{Request{}, Text{}, Names{}, Point{}, Response{}, Translated{}, Landings{}, Failure{}}
	if len(types) != len(doc.Components.Schemas) {
		t.Errorf("%d schemas for %d types", len(doc.Components.Schemas), len(types))
	}
	for _, v := range types {
		typ := reflect.TypeOf(v)
		doc.Components.Schemas[typ.Name()].describes(t, typ)
	}
	enum := func(schema, field string) []string { return doc.Components.Schemas[schema].Properties[field].Enum }
	var all []string
	for _, k := range answer.Kinds {
		all = append(all, string(k))
	}
	if !slices.Equal(enum("Text", "kind"), all) {
		t.Errorf("kinds %v", enum("Text", "kind"))
	}
	all = nil
	for _, s := range append(slices.Clone(translation.States), answer.Names) {
		all = append(all, string(s))
	}
	if !slices.Equal(enum("Translated", "state"), all) {
		t.Errorf("states %v", enum("Translated", "state"))
	}
	if got := slices.Sorted(maps.Keys(translation.Routes)); !slices.Equal(enum("Request", "lang"), got) {
		t.Errorf("languages %v", got)
	}
}

// schema is an object of the contract.
type schema struct {
	Required   []string
	Properties map[string]struct {
		Type string
		Ref  string `json:"$ref"`
		Enum []string
	}
}

// describes holds a schema to the type that is read or written.
func (s schema) describes(t *testing.T, typ reflect.Type) {
	t.Helper()
	kinds := map[reflect.Kind]string{reflect.String: "string", reflect.Int: "integer", reflect.Float64: "number", reflect.Bool: "boolean", reflect.Slice: "array"}
	var names, always []string
	for i := range typ.NumField() {
		name, more, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		names = append(names, name)
		if more == "" {
			always = append(always, name)
		}
		if p := s.Properties[name]; p.Ref == "" && p.Type != kinds[typ.Field(i).Type.Kind()] {
			t.Errorf("%s.%s is %s, the contract says %s", typ.Name(), name, typ.Field(i).Type, p.Type)
		}
	}
	slices.Sort(names)
	if got := slices.Sorted(maps.Keys(s.Properties)); !slices.Equal(got, names) {
		t.Errorf("%s has %v, the contract %v", typ.Name(), names, got)
	}
	if answers := []string{"Response", "Translated", "Landings", "Failure"}; slices.Contains(answers, typ.Name()) && !slices.Equal(s.Required, always) {
		t.Errorf("%s always has %v, the contract requires %v", typ.Name(), always, s.Required)
	}
}
