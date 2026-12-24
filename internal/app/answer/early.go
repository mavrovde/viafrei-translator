package features

import (
	"cmp"
	"context"
	"maps"
	"math"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// EarlySettings are those of the translation of new messages before an
// answer shows them (EarlyPass, #105 E1).
type EarlySettings struct {
	// Languages is how many languages, those the readers ask most, are
	// translated into; 0 switches the pass off.
	Languages int
	// Every is the time between two passes; Window how long ago a message
	// may have changed or come into force to be new; Messages how many one
	// pass reads, the newest first.
	Every, Window time.Duration
	Messages      int
	// Memory is the time after which an asking counts half in the choice
	// of the languages.
	Memory time.Duration
}

// readers counts the languages the answers' translations are asked in. An
// asking counts one and fades: half after EarlySettings.Memory. Nothing is
// kept beyond the process: a new one has no language, and translates nothing
// early, until its first readers ask.
type readers struct {
	set  EarlySettings
	now  func() time.Time
	mu   sync.Mutex
	asks map[string]float64
	at   time.Time
}

// forgotten is the count under which a language is asked no longer.
const forgotten = 0.1

func newReaders(set EarlySettings, now func() time.Time) *readers {
	return &readers{set: set, now: now, asks: map[string]float64{}}
}

// asked counts one answer's asking of lang.
func (r *readers) asked(lang string) {
	if r.set.Languages == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fade()
	r.asks[lang]++
}

// fade lets the counts fade to now. Under r.mu.
func (r *readers) fade() {
	now := r.now()
	by := math.Exp2(-float64(now.Sub(r.at)) / float64(r.set.Memory))
	r.at = now
	for lang, n := range r.asks {
		r.asks[lang] = n * by
	}
	maps.DeleteFunc(r.asks, func(_ string, n float64) bool { return n < forgotten })
}

// most are the languages asked most, at most EarlySettings.Languages, the
// most asked first.
func (r *readers) most() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fade()
	out := slices.SortedFunc(maps.Keys(r.asks), func(a, b string) int {
		return cmp.Or(cmp.Compare(r.asks[b], r.asks[a]), cmp.Compare(a, b))
	})
	return out[:min(len(out), r.set.Languages)]
}

// KeyReader reads a key's record by its id.
type KeyReader interface {
	Lookup(ctx context.Context, id string) (access.Record, error)
}

// KeepEarly runs EarlyPass every EarlySettings.Every until ctx ends, for the
// key id (the site's), read anew each time. It returns at once when the pass
// is off, no fill runs here or no key is named.
func (s *Service) KeepEarly(ctx context.Context, keys KeyReader, id string) {
	if s.set.Early.Languages == 0 || s.repos.TranslationFill == nil || s.repos.Translations == nil {
		return
	}
	if id == "" {
		s.log.Info("no message is translated before it is shown: no site key (db.kept_key_id)", "kind", "translation_early_off")
		return
	}
	t := time.NewTicker(s.set.Early.Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.earlyOnce(ctx, keys, id)
		}
	}
}

// earlyOnce is one pass for the key id; one that fails is logged and the
// next one reads anew. Whatever fails, what was handed over before is taken
// back: a source may have been held since. Its reads wait behind every
// request's.
func (s *Service) earlyOnce(ctx context.Context, keys KeyReader, id string) {
	defer func() {
		if p := recover(); p != nil {
			s.repos.TranslationFill.Early(nil, nil)
			s.log.Error("the pass over the new messages panicked", "kind", "translation_early_failed", "panic", p, "stack", string(debug.Stack()))
		}
	}()
	key, err := keys.Lookup(ctx, id)
	if err == nil {
		ctx = admission.WithCaller(ctx, admission.Caller{Tier: admission.Bulk, Key: "translation-early", Most: 1})
		err = s.EarlyPass(access.WithAudience(ctx, key.Audience), key)
	}
	if err != nil {
		s.repos.TranslationFill.Early(nil, nil)
		s.log.Warn("the new messages were not read: none is translated before it is shown until the next pass", "kind", "translation_early_failed", "err", err.Error())
	}
}

