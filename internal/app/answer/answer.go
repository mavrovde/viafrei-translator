// Package answer translates the texts of one answer: it plans each (the
// reviewed tables, every other sentence masked with its row's names and
// keyed), reads the stored translations once for all of them and answers what
// is there. What is missing is handed to the fill and shown pending; an answer
// never waits for a model.
//
// Whether a text may be translated is not decided here: the caller decides it
// from its source's stated facts and never sends one that may not be.
package answer

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/app/translate"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// Reads reads what an answer needs of the database.
type Reads interface {
	// Translations are the stored translations of keys in lang under model.
	Translations(ctx context.Context, lang, model string, keys []string) (map[string]string, error)
	// StreetsNear is the nearest street within maxM metres of each point, by
	// its key.
	StreetsNear(ctx context.Context, keys []string, at []translation.Point, maxM float64) (map[string]string, error)
}

// Fill is the background fill: the sentences an answer misses are handed to
// it, never awaited, and the rows it read are touched. Early hands over those
// no answer has shown yet, in the place of the ones before.
type Fill interface {
	Early(langs []string, jobs []translation.Job)
	Enqueue(translation.Job) translate.Result
	// Renew hands over a sentence of a message shown in a translation held
	// from before: asked when no reader waits for one, the most shown first.
	Renew(translation.Job)
	Touch(lang, model string, keys []string)
	// Mark is the moment the cache is read at; Landed whether it holds the
	// translation of one of keys in lang that it did not then.
	Mark() uint64
	Landed(mark uint64, lang string, keys []string) bool
}

// Kind is what a text is, which decides how it is planned and how soon its
// sentences are asked for.
type Kind string

// The kinds: a message's own text; one beside the messages (a title, a cause);
// one that says only where, whose names stay as published; one beside them
// that is no road message and tells no journey (works in a city, a lift's
// place); a sign's words, none when they are names and figures alone; days and
// hours alone; a service alert's headline; and what a source says of an entry
// of the road context, whose words before the first semicolon name its town.
const (
	Message Kind = "message"
	Beside  Kind = "beside"
	Place   Kind = "place"
	Words   Kind = "words"
	Sign    Kind = "sign"
	Hours   Kind = "hours"
	Alert   Kind = "alert"
	Context Kind = "context"
)

// Kinds lists every kind.
var Kinds = []Kind{Message, Beside, Place, Words, Sign, Hours, Alert, Context}

// Text is one text to translate, already cleaned by the caller: its German,
// the same text in its publisher's lines (used only when together they are the
// text word for word), a second text that stands on a line of its own under it,
// the fields of its row that name places, and its point. AskStreet names it by
// the nearest street of that point too, when its row names neither a road nor a
// stretch.
type Text struct {
	Text      string
	Lines     []string
	Under     string
	Kind      Kind
	Row       translation.Row
	Point     *translation.Point
	AskStreet bool
}

// Names is the state of a text nothing of which is translated: names and
// figures alone, or a place or hours the tables do not read. It is shown as
// published, with no mark of a translation.
const Names translation.State = "names"

// Answer is one text's answer. Ticket names the pending text for Landings;
// empty when there is none to wait for.
type Answer struct {
	translation.Result
	Ticket string
}

// Settings bound the service.
type Settings struct {
	// StreetNearM is how far a street may lie from a text's point and still
	// name it; StreetReads how many texts of one answer get that read.
	StreetNearM float64
	StreetReads int
	// PlanWorkers is how many texts are planned at once, PlansMax how many
	// finished plans are kept.
	PlanWorkers, PlansMax int
	// Length is how long a translation may be: a stored one that is longer is
	// not shown.
	Length  translation.Length
	Tickets TicketSettings
	Early   EarlySettings
}

// Service translates the texts of answers.
type Service struct {
	reads   Reads
	fill    Fill
	set     Settings
	log     *slog.Logger
	readers *readers
	plans   *plans
	tickets *tickets

	// earlyMu lets one request for early translation run at a time; settled
	// are the texts the last one found held whole.
	earlyMu sync.Mutex
	settled map[string]bool
}

// New is a service reading through reads (nil: no database, only the tables
// translate) and handing over to fill (nil: nothing is stored or asked, and
// what the store holds is still shown).
func New(reads Reads, fill Fill, set Settings, now func() time.Time, log *slog.Logger) *Service {
	return &Service{reads: reads, fill: fill, set: set, log: log, readers: newReaders(set.Early, now), plans: newPlans(set.PlansMax), tickets: newTickets(set.Tickets, fill, now)}
}

// message is a text as the plan and the rank read it; ok is false when nothing
// of it is to be translated.
func (t Text) message() (m translation.Message, ok bool) {
	m = translation.Message{Text: strings.Join(marks(t), "\n"), Under: t.Under, Row: t.Row, At: t.Point, Beside: t.Kind != Message}
	switch t.Kind {
	case Place:
		m.Place = true
	case Hours:
		m.Hours = true
	case Alert:
		m.Plain = true
	case Words:
		m.Streets = true
	case Sign:
		m.Streets = true
		if translation.NamesAlone(t.Text) {
			return m, false
		}
	case Context:
		m.Streets = true
		if translation.NamesAlone(t.Text) && !strings.ContainsAny(t.Text, "0123456789") {
			return m, false
		}
		if town, _, more := strings.Cut(t.Text, ";"); more && translation.NamesAlone(town) {
			m.Row.Section = town
		}
	}
	return m, m.Text != ""
}

