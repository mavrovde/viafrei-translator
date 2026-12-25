package translator_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/adapters/translator"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// TestTranslateMapsEveryAnswerToAnOutcome: a stub translator answers each
// status; the client posts {model, text} to /translate and maps the answer
// as the platform's client does.
func TestTranslateMapsEveryAnswerToAnOutcome(t *testing.T) {
	var status int
	var body string
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/translate" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := translator.New(srv.URL+"/", time.Second, 1<<16, nil)
	for _, k := range []struct {
		status int
		body   string
		want   translation.Outcome
	}{
		{200, `{"model":"m@1","text":"Accident."}`, translation.Outcome{Model: "m@1", Text: "Accident."}},
		{200, `{"model":"m@1","text":"  "}`, translation.Outcome{Reason: translation.Malformed}},
		{200, `{"text":"x"}`, translation.Outcome{Reason: translation.Malformed}},
		{200, `not json`, translation.Outcome{Reason: translation.Malformed}},
		{202, ``, translation.Outcome{Reason: translation.Taken}},
		{503, `{"error":"loading"}`, translation.Outcome{Reason: translation.Loading}},
		{503, `{"error":"full"}`, translation.Outcome{Reason: translation.Busy}},
		{503, `x`, translation.Outcome{Reason: translation.Busy}},
		{429, ``, translation.Outcome{Reason: translation.Busy}},
		{400, ``, translation.Outcome{Reason: translation.Unsupported}},
		{404, ``, translation.Outcome{Reason: translation.Unsupported}},
		{422, `{"error":"too_long","limit":512,"unit":"pieces"}`, translation.Outcome{Reason: translation.TooLong}},
		{422, `{"error":"answer_too_long","limit":512,"unit":"pieces"}`, translation.Outcome{Reason: translation.Endless}},
		{422, `{"error":"else"}`, translation.Outcome{Reason: translation.Unavailable}},
		{422, `x`, translation.Outcome{Reason: translation.Unavailable}},
		{500, ``, translation.Outcome{Reason: translation.Unavailable}},
	} {
		status, body = k.status, k.body
		if o := c.Translate(context.Background(), "opus-mt-de-en", "Unfall."); o != k.want || o.OK() != (k.want.Reason == "") {
			t.Errorf("%d %s: %+v", k.status, k.body, o)
		}
	}
	if got["model"] != "opus-mt-de-en" || got["text"] != "Unfall." {
		t.Errorf("sent %v", got)
	}
}

// TestTranslateTimesOutAndFailsAsOutcomes: a slow translator is a timeout,
// none listening unavailable, a bad URL unavailable.
func TestTranslateTimesOutAndFailsAsOutcomes(t *testing.T) {
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer slow.Close()
	defer close(release)
	if o := translator.New(slow.URL, 20*time.Millisecond, 1<<16, nil).Translate(context.Background(), "m", "x"); o.Reason != translation.Timeout {
		t.Errorf("slow: %+v", o)
	}
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	if o := translator.New(gone.URL, time.Second, 1<<16, nil).Translate(context.Background(), "m", "x"); o.Reason != translation.Unavailable {
		t.Errorf("gone: %+v", o)
	}
	if o := translator.New("http://bad host", time.Second, 1<<16, nil).Translate(context.Background(), "m", "x"); o.Reason != translation.Unavailable {
		t.Errorf("bad url: %+v", o)
	}
}

// bodyTransport answers the headers at once and its body never, until
// the call's deadline; or fails the read.
type bodyTransport struct{ fail bool }

type stuck struct{ ctx context.Context }

func (s stuck) Read([]byte) (int, error) { <-s.ctx.Done(); return 0, s.ctx.Err() }
func (stuck) Close() error               { return nil }

type broken struct{}

func (broken) Read([]byte) (int, error) { return 0, errors.New("reset") }
func (broken) Close() error             { return nil }

func (b bodyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var body io.ReadCloser = stuck{r.Context()}
	if b.fail {
		body = broken{}
	}
	return &http.Response{StatusCode: http.StatusOK, Body: body, Header: http.Header{}, Request: r}, nil
}

// TestTranslateBodyTimeoutAndReadFailure: a body that does not come within
// the deadline is a timeout; one whose read fails is unavailable.
func TestTranslateBodyTimeoutAndReadFailure(t *testing.T) {
	c := translator.New("http://translator", 20*time.Millisecond, 1<<16, &http.Client{Transport: bodyTransport{}})
	if o := c.Translate(context.Background(), "m", "x"); o.Reason != translation.Timeout {
		t.Errorf("stuck body: %+v", o)
	}
	c = translator.New("http://translator", time.Second, 1<<16, &http.Client{Transport: bodyTransport{fail: true}})
	if o := c.Translate(context.Background(), "m", "x"); o.Reason != translation.Unavailable || strings.Contains(string(o.Reason), "reset") {
		t.Errorf("broken body: %+v", o)
	}
}

// The client says where it asks and how long it waits.
func TestTheClientSaysWhereAndHowLong(t *testing.T) {
	c := translator.New("http://mt.invalid/", time.Second, 1<<16, nil)
	if c.URL() != "http://mt.invalid/translate" || c.Timeout() != time.Second {
		t.Errorf("%s %s", c.URL(), c.Timeout())
	}
}

// TestAnAnswerIsReadUpToMaxBody: an answer longer than the client's
// maxBody is cut there and refused malformed; within it, it is read.
func TestAnAnswerIsReadUpToMaxBody(t *testing.T) {
	body := `{"model":"m@1","text":"` + strings.Repeat("a", 100) + `"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
	defer srv.Close()
	if o := translator.New(srv.URL, time.Second, int64(len(body)-1), nil).Translate(context.Background(), "m", "x"); o.Reason != translation.Malformed {
		t.Errorf("cut: %+v", o)
	}
	if o := translator.New(srv.URL, time.Second, int64(len(body)), nil).Translate(context.Background(), "m", "x"); o.Reason != "" || len(o.Text) != 100 {
		t.Errorf("whole: %+v", o)
	}
}
