package answer

import (
	"cmp"
	"context"
	"encoding/hex"
	"maps"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// EarlySettings are those of the translation of new messages before an
// answer shows them (Early).
type EarlySettings struct {
	// Languages is how many languages, those the readers ask most, are
	// translated into; 0 switches it off.
	Languages int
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

// Early hands the fill the sentences of texts, the new messages an answer
// would show now, that the store does not hold, in the languages the readers
// ask most, so that they are translated before an answer shows them. What is
// handed over takes the place of what was before, so a message that ended is
// not asked; no texts take back all of it. When it fails, what was handed over
// before is taken back, and the next call begins anew. A call whose time ended
// before its turn came changes nothing: a newer one may have run meanwhile.
func (s *Service) Early(ctx context.Context, texts []Text) error {
	if s.set.Early.Languages == 0 || s.fill == nil || s.reads == nil {
		return nil
	}
	s.earlyMu.Lock()
	defer s.earlyMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	whole := false
	defer func() {
		if !whole {
			s.fill.Early(nil, nil)
		}
	}()
	langs := s.readers.most()
	if len(langs) == 0 || len(texts) == 0 {
		return nil
	}
	var msgs []translation.Message
	var some []bool
	// one read names the streets of at most StreetReads texts
	for part := range slices.Chunk(texts, max(1, s.set.StreetReads)) {
		m, ok := s.messages(ctx, part)
		msgs, some = append(msgs, m...), append(some, ok...)
	}
	settled := map[string]bool{}
	var jobs []translation.Job
	for _, lang := range langs {
		got, err := s.earlyJobs(ctx, lang, texts, msgs, some, settled)
		if err != nil {
			return err
		}
		jobs = append(jobs, got...)
	}
	s.settled, whole = settled, true
	s.fill.Early(langs, jobs)
	return nil
}

// earlyJobs are the sentences of the texts the store does not hold in lang. A
// text it holds whole is noted in settled, and is not planned again by the
// next call while it does not change.
func (s *Service) earlyJobs(ctx context.Context, lang string, texts []Text, msgs []translation.Message, some []bool, settled map[string]bool) ([]translation.Job, error) {
	model, _ := translation.CacheModel(lang)
	ids, open := make([]string, len(texts)), make([]bool, len(texts))
	for i := range texts {
		key := keyOf(lang, texts[i], msgs[i])
		ids[i] = hex.EncodeToString(key[:])
		if s.settled[ids[i]] {
			settled[ids[i]] = true
			continue
		}
		open[i] = some[i]
	}
	planned := s.planAll(ctx, lang, texts, msgs, open)
	if err := ctx.Err(); err != nil {
		return nil, err // some are not planned
	}
	var keys []string
	seen := map[string]bool{}
	for _, p := range planned {
		keys = p.wanted(keys, seen)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	cached, err := s.reads.Translations(ctx, lang, model, keys)
	if err != nil {
		return nil, err
	}
	long := s.dropLong(planned, cached)
	var jobs []translation.Job
	for i, p := range planned {
		if p == nothing {
			continue
		}
		_, missing, done := p.assemble(cached)
		if done {
			settled[ids[i]] = true
			continue
		}
		if slices.ContainsFunc(missing, func(k translation.Sentence) bool { return overLimit(k) || long[k.Key] }) {
			// it stays German, whatever its other sentences say
			continue
		}
		for _, k := range missing {
			jobs = append(jobs, jobOf(k, lang, msgs[i], p.rank))
		}
	}
	return jobs, nil
}
