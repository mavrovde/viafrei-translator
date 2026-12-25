// Package translator is the client of the self-hosted machine translator:
// one POST of {"model", "text"} to <base>/translate per sentence, answered
// {"model", "text"}.
//
// Every call has a deadline (translation.timeout, below two seconds): the
// caller is the background fill, never an answer, but a translator that
// hangs must not hold the fill either. A timeout, a refusal, an unknown
// pair or a body of another shape is an outcome, never an error; 202 (the
// sentence is taken, its answer kept for the next ask) and a 503 whose
// error is "loading" (the model is being read in) say "ask again", apart
// from busy. 422 says that the sentence ("too_long"), or the model's answer
// to these words ("answer_too_long"), is too long: never to ask them again.
package translator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// Client asks the translator at a base URL.
type Client struct {
	url     string
	timeout time.Duration
	maxBody int64
	http    *http.Client
}

// New is a client of the translator at base, each call bounded by timeout,
// reading at most maxBody bytes of an answer (translation.max_body); hc
// nil is the default client.
func New(base string, timeout time.Duration, maxBody int64, hc *http.Client) *Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Client{url: strings.TrimRight(base, "/") + "/translate", timeout: timeout, maxBody: maxBody, http: hc}
}

// URL is the translator's endpoint.
func (c *Client) URL() string { return c.url }

// Timeout is the deadline of one call.
func (c *Client) Timeout() time.Duration { return c.timeout }

// MaxBody is the most bytes of an answer read; a longer one is cut there.
func (c *Client) MaxBody() int64 { return c.maxBody }

// Translate asks model to translate one sentence.
func (c *Client) Translate(ctx context.Context, model, text string) translation.Outcome {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"model": model, "text": text})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return translation.Outcome{Reason: translation.Unavailable}
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return translation.Outcome{Reason: translation.Timeout}
		}
		return translation.Outcome{Reason: translation.Unavailable}
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, c.maxBody))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return translation.Outcome{Reason: translation.Timeout}
		}
		return translation.Outcome{Reason: translation.Unavailable}
	}
	switch res.StatusCode {
	case http.StatusAccepted:
		return translation.Outcome{Reason: translation.Taken}
	case http.StatusServiceUnavailable:
		if fault(raw) == "loading" {
			return translation.Outcome{Reason: translation.Loading}
		}
		return translation.Outcome{Reason: translation.Busy}
	case http.StatusUnprocessableEntity:
		if r := translation.Reason(fault(raw)); r == translation.TooLong || r == translation.Endless {
			return translation.Outcome{Reason: r}
		}
		return translation.Outcome{Reason: translation.Unavailable}
	case http.StatusTooManyRequests:
		return translation.Outcome{Reason: translation.Busy}
	case http.StatusBadRequest, http.StatusNotFound:
		return translation.Outcome{Reason: translation.Unsupported}
	case http.StatusOK:
	default:
		return translation.Outcome{Reason: translation.Unavailable}
	}
	var out struct {
		Model *string `json:"model"`
		Text  *string `json:"text"`
	}
	if json.Unmarshal(raw, &out) != nil || out.Model == nil || out.Text == nil || strings.TrimSpace(*out.Text) == "" {
		return translation.Outcome{Reason: translation.Malformed}
	}
	return translation.Outcome{Model: *out.Model, Text: *out.Text}
}

// fault is the error a refusal names; empty when it names none.
func fault(raw []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	return e.Error
}
