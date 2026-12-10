// News headlines as evidence items: GDELT DOC article list first, one RSS search feed when GDELT fails.
// Queries are cleaned to plain words; requests are spaced 5 s apart as GDELT asks.
// Best-effort: if both sources fail the error surfaces as incomplete evidence.

package evidence

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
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
	items, err := c.gdelt(ctx, q, from, to)
	if err == nil || ctx.Err() != nil {
		return items, err
	}
	// GDELT refused or failed (it rate-limits hard). An empty GDELT answer is an answer and does not come here.
	items, rerr := c.rss(ctx, q, from, to)
	if rerr != nil {
		return nil, errors.Join(err, rerr)
	}
	return items, nil
}

func (c *Client) gdelt(ctx context.Context, q string, from, to time.Time) ([]market.Item, error) {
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

// rss asks the fallback feed for the same words. Only the configured host is called: links inside the
// feed are stored for display and never dialled. The published time is the publisher's claim, so an
// item dated outside the window we asked about, or after now, is dropped.
func (c *Client) rss(ctx context.Context, q string, from, to time.Time) ([]market.Item, error) {
	v := url.Values{"q": {q + " when:2d"}, "hl": {"en-US"}, "gl": {"US"}, "ceid": {"US:en"}}
	var items []market.Item
	err := c.get(ctx, c.cfg.RSSURL+"?"+v.Encode(), "application/rss+xml, application/xml", func(r io.Reader) (err error) {
		items, err = parseRSS(r, from, to)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("evidence: rss: %w", err)
	}
	return items, nil
}

// parseRSS reads RSS 2.0 items: title, link, pubDate, source. The HTML description is ignored.
// encoding/xml resolves no external entities and the reader is already size-capped.
func parseRSS(r io.Reader, from, to time.Time) ([]market.Item, error) {
	var feed struct {
		Items []struct {
			Title   string `xml:"title"`
			Link    string `xml:"link"`
			PubDate string `xml:"pubDate"`
			Source  string `xml:"source"`
		} `xml:"channel>item"`
	}
	if err := xml.NewDecoder(r).Decode(&feed); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	items := make([]market.Item, 0, len(feed.Items))
	for _, it := range feed.Items {
		t, ok := pubDate(strings.TrimSpace(it.PubDate))
		title := strings.TrimSpace(it.Title)
		if !ok || title == "" || t.Before(from) || t.After(to) {
			continue
		}
		src := strings.TrimSpace(it.Source)
		if src == "" {
			src = "rss"
		}
		items = append(items, market.Item{Source: src, URL: it.Link, Time: t.UTC(), Text: title})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Time.Before(items[j].Time) })
	return lastN(items, maxItems), nil
}

// pubDate parses an RSS date with a numeric offset or GMT/UTC. Go reads any other zone name
// ("EST") as offset zero without an error, which would move a headline hours earlier, so those are refused.
func pubDate(s string) (time.Time, bool) {
	if t, err := time.Parse("Mon, 2 Jan 2006 15:04:05 -0700", s); err == nil {
		return t, true
	}
	t, err := time.Parse("Mon, 2 Jan 2006 15:04:05 MST", s)
	if zone, _ := t.Zone(); err != nil || (zone != "GMT" && zone != "UTC") {
		return time.Time{}, false
	}
	return t, true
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
