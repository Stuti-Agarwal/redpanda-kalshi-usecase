// Wires the read-only API: config, store, http.Server with timeouts, graceful shutdown.
// Serves JSON under /api and two server-rendered pages, plus /healthz /readyz /metrics.
// No business logic lives here.

package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/api"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/config"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/ops"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "api:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, getenv func(string) string) error {
	cfg, err := config.LoadAPI(getenv)
	if err != nil {
		return err
	}
	ops.HealthcheckArg(cfg.Addr)
	log := ops.NewLogger(cfg.LogLevel, "api")
	log.Info("starting", "config", cfg.Redacted())

	st, err := store.New(ctx, cfg.DatabaseURL) // lazy: the pool connects on first use
	if err != nil {
		return err
	}
	defer st.Close()

	mux := http.NewServeMux()
	ops.Mount(mux, st.Ping, prometheus.NewRegistry())
	mux.Handle("/", api.New(st, log))
	err = ops.Serve(ctx, cfg.Addr, mux)
	log.Info("stopped")
	return err
}
