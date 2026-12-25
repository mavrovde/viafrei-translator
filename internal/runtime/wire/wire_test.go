package wire

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
	"github.com/mavrovde/viafrei-translator/internal/runtime/config"
)

func get(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func local() *config.Config {
	cfg := config.Defaults()
	cfg.Server.ListenAddr, cfg.Server.OpsAddr = "127.0.0.1:0", "127.0.0.1:0"
	return cfg
}

// start runs a service and returns the URLs of its two listeners and its stop.
func start(t *testing.T, cfg *config.Config) (string, string, func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	app, err := Build(ctx, cfg, Logger(cfg, io.Discard))
	if err != nil {
		t.Fatal(err)
	}
	up, down := make(chan [2]string, 1), make(chan error, 1)
	go func() {
		down <- app.Run(ctx, func(api, ops net.Addr) { up <- [2]string{"http://" + api.String(), "http://" + ops.String()} })
	}()
	select {
	case u := <-up:
		return u[0], u[1], func() error { cancel(); return <-down }
	case err := <-down:
		cancel()
		t.Fatal(err)
	}
	return "", "", nil
}

const texts = `{"lang":"en","budgetMs":400,"texts":[{"id":"1","text":"Stau.","kind":"message","authors":["x"]},{"id":"2","text":"Ein Baum versperrt den Weg.","kind":"message","authors":["x"]}]}`

// Without a database the reviewed tables translate, and the rest stays German.
func TestTheServiceRunsWithoutADatabase(t *testing.T) {
	api, ops, stop := start(t, local())
	if status, body := get(t, "POST", api+"/v1/translate", texts); status != 200 || !strings.Contains(body, `{"id":"1","state":"done","text":"`) || !strings.Contains(body, `{"id":"2","state":"none"`) {
		t.Errorf("%d %s", status, body)
	}
	if status, body := get(t, "GET", api+"/v1/landings", ""); status != 200 || !strings.Contains(body, `"all":true`) {
		t.Errorf("%d %s", status, body)
	}
	if status, body := get(t, "GET", ops+"/readyz", ""); status != 200 || !strings.Contains(body, `"database":"none"`) {
		t.Errorf("%d %s", status, body)
	}
	if status, body := get(t, "GET", ops+"/metrics", ""); status != 200 || !strings.Contains(body, `translator_texts_total{lang="en",state="done"} 1`) || !strings.Contains(body, "translator_plans 2") {
		t.Errorf("%d %s", status, body)
	}
	if status, _ := get(t, "GET", api+"/metrics", ""); status != 404 {
		t.Errorf("the contract's listener serves the metrics: %d", status)
	}
	if err := stop(); err != nil {
		t.Error(err)
	}
}

// A database that does not answer costs a text its stored translation and
// nothing else: it is pending, and the service stays ready.
func TestTheServiceRunsWhileTheDatabaseIsDown(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		cfg := local()
		cfg.DB.URL = config.NewSecret("postgres://u:p@127.0.0.1:1/d")
		cfg.DB.ConnectTimeout = 50 * time.Millisecond
		cfg.Translation.TranslatorURL = "http://127.0.0.1:1"
		cfg.Translation.ReadOnly = readOnly
		api, ops, stop := start(t, cfg)
		if status, body := get(t, "POST", api+"/v1/translate", texts); status != 200 || !strings.Contains(body, `{"id":"2","state":"pending"`) || !strings.Contains(body, `"ticket"`) {
			t.Errorf("%d %s", status, body)
		}
		if status, body := get(t, "GET", ops+"/readyz", ""); status != 200 || !strings.Contains(body, `"database":"unreachable"`) {
			t.Errorf("%d %s", status, body)
		}
		if _, body := get(t, "GET", ops+"/metrics", ""); strings.Contains(body, "translator_fill_shown_total 1") == readOnly {
			t.Errorf("read only %v: %s", readOnly, body)
		}
		if err := stop(); err != nil {
			t.Error(err)
		}
	}
}

// The fill gets each of its settings as it was read.
func TestTheFillGetsItsSettings(t *testing.T) {
	cfg, err := config.Load([]string{"VFTR_TRANSLATION_RUN_MOST=7", "VFTR_TRANSLATION_OFTEN_AFTER=8", "VFTR_TRANSLATION_LONG_COOL=9h", "VFTR_TRANSLATION_REFUSED_COOL=5h",
		"VFTR_TRANSLATION_LENGTH_FACTOR=2.5", "VFTR_TRANSLATION_LENGTH_EXTRA=30"})
	if err != nil {
		t.Fatal(err)
	}
	if s := FillSettings(cfg); s.RunMost != 7 || s.OftenAfter != 8 || s.LongCool != 9*time.Hour || s.RefusedCool != 5*time.Hour {
		t.Errorf("%+v", s)
	}
	want := translation.Length{Factor: 2.5, Extra: 30}
	if fill, shown := FillSettings(cfg).Length, AnswerSettings(cfg).Length; fill != want || shown != want {
		t.Errorf("the fill's length %+v, the answers' %+v", fill, shown)
	}
	if d := FillSettings(config.Defaults()).Length; d != (translation.Length{Factor: 2, Extra: 25}) {
		t.Errorf("by default %+v", d)
	}
}

func TestWhatCannotStart(t *testing.T) {
	cfg := local()
	cfg.DB.URL = config.NewSecret("postgres://u:hidden@h:port/d")
	if _, err := Build(context.Background(), cfg, Logger(cfg, io.Discard)); err == nil || strings.Contains(err.Error(), "hidden") {
		t.Errorf("%v", err)
	}
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	cfg = local()
	cfg.Server.OpsAddr = taken.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app, err := Build(ctx, cfg, Logger(cfg, io.Discard))
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Run(ctx, nil); err == nil {
		t.Error("ran on a port that is taken")
	}
}

func TestTheLogHasItsLevelAndFormat(t *testing.T) {
	cfg := config.Defaults()
	cfg.Log.Level = "warn"
	var b bytes.Buffer
	l := Logger(cfg, &b)
	l.Info("no")
	l.Warn("yes")
	cfg.Log.Format = "text"
	Logger(cfg, &b).Error("third")
	if s := b.String(); strings.Contains(s, `"no"`) || !strings.Contains(s, `"msg":"yes"`) || !strings.Contains(s, "msg=third") {
		t.Error(s)
	}
}
