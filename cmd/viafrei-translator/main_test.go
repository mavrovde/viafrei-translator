package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func call(ctx context.Context, environ []string, args ...string) (int, string, string) {
	var out, errs bytes.Buffer
	code := run(ctx, args, environ, &out, &errs)
	return code, out.String(), errs.String()
}

func TestTheVerbs(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		args    []string
		env     []string
		code    int
		out, on string
	}{
		{args: nil, code: 2, on: "usage:"},
		{args: []string{"server"}, code: 2, on: "usage:"},
		{args: []string{"version"}, out: `"version"`},
		{args: []string{"openapi"}, out: `"openapi": "3.1.0"`},
		{args: []string{"config", "docs"}, out: "# Configuration"},
		{args: []string{"config", "check"}, out: "valid"},
		{args: []string{"config", "show"}, env: []string{"VFTR_DB_URL=hidden"}, out: "VFTR_DB_URL=<redacted>"},
		{args: []string{"config", "check"}, env: []string{"VFTR_X=1"}, code: 1, on: "VFTR_X names no setting"},
		{args: []string{"serve"}, env: []string{"VFTR_SERVER_LISTEN_ADDR=nowhere"}, code: 1, on: "nowhere"},
	} {
		code, out, on := call(ctx, c.env, c.args...)
		if code != c.code || !strings.Contains(out, c.out) || !strings.Contains(on, c.on) {
			t.Errorf("%v: %d %.80s %s", c.args, code, out, on)
		}
	}
}

func TestServeEndsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// the listeners are not opened on an ended context
	if code, _, _ := call(ctx, []string{"VFTR_SERVER_LISTEN_ADDR=127.0.0.1:0", "VFTR_SERVER_OPS_ADDR=127.0.0.1:0 "}, "serve"); code != 1 {
		t.Errorf("exit %d", code)
	}
}

func TestTheHealthcheckAsksThisHost(t *testing.T) {
	status := 200
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Error(r.URL.Path)
		}
		w.WriteHeader(status)
	}))
	defer s.Close()
	addr := strings.TrimPrefix(s.URL, "http://")
	port := addr[strings.LastIndex(addr, ":"):]
	for _, on := range []string{addr, port, "0.0.0.0" + port} {
		if code, _, errs := call(context.Background(), []string{"VFTR_SERVER_OPS_ADDR=" + on}, "healthcheck"); code != 0 {
			t.Errorf("%s: %d %s", on, code, errs)
		}
	}
	status = 503
	if code, _, errs := call(context.Background(), []string{"VFTR_SERVER_OPS_ADDR=" + addr}, "healthcheck"); code != 1 || !strings.Contains(errs, "503") {
		t.Errorf("%d %s", code, errs)
	}
	s.Close()
	for _, bad := range []string{addr, "noport"} {
		if code, _, _ := call(context.Background(), []string{"VFTR_SERVER_OPS_ADDR=" + bad}, "healthcheck"); code != 1 {
			t.Errorf("%s: %d", bad, code)
		}
	}
}
