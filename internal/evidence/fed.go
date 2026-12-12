// FOMC statements as evidence items: the statement page on federalreserve.gov for each day in the window.
// The release line gives the time, the "decided to ... the target range" sentence gives the decision.
// One fixed host, one URL shape; a 404 is a day without a statement.

package evidence

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/retry"
)

var (
	releaseRe = regexp.MustCompile(`For release at (\d{1,2}):(\d{2})\s+(a\.m\.|p\.m\.)\s+(EST|EDT)`)
	// The decision sentence up to its end. The meta description holds a cut copy without "funds rate", so it never matches.
	// shortcut: the sentence ends at the first '.', so a decimal target ("3.75 percent") would be cut short;
	// the Fed writes fractions ("3-3/4"), parse decimals if that changes.
	decisionRe = regexp.MustCompile(`decided to (?:lower|maintain|raise) the target range for the federal funds rate[^.<]*`)
)

// fed reads the statement page for each UTC day from `from` to `to`. A statement is released at 2 p.m.
// Eastern, 19:00 or 18:00 UTC, so its UTC day is its Eastern day. A page with no decision sentence is
// another monetary release and is skipped. A statement page we cannot parse is an error: the evidence is incomplete.
func (c *Client) fed(ctx context.Context, from, to time.Time) ([]market.Item, error) {
	base, err := url.Parse(c.cfg.FedURL)
	if err != nil {
		return nil, retry.Permanent(fmt.Errorf("evidence: fed: %w", err))
	}
	var items []market.Item
	for d := from.UTC().Truncate(24 * time.Hour); !d.After(to); d = d.AddDate(0, 0, 1) {
		u := c.cfg.FedURL + "/newsevents/pressreleases/monetary" + d.Format("20060102") + "a.htm"
		var page []byte
		err := c.get(ctx, u, "text/html", func(r io.Reader) (err error) {
			page, err = io.ReadAll(r)
			return err
		})
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return items, fmt.Errorf("evidence: fed: %w", err)
		}
		it, ok, err := parseStatement(string(page), d)
		if err != nil {
			return items, fmt.Errorf("evidence: fed: %s: %w", u, err)
		}
		if ok && !it.Time.Before(from) && !it.Time.After(to) {
			it.Source, it.URL = base.Host, u
			items = append(items, it)
		}
	}
	return items, nil
}

// parseStatement returns the decision sentence, timed by the page's release line on the given day.
// ok is false when the page states no rate decision.
func parseStatement(page string, day time.Time) (market.Item, bool, error) {
	dec := decisionRe.FindString(page)
	if dec == "" {
		return market.Item{}, false, nil
	}
	m := releaseRe.FindStringSubmatch(page)
	if m == nil {
		return market.Item{}, false, errors.New("statement has no release time")
	}
	h, _ := strconv.Atoi(m[1])
	mins, _ := strconv.Atoi(m[2])
	if h < 1 || h > 12 || mins > 59 {
		return market.Item{}, false, fmt.Errorf("bad release time %q", m[0])
	}
	if h == 12 {
		h = 0
	}
	if m[3] == "p.m." {
		h += 12
	}
	off := -5 * 3600 // EST is UTC-5 and EDT UTC-4 by definition, so no time zone database is needed
	if m[4] == "EDT" {
		off = -4 * 3600
	}
	t := time.Date(day.Year(), day.Month(), day.Day(), h, mins, 0, 0, time.FixedZone(m[4], off)).UTC()
	return market.Item{Time: t, Text: "The Committee " + dec, TimeKind: market.TimePublished}, true, nil
}
