// Fails if the bench's options or token cap drift from the worker's defaults, so bench numbers stop describing what ships.

package main

import (
	"testing"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/config"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/explain"
)

func TestBenchUsesTheWorkerDefaults(t *testing.T) {
	cfg, err := config.LoadWorker(func(k string) string {
		if k == "DATABASE_URL" {
			return "postgres://localhost/x" // the only setting with no default
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	// Converted the way cmd/worker converts them.
	b := benchOptions
	if b.Thresholds != explain.Thresholds(cfg.Thresholds) || b.Weights != explain.Weights(cfg.Weights) ||
		b.NearClose != cfg.NearClose || b.NearCloseReview != cfg.NearCloseReview {
		t.Errorf("benchOptions = %+v, worker defaults = %+v %+v %v %v", b, cfg.Thresholds, cfg.Weights, cfg.NearClose, cfg.NearCloseReview)
	}
	if benchMaxTokens != cfg.LLM.MaxTokens {
		t.Errorf("benchMaxTokens = %d, worker default LLM_MAX_TOKENS = %d", benchMaxTokens, cfg.LLM.MaxTokens)
	}
}
