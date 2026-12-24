// Command viafrei-translator translates the German texts of ViaFrei's
// messages: `serve` runs the service; the other verbs help to run it.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mavrovde/viafrei-translator/api"
	"github.com/mavrovde/viafrei-translator/internal/buildinfo"
	"github.com/mavrovde/viafrei-translator/internal/runtime/config"
	"github.com/mavrovde/viafrei-translator/internal/runtime/wire"
)

const usage = `usage: viafrei-translator <verb>

  serve          run the service until SIGTERM or SIGINT
  healthcheck    ask the running service's /healthz (for the container)
  config check   check the settings of the environment
  config show    print them, secrets hidden
  config docs    print docs/configuration.md
  openapi        print the contract
  version        print the version
`

// healthWait bounds the healthcheck verb; the image's HEALTHCHECK gives it 3 s.
const healthWait = 2 * time.Second

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	code := run(ctx, os.Args[1:], os.Environ(), os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is the command: 0 done, 1 failed, 2 used wrongly.
func run(ctx context.Context, args, environ []string, stdout, stderr io.Writer) int {
	verb := ""
	for i, a := range args {
		if i > 0 {
			verb += " "
		}
		verb += a
	}
	switch verb {
	case "version":
		_ = json.NewEncoder(stdout).Encode(buildinfo.Get())
		return 0
	case "openapi":
		_, _ = stdout.Write(api.OpenAPI)
		return 0
	case "config docs":
		_, _ = io.WriteString(stdout, config.Docs())
		return 0
	case "serve", "healthcheck", "config check", "config show":
	default:
		_, _ = io.WriteString(stderr, usage)
		return 2
	}
	failed := func(err error) int {
		_, _ = fmt.Fprintln(stderr, "viafrei-translator:", err)
		return 1
	}
	cfg, err := config.Load(environ)
	if err != nil {
		return failed(err)
	}
	switch verb {
	case "config check":
		_, _ = fmt.Fprintln(stdout, "the configuration is valid")
	case "config show":
		_, _ = io.WriteString(stdout, cfg.Show())
	case "healthcheck":
		err = healthy(ctx, cfg.Server.OpsAddr)
	case "serve":
		var app *wire.App
		// the fill and the listeners end with ctx
		if app, err = wire.Build(ctx, cfg, wire.Logger(cfg, stdout)); err == nil {
			err = app.Run(ctx, nil)
		}
	}
	if err != nil {
		return failed(err)
	}
	return 0
}

// healthy asks /healthz on the operations listener of this host.
func healthy(ctx context.Context, addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(ctx, healthWait)
	defer cancel()
	// The request never leaves this host: whatever its URL says, the
	// connection goes to the listener's own address.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, net.JoinHostPort(host, port))
	}}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/healthz", nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("/healthz answers %d", res.StatusCode)
	}
	return nil
}
