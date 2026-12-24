package answer

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/app/translate"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

type cacheAsked struct {
	lang, model string
	keys        []string
}

type cacheFake struct {
	rows      map[string]string
	err       error
	reads     int
	got       cacheAsked
	streets   map[string]string
	streetErr error
	asked     [][]string
	at        []translation.Point
	maxM      float64
	// during runs while the cache is read, onStreet while the streets are.
	during, onStreet func()
}

func (c *cacheFake) StreetsNear(_ context.Context, keys []string, at []translation.Point, maxM float64) (map[string]string, error) {
	c.asked, c.at, c.maxM = append(c.asked, keys), at, maxM
	if c.onStreet != nil {
		c.onStreet()
	}
	if c.streetErr != nil {
		return nil, c.streetErr
	}
	out := map[string]string{}
	for _, k := range keys {
		if v, ok := c.streets[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

func (c *cacheFake) Translations(_ context.Context, lang, model string, keys []string) (map[string]string, error) {
	c.reads++
	c.got = cacheAsked{lang, model, keys}
	if c.during != nil {
		c.during()
	}
	if c.err != nil {
		return nil, c.err
	}
	out := map[string]string{}
	for _, k := range keys {
		if v, ok := c.rows[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

type fillFake struct {
	jobs      []translation.Job
	touched   []string
	langs     []string
	early     []translation.Job
	renewed   []translation.Job
	handOvers int
	mark      uint64
	// landed is the mark each sentence landed at.
	landed map[string]uint64
}

func (f *fillFake) Early(langs []string, jobs []translation.Job) {
	f.langs, f.early = langs, jobs
	f.handOvers++
}

func (f *fillFake) Enqueue(j translation.Job) translate.Result {
	f.jobs = append(f.jobs, j)
	return translate.Queued
}

func (f *fillFake) Renew(j translation.Job) { f.renewed = append(f.renewed, j) }

func (f *fillFake) Touch(_, _ string, keys []string) { f.touched = append(f.touched, keys...) }

func (f *fillFake) Mark() uint64 { return f.mark }

func (f *fillFake) Landed(mark uint64, lang string, keys []string) bool {
	return slices.ContainsFunc(keys, func(k string) bool { return f.landed[lang+"|"+k] > mark })
}

var testSettings = Settings{StreetNearM: 150, StreetReads: 2, PlanWorkers: 2, PlansMax: 100,
	Tickets: TicketSettings{Max: 100, Page: 10, Hold: time.Hour}, Early: EarlySettings{Languages: 2, Memory: time.Hour}}

func translating(c *cacheFake, f Fill) *Service {
	s, _ := logged(c, f, testSettings, time.Now)
	return s
}

func logged(c *cacheFake, f Fill, set Settings, now func() time.Time) (*Service, *bytes.Buffer) {
	var log bytes.Buffer
	var r Reads
	if c != nil {
		r = c
	}
	return New(r, f, set, now, slog.New(slog.NewTextHandler(&log, nil))), &log
}
