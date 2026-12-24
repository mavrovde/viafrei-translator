package translate_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/app/translate"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// gate is a translator that blocks every call until released one by one,
// and counts the calls in flight and the most at once.
type gate struct {
	mu             sync.Mutex
	inside, most   int
	started        []string
	release        chan struct{}
	entered        chan struct{}
	ctxEndedInside bool
}

func newGate() *gate { return &gate{release: make(chan struct{}), entered: make(chan struct{}, 16)} }

func (g *gate) Translate(ctx context.Context, model, text string) translation.Outcome {
	g.mu.Lock()
	g.inside++
	g.most = max(g.most, g.inside)
	g.started = append(g.started, text)
	g.mu.Unlock()
	g.entered <- struct{}{}
	select {
	case <-g.release:
	case <-ctx.Done():
		g.mu.Lock()
		g.ctxEndedInside = true
		g.mu.Unlock()
	}
	g.mu.Lock()
	g.inside--
	g.mu.Unlock()
	if ctx.Err() != nil {
		return translation.Outcome{Reason: translation.Unavailable}
	}
	return echo(model, text)
}

func (g *gate) state() (inside, most int, started []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.inside, g.most, append([]string{}, g.started...)
}

// waitEntered waits for n calls to have begun.
func (g *gate) waitEntered(t *testing.T, n int) {
	t.Helper()
	for range n {
		select {
		case <-g.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("a call did not begin")
		}
	}
}