// EarlyPass hands the fill the sentences of the new messages the cache does
// not hold, in the languages the readers ask most, so that they are
// translated before an answer shows them (#105 E1). The messages are those
// an answer for key would list now, read under its licence gate, planned as
// a page of no place plans them (messagesOf, plan): one whose words may not
// be translated, or whose translation could not be credited as its licence
// asks, is not handed over. What is handed over takes the place of what was
// before, so a message that ended, or a source held since, is not asked. A
// page of a place whose own name stands in a message masks that name too,
// and asks for the sentence itself.
func (s *Service) EarlyPass(ctx context.Context, key access.Record) error {
	fill, set := s.repos.TranslationFill, s.set.Early
	langs := s.readers.most()
	if len(langs) == 0 {
		fill.Early(nil, nil)
		return nil
	}
	items, err := s.newMessages(ctx, key)
	if err != nil {
		return err
	}
	if len(items) == set.Messages {
		s.log.Info("more new messages than one pass reads: the oldest wait for an answer", "kind", "translation_early_full", "messages", set.Messages)
	}
	ctx = WithMessageLanguage(ctx, langs[0])
	msgs, asks := s.messagesOf(ctx, items, "")
	// one read names the streets of at most StreetReads messages
	most := max(1, s.set.StreetReads)
	for i := 0; i < len(msgs); i += most {
		j := min(i+most, len(msgs))
		s.streetsAt(ctx, asks[i:j], msgs[i:j])
	}
	settled := map[string]bool{}
	var jobs []translation.Job
	for _, lang := range langs {
		got, err := s.earlyJobs(ctx, lang, items, msgs, settled)
		if err != nil {
			return err
		}
		jobs = append(jobs, got...)
	}
	s.settled = settled
	fill.Early(langs, jobs)
	return nil
}

// newMessages are the new messages an answer for key would list and could
// show translated.
func (s *Service) newMessages(ctx context.Context, key access.Record) ([]roads.Situation, error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return nil, err
	}
	permitted, _, err := gate.Answer(access.Answering(reg, "roads"))
	if err != nil {
		return nil, err
	}
	now := s.now()
	items, err := s.repos.Translations.NewMessages(ctx, permitted, now, now.Add(-s.set.Early.Window), s.set.Early.Messages)
	if err != nil {
		return nil, err
	}
	var stated []string
	for _, v := range items {
		if err := checkAll([]string{v.Family}, permitted); err != nil {
			return nil, err
		}
		for _, f := range append(v.Origins(), v.Family) {
			if translation.StatesChange(f) && !slices.Contains(stated, f) {
				stated = append(stated, f)
			}
		}
	}
	if len(stated) == 0 {
		return items, nil
	}
	credits, err := s.provenanceOf(ctx, stated, nil)
	if err != nil {
		return nil, err
	}
	for _, f := range credits {
		if _, holds := f.Translated(); holds {
			stated = slices.DeleteFunc(stated, func(c string) bool { return c == f.Source.Family })
		}
	}
	return slices.DeleteFunc(items, func(v roads.Situation) bool { return slices.Contains(stated, v.Family) }), nil
}

// earlyJobs are the sentences of the messages the cache does not hold in
// lang. A message it holds whole is noted in settled, and is not planned
// again by the next pass while it does not change.
func (s *Service) earlyJobs(ctx context.Context, lang string, items []roads.Situation, msgs []translation.Message, settled map[string]bool) ([]translation.Job, error) {
	model, _ := translation.CacheModel(lang)
	plans := make([]*planned, len(msgs))
	id := func(i int) string {
		return lang + "|" + items[i].UpdatedAt.Format(time.RFC3339Nano) + "|" + items[i].ID
	}
	var keys []string
	for i, m := range msgs {
		if s.settled[id(i)] {
			settled[id(i)] = true
		} else if plans[i] = s.plan(m, lang); plans[i] != nil {
			keys = plans[i].wanted(keys)
		}
	}
	if len(keys) == 0 {
		return nil, nil
	}
	cached, err := s.repos.Translations.Translations(ctx, lang, model, keys)
	if err != nil {
		return nil, err
	}
	var jobs []translation.Job
	for i, p := range plans {
		if p == nil {
			continue
		}
		_, missing, done := p.assemble(cached)
		if done {
			settled[id(i)] = true
			continue
		}
		if slices.ContainsFunc(missing, overLimit) {
			// it stays German, whatever its other sentences say
			continue
		}
		for _, m := range missing {
			jobs = append(jobs, jobOf(m, lang, p.message))
		}
	}
	return jobs, nil
}
