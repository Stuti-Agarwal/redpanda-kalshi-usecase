// Wires the read-only API: config, store, http.Server with timeouts, graceful shutdown.
// Serves JSON under /api and two server-rendered pages on the public port; /healthz /readyz /metrics on a separate ops port that compose does not publish.
// No business logic lives here.

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sync"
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
	context.AfterFunc(ctx, stop) // once shutdown has begun, a second signal kills the process the default way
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
	ops.HealthcheckArg(cfg.OpsAddr)
	log := ops.NewLogger(cfg.LogLevel, "api")
	log.Info("starting", "config", cfg.Redacted())

	st, err := store.New(ctx, cfg.DatabaseURL) // lazy: the pool connects on first use
	if err != nil {
		return err
	}
	defer st.Close()

	// Readiness prints the database error and metrics describe the process: neither belongs on the published port.
	opsMux := http.NewServeMux()
	ops.Mount(opsMux, st.Ping, prometheus.NewRegistry())

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Go(func() { errs[0] = ops.Serve(ctx, cfg.OpsAddr, opsMux); cancel() })
	wg.Go(func() { errs[1] = ops.Serve(ctx, cfg.Addr, api.New(st, log)); cancel() })
	wg.Wait()
	log.Info("stopped")
	return errors.Join(errs...)
}
