// Routing step: one small model call that picks the evidence kind (weather, news, none) and a news query.
// One repair attempt, then the default: news, with the market title as the query.
// Enum checked after trim and lowercase.

package explain

import (
	"context"
	"strings"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

type rawRoute struct {
	Kind  string `json:"kind"`
	Query string `json:"query"`
}

// route returns the evidence kind, the news query and how many model calls it made.
// An error means the model could not be reached; invalid output is never an error here.
func (p *Pipeline) route(ctx context.Context, m market.Market) (market.Kind, string, int, error) {
	system, user, schema := routePrompt(m)
	for calls := 1; calls <= 2; calls++ {
		raw, err := p.d.LLM.Complete(ctx, system, user, schema)
		if err != nil {
			return "", "", calls, err
		}
		r, perr := ParseJSON[rawRoute](raw)
		if perr == nil {
			if kind, kerr := market.ParseKind(r.Kind); kerr == nil {
				query := strings.TrimSpace(r.Query)
				if query == "" {
					query = m.Title
				}
				return kind, query, calls, nil
			} else {
				perr = kerr
			}
		}
		user += "\n\nYour last reply was rejected: " + perr.Error() + `. Reply with the JSON object only, "kind" one of weather, news, none.`
	}
	// The default when parsing fails: news is the widest net, and the title is a usable query.
	return market.News, m.Title, 2, nil
}
