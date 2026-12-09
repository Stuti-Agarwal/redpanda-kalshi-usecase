// Glue between Kafka records and the pipeline: parse the move, run it with version = record offset, encode the finding keyed by finding id.
// A move that cannot be parsed is a permanent error (straight to the DLQ).
// Counts outcomes in metrics.

package worker

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/ops"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/retry"
)

// Runner is the one pipeline method the handler needs.
type Runner interface {
	Run(ctx context.Context, mv market.Move, version int64) (market.Finding, bool, error)
}

type Handler struct {
	run   Runner
	topic string
	m     *ops.Metrics
	log   *slog.Logger
}

func New(run Runner, findingsTopic string, m *ops.Metrics, log *slog.Logger) *Handler {
	return &Handler{run: run, topic: findingsTopic, m: m, log: log}
}

func (h *Handler) Handle(ctx context.Context, rec *kgo.Record) ([]*kgo.Record, error) {
	start := time.Now()
	defer func() { h.m.HandleSecond.Observe(time.Since(start).Seconds()) }()

	mv, err := market.ParseMove(rec.Value)
	if err != nil {
		return nil, retry.Permanent(err) // retrying cannot fix a malformed record
	}
	// The record's offset is a per-ticker rising version: same key, same partition.
	f, skip, err := h.run.Run(ctx, mv, rec.Offset)
	if err != nil {
		return nil, err
	}
	if skip {
		h.m.Records.WithLabelValues("skipped").Inc()
		return nil, nil
	}
	b, err := json.Marshal(f)
	if err != nil {
		return nil, retry.Permanent(err)
	}
	h.m.Findings.WithLabelValues(string(f.Label), string(f.Status)).Inc()
	h.m.ModelCalls.Add(float64(f.ModelCalls))
	h.log.Info("finding", "finding_id", f.ID, "label", f.Label, "status", f.Status,
		"confidence", f.Confidence, "model_calls", f.ModelCalls, "evidence", len(f.Evidence), "version", f.Version)
	return []*kgo.Record{{Topic: h.topic, Key: []byte(f.ID), Value: b}}, nil
}