// marks are a text's texts: its own and the one under it.
func marks(t Text) []string {
	return slices.DeleteFunc([]string{t.Text, t.Under}, func(s string) bool { return s == "" })
}

// noteOf is all a text says, on one line.
func noteOf(t Text) string { return strings.Join(marks(t), " ") }

// linesOf are a text's lines: those its publisher broke it into, when together
// they are the text word for word; else the text is one line.
func linesOf(lines []string, text string) []string {
	if strings.Join(lines, " ") != text {
		return []string{text}
	}
	return lines
}

// Translate answers the texts in lang, a language translation.Routes serves,
// in their order. Each is planned and the stored translations read once for
// all of them, whether a fill runs here or not. A text whose every sentence the
// tables or the store answer is done (machine-translated when it has a
// sentence of the store), else none without a fill, else pending with its
// missing sentences handed to the fill. A store that cannot be read is read as
// empty. The safety glossary's words go to no machine: every answer names the
// text's terms in the language, with, unless done, whether words outside the
// glossary are left out. A text whose sentences are not all held but that is
// held as it was keyed before (translation.HeldPlansOf) is answered with that
// translation, and its missing sentences are handed over to be asked when no
// reader waits (Renew).
//
// A text not planned when ctx reaches its deadline is pending with no ticket
// and no terms: asked again, it goes on with the plans kept from now.
func (s *Service) Translate(ctx context.Context, lang string, texts []Text) []Answer {
	model, _ := translation.CacheModel(lang)
	msgs, some := s.messages(ctx, texts)
	planned := s.planAll(ctx, lang, texts, msgs, some)
	var keys []string
	seen := map[string]bool{}
	for _, p := range planned {
		if p != nil {
			keys = p.wanted(keys, seen)
		}
	}
	cached, long, mark, gone := s.cached(ctx, lang, model, keys, planned)
	out := make([]Answer, len(texts))
	for i, p := range planned {
		switch p {
		case nil:
			out[i] = Answer{Result: translation.Result{State: translation.Pending, Lang: lang}}
		case nothing:
			out[i] = Answer{Result: translation.Result{State: Names, Lang: lang}}
		default:
			out[i] = s.assemble(p, lang, msgs[i], cached, long, mark, gone)
		}
	}
	return out
}

// cached are the stored translations of keys, those of them left out because
// they are none (dropLong), the fill's mark from before they were read, and whether the request's caller went away (its context cancelled,
// no deadline): nobody sees its answer, so none of its sentences is handed to
// the fill or counted as shown pending.
func (s *Service) cached(ctx context.Context, lang, model string, keys []string, plans []*plan) (cached map[string]string, long map[string]bool, mark uint64, gone bool) {
	cached, gone = map[string]string{}, cancelled(ctx)
	if s.reads == nil || len(keys) == 0 || gone {
		return cached, nil, 0, gone
	}
	if s.fill != nil {
		mark = s.fill.Mark()
	}
	got, err := s.reads.Translations(ctx, lang, model, keys)
	gone = cancelled(ctx)
	switch {
	case err != nil && gone:
		s.log.WarnContext(ctx, "translation cache read cancelled: the caller went away, nothing handed to the fill", "kind", "translation_read_cancelled", "err", err.Error())
	case err != nil:
		s.log.WarnContext(ctx, "translation cache unreadable: read as empty, its sentences pending", "kind", "translation_read_failed", "err", err.Error())
	default:
		cached = got
	}
	if !gone {
		s.readers.asked(lang)
	}
	long = s.dropLong(plans, cached)
	if s.fill != nil && len(cached) > 0 {
		s.fill.Touch(lang, model, slices.Sorted(maps.Keys(cached)))
	}
	return cached, long, mark, gone
}

// dropLong takes out of cached every translation longer than its German text
// allows (Settings.Length) and is the keys it took: the texts they belong to
// stay German, and none of their sentences is asked. Their rows stay stored
// and are not touched, so one goes with the rows no longer used and its
// sentence is asked again: the new translation is held to the same length.
func (s *Service) dropLong(plans []*plan, cached map[string]string) map[string]bool {
	long := map[string]bool{}
	drop := func(p translation.Plan) {
		for _, one := range p.Sentences {
			if text, ok := cached[one.Key]; ok && !one.Templated && s.set.Length.TooLong(one.Masked.Text, text) {
				long[one.Key] = true
				delete(cached, one.Key)
			}
		}
	}
	for _, p := range plans {
		if p != nil {
			drop(p.lines)
			for _, h := range p.held {
				drop(h)
			}
		}
	}
	return long
}