// TestNWorkersRunExactlyNCalls (#105 C2): with three workers and a
// translator that blocks, five sentences put exactly three calls in
// flight; a fourth begins only after one of them ends.
func TestNWorkersRunExactlyNCalls(t *testing.T) {
	g := newGate()
	set := settings
	set.Workers, set.MaxPending = 3, 10
	q := translate.New(context.Background(), newCache(), g, set, time.Now, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	for _, s := range []string{"A.", "B.", "C.", "D.", "E."} {
		if q.Enqueue(job("en", s)) != translate.Queued {
			t.Fatal(s)
		}
	}
	g.waitEntered(t, 3)
	select {
	case <-g.entered:
		t.Fatal("a fourth call began while three were in flight")
	case <-time.After(50 * time.Millisecond):
	}
	if inside, _, started := g.state(); inside != 3 || len(started) != 3 {
		t.Fatalf("in flight %d, begun %v", inside, started)
	}
	g.release <- struct{}{}
	g.waitEntered(t, 1)
	if inside, most, started := g.state(); inside != 3 || most != 3 || len(started) != 4 {
		t.Fatalf("after one ended: in flight %d, most %d, begun %v", inside, most, started)
	}
	close(g.release)
	q.Drain(context.Background())
	if _, most, started := g.state(); most != 3 || len(started) != 5 || q.Counts().Stored != 5 {
		t.Fatalf("most %d, begun %v, %+v", most, started, q.Counts())
	}
}

// TestShutdownDrainsTheSentencesInFlight (#105 C3): once the queue's
// context ends, the calls in flight end on their own context and their
// answers are stored; the sentences waiting are not begun.
func TestShutdownDrainsTheSentencesInFlight(t *testing.T) {
	g := newGate()
	c := newCache()
	set := settings
	set.Workers, set.MaxPending, set.DrainTimeout = 2, 10, 5*time.Second
	ctx, stop := context.WithCancel(context.Background())
	var log bytes.Buffer
	q := translate.New(ctx, c, g, set, time.Now, slog.New(slog.NewTextHandler(&log, nil)))
	for _, s := range []string{"A.", "B.", "C."} {
		q.Enqueue(job("en", s))
	}
	g.waitEntered(t, 2)
	stop()
	done := make(chan struct{})
	go func() { q.Shutdown(context.Background()); close(done) }()
	close(g.release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the shutdown did not end")
	}
	_, _, started := g.state()
	if len(started) != 2 || q.Counts().Stored != 2 || len(c.rows) != 2 || q.Counts().Failed != 0 {
		t.Fatalf("begun %v, %+v, rows %v", started, q.Counts(), c.rows)
	}
	if q.Pending() != 1 || strings.Contains(log.String(), "translation_failed") {
		t.Fatalf("pending %d, %s", q.Pending(), log.String())
	}
}

// TestShutdownCutsOffAtItsTimeout: a call still in flight at
// Settings.DrainTimeout has its context ended and stores nothing.
func TestShutdownCutsOffAtItsTimeout(t *testing.T) {
	g := newGate()
	c := newCache()
	set := settings
	set.DrainTimeout = 20 * time.Millisecond
	ctx, stop := context.WithCancel(context.Background())
	q := translate.New(ctx, c, g, set, time.Now, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	q.Enqueue(job("en", "A."))
	g.waitEntered(t, 1)
	stop()
	q.Shutdown(context.Background())
	q.Drain(context.Background()) // the cut-off call returns
	g.mu.Lock()
	cut := g.ctxEndedInside
	g.mu.Unlock()
	if !cut || len(c.rows) != 0 || q.Counts().Stored != 0 {
		t.Fatalf("cut %v, rows %v, %+v", cut, c.rows, q.Counts())
	}
}

// TestAShutdownEndsTheWaitForATakenSentence: a sentence the translator
// has taken is not asked again once the queue's context ends; it is
// counted stopped, neither failed nor cooled.
func TestAShutdownEndsTheWaitForATakenSentence(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	s := &stub{answer: func(string, string) translation.Outcome {
		stop()
		return translation.Outcome{Reason: translation.Taken}
	}}
	q := translate.New(ctx, newCache(), s, settings, time.Now, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	q.Enqueue(job("en", "Eins."))
	q.Shutdown(context.Background())
	n := q.Counts()
	if cooling, _ := q.Held(); len(s.asked()) != 1 || n.Stopped != 1 || n.Failed != 0 || cooling != 0 || q.Pending() != 0 {
		t.Fatalf("asked %v, %+v, cooling %d, pending %d", s.asked(), n, cooling, q.Pending())
	}
}

// TestTheStatsLineCountsTheWindow (#105 E1): one line counts what the
// window saw, the next only what came after.
func TestTheStatsLineCountsTheWindow(t *testing.T) {
	c := newCache()
	hold := make(chan struct{})
	s := &stub{answer: func(m, x string) translation.Outcome { <-hold; return echo(m, x) }}
	set := settings
	set.MaxPending, set.StatsEvery = 2, time.Hour
	q, clk, log := queue(t, c, s, set)
	a := job("en", "A.")
	q.Enqueue(a)
	q.Enqueue(a)
	q.Enqueue(job("en", "B."))
	q.Enqueue(job("en", "C."))
	close(hold)
	q.Drain(context.Background())
	q.LogStats()
	first := log.String()
	for _, w := range []string{"kind=translation_fill_stats", "window=1h0m0s", "shown_pending=4", "queued=2", "joined=1", "full=1", "stored=2", "pending_now=0"} {
		if !strings.Contains(first, w) {
			t.Errorf("%s not in %s", w, first)
		}
	}
	// a refused answer cools its sentence: the next window counts its hit
	s.answer = func(string, string) translation.Outcome { return translation.Outcome{Model: "other", Text: "x"} }
	q.Enqueue(job("en", "D."))
	q.Drain(context.Background())
	clk.add(time.Minute)
	q.Enqueue(job("en", "D."))
	log.Reset()
	q.LogStats()
	for _, w := range []string{"shown_pending=2", "queued=1", "cooling_hit=1", "refused=1", "stored=0", "cooling_now=1"} {
		if !strings.Contains(log.String(), w) {
			t.Errorf("%s not in %s", w, log)
		}
	}
}

// TestReportLogsEveryWindowAndStopsWithItsContext: no line with StatsEvery
// 0; with it, a line a window until the context ends.
func TestReportLogsEveryWindowAndStopsWithItsContext(t *testing.T) {
	set := settings
	set.StatsEvery = 0
	q, _, log := queue(t, newCache(), &stub{}, set)
	q.Report(context.Background())
	if log.Len() != 0 {
		t.Fatalf("off: %s", log)
	}
	set.StatsEvery = time.Millisecond
	var buf syncBuffer
	q2 := translate.New(context.Background(), newCache(), &stub{}, set, time.Now, slog.New(slog.NewTextHandler(&buf, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q2.Report(ctx); close(done) }()
	deadline := time.After(5 * time.Second)
	for !strings.Contains(buf.String(), "translation_fill_stats") {
		select {
		case <-deadline:
			t.Fatal("no stats line")
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	<-done
}

// TestASentenceOverThePlaceholderLimitIsNeverAsked (#105 D1): a sentence
// with more placeholders than a translation can carry is refused at the
// door; one at the limit is taken.
func TestASentenceOverThePlaceholderLimitIsNeverAsked(t *testing.T) {
	s := &stub{answer: echo}
	q, _, _ := queue(t, newCache(), s, settings)
	over := job("en", "Zu viele.")
	over.Slots = translation.MaxSlots + 1
	if q.Enqueue(over) != translate.Unsupported || q.Pending() != 0 || q.Counts().Shown != 0 {
		t.Fatalf("over the limit: %+v", q.Counts())
	}
	at := job("en", "Genug.")
	at.Slots = translation.MaxSlots
	if q.Enqueue(at) != translate.Queued {
		t.Fatal("at the limit")
	}
	q.Drain(context.Background())
}

// syncBuffer is a buffer written by one goroutine and read by another.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
