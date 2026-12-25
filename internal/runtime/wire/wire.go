// Package wire builds the service from its settings and runs it.
package wire

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-translator/internal/adapters/readstore"
	"github.com/mavrovde/viafrei-translator/internal/adapters/translatestore"
	"github.com/mavrovde/viafrei-translator/internal/adapters/translator"
	"github.com/mavrovde/viafrei-translator/internal/app/answer"
	"github.com/mavrovde/viafrei-translator/internal/app/translate"
	"github.com/mavrovde/viafrei-translator/internal/buildinfo"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
	"github.com/mavrovde/viafrei-translator/internal/runtime/config"
)

// Logger is the process's log.
func Logger(cfg *config.Config, w io.Writer) *slog.Logger {
	var level slog.Level
	_ = level.UnmarshalText([]byte(cfg.Log.Level)) // one of the levels, by the declaration
	o := &slog.HandlerOptions{Level: level}
	if cfg.Log.Format == "text" {
		return slog.New(slog.NewTextHandler(w, o))
	}
	return slog.New(slog.NewJSONHandler(w, o))
}

// FillSettings are the fill's.
func FillSettings(cfg *config.Config) translate.Settings {
	t := cfg.Translation
	return translate.Settings{MaxPending: t.QueueMax, CoolingMax: t.CoolingMax, TouchedMax: t.TouchedMax, WaitAsks: t.WaitAsks, Workers: t.Workers, OldestEvery: t.OldestEvery, RunMost: t.RunMost, OftenAfter: t.OftenAfter, EarlyCalls: t.EarlyCalls, AskTime: t.AskTime,
		FailureCool: t.FailureCool, RefusedCool: t.RefusedCool, LongCool: t.LongCool, RetryCool: t.RetryCool, WaitPoll: t.WaitPoll, TouchFlush: t.TouchFlush, DrainTimeout: t.DrainTimeout, StatsEvery: t.StatsEvery,
		NameStreetM: float64(t.NameStreetM), NamePlaceM: float64(t.NamePlaceM), Length: length(cfg)}
}

// length is how long a translation may be, for the fill that stores it and for
// the answers that show it.
func length(cfg *config.Config) translation.Length {
	return translation.Length{Factor: cfg.Translation.LengthFactor, Extra: cfg.Translation.LengthExtra}
}

// AnswerSettings are the answers'.
func AnswerSettings(cfg *config.Config) answer.Settings {
	t := cfg.Translation
	return answer.Settings{StreetNearM: float64(t.StreetNearM), StreetReads: t.StreetReads, PlanWorkers: t.PlanWorkers, PlansMax: t.PlansMax, Length: length(cfg),
		Tickets: answer.TicketSettings{Max: t.TicketsMax, Page: t.LandingsPage, Hold: t.TicketHold},
		Early:   answer.EarlySettings{Languages: t.EarlyLanguages, Memory: t.EarlyLanguageMemory}}
}

// readOnly is the fill of a service that only compares: it takes every
// sentence and does nothing with it.
type readOnly struct{}

func (readOnly) Early([]string, []translation.Job) {
	// Nothing to do: no sentence is translated early.
}
func (readOnly) Enqueue(translation.Job) translate.Result { return translate.Queued }
func (readOnly) Renew(translation.Job) {
	// Nothing to do: no sentence is translated anew.
}
func (readOnly) Touch(string, string, []string) {
	// Nothing to do: no row is written, not even its last use.
}
func (readOnly) Mark() uint64                         { return 0 }
func (readOnly) Landed(uint64, string, []string) bool { return false }

// App is the built service.
type App struct {
	API http.Handler
	Ops *httpapi.Ops
	cfg *config.Config
	log *slog.Logger
	// drain ends the fill, close the pools.
	drain func()
	close func()
}

// Build makes the service. Its fill works until ctx ends; Run or Close ends
// the rest. Building connects to nothing.
func Build(ctx context.Context, cfg *config.Config, log *slog.Logger) (*App, error) {
	none := func() {
		// Nothing to end or close while there is no database.
	}
	a := &App{cfg: cfg, log: log, drain: none, close: none}
	var reads answer.Reads
	var fill answer.Fill
	var ping func(context.Context) error
	var gauges []func() []httpapi.Gauge
	if cfg.DB.URL.IsSet() {
		pc, err := readstore.PoolConfig(cfg)
		if err != nil {
			return nil, err
		}
		store := readstore.Open(ctx, pc)
		reads, ping, a.close = store, store.Ping, store.Close
		gauges = append(gauges, func() []httpapi.Gauge {
			used, open := store.Connections()
			return []httpapi.Gauge{{Name: "translator_db_read_connections_used", Help: "Reading connections in use.", Value: float64(used)}, {Name: "translator_db_read_connections", Help: "Reading connections open.", Value: float64(open)}}
		})
		switch {
		case cfg.Translation.ReadOnly:
			fill = readOnly{}
		case cfg.Translation.TranslatorURL != "":
			wc, err := translatestore.PoolConfig(cfg)
			if err != nil {
				store.Close()
				return nil, err
			}
			w := translatestore.Open(ctx, wc)
			t := cfg.Translation
			q := translate.New(ctx, w, translator.New(t.TranslatorURL, t.Timeout, int64(t.MaxBody), &http.Client{}), FillSettings(cfg), time.Now, log).WithNames(store)
			go q.Report(ctx)
			fill = q
			gauges = append(gauges, func() []httpapi.Gauge { return fillGauges(q) })
			a.drain = func() { q.Shutdown(context.WithoutCancel(ctx)) }
			a.close = func() { w.Close(); store.Close() }
		}
	}
	svc := answer.New(reads, fill, AnswerSettings(cfg), time.Now, log)
	gauges = append(gauges, func() []httpapi.Gauge {
		kept, hits, misses := svc.PlanCounts()
		return []httpapi.Gauge{{Name: "translator_plans", Help: "Finished plans kept.", Value: float64(kept)},
			{Name: "translator_plan_hits_total", Help: "Texts whose plan was kept.", Counter: true, Value: float64(hits)},
			{Name: "translator_plan_misses_total", Help: "Texts planned anew.", Counter: true, Value: float64(misses)},
			{Name: "translator_tickets", Help: "Tickets of pending texts waiting.", Value: float64(svc.Waiting())}}
	})
	m := httpapi.NewMetrics(func() (all []httpapi.Gauge) {
		for _, g := range gauges {
			all = append(all, g()...)
		}
		return all
	})
	b, l := buildinfo.Get(), cfg.Limits
	edition := translation.Edition(b.Version + "+" + b.Commit)
	a.API = httpapi.New(svc, httpapi.Settings{Edition: edition, Requests: l.RequestsMax, Body: int64(l.BodyMax), Limits: httpapi.Limits{Texts: l.TextsMax, Text: l.TextMax},
		AnswerBudget: l.AnswerBudget, AnswerBudgetMax: l.AnswerBudgetMax, EarlyBudgetMax: l.EarlyBudgetMax}, m, log)
	a.Ops = httpapi.NewOps(httpapi.Health{Version: b.Version, Commit: b.Commit, Edition: edition}, m, ping, cfg.Server.ReadyTimeout)
	return a, nil
}