// assemble answers one planned text from the stored sentences.
func (s *Service) assemble(p *plan, lang string, m translation.Message, cached map[string]string, long map[string]bool, mark uint64, gone bool) Answer {
	german := func(k translation.Sentence) bool { return overLimit(k) || long[k.Key] }
	text, missing, done := p.assemble(cached)
	r := translation.Result{Lang: lang, Terms: p.terms}
	switch {
	case done:
		if s.fill != nil && !gone && !slices.ContainsFunc(missing, german) {
			for _, k := range missing {
				s.fill.Renew(jobOf(k, lang, m, p.rank))
			}
		}
		r.State, r.Text, r.Machine = translation.Done, text, p.machine
		return Answer{Result: r}
	case s.fill == nil || slices.ContainsFunc(missing, german):
		// no fill, or a sentence no translation could carry or whose stored
		// one is none: German
		r.State, r.LeftOut = translation.None, p.outside
		return Answer{Result: r}
	}
	r.State, r.LeftOut = translation.Pending, p.outside
	if gone {
		return Answer{Result: r}
	}
	waited := make([]string, len(missing))
	for i, k := range missing {
		s.fill.Enqueue(jobOf(k, lang, m, p.rank))
		waited[i] = k.Key
	}
	return Answer{Result: r, Ticket: s.tickets.issue(mark, lang, waited)}
}

// messages are the texts as they are planned, and which of them say anything
// to translate, with the street read near each that asks one.
func (s *Service) messages(ctx context.Context, texts []Text) ([]translation.Message, []bool) {
	msgs, some := make([]translation.Message, len(texts)), make([]bool, len(texts))
	for i, t := range texts {
		msgs[i], some[i] = t.message()
	}
	s.streetsAt(ctx, texts, msgs, some)
	return msgs, some
}

// streetsAt sets on the rows of the texts that ask it the street near their
// point: within StreetNearM metres, the first StreetReads such texts in the
// answer's order, in one read. A read that fails names none.
func (s *Service) streetsAt(ctx context.Context, texts []Text, msgs []translation.Message, some []bool) {
	if s.reads == nil {
		return
	}
	var keys []string
	var at []translation.Point
	var asked []int
	for i, t := range texts {
		if len(keys) == s.set.StreetReads {
			break
		}
		if t.AskStreet && t.Point != nil && some[i] {
			keys, at, asked = append(keys, strconv.Itoa(i)), append(at, *t.Point), append(asked, i)
		}
	}
	if len(keys) == 0 {
		return
	}
	streets, err := s.reads.StreetsNear(ctx, keys, at, s.set.StreetNearM)
	switch {
	case err != nil && cancelled(ctx):
		s.log.WarnContext(ctx, "street read cancelled: the caller went away, no street names a text", "kind", "translation_street_read_cancelled", "err", err.Error())
		return
	case err != nil:
		s.log.WarnContext(ctx, "street read failed: no street names a text", "kind", "translation_street_read_failed", "err", err.Error())
		return
	}
	for _, i := range asked {
		msgs[i].Row = withStreet(msgs[i].Row, streets[strconv.Itoa(i)])
	}
}

// withStreet is a row with the street read near it: set only when the row
// names neither a stretch nor a road and the street is not blank.
func withStreet(r translation.Row, street string) translation.Row {
	if r.Section == "" && r.Road == "" && strings.TrimSpace(street) != "" {
		r.NearStreet = street
	}
	return r
}

// planAll plans the texts, Settings.PlanWorkers at a time, until ctx ends: nil
// for one not planned by then, nothing for one that says nothing to translate.
func (s *Service) planAll(ctx context.Context, lang string, texts []Text, msgs []translation.Message, some []bool) []*plan {
	out := make([]*plan, len(texts))
	var next atomic.Int64
	var broke atomic.Pointer[any]
	var wg sync.WaitGroup
	work := func() {
		defer func() {
			if p := recover(); p != nil {
				broke.Store(&p)
			}
		}()
		for {
			i := int(next.Add(1)) - 1
			if i >= len(texts) || ctx.Err() != nil {
				return
			}
			if out[i] = nothing; some[i] {
				out[i] = s.plans.of(lang, texts[i], msgs[i])
			}
		}
	}
	for range min(max(1, s.set.PlanWorkers), len(texts)) {
		wg.Go(work)
	}
	wg.Wait()
	if p := broke.Load(); p != nil {
		panic(*p) // on the request's own goroutine, whose handler answers it
	}
	return out
}

// jobOf is a missing sentence of a text of rank as the fill takes it.
func jobOf(k translation.Sentence, lang string, of translation.Message, rank translation.Rank) translation.Job {
	return translation.Job{Rank: rank, At: of.At, Key: k.Key, Lang: lang, Text: k.Masked.Text, Slots: len(k.Masked.Slots), Kinds: k.Masked.Kinds()}
}

// cancelled reports whether ctx was cancelled: its caller went away. A
// context whose deadline passed is not: that read ran out of time.
func cancelled(ctx context.Context) bool { return errors.Is(ctx.Err(), context.Canceled) }

// overLimit is a sentence with more placeholders than a translation can
// carry (translation.MaxSlots): never asked, its text stays German.
func overLimit(s translation.Sentence) bool { return len(s.Masked.Slots) > translation.MaxSlots }
