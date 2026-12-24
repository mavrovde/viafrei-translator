package httpapi

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// buckets are the upper bounds of the request durations counted, in seconds.
var buckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.15, 0.25, 0.5, 1, 2.5, 10, 30}

type answered struct {
	path   string
	status int
}

type shown struct{ lang, state string }

type timed struct {
	counts []uint64
	sum    float64
	n      uint64
}

// Metrics counts what the service answered, for GET /metrics in the text
// format of Prometheus.
type Metrics struct {
	mu         sync.Mutex
	requests   map[answered]uint64
	durations  map[string]*timed
	texts      map[shown]uint64
	earlyTexts uint64
	gauges     func() []Gauge
}

// Gauge is one value read when the metrics are: a counter when it only grows.
type Gauge struct {
	Name, Help string
	Counter    bool
	Value      float64
}

// NewMetrics counts from zero; gauges (nil: none) are read at each asking.
func NewMetrics(gauges func() []Gauge) *Metrics {
	return &Metrics{requests: map[answered]uint64{}, durations: map[string]*timed{}, texts: map[shown]uint64{}, gauges: gauges}
}

func (m *Metrics) request(path string, status int, took time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests[answered{path, status}]++
	d := m.durations[path]
	if d == nil {
		d = &timed{counts: make([]uint64, len(buckets))}
		m.durations[path] = d
	}
	for i, b := range buckets {
		if took.Seconds() <= b {
			d.counts[i]++
		}
	}
	d.sum += took.Seconds()
	d.n++
}

func (m *Metrics) text(lang, state string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.texts[shown{lang, state}]++
}

func (m *Metrics) early(texts int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.earlyTexts += uint64(max(0, texts)) // #nosec G115 -- never negative
}

func head(b *strings.Builder, name, kind, help string) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
}

func (m *Metrics) write(w io.Writer) {
	var b strings.Builder
	m.mu.Lock()
	head(&b, "translator_requests_total", "counter", "Requests answered, by path and status.")
	for _, k := range slices.SortedFunc(maps.Keys(m.requests), func(a, b answered) int { return cmp.Or(cmp.Compare(a.path, b.path), a.status-b.status) }) {
		fmt.Fprintf(&b, "translator_requests_total{path=%q,status=\"%d\"} %d\n", k.path, k.status, m.requests[k])
	}
	head(&b, "translator_request_seconds", "histogram", "Time from a request's arrival to its answer, by path.")
	for _, path := range slices.Sorted(maps.Keys(m.durations)) {
		d := m.durations[path]
		for i, le := range buckets {
			fmt.Fprintf(&b, "translator_request_seconds_bucket{path=%q,le=\"%s\"} %d\n", path, number(le), d.counts[i])
		}
		fmt.Fprintf(&b, "translator_request_seconds_bucket{path=%q,le=\"+Inf\"} %d\ntranslator_request_seconds_sum{path=%q} %s\ntranslator_request_seconds_count{path=%q} %d\n", path, d.n, path, number(d.sum), path, d.n)
	}
	head(&b, "translator_texts_total", "counter", "Texts answered, by language and state.")
	for _, k := range slices.SortedFunc(maps.Keys(m.texts), func(a, b shown) int {
		return cmp.Or(cmp.Compare(a.lang, b.lang), cmp.Compare(a.state, b.state))
	}) {
		fmt.Fprintf(&b, "translator_texts_total{lang=%q,state=%q} %d\n", k.lang, k.state, m.texts[k])
	}
	head(&b, "translator_early_texts_total", "counter", "Texts taken for early translation.")
	fmt.Fprintf(&b, "translator_early_texts_total %d\n", m.earlyTexts)
	m.mu.Unlock()
	if m.gauges != nil {
		for _, g := range m.gauges() {
			kind := "gauge"
			if g.Counter {
				kind = "counter"
			}
			head(&b, g.Name, kind, g.Help)
			fmt.Fprintf(&b, "%s %s\n", g.Name, number(g.Value))
		}
	}
	_, _ = io.WriteString(w, b.String())
}

func number(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

// Health is the answer of GET /healthz and /readyz.
type Health struct {
	Status   string `json:"status"`
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	Edition  string `json:"edition"`
	Database string `json:"database,omitempty"`
}

// Ops is the operations listener's handler. It is alive while it answers, and
// ready until Stopping: a database that does not answer is reported and does
// not make it unready, since what the reviewed tables translate is still
// answered then.
type Ops struct {
	mux      *http.ServeMux
	stopping atomic.Bool
}

// NewOps serves about (its version and edition) and m; ping (nil: no
// database) asks the database within wait.
func NewOps(about Health, m *Metrics, ping func(context.Context) error, wait time.Duration) *Ops {
	o := &Ops{mux: http.NewServeMux()}
	o.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		h := about
		h.Status = "ok"
		reply(w, http.StatusOK, h)
	})
	o.mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		h := about
		h.Database = "none"
		if ping != nil {
			ctx, cancel := context.WithTimeout(r.Context(), wait)
			defer cancel()
			h.Database = "ok"
			if ping(ctx) != nil {
				h.Database = "unreachable"
			}
		}
		if o.stopping.Load() {
			h.Status = "stopping"
			reply(w, http.StatusServiceUnavailable, h)
			return
		}
		h.Status = "ready"
		reply(w, http.StatusOK, h)
	})
	o.mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		m.write(w)
	})
	return o
}

// Stopping makes the service unready: it is shutting down.
func (o *Ops) Stopping() { o.stopping.Store(true) }

func (o *Ops) ServeHTTP(w http.ResponseWriter, r *http.Request) { o.mux.ServeHTTP(w, r) }