// fillGauges are the fill's counters and what it holds now.
func fillGauges(q *translate.Queue) []httpapi.Gauge {
	n := q.Counts()
	cooling, touched := q.Held()
	c := func(name, help string, v int) httpapi.Gauge {
		return httpapi.Gauge{Name: "translator_fill_" + name + "_total", Help: help, Counter: true, Value: float64(v)}
	}
	return []httpapi.Gauge{
		{Name: "translator_fill_pending", Help: "Sentences waiting or in flight.", Value: float64(q.Pending())},
		{Name: "translator_fill_cooling", Help: "Sentences not asked again yet.", Value: float64(cooling)},
		{Name: "translator_fill_touched", Help: "Rows whose use of the day is remembered.", Value: float64(touched)},
		c("shown", "Sentences answers showed pending.", n.Shown), c("queued", "Sentences queued.", n.Queued), c("full", "Sentences turned away by a full queue.", n.Full),
		c("stored", "Translations stored.", n.Stored), c("refused", "Translations refused: a broken placeholder, another model version, or longer than their German text allows.", n.Refused), c("failed", "Sentences the model server failed on.", n.Failed),
		c("refused_length", "Refused translations longer than their German text allows.", n.RefusedLength),
		c("too_long", "Sentences longer than the model reads.", n.TooLong), c("often", "Places in a full queue given to a sentence shown often.", n.Often),
		c("early_queued", "Sentences queued before an answer showed them.", n.EarlyQueued), c("early_stored", "Of these, stored.", n.EarlyStored), c("early_calls", "Model calls made for them.", n.EarlyCalls)}
}

// Close ends the fill and closes the pools; ctx of Build has ended before.
func (a *App) Close() {
	a.drain()
	a.close()
}

// Run listens and serves until ctx, the one Build was given, ends or a
// listener fails: then the service is unready, takes no new connection, ends
// the requests being answered within server.shutdown_grace, stores what the
// models are translating and closes the pools. ready (nil: nothing) is told
// the two addresses once both listen.
func (a *App) Run(ctx context.Context, ready func(api, ops net.Addr)) error {
	defer a.Close()
	s := a.cfg.Server
	servers := []*http.Server{{Handler: a.API}, {Handler: a.Ops}}
	listeners := make([]net.Listener, len(servers))
	for i, addr := range []string{s.ListenAddr, s.OpsAddr} {
		l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
		if err != nil {
			for _, open := range listeners[:i] {
				_ = open.Close()
			}
			return err
		}
		listeners[i] = l
	}
	failed := make(chan error, len(servers))
	for i, srv := range servers {
		srv.ReadHeaderTimeout, srv.ReadTimeout, srv.WriteTimeout, srv.IdleTimeout = s.HeaderTimeout, s.ReadTimeout, s.WriteTimeout, s.IdleTimeout
		srv.ErrorLog = slog.NewLogLogger(a.log.Handler(), slog.LevelWarn)
		go func() { failed <- srv.Serve(listeners[i]) }()
	}
	a.log.Info("listening", "kind", "listening", "api", listeners[0].Addr().String(), "ops", listeners[1].Addr().String(), "version", buildinfo.Get().Version)
	if ready != nil {
		ready(listeners[0].Addr(), listeners[1].Addr())
	}
	var err error
	select {
	case <-ctx.Done():
	case err = <-failed:
	}
	a.Ops.Stopping()
	a.log.Info("shutting down", "kind", "shutting_down")
	grace, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.ShutdownGrace)
	defer cancel()
	for _, srv := range servers {
		if e := srv.Shutdown(grace); e != nil && !errors.Is(e, http.ErrServerClosed) {
			a.log.Warn("requests cut off: they were not answered within server.shutdown_grace", "kind", "shutdown_cut_off")
			_ = srv.Close()
		}
	}
	return err
}
