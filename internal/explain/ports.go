// The four small interfaces the workflow needs: LLM, Markets, Evidence, Seen.
// They use only primitives and market types, so adapters never import this package.
// Fakes of these drive every pipeline test.

package explain

import (
	"context"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

// LLM returns the model's reply to one system and one user message.
type LLM interface {
	Complete(ctx context.Context, system, user string, schema []byte) (string, error)
}

// Markets looks up what the trade feed lacks: the market's title, rules and close time.
type Markets interface {
	Market(ctx context.Context, ticker string) (market.Market, error)
}

// Evidence fetches timestamped public information for a market.
type Evidence interface {
	HasWeather(m market.Market) bool
	Fetch(ctx context.Context, kind market.Kind, m market.Market, query string, from, to time.Time) ([]market.Item, error)
}

// Seen reports whether this exact input was already explained with this prompt version.
type Seen interface {
	Seen(ctx context.Context, findingID, inputHash, promptVersion string) (bool, error)
}
