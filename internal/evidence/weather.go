// NWS station observations as evidence items: timestamp, temperature in F and C, description.
// The station comes from the seed table keyed by series ticker.
// Observations are a cross-check, not the official settlement source.

package evidence

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

func (c *Client) weather(ctx context.Context, station string, from, to time.Time) ([]market.Item, error) {
	q := url.Values{"start": {from.UTC().Format(time.RFC3339)}, "end": {to.UTC().Format(time.RFC3339)}}
	u := c.cfg.NWSURL + "/stations/" + url.PathEscape(station) + "/observations?" + q.Encode()
	var body struct {
		Features []struct {
			Properties struct {
				Timestamp   time.Time `json:"timestamp"`
				Description string    `json:"textDescription"`
				Temperature struct {
					Value *float64 `json:"value"` // Celsius; null when the sensor reported nothing
				} `json:"temperature"`
			} `json:"properties"`
		} `json:"features"`
	}
	if err := c.getJSON(ctx, u, &body); err != nil {
		return nil, fmt.Errorf("evidence: weather %s: %w", station, err)
	}
	items := make([]market.Item, 0, len(body.Features))
	for _, f := range body.Features {
		p := f.Properties
		if p.Temperature.Value == nil || p.Timestamp.IsZero() {
			continue
		}
		cel := *p.Temperature.Value
		items = append(items, market.Item{
			Source: "api.weather.gov " + station, URL: u, Time: p.Timestamp.UTC(), TimeKind: market.TimeObserved,
			Text: fmt.Sprintf("Station %s observed temperature %.1f°F (%.1f°C). %s", station, cel*9/5+32, cel, p.Description),
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Time.Before(items[j].Time) })
	return lastN(items, maxItems), nil
}
