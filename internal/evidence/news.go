// GDELT DOC article list as evidence items: headline, domain, seen time.
// Queries are cleaned to plain words; requests are spaced 5 s apart as GDELT asks.
// Best-effort: errors surface as incomplete evidence.

package evidence

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

const gdeltTime = "20060102150405"

func (c *Client) news(ctx context.Context, query string, from, to time.Time) ([]market.Item, error) {
	q := cleanQuery(query)
	if q == "" {
		return nil, errors.New("evidence: news: empty query")
	}
	if err := c.waitNews(ctx); err != nil {
		return nil, err
	}
	v := url.Values{
		"query": {q}, "mode": {"artlist"}, "format": {"json"}, "sort": {"datedesc"}, "maxrecords": {"30"},
		"startdatetime": {from.UTC().Format(gdeltTime)}, "enddatetime": {to.UTC().Format(gdeltTime)},
	}
	var body struct {
		Articles []struct {
			URL      string `json:"url"`
			Title    string `json:"title"`
			SeenDate string `json:"seendate"`
			Domain   string `json:"domain"`
		} `json:"articles"`
	}
	// GDELT answers a query it dislikes with 200 and a plain-text sentence; that fails the decode, as it should.
	if err := c.getJSON(ctx, c.cfg.GDELTURL+"/api/v2/doc/doc?"+v.Encode(), &body); err != nil {
		return nil, fmt.Errorf("evidence: news: %w", err)
	}
	items := make([]market.Item, 0, len(body.Articles))
	for _, a := range body.Articles {
		t, err := time.Parse("20060102T150405Z", a.SeenDate)
		if err != nil || strings.TrimSpace(a.Title) == "" {
			continue
		}
		items = append(items, market.Item{Source: a.Domain, URL: a.URL, Time: t, Text: a.Title})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Time.Before(items[j].Time) })
	return lastN(items, maxItems), nil
}

// waitNews spaces GDELT requests. The slot is reserved under the lock, the sleep happens outside it.
func (c *Client) waitNews(ctx context.Context) error {
	c.mu.Lock()
	at := c.lastNews.Add(newsGap)
	if now := time.Now(); at.Before(now) {
		at = now
	}
	c.lastNews = at
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Until(at)):
		return nil
	}
}

// cleanQuery keeps letters, digits and spaces, drops words under 3 characters, and keeps at most 6 words.
// The query is model output built from untrusted text, so nothing with search-operator meaning survives.
func cleanQuery(q string) string {
	q = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return ' '
	}, q)
	var words []string
	for _, w := range strings.Fields(q) {
		if len(w) >= 3 && len(words) < 6 {
			words = append(words, w)
		}
	}
	return strings.Join(words, " ")
}
