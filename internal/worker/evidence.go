// Logs a failed evidence fetch. The pipeline turns that failure into "evidence incomplete" and keeps
// no error text, so without this a source that times out or refuses on every move leaves no trace.

package worker

import (
	"context"
	"log/slog"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/explain"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

// LogEvidence wraps ev so every fetch error is logged at warn, with what came back anyway.
func LogEvidence(ev explain.Evidence, log *slog.Logger) explain.Evidence {
	return loggedEvidence{ev, log}
}

type loggedEvidence struct {
	explain.Evidence
	log *slog.Logger
}

func (l loggedEvidence) Fetch(ctx context.Context, kind market.Kind, m market.Market, query string, from, to time.Time) ([]market.Item, error) {
	items, err := l.Evidence.Fetch(ctx, kind, m, query, from, to)
	if err != nil && ctx.Err() == nil {
		l.log.Warn("evidence source failed", "ticker", m.Ticker, "kind", kind, "items_returned", len(items), "err", err)
	}
	return items, err
}
