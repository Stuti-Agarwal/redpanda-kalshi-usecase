// Glue between a move's bytes and the pipeline: parse the move, run it with the given version, encode the finding and name its key.
// A move that cannot be parsed is a permanent error (straight to the DLQ).
// Knows nothing about Kafka or Prometheus: cmd/worker adapts the record and supplies the metrics.

package worker

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/retry"
)

// Runner is the one pipeline method the handler needs.
type Runner interface {
	Run(ctx context.Context, mv market.Move, version int64) (market.Finding, bool, error)
}

// Metrics is what the handler counts.
type Metrics interface {
	Skipped()
	Finding(label, status string, modelCalls int)
	Handled(d time.Duration)
}

type Handler struct {
	run Runner
	m   Metrics
	log *slog.Logger
}

func New(run Runner, m Metrics, log *slog.Logger) *Handler {
	return &Handler{run: run, m: m, log: log}
}

// Handle explains the move in value. version must rise with each later record for the same ticker
// (the caller passes the record's offset). A nil key with a nil error means there is nothing to write.
func (h *Handler) Handle(ctx context.Context, value []byte, version int64) (key, finding []byte, err error) {
	start := time.Now()
	defer func() { h.m.Handled(time.Since(start)) }()

	mv, err := market.ParseMove(value)
	if err != nil {
		return nil, nil, retry.Permanent(err) // retrying cannot fix a malformed record
	}
	f, skip, err := h.run.Run(ctx, mv, version)
	if err != nil {
		return nil, nil, err
	}
	if skip {
		h.m.Skipped()
		return nil, nil, nil
	}
	b, err := json.Marshal(f)
	if err != nil {
		return nil, nil, retry.Permanent(err)
	}
	h.m.Finding(string(f.Label), string(f.Status), f.ModelCalls)
	h.log.Info("finding", "finding_id", f.ID, "label", f.Label, "status", f.Status,
		"confidence", f.Confidence, "model_calls", f.ModelCalls, "evidence", len(f.Evidence), "version", f.Version)
	return []byte(f.ID), b, nil
}
