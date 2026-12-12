// Wires the move detector: config from env, a groupless Kafka client that starts 65 minutes back, detect.Detector, ops server.
// run() returns an error and main() maps it to an exit code; SIGTERM stops the tail loop cleanly.
// No business logic lives here.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/config"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/detect"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/kafka"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/ops"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop) // once shutdown has begun, a second signal kills the process the default way
	if err := run(ctx, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "detector:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, getenv func(string) string) error {
	cfg, err := config.LoadDetector(getenv)
	if err != nil {
		return err
	}
	ops.HealthcheckArg(cfg.OpsAddr)
	log := ops.NewLogger(cfg.LogLevel, "detector")
	log.Info("starting", "config", cfg)

	// No group and no commits: state lives in memory, so every start re-reads the
	// lookback and rebuilds it. Move ids are deterministic, so repeats are harmless.
	start := time.Now().Add(-cfg.Lookback)
	cl, err := kafka.NewClient(ctx, cfg.Kafka,
		kgo.ConsumeTopics(cfg.TradesTopic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AfterMilli(start.UnixMilli())))
	if err != nil {
		return err
	}
	defer cl.Close()

	reg := prometheus.NewRegistry()
	m := ops.NewMetrics(reg)
	det := detect.New(detect.Config{
		Window: cfg.Window, Grace: cfg.Grace, MinDelta: cfg.MinDelta, MinContracts: cfg.MinContracts,
		VolumeMult: cfg.VolumeMult, Baseline: config.DetectBaseline, IdleEvict: cfg.IdleEvict,
	})

	late := 0 // only the tail goroutine touches it
	handle := func(recs []*kgo.Record) []*kgo.Record {
		var moves []market.Move
		for _, r := range recs {
			t, err := market.ParseTrade(r.Value)
			if err == nil && t.Time.After(time.Now().Add(time.Minute)) {
				// One trade stamped far in the future would push the watermark there and make every later trade "late".
				err = fmt.Errorf("trade %s is dated in the future: %s", t.ID, t.Time.Format(time.RFC3339))
			}
			if err != nil {
				m.BadTrades.Inc()
				log.Warn("bad trade skipped", "partition", r.Partition, "offset", r.Offset, "err", err)
				continue
			}
			moves = append(moves, det.Add(t)...)
		}
		moves = append(moves, det.Flush()...)
		if n := det.Late(); n > late {
			m.LateTrades.Add(float64(n - late))
			late = n
		}
		out := make([]*kgo.Record, 0, len(moves))
		for _, mv := range moves {
			b, _ := json.Marshal(mv) // plain struct: cannot fail
			out = append(out, &kgo.Record{Topic: cfg.MovesTopic, Key: []byte(mv.Ticker), Value: b})
			m.Moves.Inc()
			log.Info("move", "move_id", mv.ID, "from", mv.PriceFrom, "to", mv.PriceTo, "contracts", mv.Contracts, "baseline", mv.Baseline)
		}
		return out
	}

	mux := http.NewServeMux()
	ops.Mount(mux, cl.Ping, reg)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Go(func() { errs[0] = ops.Serve(ctx, cfg.OpsAddr, mux); cancel() })
	wg.Go(func() { errs[1] = kafka.Tail(ctx, cl, log, handle); cancel() })
	wg.Wait()
	log.Info("stopped")
	return errors.Join(errs...)
}
