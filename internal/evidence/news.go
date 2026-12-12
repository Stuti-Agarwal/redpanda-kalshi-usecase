// News headlines as evidence items: GDELT DOC article list first, one fixed RSS feed (filtered by the query words) when GDELT fails.
// Queries are cleaned to plain words; requests are spaced 5 s apart as GDELT asks.
// Best-effort: whenever GDELT fails the error surfaces as incomplete evidence, with or without fallback items.

package evidence

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/retry"
)

const (
	gdeltTime = "20060102150405"
	gdeltMax  = 250 // the most GDELT returns for one article list
)

// ErrTruncated means the source had more than it returned, so what came back does not cover the window.
var ErrTruncated = errors.New("evidence: the source returned its maximum, older items were not seen")

func (c *Client) news(ctx context.Context, query string, from, to time.Time) ([]market.Item, error) {
	q := cleanQuery(query)
	if q == "" {
		return nil, errors.New("evidence: news: empty query")
	}
	if err := c.waitNews(ctx); err != nil {
		return nil, err
	}
	items, err := c.gdelt(ctx, q, from, to)
	if err == nil || ctx.Err() != nil || errors.Is(err, ErrTruncated) {
		return items, err
	}
	// GDELT refused or failed (it rate-limits hard). An empty GDELT answer is an answer and does not come here.
	// The fallback feed is one publisher, not a news search, so its items are returned together with the
	// GDELT error: the evidence stays incomplete, which rules out "unexplained" on what one feed happens to hold.
	items, rerr := c.rss(ctx, q, from, to)
	if rerr == nil {
		rerr = market.ErrFallbackOnly
	}
	return items, errors.Join(err, rerr)
}

func (c *Client) gdelt(ctx context.Context, q string, from, to time.Time) ([]market.Item, error) {
	v := url.Values{
		"query": {q}, "mode": {"artlist"}, "format": {"json"}, "sort": {"datedesc"}, "maxrecords": {strconv.Itoa(gdeltMax)},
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
		// seendate is when GDELT's crawler first saw the article, not when it was published.
		items = append(items, market.Item{Source: a.Domain, URL: a.URL, Time: t, Text: a.Title, TimeKind: market.TimeSeen})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Time.Before(items[j].Time) })
	// Newest first and cut at the cap: a full page means older articles in the window were left out.
	// The caller picks the items nearest the move; it must know the list may not reach back that far.
	if len(body.Articles) >= gdeltMax {
		return items, ErrTruncated
	}
	return items, nil
}

// rss reads the fallback feed and keeps the items that share a word with the query. Only the configured
// URL is called: links inside the feed are stored for display and never dialled. An item dated outside
// the window we asked about, or after now, is dropped.
func (c *Client) rss(ctx context.Context, q string, from, to time.Time) ([]market.Item, error) {
	u, err := url.Parse(c.cfg.RSSURL)
	if err != nil {
		return nil, retry.Permanent(fmt.Errorf("evidence: rss: %w", err))
	}
	var items []market.Item
	err = c.get(ctx, c.cfg.RSSURL, "application/rss+xml, application/xml, text/xml", func(r io.Reader) (err error) {
		items, err = parseRSS(r, u.Host, q, from, to)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("evidence: rss: %w", err)
	}
	return items, nil
}

// parseRSS reads RSS 2.0 items: title, link, pubDate, category. The description is ignored.
// encoding/xml resolves no external entities and the reader is already size-capped.
// shortcut: an item matches when its title or category contains any query word of 4+ letters, so a
// release that words the same event differently is missed; use a searchable source when recall matters.
func parseRSS(r io.Reader, source, q string, from, to time.Time) ([]market.Item, error) {
	var feed struct {
		Items []struct {
			Title    string `xml:"title"`
			Link     string `xml:"link"`
			PubDate  string `xml:"pubDate"`
			Category string `xml:"category"`
		} `xml:"channel>item"`
	}
	if err := xml.NewDecoder(r).Decode(&feed); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	var words []string
	for _, w := range strings.Fields(strings.ToLower(q)) {
		if len(w) >= 4 {
			words = append(words, w)
		}
	}
	items := make([]market.Item, 0, len(feed.Items))
	for _, it := range feed.Items {
		t, ok := pubDate(strings.TrimSpace(it.PubDate))
		title := strings.TrimSpace(it.Title)
		hay := strings.ToLower(title + " " + it.Category)
		if !ok || title == "" || t.Before(from) || t.After(to) || !slices.ContainsFunc(words, func(w string) bool { return strings.Contains(hay, w) }) {
			continue
		}
		items = append(items, market.Item{Source: source, URL: strings.TrimSpace(it.Link), Time: t.UTC(), Text: title, TimeKind: market.TimePublished})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Time.Before(items[j].Time) })
	return items, nil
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
