// Package httpapi serves the contract: POST /v1/translate and GET
// /v1/landings on one listener, health, readiness and metrics on another. No
// log line and no error answer holds a text of a request.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/app/answer"
)

// Service answers the contract's two questions.
type Service interface {
	Translate(ctx context.Context, lang string, texts []answer.Text) []answer.Answer
	Early(ctx context.Context, texts []answer.Text) error
	Landings(cursor string) answer.Landings
}

// Settings bound the requests.
type Settings struct {
	Edition                                       string
	Requests                                      int
	Body                                          int64
	Limits                                        Limits
	AnswerBudget, AnswerBudgetMax, EarlyBudgetMax time.Duration
}

// API is the contract's handler.
type API struct {
	svc  Service
	set  Settings
	log  *slog.Logger
	m    *Metrics
	busy chan struct{}
	mux  *http.ServeMux
}

// New is the contract's handler over svc, counting into m.
func New(svc Service, set Settings, m *Metrics, log *slog.Logger) *API {
	a := &API{svc: svc, set: set, log: log, m: m, busy: make(chan struct{}, max(1, set.Requests)), mux: http.NewServeMux()}
	a.mux.HandleFunc("POST /v1/translate", a.translate)
	a.mux.HandleFunc("GET /v1/landings", a.landings)
	a.mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusNotFound, "not_found", "POST /v1/translate and GET /v1/landings are what there is")
	})
	return a
}

// recorder keeps the status answered.
type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// ServeHTTP answers one request, at most Settings.Requests at a time. A panic
// answers 500; its log line names the panic's type and place and not its
// value, which may hold a text.
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	began, ctx := time.Now(), r.Context()
	rec := &recorder{ResponseWriter: w}
	path := "other"
	if _, pattern := a.mux.Handler(r); pattern != "/" && pattern != "" {
		path = r.URL.Path
	}
	defer func() {
		if p := recover(); p != nil {
			a.log.ErrorContext(ctx, "request failed: the service broke on it", "kind", "request_panicked", "path", path, "type", fmt.Sprintf("%T", p), "stack", string(debug.Stack()))
			if rec.status == 0 {
				fail(rec, http.StatusInternalServerError, "internal", "the service broke on this request")
			}
		}
		a.m.request(path, rec.status, time.Since(began))
	}()
	select {
	case a.busy <- struct{}{}:
		defer func() { <-a.busy }()
	default:
		a.log.WarnContext(ctx, "request refused: as many as limits.requests_max are being answered", "kind", "request_refused_busy", "path", path)
		w.Header().Set("Retry-After", "1")
		fail(rec, http.StatusServiceUnavailable, "busy", "too many requests at once")
		return
	}
	a.mux.ServeHTTP(rec, r)
}

func (a *API) translate(w http.ResponseWriter, r *http.Request) {
	began := time.Now()
	var q Request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, a.set.Body)).Decode(&q); err != nil {
		var long *http.MaxBytesError
		if errors.As(err, &long) {
			fail(w, http.StatusRequestEntityTooLarge, "too_large", "the body is longer than "+strconv.FormatInt(a.set.Body, 10)+" bytes")
			return
		}
		fail(w, http.StatusBadRequest, "bad_request", "the body is not the JSON of a request")
		return
	}
	texts, err := q.check(a.set.Limits)
	if err != nil {
		fail(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	// the budget counts from the request's arrival
	ctx, cancel := context.WithDeadline(r.Context(), began.Add(a.budget(&q)))
	defer cancel()
	out := Response{Edition: a.set.Edition, Texts: []Translated{}}
	if q.Purpose == purposeEarly {
		if err := a.svc.Early(ctx, texts); err != nil {
			a.log.ErrorContext(ctx, "early translation given up: nothing new is translated before an answer shows it, until the next request", "kind", "early_failed", "texts", len(texts), "err", err.Error())
			fail(w, http.StatusServiceUnavailable, "unavailable", "the new messages were not taken; send them again")
			return
		}
		a.m.early(len(texts))
		reply(w, http.StatusOK, out)
		return
	}
	for i, got := range a.svc.Translate(ctx, q.Lang, texts) {
		a.m.text(q.Lang, string(got.State))
		out.Texts = append(out.Texts, Translated{ID: q.Texts[i].ID, State: string(got.State), Text: got.Text, Machine: got.Machine, Terms: got.Terms, LeftOut: got.LeftOut, Ticket: got.Ticket})
	}
	reply(w, http.StatusOK, out)
	a.log.DebugContext(ctx, "answered", "kind", "translated", "lang", q.Lang, "texts", len(texts), "ms", time.Since(began).Milliseconds())
}

// budget is the time the request is given: what it names, within the limits.
func (a *API) budget(q *Request) time.Duration {
	asked := time.Duration(q.BudgetMs) * time.Millisecond
	if q.Purpose == purposeEarly {
		if asked == 0 {
			return a.set.EarlyBudgetMax
		}
		return min(asked, a.set.EarlyBudgetMax)
	}
	if asked == 0 {
		return a.set.AnswerBudget
	}
	return min(asked, a.set.AnswerBudgetMax)
}

func (a *API) landings(w http.ResponseWriter, r *http.Request) {
	got := a.svc.Landings(r.URL.Query().Get("after"))
	reply(w, http.StatusOK, Landings{Next: got.Next, All: got.All, Landed: got.Tickets})
}

func fail(w http.ResponseWriter, status int, code, message string) {
	reply(w, status, Failure{Error: code, Message: message})
}

// reply writes the answer. An error of the write is the caller's going away.
func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(body)
}
