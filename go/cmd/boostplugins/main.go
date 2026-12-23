// Command boostplugins is the Go BoostPlugins proxy: an OpenAI-compatible
// proxy that spends more compute at answer time, without changing the
// model. See go/README.md for the parity matrix vs the Python proxy.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/XuXuClassMate/BoostPlugins/go/internal/config"
	"github.com/XuXuClassMate/BoostPlugins/go/internal/proxy"
)

// version is overridable at build time: -ldflags "-X main.version=..."
var version = "0.1.0"

const usage = `BoostPlugins proxy (Go) — OpenAI-compatible, spends more compute at answer time.

Usage:
  boostplugins            start the proxy (reads the environment below)
  boostplugins --version
  boostplugins --help

Environment:
  BOOST_HOST           address to bind              (default 127.0.0.1; use 0.0.0.0 in a container)
  BOOST_PORT           port to listen on            (default 1235)
  LMS_URL              upstream OpenAI server       (default http://127.0.0.1:1234)
  BOOST_STRATEGIES     virtual strategies to list   (default "auto,math,code,check,cot,sc5,think")
  BOOST_PARALLEL       concurrent upstream calls    (default 4)
  BOOST_API_KEY        if set, clients must send it as a Bearer token
  LMS_API_KEY          if set, sent to the upstream as a Bearer token
  BOOST_TIMEOUT_SECS   per-request upstream timeout (default 900)
  BOOST_MAX_BODY_MB    max request body size in MiB (default 10)
  BOOST_RATE_LIMIT_RPM per-IP request limit/minute  (default 0 = off)

Then point any OpenAI client at http://127.0.0.1:1235/v1 and pick a model
named "<model>@<strategy>", e.g. "your-model@auto".
Strategies: auto, cot, sc<N>, verify, think (+think-<rest>), check.
math/code return 501 in the Go proxy; use the Python proxy for those.
`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	for _, a := range args {
		switch a {
		case "-h", "--help":
			fmt.Print(usage)
			return 0
		case "-V", "--version":
			fmt.Printf("boostplugins %s (go)\n", version)
			return 0
		default:
			fmt.Fprintf(os.Stderr, "unknown argument %q\n\n%s", a, usage)
			return 2
		}
	}

	cfg, err := config.FromEnv(os.Getenv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 2
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	srv := proxy.New(cfg, log).HTTPServer()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	log.Info("boostplugins proxy listening",
		"addr", cfg.Addr(),
		"upstream", redactedURL(cfg.Upstream),
		"strategies", strings.Join(cfg.Strategies, ","),
		"auth", cfg.APIKey != "",
	)

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server failed", "err", err)
			return 1
		}
		return 0
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Error("graceful shutdown timed out, closing", "err", err)
			_ = srv.Close()
		}
		return 0
	}
}

// redactedURL strips any userinfo so credentials never reach the log.
func redactedURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(invalid)"
	}
	u.User = nil
	return u.String()
}
