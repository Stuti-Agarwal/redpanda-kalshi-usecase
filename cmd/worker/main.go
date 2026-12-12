// Wires the LLM worker: config, evidence client, LLM client + breaker, store (seen-check), explain.Pipeline, Kafka consumer, ops server.
// Readiness reports broker, database and model reachability; SIGTERM cancels the in-flight record, which stays uncommitted and is delivered again.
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
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/config"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/evidence"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/explain"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/kafka"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/llm"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/ops"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/retry"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/store"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/worker"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop) // once shutdown has begun, a second signal kills the process the default way
	if err := run(ctx, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "worker:", err)
		os.Exit(1)
	}
}

// fetchClient lets FETCH_TIMEOUT govern the whole request. The default transport also caps the TLS handshake
// at 10 s on its own, and in the live run of 12 December 2026 GDELT's handshakes took 10 to 14 s.
func fetchClient(timeout time.Duration) *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSHandshakeTimeout = 0 // 0 means no limit of its own; the client timeout still bounds it
	return &http.Client{Timeout: timeout, Transport: t}
}

// paused tells the consumer to stop taking moves and hold the one in hand. Every move needs the model,
// the database (the seen-check comes first) and the Kalshi market lookup, so an outage of any is not that move's fault:
// dead-lettering during it would empty the topic into the DLQ.
// shortcut: one database ping per record and per second while waiting; cache the result if moves ever arrive faster than the model answers.
func paused(breakerOpen, marketDown func() bool, pingDB func(context.Context) error, gauge func(float64)) func() bool {
	return func() bool {
		if breakerOpen() {
			gauge(1)
			return true
		}
		gauge(0)
		if marketDown() {
			return true
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return pingDB(ctx) != nil
	}
}

func run(ctx context.Context, getenv func(string) string) error {
	cfg, err := config.LoadWorker(getenv)
	if err != nil {
		return err
	}
	ops.HealthcheckArg(cfg.OpsAddr)
	log := ops.NewLogger(cfg.LogLevel, "worker")
	log.Info("starting", "config", cfg.Redacted())

	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Close()
	stations, err := os.Open(cfg.Sources.Stations)
	if err != nil {
		return err
	}
	ev, err := evidence.New(cfg.Sources, fetchClient(cfg.Sources.Timeout), stations)
	stations.Close()
	if err != nil {
		return err
	}

	reg := prometheus.NewRegistry()
	m := ops.NewMetrics(reg)

	// One breaker for the main model: when it is down the consumer waits and the moves stay in Redpanda.
	// The model may be down at startup; that is not a reason to exit.
	breaker := llm.NewBreaker(cfg.BreakerAfter, cfg.BreakerWait)
	hc := &http.Client{Timeout: cfg.LLM.Timeout}
	model := llm.New(cfg.LLM, hc, breaker)
	verifier := model
	if cfg.Verify != cfg.LLM {
		verifier = llm.New(cfg.Verify, hc, nil)
	}

	pipe := explain.New(
		explain.Deps{LLM: model, Verifier: verifier, Markets: ev, Evidence: worker.LogEvidence(ev, log), Seen: st},
		explain.Options{Thresholds: explain.Thresholds(cfg.Thresholds), Weights: explain.Weights(cfg.Weights), NearClose: cfg.NearClose, NearCloseReview: cfg.NearCloseReview, Model: cfg.LLM.Model, Now: time.Now},
	)
	h := worker.New(pipe, m, log)
	// The Kafka types stop here: the record's offset is a per-ticker rising version (same key, same partition).
	handle := func(ctx context.Context, rec *kgo.Record) ([]*kgo.Record, error) {
		key, finding, err := h.Handle(ctx, rec.Value, rec.Offset)
		if err != nil || key == nil {
			return nil, err
		}
		return []*kgo.Record{{Topic: cfg.FindingsTopic, Key: key, Value: finding}}, nil
	}

	cl, err := kafka.NewClient(ctx, cfg.Kafka,
		kgo.ConsumerGroup(cfg.GroupID),
		kgo.ConsumeTopics(cfg.MovesTopic),
		kgo.DisableAutoCommit(), // offsets move only after the finding is acked
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.FetchMaxBytes(1<<20), // moves are small; do not buffer far ahead of a slow model
	)
	if err != nil {
		return err
	}
	defer cl.Close()

	cons := kafka.NewConsumer(cl, handle, cfg.DLQTopic,
		retry.Policy{Attempts: cfg.Attempts, Base: time.Second, Max: 10 * time.Second},
		paused(breaker.Open, ev.MarketDown, st.Ping, func(v float64) { m.BreakerOpen.Set(v) }), log)
	cons.OnResult = func(r string) { m.Records.WithLabelValues(r).Inc() }

	mux := http.NewServeMux()
	ops.Mount(mux, func(ctx context.Context) error {
		return errors.Join(cl.Ping(ctx), st.Ping(ctx), model.Ping(ctx))
	}, reg)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Go(func() { errs[0] = ops.Serve(ctx, cfg.OpsAddr, mux); cancel() })
	wg.Go(func() { errs[1] = cons.Run(ctx); cancel() })
	wg.Wait()
	log.Info("stopped")
	return errors.Join(errs...)
}
